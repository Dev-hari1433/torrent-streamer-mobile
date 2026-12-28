// Package testkit provides an in-process BitTorrent swarm on loopback, synthetic
// torrents of any size, fault injection, and goroutine leak checks.
package testkit

import (
	"context"
	"crypto/sha1"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"runtime"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"
)

// File is one file of a synthetic torrent.
type File struct {
	Path []string
	Size int64
}

// Content is a synthetic torrent. Piece i holds the bytes of template i % len(templates),
// so huge torrents need little memory and time.
type Content struct {
	Info      metainfo.Info
	MetaInfo  *metainfo.MetaInfo
	Total     int64
	templates [][]byte
}

// NewContent builds a torrent. A single file with an empty path gives a single-file
// torrent called name.
func NewContent(tb testing.TB, name string, pieceLen int64, distinct int, files ...File) *Content {
	tb.Helper()
	c := &Content{Info: metainfo.Info{Name: name, PieceLength: pieceLen}}
	for _, f := range files {
		c.Total += f.Size
	}
	if len(files) == 1 && len(files[0].Path) == 0 {
		c.Info.Length = c.Total
	} else {
		for _, f := range files {
			c.Info.Files = append(c.Info.Files, metainfo.FileInfo{Path: f.Path, Length: f.Size})
		}
	}
	n := int((c.Total + pieceLen - 1) / pieceLen)
	distinct = min(distinct, n)
	hashes := make([][sha1.Size]byte, distinct)
	for i := range distinct {
		b := make([]byte, pieceLen)
		var seed [32]byte
		seed[0], seed[1] = byte(i), byte(i>>8)
		rand.NewChaCha8(seed).Read(b)
		c.templates = append(c.templates, b)
		hashes[i] = sha1.Sum(b)
	}
	c.Info.Pieces = make([]byte, 0, n*sha1.Size)
	for i := range n {
		h := hashes[i%distinct]
		if end := int64(i+1) * pieceLen; end > c.Total {
			h = sha1.Sum(c.templates[i%distinct][:c.Total-int64(i)*pieceLen])
		}
		c.Info.Pieces = append(c.Info.Pieces, h[:]...)
	}
	b, err := bencode.Marshal(c.Info)
	if err != nil {
		tb.Fatal(err)
	}
	c.MetaInfo = &metainfo.MetaInfo{InfoBytes: b}
	return c
}

// ReadAt reads the torrent's content by absolute offset.
func (c *Content) ReadAt(b []byte, off int64) (int, error) {
	n := 0
	for n < len(b) && off < c.Total {
		pl := c.Info.PieceLength
		t := c.templates[int(off/pl)%len(c.templates)]
		k := copy(b[n:min(int64(len(b)), int64(n)+c.Total-off)], t[off%pl:])
		n += k
		off += int64(k)
	}
	if n < len(b) {
		return n, io.EOF
	}
	return n, nil
}

// TorrentBytes returns the .torrent file.
func (c *Content) TorrentBytes(tb testing.TB) []byte {
	tb.Helper()
	b, err := bencode.Marshal(c.MetaInfo)
	if err != nil {
		tb.Fatal(err)
	}
	return b
}

// Faults changes how a seeder behaves. A nil Read serves correct data.
type Faults struct {
	// Read may alter b, which already holds the correct data, or block.
	Read func(piece int, off int64, b []byte)
	// UploadBytesPerSec limits the seeder when positive.
	UploadBytesPerSec int
	// Missing names pieces that the seeder lacks and downloads from whoever has them.
	Missing func(piece int) bool
	// Tune may change the seeder's configuration.
	Tune func(*torrent.ClientConfig)
}

type seedStorage struct {
	c *Content
	f Faults
}

func (s seedStorage) OpenTorrent(context.Context, *metainfo.Info, metainfo.Hash) (storage.TorrentImpl, error) {
	return storage.TorrentImpl{
		Piece: func(p metainfo.Piece) storage.PieceImpl { return seedPiece{s, p} },
		Close: func() error { return nil },
	}, nil
}

