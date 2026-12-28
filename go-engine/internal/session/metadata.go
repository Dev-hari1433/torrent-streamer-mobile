package session

import (
	"bytes"
	"fmt"
	"net/url"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

const (
	maxInfoBytes    = 16 << 20
	maxTorrentBytes = 24 << 20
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
