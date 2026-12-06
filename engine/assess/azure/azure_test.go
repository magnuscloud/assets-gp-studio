package azure_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	_ "github.com/magnuscloud/assets-gp-studio/engine/assess/azure"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

var files = map[string]string{
	".azure-pipelines/ci.yml": `trigger:
  branches:
    include: [main]
pr: none
stages:
  - stage: build
    jobs:
      - job: a
        container: docker.io/library/node:22
        steps:
          - checkout: self
            fetchDepth: 0
          - template: templates/scan.yml
      - job: b
        dependsOn: a
        condition: and(succeeded(), ne(variables['Build.Reason'], 'PullRequest'))
        steps:
          - task: AWSShellScript@1
            inputs:
              awsCredentials: ci
              scriptType: filePath
              filePath: scripts/push.sh
  - stage: deploy
    jobs:
      - deployment: prod
        environment: prod.web
        strategy:
          runOnce:
            deploy:
              steps:
                - ${{ if eq(parameters.smoke, true) }}:
                  - bash: ./smoke-test.sh
`,
	".azure-pipelines/templates/scan.yml": `parameters: []
steps:
  - bash: gitleaks git --exit-code 1 .
`,
	"scripts/push.sh": "docker push example/app\n",
}

func TestReadAzure(t *testing.T) {
	dir := t.TempDir()
	for f, c := range files {
		p := filepath.Join(dir, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	repo, _ := assess.OpenRepository(dir)
	ts, _ := assess.LoadTools(templates.FS)
	o, err := assess.Observe(repo, ts, "azure-pipelines")
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Pipelines) != 1 {
		t.Fatalf("pipelines %d (the template must not count)", len(o.Pipelines))
	}
	p := o.Pipelines[0]
	if strings.Join(p.Triggers, ",") != "push,workflow_dispatch" {
		t.Errorf("triggers %v", p.Triggers)
	}
	jobs := map[string]*assess.Job{}
	for _, j := range p.Jobs {
		jobs[j.ID] = j
	}
	a, b, d := jobs["build.a"], jobs["build.b"], jobs["deploy.prod"]
	if a == nil || b == nil || d == nil {
		t.Fatalf("jobs %v", jobs)
	}
	if len(a.Steps) != 2 || a.Steps[0].With["fetch-depth"] != "0" || !a.Steps[1].HasRole("secrets") || len(a.Images) != 1 {
		t.Errorf("a: %+v", a)
	}
	if strings.Join(b.Needs, ",") != "build.a" || !b.NoPR || !b.Steps[0].HasRole("push") || b.Steps[0].Scripts[0].Path != "scripts/push.sh" {
		t.Errorf("b: needs %v nopr %v steps %+v", b.Needs, b.NoPR, b.Steps)
	}
	if d.Environment != "prod" || strings.Join(d.Needs, ",") != "build.a,build.b" || len(d.Steps) != 1 || !d.Steps[0].HasRole("smoke") {
		t.Errorf("deploy: %+v", d)
	}
}