type seedPiece struct {
	s seedStorage
	p metainfo.Piece
}

func (p seedPiece) ReadAt(b []byte, off int64) (int, error) {
	n, err := p.s.c.ReadAt(b, p.p.Offset()+off)
	if p.s.f.Read != nil {
		p.s.f.Read(p.p.Index(), off, b[:n])
	}
	return n, err
}
func (seedPiece) WriteAt(b []byte, _ int64) (int, error) { return len(b), nil }
func (seedPiece) MarkComplete() error                    { return nil }
func (seedPiece) MarkNotComplete() error                 { return nil }
func (p seedPiece) Completion() storage.Completion {
	return storage.Completion{Ok: true, Complete: p.s.f.Missing == nil || !p.s.f.Missing(p.p.Index())}
}

// ClientConfig returns a configuration that only ever uses loopback.
func ClientConfig() *torrent.ClientConfig {
	c := torrent.NewDefaultClientConfig()
	c.NoDHT, c.DisableTrackers, c.NoDefaultPortForwarding = true, true, true
	c.DisableUTP, c.DisableIPv6, c.DisablePEX = true, true, true
	c.ListenHost = func(string) string { return "127.0.0.1" }
	c.ListenPort = 0
	c.Slogger = slog.New(slog.DiscardHandler)
	return c
}

// Seed starts one seeder per element of faults and returns their addresses. The
// seeders stop when the test ends.
func Seed(tb testing.TB, c *Content, faults ...Faults) []torrent.PeerInfo {
	tb.Helper()
	var peers []torrent.PeerInfo
	for i, f := range faults {
		cfg := ClientConfig()
		// The library bans peers by address, so each seeder needs its own.
		ip := net.IPv4(127, 0, 0, byte(2+i))
		cfg.ListenHost = func(string) string { return ip.String() }
		cfg.Seed = true
		cfg.DefaultStorage = seedStorage{c, f}
		if f.UploadBytesPerSec > 0 {
			cfg.UploadRateLimiter = rate.NewLimiter(rate.Limit(f.UploadBytesPerSec), 64<<10)
		}
		if f.Tune != nil {
			f.Tune(cfg)
		}
		cl, err := torrent.NewClient(cfg)
		if err != nil {
			tb.Fatal(err)
		}
		tb.Cleanup(func() { cl.Close() })
		spec, err := torrent.TorrentSpecFromMetaInfoErr(c.MetaInfo)
		if err != nil {
			tb.Fatal(err)
		}
		spec.DisableInitialPieceCheck = true
		tor, _, err := cl.AddTorrentSpec(spec)
		if err != nil {
			tb.Fatal(err)
		}
		if f.Missing != nil {
			tor.DownloadAll()
		}
		peers = append(peers, torrent.PeerInfo{Addr: &net.TCPAddr{IP: ip, Port: cl.LocalPort()}})
	}
	return peers
}

// CheckLeaks fails the test if more goroutines are running at the end than at the
// call. Call it first, so that it runs after every other cleanup.
func CheckLeaks(tb testing.TB) {
	tb.Helper()
	before := runtime.NumGoroutine()
	tb.Cleanup(func() {
		if n, ok := Settle(before, 5*time.Second); !ok {
			buf := make([]byte, 1<<20)
			tb.Errorf("goroutines: %d before, %d after\n%s", before, n, buf[:runtime.Stack(buf, true)])
		}
	})
}

// Settle waits until at most n goroutines run and returns the last count.
func Settle(n int, limit time.Duration) (int, bool) {
	deadline := time.Now().Add(limit)
	for {
		got := runtime.NumGoroutine()
		if got <= n {
			return got, true
		}
		if time.Now().After(deadline) {
			return got, false
		}
		time.Sleep(10 * time.Millisecond)
	}
}
