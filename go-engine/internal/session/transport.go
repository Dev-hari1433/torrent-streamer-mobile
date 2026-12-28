package session

import (
	"strings"
	"sync/atomic"
	"time"

	"github.com/anacrolix/torrent"
)

// Transport says how to connect to peers that accept both TCP and uTP.
type Transport string

const (
	TransportAuto Transport = "AUTO" // TCP first, and by more if uTP proves slow
	TransportTCP  Transport = "TCP"  // uTP only if TCP doesn't work
	TransportUTP  Transport = "UTP"  // uTP first
)

const (
	// uTP is much slower than TCP here, since every packet passes through user space. A peer
	// that accepts both would otherwise get whichever answers first.
	headStart = time.Second
	// This leaves uTP as much time as TCP had, before the dial is given up (dialTimeout).
	longHeadStart = dialTimeout / 2
	// How many connections of each kind must have shown their speed before they are compared.
	judgedConns = 3
)

func isUTP(network string) bool { return strings.HasPrefix(network, "udp") }

// transport decides which protocol is tried first.
type transport struct {
	mode    Transport
	slowUTP atomic.Bool
}

func (tr *transport) delay(utp bool) time.Duration {
	switch {
	case tr.mode == TransportUTP:
		if utp {
			return 0
		}
		return headStart
	case !utp:
		return 0
	case tr.mode == TransportTCP || tr.slowUTP.Load():
		return longHeadStart
	}
	return headStart
}

// judge compares what the connections of both kinds deliver.
func (tr *transport) judge(conns map[*torrent.PeerConn]torrent.Transfer) {
	var tcp, utp struct {
		n   int
		sum float64
	}
	for c, t := range conns {
		kind := &tcp
		if isUTP(c.Network) {
			kind = &utp
		}
		if t.Speed > 0 {
			kind.n++
			kind.sum += t.Speed
		}
	}
	if tcp.n >= judgedConns && utp.n >= judgedConns {
		tr.slowUTP.Store(2*utp.sum/float64(utp.n) < tcp.sum/float64(tcp.n))
	}
}
