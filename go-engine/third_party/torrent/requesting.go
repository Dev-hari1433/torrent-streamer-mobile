package torrent

import (
	"cmp"
	"context"
	"fmt"
	"runtime/pprof"
	"time"
	"unique"

	"github.com/RoaringBitmap/roaring/v2"
	g "github.com/anacrolix/generics"
	"github.com/anacrolix/generics/heap"
	"github.com/anacrolix/missinggo/v2/panicif"
	"github.com/anacrolix/multiless"
	requestStrategy "github.com/anacrolix/torrent/internal/request-strategy"
	"github.com/anacrolix/torrent/metainfo"
	typedRoaring "github.com/anacrolix/torrent/typed-roaring"
)

type (
	// Since we have to store all the requests in memory, we can't reasonably exceed what could be
	// indexed with the memory space available.
	maxRequests = int
)

func (t *Torrent) requestStrategyPieceOrderState(i int) requestStrategy.PieceRequestOrderState {
	return requestStrategy.PieceRequestOrderState{
		Priority:     t.piece(i).purePriority(),
		Partial:      t.piecePartiallyDownloaded(i),
		Availability: t.piece(i).availability(),
	}
}

type (
	// A request index is a chunk indexed across the entire torrent. It's a single integer and can
	// be converted to a protocol request. TODO: This should be private.
	RequestIndex = requestStrategy.RequestIndex
	// This is request index but per-piece.
	chunkIndexType    = requestStrategy.ChunkIndex
	webseedSliceIndex RequestIndex
)

type desiredPeerRequests struct {
	requestIndexes []RequestIndex
	peer           *PeerConn
	pieceStates    *peerRequestPieceStates
	// The generation of pieceStates this was built against. The states are shared by all the
	// Torrent's peers, so if someone else fills them while we're still sorting, our comparisons are
	// against another peer's states.
	pieceStatesGen uint64
	// This many requestIndexes at the start are in the order to request them in already.
	ordered int
}

type peerRequestPieceStates struct {
	m map[pieceIndex]unique.Handle[requestStrategy.PieceRequestOrderState]
	// Incremented whenever the states are discarded, so holders of a previous fill can detect it.
	gen uint64
}

// Panics if the piece state wasn't set for this generation. Every request index that gets sorted
// must have had its piece state set first.
func (me *peerRequestPieceStates) Get(index pieceIndex) requestStrategy.PieceRequestOrderState {
	h, ok := me.m[index]
	panicif.False(ok)
	return h.Value()
}

func (me *peerRequestPieceStates) Set(index pieceIndex, value requestStrategy.PieceRequestOrderState) {
	// Nothing that reaches here should be zero: the peer has the piece, so its availability is at
	// least one. If that changes, Get's presence check stops distinguishing unset from zero.
	panicif.Zero(value)
	g.MakeMapIfNil(&me.m)
	me.m[index] = unique.Make(value)
}

// Reset all values without discarding allocation.
func (me *peerRequestPieceStates) Clear() {
	clear(me.m)
	me.gen++
}

func (me *peerRequestPieceStates) Reset() {
	me.m = nil
	me.gen++
}

