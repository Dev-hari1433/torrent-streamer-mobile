package session

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/types"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/ringstore"
	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/scheduler"
	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/streamserver"
)

const (
	// anchorReleaseBytes is how much one request must deliver before the player is
	// considered started. It exceeds what loopback socket buffers can absorb from a
	// request that the player has already abandoned.
	anchorReleaseBytes = 8 << 20
	// singlePieceStart is the piece length from which one piece is enough to start.
	singlePieceStart = 32 << 20
	stallAfter       = 2 * time.Second
	// seekGoal is how much the player needs after a jump to go on, for the progress shown.
	seekGoal = 2 << 20
)

// Subtitle is an external subtitle in StreamInfo.
type Subtitle struct {
	FileIndex   int    `json:"fileIndex"`
	URL         string `json:"url"`
	ContentType string `json:"contentType"`
	Name        string `json:"name"`
	Language    string `json:"language"`
}

// StreamInfo is the SelectFile result in CONTRACTS section 1.5.
type StreamInfo struct {
	SessionID   string         `json:"sessionId"`
	URL         string         `json:"url"`
	AuthToken   string         `json:"authToken"`
	ContentType string         `json:"contentType"`
	LengthBytes int64          `json:"lengthBytes"`
	Mode        ringstore.Mode `json:"mode"`
	RingBytes   int64          `json:"ringBytes"`
	SlotCount   int            `json:"slotCount"`
	PieceLength int64          `json:"pieceLength"`
	Subtitles   []Subtitle     `json:"subtitles"`
}

// stream is one selected file.
type stream struct {
	s     *Session
	file  *torrent.File
	plan  ringstore.Plan
	sched *scheduler.Scheduler
	srv   *streamserver.Server
	subs  *subtitles

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	started   atomic.Bool   // the start is over
	focused   atomic.Bool   // the library favours the piece at pos
	readerGen atomic.Uint64 // the newest video request
	openedAt  atomic.Int64  // where that began
	seekFrom  atomic.Int64  // when the jump that is under way began, or 0
	lastSeek  atomic.Int64  // how long the last one took
	pos       atomic.Int64  // next byte of the file to send
	waiting   atomic.Bool   // the newest request is blocked on data
	lastSent  atomic.Int64  // unix nanoseconds
	waitFrom  atomic.Int64  // when the newest request began to wait
	maxWait   atomic.Int64  // the longest wait since the last sample

	mu     sync.Mutex
	update scheduler.Update
}

type libraryPieces struct{ t *torrent.Torrent }

func (l libraryPieces) SetPriority(i int, p types.PiecePriority) {
	if p == types.PiecePriorityNone {
		l.t.DropPiece(i)
		return
	}
	l.t.Piece(i).SetPriority(p)
}
func (l libraryPieces) Refresh(i int) { l.t.Piece(i).UpdateCompletion() }
func (l libraryPieces) Forget(i int)  { l.t.ForgetPiece(i) }
func (l libraryPieces) Hold()         { l.t.HoldRequests() }
func (l libraryPieces) Release()      { l.t.ReleaseRequests() }

