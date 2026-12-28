package ringstore

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

// chunkSize is the presence granularity. It equals the torrent library's request size.
const chunkSize = 16 << 10

var (
	// ErrEvicted means the requested bytes are not in the ring. It must never be
	// io.EOF, which the library treats as proof that the data was lost for good.
	ErrEvicted = errors.New("piece is not in the ring")
	// ErrLeaked means the ring was still in use at the deadline, so its memory was
	// deliberately left mapped.
	ErrLeaked = errors.New("ring still in use at deadline; memory left mapped")
	errActive = errors.New("ring is already active")
)

// Range is a half-open range of piece indexes.
type Range struct{ Begin, End int }

// Contains reports whether i is in the range.
func (r Range) Contains(i int) bool { return i >= r.Begin && i < r.End }

type slot struct {
	piece    int // -1 when free
	pins     int // reads and writes copying outside the mutex
	retired  bool
	disabled bool
	verified bool
	served   bool // bytes went to the player before the hash check
	present  []uint64
	nPresent int
}

// Store is a storage.ClientImpl for a single torrent whose pieces live in a fixed
// number of slots. It holds nothing until Activate.
//
// mu is a leaf lock: no code holding it calls the torrent library or blocks.
type Store struct {
	capacity atomic.Int64
	capFunc  func() (int64, bool)

	mu      sync.Mutex
	active  bool
	gen     int // increases with each activation
	plan    Plan
	back    backing
	slots   []slot
	byPiece map[int]int
	window  []Range
	pins    int
	idle    chan struct{} // set while deactivating; closed when pins reaches 0
	evicted map[int]struct{}

	// arrival is closed at the next change of what can be read. It is nil while nobody waits.
	arrival chan struct{}
	// doubtful holds pieces that failed their check after the player had got bytes of them.
	doubtful map[int]struct{}
	corrupt  int // such failures not yet taken by TakeCorrupt

	changes   chan struct{}
	discarded atomic.Int64
	failed    atomic.Int64 // failed writes since the last one that worked
	maxUsed   int
}

// New returns an inactive store.
func New() *Store {
	s := &Store{
		byPiece: map[int]int{},
		evicted: map[int]struct{}{},
		changes: make(chan struct{}, 1),
	}
	// S7: read under the client's lock, so it must not take mu.
	s.capFunc = func() (int64, bool) { return s.capacity.Load(), true }
	return s
}

// OpenTorrent implements storage.ClientImpl.
func (s *Store) OpenTorrent(context.Context, *metainfo.Info, metainfo.Hash) (storage.TorrentImpl, error) {
	return storage.TorrentImpl{
		Piece:    func(p metainfo.Piece) storage.PieceImpl { return piece{s, p.Index(), p.Length()} },
		Close:    func() error { return nil }, // Deactivate owns the memory.
		Capacity: &s.capFunc,
	}, nil
}

// Activate allocates the ring.
func (s *Store) Activate(plan Plan, cacheDir string) error {
	back, err := newBacking(plan, cacheDir)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active || s.back != nil {
		back.close()
		return errActive
	}
	s.active, s.plan, s.back = true, plan, back
	s.gen++
	s.slots = make([]slot, plan.Slots)
	words := (chunksIn(plan.PieceLength) + 63) / 64
	for i := range s.slots {
		s.slots[i] = slot{piece: -1, present: make([]uint64, words)}
	}
	s.maxUsed = 0
	s.doubtful, s.corrupt = map[int]struct{}{}, 0
	s.failed.Store(0)
	s.capacity.Store(int64(plan.Slots-plan.Trailing) * plan.PieceLength)
	return nil
}

// Deactivate evicts everything and frees the ring once no copy is in progress. After
// the timeout it leaves the memory mapped and returns ErrLeaked, because unmapping
// memory that is being read would crash the process.
func (s *Store) Deactivate(timeout time.Duration) error {
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return nil
	}
	s.active = false
	s.capacity.Store(0)
	s.window = nil
	s.evictLocked()
	s.arrivedLocked()
	back, idle := s.back, make(chan struct{})
	if s.pins == 0 {
		close(idle)
	} else {
		s.idle = idle
	}
	s.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	leaked := false
	select {
	case <-idle:
	case <-timer.C:
		leaked = true
	}
	s.mu.Lock()
	if leaked && s.pins == 0 {
		leaked = false
	}
	s.idle, s.back, s.slots, s.pins = nil, nil, nil, 0
	s.plan = Plan{}
	s.gen++ // Late unpins from a leaked generation are ignored.
	s.mu.Unlock()
	if leaked {
		return ErrLeaked
	}
	return back.close()
}

