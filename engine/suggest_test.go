package engine_test

import (
	"os"
	"path/filepath"
	"strings"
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

// A team Dockerfile stays only when the golden pipeline can build it from a
// fresh checkout and pass its own gates with it.
func TestDockerfileProblem(t *testing.T) {
	ac, err := assess.LoadCatalogue(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := assess.LoadTools(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, dockerfile, want string
	}{
		{"prebuilt jar", "FROM eclipse-temurin:21-jre\nUSER app\nCOPY target/app.jar /app.jar\n", "target/app.jar"},
		{"prebuilt dist", "FROM node:22\nCOPY --chown=node dist/ /app/\nUSER node\n", "dist/"},
		{"root", "FROM node:22\nCOPY . .\nRUN npm ci\nCMD [\"node\", \"server.js\"]\n", "runs as root"},
		{"root by name", "FROM node:22\nCOPY . .\nUSER root\n", "runs as root"},
		{"multi-stage", "FROM maven:3 AS build\nCOPY . .\nRUN mvn -B package\nFROM eclipse-temurin:21-jre\nCOPY --from=build /src/target/app.jar /app.jar\nUSER 10001\n", ""},
		{"built in stage", "FROM node:22\nCOPY . .\nRUN npm ci && \\\n  npm run build\nCOPY dist/ /srv/\nUSER node\n", ""},
	} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(tc.dockerfile), 0o644)
		os.WriteFile(filepath.Join(dir, "Jenkinsfile"), []byte("pipeline { agent any; stages { stage('Build') { steps { sh 'docker build .' } } } }\n"), 0o644)
		r, err := assess.Assess(dir, ac, ts, assess.Options{})
		if err != nil {
			t.Fatal(err)
		}
		got := engine.DockerfileProblem(dir, r.Observed)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: got %q, want it to mention %q", tc.name, got, tc.want)
		}
	}
}
