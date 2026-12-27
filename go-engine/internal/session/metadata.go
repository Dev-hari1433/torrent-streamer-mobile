package session

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/anacrolix/torrent/metainfo"
)

const (
	maxInfoBytes      = 16 << 20
	maxTorrentBytes   = 24 << 20
	maxCacheDocument  = 512 << 10
	maxCachedTrackers = 20
	cacheVersion      = 1
)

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
