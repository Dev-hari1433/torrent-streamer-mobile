package torrent

// Not part of the upstream library. See ../torrent.patch and PATCHES.md.
//
// Upstream refills a connection's requests only once none are outstanding, which leaves the
// connection idle for a round trip each time, and derives how many to send from the size of the
// previous refill, which collapses whenever the refill was small. This file replaces both rules:
// each connection keeps pipelineTime worth of requests outstanding at the speed it has shown.

import (
	"slices"
	"time"
)

const (
	// How much data to keep requested, as time at the connection's measured speed. It must exceed
	// the round trip time, or the connection can't speed up.
	pipelineTime = 250 * time.Millisecond
	// A new connection's requests, before its speed is known.
	initialPipeline = 16
	minPipeline     = 4
	// 8 MiB, which is enough for 80 MB/s at 100 ms. More would only make seeking slower.
	maxPipeline = 512
	speedPeriod = 250 * time.Millisecond
	// How soon to look for requests again after finding fewer than wanted.
	dryPeriod = 100 * time.Millisecond
	// A request that is this late may be moved to any connection that expects to do better.
	overdueGrace = 300 * time.Millisecond
	// Assumed for a connection that hasn't delivered anything.
	unknownDelay = 500 * time.Millisecond
	// A connection is slow if it's this many times slower than the fastest.
	slowFactor = 8

	peerUpdateRequestsHurryReason updateRequestReason = "Torrent.HurryRequests"
)

// pipeline measures what a connection can deliver.
type pipeline struct {
	speed float64 // bytes per second
	// The shortest time between a request and its block.
	latency   time.Duration
	lastBlock time.Time

	periodStart time.Time
	periodBytes int64
	// The connection ran out of requests to make in this period, so it may be faster than measured.
	starved bool
	// The last update found fewer requests than wanted.
	dry bool

	// When requests were sent after a time without any.
	busySince time.Time
	// It owes us blocks and doesn't send them. See PeerConn.responsive.
	silent bool
}

func (me *pipeline) sent(now time.Time, outstanding int) {
	if outstanding > 0 {
		return
	}
	me.starved = true
	me.busySince = now
	if now.Sub(me.periodStart) >= speedPeriod {
		me.periodStart, me.periodBytes = now, 0
	}
}

func (me *pipeline) received(now time.Time, bytes int, latency time.Duration, outstanding int) {
	if me.latency == 0 || latency < me.latency || outstanding < minPipeline {
		me.latency = max(latency, time.Microsecond)
	}
	me.lastBlock = now
	me.silent = false
	me.periodBytes += int64(bytes)
	elapsed := now.Sub(me.periodStart)
	if elapsed < speedPeriod {
		return
	}
	speed := float64(me.periodBytes) / elapsed.Seconds()
	switch {
	case speed > me.speed:
		me.speed = speed
	case !me.starved:
		me.speed += (speed - me.speed) / 4
	}
	me.periodStart, me.periodBytes, me.starved = now, 0, me.dry
}

// The number of requests to keep outstanding.
func (me *pipeline) window(chunkSize int) maxRequests {
	if me.silent {
		return minPipeline
	}
	if me.speed == 0 {
		return initialPipeline
	}
	t := max(pipelineTime, 2*me.latency)
	return min(maxPipeline, max(minPipeline, maxRequests(me.speed*t.Seconds())/chunkSize))
}

// How long a block takes if it's requested behind this many others.
func (me *pipeline) delay(outstanding, chunkSize int) time.Duration {
	if me.speed == 0 {
		return unknownDelay
	}
	return me.latency + time.Duration(float64((outstanding+1)*chunkSize)/me.speed*float64(time.Second))
}

// Everything the peer still has to answer.
func (p *PeerConn) numPending() maxRequests {
	n := p.wireState.NumRequests() + p.wireState.NumCancelled()
	if p.t.focus.on {
		// After a jump the answers to the cancels take a round trip, and the new requests can't
		// wait for them. Peers allow for more requests than we usually make.
		n = max(p.wireState.NumRequests(), n-max(0, p.PeerMaxRequests-p.nominalMaxRequests()))
	}
	return n
}

func (p *PeerConn) expectedDelay() time.Duration {
	return p.pipeline.delay(p.numPending(), int(p.t.chunkSize))
}

