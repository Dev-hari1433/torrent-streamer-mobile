package session

import (
	"testing"
	"time"

	"github.com/anacrolix/torrent"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/ringstore"
	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/testkit"
)

func seedTorrents(f *testing.F) {
	f.Add(testkit.NewContent(f, "Film.mkv", 16<<10, 2, testkit.File{Size: 40000}).TorrentBytes(f))
	f.Add(testkit.NewContent(f, "Show", 16<<10, 2, testkit.File{Path: []string{"a S01E01.mkv"}, Size: 40000},
		testkit.File{Path: []string{"a S01E01.en.srt"}, Size: 9}).TorrentBytes(f))
	f.Add([]byte("d4:infod6:lengthi1e4:name1:a12:piece lengthi0e6:pieces0:ee"))
	f.Add([]byte("d4:infod6:lengthi-1e4:name1:a12:piece lengthi16384e6:pieces0:ee"))
}

// Parsing alone, which runs fast.
func FuzzTorrentFile(f *testing.F) {
	seedTorrents(f)
	f.Fuzz(func(t *testing.T, b []byte) {
		_, info, err := parseTorrent(b)
		if err != nil {
			if codeOf(err) == "" {
				t.Errorf("uncoded error %v", err)
			}
			return
		}
		files := listFiles(info)
		if i, _ := choose(files); i >= 0 {
			subtitlesFor(files[i], files)
			_, _ = ringstore.NewPlan(files[i].Bytes, info.PieceLength, info.NumPieces(), plenty)
		}
	})
}

// A whole session, including the library's own handling of the info.
func FuzzSession(f *testing.F) {
	seedTorrents(f)
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<20 {
			return
		}
		rec := &recorder{added: make(chan struct{}, 1)}
		cfg := testConfig(t, rec)
		cfg.Tune = func(c *torrent.ClientConfig) {
			c.NoDHT, c.DisableTrackers, c.DisableTCP, c.DisableUTP = true, true, true, true
		}
		s, err := OpenTorrent(cfg, online, b)
		if err != nil {
			if codeOf(err) == "" {
				t.Errorf("uncoded error %v", err)
			}
			return
		}
		h := &harness{Session: s, t: t}
		within(time.Second, func() bool { return h.State() != ResolvingMeta })
		if _, err := s.SelectFile(0, ringstore.Memory{Force: ringstore.ModeDisk}, 1<<40); err != nil && codeOf(err) == "" {
			t.Error(err)
		}
		if err := s.Stop(5 * time.Second); err != nil {
			t.Error(err)
		}
	})
}

func FuzzMagnet(f *testing.F) {
	f.Add("magnet:?xt=urn:btih:0123456789012345678901234567890123456789&dn=a&tr=udp://t:1&x.pe=1.2.3.4:5")
	f.Add("magnet:?xt=urn:btmh:1220caf1e1c30e81cb361b9ee167c4aa64228a7fa4fa9f6105232b28ad099f3a302e")
	f.Fuzz(func(t *testing.T, uri string) {
		if spec, err := torrent.TorrentSpecFromMagnetUri(uri); err == nil {
			supportedTrackers(spec.Trackers)
		}
		publicTracker(uri)
	})
}

func FuzzCacheDocument(f *testing.F) {
	f.Add(`{"v":1,"infoB64":"aW5mbw==","trackers":["udp://t.example.org:1/a"]}`)
	f.Fuzz(func(t *testing.T, doc string) { _, _, _ = parseCacheDoc(doc) })
}

func TestTransitions(t *testing.T) {
	all := []State{Idle, ResolvingMeta, SelectingFile, Prebuffering, Streaming, Seeking, Stopping, CleanedUp}
	allowed := map[[2]State]bool{
		{Idle, ResolvingMeta}: true, {ResolvingMeta, SelectingFile}: true, {ResolvingMeta, Stopping}: true,
		{SelectingFile, Prebuffering}: true, {SelectingFile, Stopping}: true,
		{Prebuffering, Streaming}: true, {Prebuffering, SelectingFile}: true, {Prebuffering, Stopping}: true,
		{Streaming, Seeking}: true, {Streaming, SelectingFile}: true, {Streaming, Stopping}: true,
		{Seeking, Streaming}: true, {Seeking, SelectingFile}: true, {Seeking, Stopping}: true,
		{Stopping, CleanedUp}: true,
	}
	for _, from := range all {
		for _, to := range all {
			told := 0
			m := machine{state: from, changed: func(State, State, string) { told++ }}
			ok := m.to(to, "")
			want := allowed[[2]State{from, to}]
			if ok != want || (told == 1) != want || (m.get() == to) != (want || from == to) {
				t.Errorf("%s to %s: %v", from, to, ok)
			}
		}
	}
}
