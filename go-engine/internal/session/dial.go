package session

import (
	"context"
	"net"
	"time"

	"github.com/anacrolix/torrent"
)

const (
	// The library closes a new connection itself once the handshake is over.
	handshakeLimit = 30 * time.Second
	// Trackers get this long after the end to hear that we have stopped.
	farewell = time.Second
)

// bound ties new connections to a context. The library goes on with dials and handshakes
// after its client is closed, for up to 20 seconds.
type bound struct{ ctx context.Context }

func (b bound) dial(ctx context.Context, dial func(context.Context) (net.Conn, error)) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(b.ctx, cancel)()
	conn, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetLinger(0) // As the library does, which does not see the type any more.
	}
	release := context.AfterFunc(b.ctx, func() { conn.Close() })
	time.AfterFunc(handshakeLimit, func() { release() })
	return tiedConn{conn}, nil
}

// tiedConn may be closed at any time. The library panics if it cannot set the deadline for
// a handshake; without the error it finds out at the first read.
type tiedConn struct{ net.Conn }

func (c tiedConn) SetDeadline(t time.Time) error {
	_ = c.Conn.SetDeadline(t)
	return nil
}

// peerDialer is one of the client's own dialers, bound to the session.
type peerDialer struct {
	torrent.Dialer
	bound
}

func (d peerDialer) Dial(ctx context.Context, addr string) (net.Conn, error) {
	return d.dial(ctx, func(ctx context.Context) (net.Conn, error) { return d.Dialer.Dial(ctx, addr) })
}

// bindDialers replaces the dialers that DialForPeerConns would have added.
func bindDialers(ctx context.Context, client *torrent.Client) {
	for _, l := range client.Listeners() {
		if d, ok := l.(torrent.Dialer); ok {
			client.AddDialer(peerDialer{d, bound{ctx}})
		}
	}
}

// trackerDial returns a dial function for HTTP trackers, bound to ctx plus farewell.
func trackerDial(ctx context.Context) func(context.Context, string, string) (net.Conn, error) {
	late, cancel := context.WithCancel(context.Background())
	context.AfterFunc(ctx, func() { time.AfterFunc(farewell, cancel) })
	var d net.Dialer
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		return bound{late}.dial(ctx, func(ctx context.Context) (net.Conn, error) {
			return d.DialContext(ctx, network, addr)
		})
	}
}
