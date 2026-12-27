package session

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"golang.org/x/time/rate"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/ringstore"
)

const (
	defaultMetaTimeout = 60 * time.Second
	stopLimit          = 3 * time.Second
	boostedPeers       = 120
)

// Config is fixed for the life of a session.
type Config struct {
	CacheDir          string
	ListenPort        int
	Trackers          []string // used in addition to the torrent's own, unless it is private
	DHT, PEX, LSD     bool
	Upload            *rate.Limiter
	MaxPeersUnmetered int
	MaxPeersMetered   int
	TelemetryInterval time.Duration
	Logger            *slog.Logger
	// MetaTimeout defaults to 60 seconds.
	MetaTimeout time.Duration
	// Tune lets tests change the client configuration.
	Tune func(*torrent.ClientConfig)
	// Emit receives events in order. It must not block or call the session.
	Emit func(kind string, data any)
}

// Network is the state of the device's default network.
type Network struct {
	Connected        bool   `json:"connected"`
	Metered          bool   `json:"metered"`
	DownloadsAllowed bool   `json:"downloadsAllowed"`
	InterfaceName    string `json:"interfaceName"`
	Generation       int64  `json:"generation"`
}

// Session is one opened torrent.
type Session struct {
	cfg      Config
	infohash string
	own      [][]string // trackers named by the torrent or magnet itself

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup // every goroutine the session starts
	state  machine
	store  *ringstore.Store
	owed   owed
	client *torrent.Client
	t      *torrent.Torrent

	ops sync.Mutex // serialises SelectFile, network and memory changes, and teardown

	mu        sync.Mutex // guards the fields below; a leaf lock
	files     []FileInfo
	fromCache bool
	net       Network
	pressure  int
	boost     bool
	allowed   chan struct{} // closed while downloading is allowed
	stream    *stream

	stopOnce sync.Once
	stopped  chan struct{}
}

// OpenMagnet starts resolving a magnet link.
func OpenMagnet(cfg Config, net Network, uri string) (*Session, error) {
	spec, err := torrent.TorrentSpecFromMagnetUri(uri)
	if err != nil {
		return nil, Errorf(BadInput, "magnet: %v", err)
	}
	return start(cfg, net, spec, false)
}