func (p *desiredPeerRequests) lessByValue(leftRequest, rightRequest RequestIndex) bool {
	panicif.NotEq(p.pieceStatesGen, p.pieceStates.gen)
	t := p.peer.t
	leftPieceIndex := t.pieceIndexOfRequestIndex(leftRequest)
	rightPieceIndex := t.pieceIndexOfRequestIndex(rightRequest)
	ml := multiless.New()
	// Push requests that can't be served right now to the end. But we don't throw them away unless
	// there's a better alternative. This is for when we're using the fast extension and get choked
	// but our requests could still be good when we get unchoked.
	if p.peer.wireState.PeerChoking() {
		ml = ml.Bool(
			!p.peer.wireState.PeerAllowedFast().Contains(leftPieceIndex),
			!p.peer.wireState.PeerAllowedFast().Contains(rightPieceIndex),
		)
	}
	leftPiece := p.pieceStates.Get(leftPieceIndex)
	rightPiece := p.pieceStates.Get(rightPieceIndex)
	// Putting this first means we can steal requests from lesser-performing peers for our first few
	// new requests.
	priority := func() PiecePriority {
		// Technically we would be happy with the cached priority here, except we don't actually
		// cache it anymore, and Torrent.PiecePriority just does another lookup of *Piece to resolve
		// the priority through Piece.purePriority, which is probably slower.
		leftPriority := leftPiece.Priority
		rightPriority := rightPiece.Priority
		ml = ml.Then(cmp.Compare(
			-int(leftPriority),
			-int(rightPriority),
		))
		if !ml.Ok() {
			if leftPriority != rightPriority {
				panic("expected equal")
			}
		}
		return leftPriority
	}()
	if ml.Ok() {
		return ml.MustLess()
	}
	leftPeer := t.requestingPeer(leftRequest)
	rightPeer := t.requestingPeer(rightRequest)
	// Prefer chunks already requested from this peer.
	ml = ml.Bool(rightPeer == p.peer, leftPeer == p.peer)
	// Prefer unrequested chunks.
	ml = ml.Bool(rightPeer == nil, leftPeer == nil)
	if ml.Ok() {
		return ml.MustLess()
	}
	if leftPeer != nil {
		// The right peer should also be set, or we'd have resolved the computation by now.
		ml = ml.Then(cmp.Compare(
			rightPeer.wireState.NumRequests(),
			leftPeer.wireState.NumRequests(),
		))
		// Could either of the lastRequested be Zero? That's what checking an existing peer is for.
		leftLast := t.requestState[leftRequest].when
		rightLast := t.requestState[rightRequest].when
		if leftLast.IsZero() || rightLast.IsZero() {
			panic("expected non-zero last requested times")
		}
		// We want the most-recently requested on the left. Clients like Transmission serve requests
		// in received order, so the most recently-requested is the one that has the longest until
		// it will be served and therefore is the best candidate to cancel.
		ml = ml.CmpInt64(rightLast.Sub(leftLast).Nanoseconds())
	}
	// Just trigger on any webseed requests present on the Torrent. That suggests that the Torrent
	// or files are prioritized enough to compete with PeerConn requests. Later we could filter on
	// webseeds actually requesting or supporting requests for the pieces we're comparing.
	if t.hasActiveWebseedRequests() {
		// Prefer the highest possible request index, since webseeds prefer the lowest. Additionally,
		// this should mean remote clients serve in reverse order so we meet webseeds responses in
		// the middle.
		ml = ml.Then(-cmp.Compare(leftRequest, rightRequest))
	} else {
		ml = ml.Then(cmp.Compare(
			leftPiece.Availability,
			rightPiece.Availability))
		if priority == PiecePriorityReadahead {
			// TODO: For readahead in particular, it would be even better to consider distance from the
			// reader position so that reads earlier in a torrent don't starve reads later in the
			// torrent. This would probably require reconsideration of how readahead priority works.
			ml = ml.Then(cmp.Compare(leftPieceIndex, rightPieceIndex))
		} else {
			// Upstream uses a random order here. A stream needs them in order.
			ml = ml.Then(cmp.Compare(leftPieceIndex, rightPieceIndex))
		}
		ml = ml.Then(cmp.Compare(leftRequest, rightRequest))
	}
	// Prefer request indexes in order for storage write performance. Since the heap request heap
	// does not contain duplicates, if we order at the request index level we should never have any
	// ambiguity.
	return ml.MustLess()
}

type desiredRequestState struct {
	Requests   desiredPeerRequests
	Interested bool
}

func (cl *Client) getRequestablePieces(key clientPieceRequestOrderKeySumType, f requestStrategy.RequestPieceFunc) {
	input := key.getRequestStrategyInput(cl)
	order := cl.pieceRequestOrder[key].pieces
	requestStrategy.GetRequestablePieces(input, order, f)
}

func (t *Torrent) getRequestablePieces(f requestStrategy.RequestPieceFunc) {
	t.cl.getRequestablePieces(t.clientPieceRequestOrderKey(), f)
}

