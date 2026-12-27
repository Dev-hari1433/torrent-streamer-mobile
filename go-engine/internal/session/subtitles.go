package session

import (
	"bytes"
	"context"
	"io"
	"path"
	"sync"
	"time"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/streamserver"
)

const subtitlePoll = 50 * time.Millisecond

// subtitles fetches external subtitle files after streaming has started, one piece at a
// time through the slot that the scheduler lends, and keeps them in memory.
type subtitles struct {
	st      *stream
	started chan struct{}
	once    sync.Once

	mu    sync.Mutex
	files []*subtitle
}

type subtitle struct {
	FileInfo
	requested bool
	ready     chan struct{} // closed once data is set
	data      []byte
}

func newSubtitles(st *stream, files []FileInfo) *subtitles {
	s := &subtitles{st: st, started: make(chan struct{})}
	for _, f := range files {
		s.files = append(s.files, &subtitle{FileInfo: f, ready: make(chan struct{})})
	}
	return s
}

func (s *subtitles) streamingStarted() { s.once.Do(func() { close(s.started) }) }

func (s *subtitles) servable() []streamserver.File {
	var out []streamserver.File
	for _, f := range s.files {
		out = append(out, streamserver.File{Index: f.Index, Name: f.Path, Size: f.Bytes,
			Open: func(ctx context.Context, off int64) (io.ReadCloser, error) {
				s.mu.Lock()
				f.requested = true
				s.mu.Unlock()
				select {
				case <-f.ready:
					return io.NopCloser(bytes.NewReader(f.data[off:])), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}})
	}
	return out
}

func (s *subtitles) describe(srv *streamserver.Server) []Subtitle {
	out := []Subtitle{}
	for _, f := range s.files {
		out = append(out, Subtitle{f.Index, srv.URL(f.Index), streamserver.ContentType(f.Path), path.Base(f.Path), languageOf(f.Path)})
	}
	return out
}

func (s *subtitles) run() {
	select {
	case <-s.st.ctx.Done():
		return
	case <-s.started:
	}
	defer s.st.sched.Return()
	for f := s.next(); f != nil; f = s.next() {
		data, ok := s.fetch(f)
		if !ok {
			return
		}
		f.data = data
		close(f.ready)
	}
}

// next prefers a file the player has asked for.
func (s *subtitles) next() *subtitle {
	s.mu.Lock()
	defer s.mu.Unlock()
	var first *subtitle
	for _, f := range s.files {
		if f.data != nil {
			continue
		}
		if f.requested {
			return f
		}
		if first == nil {
			first = f
		}
	}
	return first
}

func (s *subtitles) fetch(f *subtitle) ([]byte, bool) {
	t := s.st.s.t
	file := t.Files()[f.Index]
	pl := s.st.plan.PieceLength
	data := make([]byte, f.Bytes)
	tick := time.NewTicker(subtitlePoll)
	defer tick.Stop()
	for done := int64(0); done < f.Bytes; {
		abs := file.Offset() + done
		piece := int(abs / pl)
		s.st.sched.Borrow(piece)
		if s.st.s.store.Verified(piece) {
			end := min(f.Bytes, done+pl-abs%pl)
			if _, err := t.Piece(piece).Storage().ReadAt(data[done:end], abs%pl); err == nil {
				done = end
				continue
			}
		}
		select {
		case <-s.st.ctx.Done():
			return nil, false
		case <-tick.C:
		}
	}
	return data, true
}
