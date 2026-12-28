package torrent

// Not part of the upstream library. See ../torrent.patch and PATCHES.md.

import (
	"time"

	g "github.com/anacrolix/generics"
)

// requestQueue remembers the order in which requests arrived. Upstream only has the maps that say
// which requests are waiting, and answers in the random order of a Go map, so that a block may wait
// behind hundreds that the peer asked for later.
type requestQueue struct {
	order []Request
}

func (me *requestQueue) push(r Request) {
	me.order = append(me.order, r)
}

// Returns the oldest request that is still waiting, without removing it. The entries of requests
// that were answered or cancelled go when they reach the front.
func nextRequest[T any](me *requestQueue, waiting map[Request]T) (r Request, ok bool) {
	if len(me.order) > 2*len(waiting)+localClientReqq {
		// A peer that keeps cancelling and repeating requests must not make this grow.
		seen := make(map[Request]struct{}, len(waiting))
		kept := make([]Request, 0, len(waiting))
		for _, r := range me.order {
			if g.MapContains(waiting, r) && !g.MapContains(seen, r) {
				seen[r] = struct{}{}
				kept = append(kept, r)
			}
		}
		me.order = kept
	}
	for len(me.order) > 0 {
		if r = me.order[0]; g.MapContains(waiting, r) {
			return r, true
		}
		me.order = me.order[1:]
	}
	return r, false
}

const (
	firstRefusal = time.Second
	maxRefusal   = 30 * time.Second
)

// A piece that the peer announced but refused to send, because it doesn't have it anymore or can't
// send it now.
type refusedPiece struct {
	until time.Time
	wait  time.Duration
}

// The peer refused a block of the piece without choking us. Ask it for other pieces first, and for
// this one after a while. The protocol has no message for a piece that a peer no longer has.
func (p *PeerConn) refusedBy(piece pieceIndex, now time.Time) {
	last := p.refused[piece]
	if now.Before(last.until) {
		return
	}
	wait := min(maxRefusal, max(firstRefusal, 2*last.wait))
	g.MakeMapIfNil(&p.refused)
	p.refused[piece] = refusedPiece{now.Add(wait), wait}
}

// Whether the peer refused a block of the piece a short time ago.
func (p *PeerConn) refuses(piece pieceIndex, now time.Time) bool {
	last, ok := p.refused[piece]
	return ok && now.Before(last.until)
}
