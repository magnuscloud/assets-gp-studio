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
	cfgPath := filepath.Join(t.TempDir(), "gpstudio.yaml")
	os.WriteFile(cfgPath, []byte(cfg), 0o644)
	out, err := run(t, "", "init", "-c", cfgPath, "-d", dir, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"architecture: demo-app", "+ .github/workflows/gpstudio-ci.yml", "Dry run: nothing was written."} {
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
	os.WriteFile(filepath.Join(dir, "gpstudio.yaml"), []byte(cfg), 0o644)
	out, err := run(t, "n\n", "init", "-d", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Nothing was written") {
		t.Fatalf("unexpected output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".gpstudio")); !os.IsNotExist(err) {
		t.Fatal("files were written after declining")
	}
}

func TestApplyThenUpToDate(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "gpstudio.yaml"), []byte(cfg), 0o644)
	if _, err := run(t, "", "init", "-d", dir, "--yes"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".github", "workflows", "gpstudio-ci.yml")); err != nil {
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

// Without --dir, files go to ./output/<project name> (created on demand),
// never the current folder.
func TestDefaultOutputDir(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	cfgPath := filepath.Join(t.TempDir(), "gpstudio.yaml")
	os.WriteFile(cfgPath, []byte(cfg), 0o644)
	out, err := run(t, "", "init", "-c", cfgPath, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Output folder: "+filepath.Join("output", "demo-app")) {
		t.Errorf("output folder not shown:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(cwd, "output")); !os.IsNotExist(err) {
		t.Fatal("dry run created the output folder")
	}
	if _, err := run(t, "", "init", "-c", cfgPath, "--yes"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "output", "demo-app", ".github", "workflows", "gpstudio-ci.yml")); err != nil {
		t.Fatal(err)
	}
	// The settings are saved too, so the UI lists the project and can edit it.
	if _, err := os.Stat(filepath.Join(cwd, "output", "demo-app", "gpstudio.yaml")); err != nil {
		t.Fatal("settings file not written:", err)
	}
	for _, p := range []string{".github", filepath.Join("output", ".github")} {
		if _, err := os.Stat(filepath.Join(cwd, p)); !os.IsNotExist(err) {
			t.Fatalf("files written outside the project folder: %s", p)
		}
	}
}

func TestConfigRequiredWithoutDir(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := run(t, "", "init", "--dry-run"); err == nil || !strings.Contains(err.Error(), "--config") {
		t.Fatalf("want an error asking for --config, got %v", err)
	}
}

func TestInitFromSample(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	if _, err := run(t, "", "init", "--sample", "node-web-aws", "--yes"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "output", "storefront-web", "gpstudio.yaml")); err != nil {
		t.Fatal("sample project not written:", err)
	}
	if _, err := run(t, "", "init", "--sample", "no-such-sample", "--dry-run"); err == nil || !strings.Contains(err.Error(), "java-service-aws") {
		t.Fatalf("want an error listing the samples, got %v", err)
	}
	if _, err := run(t, "", "init", "--sample", "node-web-aws", "-c", "x.yaml", "--dry-run"); err == nil {
		t.Fatal("--sample with --config: want an error")
	}
}
