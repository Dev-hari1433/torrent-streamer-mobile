package session

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"golang.org/x/sys/unix"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/ringstore"
	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/testkit"
)

type usage struct {
	goroutines, files int
	rss               int64
}

func (u usage) String() string {
	return fmt.Sprintf("%d goroutines, %d open files, %.1f MB", u.goroutines, u.files, float64(u.rss)/1e6)
}

func measure(t *testing.T) usage {
	t.Helper()
	runtime.GC()
	debug.FreeOSMemory()
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		t.Fatal(err)
	}
	var size, resident int64
	if _, err := fmt.Sscan(string(b), &size, &resident); err != nil {
		t.Fatal(err)
	}
	return usage{runtime.NumGoroutine(), len(fds), resident * int64(os.Getpagesize())}
}

// 500 films, each opened, watched, moved to another place and stopped, leave nothing.
func TestManyFilmsLeaveNothing(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 300*mib)
	peers := testkit.Seed(t, c, testkit.Faults{})
	dir := t.TempDir()
	cycles := 500
	if raceEnabled {
		cycles = 50
	}
	var first usage
	for i := range cycles {
		mem := plenty
		if i%4 == 3 {
			mem = ringstore.Memory{Force: ringstore.ModeDisk}
		}
		// A subtest each, because a test keeps what it has to clean up until it ends.
		ok := t.Run("", func(t *testing.T) {
			h := openWith(t, c, peers, func(cfg *Config) { cfg.CacheDir = dir })
			h.selectFile(0, mem)
			h.read(0, mib)
			h.read(int64(100+i%100)*mib, 64<<10)
			h.client.CloseIdleConnections()
			if err := h.Stop(3 * time.Second); err != nil {
				t.Fatalf("film %d: %v", i, err)
			}
		})
		if !ok {
			t.FailNow()
		}
		// The pools of Go and of the seeder have grown to their size by then.
		if i == cycles/10 {
			testkit.Settle(first.goroutines, 200*time.Millisecond)
			first = measure(t)
			t.Logf("after %d films: %v", i+1, first)
		}
	}
	testkit.Settle(first.goroutines, 5*time.Second)
	last := measure(t)
	t.Logf("after %d films: %v", cycles, last)
	if last.goroutines > first.goroutines*105/100 || last.files > first.files*105/100 {
		t.Error("goroutines or files are left")
	}
	if !raceEnabled && last.rss > first.rss*105/100 {
		t.Error("memory grows")
	}
	if left, _ := filepath.Glob(dir + "/" + ringstore.CacheDirName + "/*"); len(left) > 0 {
		t.Errorf("left on disk: %v", left)
	}
}

// Other apps can fill the storage while a film plays from it.
func TestStorageFillsUp(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 600*mib)
	h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{UploadBytesPerSec: 30 * mib}))
	h.selectFile(0, ringstore.Memory{Force: ringstore.ModeDisk})
	h.read(0, 5*mib)
	full, err := os.OpenFile("/dev/full", os.O_RDWR, 0)
	if err != nil {
		t.Skip("needs /dev/full")
	}
	defer full.Close()
	replaced := false
	fds, _ := os.ReadDir("/proc/self/fd")
	for _, fd := range fds {
		if link, _ := os.Readlink("/proc/self/fd/" + fd.Name()); strings.Contains(link, ringstore.CacheDirName+"/ring-") {
			var n int
			_, _ = fmt.Sscan(fd.Name(), &n)
			// Every write to it now fails with ENOSPC, as on a full phone.
			if err := unix.Dup3(int(full.Fd()), n, unix.O_CLOEXEC); err != nil {
				t.Fatal(err)
			}
			replaced = true
		}
	}
	if !replaced {
		t.Fatal("the ring file was not found")
	}
	if resp, err := h.get(context.Background(), 300*mib); err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	h.await(CleanedUp)
	if e := h.rec.all("ERROR"); len(e) != 1 || e[0].(map[string]any)["code"] != NoSpace {
		t.Errorf("%v", e)
	}
}

// Wi-Fi, mobile data, a VPN and flight mode take turns within a second, while a film
// plays at its own speed.
func TestNetworkChangesQuickly(t *testing.T) {
	testkit.CheckLeaks(t)
	c := film(t, 1*mib, 600*mib)
	peers := testkit.Seed(t, c, testkit.Faults{UploadBytesPerSec: 40 * mib})
	h := openTest(t, c, peers)
	h.selectFile(0, plenty)
	done := make(chan struct{})
	go func() {
		defer close(done)
		rnd := rand.New(rand.NewPCG(1, 2))
		for i := range 40 {
			n := Network{Connected: rnd.IntN(4) > 0, Metered: rnd.IntN(3) == 0, Generation: int64(2 + i)}
			n.DownloadsAllowed = n.Connected && (!n.Metered || rnd.IntN(2) == 0)
			n.UploadPaused = n.Metered
			h.SetNetwork(n)
			time.Sleep(time.Duration(rnd.IntN(120)) * time.Millisecond)
		}
		n := online
		n.Generation = 100
		h.SetNetwork(n)
		// Trackers and the DHT would find them again.
		h.Session.t.AddPeers(peers)
	}()
	h.read(0, 150*mib)
	<-done
}

