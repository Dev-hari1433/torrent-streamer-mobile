package session

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anacrolix/torrent/metainfo"
)

func infoOf(files map[string]int64, order ...string) *metainfo.Info {
	info := &metainfo.Info{Name: "T", PieceLength: 1 << 20}
	for _, p := range order {
		info.Files = append(info.Files, metainfo.FileInfo{Path: strings.Split(p, "/"), Length: files[p]})
	}
	return info
}

func TestChoose(t *testing.T) {
	const gb = 1 << 30
	type f struct {
		path string
		size int64
	}
	for name, tc := range map[string]struct {
		files  []f
		want   int
		picker bool
	}{
		"single":             {[]f{{"readme.txt", 10}, {"Film.mkv", gb}}, 1, false},
		"sample ignored":     {[]f{{"Sample/film-sample.mkv", gb / 4}, {"Film.mkv", gb}}, 1, false},
		"tiny extra ignored": {[]f{{"extra.mp4", gb / 30}, {"Film.mkv", gb}}, 1, false},
		"clearly largest":    {[]f{{"extra.mkv", gb}, {"Film.mkv", 4 * gb}}, 1, false},
		"two alike":          {[]f{{"Film A.mkv", gb}, {"Film B.mkv", 2 * gb}}, 1, true},
		"season":             {[]f{{"Show S01E02.mkv", gb}, {"Show S01E01.mkv", 9 * gb}, {"Show S01E10.mkv", gb}}, 1, true},
		"season 1x02":        {[]f{{"Show 1x02.mkv", gb}, {"Show 1x01.mkv", gb}}, 1, true},
		"Episode N":          {[]f{{"Episode 2.mkv", gb}, {"Episode 1.mkv", gb}}, 1, true},
		"no video":           {[]f{{"book.pdf", gb}}, -1, false},
		"empty video":        {[]f{{"Film.mkv", 0}}, -1, false},
		"only a sample":      {[]f{{"sample.mkv", gb}}, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			sizes, order := map[string]int64{}, []string{}
			for _, x := range tc.files {
				sizes[x.path] = x.size
				order = append(order, x.path)
			}
			got, picker := choose(listFiles(infoOf(sizes, order...)))
			if got != tc.want || picker != tc.picker {
				t.Errorf("got %d, %v; want %d, %v", got, picker, tc.want, tc.picker)
			}
		})
	}
}

func TestEpisodeOf(t *testing.T) {
	for name, want := range map[string][2]int{
		"Show.S01E02.1080p.mkv": {1, 2}, "show s1 e3.mkv": {1, 3}, "Show_S02E010.mkv": {2, 10},
		"Show 1x02.mkv": {1, 2}, "Show Episode 7.mkv": {0, 7},
		"Film.1920x1080.mkv": {0, 0}, "Film.2024.mkv": {0, 0}, "Film x264.mkv": {0, 0},
	} {
		if s, e := episodeOf(name); s != want[0] || e != want[1] {
			t.Errorf("%s: %d, %d", name, s, e)
		}
	}
}

func TestSubtitlesFor(t *testing.T) {
	paths := func(fs []FileInfo) (out []string) {
		for _, f := range fs {
			out = append(out, f.Path)
		}
		return out
	}
	sizes := map[string]int64{"Film 1.mkv": 1 << 30, "Film 10.mkv": 1 << 30, "Film 1.en.srt": 9, "Film 10.srt": 9, "Subs/Film 1/2_English.srt": 9, "Film 1.big.srt": 5 << 20}
	files := listFiles(infoOf(sizes, "Film 1.mkv", "Film 10.mkv", "Film 1.en.srt", "Film 10.srt", "Subs/Film 1/2_English.srt", "Film 1.big.srt"))
	if got := paths(subtitlesFor(files[0], files)); !slices.Equal(got, []string{"T/Film 1.en.srt", "T/Subs/Film 1/2_English.srt"}) {
		t.Error(got)
	}
	single := listFiles(infoOf(map[string]int64{"Film.mkv": 1 << 30, "eng.srt": 9}, "Film.mkv", "eng.srt"))
	if got := paths(subtitlesFor(single[0], single)); len(got) != 1 {
		t.Error(got)
	}
	if languageOf("a/Film.en.srt") != "en" || languageOf("Film.srt") != "" {
		t.Error("language")
	}
}

func TestListedPutsVideosFirstAndTruncates(t *testing.T) {
	sizes, order := map[string]int64{}, []string{}
	for i := range 3000 {
		p := fmt.Sprintf("%d.jpg", i)
		sizes[p] = 1
		order = append(order, p)
	}
	sizes["z.mkv"] = 5
	got, truncated := listed(listFiles(infoOf(sizes, append(order, "z.mkv")...)))
	if !truncated || len(got) != maxListedFiles || got[0].Index != 3000 {
		t.Errorf("%v %d %+v", truncated, len(got), got[0])
	}
}

func TestPublicTracker(t *testing.T) {
	for raw, want := range map[string]bool{
		"udp://tracker.example.org:1337/announce": true, "https://t.example.com/a": true, "http://93.184.216.34/a": true,
		"wss://t.example.com": false, "http://192.168.1.1/a": false, "http://127.0.0.1/a": false, "udp://[::1]:1/a": false,
		"http://localhost/a": false, "http://router.local/a": false, "http://169.254.1.1/": false, "http://[::ffff:10.0.0.1]/": false,
		"http://2130706433/": false, "http://0x7f.0.0.0x1/": false, "http://router/": false, "http://router.local./": false, "": false, "file:///etc/passwd": false,
	} {
		if publicTracker(raw) != want {
			t.Errorf("%q: %v", raw, !want)
		}
	}
}

func TestCacheDocument(t *testing.T) {
	doc, err := newCacheDoc("aa", []byte("info"), []string{"udp://t.example.org:1/a", "http://10.0.0.1/"}, "n", 5)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(doc), &m); err != nil || len(m) != 7 {
		t.Errorf("%v %v", m, err)
	}
	info, trackers, err := parseCacheDoc(doc)
	if err != nil || string(info) != "info" || !slices.Equal(trackers, []string{"udp://t.example.org:1/a"}) {
		t.Errorf("%q %v %v", info, trackers, err)
	}
	for _, bad := range []string{"", "{}", `{"v":2}`, `{"v":1,"infoB64":"%"}`, strings.Repeat(" ", maxCacheDocument+1)} {
		if _, _, err := parseCacheDoc(bad); err == nil {
			t.Errorf("accepted %.20q", bad)
		}
	}
}
