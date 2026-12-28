package session

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/anacrolix/torrent"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/testkit"
)

// silent accepts connections and says nothing. It returns its address and the connections.
func silent(t *testing.T) (net.Addr, <-chan net.Conn) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	conns := make(chan net.Conn, 16)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			conns <- c
		}
	}()
	return l.Addr(), conns
}

// closedWithin reports whether the other end closes c in time.
func closedWithin(c net.Conn, limit time.Duration) bool {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(limit))
	_, err := io.Copy(io.Discard, c)
	e, ok := err.(net.Error)
	return !ok || !e.Timeout()
}

func TestStopEndsHandshakes(t *testing.T) {
	addr, conns := silent(t)
	h := openTest(t, film(t, 1*mib, 20*mib), nil)
	h.selectFile(0, plenty)
	h.Session.t.AddPeers([]torrent.PeerInfo{{Addr: addr}})
	var c net.Conn
	select {
	case c = <-conns:
	case <-time.After(10 * time.Second):
		t.Fatal("no connection")
	}
	if err := h.Stop(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if !closedWithin(c, 500*time.Millisecond) {
		t.Error("a handshake went on after the stop")
	}
}

type stuckDialer struct{ started chan struct{} }

func (stuckDialer) DialerNetwork() string { return "tcp4" }
func (d stuckDialer) Dial(ctx context.Context, _ string) (net.Conn, error) {
	close(d.started)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestStopEndsDials(t *testing.T) {
	testkit.CheckLeaks(t)
	ctx, stop := context.WithCancel(t.Context())
	inner := stuckDialer{make(chan struct{})}
	done := make(chan error)
	go func() {
		_, err := peerDialer{inner, bound{ctx}, &transport{}}.Dial(context.Background(), "x")
		done <- err
	}()
	<-inner.started
	stop()
	select {
	case err := <-done:
		if err == nil {
			t.Error("no error")
		}
	case <-time.After(time.Second):
		t.Error("the dial went on")
	}
}

// The library panics if this fails, which would end the app.
func TestDeadlineCanBeSetAfterTheStop(t *testing.T) {
	addr, conns := silent(t)
	ctx, stop := context.WithCancel(t.Context())
	d := torrent.NetworkDialer{Network: "tcp4", Dialer: &net.Dialer{}}
	c, err := peerDialer{d, bound{ctx}, &transport{}}.Dial(t.Context(), addr.String())
	if err != nil {
		t.Fatal(err)
	}
	stop()
	if !closedWithin(<-conns, time.Second) {
		t.Fatal("still open")
	}
	if err := c.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Error(err)
	}
	if _, err := c.Read(make([]byte, 1)); err == nil {
		t.Error("the closed connection can be read")
	}
}

func TestTrackerConnectionsEndSoonAfterTheStop(t *testing.T) {
	addr, conns := silent(t)
	ctx, stop := context.WithCancel(t.Context())
	client := http.Client{Transport: &http.Transport{DialContext: trackerDial(ctx), DisableKeepAlives: true}}
	go client.Get("http://" + addr.String())
	c := <-conns
	start := time.Now()
	stop()
	if !closedWithin(c, farewell+time.Second) {
		t.Error("the request went on")
	}
	if d := time.Since(start); d < farewell/2 {
		t.Errorf("no time to say goodbye: %v", d)
	}
}
