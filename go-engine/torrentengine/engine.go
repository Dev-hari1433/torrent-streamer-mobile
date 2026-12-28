// Package torrentengine streams one torrent file at a time to a local HTTP client. It is
// the only package passed to gomobile bind.
//
// Structured data crosses the boundary as JSON. Errors read "E_CODE: detail". The formats
// are in docs/CONTRACTS.md.
package torrentengine

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anacrolix/torrent"
	"golang.org/x/time/rate"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/ringstore"
	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/session"
)

const (
	contractVersion = 1
	engineVersion   = "1.1.0"

	minUploadLimit = 16 << 10
	// The library reserves a whole block at once, and peers may ask for up to 128 KiB.
	uploadBurst = 1 << 20
)

// EventListener receives every asynchronous event as one JSON object. Calls are
// serialised and in order. OnEvent must return quickly, and must not call Stop or Close.
type EventListener interface {
	OnEvent(eventJSON string)
}

// live is true while an Engine exists.
var live atomic.Bool

// tune changes the client configuration in tests.
var tune func(*torrent.ClientConfig)

// Engine runs at most one streaming session.
type Engine struct {
	cfg    config
	logger *slog.Logger
	upload *rate.Limiter
	events *dispatcher

	mu       sync.Mutex // serialises opening, closing and device state changes
	closed   bool
	fastSeek bool
	id       string
	current  *session.Session
	net      session.Network
	pressure int
}

type config struct {
	ContractVersion        int      `json:"contractVersion"`
	CacheDir               string   `json:"cacheDir"`
	ListenPort             int      `json:"listenPort"`
	BundledTrackers        []string `json:"bundledTrackers"`
	EnableDht              bool     `json:"enableDht"`
	EnablePex              bool     `json:"enablePex"`
	EnableLsd              bool     `json:"enableLsd"`
	EnableUtp              bool     `json:"enableUtp"`
	Transport              string   `json:"transport"`
	FastSeek               bool     `json:"fastSeek"`
	UploadLimitBytesPerSec int64    `json:"uploadLimitBytesPerSec"`
	MaxPeers               int      `json:"maxPeers"`
	TelemetryIntervalMs    int      `json:"telemetryIntervalMs"`
	LogLevel               string   `json:"logLevel"`
}

type memoryPolicy struct {
	Mode              string `json:"mode"`
	AvailMemBytes     int64  `json:"availMemBytes"`
	TotalMemBytes     int64  `json:"totalMemBytes"`
	LowMemory         bool   `json:"lowMemory"`
	LowRAMDevice      bool   `json:"lowRamDevice"`
	LastExitWasMemory bool   `json:"lastExitWasMemory"`
	FreeDiskBytes     int64  `json:"freeDiskBytes"`
}

func fail(code session.Code, format string, args ...any) error {
	return session.Errorf(code, format, args...)
}

// guard turns a panic into E_INTERNAL, since a panic would end the app.
func guard(err *error) {
	if r := recover(); r != nil {
		slog.Error("panic", "value", r, "stack", string(debug.Stack()))
		*err = fail(session.Internal, "panic: %v", r)
	}
}

// BuildInfo returns the versions in this build as a JSON object.
func BuildInfo() string {
	lib := "unknown"
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, d := range bi.Deps {
			if d.Path == "github.com/anacrolix/torrent" {
				lib = d.Version
				if d.Replace != nil {
					lib += " patched"
				}
			}
		}
	}
	b, _ := json.Marshal(map[string]any{
		"contractVersion": contractVersion, "engine": engineVersion, "go": runtime.Version(), "torrent": lib,
	})
	return string(b)
}

// CleanStaleCache deletes everything under cacheDir/torrent_stream. Call it at cold
// start, before NewEngine. A missing directory is not an error.
func CleanStaleCache(cacheDir string) (err error) {
	defer guard(&err)
	if cacheDir == "" {
		return fail(session.BadInput, "cacheDir is empty")
	}
	if err := ringstore.CleanStaleCache(cacheDir); err != nil {
		return fail(session.Internal, "%v", err)
	}
	return nil
}

