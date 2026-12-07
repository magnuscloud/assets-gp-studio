package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
)

func TestHistory(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	s.WritePerProject()
	s.UseDemos(t.TempDir())
	s.UseHistory(filepath.Join(t.TempDir(), "history.json"))
	tok := withToken(s.Token())
	post := func(path, body string) map[string]any {
		t.Helper()
		w := do(h, s, "POST", path, body, tok)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	list := func(module string) []HistoryEntry {
		t.Helper()
		var out []HistoryEntry
		w := do(h, s, "GET", "/api/history?module="+module, "", tok)
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("history: %d %s", w.Code, w.Body)
		}
		return out
	}

	// Two Assess runs with the same result are one entry.
	post("/api/assess", `{"repo":"demo:github-actions-node"}`)
	post("/api/assess", `{"repo":"demo:github-actions-node"}`)
	a := list("assess")
	if len(a) != 1 || a[0].Repeats != 1 || a[0].First == nil || a[0].Name != "Node.js service on GitHub Actions" || a[0].Failing == 0 || len(a[0].CI) == 0 {
		t.Fatalf("assess history: %+v", a)
	}

	// Modernize records the fixes, files and both scores.
	cs := post("/api/modernize", `{"repo":"demo:github-actions-node"}`)
	post("/api/modernize/apply", fmt.Sprintf(`{"repo":"demo:github-actions-node","id":%q,"approved":true}`, cs["id"]))
	m := list("modernize")
	if len(m) != 1 || m[0].ScoreBefore == nil || m[0].ScoreAfter <= *m[0].ScoreBefore || len(m[0].Fixes) == 0 || len(m[0].Files) == 0 {
		t.Fatalf("modernize history: %+v", m)
	}

	// Migrate records from and to.
	pl := post("/api/migrate", `{"repo":"demo:jenkins-java","to":"github-actions"}`)
	post("/api/migrate/apply", fmt.Sprintf(`{"repo":"demo:jenkins-java","to":"github-actions","id":%q,"approved":true}`, pl["id"]))
	g := list("migrate")
	if len(g) != 1 || g[0].To != "github-actions" || len(g[0].CI) == 0 || g[0].ScoreBefore == nil || len(g[0].Files) == 0 {
		t.Fatalf("migrate history: %+v", g)
	}
	if w := do(h, s, "GET", "/api/history?module=x", "", tok); w.Code != http.StatusBadRequest {
		t.Fatalf("bad module: %d", w.Code)
	}
}
