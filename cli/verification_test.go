package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerificationList(t *testing.T) {
	out, err := run(t, "", "verification")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"GitHub Actions → AWS Lambda (zip package)", "CI + CD verified", "Starter samples", "Not yet run",
		"Sample existing pipelines", "migrate to github-actions"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestVerificationRecord(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "run.yaml")
	os.WriteFile(cfg, []byte("project:\n  name: e2e-app\nci:\n  system: github-actions\n  repository: example-org/e2e-app\nlanguage:\n  id: node\n  node_version: 22\ncloud:\n  provider: aws\n  region: eu-west-1\ndeploy:\n  target: ecs\n"), 0o644)
	file := filepath.Join(dir, "verification.yaml")
	args := []string{"verification", "record", "--file", file, "--config", cfg, "--id", "gha-ecs", "--level", "ci-cd", "--tested", "Node.js image to ECS", "--run", "https://example.com/runs/1", "--date", "2026-12-08"}
	if out, err := run(t, "", args...); err != nil || !strings.Contains(out, "Added gha-ecs") {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := run(t, "", args...); err != nil || !strings.Contains(out, "Replaced gha-ecs") {
		t.Fatalf("second record should replace: %v\n%s", err, out)
	}
	b, _ := os.ReadFile(file)
	s := string(b)
	if strings.Count(s, "- id: gha-ecs") != 1 || !strings.Contains(s, "node_version: 22\n") || !strings.Contains(s, "cloud: aws") || !strings.Contains(s, "fingerprint: ") {
		t.Errorf("unexpected file:\n%s", s)
	}
	bad := append(append([]string{}, args[:len(args)-2]...), "--level", "cd")
	if _, err := run(t, "", bad...); err == nil {
		t.Error("level cd: want an error")
	}
}

// A Modernize or Migrate run names its sample instead of settings.
func TestVerificationRecordSample(t *testing.T) {
	file := filepath.Join(t.TempDir(), "verification.yaml")
	args := []string{"verification", "record", "--file", file, "--id", "mig", "--module", "migrate", "--sample", "jenkins-java", "--to", "github-actions",
		"--level", "ci", "--tested", "pull-request path", "--run", "https://example.com/runs/2", "--date", "2026-12-08"}
	if out, err := run(t, "", args...); err != nil || !strings.Contains(out, "Migrate: sample jenkins-java → GitHub Actions") {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ := os.ReadFile(file)
	s := string(b)
	for _, want := range []string{"module: migrate", "sample: jenkins-java", "ci: github-actions", "fingerprint: "} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	if strings.Contains(s, "config:") || strings.Contains(s, "target:") {
		t.Errorf("a sample run has no settings or target:\n%s", s)
	}
	for name, bad := range map[string][]string{
		"own CI":    {"--to", "jenkins"},
		"ci-cd":     {"--level", "ci-cd"},
		"no sample": {"--sample", ""},
	} {
		a := append(append([]string{}, args...), bad...)
		if _, err := run(t, "", a...); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
