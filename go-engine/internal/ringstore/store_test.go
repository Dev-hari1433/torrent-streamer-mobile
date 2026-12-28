package ringstore

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/anacrolix/torrent/storage"
	"golang.org/x/sys/unix"
)

func plan(mode Mode, pl int64, n int) Plan {
	return Plan{Mode: mode, PieceLength: pl, Slots: n, Trailing: 1, Anchor: 1, Spare: 1}
}

func open(t *testing.T, p Plan) *Store {
	t.Helper()
	s := New()
	if err := s.Activate(p, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Deactivate(time.Second); err != nil {
			t.Error(err)
		}
	})
	return s
}

func fill(t *testing.T, p piece, v byte) {
	t.Helper()
	for off := int64(0); off < p.len; off += chunkSize {
		write(t, p, off, bytes.Repeat([]byte{v}, int(min(chunkSize, p.len-off))))
	}
}

func write(t *testing.T, p piece, off int64, b []byte) {
	t.Helper()
	if n, err := p.WriteAt(b, off); n != len(b) || err != nil {
		t.Fatalf("WriteAt = %d, %v", n, err)
	}
}

func eachMode(t *testing.T, f func(*testing.T, Mode)) {
	for _, m := range []Mode{ModeRAM, ModeDisk} {
		t.Run(string(m), func(t *testing.T) { f(t, m) })
	}
}

func TestRoundTripAndEviction(t *testing.T) {
	eachMode(t, func(t *testing.T, m Mode) {
		const pl = 100_000 // Neither chunk nor page aligned.
		s := open(t, plan(m, pl, 5))
		s.SetWindow([]Range{{0, 4}})
		for i := range 4 {
			p := piece{s, i, pl}
			fill(t, p, byte(i+1))
			if err := p.MarkComplete(); err != nil {
				t.Fatal(err)
			}
		}
		s.SetWindow([]Range{{2, 6}})
		if got := s.TakeEvicted(); len(got) != 2 || got[0] != 0 || got[1] != 1 {
			t.Errorf("evicted %v", got)
		}
		b := make([]byte, pl)
		if n, err := (piece{s, 3, pl}).ReadAt(b, 0); n != pl || err != nil || !bytes.Equal(b, bytes.Repeat([]byte{4}, pl)) {
			t.Errorf("kept piece: %d %v", n, err)
		}
		if n, err := (piece{s, 3, pl}).ReadAt(b, pl-10); n != 10 || err != io.EOF {
			t.Errorf("read past end: %d %v", n, err)
		}
		if _, err := (piece{s, 0, pl}).ReadAt(b, 0); !errors.Is(err, ErrEvicted) {
			t.Errorf("evicted piece: %v", err)
		}
	})
}

func TestS1UnwrittenBytesAreAnError(t *testing.T) {
	eachMode(t, func(t *testing.T, m Mode) {
		s := open(t, plan(m, 4*chunkSize, 5))
		s.SetWindow([]Range{{0, 4}})
		p := piece{s, 0, 4 * chunkSize}
		write(t, p, 0, make([]byte, chunkSize))
		write(t, p, 2*chunkSize, make([]byte, chunkSize))
		b := make([]byte, chunkSize)
		for off, want := range map[int64]bool{0: true, chunkSize: false, 2 * chunkSize: true, chunkSize / 2: true, 3 * chunkSize: false} {
			n, err := p.ReadAt(b[:chunkSize/2], off)
			if ok := err == nil && n > 0; ok != want {
				t.Errorf("offset %d: ok=%v err=%v", off, ok, err)
			}
			if errors.Is(err, io.EOF) {
				t.Errorf("offset %d: EOF would mark the piece lost", off)
			}
		}
		// Reused slots must not remember earlier chunks.
		fill(t, p, 9)
		s.SetWindow([]Range{{10, 14}})
		q := piece{s, 10, 4 * chunkSize}
		write(t, q, 0, make([]byte, chunkSize))
		if _, err := q.ReadAt(b, chunkSize); !errors.Is(err, ErrEvicted) {
			t.Errorf("stale chunk served: %v", err)
		}
	})
}

