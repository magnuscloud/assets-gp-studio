package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/magnuscloud/assets-gp-studio/engine"
)

// /api/repos needs the token, lists workspace repositories and added
// folders, and writes nothing.
func TestRepos(t *testing.T) {
	dir := t.TempDir()
	s, h := newTestServer(t, dir)
	s.WritePerProject()
	if err := os.MkdirAll(filepath.Join(dir, "orders-web", ".github", "workflows"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "orders-web", ".github", "workflows", "build.yml"), []byte("on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: make\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	extra := t.TempDir()
	if err := s.AllowAssess([]string{extra}); err != nil {
		t.Fatal(err)
	}

	if w := do(h, s, "GET", "/api/repos", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", w.Code)
	}
	before := snapshot(t, dir)
	w := do(h, s, "GET", "/api/repos", "", withToken(s.Token()))
	var got []engine.Repo
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(got) != 2 || got[0].ID != "ws:orders-web" || got[0].CI != "github-actions" || got[1].ID != "repo:1" || !got[1].Added {
		t.Fatalf("got %+v", got)
	}
	// The id is the one /api/assess takes.
	if w := do(h, s, "POST", "/api/assess", `{"repo":"ws:orders-web"}`, withToken(s.Token())); w.Code != http.StatusOK {
		t.Fatalf("assess ws:orders-web: %d %s", w.Code, w.Body)
	}
	for _, bad := range []string{"ws:..", "ws:.deleted", "ws:nope"} {
		if w := do(h, s, "POST", "/api/assess", `{"repo":"`+bad+`"}`, withToken(s.Token())); w.Code != http.StatusBadRequest {
			t.Errorf("assess %s: want 400, got %d", bad, w.Code)
		}
	}
	if after := snapshot(t, dir); !reflect.DeepEqual(after, before) {
		t.Error("listing repositories changed the folder")
	}
}
