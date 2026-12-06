package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type modResp struct {
	ID       string `json:"id"`
	Writable bool   `json:"writable"`
	Score    int    `json:"score"`
	Written  []string
	Files    []struct {
		Path   string `json:"path"`
		Diff   string `json:"diff"`
		Create bool   `json:"create"`
	} `json:"files"`
}

func TestModernizePreviewAndApply(t *testing.T) {
	dir := copyFixture(t, "typical-team")
	s, h := newTestServer(t, dir)
	tok := withToken(s.Token())

	if w := do(h, s, "POST", "/api/modernize", `{"repo":"dir"}`); w.Code != 403 && w.Code != 401 {
		t.Fatalf("no token: %d", w.Code)
	}
	before := snapshot(t, dir)
	w := do(h, s, "POST", "/api/modernize", `{"repo":"dir"}`, tok)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var prev modResp
	if err := json.Unmarshal(w.Body.Bytes(), &prev); err != nil {
		t.Fatal(err)
	}
	if prev.ID == "" || !prev.Writable || len(prev.Files) == 0 || !strings.Contains(prev.Files[0].Diff, "+") {
		t.Fatalf("unexpected preview: %+v", prev)
	}
	if after := snapshot(t, dir); len(after) != len(before) {
		t.Fatal("preview wrote files")
	}
	for k, v := range before {
		if snapshot(t, dir)[k] != v {
			t.Fatalf("preview changed %s", k)
		}
	}

	// Not approved, wrong id: refused, nothing written.
	if w := do(h, s, "POST", "/api/modernize/apply", `{"repo":"dir","id":"`+prev.ID+`"}`, tok); w.Code != 400 {
		t.Errorf("unapproved: %d", w.Code)
	}
	if w := do(h, s, "POST", "/api/modernize/apply", `{"repo":"dir","id":"stale","approved":true}`, tok); w.Code != 409 {
		t.Errorf("stale id: %d", w.Code)
	}

	// A file edited after the preview changes the id.
	edit := prev.Files[0]
	for _, f := range prev.Files {
		if !f.Create {
			edit = f
			break
		}
	}
	p := filepath.Join(dir, edit.Path)
	orig, _ := os.ReadFile(p)
	os.WriteFile(p, append(append([]byte{}, orig...), []byte("\n# edited\n")...), 0o644)
	if w := do(h, s, "POST", "/api/modernize/apply", `{"repo":"dir","id":"`+prev.ID+`","approved":true}`, tok); w.Code != 409 {
		t.Errorf("edited after preview: %d", w.Code)
	}
	os.WriteFile(p, orig, 0o644)

	w = do(h, s, "POST", "/api/modernize/apply", `{"repo":"dir","id":"`+prev.ID+`","approved":true}`, tok)
	if w.Code != 200 {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	var app modResp
	json.Unmarshal(w.Body.Bytes(), &app)
	if len(app.Written) != len(prev.Files) {
		t.Fatalf("written %v, previewed %d files", app.Written, len(prev.Files))
	}
	if b, _ := os.ReadFile(p); string(b) == string(orig) {
		t.Fatal("file not changed")
	}

	// The score went up and a second apply has nothing to do.
	w = do(h, s, "POST", "/api/modernize", `{"repo":"dir"}`, tok)
	var again modResp
	json.Unmarshal(w.Body.Bytes(), &again)
	if again.Score <= prev.Score {
		t.Errorf("score %d -> %d", prev.Score, again.Score)
	}
	if w := do(h, s, "POST", "/api/modernize/apply", `{"repo":"dir","id":"`+again.ID+`","approved":true}`, tok); len(again.Files) == 0 && w.Code != 400 {
		t.Errorf("empty apply: %d", w.Code)
	}
}

func TestModernizeReadOnlyFolders(t *testing.T) {
	out := copyFixture(t, "typical-team")
	ro := copyFixture(t, "k8s-kubeconfig")
	s, h := newTestServer(t, out)
	if err := s.AllowAssess([]string{ro}); err != nil {
		t.Fatal(err)
	}
	tok := withToken(s.Token())
	before := snapshot(t, ro)
	w := do(h, s, "POST", "/api/modernize", `{"repo":"repo:1"}`, tok)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var prev modResp
	json.Unmarshal(w.Body.Bytes(), &prev)
	if prev.Writable || len(prev.Files) == 0 {
		t.Fatalf("read-only folder preview: %+v", prev)
	}
	w = do(h, s, "POST", "/api/modernize/apply", `{"repo":"repo:1","id":"`+prev.ID+`","approved":true}`, tok)
	if w.Code != 403 {
		t.Fatalf("read-only apply: %d %s", w.Code, w.Body)
	}
	after := snapshot(t, ro)
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("read-only folder changed: %s", k)
		}
	}
	for _, id := range []string{"", "/etc", "../x", "repo:9"} {
		if w := do(h, s, "POST", "/api/modernize", `{"repo":"`+id+`"}`, tok); w.Code != 400 {
			t.Errorf("%q: %d", id, w.Code)
		}
	}
}

func TestAssessProfileAndExceptions(t *testing.T) {
	s, h := newTestServer(t, copyFixture(t, "typical-team"))
	tok := withToken(s.Token())
	body, _ := json.Marshal(map[string]string{
		"repo":       "dir",
		"profile":    "name: client-x\ncontrols:\n  GP-CS-01: {disabled: true, reason: scanned by the platform}\n",
		"exceptions": "exceptions:\n  - {control: GP-MT-01, reason: Renovate runs centrally, owner: platform, expires: \"2099-01-31\"}\n",
	})
	w := do(h, s, "POST", "/api/assess", string(body), tok)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var rep struct {
		Profile  string `json:"profile"`
		Findings []struct {
			Control struct {
				ID string `json:"id"`
			} `json:"control"`
			Result string `json:"result"`
		} `json:"findings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Profile != "client-x" {
		t.Errorf("profile %q", rep.Profile)
	}
	for _, f := range rep.Findings {
		if f.Control.ID == "GP-CS-01" {
			t.Error("GP-CS-01 disabled by the profile but reported")
		}
		if f.Control.ID == "GP-MT-01" && f.Result != "accepted" {
			t.Errorf("GP-MT-01 %s, want accepted", f.Result)
		}
	}
	for _, bad := range []string{`{"repo":"dir","profile":"controls: [1"}`, `{"repo":"dir","exceptions":"exceptions:\n  - {control: GP-MT-01}\n"}`} {
		if w := do(h, s, "POST", "/api/assess", bad, tok); w.Code != 400 {
			t.Errorf("bad YAML accepted: %d %s", w.Code, bad)
		}
	}
}
