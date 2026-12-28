package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"golang.org/x/time/rate"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/ringstore"
	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/telemetry"
	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/testkit"
)

const mib = 1 << 20

var (
	online = Network{Connected: true, DownloadsAllowed: true, Generation: 1}
	plenty = ringstore.Memory{AvailBytes: 4 << 30}
)

type event struct {
	kind string
	data any
}

type recorder struct {
	mu     sync.Mutex
	events []event
	added  chan struct{}
}

func (r *recorder) emit(kind string, data any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event{kind, data})
	select {
	case r.added <- struct{}{}:
	default:
	}
}

func (r *recorder) all(kind string) (out []any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		if e.kind == kind {
			out = append(out, e.data)
		}
	}
	return out
}

func (r *recorder) states() (out []State) {
	for _, d := range r.all("STATE") {
		out = append(out, d.(map[string]any)["to"].(State))
	}
	return out
}

type harness struct {
	*Session
	t       testing.TB
	c       *testkit.Content
	rec     *recorder
	client  *http.Client
	info    *StreamInfo
	fileOff int64
}

func testConfig(t testing.TB, rec *recorder) Config {
	return Config{
		CacheDir: t.TempDir(), Upload: rate.NewLimiter(rate.Inf, 1<<20), PEX: true, UTP: true,
		MaxPeers: 100, TelemetryInterval: 200 * time.Millisecond, FastSeek: true,
		Logger: slog.New(slog.DiscardHandler), Emit: rec.emit,
		Tune: func(c *torrent.ClientConfig) {
			l := testkit.ClientConfig()
			c.NoDHT, c.DisableTrackers, c.DisableUTP, c.DisableIPv6, c.ListenHost = true, true, true, true, l.ListenHost
		},
	}
}

func openTest(t testing.TB, c *testkit.Content, peers []torrent.PeerInfo) *harness {
	t.Helper()
	return openWith(t, c, peers, func(*Config) {})
}

func openWith(t testing.TB, c *testkit.Content, peers []torrent.PeerInfo, change func(*Config)) *harness {
	t.Helper()
	h := &harness{t: t, c: c, rec: &recorder{added: make(chan struct{}, 1)}}
	cfg := testConfig(t, h.rec)
	change(&cfg)
	s, err := OpenTorrent(cfg, online, c.TorrentBytes(t))
	if err != nil {
		t.Fatal(err)
	}
	h.Session = s
	h.client = &http.Client{Transport: &http.Transport{}}
	t.Cleanup(func() {
		h.client.CloseIdleConnections()
		if err := s.Stop(10 * time.Second); err != nil {
			t.Error(err)
		}
	})
	s.t.AddPeers(peers)
	h.await(SelectingFile)
	return h
}

func (h *harness) await(want State) {
	h.t.Helper()
	if !within(20*time.Second, func() bool { return h.State() == want }) {
		h.t.Fatalf("state %v, want %v", h.State(), want)
	}
}

func (h *harness) eventually(limit time.Duration, ok func() bool, what string) {
	h.t.Helper()
	if !within(limit, ok) {
		h.t.Fatal(what)
	}
}

func within(limit time.Duration, ok func() bool) bool {
	for deadline := time.Now().Add(limit); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			return false
		}
	}
	return true
}

func (h *harness) selectFile(i int, mem ringstore.Memory) {
	h.t.Helper()
	info, err := h.SelectFile(i, mem, 1<<40)
	if err != nil {
		h.t.Fatal(err)
	}
	h.info = info
	h.fileOff = h.Session.t.Files()[i].Offset()
}

func (h *harness) get(ctx context.Context, off int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.info.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+h.info.AuthToken)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-", off))
	return h.client.Do(req)
}

// read fetches n bytes from off on a new request and compares them.
func (h *harness) read(off int64, n int) time.Duration {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	start := time.Now()
	resp, err := h.get(ctx, off)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		h.t.Fatalf("status %d", resp.StatusCode)
	}
	h.compare(resp.Body, off, n)
	return time.Since(start)
}

