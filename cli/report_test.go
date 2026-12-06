package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReportHTML(t *testing.T) {
	cs := "../testdata/cases/gha-go-ec2-asg"
	file := filepath.Join(t.TempDir(), "r.html")
	out, err := run(t, "", "report", "-d", cs+"/golden/files", "-c", cs+"/config.yaml", "-o", file)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ := os.ReadFile(file)
	page := string(b)
	for _, want := range []string{
		"<title>GP Studio pipeline report: orders-api</title>",
		"Level 3", "Every control that applies passes",
		"Bake AMI", "deploy-prod", "GPSTUDIO_ASG_NAME", "ami-bake.sh", "Smoke test (DEV)",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("report misses %q", want)
		}
	}
	for _, bad := range []string{"<script", "http://", "src=\"http"} {
		if strings.Contains(page, bad) {
			t.Errorf("report must load nothing: found %q", bad)
		}
	}
}

func TestReportNoAssess(t *testing.T) {
	cs := "../testdata/cases/gl-java-ec2-asg"
	out, err := run(t, "", "report", "-d", cs+"/golden/files", "-c", cs+"/config.yaml", "--no-assess")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "<!DOCTYPE html>") || strings.Contains(out, "Assess gaps") {
		t.Error("want the page on stdout, without the Assess section")
	}
}