// SelectFile starts streaming a file, replacing the current stream if there is one.
func (s *Session) SelectFile(index int, mem ringstore.Memory, freeDisk int64) (*StreamInfo, error) {
	s.ops.Lock()
	defer s.ops.Unlock()
	switch s.State() {
	case SelectingFile, Prebuffering, Streaming, Seeking:
	case Stopping, CleanedUp:
		return nil, Errorf(NoSession, "session has ended")
	default:
		return nil, Errorf(BadState, "metadata is not known yet")
	}
	s.mu.Lock()
	files, pressure := s.files, s.pressure
	s.mu.Unlock()
	if index < 0 || index >= len(files) || files[index].Kind != KindVideo || files[index].Bytes <= 0 {
		return nil, Errorf(BadInput, "file %d is not a playable video", index)
	}
	file := s.t.Files()[index]
	span := ringstore.Range{Begin: file.BeginPieceIndex(), End: file.EndPieceIndex()}
	plan, err := ringstore.NewPlan(file.Length(), s.t.Info().PieceLength, span.End-span.Begin, mem)
	if err != nil {
		return nil, mapRingError(err)
	}
	if plan.Mode == ringstore.ModeDisk && freeDisk < plan.RingBytes() {
		return nil, Errorf(NoSpace, "%d bytes free, %d needed", freeDisk, plan.RingBytes())
	}

	if old := s.current(); old != nil {
		ctx, cancel := context.WithTimeout(context.Background(), stopLimit)
		old.close(ctx)
		cancel()
		s.mu.Lock()
		s.stream = nil
		s.mu.Unlock()
		if err := s.store.Deactivate(stopLimit); err != nil {
			s.cfg.Logger.Warn("old ring not freed", "err", err)
		}
		if !s.state.to(SelectingFile, "RESELECTED") {
			return nil, Errorf(NoSession, "session has ended")
		}
	}

	if err := s.store.Activate(plan, s.cfg.CacheDir); err != nil {
		return nil, mapRingError(err)
	}
	st := &stream{s: s, file: file, plan: plan}
	st.ctx, st.cancel = context.WithCancel(s.ctx)
	st.lastSent.Store(time.Now().UnixNano())
	st.sched = scheduler.New(scheduler.Config{
		Store: s.store, Pieces: libraryPieces{s.t}, Plan: plan, File: span, OnUpdate: st.onUpdate,
	})
	st.subs = newSubtitles(st, subtitlesFor(files[index], files))
	servable := []streamserver.File{{
		Index: index, Name: files[index].Path, Size: file.Length(), Video: true, Open: st.openVideo,
	}}
	st.srv, err = streamserver.Start(s.infohash, append(servable, st.subs.servable()...))
	if err != nil {
		st.cancel()
		_ = s.store.Deactivate(stopLimit)
		return nil, Errorf(Bind, "%v", err)
	}
	if !s.state.to(Prebuffering, "FILE_SELECTED") {
		st.close(context.Background())
		return nil, Errorf(NoSession, "session has ended")
	}
	s.mu.Lock()
	s.stream = st
	s.mu.Unlock()
	st.applyPressure(pressure)
	s.spawn(&st.wg, func() { st.sched.Run(st.ctx) })
	s.spawn(&st.wg, st.subs.run)

	return &StreamInfo{
		URL: st.srv.URL(index), AuthToken: st.srv.Token(),
		ContentType: streamserver.ContentType(files[index].Path), LengthBytes: file.Length(),
		Mode: plan.Mode, RingBytes: plan.RingBytes(), SlotCount: plan.Slots, PieceLength: plan.PieceLength,
		Subtitles: st.subs.describe(st.srv),
	}, nil
}

// close stops serving and scheduling. The ring stays allocated.
func (st *stream) close(ctx context.Context) {
	st.cancel()
	if err := st.srv.Close(ctx); err != nil {
		st.s.cfg.Logger.Warn("server did not close in time")
	}
	st.wg.Wait()
	st.s.t.ClearFocus()
	for i := range st.s.t.NumPieces() {
		if p := st.s.t.Piece(i); p.State().Priority != types.PiecePriorityNone {
			p.SetPriority(types.PiecePriorityNone)
		}
	}
}

func (st *stream) applyPressure(level int) {
	switch {
	case level >= 2:
		st.sched.LimitTrailing(0)
	case level == 1:
		st.sched.LimitTrailing(1)
	default:
		st.sched.LimitTrailing(st.plan.Trailing)
	}
	if level < 2 {
		return
	}
	if n := st.plan.SlotsUnder(level >= 3); st.s.store.Usage().Slots > n {
		st.sched.Shrink(n)
		st.s.cfg.Emit("NOTICE", map[string]any{"code": "RING_SHRUNK"})
	}
}

func (st *stream) pieceAt(off int64) int {
	p, _ := st.locate(off)
	return p
}

// locate returns the piece that holds a byte of the file, and the byte's place in it.
func (st *stream) locate(off int64) (piece int, in int64) {
	abs := st.file.Offset() + off
	return int(abs / st.plan.PieceLength), abs % st.plan.PieceLength
}

// unverified reports whether the player gets bytes before their piece has passed its check. The
// start always waits for the check, so that the player reads the film's structure from good data.
func (st *stream) unverified() bool { return st.started.Load() && st.s.fastSeek.Load() }

func (st *stream) readable(off int64) bool {
	p, in := st.locate(off)
	return st.s.store.Readable(p, in, st.unverified())
}

// refocus points the library at the byte that the player needs next, for as long as its piece is
// not complete.
func (st *stream) refocus() {
	if st.ctx.Err() != nil {
		return
	}
	off := st.pos.Load()
	switch {
	case off < st.file.Length() && !st.s.store.Verified(st.pieceAt(off)):
		st.focused.Store(true)
		st.s.t.SetFocus(st.file.Offset()+off, st.unverified())
	case st.focused.Swap(false):
		st.s.t.ClearFocus()
	}
}

// seekPct is how much of what the player needs next is here.
func (st *stream) seekPct() int {
	from, pos := st.openedAt.Load(), st.pos.Load()
	if pos >= from+seekGoal || pos < from {
		from = pos
	}
	have, need := int64(0), min(seekGoal, st.file.Length()-from)
	if p, _ := st.locate(from); !st.unverified() {
		if st.s.store.Verified(p) || need <= 0 {
			return 100
		}
		return int(min(99, 100*st.s.store.Arrived(p, 0, st.plan.PieceLength)/st.plan.PieceLength))
	}
	if need <= 0 {
		return 100
	}
	for off := from; off < from+need; {
		p, in := st.locate(off)
		n := min(from+need-off, st.plan.PieceLength-in)
		have += st.s.store.Arrived(p, in, n)
		off += n
	}
	return int(100 * have / need)
}

