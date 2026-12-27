package streamserver

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/testkit"
)

const hash = "0123456789abcdef0123456789abcdef01234567"

func content(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i * 31 >> 3)
	}
	return b
}

func bytesFile(index int, name string, b []byte) File {
	return File{Index: index, Name: name, Size: int64(len(b)),
		Open: func(_ context.Context, off int64) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(b[off:])), nil
		}}
}

// stuckFile never delivers data. open counts the readers in use.
func stuckFile(index int, video bool, open *atomic.Int32) File {
	return File{Index: index, Name: "v.mkv", Size: 1 << 40, Video: video,
		Open: func(ctx context.Context, _ int64) (io.ReadCloser, error) {
			open.Add(1)
			return &stuck{ctx, open}, nil
		}}
}

type stuck struct {
	ctx  context.Context
	open *atomic.Int32
}

func (s *stuck) Read([]byte) (int, error) { <-s.ctx.Done(); return 0, s.ctx.Err() }
func (s *stuck) Close() error             { s.open.Add(-1); return nil }

func start(t *testing.T, files ...File) (*Server, *http.Client) {
	t.Helper()
	testkit.CheckLeaks(t)
	s, err := Start(hash, files)
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Transport: &http.Transport{}}
	t.Cleanup(func() {
		c.CloseIdleConnections()
		if err := s.Close(t.Context()); err != nil && t.Context().Err() == nil {
			t.Error(err)
		}
	})
	return s, c
}

func request(t *testing.T, s *Server, method, url string, hdr ...string) *http.Request {
	t.Helper()
	r, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+s.Token())
	for i := 0; i < len(hdr); i += 2 {
		if hdr[i] == "Host" {
			r.Host = hdr[i+1]
		} else {
			r.Header.Set(hdr[i], hdr[i+1])
		}
	}
	return r
}

func TestRanges(t *testing.T) {
	data := content(1000)
	s, c := start(t, bytesFile(3, "film.mkv", data))
	etag := `"` + hash + `-3"`
	for _, tc := range []struct {
		rng, ifRange string
		status       int
		from, to     int // inclusive
	}{
		{"", "", 200, 0, 999},
		{"bytes=0-", "", 206, 0, 999},
		{"bytes=100-199", "", 206, 100, 199},
		{"bytes=100-5000", "", 206, 100, 999},
		{"bytes=999-", "", 206, 999, 999},
		{"bytes=999-999", "", 206, 999, 999},
		{"bytes=-10", "", 206, 990, 999},
		{"bytes=-5000", "", 206, 0, 999},
		{"bytes=1000-", "", 416, 0, 0},
		{"bytes=99999999999-", "", 416, 0, 0},
		{"bytes=-0", "", 416, 0, 0},
		{"bytes=5-2", "", 200, 0, 999},
		{"bytes=", "", 200, 0, 999},
		{"bytes=-", "", 200, 0, 999},
		{"bytes=a-b", "", 200, 0, 999},
		{"bytes=+1-2", "", 200, 0, 999},
		{"bytes=99999999999999999999-", "", 200, 0, 999},
		{"items=0-5", "", 200, 0, 999},
		{"bytes=0-1,5-6", "", 200, 0, 999},
		{"bytes=5-6", etag, 206, 5, 6},
		{"bytes=5-6", `"other"`, 200, 0, 999},
	} {
		for _, method := range []string{"GET", "HEAD"} {
			name := fmt.Sprintf("%s %q if-range %q", method, tc.rng, tc.ifRange)
			r := request(t, s, method, s.URL(3))
			if tc.rng != "" {
				r.Header.Set("Range", tc.rng)
			}
			if tc.ifRange != "" {
				r.Header.Set("If-Range", tc.ifRange)
			}
			res, err := c.Do(r)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != tc.status {
				t.Errorf("%s: status %d, %v", name, res.StatusCode, err)
				continue
			}
			h := res.Header
			if h.Get("Accept-Ranges") != "bytes" || h.Get("ETag") != etag || h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("%s: headers %v", name, h)
			}
			wantRange := ""
			switch tc.status {
			case 416:
				wantRange = "bytes */1000"
			case 206:
				wantRange = fmt.Sprintf("bytes %d-%d/1000", tc.from, tc.to)
			}
			if h.Get("Content-Range") != wantRange {
				t.Errorf("%s: Content-Range %q", name, h.Get("Content-Range"))
			}
			if tc.status == 416 {
				if len(body) != 0 {
					t.Errorf("%s: 416 has a body", name)
				}
				continue
			}
			if res.ContentLength != int64(tc.to-tc.from+1) || h.Get("Content-Type") != "video/x-matroska" {
				t.Errorf("%s: length %d type %q", name, res.ContentLength, h.Get("Content-Type"))
			}
			if method == "GET" && !bytes.Equal(body, data[tc.from:tc.to+1]) {
				t.Errorf("%s: wrong body", name)
			}
		}
	}
}

