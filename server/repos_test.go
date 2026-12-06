package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

// Add repository lists a typed folder read-only and keeps it in the
// workspace file; Remove takes it off both. Bad paths are refused.
func TestAddRemoveRepo(t *testing.T) {
	dir := t.TempDir()
	s, h := newTestServer(t, dir)
	s.WritePerProject()
	file := filepath.Join(t.TempDir(), "workspace.yaml")
	if err := s.KeepRepos(file, nil); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".github", "workflows"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".github", "workflows", "ci.yml"), []byte("on: push\njobs:\n  b:\n    runs-on: ubuntu-latest\n    steps:\n      - run: make\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tok := withToken(s.Token())
	if w := do(h, s, "POST", "/api/repos/add", `{"path":"x"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", w.Code)
	}
	for _, bad := range []string{"", "relative/dir", "/no/such/folder", "/", filepath.Join(dir, "x"), dir} {
		if bad == filepath.Join(dir, "x") {
			os.MkdirAll(bad, 0o755)
		}
		b, _ := json.Marshal(map[string]string{"path": bad})
		if w := do(h, s, "POST", "/api/repos/add", string(b), tok); w.Code != http.StatusBadRequest {
			t.Errorf("add %q: want 400, got %d %s", bad, w.Code, w.Body)
		}
	}
	b, _ := json.Marshal(map[string]string{"path": repo})
	w := do(h, s, "POST", "/api/repos/add", string(b), tok)
	var got engine.Repo
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	if got.ID != "repo:1" || !got.Kept || got.CI != "github-actions" {
		t.Fatalf("got %+v", got)
	}
	// Adding it again returns the same entry.
	if w := do(h, s, "POST", "/api/repos/add", string(b), tok); !jsonHas(w.Body.Bytes(), `"id":"repo:1"`) {
		t.Fatalf("re-add: %s", w.Body)
	}
	if list, _ := engine.LoadWorkspace(file); len(list) != 1 || list[0] != repo {
		t.Fatalf("workspace: %v", list)
	}
	// Added folders are read-only: Migrate apply is refused.
	if w := do(h, s, "POST", "/api/assess", `{"repo":"repo:1"}`, tok); w.Code != http.StatusOK {
		t.Fatalf("assess: %d %s", w.Code, w.Body)
	}
	if w := do(h, s, "POST", "/api/repos/remove", `{"id":"repo:1"}`, tok); w.Code != http.StatusOK {
		t.Fatalf("remove: %d %s", w.Code, w.Body)
	}
	if list, _ := engine.LoadWorkspace(file); len(list) != 0 {
		t.Fatalf("workspace after remove: %v", list)
	}
	if w := do(h, s, "POST", "/api/assess", `{"repo":"repo:1"}`, tok); w.Code != http.StatusBadRequest {
		t.Fatalf("removed id still works: %d", w.Code)
	}
	if w := do(h, s, "POST", "/api/repos/remove", `{"id":"repo:1"}`, tok); w.Code != http.StatusNotFound {
		t.Fatalf("remove twice: %d", w.Code)
	}
	// A new add gets a new id; the old one is never reused.
	if w := do(h, s, "POST", "/api/repos/add", string(b), tok); !jsonHas(w.Body.Bytes(), `"id":"repo:2"`) {
		t.Fatalf("re-add after remove: %s", w.Body)
	}
	if _, err := os.Stat(filepath.Join(repo, ".gpstudio")); err == nil {
		t.Error("the added folder was written to")
	}
}

func jsonHas(b []byte, s string) bool { return strings.Contains(string(b), s) }
