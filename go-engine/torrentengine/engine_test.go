package torrentengine

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anacrolix/torrent"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/testkit"
)

const online = `{"connected":true,"metered":false,"downloadsAllowed":true,"interfaceName":"","generation":1}`

func TestMain(m *testing.M) {
	tune = func(c *torrent.ClientConfig) {
		l := testkit.ClientConfig()
		c.NoDHT, c.DisableTrackers, c.DisableUTP, c.DisableIPv6 = true, true, true, true
		c.ListenHost, c.LocalServiceDiscovery = l.ListenHost, nil
	}
	os.Exit(m.Run())
}

type listener struct {
	mu     sync.Mutex
	events []map[string]any
	block  chan struct{}
}

func (l *listener) OnEvent(s string) {
	if l.block != nil {
		<-l.block
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		panic(err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, m)
}

func (l *listener) find(kind, key, value string) map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.events {
		if data, _ := e["data"].(map[string]any); e["type"] == kind && (key == "" || data[key] == value) {
			return data
		}
	}
	return nil
}

func (l *listener) await(t *testing.T, kind, key, value string) map[string]any {
	t.Helper()
	for range 2000 {
		if d := l.find(kind, key, value); d != nil {
			return d
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no %s with %s=%s", kind, key, value)
	return nil
}

func testConfig(dir string) string {
	b, _ := json.Marshal(map[string]any{"contractVersion": 1, "cacheDir": dir, "enableDht": true, "enablePex": true, "enableLsd": true, "telemetryIntervalMs": 100, "logLevel": "off"})
	return string(b)
}

func newTest(t *testing.T) (*Engine, *listener) {
	t.Helper()
	l := &listener{}
	e, err := NewEngine(testConfig(t.TempDir()), l)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Close(3000); err != nil {
			t.Error(err)
		}
	})
	return e, l
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || !strings.HasPrefix(err.Error(), code+": ") {
		t.Errorf("got %v, want %s", err, code)
	}
}

func TestStreamThroughFacade(t *testing.T) {
	testkit.CheckLeaks(t)
	c := testkit.NewContent(t, "Film.mkv", 1<<20, 8, testkit.File{Size: 90 << 20})
	peer := testkit.Seed(t, c, testkit.Faults{})[0].Addr.String()
	e, l := newTest(t)
	if got := e.Snapshot(); got != "{}" {
		t.Errorf("snapshot %s", got)
	}
	if err := e.SetNetwork(online); err != nil {
		t.Fatal(err)
	}
	id, err := e.OpenMagnet("magnet:?xt=urn:btih:" + c.MetaInfo.HashInfoBytes().HexString() + "&x.pe=" + peer)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.OpenTorrentFile(c.TorrentBytes(t))
	wantCode(t, err, "E_BUSY")
	meta := l.await(t, "METADATA_READY", "name", "Film.mkv")
	if meta["needsPicker"] != false || meta["suggestedFileIndex"] != 0.0 || meta["pieceCount"] != 90.0 {
		t.Errorf("%v", meta)
	}
	raw, err := e.SelectFile(id, 0, `{"mode":"AUTO","availMemBytes":4294967296,"freeDiskBytes":4294967296}`)
	if err != nil {
		t.Fatal(err)
	}
	var info struct{ SessionID, URL, AuthToken, Mode string }
	if err := json.Unmarshal([]byte(raw), &info); err != nil || info.SessionID != id || info.Mode != "RAM" {
		t.Fatalf("%v %s", err, raw)
	}
	l.await(t, "STATE", "to", "STREAMING")
	req, _ := http.NewRequest(http.MethodGet, info.URL, nil)
	req.Header.Set("Authorization", "Bearer "+info.AuthToken)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if n != 90<<20 || err != nil {
		t.Errorf("%d bytes, %v", n, err)
	}
	if err := e.SetUploadLimit(1 << 20); err != nil {
		t.Error(err)
	}
	if err := e.SetMemoryPressure(1); err != nil {
		t.Error(err)
	}
	time.Sleep(250 * time.Millisecond)
	if got := e.Snapshot(); !strings.Contains(got, `"state":"STREAMING"`) || !strings.Contains(got, `"requiredMBps":null`) {
		t.Errorf("snapshot %s", got)
	}
	if doc, err := e.ExportMetadata(id); err != nil || !strings.Contains(doc, "infoB64") {
		t.Errorf("%.60s %v", doc, err)
	}
	if err := e.Stop(id, 3000); err != nil {
		t.Error(err)
	}
	if err := e.Stop(id, 3000); err != nil {
		t.Errorf("second stop: %v", err)
	}
	if got := e.Snapshot(); got != "{}" {
		t.Errorf("snapshot after stop %s", got)
	}
	_, err = e.SelectFile(id, 0, "{}")
	wantCode(t, err, "E_NO_SESSION")
	l.await(t, "STATE", "to", "CLEANED_UP")
	l.mu.Lock()
	defer l.mu.Unlock()
	last := 0.0
	for _, ev := range l.events {
		if seq := ev["seq"].(float64); seq <= last || ev["v"] != 1.0 || ev["sessionId"] != id {
			t.Errorf("%v after %v", ev, last)
		} else {
			last = seq
		}
	}
}

