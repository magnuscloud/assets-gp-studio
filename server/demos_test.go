package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/magnuscloud/assets-gp-studio/engine"
)

// The sample existing pipelines are listed as demo:<id>, one per CI system,
// can be assessed, migrated and modernized on a working copy, and Reset puts
// the copy back as shipped.
func TestDemos(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	s.WritePerProject()
	base := t.TempDir()
	s.UseDemos(base)
	tok := withToken(s.Token())

	w := do(h, s, "GET", "/api/repos", "", tok)
	var repos []engine.Repo
	if err := json.Unmarshal(w.Body.Bytes(), &repos); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	ci := map[string]string{}
	for _, r := range repos {
		if r.Demo {
			ci[r.ID] = r.CI
			if r.Title == "" || r.About == "" || len(r.Pipelines) == 0 {
				t.Errorf("%s: %+v", r.ID, r)
			}
		}
	}
	want := map[string]string{"demo:github-actions-node": "github-actions", "demo:gitlab-ci-java": "gitlab-ci", "demo:azure-devops-java": "azure-devops", "demo:jenkins-java": "jenkins"}
	for id, c := range want {
		if ci[id] != c {
			t.Errorf("%s: CI %q, want %q (all: %v)", id, ci[id], c, ci)
		}
		if w := do(h, s, "POST", "/api/assess", `{"repo":"`+id+`"}`, tok); w.Code != http.StatusOK {
			t.Errorf("assess %s: %d %s", id, w.Code, w.Body)
		}
	}

	// Migrate writes into the working copy only.
	w = do(h, s, "POST", "/api/migrate", `{"repo":"demo:jenkins-java","to":"gitlab-ci"}`, tok)
	var prev struct {
		ID       string `json:"id"`
		Writable bool   `json:"writable"`
	}
	json.Unmarshal(w.Body.Bytes(), &prev)
	if w.Code != http.StatusOK || !prev.Writable {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	if w := do(h, s, "POST", "/api/migrate/apply", `{"repo":"demo:jenkins-java","to":"gitlab-ci","id":"`+prev.ID+`","approved":true}`, tok); w.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	copyDir := filepath.Join(base, "jenkins-java")
	if _, err := os.Stat(filepath.Join(copyDir, ".gitlab-ci.yml")); err != nil {
		t.Fatal("migrate did not write the working copy")
	}
	// Reset puts it back as shipped.
	if w := do(h, s, "POST", "/api/demos/reset", `{"id":"demo:jenkins-java"}`, tok); w.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(copyDir, ".gitlab-ci.yml")); !os.IsNotExist(err) {
		t.Error("reset kept the migrated files")
	}
	if _, err := os.Stat(filepath.Join(copyDir, "Jenkinsfile")); err != nil {
		t.Error("reset lost the Jenkinsfile")
	}
	for _, bad := range []string{"demo:..", "demo:nope", "demo:"} {
		if w := do(h, s, "POST", "/api/assess", `{"repo":"`+bad+`"}`, tok); w.Code != http.StatusBadRequest {
			t.Errorf("assess %s: %d", bad, w.Code)
		}
		if w := do(h, s, "POST", "/api/demos/reset", `{"id":"`+bad+`"}`, tok); w.Code != http.StatusNotFound {
			t.Errorf("reset %s: %d", bad, w.Code)
		}
	}
}

// Assess remembers each folder's level, score and coverage in the summaries
// file (user cache), and /api/repos returns them; nothing else is kept.
func TestAssessSummaries(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	s.WritePerProject()
	s.UseDemos(t.TempDir())
	file := filepath.Join(t.TempDir(), "sums.json")
	s.UseSummaries(file)
	tok := withToken(s.Token())
	if w := do(h, s, "POST", "/api/assess", `{"repo":"demo:jenkins-java"}`, tok); w.Code != http.StatusOK {
		t.Fatalf("assess: %d %s", w.Code, w.Body)
	}
	var repos []engine.Repo
	json.Unmarshal(do(h, s, "GET", "/api/repos", "", tok).Body.Bytes(), &repos)
	for _, r := range repos {
		if r.ID == "demo:jenkins-java" && (r.LastAssess == nil || r.LastAssess.Score == 0 || r.LastAssess.At.IsZero()) {
			t.Fatalf("no summary: %+v", r.LastAssess)
		}
		if r.ID == "demo:gitlab-ci-java" && r.LastAssess != nil {
			t.Fatal("summary for a folder never assessed")
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]map[string]any
	if err := json.Unmarshal(b, &all); err != nil || len(all) != 1 {
		t.Fatalf("file: %s", b)
	}
	for _, v := range all {
		if len(v) != 5 {
			t.Fatalf("kept more than the numbers: %v", v)
		}
	}
}

// A write (Modernize apply) or a sample Reset re-assesses the folder, so the
// module pages never show the score from before the change.
func TestSummariesFollowWrites(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	s.WritePerProject()
	s.UseDemos(t.TempDir())
	s.UseSummaries(filepath.Join(t.TempDir(), "sums.json"))
	tok := withToken(s.Token())
	const id = "demo:github-actions-node"
	score := func() int {
		var repos []engine.Repo
		json.Unmarshal(do(h, s, "GET", "/api/repos", "", tok).Body.Bytes(), &repos)
		for _, r := range repos {
			if r.ID == id && r.LastAssess != nil {
				return r.LastAssess.Score
			}
		}
		return -1
	}
	if w := do(h, s, "POST", "/api/assess", `{"repo":"`+id+`"}`, tok); w.Code != http.StatusOK {
		t.Fatalf("assess: %d %s", w.Code, w.Body)
	}
	before := score()
	w := do(h, s, "POST", "/api/modernize", `{"repo":"`+id+`"}`, tok)
	var cs struct {
		ID string `json:"id"`
	}
	json.Unmarshal(w.Body.Bytes(), &cs)
	if w := do(h, s, "POST", "/api/modernize/apply", `{"repo":"`+id+`","id":"`+cs.ID+`","approved":true}`, tok); w.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	if after := score(); after <= before {
		t.Fatalf("summary not refreshed after apply: %d -> %d", before, after)
	}
	if w := do(h, s, "POST", "/api/demos/reset", `{"id":"`+id+`"}`, tok); w.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", w.Code, w.Body)
	}
	if got := score(); got != before {
		t.Fatalf("summary after reset: %d, want %d", got, before)
	}
}