func TestStatusCodes(t *testing.T) {
	s, c := start(t, bytesFile(0, "a.mp4", content(10)))
	base := strings.TrimSuffix(s.URL(0), "/stream/"+hash+"/0")
	for _, tc := range []struct {
		name, method, path string
		hdr                []string
		status             int
	}{
		{"ok", "GET", "/stream/" + hash + "/0", nil, 200},
		{"no token", "GET", "/stream/" + hash + "/0", []string{"Authorization", ""}, 401},
		{"wrong token", "GET", "/stream/" + hash + "/0", []string{"Authorization", "Bearer " + strings.Repeat("0", 32)}, 401},
		{"other scheme", "GET", "/stream/" + hash + "/0", []string{"Authorization", "Basic x"}, 401},
		{"other infohash", "GET", "/stream/" + strings.Repeat("0", 40) + "/0", nil, 404},
		{"unselected file", "GET", "/stream/" + hash + "/1", nil, 404},
		{"leading zero", "GET", "/stream/" + hash + "/00", nil, 404},
		{"root", "GET", "/", nil, 404},
		{"traversal", "GET", "/stream/" + hash + "/../../etc", nil, 404},
		{"post", "POST", "/stream/" + hash + "/0", nil, 405},
		{"rebinding", "GET", "/stream/" + hash + "/0", []string{"Host", "evil.example"}, 421},
		{"localhost", "GET", "/stream/" + hash + "/0", []string{"Host", "localhost"}, 421},
	} {
		res, err := c.Do(request(t, s, tc.method, base+tc.path, tc.hdr...))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != tc.status || (tc.status >= 400 && len(body) != 0) {
			t.Errorf("%s: status %d body %q", tc.name, res.StatusCode, body)
		}
		if tc.status == 405 && res.Header.Get("Allow") != "GET, HEAD" {
			t.Errorf("Allow %q", res.Header.Get("Allow"))
		}
	}
	if !strings.HasPrefix(s.URL(0), "http://127.0.0.1:") || len(s.Token()) != 32 {
		t.Errorf("url %s token %s", s.URL(0), s.Token())
	}
}

func TestStoppingReturns503(t *testing.T) {
	s, _ := start(t, bytesFile(0, "a.mp4", content(10)))
	s.mu.Lock()
	s.stopping = true
	s.mu.Unlock()
	w := &recorder{h: http.Header{}}
	s.serve(w, request(t, s, "GET", s.URL(0)))
	if w.status != 503 {
		t.Errorf("status %d", w.status)
	}
}

type recorder struct {
	h      http.Header
	status int
}

func (r *recorder) Header() http.Header         { return r.h }
func (r *recorder) Write(b []byte) (int, error) { return len(b), nil }
func (r *recorder) WriteHeader(s int)           { r.status = s }

func eventually(t *testing.T, limit time.Duration, what string, ok func() bool) time.Duration {
	t.Helper()
	begin := time.Now()
	for !ok() {
		if time.Since(begin) > limit {
			t.Fatalf("%s: not within %v", what, limit)
		}
		time.Sleep(time.Millisecond)
	}
	return time.Since(begin)
}