// This gets the best-case request state. That means handling pieces limited by capacity, preferring
// earlier pieces, low availability etc. It pays no attention to existing requests on the peer or
// other peers. Those are handled later.
func (p *PeerConn) getDesiredRequestState() (desired desiredRequestState) {
	t := p.t
	if !t.haveInfo() {
		return
	}
	if t.closed.IsSet() {
		return
	}
	if t.dataDownloadDisallowed.Bool() {
		return
	}
	if t.storage == nil {
		return
	}
	requestHeap := desiredPeerRequests{
		peer:           p,
		pieceStates:    &t.requestPieceStates,
		requestIndexes: t.requestIndexes,
	}
	candidateLimit := p.requestCandidateLimit()
	now := time.Now()
	slowSpeed := t.slowSpeed()
	requestHeap.pieceStates.Clear()
	requestHeap.pieceStatesGen = t.requestPieceStates.gen
	t.logPieceRequestOrder()
	// Caller-provided allocation for roaring bitmap iteration.
	var it typedRoaring.Iterator[RequestIndex]
	// Blocks of the piece in focus that come after those of the piece behind it.
	var later []RequestIndex
	t.getRequestablePieces(
		func(ih metainfo.Hash, pieceIndex int, pieceExtra requestStrategy.PieceRequestOrderState) bool {
			if ih != *t.canonicalShortInfohash() {
				return true
			}
			if !p.peerHasPiece(pieceIndex) {
				return true
			}
			if pieceExtra.Priority >= PiecePriorityReadahead && p.leaveToFaster(pieceIndex, slowSpeed) {
				desired.Interested = true
				return true
			}
			if p.refuses(pieceIndex, now) {
				desired.Interested = true
				return true
			}
			requestHeap.pieceStates.Set(pieceIndex, pieceExtra)
			allowedFast := p.wireState.PeerAllowedFast().Contains(pieceIndex)
			focused := t.focus.on && pieceIndex == t.focus.piece
			var missing []RequestIndex
			t.iterUndirtiedRequestIndexesInPiece(&it, pieceIndex, func(r requestStrategy.RequestIndex) {
				if !allowedFast {
					// We must signal interest to request this. TODO: We could set interested if the
					// peers pieces (minus the allowed fast set) overlap with our missing pieces if
					// there are any readers, or any pending pieces.
					desired.Interested = true
					// We can make or will allow sustaining a request here if we're not choked, or
					// have made the request previously (presumably while unchoked), and haven't had
					// the peer respond yet (and the request was retained because we are using the
					// fast extension).
					if p.wireState.PeerChoking() && !p.requestIndexes().Requests.Contains(r) {
						// We can't request this right now.
						return
					}
				}
				cancelled := &p.requestIndexes().Cancelled
				if !cancelled.IsEmpty() && cancelled.Contains(r) {
					// Can't re-request while awaiting acknowledgement.
					return
				}
				if p.requestIndexes().Requests.Contains(r) {
					// Outstanding already. Considering it again would only slow the heap down.
					return
				}
				if focused {
					missing = append(missing, r)
					return
				}
				requestingPeer := t.requestingPeer(r)
				if requestingPeer == nil || p.canHurry(pieceExtra.Priority, r, now) {
					if len(requestHeap.requestIndexes) < candidateLimit {
						requestHeap.requestIndexes = append(requestHeap.requestIndexes, r)
					}
				}
			})
			if focused {
				missing, later = p.focusOrder(missing, now)
				requestHeap.requestIndexes = append(requestHeap.requestIndexes, missing...)
			} else if later != nil && pieceIndex == t.focus.piece+1 {
				requestHeap.requestIndexes = append(requestHeap.requestIndexes, later...)
				later = nil
			}
			return len(requestHeap.requestIndexes) < candidateLimit
		},
	)
	requestHeap.requestIndexes = append(requestHeap.requestIndexes, later...)
	if !t.hasActiveWebseedRequests() {
		requestHeap.ordered = len(requestHeap.requestIndexes)
	}
	t.assertPendingRequests()
	desired.Requests = requestHeap
	return
}

func (p *PeerConn) requestCandidateLimit() int {
	// The pieces come in order of urgency, so this only needs to fill the free part of the
	// pipeline, with some alternatives to choose from.
	room := p.nominalMaxRequests() - p.numPending()
	return max(32, room*3/2)
}

// Update requests if there's a reason assigned.
func (p *PeerConn) maybeUpdateActualRequestState() {
	if p.needRequestUpdate == "" {
		return
	}
	p.updateRequestsWithReason(p.needRequestUpdate)
}

// Updates requests right now with the given reason. Clobbers any deferred reason if there was one.
// Does all the necessary checks and includes profiler tags to assign the overhead.
func (p *PeerConn) updateRequestsWithReason(reason updateRequestReason) {
	if p.closed.IsSet() || p.t.holdRequests {
		return
	}
	if reason == peerUpdateRequestsTimerReason {
		since := time.Since(p.lastRequestUpdate)
		if since < updateRequestsTimerDuration {
			panic(since)
		}
	}
	if p.t.cl.config.Debug {
		p.logger.Slogger().Debug("updating requests", "reason", p.needRequestUpdate)
	}
	pprof.Do(
		context.Background(),
		pprof.Labels("update request", string(reason)),
		func(_ context.Context) {
			p.updateRequests()
		},
	)
	// Is there any chance we should leave this to run again, and have the caller clear it if they
	// called with this reason?
	p.needRequestUpdate = ""
	p.lastRequestUpdate = time.Now()
	if enableUpdateRequestsTimer {
		p.updateRequestsTimer.Reset(updateRequestsTimerDuration)
	}
}

