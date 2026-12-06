package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateCLI(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("cp", "-r", "../testdata/assess/gitlab-team/repo/.", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	out, err := run(t, "", "migrate", "-d", dir, "--to", "github-actions")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"gitlab-ci -> github-actions", "mapped   build (ci/build.yml:1) -> build", "replaced  PROD_SECRET_KEY", "Nothing was written"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".gpstudio")); err == nil {
		t.Fatal("preview wrote files")
	}
	if out, err := run(t, "", "migrate", "-d", dir, "--to", "gitlab-ci"); err == nil {
		t.Errorf("same system accepted:\n%s", out)
	}
	if out, err := run(t, "", "migrate", "-d", dir, "--to", "github-actions", "--apply", "--yes"); err != nil || !strings.Contains(out, "MIGRATION.md") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".gpstudio", "MIGRATION.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitlab-ci.yml")); err != nil {
		t.Fatal("old pipeline removed")
	}
}
