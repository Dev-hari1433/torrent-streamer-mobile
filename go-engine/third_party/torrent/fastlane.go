package torrent

// Not part of the upstream library. See ../torrent.patch and PATCHES.md.
//
// After a jump, a stream waits for one block. Upstream spreads the piece with that block over all
// connections, keeps asking for the pieces of the old position, and asks for a block again only
// once somebody else gives it up. This file adds a focus: the piece that the reader waits for goes
// to the fastest connections only, from the reader's block onwards, and blocks that are late are
// requested from several connections at once.

import (
	"cmp"
	"slices"
	"time"

	g "github.com/anacrolix/generics"
)

const (
	// The lane is the fastest connections that together have this share of the speed of all.
	laneShare = 0.75
	minLane   = 4
	// How long to keep a lane before looking at the speeds again.
	laneTime = 50 * time.Millisecond
	// A connection that owes us blocks and sent nothing for this long, on top of its latency, is
	// not fast any more, whatever it did before.
	silence = 500 * time.Millisecond

	// The blocks that the reader needs first. The fastest connections share them in turns, so that
	// they arrive at the speed of all of those together.
	urgentBlocks = 256
	turnBlocks   = 8

	// Blocks that take longer than this may be requested from another connection as well.
	copyAfter = 400 * time.Millisecond
	// So many connections at most have a request for the same block, and only this many of the
	// fastest make such requests.
	maxCopies   = 3
	copyingLane = 5
	// Copies must save at least this much time, or they are only a waste.
	copyGain = 20 * time.Millisecond

	peerUpdateRequestsFocusReason updateRequestReason = "Torrent focus"
)

type focus struct {
	on    bool
	piece pieceIndex
	first RequestIndex
	// Where the last jump led.
	jump RequestIndex
	// The reader soon needs the next piece too.
	next bool
	// The reader takes blocks before their piece is checked, so blocks before first can wait.
	unverified bool

	lane      []*PeerConn // The fastest first.
	lanePiece pieceIndex
	laneAt    time.Time
}

// SetFocus names the byte that a reader waits for. unverified means that the reader does not wait
// for the whole piece.
func (t *Torrent) SetFocus(offset int64, unverified bool) {
	t.lockDomain()
	defer t.unlockDomain()
	if t.closed.IsSet() || !t.haveInfo() {
		return
	}
	req, ok := t.offsetRequest(offset)
	if !ok {
		return
	}
	piece := pieceIndex(req.Index)
	first := t.requestIndexFromRequest(req)
	inPiece := first - t.pieceRequestIndexBegin(piece)
	f := &t.focus
	if !f.on && f.piece+1 != piece || f.on && (first < f.first || first >= f.first+2*urgentBlocks) {
		f.jump = first
	}
	f.on, f.piece, f.first, f.unverified = true, piece, first, unverified
	f.next = piece+1 < t.numPieces() && inPiece*4 >= t.pieceNumChunks(piece)*3
}

// ClearFocus ends what SetFocus began.
func (t *Torrent) ClearFocus() {
	t.lockDomain()
	defer t.unlockDomain()
	t.focus.on = false
	t.focus.lane = nil
}

// HoldRequests keeps connections from making requests until ReleaseRequests, so that a change of
// many priorities has its effect at once. Otherwise room that is made by giving up one old piece
// would go to the next old piece.
func (t *Torrent) HoldRequests() {
	t.lockDomain()
	defer t.unlockDomain()
	t.holdRequests = true
}

func (t *Torrent) ReleaseRequests() {
	t.lockDomain()
	defer t.unlockDomain()
	t.holdRequests = false
	if t.closed.IsSet() {
		return
	}
	for c := range t.conns {
		c.needRequestUpdate = ""
		if c.wireState.Interested() && !c.isLowOnRequests() {
			continue // It has no room for more.
		}
		c.onNeedUpdateRequests(peerUpdateRequestsFocusReason)
	}
}

// DropPiece takes the priority of a piece away and cancels every request for it. Upstream lets
// such requests run, so peers go on sending what nobody wants.
func (t *Torrent) DropPiece(piece int) {
	t.Piece(piece).SetPriority(PiecePriorityNone)
	t.lockDomain()
	defer t.unlockDomain()
	if !t.closed.IsSet() && t.piece(piece).purePriority() == PiecePriorityNone {
		t.cancelRequestsForPiece(piece)
	}
}