func TestS2UnwantedWritesSucceedSilently(t *testing.T) {
	s := open(t, plan(ModeRAM, chunkSize, 5))
	s.SetWindow([]Range{{0, 9}}) // More pieces than slots: the last ones find no room.
	for i := range 9 {
		fill(t, piece{s, i, chunkSize}, 1)
	}
	fill(t, piece{s, 50, chunkSize}, 1)
	if u := s.Usage(); u.Used != 5 || u.DiscardedBytes != 5*chunkSize {
		t.Errorf("usage %+v", u)
	}
	inactive := New()
	fill(t, piece{inactive, 0, chunkSize}, 1)
}

func TestS3EvictionsAreReported(t *testing.T) {
	s := open(t, plan(ModeRAM, chunkSize, 5))
	s.SetWindow([]Range{{0, 4}})
	fill(t, piece{s, 0, chunkSize}, 1)
	s.SetWindow([]Range{{1, 5}})
	select {
	case <-s.Changes():
	default:
		t.Fatal("no signal")
	}
	if got := s.TakeEvicted(); len(got) != 1 || got[0] != 0 {
		t.Errorf("evicted %v", got)
	}
	if got := s.TakeEvicted(); len(got) != 0 {
		t.Errorf("reported twice: %v", got)
	}
}

func TestS4MarkCompleteNeedsData(t *testing.T) {
	s := open(t, plan(ModeRAM, 2*chunkSize, 5))
	s.SetWindow([]Range{{0, 4}})
	p := piece{s, 0, 2 * chunkSize}
	if p.MarkComplete() == nil {
		t.Error("absent piece marked complete")
	}
	write(t, p, 0, make([]byte, chunkSize))
	if p.MarkComplete() == nil {
		t.Error("half a piece marked complete")
	}
	fill(t, p, 1)
	if err := p.MarkComplete(); err != nil {
		t.Error(err)
	}
	s.SetWindow([]Range{{1, 5}})
	if p.MarkComplete() == nil {
		t.Error("evicted piece marked complete")
	}
}

func TestS5CompletionIsAlwaysKnown(t *testing.T) {
	s := New()
	p := piece{s, 0, chunkSize}
	want := func(when string, complete bool) {
		t.Helper()
		if c := p.Completion(); c != (storage.Completion{Ok: true, Complete: complete}) {
			t.Errorf("%s: %+v", when, c)
		}
	}
	want("inactive", false)
	if err := s.Activate(plan(ModeRAM, chunkSize, 5), ""); err != nil {
		t.Fatal(err)
	}
	s.SetWindow([]Range{{0, 4}})
	fill(t, p, 1)
	want("unverified", false)
	p.MarkComplete()
	want("verified", true)
	p.MarkNotComplete()
	want("failed", false)
	if err := s.Deactivate(time.Second); err != nil {
		t.Fatal(err)
	}
	want("deactivated", false)
}

