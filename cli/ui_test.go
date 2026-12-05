package cli

import (
	"bytes"
	"net"
	"strconv"
	"strings"
	"testing"
)

// A busy port leads to a question; Enter takes the suggested free port and
// a typed number is used as given.
func TestListenAsksForAnotherPortWhenBusy(t *testing.T) {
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