// OpenTorrent starts a session from the contents of a .torrent file.
func OpenTorrent(cfg Config, net Network, file []byte) (*Session, error) {
	if len(file) > maxTorrentBytes {
		return nil, Errorf(MetaTooLarge, "torrent file of %d bytes", len(file))
	}
	var mi metainfo.MetaInfo
	d := bencode.NewDecoder(bytes.NewReader(file))
	if err := d.Decode(&mi); err != nil {
		return nil, Errorf(BadInput, "torrent file: %v", err)
	}
	if len(mi.InfoBytes) > maxInfoBytes {
		return nil, Errorf(MetaTooLarge, "info of %d bytes", len(mi.InfoBytes))
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return nil, Errorf(BadInput, "torrent info: %v", err)
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(&mi)
	if err != nil {
		return nil, Errorf(BadInput, "torrent info: %v", err)
	}
	return start(cfg, net, spec, isPrivate(&info))
}

func isPrivate(info *metainfo.Info) bool { return info.Private != nil && *info.Private }

func start(cfg Config, net Network, spec *torrent.TorrentSpec, private bool) (*Session, error) {
	s := &Session{
		cfg: cfg, net: net, store: ringstore.New(),
		allowed: make(chan struct{}), stopped: make(chan struct{}),
	}
	s.state = machine{state: Idle, changed: func(from, to State, reason string) {
		cfg.Emit("STATE", map[string]any{"from": from, "to": to, "reason": reason})
	}}
	s.infohash = spec.InfoHash.HexString()
	if spec.InfoHash.IsZero() {
		s.infohash = spec.InfoHashV2.Value.HexString()
	}
	s.own = supportedTrackers(spec.Trackers)

	cc := torrent.NewDefaultClientConfig()
	cc.DefaultStorage = s.store
	cc.ListenPort = cfg.ListenPort
	cc.NoDefaultPortForwarding = true // Needs an interface list, which Android withholds.
	cc.NoDHT = !cfg.DHT || private
	cc.DisablePEX = !cfg.PEX || private
	if cfg.LSD && !private {
		cc.LocalServiceDiscovery = &torrent.LocalServiceDiscoveryConfig{Ifi: net.InterfaceName}
	}
	cc.DisableWebseeds = true
	cc.UploadRateLimiter = cfg.Upload
	cc.EstablishedConnsPerTorrent = s.peerLimit()
	cc.HalfOpenConnsPerTorrent = 40
	cc.DialRateLimiter = rate.NewLimiter(30, 30)
	cc.StealRequestGrace = time.Second
	cc.MaxUnverifiedBytes = 0 // The window already bounds what is in flight.
	cc.Slogger = cfg.Logger
	s.owed.register(&cc.Callbacks)
	if cfg.Tune != nil {
		cfg.Tune(cc)
	}
	client, err := torrent.NewClient(cc)
	if err != nil {
		return nil, Errorf(Internal, "starting client: %v", err)
	}
	s.client = client

	spec.Trackers = s.own
	if !private {
		// A private magnet is not recognisable until its metadata arrives; onInfo then
		// removes these again.
		spec.Trackers = append(slices.Clone(s.own), supportedTrackers(metainfo.AnnounceList{cfg.Trackers})...)
	}
	spec.Storage = s.store
	spec.DisableInitialPieceCheck = true // S6
	spec.Sources, spec.Webseeds = nil, nil
	s.t, _, err = client.AddTorrentSpec(spec)
	if err != nil {
		client.Close()
		return nil, Errorf(BadInput, "adding torrent: %v", err)
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.applyNetwork()
	s.state.to(ResolvingMeta, "OPENED")
	s.wg.Go(s.resolve)
	s.wg.Go(s.monitor)
	return s, nil
}

// State returns the current state.
func (s *Session) State() State { return s.state.get() }

// Done is closed after cleanup.
func (s *Session) Done() <-chan struct{} { return s.stopped }

// resolve waits for metadata. It counts ticks instead of comparing clocks, so time that
// the process spends frozen in the background does not use up the limit.
func (s *Session) resolve() {
	limit := s.cfg.MetaTimeout
	if limit == 0 {
		limit = defaultMetaTimeout
	}
	step := min(time.Second, limit)
	tick := time.NewTicker(step)
	defer tick.Stop()
	for waited := time.Duration(0); ; {
		select {
		case <-s.ctx.Done():
			return
		case <-s.t.GotInfo():
			s.onInfo()
			return
		case <-tick.C:
			if waited += step; waited >= limit {
				s.fail(MetaTimeout)
				return
			}
		}
	}
}

func (s *Session) onInfo() {
	info := s.t.Info()
	if len(s.t.Metainfo().InfoBytes) > maxInfoBytes {
		s.fail(MetaTooLarge)
		return
	}
	private := isPrivate(info)
	if private {
		s.t.ModifyTrackers(s.own)
	}
	files := listFiles(info)
	if len(files) != len(s.t.Files()) {
		s.fail(Internal)
		return
	}
	suggested, picker := choose(files)
	list, truncated := listed(files)
	s.mu.Lock()
	s.files = files
	fromCache := s.fromCache
	s.mu.Unlock()

	if !s.state.to(SelectingFile, "METADATA") {
		return
	}
	s.cfg.Emit("METADATA_READY", map[string]any{
		"infohash": s.infohash, "name": info.BestName(), "totalBytes": info.TotalLength(),
		"pieceLength": info.PieceLength, "pieceCount": info.NumPieces(),
		"private": private, "fromCache": fromCache,
		"suggestedFileIndex": suggested, "needsPicker": picker,
		"files": list, "truncated": truncated,
	})
	if suggested < 0 {
		s.fail(NoVideo)
	}
}

// fail reports a fatal error and stops the session.
func (s *Session) fail(c Code) {
	s.cfg.Emit("ERROR", map[string]any{"code": c, "fatal": true})
	s.beginStop(string(c))
}

// SupplyMetadata offers a cache document. It returns false if metadata is already known.
func (s *Session) SupplyMetadata(doc string) (bool, error) {
	info, trackers, err := parseCacheDoc(doc)
	if err != nil {
		return false, Errorf(BadInput, "cache document: %v", err)
	}
	if s.State() != ResolvingMeta || s.t.Info() != nil {
		return false, nil
	}
	s.mu.Lock()
	s.fromCache = true
	s.mu.Unlock()
	if err := s.t.SetInfoBytes(info); err != nil {
		s.mu.Lock()
		s.fromCache = false
		s.mu.Unlock()
		return false, Errorf(MetaMismatch, "%v", err)
	}
	if !isPrivate(s.t.Info()) && len(trackers) > 0 {
		s.t.AddTrackers([][]string{trackers})
	}
	return true, nil
}

// ExportMetadata returns the cache document.
func (s *Session) ExportMetadata() (string, error) {
	info := s.t.Info()
	if info == nil {
		return "", Errorf(BadState, "metadata is not known yet")
	}
	if isPrivate(info) {
		return "", Errorf(BadState, "private torrents are not cached")
	}
	mi := s.t.Metainfo()
	doc, err := newCacheDoc(s.infohash, mi.InfoBytes, flatten(mi.UpvertedAnnounceList()), info.BestName(), info.TotalLength())
	if err != nil {
		return "", Errorf(Internal, "%v", err)
	}
	if len(doc) > maxCacheDocument {
		return "", Errorf(MetaTooLarge, "document of %d bytes", len(doc))
	}
	return doc, nil
}

func (s *Session) peerLimit() int {
	n := s.cfg.MaxPeersUnmetered
	if s.boost {
		n = max(n, boostedPeers)
	}
	if s.net.Metered {
		n = s.cfg.MaxPeersMetered
	}
	switch {
	case s.pressure >= 2:
		n = min(n, 25)
	case s.pressure == 1:
		n = min(n, 45)
	}
	return n
}

// SetNetwork applies a new default network.
func (s *Session) SetNetwork(n Network) {
	s.ops.Lock()
	defer s.ops.Unlock()
	s.mu.Lock()
	moved := n.Generation != s.net.Generation
	s.net = n
	s.mu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	s.applyNetwork()
	if !moved || !n.Connected {
		return
	}
	// Sockets of the old network are dead but would take minutes to time out.
	for _, c := range s.t.PeerConns() {
		c.Close()
	}
	s.t.Reannounce()
	if info := s.t.Info(); info != nil && isPrivate(info) {
		return
	}
	for _, d := range s.client.DhtServers() {
		done, stop, err := s.t.AnnounceToDht(d)
		if err != nil {
			continue
		}
		s.wg.Go(func() {
			defer stop()
			select {
			case <-done:
			case <-s.ctx.Done():
			}
		})
	}
}

func (s *Session) applyNetwork() {
	s.mu.Lock()
	allow := s.net.Connected && s.net.DownloadsAllowed
	limit := s.peerLimit()
	isOpen := false
	select {
	case <-s.allowed:
		isOpen = true
	default:
	}
	switch {
	case allow && !isOpen:
		close(s.allowed)
	case !allow && isOpen:
		s.allowed = make(chan struct{})
	}
	s.mu.Unlock()
	if allow {
		s.t.AllowDataDownload()
	} else {
		s.t.DisallowDataDownload()
	}
	s.t.SetMaxEstablishedConns(limit)
}

// downloadsAllowed returns a channel that is closed while downloading is allowed.
func (s *Session) downloadsAllowed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.allowed
}

// SetPressure applies a memory pressure level from 0 to 3.
func (s *Session) SetPressure(level int) {
	s.ops.Lock()
	defer s.ops.Unlock()
	s.mu.Lock()
	s.pressure = level
	limit, st := s.peerLimit(), s.stream
	s.mu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	s.t.SetMaxEstablishedConns(limit)
	if st != nil {
		st.applyPressure(level)
	}
	if level >= 2 {
		debug.FreeOSMemory()
	}
}

func (s *Session) setBoost(on bool) {
	s.mu.Lock()
	changed := s.boost != on
	s.boost = on
	limit := s.peerLimit()
	s.mu.Unlock()
	if changed {
		s.t.SetMaxEstablishedConns(limit)
	}
}

func (s *Session) current() *stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stream
}