// SetWindow replaces the set of wanted pieces and evicts everything outside it. The
// evicted pieces are then available from TakeEvicted.
func (s *Store) SetWindow(keep []Range) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active {
		return
	}
	s.window = slices.Clone(keep)
	s.evictLocked()
}

// SetTrailing updates the capacity reported to the library when the trailing window
// changes size (S7).
func (s *Store) SetTrailing(t int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active {
		s.plan.Trailing = t
		s.capacity.Store(int64(s.plan.Slots-t) * s.plan.PieceLength)
	}
}

// Shrink reduces the ring to n slots and returns the memory of the others to the
// system. The caller must first set a window that fits in n slots.
func (s *Store) Shrink(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active || n >= s.plan.Slots {
		return
	}
	drop := s.plan.Slots - n
	s.plan = s.plan.WithSlots(n)
	s.capacity.Store(int64(s.plan.Slots-s.plan.Trailing) * s.plan.PieceLength)
	// Prefer free slots, then slots that are only waiting for a copy to finish.
	for pass := 0; pass < 2 && drop > 0; pass++ {
		for i := range s.slots {
			sl := &s.slots[i]
			if drop == 0 {
				break
			}
			if sl.disabled || (pass == 0 && sl.piece >= 0) || (pass == 1 && !sl.retired) {
				continue
			}
			sl.disabled = true
			drop--
			if sl.piece < 0 {
				_ = s.back.release(i) // Best effort: the slot is unused either way.
			}
		}
	}
	// Anything left holds wanted data that no longer fits.
	for i := range s.slots {
		if drop == 0 {
			break
		}
		if sl := &s.slots[i]; !sl.disabled {
			sl.disabled = true
			s.retireLocked(i)
			drop--
		}
	}
}

func (s *Store) evictLocked() {
	for p, i := range s.byPiece {
		if !s.wantedLocked(p) {
			s.retireLocked(i)
		}
	}
}

func (s *Store) wantedLocked(p int) bool {
	return slices.ContainsFunc(s.window, func(r Range) bool { return r.Contains(p) })
}

// retireLocked detaches a slot from its piece. The slot is reused only when the last
// copy in progress has finished.
func (s *Store) retireLocked(i int) {
	sl := &s.slots[i]
	delete(s.byPiece, sl.piece)
	s.evicted[sl.piece] = struct{}{}
	s.signal()
	sl.retired = true
	s.freeIfIdleLocked(i)
}

func (s *Store) signal() {
	select {
	case s.changes <- struct{}{}:
	default:
	}
}

func (s *Store) freeIfIdleLocked(i int) {
	sl := &s.slots[i]
	if !sl.retired || sl.pins > 0 {
		return
	}
	sl.retired, sl.verified, sl.served, sl.piece, sl.nPresent = false, false, false, -1, 0
	clear(sl.present)
	if sl.disabled {
		_ = s.back.release(i)
	}
}

// Changes is signalled after pieces have been verified or evicted.
func (s *Store) Changes() <-chan struct{} { return s.changes }

// TakeEvicted returns and clears the pieces evicted since the last call. The caller
// must tell the library about each one (S3).
func (s *Store) TakeEvicted() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]int, 0, len(s.evicted))
	for p := range s.evicted {
		out = append(out, p)
	}
	clear(s.evicted)
	slices.Sort(out)
	return out
}

// PieceStatus describes one piece in the ring.
type PieceStatus struct {
	Present  bool
	Verified bool
	Bytes    int64 // approximate for a piece's short last chunk
}

// Status returns the state of the pieces in r.
func (s *Store) Status(r Range) []PieceStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PieceStatus, max(0, r.End-r.Begin))
	for p, i := range s.byPiece {
		if r.Contains(p) {
			sl := &s.slots[i]
			out[p-r.Begin] = PieceStatus{true, sl.verified, min(int64(sl.nPresent)*chunkSize, s.plan.PieceLength)}
		}
	}
	return out
}

// Verified reports whether piece p is complete in the ring.
func (s *Store) Verified(p int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.byPiece[p]
	return ok && s.slots[i].verified
}

