package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/magnuscloud/assets-gp-studio/engine"
)

// Projects saved before the rename to GP Studio keep opening, and the files
// left under the old name are reported, never moved or deleted.
func TestLegacyProjectsStillOpen(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("old-settings/secureflow.yaml", "project:\n  name: old-settings\n")
	write("old-lock/.secureflow/lock", `{"modules":{"ci":"github-actions@0.2.0","language":"node@0.1.0"}}`)
	write("old-lock/.secureflow/trivyignore.yaml", "vulnerabilities: []\n")
	write("old-lock/.github/workflows/secureflow-ci.yml", "name: SecureFlow CI\n")
	write("secureflow-defaults.yaml", "cloud:\n  region: eu-west-1\n")

	list, err := engine.ListProjects(root)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, p := range list {
		got[p.Name] = p.NoSettings
	}
	if noSettings, ok := got["old-settings"]; !ok || noSettings {
		t.Errorf("old settings file not listed as saved settings: %+v", list)
	}
	if noSettings, ok := got["old-lock"]; !ok || !noSettings {
		t.Errorf("old lock file not listed for recovery: %+v", list)
	}

	cfg, err := engine.LoadSettings(filepath.Join(root, "old-settings"))
	if err != nil || cfg["project"].(map[string]any)["name"] != "old-settings" {
		t.Fatalf("LoadSettings from secureflow.yaml: %v %v", cfg, err)
	}
	rec, err := engine.RecoverSettings(filepath.Join(root, "old-lock"))
	if err != nil || rec["language"].(map[string]any)["id"] != "node" {
		t.Fatalf("RecoverSettings from .secureflow/lock: %v %v", rec, err)
	}
	d, err := engine.LoadDefaults(root)
	if err != nil || d["cloud"].(map[string]any)["region"] != "eu-west-1" {
		t.Fatalf("LoadDefaults from secureflow-defaults.yaml: %v %v", d, err)
	}

	notes := strings.Join(engine.LegacyNotes(filepath.Join(root, "old-lock")), "\n")
	for _, want := range []string{".secureflow/trivyignore.yaml", ".gpstudio/trivyignore.yaml", "secureflow-ci.yml", "SECUREFLOW_*", "GPSTUDIO_*"} {
		if !strings.Contains(notes, want) {
			t.Errorf("legacy notes should mention %s:\n%s", want, notes)
		}
	}
	if n := engine.LegacyNotes(filepath.Join(root, "new")); len(n) != 0 {
		t.Errorf("a folder without old files has no notes: %v", n)
	}
	if err := engine.ClearDefaults(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "secureflow-defaults.yaml")); !os.IsNotExist(err) {
		t.Error("clearing starting settings should also remove the old-name file")
	}
}
