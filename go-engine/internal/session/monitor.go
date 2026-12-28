package session

import (
	"strings"
	"time"

	"github.com/anacrolix/torrent"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/ringstore"
	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/scheduler"
	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/telemetry"
)

const (
	checkInterval = 500 * time.Millisecond
	peersInterval = 200 * time.Millisecond
	// focusInterval is how often late blocks of the piece that the player waits for are requested
	// again, and hurryTicks how many of these pass between looking at the others.
	focusInterval = 50 * time.Millisecond
	hurryTicks    = 3
	// seekReport is how often progress is told while the player waits.
	seekReport = 250 * time.Millisecond

	uploadInterval = 10 * time.Second
	// uploadSlots peers that give us the most get data from us, and one more, which changes after
	// uploadTurns intervals.
	uploadSlots  = 5
	uploadTurns  = 3
	noPeersAfter = 20 * time.Second
)

// monitor watches for slow peers and reports telemetry.
func (s *Session) monitor() {
	check := time.NewTicker(checkInterval)
	defer check.Stop()
	focus := time.NewTicker(focusInterval)
	defer focus.Stop()
	watch := time.NewTicker(peersInterval)
	defer watch.Stop()
	upload := time.NewTicker(uploadInterval)
	defer upload.Stop()
	quick := time.NewTicker(min(seekReport, s.cfg.TelemetryInterval))
	defer quick.Stop()
	report := time.NewTicker(s.cfg.TelemetryInterval)
	defer report.Stop()
	var (
		slow  scheduler.SlowPeers[*torrent.PeerConn]
		rates rates
		alone alone
	)
	for ticks, turns := 0, 0; ; {
		select {
		case <-s.ctx.Done():
			return
		case <-focus.C:
			// Moves requests that are late, or wait in a slow peer's queue, to faster peers.
			st := s.current()
			if st != nil {
				st.refocus()
			}
			if ticks++; ticks%hurryTicks == 0 || st != nil && st.focused.Load() {
				s.t.HurryRequests()
			}
		case <-watch.C:
			s.checkPeers(&slow)
		case <-upload.C:
			s.t.SetUploadSlots(uploadSlots, turns/uploadTurns)
			turns++
			s.transport.judge(s.t.Transfers())
		case now := <-quick.C:
			if st := s.current(); st != nil && st.focused.Load() {
				s.cfg.Emit("TELEMETRY", s.sample(now, &rates))
			}
		case <-check.C:
			if s.store.Broken() {
				s.fail(NoSpace)
				return
			}
			st := s.current()
			if alone.tell(s.t.Stats().ActivePeers > 0 || st != nil && st.loadedToEnd()) {
				s.cfg.Emit("NOTICE", map[string]any{"code": "NO_PEERS"})
			}
		case now := <-report.C:
			s.cfg.Emit("TELEMETRY", s.sample(now, &rates))
		}
	}
}

// alone decides when to say that no one shares the torrent: once, each time that peers were
// missing for noPeersAfter.
type alone struct {
	time time.Duration
	told bool
}

// tell runs every checkInterval. fine means that there are peers, or that none are needed.
func (a *alone) tell(fine bool) bool {
	if fine {
		*a = alone{}
		return false
	}
	a.time += checkInterval
	if a.time < noPeersAfter || a.told {
		return false
	}
	a.told = true
	return true
}

func (s *Session) checkPeers(slow *scheduler.SlowPeers[*torrent.PeerConn]) {
	st := s.current()
	if st == nil {
		return
	}
	u := st.lastUpdate()
	paused := false
	select {
	case <-s.downloadsAllowed():
	default:
		paused = true
	}
	if paused || s.store.Verified(u.Blocking) {
		s.setBoost(false)
		return
	}
	now := time.Now()
	transfers := s.t.Transfers()
	var peers []scheduler.Peer[*torrent.PeerConn]
	for _, c := range s.t.PeerConns() {
		stats := c.Stats()
		peers = append(peers, scheduler.Peer[*torrent.PeerConn]{
			ID: c, UsefulBytes: stats.BytesReadUsefulData.Int64(), HeldFor: s.owed.since(c, u.Blocking, now),
			Latency: transfers[c].Latency,
		})
	}
	for _, c := range slow.Check(now, peers) {
		c.Close()
	}
	s.setBoost(st.stalled())
}

