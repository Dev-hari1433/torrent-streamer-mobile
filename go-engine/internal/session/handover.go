package session

import (
	"cmp"
	"slices"
	"time"

	"github.com/anacrolix/torrent"
)

const (
	handoverTick  = 250 * time.Millisecond
	handoverQuiet = 3 // ticks without data after which a connection counts as dead
	handoverGrace = 4 // ticks in which only dead connections go
	handoverTicks = 20
)

// handover moves the connections to a new network. Android keeps the old network for up to 30
// seconds if it still works, as when the phone comes home to its Wi-Fi. New peers often send
// nothing for a while, so connections that deliver go on for up to 5 seconds, the fastest for
// the longest. If the old network is gone, they stop delivering and go at once.
//
// Each peer is added again once its connection has closed, because the library refuses a second
// connection to the same peer and forgets a peer whose connection closes.
func (s *Session) handover() {
	type old struct {
		*torrent.PeerConn
		speed float64
		bytes int64
		quiet int
	}
	var conns []*old
	for c, tr := range s.t.Transfers() {
		stats := c.Stats()
		conns = append(conns, &old{PeerConn: c, speed: tr.Speed, bytes: stats.BytesReadData.Int64()})
	}
	slices.SortFunc(conns, func(a, b *old) int { return cmp.Compare(b.speed, a.speed) })
	move := func(c *old) {
		c.Close()
		s.t.AddPeers([]torrent.PeerInfo{{Id: c.PeerID, Addr: c.RemoteAddr, Source: c.Discovery}})
	}
	conns = slices.DeleteFunc(conns, func(c *old) bool {
		if c.speed > 0 {
			return false
		}
		move(c)
		return true
	})
	all := len(conns)
	tick := time.NewTicker(handoverTick)
	defer tick.Stop()
	for i := 1; len(conns) > 0; i++ {
		select {
		case <-tick.C:
		case <-s.ctx.Done():
			return
		}
		keep := all
		if i > handoverGrace {
			keep = all * (handoverTicks - i) / (handoverTicks - handoverGrace)
		}
		var left []*old
		for _, c := range conns {
			stats := c.Stats()
			if n := stats.BytesReadData.Int64(); n != c.bytes {
				c.bytes, c.quiet = n, 0
			} else {
				c.quiet++
			}
			if c.quiet >= handoverQuiet || len(left) >= keep {
				move(c)
				continue
			}
			left = append(left, c)
		}
		conns = left
	}
}