func parseConfig(raw string) (config, error) {
	c := config{
		EnableUtp: true, Transport: string(session.TransportAuto), FastSeek: true,
		UploadLimitBytesPerSec: 4 << 20, MaxPeers: 200,
		TelemetryIntervalMs: 1000, LogLevel: "warn",
	}
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return c, fail(session.BadInput, "config: %v", err)
	}
	switch {
	case c.ContractVersion != contractVersion:
		return c, fail(session.BadInput, "contractVersion %d, want %d", c.ContractVersion, contractVersion)
	case c.CacheDir == "":
		return c, fail(session.BadInput, "cacheDir is empty")
	case c.ListenPort < 0 || c.ListenPort > 65535:
		return c, fail(session.BadInput, "listenPort %d", c.ListenPort)
	case c.UploadLimitBytesPerSec != 0 && c.UploadLimitBytesPerSec < minUploadLimit:
		return c, fail(session.BadInput, "uploadLimitBytesPerSec below %d", minUploadLimit)
	case c.MaxPeers < 1 || c.MaxPeers > 500:
		return c, fail(session.BadInput, "maxPeers must be 1 to 500")
	case c.TelemetryIntervalMs < 100 || c.TelemetryIntervalMs > 60_000:
		return c, fail(session.BadInput, "telemetryIntervalMs must be 100 to 60000")
	}
	switch session.Transport(c.Transport) {
	case session.TransportAuto, session.TransportTCP, session.TransportUTP:
	default:
		return c, fail(session.BadInput, "transport %q", c.Transport)
	}
	return c, nil
}

func newLogger(level string) (*slog.Logger, error) {
	if level == "off" {
		return slog.New(slog.DiscardHandler), nil
	}
	var l slog.Level
	if err := l.UnmarshalText([]byte(level)); err != nil {
		return nil, fail(session.BadInput, "logLevel %q", level)
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: l})), nil
}

// NewEngine starts the engine. Nothing touches the network until a torrent is opened.
// At most one Engine may exist per process.
func NewEngine(configJSON string, listener EventListener) (e *Engine, err error) {
	defer guard(&err)
	c, err := parseConfig(configJSON)
	if err != nil {
		return nil, err
	}
	logger, err := newLogger(c.LogLevel)
	if err != nil {
		return nil, err
	}
	if listener == nil {
		return nil, fail(session.BadInput, "listener is missing")
	}
	if !live.CompareAndSwap(false, true) {
		return nil, fail(session.Busy, "an engine already exists")
	}
	return &Engine{
		cfg: c, logger: logger, events: newDispatcher(listener), fastSeek: c.FastSeek,
		upload: rate.NewLimiter(uploadLimit(c.UploadLimitBytesPerSec), uploadBurst),
	}, nil
}

// OpenMagnet starts a session for a magnet link and returns its id. METADATA_READY or
// ERROR follows.
func (e *Engine) OpenMagnet(uri string) (id string, err error) {
	defer guard(&err)
	return e.open(func(c session.Config, n session.Network) (*session.Session, error) {
		return session.OpenMagnet(c, n, uri)
	})
}

// OpenTorrentFile starts a session for the contents of a .torrent file.
func (e *Engine) OpenTorrentFile(torrent []byte) (id string, err error) {
	defer guard(&err)
	return e.open(func(c session.Config, n session.Network) (*session.Session, error) {
		return session.OpenTorrent(c, n, torrent)
	})
}

func (e *Engine) open(start func(session.Config, session.Network) (*session.Session, error)) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return "", fail(session.Closed, "engine is closed")
	}
	if e.current != nil {
		select {
		case <-e.current.Done():
		default:
			return "", fail(session.Busy, "session %s is active", e.id)
		}
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	id := "s-" + hex.EncodeToString(b[:])
	s, err := start(session.Config{
		CacheDir: e.cfg.CacheDir, ListenPort: e.cfg.ListenPort, Trackers: e.cfg.BundledTrackers,
		DHT: e.cfg.EnableDht, PEX: e.cfg.EnablePex, LSD: e.cfg.EnableLsd, UTP: e.cfg.EnableUtp, Upload: e.upload,
		MaxPeers: e.cfg.MaxPeers, Transport: session.Transport(e.cfg.Transport), FastSeek: e.fastSeek,
		TelemetryInterval: time.Duration(e.cfg.TelemetryIntervalMs) * time.Millisecond,
		Logger:            e.logger, Tune: tune, Emit: e.events.session(id),
	}, e.net)
	if err != nil {
		return "", err
	}
	if e.pressure > 0 {
		s.SetPressure(e.pressure)
	}
	e.id, e.current = id, s
	return id, nil
}

// find returns the session if it is the current one and has not ended.
func (e *Engine) find(id string) (*session.Session, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, fail(session.Closed, "engine is closed")
	}
	if e.current == nil || e.id != id {
		return nil, fail(session.NoSession, "unknown session")
	}
	select {
	case <-e.current.Done():
		return nil, fail(session.NoSession, "session has ended")
	default:
		return e.current, nil
	}
}

