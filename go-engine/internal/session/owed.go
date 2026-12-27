package session

import (
	"sync"
	"time"

	"github.com/anacrolix/torrent"
)

// owed records which connection owes blocks of which piece. The library calls it with
// the client's lock held, so its lock is a leaf.
type owed struct {
	mu   sync.Mutex
	held map[*torrent.PeerConn]map[int]*debt
}

type debt struct {
	blocks int
	since  time.Time
}

func (o *owed) register(c *torrent.Callbacks) {
	o.held = map[*torrent.PeerConn]map[int]*debt{}
	c.SentRequest = append(c.SentRequest, func(e torrent.PeerRequestEvent) {
		o.mu.Lock()
		defer o.mu.Unlock()
		pieces := o.held[e.Peer]
		if pieces == nil {
			pieces = map[int]*debt{}
			o.held[e.Peer] = pieces
		}
		d := pieces[int(e.Index)]
		if d == nil {
			d = &debt{since: time.Now()}
			pieces[int(e.Index)] = d
		}
		d.blocks++
	})
	c.DeletedRequest = append(c.DeletedRequest, func(e torrent.PeerRequestEvent) {
		o.mu.Lock()
		defer o.mu.Unlock()
		if d := o.held[e.Peer][int(e.Index)]; d != nil {
			if d.blocks--; d.blocks == 0 {
				delete(o.held[e.Peer], int(e.Index))
			}
		}
	})
	c.PeerConnClosed = func(p *torrent.PeerConn) {
		o.mu.Lock()
		defer o.mu.Unlock()
		delete(o.held, p)
	}
}

// since returns how long the connection has owed blocks of the piece.
func (o *owed) since(p *torrent.PeerConn, piece int, now time.Time) time.Duration {
	o.mu.Lock()
	defer o.mu.Unlock()
	if d := o.held[p][piece]; d != nil {
		return max(1, now.Sub(d.since))
	}
	return 0
}
