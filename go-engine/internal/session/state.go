// Package session runs one torrent from opening to cleanup.
//
// See docs/ARCHITECTURE.md section 8.
package session

import (
	"slices"
	"sync"
)

// State is a lifecycle state.
type State string

const (
	Idle          State = "IDLE"
	ResolvingMeta State = "RESOLVING_META"
	SelectingFile State = "SELECTING_FILE"
	Prebuffering  State = "PREBUFFERING"
	Streaming     State = "STREAMING"
	Seeking       State = "SEEKING"
	Stopping      State = "STOPPING"
	CleanedUp     State = "CLEANED_UP"
)

var transitions = map[State][]State{
	Idle:          {ResolvingMeta},
	ResolvingMeta: {SelectingFile, Stopping},
	SelectingFile: {Prebuffering, Stopping},
	Prebuffering:  {Streaming, SelectingFile, Stopping},
	Streaming:     {Seeking, SelectingFile, Stopping},
	Seeking:       {Streaming, SelectingFile, Stopping},
	Stopping:      {CleanedUp},
}

type machine struct {
	mu    sync.Mutex
	state State
	// changed runs under mu, so that changes are reported in order. It must not block.
	changed func(from, to State, reason string)
}

func (m *machine) get() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// to moves to a state if that is allowed from the current one.
func (m *machine) to(next State, reason string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.Contains(transitions[m.state], next) {
		return false
	}
	prev := m.state
	m.state = next
	if m.changed != nil {
		m.changed(prev, next, reason)
	}
	return true
}
