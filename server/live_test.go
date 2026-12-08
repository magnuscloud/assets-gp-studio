package server

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// GET /api/live answers at once for a page that does not know this run, and
// holds the request for one that does, until the server stops.
func TestLiveHoldsUntilStop(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	if s.PageConnected(0) {
		t.Fatal("no page has called yet")
	}
	w := do(h, s, "GET", "/api/live", "", withToken(s.Token()))
	var got struct{ Instance string }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK || got.Instance == "" {
		t.Fatalf("first call: %d %s", w.Code, w.Body)
	}
	if !s.PageConnected(0) {
		t.Fatal("a page called /api/live")
	}
	done := make(chan int)
	go func() { done <- do(h, s, "GET", "/api/live?instance="+got.Instance, "", withToken(s.Token())).Code }()
	select {
	case <-done:
		t.Fatal("a page that knows this run should be held")
	case <-time.After(100 * time.Millisecond):
	}
	s.Stop()
	select {
	case code := <-done:
		if code != http.StatusOK {
			t.Fatalf("released with %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop should release held requests")
	}
	if w := do(h, s, "GET", "/api/live", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("/api/live needs the token: %d", w.Code)
	}
}

// The previous run's token is good only for trading it for this run's.
func TestRenewWithPreviousToken(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	prev := "ab" + s.Token()[2:]
	s.AcceptPrevious(prev)
	if w := do(h, s, "GET", "/api/info", "", withToken(prev)); w.Code != http.StatusUnauthorized {
		t.Fatalf("previous token must not reach the API: %d", w.Code)
	}
	if w := do(h, s, "POST", "/api/renew", "{}", withToken("cd"+s.Token()[2:])); w.Code != http.StatusUnauthorized {
		t.Fatalf("unknown token renewed: %d", w.Code)
	}
	if w := do(h, s, "POST", "/api/renew", "{}", withToken(prev), withHeader("Origin", "http://evil.example")); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin renew: %d", w.Code)
	}
	w := do(h, s, "POST", "/api/renew", "{}", withToken(prev))
	var got struct{ Token string }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK || got.Token != s.Token() {
		t.Fatalf("renew: %d %s", w.Code, w.Body)
	}
	if !s.PageConnected(0) {
		t.Fatal("a renewing page counts as connected")
	}
	// Without a previous run, an empty token trades for nothing.
	s2, h2 := newTestServer(t, t.TempDir())
	if w := do(h2, s2, "POST", "/api/renew", "{}", withToken("")); w.Code != http.StatusUnauthorized {
		t.Fatalf("empty token renewed: %d", w.Code)
	}
}

// POST /api/quit needs this run's token, and stops the run only if it can.
func TestQuit(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	if w := do(h, s, "POST", "/api/quit", "{}", withToken(s.Token())); w.Code != http.StatusNotImplemented {
		t.Fatalf("no quit hook: %d", w.Code)
	}
	quit := make(chan struct{})
	s.OnQuit(func() { close(quit) })
	if w := do(h, s, "POST", "/api/quit", "{}"); w.Code != http.StatusUnauthorized {
		t.Fatalf("quit without token: %d", w.Code)
	}
	if w := do(h, s, "POST", "/api/quit", "{}", withToken(s.Token())); w.Code != http.StatusOK {
		t.Fatalf("quit: %d %s", w.Code, w.Body)
	}
	select {
	case <-quit:
	case <-time.After(2 * time.Second):
		t.Fatal("quit hook not called")
	}
}
