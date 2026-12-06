package gitlab_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	_ "github.com/magnuscloud/assets-gp-studio/engine/assess/gitlab"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

var files = map[string]string{
	".gitlab-ci.yml": `include:
  - local: ci/common.yml
  - component: $CI_SERVER_FQDN/components/sast/sast@0123456789abcdef0123456789abcdef01234567
  - remote: https://example.com/ci.yml
workflow:
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
    - if: $CI_PIPELINE_SOURCE == "push" && $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
stages: [build, scan, deploy]
default:
  image: docker.io/library/alpine:3@sha256:aaaa
build:
  stage: build
  script:
    - !reference [.setup, script]
    - make build
scan:
  stage: scan
  variables:
    GIT_DEPTH: "0"
  script:
    - gitleaks git --exit-code 1 .
deploy:
  extends: .deploy
  stage: deploy
  environment: { name: prod }
  id_tokens:
    AWS_TOKEN:
      aud: sts.amazonaws.com
  rules:
    - if: $CI_PIPELINE_SOURCE == "push"
      when: manual
child:
  stage: deploy
  trigger:
    include: ci/child.yml
`,
	"ci/common.yml": `spec:
  inputs: {}
---
.setup:
  script:
    - echo setup
.deploy:
  resource_group: prod
  script:
    - ./deploy.sh
`,
	"ci/child.yml": `child-job:
  script:
    - echo child
`,
}

func TestReadGitLab(t *testing.T) {
	dir := t.TempDir()
	for f, c := range files {
		p := filepath.Join(dir, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	repo, _ := assess.OpenRepository(dir)
	ts, err := assess.LoadTools(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	o, err := assess.Observe(repo, ts, "gitlab-ci")
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Pipelines) != 2 {
		t.Fatalf("pipelines: %d", len(o.Pipelines))
	}
	p := o.Pipelines[0]
	if strings.Join(p.Triggers, ",") != "merge_request_event,push" {
		t.Errorf("triggers %v", p.Triggers)
	}
	if len(p.Includes) != 2 || !p.Includes[0].Pinned || p.Includes[1].Pinned {
		t.Errorf("includes %+v", p.Includes)
	}
	jobs := map[string]*assess.Job{}
	for _, j := range p.Jobs {
		jobs[j.ID] = j
	}
	b := jobs["build"]
	if b == nil || len(b.Steps) != 2 || b.Steps[0].Run != "echo setup" || b.Steps[0].Pos.File != "ci/common.yml" {
		t.Fatalf("build: %+v", b)
	}
	if len(b.Images) != 1 || !strings.HasSuffix(b.Images[0].Ref, "@sha256:aaaa") {
		t.Errorf("default image not applied: %+v", b.Images)
	}
	if s := jobs["scan"]; strings.Join(s.Needs, ",") != "build" || s.Env["GIT_DEPTH"] != "0" || s.NoPR {
		t.Errorf("scan: needs %v env %v nopr %v", s.Needs, s.Env, s.NoPR)
	}
	d := jobs["deploy"]
	if d.Environment != "prod" || !d.Concurrency || !d.NoPR || d.Permissions == nil || len(d.Steps) != 1 {
		t.Errorf("deploy: %+v", d)
	}
	if !d.Steps[0].HasRole("deploy") {
		t.Errorf("deploy step not recognised: %+v", d.Steps[0])
	}
	if c := jobs["child"]; c.Called == nil || !c.Called.CalledOnly || len(c.Called.Jobs) != 1 {
		t.Errorf("child pipeline: %+v", c)
	}
	sast := jobs["include components/sast/sast@0123456789abcdef0123456789abcdef01234567"]
	if sast == nil || !sast.Steps[0].HasRole("sast") {
		t.Errorf("component not recognised: %v", jobs)
	}
	if len(o.Unresolved) != 1 || o.Unresolved[0].Ref != "https://example.com/ci.yml" {
		t.Errorf("unresolved %+v", o.Unresolved)
	}
}
