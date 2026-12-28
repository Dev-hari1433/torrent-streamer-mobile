package session

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/testkit"
)

type group struct {
	n    int
	link testkit.Link
}

func (g group) of(shared *testkit.Pipe, rtt time.Duration) (out []testkit.Link) {
	for range g.n {
		l := g.link
		l.RTT, l.Shared = rtt, shared
		if l.Down != nil {
			l.Down = &testkit.Pipe{BytesPerSec: l.Down.BytesPerSec}
		}
		out = append(out, l)
	}
	return out
}

func at(bytesPerSec int) testkit.Link {
	return testkit.Link{Down: &testkit.Pipe{BytesPerSec: bytesPerSec}}
}

// The swarms that a phone on a 300 Mbit/s line meets. Every torrent client reaches the
// speed of the line only if it copes with the round trip time, with peers that are slow,
// and with peers that stop.
func TestThroughput(t *testing.T) {
	const line = 40_000_000 // bytes per second
	healthy := []group{{20, testkit.Link{}}}
	mixed := []group{
		{6, at(8_000_000)}, {10, at(1_000_000)}, {6, at(100_000)},
		{4, testkit.Link{StallAfter: 3 * mib}},
	}
	for _, c := range []struct {
		name   string
		rtt    time.Duration
		piece  int64
		line   int
		groups []group
		dead   int
		// What must be reached, as a share of what the line and the peers can deliver.
		speed float64
		// The bit rate of the film played afterwards, in bytes per second.
		film int
	}{
		{"healthy 1 MiB pieces", 50 * time.Millisecond, 1 * mib, line, healthy, 0, 0.8, 12_000_000},
		{"healthy 16 MiB pieces", 50 * time.Millisecond, 16 * mib, line, healthy, 0, 0.8, 12_000_000},
		{"far away 4 MiB pieces", 150 * time.Millisecond, 4 * mib, line, healthy, 0, 0.7, 12_000_000},
		{"mixed 1 MiB pieces", 50 * time.Millisecond, 1 * mib, line, mixed, 60, 0.6, 12_000_000},
		{"mixed 16 MiB pieces", 50 * time.Millisecond, 16 * mib, line, mixed, 60, 0.6, 12_000_000},
		{"one peer", 100 * time.Millisecond, 4 * mib, 0, []group{{1, at(20_000_000)}}, 0, 0.8, 8_000_000},
	} {
		t.Run(c.name, func(t *testing.T) {
			content := film(t, c.piece, 6<<30)
			var shared *testkit.Pipe
			if c.line > 0 {
				shared = &testkit.Pipe{BytesPerSec: c.line}
			}
			var links []testkit.Link
			total := 0
			for _, g := range c.groups {
				links = append(links, g.of(shared, c.rtt)...)
				switch {
				case g.link.StallAfter > 0:
				case g.link.Down == nil:
					total = c.line
				default:
					total += g.n * g.link.Down.BytesPerSec
				}
			}
			if c.line > 0 {
				total = min(total, c.line)
			}
			peers := testkit.Dead(t, c.dead)
			for i, p := range testkit.Seed(t, content, make([]testkit.Faults, len(links))...) {
				peers = append(peers, testkit.Connect(t, p, links[i]))
			}
			h := openTest(t, content, peers)
			opened := time.Now()
			h.selectFile(0, plenty)
			h.await(Streaming)
			ready := time.Since(opened)

			body := h.stream(0)
			warmup := h.take(body, 2*time.Second, 0, 0)
			got := h.take(body, 6*time.Second, 0, 0)
			speed := float64(got.bytes) / got.took.Seconds()
			// Now like the player: 2 seconds in hand, then one second of film per second.
			play := h.take(body, 8*time.Second, c.film, 2*time.Second)
			st := h.Session.t.Stats()
			wasted := st.BytesReadData.Int64() - st.BytesReadUsefulData.Int64()
			t.Logf("ready in %.1f s, first 2 s at %.1f MB/s, then %.1f of %.0f MB/s, film of %.0f Mbit/s stopped %d times, wasted %.1f%%",
				ready.Seconds(), float64(warmup.bytes)/warmup.took.Seconds()/1e6, speed/1e6, float64(total)/1e6,
				float64(c.film)*8/1e6, play.stops, 100*float64(wasted)/float64(st.BytesReadData.Int64()))
			if raceEnabled {
				return
			}
			if speed < c.speed*float64(total) {
				t.Errorf("%.1f MB/s, want %.1f", speed/1e6, c.speed*float64(total)/1e6)
			}
			if play.stops > 0 {
				t.Errorf("the film stopped %d times", play.stops)
			}
		})
	}
}

func (h *harness) stream(off int64) io.Reader {
	h.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	resp, err := h.get(ctx, off)
	if err != nil {
		cancel()
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { cancel(); resp.Body.Close() })
	return resp.Body
}

type taken struct {
	bytes int64
	took  time.Duration
	stops int
}

// take reads for a time. With a bit rate it reads no more than the player's buffer of
// 32 MiB ahead of the film, and counts how often the film has to stop for data.
func (h *harness) take(r io.Reader, limit time.Duration, bitRate int, inHand time.Duration) (out taken) {
	h.t.Helper()
	b := make([]byte, 256<<10)
	start := time.Now()
	film := start.Add(inHand) // when the film's first byte is due
	for time.Since(start) < limit {
		if bitRate > 0 {
			due := film.Add(time.Duration(float64(out.bytes) / float64(bitRate) * float64(time.Second)))
			ahead := time.Duration(float64(32*mib) / float64(bitRate) * float64(time.Second))
			time.Sleep(time.Until(due.Add(-ahead)))
		}
		n, err := io.ReadFull(r, b)
		if err != nil {
			h.t.Fatal(err)
		}
		if bitRate > 0 {
			due := film.Add(time.Duration(float64(out.bytes) / float64(bitRate) * float64(time.Second)))
			if late := time.Since(due); late > 0 {
				out.stops++
				film = film.Add(late + inHand)
			}
		}
		out.bytes += int64(n)
	}
	out.took = time.Since(start)
	return out
}