// beginStop starts teardown once, without waiting for it.
func (s *Session) beginStop(reason string) {
	s.stopOnce.Do(func() {
		s.state.to(Stopping, reason)
		s.cancel()
		go s.teardown()
	})
}

// Stop tears the session down and waits up to limit.
func (s *Session) Stop(limit time.Duration) error {
	s.beginStop("STOPPED")
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-s.stopped:
		return nil
	case <-timer.C:
		return Errorf(StopTimeout, "not cleaned up after %v", limit)
	}
}

// teardown follows ARCHITECTURE section 8.1.
func (s *Session) teardown() {
	ctx, cancel := context.WithTimeout(context.Background(), stopLimit)
	defer cancel()
	s.ops.Lock()
	defer s.ops.Unlock()

	if st := s.current(); st != nil {
		st.close(ctx)
	}
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		s.wg.Wait()
		s.t.Drop()
		s.client.Close()
	}()
	select {
	case <-closed:
	case <-ctx.Done():
		s.cfg.Logger.Warn("client did not close in time")
	}
	// The store refuses all access from here on, so a client that is still closing
	// cannot touch the memory.
	limit := 100 * time.Millisecond
	if d, ok := ctx.Deadline(); ok {
		limit = max(limit, time.Until(d))
	}
	if err := s.store.Deactivate(limit); err != nil {
		s.cfg.Logger.Warn("ring not freed", "err", err)
	}
	if err := ringstore.CleanStaleCache(s.cfg.CacheDir); err != nil {
		s.cfg.Logger.Warn("cache not wiped", "err", err)
	}
	debug.FreeOSMemory()
	s.state.to(CleanedUp, "RELEASED")
	close(s.stopped)
}

func mapRingError(err error) error {
	switch {
	case errors.Is(err, ringstore.ErrPieceTooLarge):
		return Errorf(PieceTooLarge, "%v", err)
	case errors.Is(err, ringstore.ErrNoMemory):
		return Errorf(NoMemory, "%v", err)
	case errors.Is(err, ringstore.ErrNoSpace):
		return Errorf(NoSpace, "%v", err)
	}
	return Errorf(Internal, "%v", err)
}