// Whether the connection answers. One that went silent has to deliver a block to count again.
func (p *PeerConn) responsive(now time.Time) bool {
	pl := &p.pipeline
	if !pl.silent && p.wireState.NumRequests() > 0 {
		since := pl.busySince
		if pl.lastBlock.After(since) {
			since = pl.lastBlock
		}
		pl.silent = now.Sub(since) > pl.latency+silence
	}
	return !pl.silent
}

// The connections that may ask for the piece in focus. It is empty if none has shown its speed.
func (t *Torrent) fastLane(now time.Time) []*PeerConn {
	f := &t.focus
	if f.lanePiece == f.piece && now.Sub(f.laneAt) < laneTime {
		return f.lane
	}
	f.laneAt, f.lanePiece = now, f.piece
	all := make([]*PeerConn, 0, len(t.conns))
	total := 0.0
	for c := range t.conns {
		if c.pipeline.speed > 0 && !c.closed.IsSet() && !c.wireState.PeerChoking() && c.peerHasPiece(f.piece) &&
			!c.refuses(f.piece, now) && c.responsive(now) {
			all = append(all, c)
			total += c.pipeline.speed
		}
	}
	slices.SortFunc(all, func(a, b *PeerConn) int { return cmp.Compare(b.pipeline.speed, a.pipeline.speed) })
	sum := 0.0
	for i, c := range all {
		if i >= minLane && sum >= laneShare*total {
			all = all[:i]
			break
		}
		sum += c.pipeline.speed
	}
	f.lane = all
	return all
}

func (t *Torrent) inFocus(piece pieceIndex) bool {
	f := &t.focus
	return f.on && (piece == f.piece || f.next && piece == f.piece+1)
}

// The first blocks after a jump. All of the fastest get asked for them.
func (f *focus) afterJump(r RequestIndex) bool {
	return r >= f.jump && r < f.jump+turnBlocks
}

// Whether another copy of a request for the piece in focus would bring the block sooner.
func (p *PeerConn) canCopy(r RequestIndex, now time.Time) bool {
	t := p.t
	copies := t.requestCopies[r]
	if len(copies)+1 >= maxCopies || p.requestIndexes().Requests.Contains(r) {
		return false
	}
	if i := slices.Index(t.fastLane(now), p); i < 0 || i >= copyingLane {
		return false
	}
	if t.focus.afterJump(r) {
		// Nobody knows how much of the old position is still on its way from each connection.
		return true
	}
	state := t.requestState[r]
	when, due := state.when, state.due
	for _, c := range copies {
		if c.when.After(when) {
			when = c.when
		}
		if c.due.Before(due) {
			due = c.due
		}
	}
	old := now.Sub(when) >= copyAfter
	if !old {
		// The last quarter of a piece may not wait for its slowest request.
		piece := t.focus.piece
		if t.piece(piece).numDirtyChunks()*4 < t.pieceNumChunks(piece)*3 {
			return false
		}
	}
	left := due.Sub(now)
	return left < 0 && old || p.expectedDelay()+copyGain < left
}

// The blocks to request from the connection, out of the missing ones of the piece in focus, which
// come in the order of the file. later is what can wait until the next piece has been requested.
func (p *PeerConn) focusOrder(missing []RequestIndex, now time.Time) (soon, later []RequestIndex) {
	t := p.t
	f := &t.focus
	var head, late, turn, rest, urgent, copies []RequestIndex
	lane := t.fastLane(now)
	rank := slices.Index(lane, p)
	// Those that are much slower than the fastest would only delay the urgent blocks.
	sharing := 0
	for _, c := range lane {
		if c.pipeline.speed*4 >= lane[0].pipeline.speed {
			sharing++
		}
	}
	for _, r := range missing {
		free := t.requestingPeer(r) == nil
		if !free && !p.canCopy(r, now) {
			continue
		}
		near := r >= f.first && r < f.first+urgentBlocks
		switch {
		case f.afterJump(r) && rank >= 0 && rank < sharing || !free && near:
			late = append(late, r)
		case r < f.first:
			// Copies among these are rare, and the order doesn't matter.
			head = append(head, r)
		case !free:
			copies = append(copies, r)
		case near && rank >= sharing:
			urgent = append(urgent, r)
		case near && rank >= 0 && int((r-f.first)/turnBlocks)%sharing == rank:
			turn = append(turn, r)
		default:
			rest = append(rest, r)
		}
	}
	soon = slices.Concat(late, turn, rest, copies, urgent)
	if f.unverified && f.next {
		return soon, head
	}
	return append(soon, head...), nil
}

