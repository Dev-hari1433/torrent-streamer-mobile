// Package streamserver serves torrent files to the player over loopback HTTP.
//
// The contract is docs/CONTRACTS.md section 2.
package streamserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	readHeaderTimeout = 5 * time.Second
	idleTimeout       = 60 * time.Second
	maxConnections    = 8
	copyBufferSize    = 64 << 10
)

// ErrBind means the loopback listener could not be created.
var ErrBind = errors.New("could not listen on loopback")

// File is one servable file.
type File struct {
	Index int
	Name  string // used only for the content type
	Size  int64
	// Video marks the main file: a newer GET for it cancels the older one.
	Video bool
	// Open returns a reader positioned at off. Reads block until data is available
	// and return promptly once ctx ends.
	Open func(ctx context.Context, off int64) (io.ReadCloser, error)
}

// Server serves the files of one stream. It has its own port and token.
type Server struct {
	host     string // 127.0.0.1:port
	infohash string
	token    string
	files    map[string]File // by decimal index

	http   *http.Server
	ctx    context.Context
	cancel context.CancelFunc
	served sync.WaitGroup // handlers and the accept loop

	mu          sync.Mutex
	stopping    bool
	cancelVideo context.CancelFunc
	videoGen    uint64
	idle        []net.Conn // oldest first
	conns       int
}

// Start listens on a new port and serves files.
func Start(infohash string, files []File) (*Server, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBind, err)
	}
	var tok [16]byte
	rand.Read(tok[:]) // Never fails.
	s := &Server{
		host: ln.Addr().String(), infohash: infohash, token: hex.EncodeToString(tok[:]),
		files: map[string]File{},
	}
	for _, f := range files {
		s.files[strconv.Itoa(f.Index)] = f
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.http = &http.Server{
		Handler:           http.HandlerFunc(s.serve),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		ConnState:         s.connState,
		BaseContext:       func(net.Listener) context.Context { return s.ctx },
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	s.served.Go(func() { _ = s.http.Serve(ln) })
	return s, nil
}

// URL returns the address of a file.
func (s *Server) URL(index int) string {
	return fmt.Sprintf("http://%s/stream/%s/%d", s.host, s.infohash, index)
}

// Token is the bearer token every request must carry.
func (s *Server) Token() string { return s.token }

// Close aborts every request and waits for the handlers until ctx ends.
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	s.stopping = true
	s.mu.Unlock()
	s.cancel()
	_ = s.http.Close()
	done := make(chan struct{})
	go func() { s.served.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// connState closes the oldest idle connection when there are too many.
func (s *Server) connState(c net.Conn, st http.ConnState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, x := range s.idle {
		if x == c {
			s.idle = append(s.idle[:i], s.idle[i+1:]...)
			break
		}
	}
	switch st {
	case http.StateNew:
		s.conns++
	case http.StateIdle:
		s.idle = append(s.idle, c)
	case http.StateClosed, http.StateHijacked:
		s.conns--
	}
	if s.conns > maxConnections && len(s.idle) > 0 {
		_ = s.idle[0].Close()
	}
}

func (s *Server) enter() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return false
	}
	s.served.Add(1)
	return true
}

// supersede cancels the previous video request and returns a context for this one.
func (s *Server) supersede(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancelVideo != nil {
		s.cancelVideo()
	}
	s.videoGen++
	gen := s.videoGen
	s.cancelVideo = cancel
	return ctx, func() {
		cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.videoGen == gen {
			s.cancelVideo = nil
		}
	}
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if !s.enter() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer s.served.Done()

	if r.Host != s.host {
		w.WriteHeader(http.StatusMisdirectedRequest)
		return
	}
	got, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	index, ok := strings.CutPrefix(r.URL.Path, "/stream/"+s.infohash+"/")
	f, known := s.files[index]
	if !ok || !known {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	s.serveFile(w, r, f)
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, f File) {
	etag := fmt.Sprintf("%q", fmt.Sprintf("%s-%d", s.infohash, f.Index))
	h := w.Header()
	h.Set("Accept-Ranges", "bytes")
	h.Set("ETag", etag)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")

	start, end, res := parseRange(r.Header.Get("Range"), f.Size)
	if ir := r.Header.Get("If-Range"); ir != "" && ir != etag {
		res = rangeNone
	}
	status := http.StatusPartialContent
	switch res {
	case rangeUnsatisfiable:
		h.Set("Content-Range", fmt.Sprintf("bytes */%d", f.Size))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	case rangeNone:
		start, end, status = 0, f.Size-1, http.StatusOK
	case rangeOK:
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, f.Size))
	}
	length := end - start + 1
	h.Set("Content-Type", ContentType(f.Name))
	h.Set("Content-Length", strconv.FormatInt(length, 10))
	if r.Method == http.MethodHead || length == 0 {
		w.WriteHeader(status)
		return
	}

	ctx := r.Context()
	if f.Video {
		var done func()
		ctx, done = s.supersede(ctx)
		defer done()
	}
	// Headers go out before any data exists, so a slow swarm is not mistaken for a
	// dead server.
	w.WriteHeader(status)
	if err := http.NewResponseController(w).Flush(); err != nil {
		return
	}
	body, err := f.Open(ctx, start)
	if err == nil {
		var n int64
		n, err = io.CopyBuffer(onlyWriter{w}, io.LimitReader(body, length), make([]byte, copyBufferSize))
		body.Close()
		if err == nil && n != length {
			err = io.ErrUnexpectedEOF
		}
	}
	if err != nil || ctx.Err() != nil {
		// Cut the connection, so that a short body cannot look complete.
		panic(http.ErrAbortHandler)
	}
}

// onlyWriter hides ReadFrom, which would replace the copy buffer.
type onlyWriter struct{ io.Writer }

// ContentType maps a file name to the type sent to the player.
func ContentType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".mkv":
		return "video/x-matroska"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".ts", ".m2ts":
		return "video/mp2t"
	case ".avi":
		return "video/x-msvideo"
	case ".srt":
		return "application/x-subrip"
	case ".ass", ".ssa":
		return "text/x-ssa"
	case ".vtt":
		return "text/vtt"
	}
	return "application/octet-stream"
}
