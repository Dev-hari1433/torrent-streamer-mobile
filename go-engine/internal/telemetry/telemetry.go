// Package telemetry turns raw counters into the figures shown to the user.
package telemetry

import (
	"time"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/ringstore"
)

const (
	rateWindow     = 3 * time.Second
	maxPieceGroups = 256
)

// Sample is the TELEMETRY data object in CONTRACTS section 3.3.
type Sample struct {
	State            string   `json:"state"`
	Mode             string   `json:"mode"`
	Stalled          bool     `json:"stalled"`
	DownMBps         float64  `json:"downMBps"`
	UpMBps           float64  `json:"upMBps"`
	RequiredMBps     *float64 `json:"requiredMBps"`
	PeersConnected   int      `json:"peersConnected"`
	SeedersConnected int      `json:"seedersConnected"`
	PeersKnown       int      `json:"peersKnown"`
	PeersTCP         int      `json:"peersTcp"`
	PeersUTP         int      `json:"peersUtp"`
	PeersActive      int      `json:"peersActive"` // we await data from them
	PeersChoked      int      `json:"peersChoked"` // they refuse us data
	PeersFast        int      `json:"peersFast"`   // the fastest, which get the piece that the player waits for
	PrebufferPct     int      `json:"prebufferPct"`
	SeekPct          int      `json:"seekPct"`    // of what the player needs next
	LastSeekMs       int64    `json:"lastSeekMs"` // from the last jump outside the ring to its first byte
	CacheUsedMB      float64  `json:"cacheUsedMB"`
	CacheCapMB       float64  `json:"cacheCapMB"`
	BufferedAheadMB  float64  `json:"bufferedAheadMB"`
	BufferedAheadSec *int     `json:"bufferedAheadSec"`
	RingFillMBps     float64  `json:"ringFillMBps"`   // verified pieces
	BlockingWaitMs   int64    `json:"blockingWaitMs"` // the longest wait for a piece since the last sample
	PlayheadByte     int64    `json:"playheadByte"`
	FileBytes        int64    `json:"fileBytes"`
	DownloadedMB     float64  `json:"downloadedMB"`
	WastedMB         float64  `json:"wastedMB"`
	HashFailures     int64    `json:"hashFailures"`
	PieceMap         PieceMap `json:"pieceMap"`
}

// PieceMap shows the window, one character per piece or group of pieces.
type PieceMap struct {
	First  int    `json:"first"`
	States string `json:"states"`
}

// MB converts bytes to megabytes of 1,000,000 bytes, with one decimal.
func MB(n int64) float64 { return float64((n+50_000)/100_000) / 10 }

// Rate is a moving average over rateWindow.
type Rate struct {
	points []point
}

type point struct {
	at    time.Time
	total int64
}

// Add records a running total and returns the average in bytes per second.
func (r *Rate) Add(now time.Time, total int64) float64 {
	r.points = append(r.points, point{now, total})
	for len(r.points) > 2 && now.Sub(r.points[1].at) >= rateWindow {
		r.points = r.points[1:]
	}
	first := r.points[0]
	dt := now.Sub(first.at).Seconds()
	if dt <= 0 {
		return 0
	}
	return max(0, float64(total-first.total)/dt)
}

// Map draws the pieces in window. Windows of more than 256 pieces are grouped; a group
// shows its least complete piece.
func Map(window ringstore.Range, playhead int, st []ringstore.PieceStatus) PieceMap {
	n := len(st)
	groups := min(n, maxPieceGroups)
	out := make([]byte, groups)
	for g := range groups {
		from, to := g*n/groups, (g+1)*n/groups
		out[g] = 'V'
		for i := from; i < to; i++ {
			p := window.Begin + i
			if p == playhead {
				out[g] = 'P'
				break
			}
			c := byte('V')
			switch {
			case st[i].Verified:
			case st[i].Present:
				c = 'F'
			case p < playhead:
				c = '.'
			default:
				c = 'W'
			}
			if rank(c) > rank(out[g]) {
				out[g] = c
			}
		}
	}
	return PieceMap{First: window.Begin, States: string(out)}
}

func rank(c byte) int {
	switch c {
	case 'V':
		return 0
	case '.':
		return 1
	case 'F':
		return 2
	}
	return 3
}