// A seeder that lies about its data, one that never answers, and one that is honest.
func TestLiarsAndSleepers(t *testing.T) {
	testkit.CheckLeaks(t)
	for _, piece := range []int64{1 * mib, 16 * mib} {
		t.Run(fmt.Sprint(piece/mib), func(t *testing.T) {
			c := film(t, piece, 400*mib)
			liar := testkit.Faults{Read: func(_ int, off int64, b []byte) {
				if off == 0 && len(b) > 0 {
					b[0] ^= 1
				}
			}}
			sleeper := testkit.Faults{Read: func(int, int64, []byte) { time.Sleep(2 * time.Second) }}
			h := openTest(t, c, testkit.Seed(t, c, testkit.Faults{UploadBytesPerSec: 40 * mib}, liar, sleeper))
			h.selectFile(0, plenty)
			h.read(0, 100*mib)
			h.read(300*mib, 20*mib)
		})
	}
}

func hostile(t *testing.T, change func(*metainfo.Info)) []byte {
	t.Helper()
	info := metainfo.Info{Name: "Film.mkv", PieceLength: 1 << 14, Length: 1 << 20, Pieces: make([]byte, 64*20)}
	change(&info)
	b, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	out, err := bencode.Marshal(metainfo.MetaInfo{InfoBytes: b})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestHostileTorrentsAreRefused(t *testing.T) {
	testkit.CheckLeaks(t)
	rec := &recorder{added: make(chan struct{}, 1)}
	set := func(f func(*metainfo.Info)) []byte { return hostile(t, f) }
	for name, c := range map[string]struct {
		file []byte
		want Code
	}{
		"piece length 0":       {set(func(i *metainfo.Info) { i.PieceLength = 0 }), BadInput},
		"negative pieces":      {set(func(i *metainfo.Info) { i.PieceLength = -16384 }), BadInput},
		"huge pieces":          {set(func(i *metainfo.Info) { i.PieceLength, i.Pieces = 1<<60, make([]byte, 20) }), BadInput},
		"too few hashes":       {set(func(i *metainfo.Info) { i.Pieces = i.Pieces[:20] }), BadInput},
		"half a hash":          {set(func(i *metainfo.Info) { i.Pieces = append(i.Pieces, 1) }), BadInput},
		"negative length":      {set(func(i *metainfo.Info) { i.Length = -1 }), BadInput},
		"sizes that overflow":  {set(func(i *metainfo.Info) { i.Length = 0; i.Files = twoFiles(1<<62, 1<<62) }), BadInput},
		"17 MiB of info":       {set(func(i *metainfo.Info) { i.Pieces = make([]byte, 17<<20/20*20) }), MetaTooLarge},
		"a file over 24 MiB":   {make([]byte, 25<<20), MetaTooLarge},
		"lists without end":    {[]byte(strings.Repeat("l", 20<<20)), BadInput},
		"nested dictionaries":  {[]byte(strings.Repeat("d1:a", 5<<20)), BadInput},
		"a string of 1 EB":     {[]byte("d4:info1000000000000000000:"), BadInput},
		"nothing but an info?": {[]byte("d4:infodee"), BadInput},
	} {
		s, err := OpenTorrent(testConfig(t, rec), online, c.file)
		if err == nil {
			_ = s.Stop(3 * time.Second)
		}
		if codeOf(err) != c.want {
			t.Errorf("%s: %v, want %s", name, err, c.want)
		}
	}
}

func twoFiles(a, b int64) []metainfo.FileInfo {
	return []metainfo.FileInfo{{Path: []string{"a.mkv"}, Length: a}, {Path: []string{"b.mkv"}, Length: b}}
}

// Names never become paths on the phone, so that ".." has no meaning.
func TestHostileNamesAndManyFiles(t *testing.T) {
	testkit.CheckLeaks(t)
	names := [][]string{
		{"..", "..", "..", "escaped.mkv"}, {"/etc/passwd.mkv"}, {"a\x00b.mkv"}, {"..\\..\\x.mkv"}, {"\xff\xfe.mkv"},
		{strings.Repeat("n", 5000) + ".mkv"}, {"<script>.mkv"}, {"\r\nSet-Cookie: a=b.mkv"},
	}
	files := make([]testkit.File, 0, 5000)
	for i := range 5000 {
		path := []string{fmt.Sprintf("part %d.mkv", i)}
		if i < len(names) {
			path = names[i]
		}
		files = append(files, testkit.File{Path: path, Size: 64 << 10})
	}
	c := testkit.NewContent(t, "../../outside", 256<<10, 16, files...)
	root := t.TempDir()
	cache := filepath.Join(root, "a", "b", "cache")
	h := openWith(t, c, testkit.Seed(t, c, testkit.Faults{}), func(cfg *Config) { cfg.CacheDir = cache })
	h.eventually(2*time.Second, func() bool { return len(h.rec.all("METADATA_READY")) == 1 }, "no metadata")
	meta := h.rec.all("METADATA_READY")[0].(map[string]any)
	if meta["truncated"] != true {
		t.Error("the list was not cut")
	}
	for i := range names {
		h.selectFile(i, ringstore.Memory{Force: ringstore.ModeDisk})
		h.read(0, 64<<10)
		resp, err := h.get(context.Background(), 0)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Set-Cookie") != "" {
			t.Errorf("%q: %d %v", names[i], resp.StatusCode, resp.Header)
		}
	}
	if err := h.Stop(3 * time.Second); err != nil {
		t.Error(err)
	}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			t.Errorf("a file was written: %s", path)
		}
		return nil
	})
}
