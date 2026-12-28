package session

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/anacrolix/torrent"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/telemetry"
	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/testkit"
)

// slowly makes the check of a 16 MiB piece take far longer to come than its first block.
func slowly() testkit.Faults { return testkit.Faults{UploadBytesPerSec: 8 * mib} }

func TestFastSeekDoesNotWaitForThePiece(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 16*mib, 6<<30)
	h := openTest(t, c, testkit.Seed(t, c, slowly()))
	h.selectFile(0, plenty)
	h.await(Streaming)
	if d := h.read(3<<30+5*mib+77, 1*mib); d > time.Second {
		t.Errorf("1 MiB took %v", d)
	}
	h.eventually(3*time.Second, func() bool {
		all := h.rec.all("TELEMETRY")
		last := all[len(all)-1].(telemetry.Sample)
		return last.LastSeekMs > 0 && last.LastSeekMs < 1000 && last.PeersFast == 1
	}, "telemetry does not tell of the jump")

	h.SetFastSeek(false)
	if d := h.read(1<<30+15*mib, 1*mib); d < time.Second {
		t.Errorf("the check was not awaited: %v", d)
	}
}

func TestPlayerHearsOfCorruptBytes(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 4*mib, 2<<30)
	var bad atomic.Bool
	const piece = 300
	h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{UploadBytesPerSec: 16 * mib, Read: func(p int, off int64, b []byte) {
		if p == piece && bad.Load() {
			b[0]++
		}
	}}, testkit.Faults{UploadBytesPerSec: 1 * mib}))
	h.selectFile(0, plenty)
	h.await(Streaming)
	bad.Store(true)
	resp, err := h.get(t.Context(), piece*4*mib)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 1)
	if _, err := resp.Body.Read(b); err != nil {
		t.Fatal(err)
	}
	h.eventually(20*time.Second, func() bool {
		for _, n := range h.rec.all("NOTICE") {
			if n.(map[string]any)["code"] == "BAD_DATA" {
				return true
			}
		}
		return false
	}, "nothing said about the corrupt piece")
	resp.Body.Close()
	bad.Store(false)
	h.read(piece*4*mib, 6*mib) // From here on only checked bytes of that piece.
}

// Blocks of a piece that left the ring half loaded have gone. If the library still counted them as
// present, the piece would fail its check on the way back and be loaded twice.
func TestReturnToAHalfLoadedPiece(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 16*mib, 6<<30)
	h := openTest(t, c, testkit.Seed(t, c, slowly()))
	h.selectFile(0, plenty)
	h.await(Streaming)
	h.read(2<<30, 3*mib)
	h.read(5<<30, 1*mib)
	time.Sleep(300 * time.Millisecond)
	h.read(2<<30, 16*mib)
	h.eventually(5*time.Second, func() bool { return h.store.Verified(h.current().pieceAt(2 << 30)) }, "piece not complete")
	st := h.Session.t.Stats()
	if n := st.PiecesHashedBad.Int64(); n > 0 {
		t.Errorf("%d pieces failed their check", n)
	}
}

func TestUploadSlots(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 500*mib)
	faults := []testkit.Faults{{}}
	for range 6 {
		faults = append(faults, testkit.Faults{
			UploadBytesPerSec: 1, Missing: func(p int) bool { return p > 0 },
			Tune: func(c *torrent.ClientConfig) { c.MaxUnverifiedBytes = 0 },
		})
	}
	h := openTest(t, c, testkit.Seed(t, c, faults...))
	h.eventually(10*time.Second, func() bool { return len(h.Session.t.PeerConns()) == 7 }, "peers missing")
	h.selectFile(0, plenty)
	h.await(Streaming)
	h.read(0, 20*mib)
	served := func() (n int) {
		for _, p := range h.Session.t.PeerConns() {
			if st := p.Stats(); st.BytesWrittenData.Int64() > 0 {
				n++
			}
		}
		return
	}
	h.eventually(10*time.Second, func() bool { return served() == 6 }, "not everyone is served without a limit")
	h.Session.t.SetUploadSlots(2, 0)
	sent := func() map[*torrent.PeerConn]int64 {
		out := map[*torrent.PeerConn]int64{}
		for _, p := range h.Session.t.PeerConns() {
			st := p.Stats()
			out[p] = st.BytesWrittenData.Int64()
		}
		return out
	}
	time.Sleep(300 * time.Millisecond) // What was on its way.
	before := sent()
	h.read(100*mib, 40*mib)
	time.Sleep(time.Second)
	n := 0
	for p, bytes := range sent() {
		if bytes > before[p] {
			n++
		}
	}
	if n < 1 || n > 3 {
		t.Errorf("%d peers were served, want at most 3", n)
	}
}

func TestTransportOrder(t *testing.T) {
	for _, c := range []struct {
		mode     Transport
		slow     bool
		tcp, utp time.Duration
	}{
		{"", false, 0, headStart},
		{TransportAuto, true, 0, longHeadStart},
		{TransportTCP, false, 0, longHeadStart},
		{TransportUTP, true, headStart, 0},
	} {
		tr := transport{mode: c.mode}
		tr.slowUTP.Store(c.slow)
		if tcp, utp := tr.delay(false), tr.delay(true); tcp != c.tcp || utp != c.utp {
			t.Errorf("%q: TCP after %v, uTP after %v", c.mode, tcp, utp)
		}
	}
}

func TestSlowUTPIsNoticed(t *testing.T) {
	var tr transport
	conns := map[*torrent.PeerConn]torrent.Transfer{}
	add := func(network string, speed float64) {
		c := &torrent.PeerConn{}
		c.Network = network
		conns[c] = torrent.Transfer{Speed: speed}
	}
	for range judgedConns {
		add("tcp4", 1000)
	}
	add("udp4", 10)
	tr.judge(conns)
	if tr.slowUTP.Load() {
		t.Error("judged by a single connection")
	}
	add("udp4", 10)
	add("udp4", 10)
	add("udp4", 0) // Its speed is not known.
	tr.judge(conns)
	if !tr.slowUTP.Load() {
		t.Error("not noticed")
	}
	add("udp4", 9000)
	tr.judge(conns)
	if tr.slowUTP.Load() {
		t.Error("not taken back")
	}
}
