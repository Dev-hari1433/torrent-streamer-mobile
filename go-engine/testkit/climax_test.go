package testkit_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"golang.org/x/time/rate"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/ringstore"
	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/session"
	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/testkit"
)

const mib = 1 << 20

// climaxSwarm is the swarm of the v1.1 specification: 3 fast peers, 10 of medium speed and 2 that
// stop sending, all 50 ms away, on a line of 320 Mbit/s.
func climaxSwarm() (links []testkit.Link) {
	line := &testkit.Pipe{BytesPerSec: 40_000_000}
	add := func(n, speed int, stallAfter int64) {
		for range n {
			links = append(links, testkit.Link{
				RTT: 50 * time.Millisecond, Shared: line, StallAfter: stallAfter,
				Down: &testkit.Pipe{BytesPerSec: speed},
			})
		}
	}
	add(3, 10_000_000, 0)
	add(10, 1_000_000, 0)
	add(2, 10_000_000, 3*mib)
	return links
}

// TestClimaxSeek measures what someone sees who jumps from the start of a huge film to its
// climax: the time until the first byte arrives there, and until the player has enough to go on.
func TestClimaxSeek(t *testing.T) {
	for _, c := range []struct {
		name  string
		size  int64
		piece int64
		fast  bool
		// The longest median times allowed, to the first byte and to the first 2 MiB.
		first, enough time.Duration
	}{
		{"30 GB, 16 MiB pieces, fast seek", 30e9, 16 * mib, true, 350 * time.Millisecond, 700 * time.Millisecond},
		{"30 GB, 16 MiB pieces, verified", 30e9, 16 * mib, false, 1500 * time.Millisecond, 1500 * time.Millisecond},
		{"120 GB, 64 MiB pieces, fast seek", 120e9, 64 * mib, true, 350 * time.Millisecond, 700 * time.Millisecond},
	} {
		t.Run(c.name, func(t *testing.T) { climaxSeek(t, c.size, c.piece, c.fast, c.first, c.enough) })
	}
}

func climaxSeek(t *testing.T, size, piece int64, fast bool, maxFirst, maxEnough time.Duration) {
	content := testkit.NewContent(t, "Film.mkv", piece, 3, testkit.File{Size: size})
	links := climaxSwarm()
	magnet := "magnet:?xt=urn:btih:" + content.MetaInfo.HashInfoBytes().HexString()
	for i, p := range testkit.Seed(t, content, make([]testkit.Faults, len(links))...) {
		magnet += "&x.pe=" + url.QueryEscape(testkit.Connect(t, p, links[i]).Addr.String())
	}
	s, err := session.OpenMagnet(session.Config{
		CacheDir: t.TempDir(), Upload: rate.NewLimiter(rate.Inf, mib), MaxPeers: 200,
		TelemetryInterval: time.Second, Logger: slog.New(slog.DiscardHandler), Emit: func(string, any) {},
		FastSeek: fast,
		Tune: func(c *torrent.ClientConfig) {
			c.NoDHT, c.DisableTrackers, c.DisableUTP, c.DisableIPv6 = true, true, true, true
			c.ListenHost = testkit.ClientConfig().ListenHost
		},
	}, session.Network{Connected: true, DownloadsAllowed: true, Generation: 1}, magnet)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	t.Cleanup(func() {
		if err := s.Stop(10 * time.Second); err != nil {
			t.Error(err)
		}
	})
	await := func(want session.State) {
		t.Helper()
		for end := time.Now().Add(60 * time.Second); s.State() != want; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("state %v, want %v", s.State(), want)
			}
		}
	}
	await(session.SelectingFile)
	info, err := s.SelectFile(0, ringstore.Memory{AvailBytes: 4 << 30}, 1<<40)
	if err != nil {
		t.Fatal(err)
	}
	await(session.Streaming)

	// watch opens the film at off and reads for a while at 40 Mbit/s, like a player whose
	// buffer is full.
	watch := func(off int64, limit time.Duration) (first, enough time.Duration) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
		req.Header.Set("Authorization", "Bearer "+info.AuthToken)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", off))
		start := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		read := func(n int) {
			got, want := make([]byte, n), make([]byte, n)
			if _, err := io.ReadFull(resp.Body, got); err != nil {
				t.Fatal(err)
			}
			_, _ = content.ReadAt(want, off)
			if !slices.Equal(got, want) {
				t.Fatalf("wrong bytes at %d", off)
			}
			off += int64(n)
		}
		read(1)
		first = time.Since(start)
		read(2*mib - 1)
		enough = time.Since(start)
		for time.Since(start) < limit {
			read(mib)
			time.Sleep(200 * time.Millisecond)
		}
		return first, enough
	}
	var firsts, enoughs []time.Duration
	var each []string
	climax := size * 85 / 100 / piece * piece
	// Where the scene begins inside its piece is up to chance.
	for i, share := range []int64{10, 50, 90, 30, 70} {
		watch(int64(i)*20*piece, 4*time.Second)
		first, enough := watch(climax+int64(i)*20*piece+piece*share/100, 0)
		firsts, enoughs = append(firsts, first), append(enoughs, enough)
		each = append(each, fmt.Sprintf("%d%%: %d/%d", share, first.Milliseconds(), enough.Milliseconds()))
	}
	slices.Sort(firsts)
	slices.Sort(enoughs)
	t.Logf("jump to 85%%: first byte after %d ms, 2 MiB after %d ms (medians; slowest %d and %d ms; %s)",
		firsts[2].Milliseconds(), enoughs[2].Milliseconds(), firsts[4].Milliseconds(), enoughs[4].Milliseconds(),
		strings.Join(each, ", "))
	if raceEnabled {
		return
	}
	if firsts[2] > maxFirst || enoughs[2] > maxEnough {
		t.Errorf("slower than %v and %v", maxFirst, maxEnough)
	}
}
