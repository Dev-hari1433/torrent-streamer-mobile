package torrentengine

import (
	"encoding/json"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"
)

// maxQueuedTelemetry bounds the queue when the listener is slow. Other events are few,
// since each follows from a state change, and are never dropped.
const maxQueuedTelemetry = 4

type envelope struct {
	V         int    `json:"v"`
	Type      string `json:"type"`
	SessionID string `json:"sessionId"`
	Seq       int64  `json:"seq"`
	TsMs      int64  `json:"tsMs"`
	Data      any    `json:"data"`
}

// dispatcher delivers events to the listener on one goroutine, holding no lock.
type dispatcher struct {
	listener EventListener
	done     chan struct{}

	mu     sync.Mutex
	ready  *sync.Cond
	queue  []envelope
	seq    int64
	latest any
	closed bool
}

func newDispatcher(l EventListener) *dispatcher {
	d := &dispatcher{listener: l, done: make(chan struct{})}
	d.ready = sync.NewCond(&d.mu)
	go d.run()
	return d
}

// session returns the emit function for a new session. It never blocks.
func (d *dispatcher) session(id string) func(string, any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seq, d.latest = 0, nil
	return func(kind string, data any) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.closed {
			return
		}
		if kind == "TELEMETRY" {
			d.latest = data
			d.dropOldTelemetryLocked()
		}
		if m, ok := data.(map[string]any); ok && kind == "STATE" && m["reason"] == "RELEASED" {
			d.latest = nil
		}
		d.seq++
		d.queue = append(d.queue, envelope{contractVersion, kind, id, d.seq, time.Now().UnixMilli(), data})
		d.ready.Signal()
	}
}

func (d *dispatcher) dropOldTelemetryLocked() {
	n, first := 0, -1
	for i, e := range d.queue {
		if e.Type == "TELEMETRY" {
			if n++; first < 0 {
				first = i
			}
		}
	}
	if n >= maxQueuedTelemetry {
		d.queue = append(d.queue[:first], d.queue[first+1:]...)
	}
}

func (d *dispatcher) run() {
	defer close(d.done)
	for {
		d.mu.Lock()
		for len(d.queue) == 0 && !d.closed {
			d.ready.Wait()
		}
		if len(d.queue) == 0 {
			d.mu.Unlock()
			return
		}
		e := d.queue[0]
		d.queue = d.queue[1:]
		d.mu.Unlock()
		d.deliver(e)
	}
}

func (d *dispatcher) deliver(e envelope) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic in listener", "value", r, "stack", string(debug.Stack()))
		}
	}()
	b, err := json.Marshal(e)
	if err != nil {
		slog.Error("event lost", "type", e.Type, "err", err)
		return
	}
	d.listener.OnEvent(string(b))
}

func (d *dispatcher) snapshot() string {
	d.mu.Lock()
	latest := d.latest
	d.mu.Unlock()
	if latest == nil {
		return "{}"
	}
	b, err := json.Marshal(latest)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// close delivers what is queued and reports whether that finished within limit.
func (d *dispatcher) close(limit time.Duration) bool {
	d.mu.Lock()
	d.closed = true
	d.ready.Signal()
	d.mu.Unlock()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-d.done:
		return true
	case <-timer.C:
		return false
	}
}