// The speed below which a connection only gets pieces that aren't needed soon.
func (t *Torrent) slowSpeed() (ret float64) {
	for c := range t.conns {
		if !c.wireState.PeerChoking() && !c.pipeline.silent {
			ret = max(ret, c.pipeline.speed/slowFactor)
		}
	}
	return
}

// Whether a piece that is needed soon should be left to faster connections.
func (p *PeerConn) leaveToFaster(piece pieceIndex, slowSpeed float64) bool {
	now := time.Now()
	if p.t.inFocus(piece) {
		if lane := p.t.fastLane(now); len(lane) > 0 {
			return !slices.Contains(lane, p)
		}
	}
	if p.pipeline.speed >= slowSpeed && !p.pipeline.silent {
		return false
	}
	for c := range p.t.conns {
		if c.pipeline.speed >= slowSpeed && !c.pipeline.silent && !c.wireState.PeerChoking() && c.peerHasPiece(piece) && !c.refuses(piece, now) {
			return true
		}
	}
	return false
}

// Whether to take over another connection's request for a piece that is needed soon.
func (p *PeerConn) canHurry(prio PiecePriority, r RequestIndex, now time.Time) bool {
	if prio < PiecePriorityReadahead {
		return false
	}
	state := p.t.requestState[r]
	holder := state.peer.Value()
	mine, theirs := p.expectedDelay(), holder.expectedDelay()
	left := state.due.Sub(now)
	switch late := -left; {
	case p.pipeline.speed == 0:
		return false
	case late >= overdueGrace:
		stopped := now.Sub(holder.pipeline.lastBlock) >= holder.pipeline.latency+overdueGrace
		return mine < 2*late || stopped && mine < time.Second+late
	case holder.pipeline.speed > 0 && holder.pipeline.speed*slowFactor < p.pipeline.speed:
		// Its speed may have been unknown when it got the request.
		return 2*mine < theirs
	default:
		return late < 0 && 2*mine+50*time.Millisecond < min(left, theirs)
	}
}

// Whether to look for more requests after one was answered or cancelled.
func (p *PeerConn) wantsRefill() bool {
	if !p.isLowOnRequests() {
		return false
	}
	return p.wireState.NumRequests() == 0 || !p.pipeline.dry || time.Since(p.lastRequestUpdate) >= dryPeriod
}

// HurryRequests lets connections with room for more requests take over blocks of the pieces with
// the highest priorities from connections that are late with them. Call it a few times per second
// while such a piece is missing.
func (t *Torrent) HurryRequests() {
	t.lockDomain()
	defer t.unlockDomain()
	now := time.Now()
	for c := range t.conns {
		c.responsive(now)
		if t.focus.on && now.Sub(c.lastRequestUpdate) < dryPeriod && !slices.Contains(t.focus.lane, c) {
			continue // This runs often while a reader waits, which concerns only the fastest.
		}
		fresh := c.wireState.NumRequests() == 0 && time.Since(c.lastRequestUpdate) >= time.Second
		if (c.pipeline.speed > 0 || fresh) && !c.wireState.PeerChoking() && c.isLowOnRequests() {
			c.onNeedUpdateRequests(peerUpdateRequestsHurryReason)
		}
	}
}

// Transfer describes what we currently download from a connection.
type Transfer struct {
	// Requests that the peer hasn't answered yet.
	Outstanding int
	// We want data from the peer, and it doesn't let us have any.
	Choked bool
	// Bytes per second, or zero if unknown.
	Speed float64
	// The shortest time between a request and its block, or zero if unknown.
	Latency time.Duration
	// One of the fastest, which get the piece that a reader waits for.
	Fast bool
}

// Transfers returns the state of every connection.
func (t *Torrent) Transfers() map[*PeerConn]Transfer {
	t.rLockDomain()
	defer t.rUnlockDomain()
	ret := make(map[*PeerConn]Transfer, len(t.conns))
	fastest := 0.0
	for c := range t.conns {
		if !c.pipeline.silent && !c.wireState.PeerChoking() {
			fastest = max(fastest, c.pipeline.speed)
		}
	}
	for c := range t.conns {
		ret[c] = Transfer{
			Outstanding: c.wireState.NumRequests(),
			Choked:      c.wireState.Interested() && c.wireState.PeerChoking(),
			Speed:       c.pipeline.speed,
			Latency:     c.pipeline.latency,
			Fast:        fastest > 0 && c.pipeline.speed*4 >= fastest && !c.pipeline.silent && !c.wireState.PeerChoking(),
		}
	}
	return ret
}
