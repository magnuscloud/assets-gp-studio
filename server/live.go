package server

// Reusing the open tab when the UI is started again.
//
// The page keeps one request open to GET /api/live. When the server stops,
// the request fails and the page keeps retrying; when a new run answers with
// a different instance id, the page reloads itself. A new run accepts the
// previous run's token (from the session file, session.go) at POST
// /api/renew only, which hands out the new token, so an open tab survives a
// restart without a new link. The launcher waits briefly for a page to come
// back (PageConnected) and opens a new tab only when none does.
//
// POST /api/quit lets a new run replace an older one still listening on the
// same port: the new run reads the old run's token from the session file,
// which only this user can read.

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

// livePoll is how long GET /api/live holds a request open. Short enough to
// stay well inside browser and proxy timeouts.
var livePoll = 20 * time.Second

type live struct {
	instance string
	prev     string // the previous run's token, accepted at /api/renew only

	seenOnce sync.Once
	seen     chan struct{} // closed when a page first calls /api/live or /api/renew

	stopOnce sync.Once
	stop     chan struct{} // closed when the server stops: releases held requests

	mu     sync.Mutex
	onQuit func()
}

func newLive() *live {
	b := make([]byte, 8)
	rand.Read(b)
	return &live{instance: hex.EncodeToString(b), seen: make(chan struct{}), stop: make(chan struct{})}
}

// Port is the 127.0.0.1 port the server answers on.
func (s *Server) Port() int { return s.port }

// AcceptPrevious lets a page that still holds tok, the previous run's token,
// exchange it for this run's token at POST /api/renew. Call before serving.
func (s *Server) AcceptPrevious(tok string) {
	if tok != s.token {
		s.live.prev = tok
	}
}

// OnQuit sets what POST /api/quit does once its answer is sent: usually
// stopping the process so that a new run can take the port.
func (s *Server) OnQuit(f func()) {
	s.live.mu.Lock()
	s.live.onQuit = f
	s.live.mu.Unlock()
}

// PageConnected reports whether a page called /api/live or /api/renew within
// wait: an already open tab that found this run.
func (s *Server) PageConnected(wait time.Duration) bool {
	select {
	case <-s.live.seen:
		return true
	default:
	}
	select {
	case <-s.live.seen:
		return true
	case <-time.After(wait):
		return false
	}
}

// Stop releases requests held by /api/live, so a shutdown need not wait.
func (s *Server) Stop() { s.live.stopOnce.Do(func() { close(s.live.stop) }) }

func (s *Server) markSeen() { s.live.seenOnce.Do(func() { close(s.live.seen) }) }

// prevTokenOK reports whether tok is the previous run's token.
func (s *Server) prevTokenOK(tok string) bool {
	return s.live.prev != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(s.live.prev)) == 1
}

// liveWait answers at once when the page knows another instance (or none),
// otherwise holds the request until the server stops or livePoll passes.
func (s *Server) liveWait(w http.ResponseWriter, r *http.Request) {
	s.markSeen()
	if r.URL.Query().Get("instance") == s.live.instance {
		t := time.NewTimer(livePoll)
		defer t.Stop()
		select {
		case <-t.C:
		case <-s.live.stop:
		case <-r.Context().Done():
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"instance": s.live.instance})
}

// renew trades the previous run's token (checked in guardAPI) for this one.
func (s *Server) renew(w http.ResponseWriter, _ *http.Request) {
	s.markSeen()
	writeJSON(w, http.StatusOK, map[string]string{"token": s.token, "instance": s.live.instance})
}

// quit answers, then stops this run so that a new one can take the port.
func (s *Server) quit(w http.ResponseWriter, _ *http.Request) {
	s.live.mu.Lock()
	f := s.live.onQuit
	s.live.mu.Unlock()
	if f == nil {
		writeErr(w, http.StatusNotImplemented, "this run cannot be stopped from here")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
	s.Stop()
	go func() {
		time.Sleep(100 * time.Millisecond) // let the answer reach the caller
		f()
	}()
}
