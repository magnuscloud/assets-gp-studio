package engine_test

import (
	"path/filepath"
	"testing"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	_ "github.com/magnuscloud/assets-gp-studio/engine/assess/readers"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

// TestSuggestedSettingsGenerate: the settings Assess suggests for each
// fixture repository are valid, and Generate turns them into a pipeline
// that meets the golden path.
func TestSuggestedSettingsGenerate(t *testing.T) {
	cat := catalog(t)
	ac, err := assess.LoadCatalogue(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := assess.LoadTools(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{ // fixture -> deploy target the suggestion should carry
		"typical-team":    "ecs",
		"weakened-gates":  "",
		"opaque-reusable": "",
		"k8s-kubeconfig":  "kubernetes",
		"gitlab-team":     "ecs", // staging on Kubernetes, production on ECS: ECS is checked first
		"azure-team":      "",
		"jenkins-team":    "kubernetes",
	}
	wantCI := map[string]string{"gitlab-team": "gitlab-ci", "azure-team": "azure-devops", "jenkins-team": "jenkins"}
	for name, target := range want {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("..", "testdata", "assess", name, "repo")
			r, err := assess.Assess(dir, ac, ts, assess.Options{})
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := engine.SuggestSettings(dir, r)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			if d, ok := cfg["deploy"].(map[string]any); ok {
				got, _ = d["target"].(string)
			}
			if got != target {
				t.Errorf("deploy target %q, want %q (%v)", got, target, cfg)
			}
			if ci, _ := cfg["ci"].(map[string]any); ci["system"] != wantCI[name] && wantCI[name] != "" {
				t.Errorf("ci.system %v, want %s", ci["system"], wantCI[name])
			}
			if _, err := cat.Generate(cfg); err != nil {
				t.Fatalf("suggested settings do not generate: %v\n%v", err, cfg)
			}
		})
	}
}
