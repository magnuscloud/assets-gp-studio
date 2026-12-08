package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A busy port leads to a question; Enter takes the suggested free port and
// a typed number is used as given.
func TestListenAsksForAnotherPortWhenBusy(t *testing.T) {
	isolateCache(t)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port

	srv, _, err := NewUIServer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ln, err := listen(srv, port, strings.NewReader("\n"), &out)
	if err != nil {
		t.Fatal(err)
	}
	got := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if got == port || !strings.Contains(out.String(), "is not available") || !strings.Contains(srv.URL(), ":"+strconv.Itoa(got)+"/") {
		t.Fatalf("suggested port not used: port %d, output %q, url %s", got, out.String(), srv.URL())
	}

	// A typed port, after one invalid answer.
	want := freePort(got + 1)
	out.Reset()
	ln, err = listen(srv, port, strings.NewReader("abc\n"+strconv.Itoa(want)+"\n"), &out)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if p := ln.Addr().(*net.TCPAddr).Port; p != want || !strings.Contains(out.String(), "Enter a number") {
		t.Fatalf("typed port: got %d want %d, output %q", p, want, out.String())
	}
}

// isolateCache points the user cache folder (session file, samples) at a
// temporary folder on every platform.
func isolateCache(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", d)
	t.Setenv("LocalAppData", d)
	t.Setenv("HOME", d)
}

// A rerun on the port of an older run stops it, takes the port, and lets
// the older run's tab trade its token for the new one.
func TestRerunReplacesOlderRun(t *testing.T) {
	isolateCache(t)
	old, _, err := NewUIServer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := old.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	port := old.Port()
	StartSession(old, port)
	if PreviousToken(port) != old.Token() {
		t.Fatal("session file should hold the running token")
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	old.OnQuit(stop)
	served := make(chan error, 1)
	go func() { served <- old.Serve(ctx, ln) }()

	srv, _, err := NewUIServer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ln2, err := listen(srv, port, strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("%v; output %q", err, out.String())
	}
	defer ln2.Close()
	if srv.Port() != port || !strings.Contains(out.String(), "Stopped the GP Studio UI") {
		t.Fatalf("port %d want %d, output %q", srv.Port(), port, out.String())
	}
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("older run still serving")
	}

	StartSession(srv, port)
	if PreviousToken(port) != srv.Token() {
		t.Fatal("session file should now hold the new token")
	}
	ctx2, stop2 := context.WithCancel(context.Background())
	defer stop2()
	go srv.Serve(ctx2, ln2)
	req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:"+strconv.Itoa(port)+"/api/renew", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GPStudio-Token", old.Token())
	res, err := (&http.Client{Transport: &http.Transport{Proxy: nil}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var got struct{ Token string }
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil || got.Token != srv.Token() {
		t.Fatalf("renew: %d %v %q", res.StatusCode, err, got.Token)
	}
	if !srv.PageConnected(0) {
		t.Fatal("the renewing tab counts as connected")
	}
}