func TestS7CapacityExcludesTrailing(t *testing.T) {
	s := New()
	ti, _ := s.OpenTorrent(t.Context(), nil, [20]byte{})
	capacity := func() int64 {
		c, capped := (*ti.Capacity)()
		if !capped {
			t.Fatal("uncapped")
		}
		return c / chunkSize
	}
	if capacity() != 0 {
		t.Error("inactive store has capacity")
	}
	s.Activate(plan(ModeRAM, chunkSize, 16), "")
	defer s.Deactivate(time.Second)
	if capacity() != 15 {
		t.Errorf("capacity %d", capacity())
	}
	s.SetTrailing(0)
	if capacity() != 16 {
		t.Errorf("without trailing %d", capacity())
	}
	s.SetWindow([]Range{{0, 4}})
	s.Shrink(5)
	if capacity() != 4 {
		t.Errorf("shrunk %d", capacity())
	}
	// It is called under the client's lock, so it must not wait for the store's.
	s.mu.Lock()
	defer s.mu.Unlock()
	done := make(chan struct{})
	go func() { (*ti.Capacity)(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Capacity takes the store lock")
	}
}

func TestShrinkKeepsWindow(t *testing.T) {
	eachMode(t, func(t *testing.T, m Mode) {
		s := open(t, plan(m, 2*chunkSize, 12))
		s.SetWindow([]Range{{0, 12}})
		for i := range 12 {
			fill(t, piece{s, i, 2 * chunkSize}, byte(i))
		}
		s.SetWindow([]Range{{4, 8}})
		s.Shrink(5)
		b := make([]byte, 2*chunkSize)
		for i := 4; i < 8; i++ {
			if _, err := (piece{s, i, 2 * chunkSize}).ReadAt(b, 0); err != nil || b[0] != byte(i) {
				t.Errorf("piece %d: %v", i, err)
			}
		}
		s.SetWindow([]Range{{20, 40}})
		for i := 20; i < 40; i++ {
			fill(t, piece{s, i, 2 * chunkSize}, 1)
		}
		if u := s.Usage(); u.Used != 5 || u.Slots != 5 {
			t.Errorf("usage %+v", u)
		}
	})
}

// slowBacking blocks reads until released.
type slowBacking struct {
	backing
	entered, gate chan struct{}
	closed        bool
}

func (b *slowBacking) readAt(p []byte, slot int, off int64) error {
	b.entered <- struct{}{}
	<-b.gate
	if b.closed {
		panic("read after unmap")
	}
	return b.backing.readAt(p, slot, off)
}
func (b *slowBacking) close() error { b.closed = true; return b.backing.close() }

func slowStore(t *testing.T) (*Store, *slowBacking, chan error, []byte) {
	s := New()
	if err := s.Activate(plan(ModeRAM, chunkSize, 5), ""); err != nil {
		t.Fatal(err)
	}
	s.SetWindow([]Range{{0, 4}})
	fill(t, piece{s, 0, chunkSize}, 7)
	slow := &slowBacking{backing: s.back, entered: make(chan struct{}), gate: make(chan struct{})}
	s.back = slow
	b, done := make([]byte, chunkSize), make(chan error, 1)
	go func() {
		_, err := piece{s, 0, chunkSize}.ReadAt(b, 0)
		done <- err
	}()
	<-slow.entered
	return s, slow, done, b
}

func TestPinnedSlotIsNotReused(t *testing.T) {
	s, slow, done, b := slowStore(t)
	s.SetWindow([]Range{{1, 9}})
	for i := 1; i < 9; i++ {
		fill(t, piece{s, i, chunkSize}, byte(100+i))
	}
	if u := s.Usage(); u.Used != 4 {
		t.Errorf("pinned slot was reused: %+v", u)
	}
	close(slow.gate)
	if err := <-done; err != nil || b[0] != 7 {
		t.Errorf("read %v %v", b[0], err)
	}
	fill(t, piece{s, 5, chunkSize}, 1)
	if u := s.Usage(); u.Used != 5 {
		t.Errorf("slot not freed: %+v", u)
	}
	if err := s.Deactivate(time.Second); err != nil {
		t.Error(err)
	}
}

func TestDeactivateWaitsForReaders(t *testing.T) {
	s, slow, done, _ := slowStore(t)
	time.AfterFunc(50*time.Millisecond, func() { close(slow.gate) })
	if err := s.Deactivate(5 * time.Second); err != nil {
		t.Error(err)
	}
	if err := <-done; err != nil {
		t.Error(err)
	}
	if !slow.closed {
		t.Error("ring not unmapped")
	}
}

func TestDeactivateLeaksRatherThanCrash(t *testing.T) {
	s, slow, done, _ := slowStore(t)
	if err := s.Deactivate(20 * time.Millisecond); !errors.Is(err, ErrLeaked) {
		t.Fatal(err)
	}
	if err := s.Activate(plan(ModeRAM, chunkSize, 5), ""); err != nil {
		t.Fatal(err)
	}
	close(slow.gate)
	<-done // The late reader must not disturb the new ring.
	if s.pins != 0 || slow.closed {
		t.Errorf("pins %d closed %v", s.pins, slow.closed)
	}
	if err := s.Deactivate(time.Second); err != nil {
		t.Error(err)
	}
}

func TestDiskRingIsUnlinkedAndBounded(t *testing.T) {
	dir := t.TempDir()
	s := New()
	p := plan(ModeDisk, mib, 7)
	if err := s.Activate(p, dir); err != nil {
		t.Fatal(err)
	}
	if e, err := os.ReadDir(filepath.Join(dir, CacheDirName)); err != nil || len(e) != 0 {
		t.Errorf("ring file is visible: %v %v", e, err)
	}
	for w := 0; w < 40; w++ {
		s.SetWindow([]Range{{w, w + 6}})
		fill(t, piece{s, w, mib}, byte(w))
	}
	var st unix.Stat_t
	if err := unix.Fstat(int(s.back.(*diskBacking).f.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	if st.Nlink != 0 || st.Size != 7*mib || st.Blocks*512 > 7*mib+mib {
		t.Errorf("links %d size %d blocks %d", st.Nlink, st.Size, st.Blocks)
	}
	if err := s.Deactivate(time.Second); err != nil {
		t.Error(err)
	}
}

func TestDiskReservation(t *testing.T) {
	fail := func(e error) fallocateFunc { return func(int, uint32, int64, int64) error { return e } }
	b, err := newDiskBacking(t.TempDir(), mib, 250, fail(unix.EOPNOTSUPP))
	if err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	unix.Fstat(int(b.f.Fd()), &st)
	if st.Size != 250*mib || st.Blocks != 0 {
		t.Errorf("fallback is not sparse: size %d blocks %d", st.Size, st.Blocks)
	}
	b.close()
	if _, err := newDiskBacking(t.TempDir(), mib, 250, fail(unix.ENOSPC)); !errors.Is(err, ErrNoSpace) {
		t.Errorf("full disk: %v", err)
	}
	if _, err := newDiskBacking(t.TempDir(), 1<<40, 1<<10, fail(unix.EOPNOTSUPP)); !errors.Is(err, ErrNoSpace) {
		t.Errorf("fallback on a full disk: %v", err)
	}
}

func TestCleanStaleCache(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, CacheDirName, "deep", "ring")
	os.MkdirAll(filepath.Dir(stale), 0o700)
	os.WriteFile(stale, []byte("x"), 0o600)
	other := filepath.Join(dir, "keep")
	os.WriteFile(other, nil, 0o600)
	for range 2 {
		if err := CleanStaleCache(dir); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, CacheDirName)); !os.IsNotExist(err) {
		t.Error("ring directory survived")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("unrelated file removed")
	}
	if CleanStaleCache("") == nil {
		t.Error("empty path accepted")
	}
}

// Many goroutines read, write and evict while the window slides. Every successful read
// must return the piece's own bytes.
func TestConcurrentSliding(t *testing.T) {
	eachMode(t, func(t *testing.T, m Mode) {
		for _, pl := range []int64{32 * kib, mib} {
			s := New()
			if err := s.Activate(plan(m, pl, 8), t.TempDir()); err != nil {
				t.Fatal(err)
			}
			stop := make(chan struct{})
			var wg sync.WaitGroup
			for g := range 6 {
				wg.Go(func() {
					r := rand.New(rand.NewPCG(uint64(g), 1))
					b := make([]byte, chunkSize)
					for {
						select {
						case <-stop:
							return
						default:
						}
						p := piece{s, r.IntN(40), pl}
						off := r.Int64N(pl/chunkSize) * chunkSize
						if g%2 == 0 {
							p.WriteAt(bytes.Repeat([]byte{byte(p.index)}, chunkSize), off)
						} else if _, err := p.ReadAt(b, off); err == nil && bytes.Count(b, []byte{byte(p.index)}) != chunkSize {
							t.Errorf("piece %d holds foreign bytes", p.index)
							return
						}
					}
				})
			}
			for i := range 400 {
				w := i % 34
				s.SetWindow([]Range{{w, w + 6}})
				s.TakeEvicted()
				time.Sleep(time.Millisecond)
			}
			if err := s.Deactivate(5 * time.Second); err != nil {
				t.Error(err)
			}
			if u := s.Usage(); u.MaxUsed > 8 {
				t.Errorf("%d slots used", u.MaxUsed)
			}
			close(stop)
			wg.Wait()
		}
	})
}

func arrived(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func TestReadBeforeTheCheck(t *testing.T) {
	eachMode(t, func(t *testing.T, m Mode) {
		const pl = 100_000
		s := open(t, plan(m, pl, 5))
		s.SetWindow([]Range{{0, 4}})
		p, buf := piece{s, 1, pl}, make([]byte, pl)
		read := func(off int64, unverified bool, want int) {
			t.Helper()
			if n, err := s.Read(1, buf[off:], off, unverified); n != want || err != nil {
				t.Errorf("Read at %d = %d, %v, want %d", off, n, err, want)
			}
		}
		news := s.Arrival()
		read(0, true, 0)
		write(t, p, 2*chunkSize, bytes.Repeat([]byte{7}, chunkSize))
		if !arrived(news) {
			t.Error("a waiting reader did not hear of the block")
		}
		read(0, true, 0)
		read(2*chunkSize+100, true, chunkSize-100)
		if buf[2*chunkSize+100] != 7 {
			t.Error("wrong bytes")
		}
		read(2*chunkSize, false, 0)
		if got := s.Arrived(1, 2*chunkSize-10, pl-2*chunkSize); got != chunkSize {
			t.Errorf("%d bytes arrived", got)
		}
		fill(t, p, 7)
		if err := p.MarkComplete(); err != nil {
			t.Fatal(err)
		}
		read(100, false, pl-100)
		if s.TakeCorrupt() != 0 {
			t.Error("a good piece counts as corrupt")
		}
	})
}

func TestCorruptBytesAreNotTrustedTwice(t *testing.T) {
	const pl = 4 * chunkSize
	s := open(t, plan(ModeRAM, pl, 6))
	s.SetWindow([]Range{{0, 5}})
	buf := make([]byte, chunkSize)
	fail := func(i int, served bool) piece {
		t.Helper()
		p := piece{s, i, pl}
		fill(t, p, 1)
		if served {
			if n, _ := s.Read(i, buf, 0, true); n == 0 {
				t.Fatal("nothing to read")
			}
		}
		if err := p.MarkNotComplete(); err != nil {
			t.Fatal(err)
		}
		fill(t, p, 2)
		return p
	}
	fail(0, false)
	if s.TakeCorrupt() != 0 || !s.Readable(0, 0, true) {
		t.Error("nobody got bytes of piece 0, so nothing happened")
	}
	bad := fail(1, true)
	if s.TakeCorrupt() != 1 || s.TakeCorrupt() != 0 {
		t.Error("the failure must be told once")
	}
	if s.Readable(1, 0, true) || !s.Readable(0, 0, true) {
		t.Error("only piece 1 has to wait for its check now")
	}
	if err := bad.MarkComplete(); err != nil || !s.Readable(1, 0, true) {
		t.Errorf("a good piece is still refused: %v", err)
	}
	fail(2, true)
	fail(3, true)
	if s.Readable(0, 0, true) {
		t.Error("after two failures everything has to wait for its check")
	}
}
