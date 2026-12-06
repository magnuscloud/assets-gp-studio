package assess_test

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	_ "github.com/magnuscloud/assets-gp-studio/engine/assess/readers"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

func load(t *testing.T) (*assess.Catalogue, *assess.ToolSet) {
	t.Helper()
	cat, err := assess.LoadCatalogue(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := assess.LoadTools(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	return cat, ts
}

func run(t *testing.T, dir string, opt assess.Options) *assess.Report {
	t.Helper()
	cat, ts := load(t)
	r, err := assess.Assess(dir, cat, ts, opt)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func results(r *assess.Report) map[string]*assess.Finding {
	m := map[string]*assess.Finding{}
	for _, f := range r.Findings {
		m[f.ID] = f
	}
	return m
}

// TestFixtures assesses each fake repository under testdata/assess and
// checks the level and the control results its expect.yaml lists.
func TestFixtures(t *testing.T) {
	dirs, _ := filepath.Glob("../../testdata/assess/*/expect.yaml")
	if len(dirs) < 4 {
		t.Fatalf("expected the assess fixtures, found %d", len(dirs))
	}
	for _, e := range dirs {
		dir := filepath.Dir(e)
		t.Run(filepath.Base(dir), func(t *testing.T) {
			b, err := os.ReadFile(e)
			if err != nil {
				t.Fatal(err)
			}
			var want struct {
				Level      int               `yaml:"level"`
				Opaque     *int              `yaml:"opaque"`
				Unresolved *int              `yaml:"unresolved"`
				Results    map[string]string `yaml:"results"`
			}
			if err := yaml.UnmarshalWithOptions(b, &want, yaml.DisallowUnknownField()); err != nil {
				t.Fatal(err)
			}
			r := run(t, filepath.Join(dir, "repo"), assess.Options{})
			if r.Level != want.Level {
				t.Errorf("level %d, want %d (blocked by %v)", r.Level, want.Level, r.Blocked)
			}
			if want.Opaque != nil && len(r.Opaque) != *want.Opaque {
				t.Errorf("opaque %v, want %d", r.Opaque, *want.Opaque)
			}
			if want.Unresolved != nil && len(r.Unresolved) != *want.Unresolved {
				t.Errorf("unresolved %v, want %d", r.Unresolved, *want.Unresolved)
			}
			got := results(r)
			for id, res := range want.Results {
				f := got[id]
				if f == nil {
					t.Errorf("%s: not in the report", id)
					continue
				}
				if f.Result != res {
					t.Errorf("%s: %s (%s), want %s", id, f.Result, f.Message, res)
				}
			}
		})
	}
}

// allowedGaps are the gaps each generated golden case has because of its
// own settings. Everything else GP Studio generates must meet every control,
// so the generator and the catalogue cannot drift apart.
var allowedGaps = map[string][]string{
	"gha-java-harbor-mirror":      {"GP-MT-01"},                                                 // mirror: Dependabot cannot update base images
	"gha-node-ecs-mirror":         {"GP-MT-01"},                                                 // same
	"gha-node-aws":                {"GP-QG-02"},                                                 // fail_on: critical
	"gha-node-oci-partial-mirror": {"GP-MT-01", "GP-SC-02", "GP-SC-03"},                         // sign: false
	"gha-node-warn-nosign":        {"GP-QG-01", "GP-CS-02", "GP-SC-01", "GP-SC-02", "GP-SC-03"}, // mode warn, no SAST, SBOM or signing
	"gl-node-ecs-custom":          {"GP-QG-01"},                                                 // mode warn
	"az-node-ecs-custom":          {"GP-QG-01"},                                                 // mode warn
	"jk-node-ecs-custom":          {"GP-QG-01"},                                                 // mode warn
}

// platformGaps are gaps every generated case of a CI system has: GP Studio
// writes a Dependabot configuration for GitHub only; GitLab, Azure DevOps
// and Jenkins projects need Renovate, which GP Studio does not generate yet.
var platformGaps = map[string][]string{
	"gl-": {"GP-MT-01"},
	"az-": {"GP-MT-01"},
	"jk-": {"GP-MT-01"},
}

func TestGeneratedPipelinesAssessClean(t *testing.T) {
	cases, _ := filepath.Glob("../../testdata/cases/*/golden/files")
	if len(cases) == 0 {
		t.Fatal("no golden cases")
	}
	for _, dir := range cases {
		name := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		t.Run(name, func(t *testing.T) {
			cat, ts := load(t)
			r, err := assess.Assess(dir, cat, ts, assess.Options{})
			if err != nil && strings.Contains(err.Error(), "no pipeline files") {
				// Generated for a platform that has no Assess reader yet
				// (GitLab CI and the rest of milestone C: phase 3).
				t.Skipf("no Assess reader for this case's platform yet: %v", err)
			}
			if err != nil {
				t.Fatal(err)
			}
			var gaps []string
			for _, f := range r.Findings {
				switch {
				case f.Result == assess.Pass || f.Result == assess.NA:
				case f.Result == assess.Unknown && f.Settings:
				case f.Result == assess.Equivalent:
					t.Errorf("%s: generated pipeline met with a non-default tool: %s", f.ID, f.Message)
				default:
					gaps = append(gaps, f.ID)
				}
			}
			sort.Strings(gaps)
			want := append([]string(nil), allowedGaps[name]...)
			if pg := platformGaps[name[:3]]; len(pg) > 0 && !slices.Contains(want, pg[0]) {
				want = append(want, pg...)
			}
			sort.Strings(want)
			if strings.Join(gaps, ",") != strings.Join(want, ",") {
				for _, f := range r.Findings {
					if f.Result != assess.Pass && f.Result != assess.NA {
						t.Logf("%s %s: %s %v", f.ID, f.Result, f.Message, f.Evidence)
					}
				}
				t.Errorf("gaps %v, want %v", gaps, want)
			}
			switch {
			case len(want) == 0 && r.Level != 3:
				t.Errorf("level %d, want 3", r.Level)
			case len(want) == 1 && want[0] == "GP-MT-01" && r.Level != 2:
				t.Errorf("level %d, want 2 (only Renovate missing)", r.Level)
			}
			if r.Coverage != 100 {
				t.Errorf("coverage %d%%, want 100%%", r.Coverage)
			}
		})
	}
}

// TestGoldenToolsRecognised: every tool GP Studio generates is recognised
// as GP Studio's own (golden), and every action it uses needs no recognising.
func TestGoldenToolsRecognised(t *testing.T) {
	_, ts := load(t)
	golden := map[string]bool{}
	for _, tool := range ts.Tools {
		if tool.Golden {
			golden[tool.ID] = true
		}
	}
	for _, id := range []string{"gitleaks", "semgrep", "trivy", "checkov", "syft", "cosign", "crane"} {
		if !golden[id] {
			t.Errorf("%s is not a golden tool in assess/tools.yaml", id)
		}
	}
	b, err := templates.FS.ReadFile("tools.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var tools struct {
		Actions map[string]struct {
			Repo string `yaml:"repo"`
		} `yaml:"actions"`
	}
	if err := yaml.Unmarshal(b, &tools); err != nil {
		t.Fatal(err)
	}
	for k, a := range tools.Actions {
		if !ts.Known(a.Repo + "@x") {
			t.Errorf("action %s (%s) would be reported as opaque", k, a.Repo)
		}
	}
}

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const minimal = `on: [push]
permissions: {}
jobs:
  a:
    runs-on: ubuntu-24.04
    steps:
      - run: echo hello
`

func TestLinksAreNotFollowed(t *testing.T) {
	outside := t.TempDir()
	write(t, outside, "secret.yml", "on: [pull_request_target]\njobs: {}\n")
	write(t, outside, "deploy.sh", "aws ecs update-service --cluster x\n")
	repo := t.TempDir()
	write(t, repo, ".github/workflows/ci.yml", minimal+"      - run: sh scripts/deploy.sh\n")
	if err := os.Symlink(filepath.Join(outside, "secret.yml"), filepath.Join(repo, ".github", "workflows", "linked.yml")); err != nil {
		t.Skip("symlinks not available:", err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "scripts")); err != nil {
		t.Fatal(err)
	}
	r := run(t, repo, assess.Options{})
	for _, f := range r.Files {
		if f != ".github/workflows/ci.yml" {
			t.Errorf("read %s through a link", f)
		}
	}
	if got := results(r)["GP-PI-03"].Result; got != assess.Pass {
		t.Errorf("GP-PI-03 = %s: a linked workflow was read", got)
	}
}

func TestNoPipelines(t *testing.T) {
	cat, ts := load(t)
	if _, err := assess.Assess(t.TempDir(), cat, ts, assess.Options{}); err == nil || !strings.Contains(err.Error(), "no pipeline files") {
		t.Errorf("want no-pipeline error, got %v", err)
	}
	if _, err := assess.Assess(t.TempDir(), cat, ts, assess.Options{Platform: "nope"}); err == nil || !strings.Contains(err.Error(), "unknown platform") {
		t.Errorf("want unknown-platform error, got %v", err)
	}
}

func TestExceptionsAndProfile(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, ".github/workflows/ci.yml", minimal)
	ex, err := assess.ParseExceptions([]byte(`exceptions:
  - {control: GP-MT-01, reason: Renovate runs centrally, owner: platform, expires: "2027-01-31"}
  - {control: GP-CS-02, reason: SAST in another system, expires: "2026-01-01"}
`))
	if err != nil {
		t.Fatal(err)
	}
	prof, err := assess.ParseProfile([]byte("name: client-x\ncontrols:\n  GP-CS-01: {disabled: true, reason: scanned by the platform}\n  GP-CS-03: {severity: low}\n"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	r := run(t, repo, assess.Options{Exceptions: ex, Profile: prof, Now: now})
	got := results(r)
	if f := got["GP-MT-01"]; f.Result != assess.Accepted || f.Exception == nil {
		t.Errorf("GP-MT-01: %s, want accepted", f.Result)
	}
	if f := got["GP-CS-02"]; f.Result != assess.Fail || !f.Expired {
		t.Errorf("GP-CS-02: %s expired=%v, want fail with an expired exception", f.Result, f.Expired)
	}
	if _, ok := got["GP-CS-01"]; ok {
		t.Error("GP-CS-01 disabled by the profile but reported")
	}
	if f := got["GP-CS-03"]; f.Severity != "low" || f.Control.Severity != "high" {
		t.Errorf("GP-CS-03 severity %s (standard %s), want low (high)", f.Severity, f.Control.Severity)
	}
	if r.Profile != "client-x" {
		t.Errorf("profile %q", r.Profile)
	}
	for _, bad := range []string{
		"exceptions:\n  - {control: GP-MT-01, expires: \"2027-01-01\"}\n",
		"exceptions:\n  - {control: GP-MT-01, reason: x, expires: soon}\n",
	} {
		if _, err := assess.ParseExceptions([]byte(bad)); err == nil {
			t.Errorf("accepted bad exceptions: %s", bad)
		}
	}
	if _, err := assess.ParseProfile([]byte("controls:\n  GP-CS-03: {severity: huge}\n")); err == nil {
		t.Error("accepted unknown severity")
	}
}

func TestNoSnippets(t *testing.T) {
	r := run(t, "../../testdata/assess/weakened-gates/repo", assess.Options{NoSnippets: true})
	for _, f := range r.Findings {
		for _, e := range f.Evidence {
			if e.Text != "" {
				t.Fatalf("%s: snippet kept: %q", f.ID, e.Text)
			}
		}
	}
}

func TestScoring(t *testing.T) {
	r := run(t, "../../testdata/assess/opaque-reusable/repo", assess.Options{})
	if r.Coverage >= 100 {
		t.Errorf("coverage %d: unknown controls must lower it", r.Coverage)
	}
	if r.Level != 0 || len(r.Blocked) == 0 {
		t.Errorf("unknown level-1 controls must block Baseline: level %d blocked %v", r.Level, r.Blocked)
	}
	r = run(t, "../../testdata/cases/gha-java-ecs/golden/files", assess.Options{})
	if r.Score != 100 || r.Level != 3 || len(r.Confirm) == 0 {
		t.Errorf("score %d level %d confirm %v: want 100, 3 and settings to confirm", r.Score, r.Level, r.Confirm)
	}
}

func TestLogicalLines(t *testing.T) {
	got := assess.LogicalLines("# comment\ndocker run --rm \\\n  image@sha256:x \\\n  scan .\n\necho done\n")
	want := []string{"docker run --rm image@sha256:x scan .", "echo done"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
}

func TestFormats(t *testing.T) {
	r := run(t, "../../testdata/assess/typical-team/repo", assess.Options{})
	for _, f := range assess.Formats {
		var b strings.Builder
		if err := r.Write(&b, f, "GP Studio", "test", false); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		out := b.String()
		switch f {
		case "md":
			for _, want := range []string{"# GP Studio assessment", "| Category | Score |", "## Gaps", "GP-CR-01", "`.github/workflows/build.yml:30`"} {
				if !strings.Contains(out, want) {
					t.Errorf("md: missing %q", want)
				}
			}
		case "html":
			if strings.Contains(out, "<script") || strings.Contains(out, "http://") || strings.Contains(out, "src=") || strings.Contains(out, "@import") {
				t.Error("html: must be self-contained, with no scripts or remote resources")
			}
			if !strings.Contains(out, "GP-CR-01") || !strings.Contains(out, "<!DOCTYPE html>") {
				t.Error("html: missing content")
			}
		case "sarif":
			var s struct {
				Version string `json:"version"`
				Runs    []struct {
					Tool struct {
						Driver struct {
							Rules []struct{ ID string } `json:"rules"`
						} `json:"driver"`
					} `json:"tool"`
					Results []struct {
						RuleID    string `json:"ruleId"`
						Level     string `json:"level"`
						Locations []struct {
							PhysicalLocation struct {
								ArtifactLocation struct{ URI string } `json:"artifactLocation"`
							} `json:"physicalLocation"`
						} `json:"locations"`
					} `json:"results"`
				} `json:"runs"`
			}
			if err := json.Unmarshal([]byte(out), &s); err != nil {
				t.Fatal(err)
			}
			if s.Version != "2.1.0" || len(s.Runs) != 1 || len(s.Runs[0].Tool.Driver.Rules) != len(r.Findings) || len(s.Runs[0].Results) == 0 {
				t.Fatalf("sarif: unexpected shape %+v", s)
			}
			for _, res := range s.Runs[0].Results {
				if len(res.Locations) == 0 || res.Locations[0].PhysicalLocation.ArtifactLocation.URI == "" {
					t.Errorf("sarif: %s has no location", res.RuleID)
				}
			}
		}
	}
	if err := r.Write(io.Discard, "pdf", "GP Studio", "test", false); err == nil {
		t.Error("unknown format accepted")
	}
	if r.Recommendation != "adopt" {
		t.Errorf("recommendation %q, want adopt", r.Recommendation)
	}
}