// loadedToEnd reports whether everything from the playhead to the end of the file is here.
// Peers that share the whole torrent leave then, as there is nothing left to exchange.
func (st *stream) loadedToEnd() bool {
	u := st.lastUpdate()
	return u.Piece+u.Verified >= st.file.EndPieceIndex()
}

func (st *stream) stalled() bool {
	return st.waiting.Load() && time.Since(time.Unix(0, st.lastSent.Load())) >= stallAfter
}

type rates struct{ down, up, fill telemetry.Rate }

func (s *Session) sample(now time.Time, r *rates) telemetry.Sample {
	stats := s.t.Stats()
	got := stats.BytesReadData.Int64()
	out := telemetry.Sample{
		State:            string(s.State()),
		DownMBps:         telemetry.MB(int64(r.down.Add(now, got))),
		UpMBps:           telemetry.MB(int64(r.up.Add(now, stats.BytesWrittenData.Int64()))),
		PeersConnected:   stats.ActivePeers,
		SeedersConnected: stats.ConnectedSeeders,
		PeersKnown:       stats.TotalPeers,
		DownloadedMB:     telemetry.MB(got),
		HashFailures:     stats.PiecesHashedBad.Int64(),
	}
	for c, tr := range s.t.Transfers() {
		if strings.HasPrefix(c.Network, "udp") {
			out.PeersUTP++
		} else {
			out.PeersTCP++
		}
		if tr.Fast {
			out.PeersFast++
		}
		switch {
		case tr.Choked:
			out.PeersChoked++
		case tr.Outstanding > 0:
			out.PeersActive++
		}
	}
	st := s.current()
	if st == nil {
		return out
	}
	out.RingFillMBps = telemetry.MB(int64(r.fill.Add(now, stats.PiecesHashedGood.Int64()*st.plan.PieceLength)))
	out.BlockingWaitMs = st.takeWait(now).Milliseconds()
	out.LastSeekMs = time.Duration(st.lastSeek.Load()).Milliseconds()
	out.SeekPct = st.seekPct()
	use := s.store.Usage()
	u := st.lastUpdate()
	status := s.store.Status(u.Window)
	out.Mode = string(use.Mode)
	out.Stalled = st.stalled()
	out.CacheUsedMB = telemetry.MB(int64(use.Used) * use.PieceLength)
	out.CacheCapMB = telemetry.MB(int64(use.Slots) * use.PieceLength)
	out.PlayheadByte = st.pos.Load()
	out.FileBytes = st.file.Length()
	out.WastedMB = telemetry.MB(got - stats.BytesReadUsefulData.Int64() + use.DiscardedBytes)
	out.PieceMap = telemetry.Map(u.Window, u.Piece, status)
	if u.Verified > 0 {
		end := int64(u.Piece+u.Verified) * use.PieceLength
		ahead := min(end-st.file.Offset(), st.file.Length()) - out.PlayheadByte
		out.BufferedAheadMB = telemetry.MB(max(0, ahead))
	}
	out.PrebufferPct = 100
	if out.State == string(Prebuffering) {
		out.PrebufferPct = st.prebufferPct(u, status)
	}
	return out
}

func (st *stream) prebufferPct(u scheduler.Update, status []ringstore.PieceStatus) int {
	need := st.startPieces(u.Piece)
	sum := int64(0)
	for i := range need {
		if j := u.Piece + i - u.Window.Begin; j >= 0 && j < len(status) {
			if status[j].Verified {
				sum += st.plan.PieceLength
			} else {
				sum += min(status[j].Bytes, st.plan.PieceLength)
			}
		}
	}
	return int(100 * sum / (int64(need) * st.plan.PieceLength))
}