func (p *PeerConn) updateRequests() {
	next := p.getDesiredRequestState()
	p.applyRequestState(next)
	p.t.cacheNextRequestIndexesForReuse(next.Requests.requestIndexes)
}

func (t *Torrent) cacheNextRequestIndexesForReuse(slice []RequestIndex) {
	// The incoming slice can be smaller when getDesiredRequestState short circuits on some
	// conditions.
	if cap(slice) > cap(t.requestIndexes) {
		t.requestIndexes = slice[:0]
	}
}

// Whether we should allow sending not interested ("losing interest") to the peer. I noticed
// qBitTorrent seems to punish us for sending not interested when we're streaming and don't
// currently need anything.
func (p *PeerConn) allowSendNotInterested() bool {
	// Except for caching, we're not likely to lose pieces very soon.
	if p.t.haveAllPieces() {
		return true
	}
	all, known := p.peerHasAllPieces()
	if all || !known {
		return false
	}
	// Allow losing interest if we have all the pieces the peer has.
	return roaring.AndNot(p.peerPieces(), &p.t._completedPieces.Bitmap).IsEmpty()
}

// Transmit/action the request state to the peer. This includes work-stealing from other peers and
// some piece order randomization within the preferred state calculated earlier in next. Cancels are
// not done here, those are handled synchronously. We only track pending cancel acknowledgements.
func (p *PeerConn) applyRequestState(next desiredRequestState) {
	current := p.requestIndexes()
	// Make interest sticky
	if !next.Interested && p.wireState.Interested() {
		if !p.allowSendNotInterested() {
			next.Interested = true
		}
	}
	if !p.setInterested(next.Interested) {
		return
	}
	more, heaped := true, false
	orig := next.Requests.requestIndexes
	ordered := orig[:next.Requests.ordered]
	next.Requests.requestIndexes = orig[next.Requests.ordered:]
	rest := next.Requests.requestIndexes
	requestHeap := heap.InterfaceForSlice(
		&next.Requests.requestIndexes,
		next.Requests.lessByValue,
	)

	t := p.t
	now := time.Now()
	originalRequestCount := current.Requests.GetCardinality()
	for len(ordered)+requestHeap.Len() > 0 {
		if p.numPending() >= p.nominalMaxRequests() {
			break
		}
		var req RequestIndex
		if len(ordered) > 0 {
			req, ordered = ordered[0], ordered[1:]
		} else {
			if !heaped {
				heap.Init(requestHeap)
				heaped = true
			}
			req = heap.Pop(requestHeap)
			if cap(next.Requests.requestIndexes) != cap(rest) {
				panic("changed")
			}
		}

		existing := t.requestingPeer(req)
		if existing != nil && existing != p {
			// don't steal on cancel - because this is triggered by t.cancelRequest below
			// which means that the cancelled can immediately try to steal back a request
			// it has lost which can lead to circular cancel/add processing
			if p.needRequestUpdate == peerUpdateRequestsPeerCancelReason {
				continue
			}

			// Upstream also moves requests to connections with shorter queues, whatever the piece.
			// Here only pieces that are needed soon are worth asking for twice.
			piece := t.pieceIndexOfRequestIndex(req)
			if t.focus.on && piece == t.focus.piece {
				// Both may answer, and whoever comes second is cancelled.
				if !p.canCopy(req, now) {
					continue
				}
			} else if !p.canHurry(t.piece(piece).purePriority(), req, now) {
				continue
			} else {
				t.cancelRequest(req)
			}
		}
		more = p.mustRequest(req)
		if !more {
			break
		}
	}
	if !more {
		// This might fail if we incorrectly determine that we can fit up to the maximum allowed
		// requests into the available write buffer space. We don't want that to happen because it
		// makes our peak requests dependent on how much was already in the buffer.
		panic(fmt.Sprintf(
			"couldn't fill apply entire request state [newRequests=%v]",
			current.Requests.GetCardinality()-originalRequestCount))
	}
	p.pipeline.dry = p.numPending() < p.nominalMaxRequests()
	p.pipeline.starved = p.pipeline.starved || p.pipeline.dry
}

// This could be set to 10s to match the unchoke/request update interval recommended by some
// specifications. I've set it shorter to trigger it more often for testing for now.
const (
	updateRequestsTimerDuration = 3 * time.Second
	enableUpdateRequestsTimer   = false
)