func TestHeadersBeforeDataAndDisconnect(t *testing.T) {
	var open atomic.Int32
	s, c := start(t, stuckFile(0, true, &open))
	ctx, cancel := context.WithCancel(t.Context())
	begin := time.Now()
	res, err := c.Do(request(t, s, "GET", s.URL(0), "Range", "bytes=5000000000-").WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 206 || time.Since(begin) > time.Second {
		t.Errorf("status %d after %v", res.StatusCode, time.Since(begin))
	}
	if got := res.Header.Get("Content-Range"); got != "bytes 5000000000-1099511627775/1099511627776" {
		t.Errorf("Content-Range %q", got)
	}
	eventually(t, time.Second, "open", func() bool { return open.Load() == 1 })
	cancel()
	res.Body.Close()
	if d := eventually(t, 100*time.Millisecond, "handler return", func() bool { return open.Load() == 0 }); d > 100*time.Millisecond {
		t.Error(d)
	}
}

func TestSupersede(t *testing.T) {
	var video, sub atomic.Int32
	s, c := start(t, stuckFile(0, true, &video), stuckFile(1, false, &sub))
	get := func(i int) *http.Response {
		res, err := c.Do(request(t, s, "GET", s.URL(i)))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	subRes := get(1)
	defer subRes.Body.Close()
	first := get(0)
	defer first.Body.Close()
	res, err := c.Do(request(t, s, "HEAD", s.URL(0)))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	time.Sleep(20 * time.Millisecond)
	if video.Load() != 1 || sub.Load() != 1 {
		t.Fatalf("open: video %d sub %d", video.Load(), sub.Load())
	}
	before := runtime.NumGoroutine()
	for range 200 {
		get(0).Body.Close()
	}
	if _, err := first.Body.Read(make([]byte, 1)); err == nil || err == io.EOF {
		t.Errorf("superseded body ended cleanly: %v", err)
	}
	eventually(t, time.Second, "old handlers", func() bool { return video.Load() == 0 })
	if sub.Load() != 1 {
		t.Error("subtitle request was cancelled")
	}
	c.CloseIdleConnections()
	if n, ok := testkit.Settle(before, 2*time.Second); !ok {
		t.Errorf("goroutines grew from %d to %d", before, n)
	}
}

func TestCloseAbortsBodies(t *testing.T) {
	var open atomic.Int32
	s, c := start(t, stuckFile(0, true, &open))
	res, err := c.Do(request(t, s, "GET", s.URL(0)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if err := s.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if open.Load() != 0 {
		t.Error("handler outlived Close")
	}
	if _, err := io.ReadAll(res.Body); err == nil {
		t.Error("body ended cleanly")
	}
}

// A paused player stops reading. The handler must wait rather than give up.
func TestSlowReaderIsNotCutOff(t *testing.T) {
	data := content(32 << 20)
	s, c := start(t, bytesFile(0, "a.mkv", data))
	res, err := c.Do(request(t, s, "GET", s.URL(0)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	time.Sleep(1500 * time.Millisecond)
	got, err := io.ReadAll(res.Body)
	if err != nil || !bytes.Equal(got, data) {
		t.Errorf("%d bytes, %v", len(got), err)
	}
}

func TestIdleConnectionsAreBounded(t *testing.T) {
	s, _ := start(t, bytesFile(0, "a.mkv", content(10)))
	var conns []net.Conn
	for range 12 {
		c, err := net.Dial("tcp4", s.host)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		r := request(t, s, "GET", s.URL(0))
		r.Write(c)
		res, err := http.ReadResponse(bufio.NewReader(c), r)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		conns = append(conns, c)
	}
	eventually(t, time.Second, "idle limit", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.conns <= maxConnections
	})
	conns[0].SetReadDeadline(time.Now().Add(time.Second))
	if _, err := conns[0].Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("oldest connection still open: %v", err)
	}
}

func FuzzParseRange(f *testing.F) {
	for _, s := range []string{"bytes=0-", "bytes=-1", "bytes=5-9", "bytes=1-2,3-4", "bytes=-"} {
		f.Add(s, int64(100))
	}
	f.Fuzz(func(t *testing.T, h string, size int64) {
		if size < 0 {
			return
		}
		start, end, res := parseRange(h, size)
		if res == rangeOK && (start < 0 || end < start || end >= size) {
			t.Errorf("parseRange(%q, %d) = %d, %d", h, size, start, end)
		}
	})
}