func (h *harness) compare(r io.Reader, off int64, n int) {
	h.t.Helper()
	got, want := make([]byte, 64<<10), make([]byte, 64<<10)
	for n > 0 {
		k := min(n, len(got))
		if _, err := io.ReadFull(r, got[:k]); err != nil {
			h.t.Fatalf("at %d: %v (state %v, %+v)", off, err, h.State(), h.current().lastUpdate())
		}
		if _, err := h.c.ReadAt(want[:k], h.fileOff+off); err != nil {
			h.t.Fatal(err)
		}
		if !bytes.Equal(got[:k], want[:k]) {
			h.t.Fatalf("wrong bytes at %d", off)
		}
		off += int64(k)
		n -= k
	}
}

func codeOf(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func film(t testing.TB, pieceLen int64, size int64) *testkit.Content {
	return testkit.NewContent(t, "Film.mkv", pieceLen, 16, testkit.File{Size: size})
}

func TestPlaysToTheEnd(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 200*mib+12345)
	h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{}, testkit.Faults{}))
	h.selectFile(0, plenty)
	if h.info.SlotCount != 64 || h.info.Mode != ringstore.ModeRAM || h.info.ContentType != "video/x-matroska" {
		t.Errorf("%+v", h.info)
	}
	h.read(0, 200*mib+12345)
	if u := h.store.Usage(); u.Slots != 64 || u.Used > 64 {
		t.Errorf("%+v", u)
	}
	// S8 and S9: nothing outside the window is requested.
	if d := h.store.Usage().DiscardedBytes; d > 2*mib {
		t.Errorf("%d bytes had no slot", d)
	}
	if err := h.Stop(3 * time.Second); err != nil {
		t.Error(err)
	}
	want := []State{ResolvingMeta, SelectingFile, Prebuffering, Streaming, Stopping, CleanedUp}
	if got := h.rec.states(); !slices.Equal(got, want) {
		t.Errorf("states %v", got)
	}
	last := h.rec.all("TELEMETRY")
	if s := last[len(last)-1].(telemetry.Sample); s.DownloadedMB == 0 || s.PeersConnected != 2 || s.CacheCapMB == 0 || s.FileBytes != c.Total {
		t.Errorf("%+v", s)
	}
}

// Every piece length works, and the swarm never makes the ring grow.
func TestPieceLengths(t *testing.T) {
	for _, tc := range []struct{ piece, size int64 }{{32 << 10, 80 * mib}, {16 * mib, 400 * mib}, {32 * mib, 640 * mib}} {
		for _, mode := range []ringstore.Mode{ringstore.ModeRAM, ringstore.ModeDisk} {
			t.Run(fmt.Sprintf("%d_%s", tc.piece, mode), func(t *testing.T) {
				testkit.CheckLeaks(t)
				c := testkit.NewContent(t, "Film.mkv", tc.piece, 3, testkit.File{Size: tc.size})
				h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{}, testkit.Faults{}))
				h.selectFile(0, ringstore.Memory{Force: mode})
				slots := h.info.SlotCount
				h.read(0, int(min(2*tc.piece, 8*mib)))
				h.read(tc.size/2, int(min(2*tc.piece, 8*mib)))
				h.read(tc.size-1, 1)
				if u := h.store.Usage(); h.info.Mode != mode || u.Slots != slots || u.Used > slots {
					t.Errorf("%s %+v", h.info.Mode, u)
				}
				if left, err := os.ReadDir(filepath.Join(h.cfg.CacheDir, "torrent_stream")); mode == ringstore.ModeDisk && (err != nil || len(left) > 0) {
					t.Errorf("visible ring file: %v %v", left, err)
				}
			})
		}
	}
}

