package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDetect(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Orders Service")
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755)
	os.WriteFile(filepath.Join(dir, "pom.xml"), []byte("<project/>"), 0o644)
	os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch"), 0o644)
	os.WriteFile(filepath.Join(dir, ".github", "workflows", "build.yml"), []byte("on: push"), 0o644)
	os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[core]\n\tbare = false\n[remote \"origin\"]\n\turl = git@github.com:example-org/orders-service.git\n"), 0o644)

	d, err := Detect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if d.Language != "java-maven" || d.CI != "github-actions" || d.Repository != "example-org/orders-service" || !d.HasDockerfile {
		t.Fatalf("unexpected detection: %+v", d)
	}
	if len(d.ExistingPipelines) != 1 || d.ExistingPipelines[0] != ".github/workflows/build.yml" {
		t.Fatalf("pipelines: %v", d.ExistingPipelines)
	}
	if got := lookup(d.Suggested, "project.name"); got != "orders-service" {
		t.Fatalf("suggested name %v", got)
	}
	if got := lookup(d.Suggested, "container.generate_dockerfile"); got != false {
		t.Fatalf("existing Dockerfile should not be replaced by default, got %v", got)
	}
}

func TestConfigFileRoundTrip(t *testing.T) {
	raw, _ := ParseConfig([]byte("project: {name: demo-app}\nci: {system: github-actions, repository: example-org/demo-app}\nlanguage: {id: node, node_version: 22}\ncloud: {provider: aws, region: ap-south-1}\n"))
	c, err := LoadCatalog(os.DirFS("../templates"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := c.Resolve(raw)
	if err != nil {
		t.Fatal(err)
	}
	f, err := ConfigFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParseConfig(f.Content)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Resolve(again); err != nil {
		t.Fatalf("written config does not load again: %v\n%s", err, f.Content)
	}
	if lookup(again, "language.node_version").(interface{ String() string }).String() != "22" {
		t.Fatalf("number not preserved:\n%s", f.Content)
	}
}

func TestDetectGitLab(t *testing.T) {
	for url, want := range map[string][2]string{
		"git@gitlab.com:example-group/sub/orders.git":                   {"example-group/sub/orders", ""},
		"https://gitlab.example.com/platform/orders-service.git":        {"platform/orders-service", "https://gitlab.example.com"},
		"ssh://git@gitlab.example.com:2222/platform/orders-service.git": {"platform/orders-service", "https://gitlab.example.com"},
	} {
		dir := filepath.Join(t.TempDir(), "orders")
		os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
		os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}"), 0o644)
		os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[remote \"origin\"]\n\turl = "+url+"\n"), 0o644)
		d, err := Detect(dir)
		if err != nil {
			t.Fatal(err)
		}
		if d.CI != "gitlab-ci" || d.Repository != want[0] {
			t.Errorf("%s: detected %s %s", url, d.CI, d.Repository)
		}
		if got, _ := lookup(d.Suggested, "ci.gitlab_url").(string); got != want[1] {
			t.Errorf("%s: gitlab_url %q, want %q", url, got, want[1])
		}
		if got := lookup(d.Suggested, "ci.system"); got != "gitlab-ci" {
			t.Errorf("%s: suggested ci.system %v", url, got)
		}
	}
}

func TestDetectAzureDevOps(t *testing.T) {
	for url, want := range map[string]string{
		"https://dev.azure.com/example-org/Payments/_git/orders":                 "example-org/Payments",
		"https://example-org@dev.azure.com/example-org/My%20Project/_git/orders": "example-org/My Project",
		"git@ssh.dev.azure.com:v3/example-org/Payments/orders":                   "example-org/Payments",
		"https://example-org.visualstudio.com/DefaultCollection/Payments/_git/x": "example-org/Payments",
		"https://example-org.visualstudio.com/Payments/_git/orders":              "example-org/Payments",
	} {
		dir := filepath.Join(t.TempDir(), "orders")
		os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
		os.WriteFile(filepath.Join(dir, "pom.xml"), []byte("<project/>"), 0o644)
		os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[remote \"origin\"]\n\turl = "+url+"\n"), 0o644)
		d, err := Detect(dir)
		if err != nil {
			t.Fatal(err)
		}
		if d.CI != "azure-devops" || d.Repository != want {
			t.Errorf("%s: detected %s %q, want %q", url, d.CI, d.Repository, want)
		}
		if got := lookup(d.Suggested, "ci.system"); got != "azure-devops" {
			t.Errorf("%s: suggested ci.system %v", url, got)
		}
	}
}

func TestDetectJenkins(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "orders")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "pom.xml"), []byte("<project/>"), 0o644)
	os.WriteFile(filepath.Join(dir, "Jenkinsfile"), []byte("pipeline {}\n"), 0o644)
	d, err := Detect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if d.CI != "jenkins" || lookup(d.Suggested, "ci.system") != "jenkins" || !slices.Contains(d.ExistingPipelines, "Jenkinsfile") {
		t.Errorf("detected %s, suggested %v, pipelines %v", d.CI, lookup(d.Suggested, "ci.system"), d.ExistingPipelines)
	}
}
