// Package scheduler decides which pieces the torrent library downloads and which the
// ring keeps. One goroutine owns every priority change and eviction.
//
// See docs/ARCHITECTURE.md sections 5.7 and 6.
package scheduler

import (
	"context"
	"sync"

	"github.com/anacrolix/torrent/types"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/ringstore"
)

// Pieces is the part of the torrent library that the scheduler drives. Its methods
// take the client's lock, so they are never called with a store or scheduler lock held.
type Pieces interface {
	SetPriority(piece int, p types.PiecePriority)
	// Refresh makes the library read the piece's completion from the store again (S3).
	Refresh(piece int)
	// Forget makes the library fetch every block of a piece. It otherwise takes blocks for
	// present that came before the piece left the ring.
	Forget(piece int)
	// Hold and Release enclose a pass, so that all its changes take effect together.
	Hold()
	Release()
}

// Update describes the window after a pass.
type Update struct {
	Piece int // playhead piece
	// Window is every piece kept around the playhead, including the trailing part.
	Window ringstore.Range
	// Verified counts complete pieces in a row from the playhead.
	Verified int
	// Blocking is the piece the player asked for. It differs from Piece only while the
	// player reads the end of the file during startup.
	Blocking         int
	BlockingVerified bool
	// Starting is true while the tail anchor is held.
	Starting bool
}

// Config describes one file's stream.
type Config struct {
	Store  *ringstore.Store
	Pieces Pieces
	Plan   ringstore.Plan
	File   ringstore.Range // pieces that the file touches
	// OnUpdate runs on the scheduler goroutine after each pass. It must not block.
	OnUpdate func(Update)
}

// Scheduler slides the window. All methods are safe for concurrent use and never block.
type Scheduler struct {
	cfg  Config
	wake chan struct{}

	mu       sync.Mutex // guards the requested state below; a leaf lock
	pos      int
	starting bool
	aux      int // piece borrowed for a subtitle, or -1
	trailing int // limit on the trailing window
	shrinkTo int

	// Owned by the Run goroutine.
	plan   ringstore.Plan
	center int // playhead piece of the main window
	prios  map[int]types.PiecePriority
	pin    int // the piece with the file's index, or -1
}

// New returns a scheduler positioned at the start of the file.
func New(cfg Config) *Scheduler {
	return &Scheduler{
		cfg: cfg, wake: make(chan struct{}, 1),
		pos: cfg.File.Begin, starting: cfg.Plan.Anchor > 0, aux: -1,
		trailing: cfg.Plan.Trailing, plan: cfg.Plan, center: cfg.File.Begin,
		prios: map[int]types.PiecePriority{}, pin: -1,
	}
}

func (s *Scheduler) set(f func() bool) {
	s.mu.Lock()
	changed := f()
	s.mu.Unlock()
	if changed {
		s.Wake()
	}
}

// Wake asks for another pass, for example because a piece was verified.
func (s *Scheduler) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// SetPosition moves the playhead. Only the latest value matters, so fast scrubbing
// cannot build a queue.
func (s *Scheduler) SetPosition(piece int) {
	piece = min(max(piece, s.cfg.File.Begin), s.cfg.File.End-1)
	s.set(func() bool { c := s.pos != piece; s.pos = piece; return c })
}

// ReleaseAnchor ends the starting phase and gives the anchor's slots to the window.
func (s *Scheduler) ReleaseAnchor() {
	s.set(func() bool { c := s.starting; s.starting = false; return c })
}

// Borrow keeps one extra piece, which may be outside the file, until Return.
func (s *Scheduler) Borrow(piece int) {
	s.set(func() bool { c := s.aux != piece; s.aux = piece; return c })
}

// Return gives back the borrowed slot.
func (s *Scheduler) Return() { s.Borrow(-1) }

// LimitTrailing caps the trailing window under memory pressure.
func (s *Scheduler) LimitTrailing(n int) {
	s.set(func() bool { c := s.trailing != n; s.trailing = n; return c })
}

// Shrink permanently reduces the ring to n slots.
func (s *Scheduler) Shrink(n int) {
	s.set(func() bool { c := s.shrinkTo != n; s.shrinkTo = n; return c })
}

// Run drives the window until ctx ends.
func (s *Scheduler) Run(ctx context.Context) {
	s.Wake()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-s.cfg.Store.Changes():
		}
		s.pass()
	}
}

// layout is the set of pieces to keep. Trailing pieces are kept but not wanted.
type layout struct {
	trailing, forward ringstore.Range
	extra             []ringstore.Range // anchor, index and borrowed piece
	blocking          int
}

func (l layout) keep() []ringstore.Range {
	return append([]ringstore.Range{l.trailing, l.forward}, l.extra...)
}