func parsePolicy(raw string) (mem ringstore.Memory, freeDisk int64, err error) {
	var p memoryPolicy
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return mem, 0, fail(session.BadInput, "policy: %v", err)
	}
	mem = ringstore.Memory{
		AvailBytes: p.AvailMemBytes, TotalBytes: p.TotalMemBytes, LowMemory: p.LowMemory, LowRAMDevice: p.LowRAMDevice, LastExitWasMemory: p.LastExitWasMemory,
	}
	switch p.Mode {
	case "AUTO", "":
	case string(ringstore.ModeRAM), string(ringstore.ModeDisk):
		mem.Force = ringstore.Mode(p.Mode)
	default:
		return mem, 0, fail(session.BadInput, "mode %q", p.Mode)
	}
	return mem, p.FreeDiskBytes, nil
}

// SelectFile allocates the ring, starts prebuffering, and returns StreamInfo. Calling it
// again replaces the current stream.
func (e *Engine) SelectFile(sessionID string, fileIndex int32, policyJSON string) (info string, err error) {
	defer guard(&err)
	mem, freeDisk, err := parsePolicy(policyJSON)
	if err != nil {
		return "", err
	}
	s, err := e.find(sessionID)
	if err != nil {
		return "", err
	}
	out, err := s.SelectFile(int(fileIndex), mem, freeDisk)
	if err != nil {
		return "", err
	}
	out.SessionID = sessionID
	b, err := json.Marshal(out)
	if err != nil {
		return "", fail(session.Internal, "%v", err)
	}
	return string(b), nil
}

// device runs a change of device state, which also applies to later sessions.
func (e *Engine) device(change func(current *session.Session)) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return fail(session.Closed, "engine is closed")
	}
	change(e.current)
	return nil
}

// SetNetwork reports the current default network. Until the first call the engine
// assumes that it may not download.
func (e *Engine) SetNetwork(networkJSON string) (err error) {
	defer guard(&err)
	var n session.Network
	if err := json.Unmarshal([]byte(networkJSON), &n); err != nil {
		return fail(session.BadInput, "network: %v", err)
	}
	return e.device(func(s *session.Session) {
		e.net = n
		if s != nil {
			s.SetNetwork(n)
		}
	})
}

func uploadLimit(bytesPerSec int64) rate.Limit {
	if bytesPerSec == 0 {
		return rate.Inf
	}
	return rate.Limit(bytesPerSec)
}

// SetUploadLimit changes the upload cap at once, also for the current stream. 0 removes it.
func (e *Engine) SetUploadLimit(bytesPerSec int64) (err error) {
	defer guard(&err)
	if bytesPerSec != 0 && bytesPerSec < minUploadLimit {
		return fail(session.BadInput, "upload limit below %d", minUploadLimit)
	}
	return e.device(func(*session.Session) { e.upload.SetLimit(uploadLimit(bytesPerSec)) })
}

// SetFastSeek chooses whether the player gets data before its hash check, except at the start. It
// applies at once, also to the current stream.
func (e *Engine) SetFastSeek(on bool) (err error) {
	defer guard(&err)
	return e.device(func(s *session.Session) {
		e.fastSeek = on
		if s != nil {
			s.SetFastSeek(on)
		}
	})
}

// SetMemoryPressure applies level 0 (normal) to 3 (critical).
func (e *Engine) SetMemoryPressure(level int32) (err error) {
	defer guard(&err)
	if level < 0 || level > 3 {
		return fail(session.BadInput, "level %d", level)
	}
	return e.device(func(s *session.Session) {
		e.pressure = int(level)
		if s != nil {
			s.SetPressure(int(level))
		}
	})
}

// Snapshot returns the latest TELEMETRY data, or "{}" when idle.
func (e *Engine) Snapshot() string { return e.events.snapshot() }

func limitOf(timeoutMs int32) time.Duration {
	return time.Duration(max(0, timeoutMs)) * time.Millisecond
}

// Stop ends the session and returns when it is cleaned up, or after timeoutMs. Stopping
// an unknown or finished session succeeds and does nothing.
func (e *Engine) Stop(sessionID string, timeoutMs int32) (err error) {
	defer guard(&err)
	s, err := e.find(sessionID)
	if err != nil {
		var known *session.Error
		if errors.As(err, &known) && known.Code == session.NoSession {
			return nil
		}
		return err
	}
	return s.Stop(limitOf(timeoutMs))
}

// Close stops any session and releases the engine. Other methods then return E_CLOSED.
// Closing again does nothing.
func (e *Engine) Close(timeoutMs int32) (err error) {
	defer guard(&err)
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	s := e.current
	e.mu.Unlock()
	deadline := time.Now().Add(limitOf(timeoutMs))
	if s != nil {
		err = s.Stop(time.Until(deadline))
	}
	if !e.events.close(max(100*time.Millisecond, time.Until(deadline))) && err == nil {
		err = fail(session.StopTimeout, "the listener did not return")
	}
	live.Store(false)
	return err
}