func TestLargeFileAndMidPieceStart(t *testing.T) {
	testkit.CheckLeaks(t)
	const size = 40 << 30
	c := testkit.NewContent(t, "Pack", 16*mib, 3,
		testkit.File{Path: []string{"cover.jpg"}, Size: 12345},
		testkit.File{Path: []string{"Film.mkv"}, Size: size},
		testkit.File{Path: []string{"notes.txt"}, Size: 999})
	h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{}, testkit.Faults{}))
	h.selectFile(1, plenty)
	h.read(0, mib)
	h.read(5<<30+7, 2*mib)
	h.read(size-1, 1)
	h.read(39<<30, mib)
}

// S9: many seeks leave no readers behind.
func TestManySeeks(t *testing.T) {
	testkit.CheckLeaks(t)
	seeks := 500
	if testing.Short() {
		seeks = 50
	}
	c := film(t, 256<<10, 2<<30)
	h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{}, testkit.Faults{}, testkit.Faults{}, testkit.Faults{}))
	h.selectFile(0, plenty)
	h.read(0, 9*mib)
	h.await(Streaming)
	before := runtime.NumGoroutine()
	rng := rand.New(rand.NewPCG(7, 7))
	var times []time.Duration
	for i := range seeks {
		off := rng.Int64N(c.Total - 256<<10)
		d := h.read(off, 256<<10)
		times = append(times, d)
		if d > 2*time.Second {
			t.Errorf("seek %d to %d took %v", i, off, d)
		}
	}
	slices.Sort(times)
	t.Logf("%d seeks: median %v, p99 %v, max %v", seeks, times[seeks/2], times[seeks*99/100], times[seeks-1])
	h.client.CloseIdleConnections()
	if n, ok := testkit.Settle(before+8, 5*time.Second); !ok {
		t.Errorf("goroutines grew from %d to %d", before, n)
	}
}

// S9: the library's own read-ahead must not widen the window.
func TestOnlyTheWindowIsRequested(t *testing.T) {
	testkit.CheckLeaks(t)
	h := openTest(t, film(t, 1*mib, 600*mib), nil)
	h.selectFile(0, plenty)
	resp, err := h.get(context.Background(), 200*mib)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	h.eventually(5*time.Second, func() bool { return h.current().waiting.Load() && h.current().lastUpdate().Piece == 200 }, "no request")
	u := h.current().lastUpdate()
	wanted := 0
	for i := range 588 { // The rest is the tail anchor.
		if h.Session.t.PieceState(i).Priority != 0 {
			if wanted++; !u.Window.Contains(i) {
				t.Errorf("piece %d is requested outside %v", i, u.Window)
			}
		}
	}
	if wanted == 0 {
		t.Error("nothing is requested")
	}
}

// S6: opening a torrent must not hash the empty ring.
func TestOpeningChecksNothing(t *testing.T) {
	testkit.CheckLeaks(t)
	h := openTest(t, testkit.NewContent(t, "Film.mkv", 16*mib, 1, testkit.File{Size: 80 << 30}), nil)
	for deadline := time.Now().Add(300 * time.Millisecond); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		for _, r := range h.Session.t.PieceStateRuns() {
			if r.Checking || r.QueuedForHash || r.Hashing {
				t.Fatalf("%d pieces are being checked", r.Length)
			}
		}
	}
	if st := h.Session.t.Stats(); st.PiecesHashedBad.Int64() != 0 {
		t.Errorf("%d pieces were hashed", st.PiecesHashedBad.Int64())
	}
}

// Rapid scrubbing abandons requests before they get any data.
func TestScrubbing(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 1<<30)
	h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{}, testkit.Faults{}))
	h.selectFile(0, plenty)
	h.read(0, 9*mib)
	var wg sync.WaitGroup
	for i := range 40 {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		wg.Go(func() {
			defer cancel()
			if resp, err := h.get(ctx, int64(i)*20*mib); err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		})
		time.Sleep(10 * time.Millisecond)
	}
	wg.Wait()
	if d := h.read(500*mib, mib); d > 2*time.Second {
		t.Errorf("took %v after scrubbing", d)
	}
}

