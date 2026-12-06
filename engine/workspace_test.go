package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverRepos(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "orders-web", ".gitlab-ci.yml"), "build:\n  script: [make]\n")
	write(t, filepath.Join(root, "orders-web", "package.json"), "{}")
	if err := os.MkdirAll(filepath.Join(root, "no-pipeline", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "catalog-service", ConfigFileName), "project:\n  name: catalog-service\n")
	write(t, filepath.Join(root, "catalog-service", ".github", "workflows", "gpstudio-ci.yml"), "on: push\n")
	write(t, filepath.Join(root, "notes", "readme.txt"), "x")
	write(t, filepath.Join(root, ".deleted", "old", ".gitlab-ci.yml"), "x")
	outside := t.TempDir()
	write(t, filepath.Join(outside, "payments-api", ".github", "workflows", "build.yml"), "on: push\n")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(outside, "payments-api"), filepath.Join(root, "linked")); err != nil {
			t.Fatal(err)
		}
	}

	got, err := DiscoverRepos(root, true)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Repo{}
	for _, r := range got {
		byName[r.Name] = r
	}
	if len(got) != 2 {
		t.Fatalf("want no-pipeline and orders-web, got %+v", got)
	}
	if r := byName["orders-web"]; r.CI != "gitlab-ci" || r.Language != "node" || len(r.Pipelines) != 1 || r.Suggested == nil {
		t.Errorf("orders-web: %+v", r)
	}
	if _, ok := byName["no-pipeline"]; !ok {
		t.Error("a git repository without a pipeline is listed (it can still be assessed or started from)")
	}
	for _, name := range []string{"catalog-service", "notes", ".deleted", "linked", "../x", ""} {
		if _, err := WorkspaceRepoDir(root, name); err == nil && name != "notes" {
			t.Errorf("WorkspaceRepoDir accepts %q (project, hidden, link or outside)", name)
		}
	}
	if d, err := WorkspaceRepoDir(root, "orders-web"); err != nil || d != filepath.Join(root, "orders-web") {
		t.Errorf("WorkspaceRepoDir(orders-web) = %q, %v", d, err)
	}

	// Started on one repository: listed only while it has a pipeline and is no project.
	if one, err := DiscoverRepos(filepath.Join(root, "orders-web"), false); err != nil || len(one) != 1 {
		t.Fatalf("--dir on a repository with a pipeline: %+v %v", one, err)
	}
	if none, _ := DiscoverRepos(filepath.Join(root, "catalog-service"), false); len(none) != 0 {
		t.Errorf("--dir on a GP Studio project lists no repository: %+v", none)
	}
	if none, _ := DiscoverRepos(filepath.Join(root, "no-pipeline"), false); len(none) != 0 {
		t.Errorf("--dir on a repository without a pipeline lists nothing (Generate covers it): %+v", none)
	}
}

func TestUpdateWorkspace(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cfg", "workspace.yaml")
	a, b := t.TempDir(), t.TempDir()
	if l, err := LoadWorkspace(file); err != nil || len(l) != 0 {
		t.Fatalf("missing file is an empty workspace: %v %v", l, err)
	}
	if _, err := UpdateWorkspace(file, []string{a, b, a}, nil); err != nil {
		t.Fatal(err)
	}
	if l, _ := LoadWorkspace(file); len(l) != 2 {
		t.Fatalf("want 2 folders, got %v", l)
	}
	if _, err := UpdateWorkspace(file, nil, []string{a}); err != nil {
		t.Fatal(err)
	}
	if l, _ := LoadWorkspace(file); len(l) != 1 || l[0] != b {
		t.Fatalf("forget: got %v", l)
	}
	if _, err := UpdateWorkspace(file, []string{filepath.Join(a, "nope")}, nil); err == nil {
		t.Error("adding a folder that does not exist is refused")
	}
	if _, err := UpdateWorkspace(file, nil, []string{a}); err == nil {
		t.Error("forgetting a folder that is not listed is an error")
	}
}