// Usage describes slot occupancy.
type Usage struct {
	Used, Slots, MaxUsed int
	PieceLength          int64
	Mode                 Mode
	DiscardedBytes       int64
}

// Usage returns current occupancy.
func (s *Store) Usage() Usage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Usage{len(s.byPiece), s.plan.Slots, s.maxUsed, s.plan.PieceLength, s.plan.Mode, s.discarded.Load()}
}

// pinLocked keeps slot i from being reused or unmapped. The returned function must be
// called exactly once, without mu held. It reports whether the slot still holds the
// same piece, and runs commit under the lock if it does.
func (s *Store) pinLocked(i int) (unpin func(commit func(*slot)) bool) {
	gen := s.gen
	s.slots[i].pins++
	s.pins++
	return func(commit func(*slot)) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.gen != gen {
			return false
		}
		sl := &s.slots[i]
		sl.pins--
		s.pins--
		live := !sl.retired
		if live && commit != nil {
			commit(sl)
		}
		s.freeIfIdleLocked(i)
		if s.pins == 0 && s.idle != nil {
			close(s.idle)
			s.idle = nil
		}
		return live
	}
}

// claimLocked returns the slot for piece p, taking a free one if needed.
func (s *Store) claimLocked(p int) (int, bool) {
	if i, ok := s.byPiece[p]; ok {
		return i, true
	}
	if !s.active || !s.wantedLocked(p) {
		return 0, false
	}
	for i := range s.slots {
		if sl := &s.slots[i]; sl.piece < 0 && !sl.disabled {
			sl.piece = p
			s.byPiece[p] = i
			s.maxUsed = max(s.maxUsed, len(s.byPiece))
			return i, true
		}
	}
	return 0, false
}

func (s *Store) arrivedLocked() {
	if s.arrival != nil {
		close(s.arrival)
		s.arrival = nil
	}
}

// Arrival returns a channel that is closed once more can be read than now.
func (s *Store) Arrival() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.arrival == nil {
		s.arrival = make(chan struct{})
	}
	return s.arrival
}

// maxCorrupt is how many pieces may turn out wrong after the player got bytes of them, before
// everything has to be checked first.
const maxCorrupt = 2

// readableLocked returns how many of n bytes at off of a piece can be given to the player.
func (s *Store) readableLocked(p int, off, n int64, unverified bool) int64 {
	i, ok := s.byPiece[p]
	if !ok {
		return 0
	}
	sl := &s.slots[i]
	if sl.verified {
		return n
	}
	if _, bad := s.doubtful[p]; !unverified || bad || len(s.doubtful) >= maxCorrupt {
		return 0
	}
	c := off / chunkSize
	for c*chunkSize < off+n && sl.has(int(c)) {
		c++
	}
	return max(0, min(n, c*chunkSize-off))
}

// Readable reports whether the player can have the byte at off of a piece. unverified allows
// bytes of a piece that has not passed its hash check yet.
func (s *Store) Readable(p int, off int64, unverified bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readableLocked(p, off, 1, unverified) > 0
}

// Read copies what the player can have, from off to the end of b, which must not reach beyond
// the piece. It returns 0 if there is nothing yet.
func (s *Store) Read(p int, b []byte, off int64, unverified bool) (int, error) {
	s.mu.Lock()
	n := s.readableLocked(p, off, int64(len(b)), unverified)
	if n == 0 {
		s.mu.Unlock()
		return 0, nil
	}
	i := s.byPiece[p]
	if sl := &s.slots[i]; !sl.verified {
		sl.served = true
	}
	back, unpin := s.back, s.pinLocked(i)
	s.mu.Unlock()
	err := back.readAt(b[:n], i, off)
	unpin(nil)
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// TakeCorrupt returns how many pieces have failed their check, since the last call, after the
// player had got bytes of them.
func (s *Store) TakeCorrupt() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.corrupt
	s.corrupt = 0
	return n
}

// Arrived returns how many of n bytes at off of a piece are here, checked or not.
func (s *Store) Arrived(p int, off, n int64) (sum int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.byPiece[p]
	if !ok {
		return 0
	}
	sl := &s.slots[i]
	for c := off / chunkSize; c*chunkSize < off+n; c++ {
		if sl.verified || sl.has(int(c)) {
			sum += min(off+n, (c+1)*chunkSize) - max(off, c*chunkSize)
		}
	}
	return sum
}