// Pieces near the playhead complete before later ones.
func TestDownloadsInOrder(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 600*mib)
	slow := testkit.Faults{UploadBytesPerSec: 4 * mib}
	h := openTest(t, c, testkit.Seed(t, c, slow, slow, slow))
	sub := h.Session.t.SubscribePieceStateChanges()
	defer sub.Close()
	h.selectFile(0, plenty)
	var order []int
	for len(order) < 20 {
		select {
		case ev := <-sub.Values:
			if ev.Complete && ev.Index < 500 {
				order = append(order, ev.Index)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("only %v completed", order)
		}
	}
	t.Log(order)
	// Requests already queued at a peer cannot be reordered, and these seeders answer them in
	// any order. A queue holds 0.4 seconds of data, which is 5 pieces here.
	for i, p := range order {
		if i-p > 12 {
			t.Errorf("piece %d completed at position %d", p, i)
		}
	}
}

// One of four peers stops answering while it owes blocks of the playhead piece.
func TestStalledPeer(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 4*mib, 1<<30)
	release := make(chan struct{})
	var stalled sync.Once
	hit := make(chan struct{})
	bad := testkit.Faults{Read: func(piece int, _ int64, _ []byte) {
		if piece >= 100 {
			stalled.Do(func() { close(hit) })
			<-release
		}
	}}
	peers := testkit.Seed(t, c, bad, testkit.Faults{}, testkit.Faults{}, testkit.Faults{})
	t.Cleanup(func() { close(release) })
	h := openTest(t, c, peers)
	h.selectFile(0, plenty)
	h.read(0, 9*mib)
	d := h.read(420*mib, 4*mib)
	t.Logf("blocking piece with a stalled peer: %v", d)
	if d > 5*time.Second {
		t.Errorf("took %v", d)
	}
	for i := range 5 {
		if d := h.read(int64(440+50*i)*mib, 4*mib); d > 5*time.Second {
			t.Errorf("seek %d took %v", i, d)
		}
	}
	select {
	case <-hit:
	default:
		t.Error("the bad peer was never asked, so this tested nothing")
	}
}

// S8: a peer that sends corrupt data costs time, never wrong bytes.
func TestCorruptPeer(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 100*mib)
	bad := testkit.Faults{Read: func(_ int, _ int64, b []byte) { b[0] ^= 0xff }}
	h := openTest(t, c, testkit.Seed(t, c, bad, testkit.Faults{}, testkit.Faults{}))
	h.selectFile(0, plenty)
	h.read(0, 60*mib)
}

func TestSeekingState(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 600*mib)
	h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{UploadBytesPerSec: 20 * mib}))
	h.selectFile(0, plenty)
	h.read(0, 9*mib)
	h.await(Streaming)
	h.read(400*mib, mib)
	h.await(Streaming)
	want := []State{ResolvingMeta, SelectingFile, Prebuffering, Streaming, Seeking, Streaming}
	if got := h.rec.states(); !slices.Equal(got, want) {
		t.Errorf("states %v", got)
	}
}

func TestPauseAndResumeDownloads(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 600*mib)
	h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{}))
	h.selectFile(0, plenty)
	h.read(0, 9*mib)
	h.SetNetwork(Network{Connected: true, Generation: 1})
	done := make(chan time.Duration, 1)
	go func() { done <- h.read(300*mib, mib) }()
	select {
	case <-done:
		t.Fatal("got data while downloads were not allowed")
	case <-time.After(500 * time.Millisecond):
	}
	h.SetNetwork(online)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("did not resume")
	}
}

// phone relays connections of the engine to one peer. A new connection gets no data for a
// while, like one to a real peer that has not made room yet.
type phone struct {
	net.Listener
	mu   sync.Mutex
	gone chan struct{} // closed when the present network goes away
}

