package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixture = "../testdata/assess/typical-team/repo"

func TestAssessText(t *testing.T) {
	out, err := run(t, "", "assess", "-d", fixture)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"Level 0 Below baseline", "FAIL       critical GP-CR-01", "golden path: OIDC role per job", "nothing was run or sent anywhere"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "PASS ") {
		t.Error("passing controls listed without --all")
	}
}

func TestAssessJSONAndGates(t *testing.T) {
	file := filepath.Join(t.TempDir(), "r.json")
	out, err := run(t, "", "assess", "-d", fixture, "--format", "json", "--out", file, "--fail-under", "90")
	if !errors.Is(err, errAssessment) {
		t.Fatalf("want assessment failure, got %v\n%s", err, out)
	}
	b, _ := os.ReadFile(file)
	var r struct {
		Schema   string
		Score    int
		Findings []struct {
			ID     string `json:"id"`
			Result string `json:"result"`
			Fix    struct{ Kind string }
		}
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	if r.Schema != "gpstudio.assess/v1" || len(r.Findings) < 30 || r.Findings[0].Fix.Kind == "" {
		t.Errorf("unexpected report: %+v", r)
	}
	if _, err := run(t, "", "assess", "-d", fixture, "--strict"); !errors.Is(err, errAssessment) {
		t.Errorf("--strict with a failing critical control: %v", err)
	}
	if _, err := run(t, "", "assess", "-d", "../testdata/cases/gha-java-ecs/golden/files", "--strict", "--fail-under", "100"); err != nil {
		t.Errorf("generated pipeline should pass --strict --fail-under 100: %v", err)
	}
}
