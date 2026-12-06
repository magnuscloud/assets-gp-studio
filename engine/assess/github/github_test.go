package github_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	_ "github.com/magnuscloud/assets-gp-studio/engine/assess/github"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

const workflow = `name: CI
on:
  push:
  workflow_run:
    workflows: [Build]
permissions:
  contents: read
jobs:
  build:
    runs-on: ubuntu-24.04
    environment:
      name: prod
    needs: [a, b]
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - uses: ./.github/actions/scan
        continue-on-error: true
      - run: |
          docker run --rm \
            -v "$PWD:/w" docker.io/aquasec/trivy:0.77.0 fs /w
  reuse:
    uses: ./.github/workflows/lib.yml
`

func TestReadWorkflow(t *testing.T) {
	repo := t.TempDir()
	files := map[string]string{
		".github/workflows/ci.yml":        workflow,
		".github/workflows/lib.yml":       "on: workflow_call\njobs:\n  x:\n    runs-on: y\n    steps:\n      - run: echo\n",
		".github/workflows/sub/no.yml":    "on: push\n",
		".github/actions/scan/action.yml": "runs:\n  using: composite\n  steps:\n    - run: semgrep scan --error .\n      shell: bash\n",
	}
	for p, c := range files {
		full := filepath.Join(repo, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(c), 0o644)
	}
	r, err := assess.OpenRepository(repo)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := assess.LoadTools(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	o, err := assess.Observe(r, ts, "github-actions")
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Pipelines) != 2 {
		t.Fatalf("%d pipelines, want 2 (subfolders are not workflows)", len(o.Pipelines))
	}
	var ci, lib *assess.Pipeline
	for _, p := range o.Pipelines {
		switch p.Pos.File {
		case ".github/workflows/ci.yml":
			ci = p
		case ".github/workflows/lib.yml":
			lib = p
		}
	}
	if len(ci.Upstream) != 1 || ci.Upstream[0] != "Build" || ci.Permissions.Scopes["contents"] != "read" {
		t.Errorf("pipeline: %+v", ci)
	}
	b := ci.Job("build")
	if b.Pos.Line != 9 || b.Environment != "prod" || len(b.Needs) != 2 {
		t.Errorf("job build: line %d env %q needs %v", b.Pos.Line, b.Environment, b.Needs)
	}
	if len(b.Steps) != 3 {
		t.Fatalf("%d steps, want 3 (composite action inlined)", len(b.Steps))
	}
	if s := b.Steps[0]; s.Pos.Line != 15 || s.With["fetch-depth"] != "0" {
		t.Errorf("checkout step: line %d with %v", s.Pos.Line, s.With)
	}
	if s := b.Steps[1]; s.FromAction != "./.github/actions/scan" || !s.ContinueOnError || !s.HasRole("sast") || s.Tools[0].Gate != "no" {
		t.Errorf("inlined step: %+v", s)
	}
	if s := b.Steps[2]; !s.HasRole("sca") || len(s.Images) != 1 || s.Images[0].Ref != "docker.io/aquasec/trivy:0.77.0" {
		t.Errorf("run step: tools %+v images %+v", s.Tools, s.Images)
	}
	if reuse := ci.Job("reuse"); reuse.Called != lib {
		t.Error("local reusable workflow not linked")
	}
	if len(lib.Triggers) != 2 || !lib.HasTrigger("push") {
		t.Errorf("called workflow triggers %v, want its caller's", lib.Triggers)
	}
}