func relay(t testing.TB, i int, to fmt.Stringer, patience time.Duration) *phone {
	t.Helper()
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.3.%d:0", i+1))
	if err != nil {
		t.Fatal(err)
	}
	p := &phone{Listener: l, gone: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	t.Cleanup(func() { cancel(); l.Close(); wg.Wait() })
	first := true
	wg.Go(func() {
		for {
			a, err := l.Accept()
			if err != nil {
				return
			}
			b, err := net.Dial("tcp4", to.String())
			if err != nil {
				a.Close()
				continue
			}
			p.mu.Lock()
			gone, wait := p.gone, patience
			p.mu.Unlock()
			if first {
				wait = 0
			}
			first = false
			stop := context.AfterFunc(ctx, func() { a.Close(); b.Close() })
			for _, way := range [][2]net.Conn{{a, b}, {b, a}} {
				wg.Go(func() {
					defer stop()
					defer a.Close()
					defer b.Close()
					buf := make([]byte, 32<<10)
					time.Sleep(wait)
					for {
						n, err := way[0].Read(buf)
						select {
						case <-gone:
							// A dead network says nothing, not even that it is dead.
							n = 0
						default:
						}
						if n > 0 {
							if _, err := way[1].Write(buf[:n]); err != nil {
								return
							}
						}
						if err != nil {
							return
						}
					}
				})
			}
		}
	})
	return p
}

// loseNetwork makes every present connection silent.
func (p *phone) loseNetwork() {
	p.mu.Lock()
	defer p.mu.Unlock()
	close(p.gone)
	p.gone = make(chan struct{})
}

// The film goes on when the phone changes between Wi-Fi and mobile data, whether the old
// network still works for a while or not.
func TestNetworkChange(t *testing.T) {
	for name, tc := range map[string]struct {
		lost            bool
		patience, pause time.Duration
	}{
		// The old connections cover the time that the new ones need. A connection that closes
		// still costs a moment, as its blocks go to the end of the queue of another peer.
		"old network still works": {false, 2 * time.Second, 1200 * time.Millisecond},
		"old network is gone":     {true, 300 * time.Millisecond, 2500 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			testkit.CheckLeaks(t)
			c := film(t, 1*mib, 900*mib)
			var phones []*phone
			var peers []torrent.PeerInfo
			slow := testkit.Faults{UploadBytesPerSec: 5 * mib}
			for i, p := range testkit.Seed(t, c, slow, slow, slow, slow) {
				ph := relay(t, i, p.Addr, tc.patience)
				phones = append(phones, ph)
				peers = append(peers, torrent.PeerInfo{Addr: ph.Addr()})
			}
			h := openTest(t, c, peers)
			h.selectFile(0, plenty)
			// Read as fast as it comes, so that no buffer hides a pause.
			r := h.stream(0)
			b := make([]byte, 64<<10)
			longest := func(d time.Duration) (pause time.Duration, n int) {
				for start := time.Now(); time.Since(start) < d; n += len(b) {
					before := time.Now()
					if _, err := io.ReadFull(r, b); err != nil {
						t.Fatal(err)
					}
					pause = max(pause, time.Since(before))
				}
				return pause, n
			}
			longest(3 * time.Second)
			old := h.Session.t.PeerConns()
			if tc.lost {
				for _, p := range phones {
					p.loseNetwork()
				}
			}
			n := online
			n.Generation = 2
			h.SetNetwork(n)
			pause, got := longest(7 * time.Second)
			t.Logf("longest pause %v, then %.1f MB/s", pause.Round(time.Millisecond), float64(got)/7e6)
			if pause > tc.pause {
				t.Errorf("the film got nothing for %v", pause)
			}
			if _, n := longest(2 * time.Second); n < 24*mib {
				t.Errorf("only %d MiB in 2 seconds on the new network", n/mib)
			}
			for _, p := range h.Session.t.PeerConns() {
				if slices.Contains(old, p) {
					t.Error("kept a connection of the old network")
				}
			}
		})
	}
}

