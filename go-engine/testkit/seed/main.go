// Command seed shares a file or directory on loopback for the emulator test. It prints a
// magnet link whose tracker and peer address are those of the host as the emulator sees it.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"
)

func main() {
	host := flag.String("host", "10.0.2.2", "address of this computer for the client")
	piece := flag.Int64("piece", 1<<20, "piece length")
	limit := flag.Float64("limit", 0, "upload limit in bytes per second, 0 for none")
	file := flag.String("torrent", "", "also write a .torrent file here")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: seed [flags] <file or directory>")
	}
	if err := run(flag.Arg(0), *host, *piece, *limit, *file); err != nil {
		log.Fatal(err)
	}
}

func run(path, host string, piece int64, limit float64, file string) error {
	info := metainfo.Info{PieceLength: piece}
	if err := info.BuildFromFilePath(path); err != nil {
		return err
	}
	mi := &metainfo.MetaInfo{}
	var err error
	if mi.InfoBytes, err = bencode.Marshal(info); err != nil {
		return err
	}

	cfg := torrent.NewDefaultClientConfig()
	cfg.Seed, cfg.NoDHT, cfg.DisableTrackers, cfg.NoDefaultPortForwarding = true, true, true, true
	cfg.DisableIPv6, cfg.DisableUTP = true, true
	cfg.ListenPort = 0
	cfg.ListenHost = func(string) string { return "127.0.0.1" }
	cfg.DefaultStorage = storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir: filepath.Dir(path), PieceCompletion: storage.NewMapPieceCompletion(),
	})
	if limit > 0 {
		cfg.UploadRateLimiter = rate.NewLimiter(rate.Limit(limit), 256<<10)
	}
	client, err := torrent.NewClient(cfg)
	if err != nil {
		return err
	}
	defer client.Close()
	t, err := client.AddTorrent(mi)
	if err != nil {
		return err
	}
	if err := t.VerifyDataContext(context.Background()); err != nil {
		return err
	}
	port := uint16(client.LocalPort())
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}

	// A tracker that always names this seeder, so that the client can find it again.
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	four := ip.As4()
	compact := append(four[:], byte(port>>8), byte(port))
	reply := fmt.Appendf(nil, "d8:intervali5e5:peers%d:%se", len(compact), compact)
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(reply) }))

	announce := fmt.Sprintf("http://%s/announce", netip.AddrPortFrom(ip, uint16(l.Addr().(*net.TCPAddr).Port)))
	if file != "" {
		mi.Announce = announce
		f, err := os.Create(file)
		if err != nil {
			return err
		}
		if err := mi.Write(f); err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	fmt.Printf("magnet:?xt=urn:btih:%s&tr=%s&x.pe=%s\n",
		mi.HashInfoBytes().HexString(), url.QueryEscape(announce), netip.AddrPortFrom(ip, port))
	select {}
}
