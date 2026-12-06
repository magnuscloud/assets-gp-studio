package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type migResp struct {
	ID       string   `json:"id"`
	To       string   `json:"to"`
	Writable bool     `json:"writable"`
	Written  []string `json:"written"`
	Keep     []string `json:"keep"`
	Jobs     []struct {
		Job, Status string
	} `json:"jobs"`
	Files []struct {
		Path, Status string
	} `json:"files"`
}

func TestMigratePreviewAndApply(t *testing.T) {
	dir := copyFixture(t, "jenkins-team")
	s, h := newTestServer(t, dir)
	tok := withToken(s.Token())
	if w := do(h, s, "POST", "/api/migrate", `{"repo":"dir","to":"gitlab-ci"}`); w.Code != 403 && w.Code != 401 {
		t.Fatalf("no token: %d", w.Code)
	}
	before := snapshot(t, dir)
	w := do(h, s, "POST", "/api/migrate", `{"repo":"dir","to":"gitlab-ci"}`, tok)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var prev migResp
	if err := json.Unmarshal(w.Body.Bytes(), &prev); err != nil {
		t.Fatal(err)
	}
	if prev.ID == "" || !prev.Writable || prev.To != "gitlab-ci" || len(prev.Jobs) == 0 || len(prev.Files) == 0 || len(prev.Keep) != 1 {
		t.Fatalf("preview %+v", prev)
	}
	after := snapshot(t, dir)
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("preview changed %s", k)
		}
	}
	if len(after) != len(before) {
		t.Fatal("preview wrote files")
	}
	for body, code := range map[string]int{
		`{"repo":"dir","to":"gitlab-ci","id":"` + prev.ID + `"}`:                  400,
		`{"repo":"dir","to":"gitlab-ci","id":"stale","approved":true}`:            409,
		`{"repo":"dir","to":"jenkins","id":"` + prev.ID + `","approved":true}`:    422,
		`{"repo":"dir","to":"circleci"}`:                                          422,
		`{"repo":"/etc","to":"gitlab-ci","id":"` + prev.ID + `","approved":true}`: 400,
	} {
		path := "/api/migrate/apply"
		if w := do(h, s, "POST", path, body, tok); w.Code != code {
			t.Errorf("%s: %d, want %d (%s)", body, w.Code, code, w.Body)
		}
	}
	w = do(h, s, "POST", "/api/migrate/apply", `{"repo":"dir","to":"gitlab-ci","id":"`+prev.ID+`","approved":true}`, tok)
	if w.Code != 200 {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	var app migResp
	json.Unmarshal(w.Body.Bytes(), &app)
	if len(app.Written) == 0 {
		t.Fatal("nothing written")
	}
	for _, p := range []string{".gitlab-ci.yml", ".gpstudio/MIGRATION.md", "Jenkinsfile"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestMigrateReadOnlyFolder(t *testing.T) {
	out := copyFixture(t, "typical-team")
	ro := copyFixture(t, "gitlab-team")
	s, h := newTestServer(t, out)
	if err := s.AllowAssess([]string{ro}); err != nil {
		t.Fatal(err)
	}
	tok := withToken(s.Token())
	before := snapshot(t, ro)
	w := do(h, s, "POST", "/api/migrate", `{"repo":"repo:1","to":"github-actions"}`, tok)
	var prev migResp
	json.Unmarshal(w.Body.Bytes(), &prev)
	if w.Code != 200 || prev.Writable {
		t.Fatalf("%d %+v", w.Code, prev)
	}
	if w := do(h, s, "POST", "/api/migrate/apply", `{"repo":"repo:1","to":"github-actions","id":"`+prev.ID+`","approved":true}`, tok); w.Code != 403 {
		t.Fatalf("read-only apply: %d", w.Code)
	}
	after := snapshot(t, ro)
	if len(after) != len(before) {
		t.Fatal("read-only folder changed")
	}
}