// arrange lays the window around pos. center is the window's previous playhead piece.
// It returns the layout and the new center.
func arrange(plan ringstore.Plan, file ringstore.Range, pos int, starting bool, aux, pin, trailingLimit, center int) (layout, int) {
	if plan.WholeFile {
		l := layout{forward: file, trailing: ringstore.Range{Begin: file.Begin, End: file.Begin}, blocking: pos}
		if aux >= 0 {
			l.extra = []ringstore.Range{{Begin: aux, End: aux + 1}}
		}
		return l, pos
	}
	anchor := ringstore.Range{Begin: file.End, End: file.End}
	if starting {
		anchor.Begin = max(file.Begin, file.End-plan.Anchor)
	}
	blocking := pos
	if starting && anchor.Contains(pos) {
		// The player is reading the index at the end of the file and will come back.
		// Moving the window would throw the head away.
		pos = center
	}
	reserved := anchor.End - anchor.Begin
	if aux >= 0 && !anchor.Contains(aux) {
		reserved++
	}
	if plan.Slots <= ringstore.MinSlots || pin == aux || anchor.Contains(pin) {
		pin = -1
	}
	if pin >= 0 {
		reserved++
	}
	plan.Trailing = min(plan.Trailing, trailingLimit)
	l := layout{
		trailing: ringstore.Range{Begin: max(file.Begin, pos-plan.Trailing), End: pos},
		forward:  ringstore.Range{Begin: pos, End: min(file.End, pos+plan.Forward(reserved))},
		blocking: blocking,
	}
	if reserved > 0 {
		l.extra = append(l.extra, anchor)
	}
	if aux >= 0 {
		l.extra = append(l.extra, ringstore.Range{Begin: aux, End: aux + 1})
	}
	if pin >= 0 {
		l.extra = append(l.extra, ringstore.Range{Begin: pin, End: pin + 1})
	}
	return l, pos
}

// hurryBytes is how much after the playhead gets the band whose late blocks are requested again
// from faster peers.
const hurryBytes = 16 << 20

// priorities assigns the bands of ARCHITECTURE section 6. The library orders pieces of
// equal priority by rarity, so narrow bands near the playhead keep downloads in order.
func priorities(l layout, pieceLength int64, verified func(int) bool) map[int]types.PiecePriority {
	out := map[int]types.PiecePriority{}
	for _, r := range l.extra {
		for p := r.Begin; p < r.End; p++ {
			out[p] = types.PiecePriorityReadahead
		}
	}
	start := l.forward.Begin
	if l.forward.Contains(l.blocking) {
		start = l.blocking
	} else {
		out[l.blocking] = types.PiecePriorityNow
	}
	near := max(2, min(int(hurryBytes/pieceLength), (l.forward.End-start)/4))
	middle := near + 1 + (l.forward.End-start)/4
	n := 0
	for p := start; p < l.forward.End; p++ {
		if verified(p) {
			out[p] = types.PiecePriorityNormal
			continue
		}
		prio := types.PiecePriorityNormal
		switch {
		case n == 0 && start == l.blocking:
			prio = types.PiecePriorityNow
		case n <= 1:
			prio = types.PiecePriorityNext
		case n <= near:
			prio = types.PiecePriorityReadahead
		case n < middle:
			prio = types.PiecePriorityHigh
		}
		out[p] = max(prio, out[p])
		n++
	}
	for p := l.forward.Begin; p < start; p++ {
		out[p] = types.PiecePriorityNormal
	}
	return out
}

func (s *Scheduler) pass() {
	s.mu.Lock()
	pos, starting, aux, trailing, shrinkTo := s.pos, s.starting, s.aux, s.trailing, s.shrinkTo
	s.mu.Unlock()

	shrink := shrinkTo > 0 && shrinkTo < s.plan.Slots
	if shrink {
		s.plan = s.plan.WithSlots(shrinkTo)
	}
	if s.pin < 0 && starting && !s.plan.WholeFile && pos >= max(s.cfg.File.Begin+1, s.cfg.File.End-s.plan.Anchor) {
		// The player reads the index at the end of the film. It may want it again at every jump.
		s.pin = pos
	}
	l, center := arrange(s.plan, s.cfg.File, pos, starting, aux, s.pin, trailing, s.center)
	next := priorities(l, s.plan.PieceLength, s.cfg.Store.Verified)

	s.cfg.Pieces.Hold()
	// 1. Stop requesting pieces that leave, before their slots go.
	for p := range s.prios {
		if _, ok := next[p]; !ok {
			s.cfg.Pieces.SetPriority(p, types.PiecePriorityNone)
			delete(s.prios, p)
		}
	}
	// 2. Evict, and tell the library (S3).
	s.cfg.Store.SetWindow(l.keep())
	if shrink {
		s.cfg.Store.Shrink(shrinkTo)
	}
	if !s.plan.WholeFile {
		s.cfg.Store.SetTrailing(min(s.plan.Trailing, trailing))
	}
	for _, p := range s.cfg.Store.TakeEvicted() {
		s.cfg.Pieces.Refresh(p)
	}
	// 3. Request what is new.
	for p, prio := range next {
		old, known := s.prios[p]
		if !known && !s.cfg.Store.Status(ringstore.Range{Begin: p, End: p + 1})[0].Present {
			s.cfg.Pieces.Forget(p)
		}
		if old != prio {
			s.cfg.Pieces.SetPriority(p, prio)
			s.prios[p] = prio
		}
	}
	s.cfg.Pieces.Release()
	s.center = center
	if s.cfg.OnUpdate != nil {
		u := Update{Piece: center, Window: ringstore.Range{Begin: l.trailing.Begin, End: l.forward.End}, Blocking: l.blocking, BlockingVerified: s.cfg.Store.Verified(l.blocking), Starting: starting}
		for p := center; p < l.forward.End && s.cfg.Store.Verified(p); p++ {
			u.Verified++
		}
		s.cfg.OnUpdate(u)
	}
}