// startPieces is how many verified pieces end prebuffering.
func (st *stream) startPieces(playhead int) int {
	if st.plan.PieceLength >= singlePieceStart || playhead == st.file.EndPieceIndex()-1 {
		return 1
	}
	return 2
}

// onUpdate runs on the scheduler goroutine.
func (st *stream) onUpdate(u scheduler.Update) {
	st.mu.Lock()
	st.update = u
	st.mu.Unlock()
	if st.s.store.TakeCorrupt() > 0 {
		// The player holds wrong bytes. The app makes it read them again.
		st.s.cfg.Emit("NOTICE", map[string]any{"code": "BAD_DATA"})
	}
	switch st.s.State() {
	case Prebuffering:
		if u.Verified >= st.startPieces(u.Piece) && st.s.state.to(Streaming, "PLAYHEAD_READY") {
			st.started.Store(true)
			st.subs.streamingStarted()
		}
	case Seeking:
		// A pass that began before the seek still describes the old position.
		if u.BlockingVerified && u.Blocking == st.pieceAt(st.pos.Load()) {
			st.s.state.to(Streaming, "SEEK_READY")
		}
	}
}

func (st *stream) lastUpdate() scheduler.Update {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.update
}

// videoReader feeds one HTTP request, straight from the ring.
type videoReader struct {
	st   *stream
	ctx  context.Context
	gen  uint64
	pos  int64
	sent int64
}

func (st *stream) openVideo(ctx context.Context, off int64) (io.ReadCloser, error) {
	v := &videoReader{st: st, ctx: ctx, gen: st.readerGen.Add(1), pos: off}
	st.openedAt.Store(off)
	st.pos.Store(off)
	if !st.readable(off) {
		st.refocus() // Before the window moves, so that its requests go to the right peers.
		if st.s.state.to(Seeking, "RANGE_OUTSIDE_RING") || st.s.State() == Seeking {
			st.seekFrom.Store(time.Now().UnixNano())
			st.sched.Wake() // The piece may have been verified in between.
		}
	}
	v.report()
	return v, nil
}

func (v *videoReader) newest() bool { return v.st.readerGen.Load() == v.gen }

func (v *videoReader) report() {
	if v.newest() {
		v.st.pos.Store(v.pos)
		v.st.sched.SetPosition(v.st.pieceAt(v.pos))
	}
}

func (v *videoReader) Read(b []byte) (int, error) {
	st := v.st
	v.report()
	if v.newest() {
		st.waitFrom.Store(time.Now().UnixNano())
		st.waiting.Store(true)
	}
	if v.pos >= st.file.Length() {
		return 0, io.EOF
	}
	p, in := st.locate(v.pos)
	b = b[:min(int64(len(b)), st.plan.PieceLength-in, st.file.Length()-v.pos)]
	for {
		arrival := st.s.store.Arrival()
		n, err := st.s.store.Read(p, b, in, st.unverified())
		if n > 0 {
			v.pos += int64(n)
			v.sent += int64(n)
			if v.newest() {
				now := time.Now().UnixNano()
				st.waiting.Store(false)
				st.lastSent.Store(now)
				if from := st.seekFrom.Swap(0); from != 0 {
					st.lastSeek.Store(now - from)
				}
				if st.s.State() == Seeking {
					st.s.state.to(Streaming, "SEEK_READY")
				}
				if w := now - st.waitFrom.Load(); w > st.maxWait.Load() {
					st.maxWait.Store(w)
				}
				if v.sent >= anchorReleaseBytes {
					st.sched.ReleaseAnchor()
				}
			}
			return n, nil
		}
		if err != nil {
			st.s.cfg.Logger.Warn("ring not readable", "err", err)
			return 0, err
		}
		// The request lives until the player or the session ends it.
		select {
		case <-v.ctx.Done():
			return 0, v.ctx.Err()
		case <-arrival:
		}
	}
}

// takeWait returns the longest time that the player waited for data since the last call.
func (st *stream) takeWait(now time.Time) time.Duration {
	w := time.Duration(st.maxWait.Swap(0))
	if st.waiting.Load() {
		w = max(w, now.Sub(time.Unix(0, st.waitFrom.Load())))
	}
	return w
}

func (v *videoReader) Close() error {
	if v.newest() {
		v.st.waiting.Store(false)
	}
	return nil
}
