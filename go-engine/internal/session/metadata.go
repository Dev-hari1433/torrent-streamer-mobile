package session

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

const (
	maxInfoBytes      = 16 << 20
	maxTorrentBytes   = 24 << 20
	maxCacheDocument  = 512 << 10
	maxCachedTrackers = 20
	cacheVersion      = 1
)

func parseTorrent(file []byte) (*torrent.TorrentSpec, *metainfo.Info, error) {
	if len(file) > maxTorrentBytes {
		return nil, nil, Errorf(MetaTooLarge, "torrent file of %d bytes", len(file))
	}
	var mi metainfo.MetaInfo
	if err := bencode.NewDecoder(bytes.NewReader(file)).Decode(&mi); err != nil {
		return nil, nil, Errorf(BadInput, "torrent file: %v", err)
	}
	if len(mi.InfoBytes) > maxInfoBytes {
		return nil, nil, Errorf(MetaTooLarge, "info of %d bytes", len(mi.InfoBytes))
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return nil, nil, Errorf(BadInput, "torrent info: %v", err)
	}
	if err := checkInfo(&info); err != nil {
		return nil, nil, Errorf(BadInput, "torrent info: %v", err)
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(&mi)
	if err != nil {
		return nil, nil, Errorf(BadInput, "torrent info: %v", err)
	}
	return spec, &info, nil
}

// checkInfo rejects sizes that would break later arithmetic. A matching infohash only
// proves that the info is what its author wrote, not that it makes sense.
func checkInfo(info *metainfo.Info) error {
	const maxTotal = 1 << 50
	if info.PieceLength <= 0 || info.PieceLength > maxTotal {
		return fmt.Errorf("piece length %d", info.PieceLength)
	}
	total := int64(0)
	for _, f := range info.UpvertedFiles() {
		if f.Length < 0 || f.Length > maxTotal-total {
			return fmt.Errorf("file length %d", f.Length)
		}
		total += f.Length
	}
	if total == 0 {
		return fmt.Errorf("no data")
	}
	if n := (total + info.PieceLength - 1) / info.PieceLength; info.HasV1() && int64(len(info.Pieces)) != 20*n {
		return fmt.Errorf("%d bytes of hashes for %d pieces", len(info.Pieces), n)
	}
	return nil
}

// cacheDoc is the metadata cache document in CONTRACTS section 4.3.
type cacheDoc struct {
	V          int      `json:"v"`
	Infohash   string   `json:"infohash"`
	InfoB64    string   `json:"infoB64"`
	Trackers   []string `json:"trackers"`
	Name       string   `json:"name"`
	TotalBytes int64    `json:"totalBytes"`
	SavedAt    int64    `json:"savedAt"`
}

func parseCacheDoc(doc string) (info []byte, trackers []string, err error) {
	if len(doc) > maxCacheDocument {
		return nil, nil, fmt.Errorf("document of %d bytes", len(doc))
	}
	var d cacheDoc
	if err := json.Unmarshal([]byte(doc), &d); err != nil {
		return nil, nil, err
	}
	if d.V != cacheVersion {
		return nil, nil, fmt.Errorf("version %d", d.V)
	}
	info, err = base64.StdEncoding.DecodeString(d.InfoB64)
	if err != nil {
		return nil, nil, err
	}
	for _, t := range d.Trackers {
		if len(trackers) < maxCachedTrackers && publicTracker(t) {
			trackers = append(trackers, t)
		}
	}
	return info, trackers, nil
}

func newCacheDoc(infohash string, info []byte, trackers []string, name string, total int64) (string, error) {
	kept := []string{}
	for _, t := range trackers {
		if len(kept) < maxCachedTrackers && publicTracker(t) {
			kept = append(kept, t)
		}
	}
	b, err := json.Marshal(cacheDoc{cacheVersion, infohash, base64.StdEncoding.EncodeToString(info), kept, name, total, time.Now().Unix()})
	return string(b), err
}

func trackerURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return nil, false
	}
	switch u.Scheme {
	case "udp", "http", "https":
		return u, true
	}
	return nil, false
}

// publicTracker accepts trackers from sources that cannot be verified: only supported
// schemes, and never the user's own network.
func publicTracker(raw string) bool {
	u, ok := trackerURL(raw)
	if !ok {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsGlobalUnicast() && !ip.IsPrivate()
	}
	// Names without a letter in the last label are alternative IP spellings.
	last := host[strings.LastIndexByte(host, '.')+1:]
	if !strings.Contains(host, ".") || strings.Trim(last, "0123456789") == "" || strings.HasPrefix(last, "0x") {
		return false
	}
	return last != "localhost" && last != "local" && last != "internal"
}

func supportedTrackers(tiers metainfo.AnnounceList) [][]string {
	var out [][]string
	for _, tier := range tiers {
		var kept []string
		for _, t := range tier {
			if _, ok := trackerURL(t); ok {
				kept = append(kept, t)
			}
		}
		if len(kept) > 0 {
			out = append(out, kept)
		}
	}
	return out
}

func flatten(tiers [][]string) []string {
	out := []string{}
	for _, t := range tiers {
		out = append(out, t...)
	}
	return out
}
