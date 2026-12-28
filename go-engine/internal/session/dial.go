package session

import (
	"context"
	"net"
	"strings"
	"time"

	"github.com/anacrolix/torrent"
)

const (
	// The library closes a new connection itself once the handshake is over.
	handshakeLimit = 30 * time.Second
	// Trackers get this long after the end to hear that we have stopped.
	farewell = time.Second
	// uTP is much slower than TCP here, since every packet passes through user space. A peer
	// that accepts both would otherwise get whichever answers first.
	utpDelay = time.Second
	// The kernel grows TCP buffers by itself, up to a limit far above what an app may set, and
	// stops doing so once an app sets one. UDP buffers stay at their small default unless set.
	udpBuffer = 4 << 20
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
	timer := time.AfterFunc(handshakeLimit, func() { release() })
	return tiedConn{conn, func() { release(); timer.Stop() }}, nil
}

// tiedConn may be closed at any time. The library panics if it cannot set the deadline for
// a handshake; without the error it finds out at the first read.
type tiedConn struct {
	net.Conn
	untie func() // Without it a closed connection stays in memory for handshakeLimit.
}

func (c tiedConn) Close() error {
	c.untie()
	return c.Conn.Close()
}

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
	if strings.HasPrefix(d.DialerNetwork(), "udp") {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-d.ctx.Done():
			return nil, d.ctx.Err()
		case <-time.After(utpDelay):
		}
	}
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

// listenPacket opens the socket that uTP and the DHT share.
func listenPacket(network, addr string) (net.PacketConn, error) {
	pc, err := net.ListenPacket(network, addr)
	if udp, ok := pc.(*net.UDPConn); ok {
		_ = udp.SetReadBuffer(udpBuffer) // The kernel applies its own limit.
		_ = udp.SetWriteBuffer(udpBuffer)
	}
	return pc, err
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