func TestBadInput(t *testing.T) {
	testkit.CheckLeaks(t)
	for _, cfg := range []string{"", "[]", "{}", `{"contractVersion":2,"cacheDir":"/x"}`, `{"contractVersion":1}`,
		`{"contractVersion":1,"cacheDir":"/x","listenPort":70000}`, `{"contractVersion":1,"cacheDir":"/x","uploadLimitBytesPerSec":0}`,
		`{"contractVersion":1,"cacheDir":"/x","maxPeersMetered":0}`, `{"contractVersion":1,"cacheDir":"/x","telemetryIntervalMs":1}`,
		`{"contractVersion":1,"cacheDir":"/x","logLevel":"loud"}`} {
		_, err := NewEngine(cfg, &listener{})
		wantCode(t, err, "E_BAD_INPUT")
	}
	_, err := NewEngine(testConfig(t.TempDir()), nil)
	wantCode(t, err, "E_BAD_INPUT")
	wantCode(t, CleanStaleCache(""), "E_BAD_INPUT")

	e, _ := newTest(t)
	_, err = NewEngine(testConfig(t.TempDir()), &listener{})
	wantCode(t, err, "E_BUSY")
	_, err = e.OpenMagnet("nope")
	wantCode(t, err, "E_BAD_INPUT")
	_, err = e.OpenTorrentFile(nil)
	wantCode(t, err, "E_BAD_INPUT")
	wantCode(t, e.SetNetwork("x"), "E_BAD_INPUT")
	wantCode(t, e.SetUploadLimit(0), "E_BAD_INPUT")
	wantCode(t, e.SetMemoryPressure(4), "E_BAD_INPUT")
	_, err = e.SelectFile("s", 0, "x")
	wantCode(t, err, "E_BAD_INPUT")
	_, err = e.SelectFile("s", 0, `{"mode":"TAPE"}`)
	wantCode(t, err, "E_BAD_INPUT")
	_, err = e.SelectFile("s", 0, "{}")
	wantCode(t, err, "E_NO_SESSION")
	id, err := e.OpenMagnet("magnet:?xt=urn:btih:" + strings.Repeat("ab", 20))
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.SelectFile(id, 0, "{}")
	wantCode(t, err, "E_BAD_STATE")
	_, err = e.SupplyMetadata(id, "{}")
	wantCode(t, err, "E_BAD_INPUT")
	if err := e.Close(3000); err != nil {
		t.Error(err)
	}
	if err := e.Close(3000); err != nil {
		t.Error(err)
	}
	_, err = e.OpenMagnet("magnet:?xt=urn:btih:" + strings.Repeat("ab", 20))
	wantCode(t, err, "E_CLOSED")
	wantCode(t, e.SetNetwork(online), "E_CLOSED")
	wantCode(t, e.Stop(id, 0), "E_CLOSED")
}

func TestBuildInfoAndCacheWipe(t *testing.T) {
	var m map[string]any
	if err := json.Unmarshal([]byte(BuildInfo()), &m); err != nil || m["contractVersion"] != 1.0 {
		t.Errorf("%v %v", m, err)
	}
	dir := t.TempDir()
	if err := CleanStaleCache(dir); err != nil {
		t.Error(err)
	}
	stale := filepath.Join(dir, "torrent_stream", "old")
	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CleanStaleCache(dir); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale cache survived")
	}
}

// A slow listener loses telemetry only, and never blocks the engine.
func TestSlowListener(t *testing.T) {
	testkit.CheckLeaks(t)
	l := &listener{block: make(chan struct{})}
	d := newDispatcher(l)
	emit := d.session("s")
	for i := range 100 {
		emit("TELEMETRY", map[string]any{"i": fmt.Sprint(i)})
		if i%10 == 0 {
			emit("STATE", map[string]any{"i": fmt.Sprint(i)})
		}
	}
	close(l.block)
	if !d.close(5 * time.Second) {
		t.Fatal("not drained")
	}
	states, samples := 0, 0
	for _, e := range l.events {
		if e["type"] == "STATE" {
			states++
		} else {
			samples++
		}
	}
	if states != 10 || samples > maxQueuedTelemetry+1 || l.find("TELEMETRY", "i", "99") == nil {
		t.Errorf("%d states, %d samples", states, samples)
	}
}

func FuzzJSONInputs(f *testing.F) {
	f.Add(testConfig("/x"))
	f.Add(`{"mode":"RAM","availMemBytes":1}`)
	f.Fuzz(func(t *testing.T, s string) {
		if _, err := parseConfig(s); err != nil && !strings.HasPrefix(err.Error(), "E_BAD_INPUT: ") {
			t.Error(err)
		}
		if _, _, err := parsePolicy(s); err != nil && !strings.HasPrefix(err.Error(), "E_BAD_INPUT: ") {
			t.Error(err)
		}
	})
}