// requestCopy is a request for a block that another connection has been asked for already.
type requestCopy struct {
	peer      *PeerConn
	when, due time.Time
}

// Called when a request of the connection has ended. The block may still be on its way from others.
func (t *Torrent) endRequest(r RequestIndex, c *PeerConn) {
	copies := t.requestCopies[r]
	if t.requestingPeer(r) == c {
		if len(copies) == 0 {
			delete(t.requestState, r)
			return
		}
		t.requestState[r] = newRequestState(copies[0].peer, copies[0].when, copies[0].due)
		copies = copies[1:]
	} else {
		i := slices.IndexFunc(copies, func(rc requestCopy) bool { return rc.peer == c })
		if i < 0 {
			panic("connection doesn't have the request")
		}
		copies = slices.Delete(slices.Clone(copies), i, i+1)
	}
	if len(copies) == 0 {
		delete(t.requestCopies, r)
	} else {
		t.requestCopies[r] = copies
	}
}

// Records a request that was just sent.
func (t *Torrent) beginRequest(r RequestIndex, c *PeerConn, when, due time.Time) {
	if t.requestingPeer(r) == nil {
		t.requestState[r] = newRequestState(c, when, due)
		return
	}
	g.MakeMapIfNil(&t.requestCopies)
	t.requestCopies[r] = append(t.requestCopies[r], requestCopy{c, when, due})
}

// When the connection was asked for the block.
func (t *Torrent) requestedAt(r RequestIndex, c *PeerConn) time.Time {
	if t.requestingPeer(r) != c {
		for _, rc := range t.requestCopies[r] {
			if rc.peer == c {
				return rc.when
			}
		}
	}
	return t.requestState[r].when
}

// SetUploadSlots lets only some of the peers that want data from us have it: the n that send us
// the most, and one other in turn, which may do so if it is given something. The upload is too
// small to be of use to anyone if everybody gets a share of it, and peers favour those who give
// them the most. Call it every few seconds. Zero lets everybody have data.
func (t *Torrent) SetUploadSlots(n, turn int) {
	t.lockDomain()
	defer t.unlockDomain()
	var want []*PeerConn
	for c := range t.conns {
		if !c.closed.IsSet() && c.wireState.PeerInterested() {
			want = append(want, c)
		}
	}
	before := t.uploadSlots
	t.uploadSlots = nil
	if n > 0 && len(want) > n+1 {
		slices.SortFunc(want, func(a, b *PeerConn) int {
			return cmp.Or(cmp.Compare(b.pipeline.speed, a.pipeline.speed), cmp.Compare(a.RemoteAddr.String(), b.RemoteAddr.String()))
		})
		t.uploadSlots = map[*PeerConn]struct{}{}
		for _, c := range append(want[:n:n], want[n+turn%(len(want)-n)]) {
			t.uploadSlots[c] = struct{}{}
		}
	}
	if before == nil && t.uploadSlots == nil {
		return
	}
	for c := range t.conns {
		c.tickleWriter()
	}
}

// ForgetPiece marks every block of an incomplete piece as missing, for storage that has dropped
// them. Without it only the blocks that never came are requested, and once they are here the
// piece fails its check and has to be fetched again.
func (t *Torrent) ForgetPiece(piece int) {
	t.lockDomain()
	defer t.unlockDomain()
	if t.closed.IsSet() || t.pieceComplete(piece) || t.piece(piece).numDirtyChunks() == 0 {
		return
	}
	t.clearPieceTouchers(piece)
	t.pendAllChunkSpecs(piece)
	t.updatePieceRequestOrderPiece(piece)
}
