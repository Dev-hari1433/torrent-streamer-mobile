package scheduler

import (
	"slices"
	"time"
)

const (
	stallLimit       = 1500 * time.Millisecond
	maxClosesPerTick = 2
	// slowFactor is how many times slower than the best connection counts as slow.
	slowFactor = 4
)

// Peer is one connection's progress.
type Peer[K comparable] struct {
	ID          K
	UsefulBytes int64 // total so far
	// HeldFor is how long the connection has owed blocks of the blocking piece, or 0.
	HeldFor time.Duration
}

type sample struct {
	at    time.Time
	bytes int64
}

// SlowPeers finds connections that hold up the piece the player is waiting for.
type SlowPeers[K comparable] struct {
	history map[K][]sample // the last stallLimit of each connection
}

// Check is called about twice a second with every connection while the player's piece is
// missing. It returns the IDs of connections to close, which returns their requests to
// the other peers.
//
// A connection is closed only if it has owed blocks of that piece for stallLimit, and in
// that time delivered nothing or far less than the best connection. Nothing is closed
// before some other connection has proved that it can deliver.
func (s *SlowPeers[K]) Check(now time.Time, peers []Peer[K]) []K {
	history := map[K][]sample{}
	recent := map[K]int64{}
	delivering := 0
	best := int64(0)
	for _, p := range peers {
		h := append(s.history[p.ID], sample{now, p.UsefulBytes})
		for len(h) > 2 && now.Sub(h[1].at) >= stallLimit {
			h = h[1:]
		}
		history[p.ID] = h
		recent[p.ID] = p.UsefulBytes - h[0].bytes
		best = max(best, recent[p.ID])
		if p.UsefulBytes > 0 {
			delivering++
		}
	}
	s.history = history

	var slow []Peer[K]
	for _, p := range peers {
		others := delivering
		if p.UsefulBytes > 0 {
			others--
		}
		if p.HeldFor >= stallLimit && others > 0 && (recent[p.ID] == 0 || recent[p.ID]*slowFactor < best) {
			slow = append(slow, p)
		}
	}
	slices.SortFunc(slow, func(a, b Peer[K]) int {
		return int(min(1, max(-1, recent[a.ID]-recent[b.ID])))
	})
	var out []K
	for _, p := range slow[:min(len(slow), maxClosesPerTick)] {
		if p.UsefulBytes > 0 {
			if delivering == 1 {
				break // Always keep a connection that is known to work.
			}
			delivering--
		}
		out = append(out, p.ID)
	}
	return out
}
