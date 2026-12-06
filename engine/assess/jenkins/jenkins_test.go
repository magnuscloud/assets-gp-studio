package jenkins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	_ "github.com/magnuscloud/assets-gp-studio/engine/assess/jenkins"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

const jenkinsfile = `/* block comment with sh 'not a step' */
pipeline {
  agent none
  options { disableConcurrentBuilds() }
  stages {
    stage('CI') {
      agent { docker { image 'docker.io/library/node:22@sha256:abc' } }
      stages {
        stage('Scan') {
          steps {
            sh(label: 'Secrets', script: '''#!/bin/bash
              gitleaks git --exit-code 1 \\
                .
            ''')
            script {
              def out = sh(script: 'semgrep scan --error .', returnStdout: true).trim()
              env.X = out
            }
          }
        }
        stage('Push') {
          when { allOf { branch 'main'; not { changeRequest() } } }
          steps { sh 'docker push example/app@sha256:abc' }
        }
      }
    }
    stage('Approve') {
      steps { input message: 'Go?', submitter: 'release-managers' }
    }
    stage('Deploy to PROD') {
      when { branch 'main' }
      steps {
        lock('prod') {
          withCredentials([string(credentialsId: 'oidc', variable: 'TOKEN')]) {
            sh './deploy.sh'
          }
        }
      }
    }
  }
}
`

func TestReadJenkins(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".jenkins"), 0o755)
	if err := os.WriteFile(filepath.Join(dir, ".jenkins", "ci.Jenkinsfile"), []byte(jenkinsfile), 0o644); err != nil {
		t.Fatal(err)
	}
	repo, _ := assess.OpenRepository(dir)
	ts, _ := assess.LoadTools(templates.FS)
	o, err := assess.Observe(repo, ts, "jenkins")
	if err != nil {
		t.Fatal(err)
	}
	p := o.Pipelines[0]
	if !p.Concurrency {
		t.Error("disableConcurrentBuilds not read")
	}
	var ids []string
	jobs := map[string]*assess.Job{}
	for _, j := range p.Jobs {
		ids = append(ids, j.ID)
		jobs[j.ID] = j
	}
	if strings.Join(ids, ",") != "Scan,Push,Approve,Deploy to PROD" {
		t.Fatalf("jobs %v", ids)
	}
	scan := jobs["Scan"]
	if len(scan.Steps) != 2 || !scan.Steps[0].HasRole("secrets") || !scan.Steps[1].HasRole("sast") || len(scan.Images) != 1 || scan.NoPR {
		t.Errorf("scan: %+v", scan.Steps)
	}
	if scan.Steps[0].Tools[0].Gate != "yes" {
		t.Errorf("gitleaks gate %q (continuation lost?)", scan.Steps[0].Tools[0].Gate)
	}
	if push := jobs["Push"]; !push.NoPR || strings.Join(push.Needs, ",") != "Scan" {
		t.Errorf("push: nopr %v needs %v", push.NoPR, push.Needs)
	}
	d := jobs["Deploy to PROD"]
	if d.Environment != "prod" || d.Approval != "input, approved by release-managers" || !d.Concurrency || !d.NoPR {
		t.Errorf("deploy: %+v", d)
	}
	if len(o.Opaque) != 0 {
		t.Errorf("opaque %v", o.Opaque)
	}
}