func TestSubtitlesAfterStart(t *testing.T) {
	testkit.CheckLeaks(t)
	c := testkit.NewContent(t, "Pack", 1*mib, 16,
		testkit.File{Path: []string{"Film.en.srt"}, Size: 70000},
		testkit.File{Path: []string{"Film.mkv"}, Size: 300 * mib},
		testkit.File{Path: []string{"Film.fr.ass"}, Size: 2*mib + 5})
	h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{}))
	h.selectFile(1, plenty)
	if len(h.info.Subtitles) != 2 || h.info.Subtitles[0].Language != "en" || h.info.Subtitles[1].ContentType != "text/x-ssa" {
		t.Fatalf("%+v", h.info.Subtitles)
	}
	for _, i := range []int{1, 0} {
		sub := h.info.Subtitles[i]
		f := h.Session.t.Files()[sub.FileIndex]
		req, _ := http.NewRequest(http.MethodGet, sub.URL, nil)
		req.Header.Set("Authorization", "Bearer "+h.info.AuthToken)
		resp, err := h.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		want := make([]byte, f.Length())
		_, _ = c.ReadAt(want, f.Offset())
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("subtitle %d: %d bytes, %v", i, len(got), err)
		}
	}
	h.read(0, 100*mib)
}

func TestReselect(t *testing.T) {
	testkit.CheckLeaks(t)
	c := testkit.NewContent(t, "Show", 1*mib, 16,
		testkit.File{Path: []string{"Show S01E01.mkv"}, Size: 100*mib + 3},
		testkit.File{Path: []string{"Show S01E02.mkv"}, Size: 100 * mib})
	h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{}))
	h.selectFile(0, plenty)
	h.read(0, 9*mib)
	oldURL := h.info.URL
	h.selectFile(1, ringstore.Memory{Force: ringstore.ModeDisk})
	if h.info.Mode != ringstore.ModeDisk || h.info.URL == oldURL {
		t.Errorf("%+v", h.info)
	}
	h.read(50*mib, 9*mib)
}

func TestAlone(t *testing.T) {
	var a alone
	run := func(d time.Duration, fine bool) (told int) {
		for range d / checkInterval {
			if a.tell(fine) {
				told++
			}
		}
		return told
	}
	for i, step := range []struct {
		time time.Duration
		fine bool
		want int
	}{
		{noPeersAfter - checkInterval, false, 0},
		{checkInterval, true, 0},
		{noPeersAfter - checkInterval, false, 0},
		{time.Minute, false, 1},
		{time.Minute, true, 0},
		{time.Minute, false, 1},
	} {
		if n := run(step.time, step.fine); n != step.want {
			t.Errorf("step %d: told %d times, want %d", i, n, step.want)
		}
	}
}

// Once the rest of the film is here, no peers are needed.
func TestLoadedToEnd(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 600*mib)
	h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{}))
	h.selectFile(0, plenty)
	h.read(0, 4*mib)
	if h.current().loadedToEnd() {
		t.Error("the start of a long film counts as loaded to the end")
	}
	h.read(590*mib, 4*mib)
	h.eventually(10*time.Second, h.current().loadedToEnd, "the last 10 MiB are not loaded")
	h.read(100*mib, 4*mib)
	if h.current().loadedToEnd() {
		t.Error("still counts as loaded after a seek back")
	}
}

func TestMemoryPressure(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 600*mib)
	h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{}))
	h.selectFile(0, plenty)
	h.read(0, 9*mib)
	h.SetPressure(1)
	h.SetPressure(3)
	h.eventually(3*time.Second, func() bool { return h.store.Usage().Slots == ringstore.MinSlots }, "not shrunk")
	if n := h.rec.all("NOTICE"); len(n) != 1 {
		t.Errorf("notices %v", n)
	}
	h.SetPressure(0)
	h.read(200*mib, 30*mib)
}