func chunksIn(n int64) int { return int((n + chunkSize - 1) / chunkSize) }

func (sl *slot) has(c int) bool { return sl.present[c/64]&(1<<(c%64)) != 0 }

func (sl *slot) mark(off, n, pieceLen int64) {
	end := off + n
	for c := chunksIn(off); int64(c)*chunkSize < end; c++ {
		full := min(int64(c+1)*chunkSize, pieceLen)
		if full <= end && !sl.has(c) {
			sl.present[c/64] |= 1 << (c % 64)
			sl.nPresent++
		}
	}
}

// Broken reports that the storage takes nothing any more, as when other apps have filled
// it. Going on would download the same pieces again and again.
func (s *Store) Broken() bool { return s.failed.Load() >= maxFailedWrites }

// 1 MiB of chunks. A single failure can be over at once.
const maxFailedWrites = 64

// piece implements storage.PieceImpl.
type piece struct {
	s     *Store
	index int
	len   int64
}

var _ storage.PieceImpl = piece{}

// WriteAt stores a chunk. S2: chunks that are not wanted, or that have no slot, are
// dropped silently, because an error would make the library stop all downloading.
func (p piece) WriteAt(b []byte, off int64) (int, error) {
	s := p.s
	s.mu.Lock()
	i, ok := s.claimLocked(p.index)
	if !ok || s.slots[i].verified {
		s.mu.Unlock()
		s.discarded.Add(int64(len(b)))
		return len(b), nil
	}
	back, unpin := s.back, s.pinLocked(i)
	s.mu.Unlock()

	err := back.writeAt(b, i, off)
	if err != nil {
		s.failed.Add(1)
	} else {
		s.failed.Store(0)
	}
	stored := unpin(func(sl *slot) {
		if err == nil {
			sl.mark(off, int64(len(b)), p.len)
			s.arrivedLocked()
		}
	})
	if !stored || err != nil {
		// A failed disk write leaves the chunk unmarked. The hash check then fails
		// with an I/O error and the piece is fetched again.
		s.discarded.Add(int64(len(b)))
	}
	return len(b), nil
}

// ReadAt returns stored bytes. S1: bytes that never arrived are an error, not zeros.
func (p piece) ReadAt(b []byte, off int64) (int, error) {
	if off >= p.len {
		return 0, io.EOF
	}
	n := min(int64(len(b)), p.len-off)
	if n == 0 {
		return 0, nil
	}
	s := p.s
	s.mu.Lock()
	i, ok := s.byPiece[p.index]
	if ok {
		for c := int(off / chunkSize); ok && int64(c)*chunkSize < off+n; c++ {
			ok = s.slots[i].has(c)
		}
	}
	if !ok {
		s.mu.Unlock()
		return 0, ErrEvicted
	}
	back, unpin := s.back, s.pinLocked(i)
	s.mu.Unlock()

	err := back.readAt(b[:n], i, off)
	// The slot was pinned, so the bytes are valid even if the piece was evicted
	// during the copy.
	unpin(nil)
	if err != nil {
		return 0, errors.Join(ErrEvicted, err)
	}
	if n < int64(len(b)) {
		return int(n), io.EOF
	}
	return int(n), nil
}

// MarkComplete records a passed hash check. S4: it fails if the data has gone.
func (p piece) MarkComplete() error {
	s := p.s
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.byPiece[p.index]
	if !ok || s.slots[i].nPresent != chunksIn(p.len) {
		return ErrEvicted
	}
	s.slots[i].verified = true
	delete(s.doubtful, p.index)
	s.arrivedLocked()
	s.signal()
	return nil
}

// MarkNotComplete records a failed hash check. The library fetches all chunks again.
func (p piece) MarkNotComplete() error {
	s := p.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if i, ok := s.byPiece[p.index]; ok {
		sl := &s.slots[i]
		if sl.served && !sl.verified {
			s.doubtful[p.index] = struct{}{}
			s.corrupt++
			s.signal()
		}
		sl.verified, sl.served, sl.nPresent = false, false, 0
		clear(sl.present)
	}
	return nil
}

// Completion is always known (S5), so the library never hashes an empty ring.
func (p piece) Completion() storage.Completion {
	return storage.Completion{Ok: true, Complete: p.s.Verified(p.index)}
}
