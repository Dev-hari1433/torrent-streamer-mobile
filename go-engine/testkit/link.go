package testkit

import (
	"io"
	"net"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
)

// queueLimit is how much data a link's bottleneck may hold back, like the buffer of a router.
const queueLimit = 60 * time.Millisecond

// Pipe is a bottleneck that one or more links share, for example a home connection.
type Pipe struct {
	BytesPerSec int // no limit if zero

	mu   sync.Mutex
	free time.Time
}

// take reserves the time that n bytes need and returns when the last of them has passed.
func (p *Pipe) take(n int) time.Time {
	now := time.Now()
	if p == nil || p.BytesPerSec <= 0 {
		return now
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.free.Before(now) {
		p.free = now
	}
	p.free = p.free.Add(time.Duration(n) * time.Second / time.Duration(p.BytesPerSec))
	return p.free
}

// Link is the path between the client and one seeder.
type Link struct {
	RTT time.Duration
	// Down limits what the seeder sends on this link. Shared limits all links that name it.
	Down, Shared *Pipe
	// StallAfter makes the link go silent after this many bytes from the seeder, with the
	// connection still open. Zero means never.
	StallAfter int64
}

// Connect puts a link in front of a seeder and returns the address to dial. The address has
// the last byte of the seeder's and lies in 127.1.0.0/24, so every link has its own.
func Connect(tb testing.TB, seeder torrent.PeerInfo, link Link) torrent.PeerInfo {
	tb.Helper()
	to := seeder.Addr.(*net.TCPAddr)
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 1, 0, to.IP.To4()[3])})
	if err != nil {
		tb.Fatal(err)
	}
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		ended bool
		conns []net.Conn
	)
	track := func(c net.Conn) {
		mu.Lock()
		defer mu.Unlock()
		if conns = append(conns, c); ended {
			c.Close()
		}
	}
	wg.Go(func() {
		for {
			near, err := l.Accept()
			if err != nil {
				return
			}
			track(near)
			far, err := net.Dial("tcp4", to.String())
			if err != nil {
				near.Close()
				continue
			}
			track(far)
			// Loopback would grow these to megabytes, which a real path does not hold.
			_ = far.(*net.TCPConn).SetReadBuffer(256 << 10)
			wg.Go(func() { carry(near, far, link.RTT/2, link.StallAfter, link.Down, link.Shared) })
			wg.Go(func() { carry(far, near, link.RTT/2, 0) })
		}
	})
	tb.Cleanup(func() {
		l.Close()
		mu.Lock()
		ended = true
		for _, c := range conns {
			c.Close()
		}
		mu.Unlock()
		wg.Wait()
	})
	return torrent.PeerInfo{Addr: l.Addr()}
}

// carry copies src to dst. Everything arrives delay later than it left the slowest pipe.
func carry(dst, src net.Conn, delay time.Duration, stallAfter int64, pipes ...*Pipe) {
	total := int64(0)
	type packet struct {
		at time.Time
		b  []byte
	}
	queue := make(chan packet, 1<<14)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer dst.Close()
		for p := range queue {
			time.Sleep(time.Until(p.at))
			if _, err := dst.Write(p.b); err != nil {
				src.Close()
				for range queue {
				}
				return
			}
		}
	}()
	for {
		b := make([]byte, 32<<10)
		n, err := src.Read(b)
		total += int64(n)
		if silent := stallAfter > 0 && total > stallAfter; n > 0 && !silent {
			out := time.Now()
			for _, p := range pipes {
				if at := p.take(n); at.After(out) {
					out = at
				}
			}
			time.Sleep(time.Until(out) - queueLimit)
			queue <- packet{out.Add(delay), b[:n]}
		}
		if err != nil {
			if err != io.EOF {
				src.Close()
			}
			break
		}
	}
	close(queue)
	<-done
}

// Dead returns n addresses that never answer, as most addresses from a tracker do.
func Dead(tb testing.TB, n int) []torrent.PeerInfo {
	tb.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { syscall.Close(fd) })
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{}); err != nil {
		tb.Fatal(err)
	}
	if err := syscall.Listen(fd, 0); err != nil {
		tb.Fatal(err)
	}
	name, err := syscall.Getsockname(fd)
	if err != nil {
		tb.Fatal(err)
	}
	port := name.(*syscall.SockaddrInet4).Port
	// Linux ignores connection attempts while the queue of unaccepted connections is full.
	for range 4 {
		c, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond)
		if err != nil {
			break
		}
		tb.Cleanup(func() { c.Close() })
	}
	var out []torrent.PeerInfo
	for i := range n {
		out = append(out, torrent.PeerInfo{Addr: &net.TCPAddr{IP: net.IPv4(127, 2, byte(i>>8), byte(i)+1), Port: port}})
	}
	return out
}