func TestMagnet(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 100*mib)
	peers := testkit.Seed(t, c, testkit.Faults{})
	magnet := "magnet:?xt=urn:btih:" + c.MetaInfo.HashInfoBytes().HexString()
	open := func(limit time.Duration) (*Session, *recorder) {
		rec := &recorder{added: make(chan struct{}, 1)}
		cfg := testConfig(t, rec)
		cfg.MetaTimeout = limit
		s, err := OpenMagnet(cfg, online, magnet)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Stop(5 * time.Second) })
		return s, rec
	}
	s, rec := open(0)
	if _, err := s.SelectFile(0, plenty, 0); codeOf(err) != BadState {
		t.Error(err)
	}
	s.t.AddPeers(peers)
	h := &harness{Session: s, t: t, rec: rec}
	h.await(SelectingFile)
	h.eventually(time.Second, func() bool { return len(rec.all("METADATA_READY")) == 1 }, "no metadata event")
	if m := rec.all("METADATA_READY")[0].(map[string]any); m["pieceCount"] != 100 {
		t.Errorf("%v", m)
	}
	if err := s.Stop(5 * time.Second); err != nil {
		t.Error(err)
	}

	s, rec = open(100 * time.Millisecond)
	h = &harness{Session: s, t: t, rec: rec}
	h.await(CleanedUp)
	if e := rec.all("ERROR"); len(e) != 1 || e[0].(map[string]any)["code"] != MetaTimeout {
		t.Errorf("%v", e)
	}
}

func TestRefusals(t *testing.T) {
	testkit.CheckLeaks(t)
	rec := &recorder{added: make(chan struct{}, 1)}
	cfg := testConfig(t, rec)
	for _, bad := range []string{"", "magnet:?", "http://x", "magnet:?xt=urn:btih:zz"} {
		if _, err := OpenMagnet(cfg, online, bad); codeOf(err) != BadInput {
			t.Errorf("%q: %v", bad, err)
		}
	}
	for _, bad := range []string{"", "d", "de", "d4:infoi1ee", "le"} {
		if _, err := OpenTorrent(cfg, online, []byte(bad)); codeOf(err) != BadInput {
			t.Errorf("%q: %v", bad, err)
		}
	}
	big := testkit.NewContent(t, "Film.mkv", 1024*mib, 1, testkit.File{Size: 8 << 30})
	h := openTest(t, big, nil)
	if _, err := h.SelectFile(0, plenty, 0); codeOf(err) != PieceTooLarge {
		t.Error(err)
	}
	if _, err := h.SelectFile(7, plenty, 0); codeOf(err) != BadInput {
		t.Error(err)
	}
	ok := film(t, mib, 600*mib)
	h = openTest(t, ok, nil)
	if _, err := h.SelectFile(0, ringstore.Memory{Force: ringstore.ModeDisk}, 1000); codeOf(err) != NoSpace {
		t.Error(err)
	}
	none := testkit.NewContent(t, "book.pdf", mib, 1, testkit.File{Size: mib})
	s, err := OpenTorrent(cfg, online, none.TorrentBytes(t))
	if err != nil {
		t.Fatal(err)
	}
	<-s.Done()
	if e := rec.all("ERROR"); len(e) != 1 || e[0].(map[string]any)["code"] != NoVideo {
		t.Errorf("%v", e)
	}
}

