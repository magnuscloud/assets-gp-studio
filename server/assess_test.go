package server

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// copyFixture copies an Assess fixture repository into a temp folder.
func copyFixture(t *testing.T, name string) string {
	t.Helper()
	src := filepath.Join("..", "testdata", "assess", name, "repo")
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// snapshot lists every file under dir with its size and modification time.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			fi, _ := d.Info()
			out[p] = fi.ModTime().String() + "/" + itoa(int(fi.Size()))
		}
		return nil
	})
	return out
}

func TestAssessNeedsToken(t *testing.T) {
	s, h := newTestServer(t, copyFixture(t, "typical-team"))
	if w := do(h, s, "POST", "/api/assess", `{"repo":"dir"}`); w.Code != 403 && w.Code != 401 {
		t.Fatalf("no token: %d", w.Code)
	}
	if w := do(h, s, "GET", "/api/assess/repos", ""); w.Code != 403 && w.Code != 401 {
		t.Fatalf("no token: %d", w.Code)
	}
}

func TestAssessDirReadsAndWritesNothing(t *testing.T) {
	dir := copyFixture(t, "typical-team")
	before := snapshot(t, dir)
	s, h := newTestServer(t, dir)
	w := do(h, s, "POST", "/api/assess", `{"repo":"dir"}`, withToken(s.Token()))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var rep struct {
		Schema         string         `json:"schema"`
		Repo           string         `json:"repo"`
		Recommendation string         `json:"recommendation"`
		Suggested      map[string]any `json:"suggested_settings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Schema != "gpstudio.assess/v1" || rep.Repo != filepath.Base(dir) || rep.Recommendation == "" || rep.Suggested == nil {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if strings.Contains(w.Body.String(), dir) {
		t.Fatal("report leaks the absolute path")
	}
	after := snapshot(t, dir)
	if len(before) != len(after) {
		t.Fatalf("files changed: %d -> %d", len(before), len(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("%s changed", k)
		}
	}
}

func TestAssessRefusesUnknownIDs(t *testing.T) {
	s, h := newTestServer(t, copyFixture(t, "typical-team"))
	for _, id := range []string{"", "repo:1", "/etc", "../x", "project:demo", "dir/.."} {
		w := do(h, s, "POST", "/api/assess", `{"repo":"`+id+`"}`, withToken(s.Token()))
		if w.Code != 400 {
			t.Errorf("%q: %d %s", id, w.Code, w.Body)
		}
	}
	s.WritePerProject()
	for _, id := range []string{"dir", "project:../../etc", "project:"} {
		w := do(h, s, "POST", "/api/assess", `{"repo":"`+id+`"}`, withToken(s.Token()))
		if w.Code == 200 {
			t.Errorf("per-project %q accepted", id)
		}
	}
	if w := do(h, s, "POST", "/api/assess", `{"repo":"dir","format":"pdf"}`, withToken(s.Token())); w.Code != 400 {
		t.Errorf("bad format: %d", w.Code)
	}
}

func TestAssessExports(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	if err := s.AllowAssess([]string{copyFixture(t, "typical-team")}); err != nil {
		t.Fatal(err)
	}
	w := do(h, s, "GET", "/api/assess/repos", "", withToken(s.Token()))
	var list assessReposResponse
	json.Unmarshal(w.Body.Bytes(), &list)
	if w.Code != 200 || len(list.Repos) != 2 || list.Repos[0].ID != "repo:1" || list.Repos[1].ID != "dir" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for format, want := range map[string]string{"md": "# ", "html": "<html", "sarif": `"2.1.0"`, "text": "Score"} {
		w := do(h, s, "POST", "/api/assess", `{"repo":"repo:1","format":"`+format+`"}`, withToken(s.Token()))
		var ex assessExport
		json.Unmarshal(w.Body.Bytes(), &ex)
		if w.Code != 200 || ex.Format != format || !strings.HasSuffix(ex.Filename, exportExt[format]) || !strings.Contains(ex.Content, want) {
			t.Errorf("%s: %d %.200s", format, w.Code, w.Body)
		}
	}
	if err := s.AllowAssess([]string{filepath.Join(t.TempDir(), "missing")}); err == nil {
		t.Error("missing folder accepted")
	}
}

func TestCatalogue(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	w := do(h, s, "GET", "/api/catalogue", "", withToken(s.Token()))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "GP-PI-01") {
		t.Fatalf("%d %.200s", w.Code, w.Body)
	}
}
