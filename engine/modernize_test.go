package engine_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	_ "github.com/magnuscloud/assets-gp-studio/engine/assess/readers"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

func copyTree(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

type modTools struct {
	cat *engine.Catalog
	ac  *assess.Catalogue
	ts  *assess.ToolSet
}

func loadModTools(t *testing.T) modTools {
	t.Helper()
	cat, err := engine.LoadCatalog(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	ac, err := assess.LoadCatalogue(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := assess.LoadTools(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	return modTools{cat, ac, ts}
}

func results(r *assess.Report) map[string]string {
	out := map[string]string{}
	for _, f := range r.Findings {
		out[f.ID] = f.Result
	}
	return out
}

var rank = map[string]int{assess.Fail: 0, assess.Partial: 1, assess.Unknown: 2, assess.Equivalent: 3, assess.Pass: 3, assess.NA: 3, assess.Accepted: 3}

// TestModernizeImproves applies Modernize to copies of the Assess fixtures
// and assesses again: every control it fixed must be better, none worse,
// and a second run must find nothing more to do for those controls.
func TestModernizeImproves(t *testing.T) {
	tl := loadModTools(t)
	for _, name := range []string{"typical-team", "weakened-gates", "opaque-reusable", "k8s-kubeconfig", "gitlab-team", "azure-team", "jenkins-team"} {
		t.Run(name, func(t *testing.T) {
			dir := copyTree(t, filepath.Join("..", "testdata", "assess", name, "repo"))
			before, err := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
			if err != nil {
				t.Fatal(err)
			}
			cs, err := tl.cat.Modernize(dir, before, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := engine.ApplyChangeSet(dir, cs); err != nil {
				t.Fatal(err)
			}
			after, err := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
			if err != nil {
				t.Fatal(err)
			}
			b, a := results(before), results(after)
			fixed := map[string]bool{}
			for _, f := range cs.Files {
				for _, x := range f.Fixes {
					fixed[x.Control] = true
				}
			}
			for id := range b {
				// n/a -> anything: a control that applies now, for example a
				// threshold once a scanner gates.
				// PI-02: a job that runs for pull requests and now logs in with
				// OIDC holds id-token: write; the role's trust policy (default
				// branch only) is what keeps pull requests out. Accepted trade
				// for removing stored keys (GP-CR-01), and noted in the change set.
				if id == "GP-PI-02" && fixed["GP-CR-01"] && rank[a["GP-CR-01"]] > rank[b["GP-CR-01"]] {
					continue
				}
				if b[id] != assess.NA && rank[a[id]] < rank[b[id]] {
					t.Errorf("%s got worse: %s -> %s", id, b[id], a[id])
				}
			}
			for id := range fixed {
				// Pins can be partial (GP Studio pins only its own tools); QG-04 keeps the scans before publishing.
				if rank[a[id]] <= rank[b[id]] && id != "GP-PI-04" && id != "GP-PI-05" && id != "GP-CT-02" && id != "GP-QG-04" {
					t.Errorf("%s fixed but not better: %s -> %s", id, b[id], a[id])
				}
			}
			if after.Score < before.Score {
				t.Errorf("score %d -> %d", before.Score, after.Score)
			}
			t.Logf("%s: score %d -> %d, %d fixes", name, before.Score, after.Score, cs.Changes())
			again, err := tl.cat.Modernize(dir, after, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range again.Files {
				for _, x := range f.Fixes {
					if fixed[x.Control] {
						t.Errorf("second run fixes %s again: %s:%d %s", x.Control, f.Path, x.Line, x.Summary)
					}
				}
			}
		})
	}
}

func TestModernizeTypicalTeam(t *testing.T) {
	tl := loadModTools(t)
	dir := copyTree(t, filepath.Join("..", "testdata", "assess", "typical-team", "repo"))
	r, _ := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
	cs, err := tl.cat.Modernize(dir, r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cs.Schema != engine.ModernizeSchema || cs.ID == "" || len(cs.Files) != 2 ||
		cs.Files[0].Path != ".github/dependabot.yml" || !cs.Files[0].Create || cs.Files[0].BeforeSHA != "" {
		t.Fatalf("change set %+v", cs)
	}
	for _, want := range []string{"+permissions:", "persist-credentials: false", "gpstudio-code-scan:", "@11d5960a326750d5838078e36cf38b85af677262 # v4.4.0",
		"- if: github.event_name != 'pull_request'", "+          role-to-assume: ${{ vars.GPSTUDIO_AWS_ROLE_ARN }}", "-          aws-secret-access-key:", "+      id-token: write"} {
		if !strings.Contains(cs.Files[1].Diff, want) {
			t.Errorf("diff lacks %q", want)
		}
	}
	for _, want := range []string{"+  - package-ecosystem: npm", "+  - package-ecosystem: github-actions", "+  - package-ecosystem: docker"} {
		if !strings.Contains(cs.Files[0].Diff, want) {
			t.Errorf("dependabot lacks %q", want)
		}
	}
	skipped := map[string]bool{}
	for _, s := range cs.Skipped {
		skipped[s.Control] = true
	}
	if skipped["GP-CR-01"] || skipped["GP-PI-01"] || skipped["GP-MT-01"] {
		t.Errorf("skipped %v", skipped)
	}
	// Only the controls asked for.
	only, _ := tl.cat.Modernize(dir, r, []string{"gp-pi-07"})
	for _, f := range only.Files {
		for _, x := range f.Fixes {
			if x.Control != "GP-PI-07" {
				t.Errorf("--control GP-PI-07 also fixed %s", x.Control)
			}
		}
	}
	// A file created after the preview is not overwritten.
	os.MkdirAll(filepath.Join(dir, ".github"), 0o755)
	os.WriteFile(filepath.Join(dir, ".github", "dependabot.yml"), []byte("version: 2\n"), 0o644)
	if _, err := engine.ApplyChangeSet(dir, cs); err == nil || !strings.Contains(err.Error(), "created since the preview") {
		t.Errorf("new-file apply over an existing file: %v", err)
	}
	os.Remove(filepath.Join(dir, ".github", "dependabot.yml"))
	// A file edited after the preview is not overwritten.
	p := filepath.Join(dir, filepath.FromSlash(cs.Files[1].Path))
	os.WriteFile(p, []byte("name: edited\n"), 0o644)
	if _, err := engine.ApplyChangeSet(dir, cs); err == nil || !strings.Contains(err.Error(), "changed since the preview") {
		t.Errorf("stale apply: %v", err)
	}
}

// TestModernizeLeavesGoldenAlone: generated pipelines need no fixes.
func TestModernizeLeavesGoldenAlone(t *testing.T) {
	tl := loadModTools(t)
	cases, _ := filepath.Glob(filepath.Join("..", "testdata", "cases", "gha-*", "golden", "files"))
	for _, dir := range cases {
		r, err := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
		if err != nil {
			t.Fatal(err)
		}
		cs, err := tl.cat.Modernize(dir, r, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range cs.Files {
			t.Errorf("%s: %s changed:\n%s", dir, f.Path, f.Diff)
		}
	}
}

func diffs(cs *engine.ChangeSet) string {
	var b strings.Builder
	for _, f := range cs.Files {
		b.WriteString(f.Diff)
	}
	return b.String()
}

// TestModernizeOtherCI: the GitLab, Azure Pipelines and Jenkins fixes.
func TestModernizeOtherCI(t *testing.T) {
	tl := loadModTools(t)
	cases := map[string][]string{
		"gitlab-team": {
			"+    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH",
			"+  resource_group: deploy-staging",
			"+  resource_group: deploy-production",
			"-  allow_failure: true",
			"+    - trivy fs --exit-code 1",
			"-    - aws configure set aws_secret_access_key",
			`+    - export AWS_ROLE_ARN="$GPSTUDIO_AWS_ROLE_ARN"`,
			"+  id_tokens: # OIDC login to AWS instead of stored keys",
			"+      aud: sts.amazonaws.com",
			"+++ b/renovate.json5",
		},
		"azure-team": {
			"-            persistCredentials: true",
			"+              failOnIssues: true",
			`+          - script: echo "Building $BUILD_SOURCEBRANCHNAME"`,
			"+        condition: and(succeeded(), eq(variables['Build.SourceBranch'], 'refs/heads/main'))",
			"+    condition: and(succeeded(), eq(variables['Build.SourceBranch'], 'refs/heads/main'))",
			"+  'azure-pipelines': { enabled: true },",
		},
		"jenkins-team": {
			"+      when { branch 'main' }",
			"+    disableConcurrentBuilds()",
			`registry.example.com/orders:\${BRANCH_NAME}`,
			"--scan . --failOnCVSS 7'",
			"-    AWS_SECRET_ACCESS_KEY = credentials('aws-secret-key')",
			"+    AWS_WEB_IDENTITY_TOKEN_FILE = credentials('gpstudio-aws-id-token')",
			"+++ b/renovate.json5",
		},
	}
	for name, want := range cases {
		dir := copyTree(t, filepath.Join("..", "testdata", "assess", name, "repo"))
		r, _ := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
		cs, err := tl.cat.Modernize(dir, r, nil)
		if err != nil {
			t.Fatal(err)
		}
		d := diffs(cs)
		for _, w := range want {
			if !strings.Contains(d, w) {
				t.Errorf("%s: diff lacks %q\n%s", name, w, d)
			}
		}
	}
}

func writeRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for p, c := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, p), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestModernizeGitLabScanJobs: missing scans become .pre jobs with pinned
// images; a publish job with needs: waits for them.
func TestModernizeGitLabScanJobs(t *testing.T) {
	tl := loadModTools(t)
	dir := writeRepo(t, map[string]string{
		"package.json": `{"name":"x","version":"1.0.0"}`,
		".gitlab-ci.yml": `stages: [build, publish]

build:
  stage: build
  image: node:22
  script:
    - npm ci
    - npm test

publish:
  stage: publish
  image: node:22
  needs: [build]
  rules:
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
  script:
    - docker push registry.example.com/app:1
`})
	r, _ := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
	before := results(r)
	cs, err := tl.cat.Modernize(dir, r, nil)
	if err != nil {
		t.Fatal(err)
	}
	d := diffs(cs)
	for _, w := range []string{"+gpstudio-secret-scan:", "+  stage: .pre", `+    GIT_DEPTH: "0"`, "+gpstudio-sast:", "+gpstudio-dependency-scan:", "needs: [build, gpstudio-secret-scan"} {
		if !strings.Contains(d, w) {
			t.Errorf("diff lacks %q\n%s", w, d)
		}
	}
	if _, err := engine.ApplyChangeSet(dir, cs); err != nil {
		t.Fatal(err)
	}
	r2, _ := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
	after := results(r2)
	for _, id := range []string{"GP-CS-01", "GP-CS-02", "GP-CS-03"} {
		if before[id] != assess.Fail || rank[after[id]] < rank[assess.Pass] {
			t.Errorf("%s: %s -> %s", id, before[id], after[id])
		}
	}
}

// TestModernizeAzureWindowsMacro: a script step on a Windows pool keeps its
// macro (cmd reads %VAR%, not $VAR), with a note.
func TestModernizeAzureWindowsMacro(t *testing.T) {
	tl := loadModTools(t)
	dir := writeRepo(t, map[string]string{"azure-pipelines.yml": `trigger: [main]
pool:
  vmImage: windows-latest
steps:
  - script: echo $(Build.SourceBranchName)
  - bash: echo "$(Build.SourceBranchName)"
`})
	r, _ := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
	cs, _ := tl.cat.Modernize(dir, r, []string{"GP-PI-06"})
	d := diffs(cs)
	if strings.Contains(d, "-  - script:") || !strings.Contains(d, `+  - bash: echo "$BUILD_SOURCEBRANCHNAME"`) {
		t.Errorf("diff:\n%s", d)
	}
	if !strings.Contains(strings.Join(cs.Notes, "\n"), "Windows") {
		t.Errorf("notes %v", cs.Notes)
	}
}

// TestModernizeGitHubInjection: an expression in run: moves to env:.
func TestModernizeGitHubInjection(t *testing.T) {
	tl := loadModTools(t)
	dir := copyTree(t, filepath.Join("..", "testdata", "assess", "weakened-gates", "repo"))
	r, _ := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
	cs, _ := tl.cat.Modernize(dir, r, []string{"GP-PI-06"})
	d := diffs(cs)
	for _, w := range []string{"+        env:", "+          PULL_REQUEST_TITLE: ${{ github.event.pull_request.title }}", `+        run: echo "Checking $PULL_REQUEST_TITLE"`} {
		if !strings.Contains(d, w) {
			t.Errorf("diff lacks %q\n%s", w, d)
		}
	}
}

// TestModernizeDependabotPartial: ecosystems Dependabot misses are added to
// its updates list; a GitHub env: key pair becomes an OIDC login step.
func TestModernizeDependabotPartial(t *testing.T) {
	tl := loadModTools(t)
	dir := writeRepo(t, map[string]string{
		"package.json":           `{"name":"x","version":"1.0.0"}`,
		".github/dependabot.yml": "version: 2\nupdates:\n  - package-ecosystem: npm\n    directory: /\n    schedule:\n      interval: weekly\n",
		".github/workflows/ci.yml": `on:
  push:
    branches: [main]
permissions:
  contents: read
jobs:
  deploy:
    runs-on: ubuntu-24.04
    env:
      AWS_REGION: eu-west-1
      AWS_ACCESS_KEY_ID: ${{ secrets.AWS_ACCESS_KEY_ID }}
      AWS_SECRET_ACCESS_KEY: ${{ secrets.AWS_SECRET_ACCESS_KEY }}
    steps:
      - run: aws ecs update-service --cluster c --service s --force-new-deployment
`})
	r, _ := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
	before := results(r)
	cs, err := tl.cat.Modernize(dir, r, []string{"GP-MT-01", "GP-CR-01"})
	if err != nil {
		t.Fatal(err)
	}
	d := diffs(cs)
	for _, w := range []string{"+  - package-ecosystem: github-actions", "-      AWS_SECRET_ACCESS_KEY:", "+      - name: Log in to AWS (OIDC, no stored keys)",
		"+          role-to-assume: ${{ vars.GPSTUDIO_AWS_ROLE_ARN }}", "+          aws-region: eu-west-1", "+      id-token: write"} {
		if !strings.Contains(d, w) {
			t.Errorf("diff lacks %q\n%s", w, d)
		}
	}
	if _, err := engine.ApplyChangeSet(dir, cs); err != nil {
		t.Fatal(err)
	}
	after := results(func() *assess.Report { r, _ := assess.Assess(dir, tl.ac, tl.ts, assess.Options{}); return r }())
	for _, id := range []string{"GP-MT-01", "GP-CR-01"} {
		if rank[after[id]] <= rank[before[id]] {
			t.Errorf("%s: %s -> %s", id, before[id], after[id])
		}
	}
}