// Stop works within three seconds from every state, also with a request in flight.
func TestStopFromEveryState(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 600*mib)
	seeds := testkit.Seed(t, c, testkit.Faults{})
	stop := func(name string, h *harness) {
		t.Helper()
		start := time.Now()
		if err := h.Stop(3 * time.Second); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		t.Logf("%s: %v", name, time.Since(start).Round(time.Millisecond))
		if h.store.Usage().Slots != 0 {
			t.Errorf("%s: ring still allocated", name)
		}
	}
	rec := &recorder{added: make(chan struct{}, 1)}
	s, err := OpenMagnet(testConfig(t, rec), online, "magnet:?xt=urn:btih:"+strings.Repeat("ab", 20))
	if err != nil {
		t.Fatal(err)
	}
	stop("RESOLVING_META", &harness{Session: s, t: t})
	stop("SELECTING_FILE", openTest(t, c, nil))
	blocked := func(h *harness, off int64) {
		go func() {
			if resp, err := h.get(context.Background(), off); err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		}()
		h.eventually(5*time.Second, func() bool { return h.current().waiting.Load() }, "no request")
	}
	h := openTest(t, c, nil)
	h.selectFile(0, plenty)
	blocked(h, 0)
	stop("PREBUFFERING", h)
	h = openTest(t, c, seeds)
	h.selectFile(0, plenty)
	h.read(0, 9*mib)
	h.await(Streaming)
	stop("STREAMING", h)
	h = openTest(t, c, seeds)
	h.selectFile(0, plenty)
	h.read(0, 9*mib)
	h.await(Streaming)
	h.SetNetwork(Network{})
	blocked(h, 400*mib)
	h.await(Seeking)
	stop("SEEKING", h)
}

// A peer that offers both gets TCP, and uTP still reaches a peer that has nothing else.
func TestTCPBeforeUTP(t *testing.T) {
	c := film(t, 1*mib, 500*mib)
	both := testkit.Faults{Tune: func(c *torrent.ClientConfig) { c.DisableUTP = false }}
	only := testkit.Faults{Tune: func(c *torrent.ClientConfig) { c.DisableUTP, c.DisableTCP = false, true }}
	for _, utp := range []bool{true, false} {
		t.Run(fmt.Sprint(utp), func(t *testing.T) {
			testkit.CheckLeaks(t)
			h := openWith(t, c, testkit.Seed(t, c, both, only), func(c *Config) {
				c.UTP = utp
				tune := c.Tune
				c.Tune = func(cc *torrent.ClientConfig) { tune(cc); cc.DisableUTP = !utp }
			})
			want := map[string]string{"127.0.0.2": "tcp4"}
			if utp {
				want["127.0.0.3"] = "udp4"
			}
			got := map[string]string{}
			h.eventually(10*time.Second, func() bool {
				for _, p := range h.Session.t.PeerConns() {
					host, _, _ := net.SplitHostPort(p.RemoteAddr.String())
					got[host] = p.Network
				}
				return len(got) == len(want)
			}, fmt.Sprint("missing connections: ", want))
			if !maps.Equal(got, want) {
				t.Errorf("%v, want %v", got, want)
			}
			if h.selectFile(0, plenty); !utp {
				return
			}
			h.read(0, 9*mib)
			h.eventually(5*time.Second, func() bool {
				all := h.rec.all("TELEMETRY")
				last := all[len(all)-1].(telemetry.Sample)
				return last.PeersTCP == 1 && last.PeersUTP == 1
			}, "telemetry does not tell TCP from uTP")
		})
	}
}

// Verified pieces in the ring go to peers that lack them, as fast as the user allows.
func TestSharesWhileStreaming(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 500*mib)
	trader := testkit.Faults{
		Missing: func(p int) bool { return p%2 == 0 },
		Tune:    func(c *torrent.ClientConfig) { c.MaxUnverifiedBytes = 0 },
	}
	h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{}, trader))
	h.selectFile(0, plenty)
	h.read(0, 40*mib)
	sent := func() int64 { st := h.Session.t.Stats(); return st.BytesWrittenData.Int64() }
	h.eventually(10*time.Second, func() bool { return sent() > 5*mib }, "nothing was shared")

	quiet := online
	quiet.UploadPaused = true
	h.SetNetwork(quiet)
	time.Sleep(200 * time.Millisecond) // What was on its way.
	before := sent()
	h.read(80*mib, 40*mib)
	time.Sleep(200 * time.Millisecond)
	if n := sent(); n != before {
		t.Errorf("%d bytes shared while paused", n-before)
	}
}
