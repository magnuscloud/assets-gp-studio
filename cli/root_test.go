package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const cfg = `
project: {name: demo-app}
ci: {system: github-actions, repository: example-org/demo-app}
language: {id: node}
cloud: {provider: aws, region: ap-south-1}
`

func run(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd := newRoot(strings.NewReader(stdin), &out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestDryRunWritesNothing(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "secureflow.yaml")
	os.WriteFile(cfgPath, []byte(cfg), 0o644)
	out, err := run(t, "", "init", "-c", cfgPath, "-d", dir, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"architecture: demo-app", "+ .github/workflows/secureflow-ci.yml", "Dry run: nothing was written."} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q", want)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("dry run wrote %d entries", len(entries))
	}
}

func TestDecliningArchitectureWritesNothing(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "secureflow.yaml"), []byte(cfg), 0o644)
	out, err := run(t, "n\n", "init", "-d", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Nothing was written") {
		t.Fatalf("unexpected output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".secureflow")); !os.IsNotExist(err) {
		t.Fatal("files were written after declining")
	}
}

func TestApplyThenUpToDate(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "secureflow.yaml"), []byte(cfg), 0o644)
	if _, err := run(t, "", "init", "-d", dir, "--yes"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".github", "workflows", "secureflow-ci.yml")); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, "", "init", "-d", dir, "--yes")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Everything is up to date.") {
		t.Fatalf("second run should change nothing:\n%s", out)
	}
}

// Without --dir, files go to ./output (created on demand), never the current folder.
func TestDefaultOutputDir(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	cfgPath := filepath.Join(t.TempDir(), "secureflow.yaml")
	os.WriteFile(cfgPath, []byte(cfg), 0o644)
	if _, err := run(t, "", "init", "-c", cfgPath, "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "output")); !os.IsNotExist(err) {
		t.Fatal("dry run created the output folder")
	}
	if _, err := run(t, "", "init", "-c", cfgPath, "--yes"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "output", ".github", "workflows", "secureflow-ci.yml")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cwd, ".github")); !os.IsNotExist(err) {
		t.Fatal("files written outside the output folder")
	}
}
