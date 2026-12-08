package engine_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

var update = flag.Bool("update", false, "rewrite golden files")

const casesDir = "../testdata/cases"

func catalog(t *testing.T) *engine.Catalog {
	t.Helper()
	c, err := engine.LoadCatalog(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func generate(t *testing.T, cfgYAML string) *engine.Result {
	t.Helper()
	raw, err := engine.ParseConfig([]byte(cfgYAML))
	if err != nil {
		t.Fatal(err)
	}
	r, err := catalog(t).Generate(raw)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestGolden renders every case in testdata/cases and compares each file
// (plus the architecture view) with the stored golden copy.
// Run `go test ./engine -update` after an intended template change.
func TestGolden(t *testing.T) {
	cases, err := os.ReadDir(casesDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, cs := range cases {
		if !cs.IsDir() {
			continue
		}
		t.Run(cs.Name(), func(t *testing.T) {
			dir := filepath.Join(casesDir, cs.Name())
			cfg, err := os.ReadFile(filepath.Join(dir, "config.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			r := generate(t, string(cfg))
			want := map[string][]byte{"architecture.txt": []byte(r.ArchitectureText()), "architecture.drawio": []byte(r.Pipeline.ArchitectureDrawio())}
			for _, f := range r.Files {
				want[filepath.ToSlash(filepath.Join("files", f.Path))] = f.Content
			}
			golden := filepath.Join(dir, "golden")
			if *update {
				if err := os.RemoveAll(golden); err != nil {
					t.Fatal(err)
				}
				for p, b := range want {
					dst := filepath.Join(golden, filepath.FromSlash(p))
					if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(dst, b, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				return
			}
			got := map[string]bool{}
			err = filepath.WalkDir(golden, func(p string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, _ := filepath.Rel(golden, p)
				got[filepath.ToSlash(rel)] = true
				return nil
			})
			if err != nil {
				t.Fatalf("missing golden files (run go test ./engine -update): %v", err)
			}
			for p, b := range want {
				g, err := os.ReadFile(filepath.Join(golden, filepath.FromSlash(p)))
				if err != nil {
					t.Errorf("%s: not in golden set (run with -update if intended)", p)
					continue
				}
				if !bytes.Equal(g, b) {
					t.Errorf("%s differs from golden (run with -update if intended)", p)
				}
				delete(got, p)
			}
			for p := range got {
				t.Errorf("%s: golden file no longer generated", p)
			}
		})
	}
}

func TestDeterministic(t *testing.T) {
	cfg, _ := os.ReadFile(filepath.Join(casesDir, "gha-java-maven-aws", "config.yaml"))
	a, b := generate(t, string(cfg)), generate(t, string(cfg))
	if len(a.Files) != len(b.Files) {
		t.Fatal("file count differs between runs")
	}
	for i := range a.Files {
		if a.Files[i].Path != b.Files[i].Path || !bytes.Equal(a.Files[i].Content, b.Files[i].Content) {
			t.Fatalf("%s differs between runs", a.Files[i].Path)
		}
	}
}

func TestGeneratedFilesUseLF(t *testing.T) {
	cfg, _ := os.ReadFile(filepath.Join(casesDir, "gha-java-maven-aws", "config.yaml"))
	for _, f := range generate(t, string(cfg)).Files {
		if bytes.Contains(f.Content, []byte("\r")) {
			t.Errorf("%s contains CR characters", f.Path)
		}
	}
}

// No generated file may contain anything that looks like a credential or a
// real AWS account ID; account IDs come from the caller identity at apply time.
func TestNoCredentialsOrAccountIDs(t *testing.T) {
	cases, _ := os.ReadDir(casesDir)
	for _, cs := range cases {
		cfg, _ := os.ReadFile(filepath.Join(casesDir, cs.Name(), "config.yaml"))
		for _, f := range generate(t, string(cfg)).Files {
			s := string(f.Content)
			for _, bad := range []string{"AKIA", "aws_secret_access_key", "secrets.AWS", "BEGIN PRIVATE KEY"} {
				if strings.Contains(s, bad) {
					t.Errorf("%s/%s contains %q", cs.Name(), f.Path, bad)
				}
			}
			// Standalone 12-digit numbers only: hex hashes can contain digit runs.
			isWord := func(r rune) bool { return r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }
			for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !isWord(r) }) {
				if len(w) == 12 && strings.Trim(w, "0123456789") == "" {
					t.Errorf("%s/%s contains a 12-digit number %s (account ID?)", cs.Name(), f.Path, w)
				}
			}
		}
	}
}

func TestLeastPrivilege(t *testing.T) {
	cases, _ := os.ReadDir(casesDir)
	for _, cs := range cases {
		cfg, _ := os.ReadFile(filepath.Join(casesDir, cs.Name(), "config.yaml"))
		checkLeastPrivilege(t, cs.Name(), generate(t, string(cfg)))
	}
}

func checkLeastPrivilege(t *testing.T, name string, r *engine.Result) {
	ciJobs := map[string]bool{}
	for _, j := range r.Pipeline.Jobs {
		ciJobs[j.ID] = true
	}
	for _, j := range r.Pipeline.AllJobs() {
		hasIDToken := false
		for _, p := range j.Permissions {
			// The one exception: a GitOps deploy job, in a GitHub environment,
			// pushes its deploy branch with the run's own token.
			gitopsPush := p == "contents:write" && r.Pipeline.CD.IsGitOps() && j.Environment != ""
			// And the publish job pushing to ghcr.io with the run's own token.
			ghcrPush := p == "packages:write" && r.Pipeline.RegistryLogin == "github-token" && j.PublishOnly
			if strings.HasSuffix(p, ":write") && p != "id-token:write" && !gitopsPush && !ghcrPush {
				t.Errorf("%s: job %s has write permission %s", name, j.ID, p)
			}
			hasIDToken = hasIDToken || p == "id-token:write"
		}
		if hasIDToken && ciJobs[j.ID] && !j.PublishOnly {
			t.Errorf("%s: job %s can get cloud credentials on pull requests", name, j.ID)
		}
		// The repository token goes to the steps that need it, never to the
		// whole job (where every tool the job runs could read it).
		for _, e := range j.Env {
			if e.Context == engine.CtxToken {
				t.Errorf("%s: job %s hands the repository token to every step", name, j.ID)
			}
		}
		for _, s := range j.Steps {
			for _, e := range s.Env {
				if e.Context == engine.CtxToken && s.ID != "deploy" && s.ID != "sync" {
					t.Errorf("%s: step %s/%s gets the repository token", name, j.ID, s.ID)
				}
			}
		}
		if hasIDToken != (j.Identity != "") {
			t.Errorf("%s: job %s has id-token:write=%v but identity %q", name, j.ID, hasIDToken, j.Identity)
		}
	}
}

func TestSchemaErrors(t *testing.T) {
	base := `
project: {name: demo-app}
ci: {system: github-actions, repository: example-org/demo-app}
language: {id: node}
cloud: {provider: aws, region: ap-south-1}
`
	tests := map[string]struct{ cfg, wantErr string }{
		"bad region":              {strings.Replace(base, "region: ap-south-1", "region: mars", 1), "region"},
		"unknown key":             {base + "security: {fial_on: high}\n", "fial_on"},
		"bad enum":                {base + "security: {fail_on: severe}\n", "fail_on"},
		"bad language":            {strings.Replace(base, "id: node", "id: cobol", 1), "unknown language"},
		"module option typo":      {strings.Replace(base, "id: node", "id: node, node_verison: 22", 1), "node_verison"},
		"bad project name":        {strings.Replace(base, "demo-app}", "Demo App}", 1), "project.name"},
		"unsupported node":        {strings.Replace(base, "id: node", "id: node, node_version: 12", 1), "node_version"},
		"traversal in dockerfile": {base + "container: {dockerfile: /etc/passwd}\n", "dockerfile"},
		"harbor host with scheme": {base + "registry: {type: harbor, host: 'https://h.example.com', repository: team/app}\n", "registry.host"},
		"harbor without project":  {base + "registry: {type: harbor, host: harbor.example.com, repository: app}\n", "registry.repository"},
		"unknown registry":        {base + "registry: {type: dockerhub}\n", "unknown registry"},
		"ecr option on harbor":    {base + "registry: {type: harbor, host: h.example.com, repository: t/a, image_tag: latest}\n", "image_tag"},
		"unknown mirror source":   {base + "mirror: {registries: {example.org: m.example.com/x}}\n", "mirror.registries"},
		"mirror with scheme":      {base + "mirror: {registries: {docker.io: 'https://m.example.com'}}\n", "mirror.registries"},
		"mirror login, no mirror": {base + "mirror: {login: basic}\n", "mirror.registries"},
		"mirror login, two hosts": {base + "mirror: {login: basic, registries: {docker.io: a.example.com/hub, ghcr.io: b.example.com/ghcr}}\n", "one host"},
		"required, not complete":  {base + "mirror: {required: true, registries: {docker.io: m.example.com/hub}}\n", "ghcr.io (gitleaks, cosign)"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			raw, err := engine.ParseConfig([]byte(tc.cfg))
			if err != nil {
				t.Fatal(err)
			}
			_, err = catalog(t).Generate(raw)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestDefaultsApplied(t *testing.T) {
	r := generate(t, `
project: {name: demo-app}
ci: {system: github-actions, repository: example-org/demo-app}
language: {id: java-maven}
cloud: {provider: aws, region: ap-south-1}
`)
	checks := map[string]string{
		"ci.default_branch":     "main",
		"security.fail_on":      "high",
		"security.mode":         "enforce",
		"language.java_version": "21",
		"cloud.kms_key_alias":   "alias/gpstudio-cosign",
		"container.dockerfile":  "Dockerfile",
	}
	for path, want := range checks {
		var cur any = r.Config
		for _, k := range strings.Split(path, ".") {
			cur = cur.(map[string]any)[k]
		}
		if got := toString(cur); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
}

func toString(v any) string {
	if s, ok := v.(interface{ String() string }); ok {
		return s.String()
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// Every module's schema must be valid when merged, and every selectable
// combination must generate without error.
func TestAllCombinationsGenerate(t *testing.T) {
	c := catalog(t)
	for _, ci := range c.ModuleIDs("ci") {
		for _, lang := range c.ModuleIDs("language") {
			for _, cl := range c.ModuleIDs("cloud") {
				for _, reg := range c.ModuleIDs("registry") {
					for _, sign := range []string{"true", "false"} {
						if m, _ := c.Module("registry", reg); m != nil && m.RequiresCloud != "" && m.RequiresCloud != cl {
							continue // refused by design (registry.type needs its cloud)
						}
						cloud := "cloud: {provider: aws, region: eu-west-1}"
						if cl == "gcp" {
							cloud = "cloud: {provider: gcp, project_id: example-proj, project_number: '100000001', kms_key: projects/example-proj/locations/global/keyRings/r/cryptoKeys/k/cryptoKeyVersions/1}"
						}
						if cl == "azure" {
							cloud = "cloud: {provider: azure, tenant_id: 00000000-0000-4000-8000-0000000000aa, key_vault: example-kv}"
						}
						cfg := "project: {name: combo}\nci: {system: " + ci + ", repository: example-org/combo}\nlanguage: {id: " + lang + "}\n" +
							cloud + "\nsecurity: {sign: " + sign + "}\nregistry: {type: " + reg
						switch reg {
						case "ecr":
						case "acr":
							cfg += ", name: exampleregistry"
						case "artifact-registry":
							cfg += ", location: europe-west1"
						default:
							cfg += ", host: registry.example.com, repository: team/combo"
						}
						cfg += "}\n"
						raw, _ := engine.ParseConfig([]byte(cfg))
						r, err := c.Generate(raw)
						if err != nil {
							t.Errorf("%s/%s/%s/%s sign=%s: %v", ci, lang, cl, reg, sign, err)
							continue
						}
						checkLeastPrivilege(t, cfg, r)
					}
				}
			}
		}
	}
}

// With mirror.required, nothing may be pulled from a public registry, and
// every pinned digest must survive the rewrite.
func TestMirrorRequiredPullsNothingPublic(t *testing.T) {
	cfg, _ := os.ReadFile(filepath.Join(casesDir, "gha-java-harbor-mirror", "config.yaml"))
	r := generate(t, string(cfg))
	if len(r.Pipeline.Images) == 0 {
		t.Fatal("no pulled images recorded")
	}
	for _, im := range r.Pipeline.Images {
		if !im.Mirrored || !strings.HasPrefix(im.Ref, "harbor.example.com/") || !strings.Contains(im.Ref, "@sha256:") {
			t.Errorf("%s: %s is not a pinned mirror reference", im.Key, im.Ref)
		}
	}
	for _, f := range r.Files {
		if f.Path != "Dockerfile" && !strings.HasPrefix(f.Path, ".github/") {
			continue
		}
		for _, line := range strings.Split(string(f.Content), "\n") {
			l := strings.TrimSpace(line)
			if strings.HasPrefix(l, "#") {
				continue
			}
			for _, pub := range []string{"docker.io/", "ghcr.io/", "gcr.io/"} {
				if strings.Contains(l, pub) {
					t.Errorf("%s pulls from %s: %s", f.Path, pub, l)
				}
			}
		}
	}
}

// security.ignore_unfixed (default on): an enforcing Trivy step lists every
// finding without failing, then gates only on findings that have a fix.
// Turned off, or in warn mode, each Trivy step is a single scan.
func TestIgnoreUnfixed(t *testing.T) {
	cfg, _ := os.ReadFile(filepath.Join(casesDir, "gha-node-aws", "config.yaml"))
	trivyRuns := func(r *engine.Result) []string {
		var runs []string
		for _, j := range r.Pipeline.Jobs {
			for _, s := range j.Steps {
				if s.Tool == "trivy" {
					runs = append(runs, s.Run)
				}
			}
		}
		if len(runs) != 2 {
			t.Fatalf("want 2 Trivy steps (dependencies, image), got %d", len(runs))
		}
		return runs
	}
	for _, run := range trivyRuns(generate(t, string(cfg))) {
		if strings.Count(run, "docker run") != 2 || !strings.Contains(run, "--exit-code 0") ||
			!strings.Contains(run, "--ignore-unfixed --exit-code 1 --skip-db-update") {
			t.Errorf("default: want a listing pass and an --ignore-unfixed gate:\n%s", run)
		}
	}
	for name, extra := range map[string]string{"off": "  ignore_unfixed: false\n", "warn": "  mode: warn\n"} {
		c := strings.Replace(string(cfg), "security:\n", "security:\n"+extra, 1)
		for _, run := range trivyRuns(generate(t, c)) {
			if strings.Count(run, "docker run") != 1 || strings.Contains(run, "--ignore-unfixed") {
				t.Errorf("%s: want one scan without --ignore-unfixed:\n%s", name, run)
			}
		}
	}
}

// Without a cloud identity (non-ECR registry, no signing) no AWS permissions
// page is generated and no job can request an OIDC token.
func TestNoCloudIdentityWithoutNeed(t *testing.T) {
	cfg, _ := os.ReadFile(filepath.Join(casesDir, "gha-node-oci-partial-mirror", "config.yaml"))
	r := generate(t, string(cfg))
	if len(r.Pipeline.Identities) != 0 {
		t.Errorf("identities: %+v", r.Pipeline.Identities)
	}
	for _, f := range r.Files {
		if strings.HasSuffix(f.Path, "aws-permissions.md") {
			t.Errorf("unexpected %s", f.Path)
		}
		if strings.Contains(string(f.Content), "id-token") {
			t.Errorf("%s mentions id-token", f.Path)
		}
	}
}

// actionlint checks generated GitHub workflows when it is installed
// (CI installs it; locally the test is skipped if it is missing).
func TestActionlint(t *testing.T) {
	bin, err := exec.LookPath("actionlint")
	if err != nil {
		if home, _ := os.UserHomeDir(); home != "" {
			bin = filepath.Join(home, "go", "bin", "actionlint")
			if runtime.GOOS == "windows" {
				bin += ".exe"
			}
		}
		if _, err := os.Stat(bin); err != nil {
			t.Skip("actionlint not installed")
		}
	}
	cases, _ := os.ReadDir(casesDir)
	var names []string
	for _, cs := range cases {
		names = append(names, cs.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		cfg, _ := os.ReadFile(filepath.Join(casesDir, name, "config.yaml"))
		for _, f := range generate(t, string(cfg)).Files {
			if !strings.HasPrefix(f.Path, ".github/workflows/") {
				continue
			}
			cmd := exec.Command(bin, "-")
			cmd.Stdin = bytes.NewReader(f.Content)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s %s:\n%s", name, f.Path, out)
			}
		}
	}
}

// No infrastructure code is generated, and settings saved by earlier
// versions (with the retired Terraform options) still generate.
func TestNoInfrastructureCode(t *testing.T) {
	cfg, _ := os.ReadFile(filepath.Join(casesDir, "gha-node-aws", "config.yaml"))
	if !strings.Contains(string(cfg), "create_oidc_provider") {
		t.Fatal("case should keep a retired option")
	}
	r := generate(t, string(cfg))
	for _, f := range r.Files {
		if strings.HasSuffix(f.Path, ".tf") || strings.HasSuffix(f.Path, ".tfvars") {
			t.Errorf("infrastructure code generated: %s", f.Path)
		}
	}
	if _, ok := r.Config["cloud"].(map[string]any)["create_oidc_provider"]; ok {
		t.Error("retired option kept in the resolved config")
	}
}

// The start page lists what the catalog offers; every module must appear,
// with a title, in its own section.
func TestAvailableListsEveryModule(t *testing.T) {
	c := catalog(t)
	got, err := c.Available()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(c.Modules) {
		t.Fatalf("sections: got %d, catalog has %d", len(got), len(c.Modules))
	}
	if got[0].Section != "ci" {
		t.Errorf("first section = %q, want ci", got[0].Section)
	}
	for _, s := range got {
		if s.Title == "" {
			t.Errorf("section %s has no title", s.Section)
		}
		want := len(c.Modules[s.Section])
		if _, ok := c.Modules[s.Section][engine.NoModule]; ok {
			want-- // "none" is a choice, not something the catalog offers
		}
		if len(s.Modules) != want {
			t.Errorf("section %s: got %d modules, catalog has %d", s.Section, len(s.Modules), want)
		}
		for _, m := range s.Modules {
			if _, ok := c.Modules[s.Section][m.ID]; !ok {
				t.Errorf("section %s: unknown module %s", s.Section, m.ID)
			}
			if m.Title == "" || m.Title == m.ID {
				t.Errorf("module %s/%s needs a title in module.yaml", s.Section, m.ID)
			}
		}
	}
}

// SPEC section 9: actions are pinned by commit SHA, with an exact release tag
// for the comment, and no generated workflow references an action by tag.
func TestActionsPinnedBySHA(t *testing.T) {
	c := catalog(t)
	sha := regexp.MustCompile(`^[0-9a-f]{40}$`)
	tag := regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
	for name, a := range c.Tools.Actions {
		if !sha.MatchString(a.SHA) {
			t.Errorf("tools.yaml action %s: sha %q is not a full commit SHA", name, a.SHA)
		}
		if !tag.MatchString(a.Tag) {
			t.Errorf("tools.yaml action %s: tag %q should be an exact release (vX.Y.Z)", name, a.Tag)
		}
	}
	uses := regexp.MustCompile(`uses:\s*\S+@(\S+)`)
	err := filepath.WalkDir(casesDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".yml") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range uses.FindAllStringSubmatch(string(b), -1) {
			if !sha.MatchString(m[1]) {
				t.Errorf("%s: action not pinned by commit SHA: %s", p, m[0])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Start-page feature cards come from the catalog: every scanner and signing
// tool must appear on a card, and module items must land on a known card.
func TestFeatureCardsCoverEveryTool(t *testing.T) {
	c := catalog(t)
	cards, err := c.FeatureCards()
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) == 0 {
		t.Fatal("catalog.yaml has no features")
	}
	used := map[string]bool{}
	for _, card := range cards {
		if card.Title == "" || len(card.Items) == 0 {
			t.Errorf("card %q needs a title and items", card.Title)
		}
		for _, it := range card.Items {
			if it.Tool != "" {
				used[it.Tool] = true
				if it.Version != c.Tools.Images[it.Tool].Tag {
					t.Errorf("%s: version %q, pin is %q", it.Tool, it.Version, c.Tools.Images[it.Tool].Tag)
				}
			}
			if strings.Count(it.Text, "`")%2 != 0 {
				t.Errorf("unbalanced backticks in %q", it.Text)
			}
		}
	}
	for name := range c.Tools.Images {
		if !used[name] {
			t.Errorf("tool %s is in tools.yaml but on no start-page feature card", name)
		}
	}
	// The AWS module adds its permissions file to the least-privilege card.
	found := false
	for _, card := range cards {
		for _, it := range card.Items {
			found = found || (card.Title == "Least privilege" && strings.Contains(it.Text, "aws-permissions.md"))
		}
	}
	if !found {
		t.Error("module feature items are not merged into their cards")
	}
}

func TestCatalogYAMLHasNoUnknownFields(t *testing.T) {
	if err := catalog(t).CheckStrict(); err != nil {
		t.Fatal(err)
	}
}

// Start-page usage tips come from the catalog and modules.
func TestUsageTips(t *testing.T) {
	c := catalog(t)
	tips, err := c.UsageTips()
	if err != nil {
		t.Fatal(err)
	}
	if len(tips) <= len(c.Tips) {
		t.Fatalf("want the catalog's %d tips plus module tips, got %d", len(c.Tips), len(tips))
	}
	for _, tip := range tips {
		for _, s := range []string{tip.Title, tip.Text} {
			if strings.Count(s, "`")%2 != 0 || strings.Count(s, "*")%2 != 0 {
				t.Errorf("unbalanced ` or * in %q", s)
			}
		}
	}
}

// "How it works" comes from the catalog; only placeholders the UI fills.
func TestHowItWorksSteps(t *testing.T) {
	steps, err := catalog(t).Steps()
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) == 0 {
		t.Fatal("catalog.yaml has no how_it_works steps")
	}
	all := ""
	for _, st := range steps {
		all += st.Title + st.Text
		if strings.Count(st.Text, "`")%2 != 0 {
			t.Errorf("unbalanced backticks in %q", st.Text)
		}
	}
	for _, p := range []string{"{sections}", "{output}"} {
		if !strings.Contains(all, p) {
			t.Errorf("steps should use %s", p)
		}
	}
}

// "Coming next" comes from the catalog roadmap; items whose module has
// shipped drop out on their own.
func TestComingNextHidesShippedModules(t *testing.T) {
	c := catalog(t)
	next, err := c.ComingNext()
	if err != nil {
		t.Fatal(err)
	}
	if len(next) == 0 {
		t.Fatal("catalog.yaml roadmap is empty")
	}
	for _, it := range next {
		if _, ok := c.Modules[it.Section][it.ID]; it.ID != "" && ok {
			t.Errorf("%q is listed as coming but module %s/%s is available", it.Text, it.Section, it.ID)
		}
	}
	// A planned module is listed until it ships, then leaves the list.
	planned := *c
	planned.Roadmap = append(slices.Clone(c.Roadmap), engine.RoadmapItem{Text: "Deploy to Example", Section: "deploy", ID: "example"})
	before, err := planned.ComingNext()
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != len(next)+1 {
		t.Fatalf("want %d items with a planned module, got %d", len(next)+1, len(before))
	}
	shipped := planned
	shipped.Modules = map[string]map[string]string{}
	for s, m := range c.Modules {
		shipped.Modules[s] = map[string]string{}
		for id, dir := range m {
			shipped.Modules[s][id] = dir
		}
	}
	shipped.Modules["deploy"]["example"] = "deploy/example"
	after, err := shipped.ComingNext()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range after {
		if it.ID == "example" {
			t.Error("a shipped module is still listed as coming next")
		}
	}
	if len(after) != len(next) {
		t.Errorf("want %d items after it ships, got %d", len(next), len(after))
	}
}

// Every starter sample must load, validate and generate, use fake data only,
// and have a unique project name.
func TestSamplesGenerate(t *testing.T) {
	c := catalog(t)
	samples, err := c.Samples()
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) == 0 {
		t.Fatal("catalog lists no samples")
	}
	names := map[string]string{}
	for _, s := range samples {
		if s.Title == "" || s.Text == "" || s.Summary == "" {
			t.Errorf("sample %s: title, text and summary are required", s.ID)
		}
		if _, err := c.Generate(s.Config); err != nil {
			t.Errorf("sample %s: %v", s.ID, err)
		}
		name, _ := s.Config["project"].(map[string]any)["name"].(string)
		if other, dup := names[name]; dup {
			t.Errorf("samples %s and %s share the project name %q", other, s.ID, name)
		}
		names[name] = s.ID
		if repo, _ := s.Config["ci"].(map[string]any)["repository"].(string); repo != "" && !strings.HasPrefix(repo, "example-org/") {
			t.Errorf("sample %s: repository %q is not example data", s.ID, repo)
		}
	}
	// No orphan files: every samples/*.yaml is listed in the catalog.
	files, _ := fs.Glob(templates.FS, "samples/*.yaml")
	if len(files) != len(samples) {
		t.Errorf("%d files in samples/, %d listed in catalog.yaml", len(files), len(samples))
	}
	if _, err := c.SampleConfig("nope"); err == nil {
		t.Error("unknown sample id: want an error")
	}
}

// Deploy targets (SPEC decisions log 2026-12-05/06): CI never holds INT or
// PROD access, every deploy job uses its own environment's role, deploy roles
// trust exactly one GitHub environment, and CI's role trusts only the branch.
func TestDeployIdentitiesAreSeparated(t *testing.T) {
	for _, cs := range deployCases {
		cfg, _ := os.ReadFile(filepath.Join(casesDir, cs, "config.yaml"))
		p := generate(t, string(cfg)).Pipeline
		if p.CD == nil {
			t.Fatalf("%s: no CD pipeline", cs)
		}
		ids := map[string]engine.Identity{}
		for _, id := range p.Identities {
			ids[id.Name] = id
		}
		check := func(j engine.Job, pipeline string) {
			if j.Environment != "" {
				// GitOps DEV needs no cloud role: it only commits to its branch.
				if j.Identity == "" && p.CD.IsGitOps() && j.Environment == "dev" {
					return
				}
				if j.Identity != "deploy-"+j.Environment {
					t.Errorf("%s: %s job %s deploys to %s with identity %q", cs, pipeline, j.ID, j.Environment, j.Identity)
				}
				if want := ":environment:" + j.Environment; !strings.HasSuffix(ids[j.Identity].Subject, want) {
					t.Errorf("%s: role %s subject %q, want suffix %q", cs, j.Identity, ids[j.Identity].Subject, want)
				}
			} else if j.Identity != "" && ids[j.Identity].Environment != "" {
				t.Errorf("%s: job %s uses deploy role %s outside a deploy environment", cs, j.ID, j.Identity)
			}
		}
		for _, j := range p.Jobs {
			check(j, "CI")
			if j.Environment == "int" || j.Environment == "prod" || j.Identity == "deploy-int" || j.Identity == "deploy-prod" {
				t.Errorf("%s: CI job %s reaches INT or PROD", cs, j.ID)
			}
		}
		for _, j := range p.CD.Jobs {
			check(j, "CD")
			if j.Identity == "ci-push" {
				t.Errorf("%s: CD job %s uses the CI role", cs, j.ID)
			}
			for _, s := range j.Steps {
				if strings.Contains(s.Run, "docker build") || strings.Contains(s.Run, "awskms://") {
					t.Errorf("%s: CD job %s builds or signs (step %s)", cs, j.ID, s.ID)
				}
			}
		}
		if s := ids["ci-push"].Subject; !strings.Contains(s, ":ref:refs/heads/") {
			t.Errorf("%s: CI role subject %q is not branch-limited", cs, s)
		}
		// INT and PROD verify the signature before they deploy.
		for _, j := range p.CD.Jobs {
			if j.Environment == "" {
				continue
			}
			verified := false
			for _, s := range j.Steps {
				if s.ID == "verify" {
					verified = true
				}
				if s.ID == "deploy" && !verified {
					t.Errorf("%s: %s deploys before verifying the signature", cs, j.ID)
				}
			}
		}
	}
}

// deployCases are the golden cases with a deploy target.
var deployCases = []string{"gha-java-ecs", "gha-node-ecs-mirror", "gha-java-k8s-argocd", "gha-node-k8s-flux", "gha-java-k8s-four-envs", "gha-node-ecs-three-custom", "gha-go-aks-argocd", "gha-node-container-apps"}

// A deploy target needs what CD relies on: ECR and signing. Kubernetes
// settings that would write outside the manifests folder are refused.
func TestDeployRequirements(t *testing.T) {
	for _, target := range []string{"ecs", "kubernetes"} {
		base := "project: {name: demo-app}\nci: {system: github-actions}\nlanguage: {id: node}\ncloud: {provider: aws}\n"
		deploy := "deploy: {target: " + target + "}\n"
		cases := map[string]struct{ extra, path string }{
			"harbor":  {"registry: {type: harbor, host: harbor.example.com}\n" + deploy, "deploy.target"},
			"no sign": {"security: {sign: false}\n" + deploy, "security.sign"},
		}
		if target == "kubernetes" {
			for name, dir := range map[string]string{"parent": "../elsewhere", "absolute": "/etc/k8s", "hidden": ".gpstudio/k8s", "inner parent": "deploy/../../x"} {
				cases[name] = struct{ extra, path string }{"deploy: {target: kubernetes, manifests_dir: \"" + dir + "\"}\n", "deploy.manifests_dir"}
			}
			cases["gitops"] = struct{ extra, path string }{"deploy: {target: kubernetes, gitops: jenkins-x}\n", "deploy.gitops"}
		}
		envs := func(list string) string { return "deploy: {target: " + target + ", environments: [" + list + "]}\n" }
		cases["one environment"] = struct{ extra, path string }{envs("{name: prod}"), "deploy.environments"}
		cases["environment name"] = struct{ extra, path string }{envs("{name: dev}, {name: ../prod}"), "deploy.environments.1.name"}
		cases["upper case name"] = struct{ extra, path string }{envs("{name: dev}, {name: PROD}"), "deploy.environments.1.name"}
		cases["duplicate names"] = struct{ extra, path string }{envs("{name: dev}, {name: qa}, {name: dev}"), "deploy.environments.2.name"}
		for name, tc := range cases {
			raw, err := engine.ParseConfig([]byte(base + tc.extra))
			if err != nil {
				t.Fatal(err)
			}
			_, err = catalog(t).Generate(raw)
			// Every problem at the one path (a oneOf lists one per choice).
			ce, ok := err.(*engine.ConfigError)
			if !ok || len(ce.Problems) == 0 {
				t.Errorf("%s %s: want a problem at %s, got %v", target, name, tc.path, err)
				continue
			}
			for _, pr := range ce.Problems {
				if pr.Path != tc.path {
					t.Errorf("%s %s: want problems at %s only, got %v", target, name, tc.path, err)
				}
			}
		}
		raw, _ := engine.ParseConfig([]byte(base + deploy))
		if _, err := catalog(t).Generate(raw); err != nil {
			t.Errorf("%s: ECR with signing (defaults) should generate: %v", target, err)
		}
	}
}

// GitOps: DEV needs no cloud role, INT and PROD roles only read the release
// repository, the manifests CD deploys are the ones CI built, the starter
// manifests are user-owned seed files, and every YAML example parses.
func TestGitOpsDeploy(t *testing.T) {
	for _, cs := range []string{"gha-java-k8s-argocd", "gha-node-k8s-flux"} {
		cfg, _ := os.ReadFile(filepath.Join(casesDir, cs, "config.yaml"))
		r := generate(t, string(cfg))
		p := r.Pipeline
		if !p.CD.IsGitOps() {
			t.Fatalf("%s: not a GitOps pipeline", cs)
		}
		for _, id := range p.Identities {
			if id.Name == "deploy-dev" {
				t.Errorf("%s: DEV has a cloud role", cs)
			}
			if id.Environment != "" {
				for _, perm := range id.Permissions {
					if strings.Contains(strings.ToLower(perm), "ecs") || strings.Contains(perm, "eks:") {
						t.Errorf("%s: %s can reach ECS or EKS: %s", cs, id.Name, perm)
					}
				}
			}
		}
		for _, j := range p.CD.Jobs {
			if j.Environment == "" {
				continue
			}
			if co := j.Steps[0]; co.Kind != engine.StepCheckout || co.With["ref_output"] != "release.commit" {
				t.Errorf("%s: %s does not check out the commit CI built", cs, j.ID)
			}
		}
		seeds := 0
		for _, f := range r.Files {
			inManifests := strings.HasPrefix(f.Path, p.CD.ManifestsDir+"/")
			if inManifests != f.Seed && !strings.HasSuffix(f.Path, "trivyignore.yaml") && f.Path != ".github/dependabot.yml" {
				t.Errorf("%s: %s seed=%v, in manifests folder=%v", cs, f.Path, f.Seed, inManifests)
			}
			if inManifests {
				seeds++
				if strings.HasPrefix(string(f.Content), "# Generated by") {
					t.Errorf("%s: seed %s has the generated-file header", cs, f.Path)
				}
			}
			if strings.HasPrefix(f.Path, ".github/") && strings.Contains(strings.ToLower(string(f.Content)), "ecs") {
				t.Errorf("%s: %s mentions ECS", cs, f.Path)
			}
			var blocks []string
			switch {
			case strings.HasSuffix(f.Path, ".yaml") && inManifests:
				blocks = []string{string(f.Content)}
			case strings.HasSuffix(f.Path, "kubernetes-setup.md"):
				for _, part := range strings.Split(string(f.Content), "```yaml\n")[1:] {
					b, _, _ := strings.Cut(part, "```")
					blocks = append(blocks, b)
				}
				if len(blocks) == 0 {
					t.Errorf("%s: %s has no YAML examples", cs, f.Path)
				}
			}
			for i, b := range blocks {
				for j, doc := range strings.Split(b, "\n---\n") {
					var v map[string]any
					if err := yaml.Unmarshal([]byte(doc), &v); err != nil || v["kind"] == nil {
						t.Errorf("%s/%s: YAML block %d document %d: kind missing or %v", cs, f.Path, i+1, j+1, err)
					}
				}
			}
		}
		if seeds != 7 {
			t.Errorf("%s: %d starter manifests, want 7", cs, seeds)
		}
	}
}

// Policies on the permissions page must be valid JSON, so they can be pasted
// into IaC as they are.
func TestPermissionPoliciesAreJSON(t *testing.T) {
	cases, _ := os.ReadDir(casesDir)
	for _, cs := range cases {
		cfg, _ := os.ReadFile(filepath.Join(casesDir, cs.Name(), "config.yaml"))
		for _, f := range generate(t, string(cfg)).Files {
			if !strings.HasSuffix(f.Path, ".md") {
				continue
			}
			parts := strings.Split(string(f.Content), "```json\n")
			for i, part := range parts[1:] {
				block, _, _ := strings.Cut(part, "```")
				var v any
				if err := json.Unmarshal([]byte(block), &v); err != nil {
					t.Errorf("%s/%s: JSON block %d: %v", cs.Name(), f.Path, i+1, err)
				}
			}
		}
	}
}

// Generated shell scripts must at least parse (sh -n); skipped without sh.
func TestDeployScriptsParse(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("no POSIX sh")
	}
	for _, cs := range deployCases {
		cfg, _ := os.ReadFile(filepath.Join(casesDir, cs, "config.yaml"))
		for _, f := range generate(t, string(cfg)).Files {
			if !strings.HasSuffix(f.Path, ".sh") {
				continue
			}
			cmd := exec.Command(sh, "-n")
			cmd.Stdin = bytes.NewReader(f.Content)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s/%s: %v\n%s", cs, f.Path, err, out)
			}
		}
	}
}

// The settings file keeps every section, so a reopened project generates
// the same files (a missing deploy section silently dropped CD).
func TestConfigFileKeepsEverySection(t *testing.T) {
	cases, _ := os.ReadDir(casesDir)
	for _, cs := range cases {
		cfg, _ := os.ReadFile(filepath.Join(casesDir, cs.Name(), "config.yaml"))
		r := generate(t, string(cfg))
		f, err := engine.ConfigFile(r.Config)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := engine.ParseConfig(f.Content)
		if err != nil {
			t.Fatal(err)
		}
		for k := range r.Config {
			if _, ok := raw[k]; !ok {
				t.Errorf("%s: settings file drops section %s", cs.Name(), k)
			}
		}
		again, err := catalog(t).Generate(raw)
		if err != nil {
			t.Fatalf("%s: reopened settings do not generate: %v", cs.Name(), err)
		}
		if len(again.Files) != len(r.Files) {
			t.Errorf("%s: reopened settings generate %d files, want %d", cs.Name(), len(again.Files), len(r.Files))
		}
		for i := range r.Files {
			if i < len(again.Files) && (again.Files[i].Path != r.Files[i].Path || !bytes.Equal(again.Files[i].Content, r.Files[i].Content)) {
				t.Errorf("%s: reopened settings change %s", cs.Name(), r.Files[i].Path)
			}
		}
	}
}

// Turning the deploy off removes the CD workflow and deploy scripts the last
// run wrote, so a pipeline nobody asked for cannot keep deploying.
func TestApplyRemovesFilesOfAModuleTurnedOff(t *testing.T) {
	cfg, err := os.ReadFile(filepath.Join(casesDir, "gha-java-ecs", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	apply := func(cfgYAML string) engine.Applied {
		files, err := generate(t, cfgYAML).WithSettings()
		if err != nil {
			t.Fatal(err)
		}
		a, err := engine.Apply(root, files, false)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	apply(string(cfg))
	off, _, _ := strings.Cut(string(cfg), "\ndeploy:")
	off += "\ndeploy:\n  target: none\n"
	a := apply(off)
	want := []string{".github/workflows/gpstudio-cd.yml", ".gpstudio/deploy/ecs-deploy.sh", ".gpstudio/deploy/smoke-test.sh"}
	sort.Strings(a.Removed)
	if strings.Join(a.Removed, " ") != strings.Join(want, " ") {
		t.Fatalf("removed %v, want %v", a.Removed, want)
	}
	if _, err := os.Stat(filepath.Join(root, ".gpstudio", "deploy")); !os.IsNotExist(err) {
		t.Errorf(".gpstudio/deploy left behind: %v", err)
	}
	if a := apply(off); len(a.Written)+len(a.Removed)+len(a.Kept) != 0 {
		t.Errorf("second apply not a no-op: %+v", a)
	}
}

// Environments come from deploy.environments, in order: the first from CI,
// each later one from CD after the one before it, with approval on unless
// turned off.
func TestCustomEnvironments(t *testing.T) {
	cfg, _ := os.ReadFile(filepath.Join(casesDir, "gha-java-k8s-four-envs", "config.yaml"))
	p := generate(t, string(cfg)).Pipeline
	var got []string
	for _, e := range p.CD.Environments {
		got = append(got, fmt.Sprintf("%s:%s:%v:%s", e.Name, e.Pipeline, e.Approval, e.Branch))
	}
	want := []string{"dev:CI:false:gpstudio-deploy/dev", "qa:CD:false:gpstudio-deploy/qa", "uat:CD:true:gpstudio-deploy/uat", "prod:CD:true:gpstudio-deploy/prod"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("environments %v, want %v", got, want)
	}
	needs := map[string]string{}
	for _, j := range p.CD.Jobs {
		needs[j.ID] = strings.Join(j.Needs, ",")
	}
	wantNeeds := map[string]string{"release": "", "deploy-qa": "release", "deploy-uat": "release,deploy-qa", "deploy-prod": "release,deploy-uat"}
	if fmt.Sprint(needs) != fmt.Sprint(wantNeeds) {
		t.Errorf("CD needs %v, want %v", needs, wantNeeds)
	}
	// Branches of environments with required reviewers are locked to the
	// deploy App: those jobs mint its token and do not get contents: write.
	for _, j := range p.CD.Jobs {
		if j.ID == "release" {
			continue
		}
		hasApp := false
		for _, s := range j.Steps {
			hasApp = hasApp || s.Kind == engine.StepAppToken
		}
		wantLocked := j.ID == "deploy-uat" || j.ID == "deploy-prod"
		if hasApp != wantLocked || strings.Contains(strings.Join(j.Permissions, ","), "contents:write") == wantLocked {
			t.Errorf("%s: app token %v, permissions %v; locked should be %v", j.ID, hasApp, j.Permissions, wantLocked)
		}
	}
	for _, j := range p.Jobs {
		if j.ID == "promote" && strings.Join(j.Needs, ",") != "push-candidate,deploy-dev" {
			t.Errorf("promote needs %v", j.Needs)
		}
	}
}

// Every generated shell script passes shellcheck as POSIX sh (skipped where
// shellcheck is not installed; GitHub's runners have it).
func TestGeneratedScriptsShellcheck(t *testing.T) {
	sc, err := exec.LookPath("shellcheck")
	if err != nil {
		t.Skip("shellcheck not installed")
	}
	var scripts []string
	err = filepath.WalkDir(filepath.Join("..", "testdata", "cases"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".sh") && strings.Contains(filepath.ToSlash(path), "/golden/files/") {
			scripts = append(scripts, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) == 0 {
		t.Fatal("no generated scripts found")
	}
	out, err := exec.Command(sc, append([]string{"-s", "sh", "-f", "gcc"}, scripts...)...).CombinedOutput()
	if err != nil {
		t.Errorf("shellcheck: %v\n%s", err, out)
	}
}

// Status reports the template set of the last apply and the generated files
// changed or deleted by hand since, for the Generate page.
func TestProjectStatus(t *testing.T) {
	cfg, err := os.ReadFile(filepath.Join(casesDir, "gha-java-ecs", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	files, err := generate(t, string(cfg)).WithSettings()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Apply(root, files, false); err != nil {
		t.Fatal(err)
	}
	c := catalog(t)
	p := engine.SavedProject{Dir: root}
	c.Status(&p)
	if p.TemplateSet != c.TemplateSet || p.Outdated || len(p.Edited)+len(p.Missing) != 0 {
		t.Fatalf("fresh: %+v", p)
	}
	lock, _, _ := engine.ReadLock(root)
	var gen []string
	for f := range lock.Files {
		gen = append(gen, f)
	}
	sort.Strings(gen)
	if err := os.WriteFile(filepath.Join(root, gen[0]), []byte("changed by hand\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, gen[1])); err != nil {
		t.Fatal(err)
	}
	c.Status(&p)
	if len(p.Edited) != 1 || p.Edited[0] != gen[0] || len(p.Missing) != 1 || p.Missing[0] != gen[1] {
		t.Fatalf("after edits: edited %v missing %v", p.Edited, p.Missing)
	}
}

// TestTrivyCachePerJob checks that the Trivy database cache sits in a folder
// owned by the one job on every CI system: never the agent's shared /tmp,
// where concurrent jobs of other projects could collide or plant a database.
func TestTrivyCachePerJob(t *testing.T) {
	want := map[string]string{
		".github/workflows/": `"${RUNNER_TEMP:-/tmp}/trivy-cache`, // RUNNER_TEMP is per job
		".gitlab/":           `"${CI_PROJECT_DIR}.tmp/trivy-cache`,
		".azure-pipelines/":  `"${AGENT_TEMPDIRECTORY}/trivy-cache`,
		".jenkins/":          `"${WORKSPACE_TMP}/trivy-cache`,
	}
	cases, err := os.ReadDir(casesDir)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, cs := range cases {
		if !cs.IsDir() {
			continue
		}
		cfg, err := os.ReadFile(filepath.Join(casesDir, cs.Name(), "config.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range generate(t, string(cfg)).Files {
			for prefix, path := range want {
				if !strings.HasPrefix(f.Path, prefix) {
					continue
				}
				for _, line := range strings.Split(string(f.Content), "\n") {
					if !strings.Contains(line, "trivy-cache") {
						continue
					}
					seen[prefix] = true
					if !strings.Contains(line, path) {
						t.Errorf("%s %s: Trivy cache outside the job's own folder (want %s):\n%s", cs.Name(), f.Path, path, line)
					}
				}
			}
		}
	}
	for prefix := range want {
		if !seen[prefix] {
			t.Errorf("no case renders a Trivy cache for %s", prefix)
		}
	}
}

// GitLab.com's registry from GitLab CI: the publish job logs in with its own
// CI_JOB_TOKEN, so no robot token is asked for. Found by a real run on
// gitlab.com (2026-12-08).
func TestGitLabRegistryJobToken(t *testing.T) {
	cfg := `
project: {name: orders}
ci: {system: gitlab-ci, repository: acme/orders}
language: {id: node}
cloud: {provider: aws, region: us-east-1}
registry: {type: oci, host: registry.gitlab.com, repository: acme/orders}
deploy: {target: none}
`
	r := generate(t, cfg)
	if r.Pipeline.RegistryLogin != "gitlab-job-token" {
		t.Fatalf("login %q, want gitlab-job-token", r.Pipeline.RegistryLogin)
	}
	for _, s := range r.Pipeline.Secrets {
		if strings.Contains(s.Name, "REGISTRY") {
			t.Errorf("asks for registry secret %s", s.Name)
		}
	}
	for _, f := range r.Files {
		if f.Path != ".gitlab/gpstudio-ci.yml" {
			continue
		}
		c := string(f.Content)
		if !strings.Contains(c, `docker login --username "$CI_REGISTRY_USER" --password-stdin registry.gitlab.com`) {
			t.Errorf("no job-token registry login:\n%s", c)
		}
		if strings.Contains(c, "REGISTRY_PASSWORD\"") && !strings.Contains(c, "$CI_REGISTRY_PASSWORD") {
			t.Errorf("robot-account login still rendered")
		}
	}
}

// HOME must not be a GitLab job variable: the runner applies job variables to
// its own Git checkout too, which then fails ("could not lock config file
// .git/<cmd>-home/.gitconfig"). Found by a real run on gitlab.com (2026-12-08).
func TestGitLabHomeNotAJobVariable(t *testing.T) {
	cases, err := os.ReadDir(casesDir)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, cs := range cases {
		cfg, err := os.ReadFile(filepath.Join(casesDir, cs.Name(), "config.yaml"))
		if err != nil {
			continue
		}
		for _, f := range generate(t, string(cfg)).Files {
			if !strings.HasPrefix(f.Path, ".gitlab/") {
				continue
			}
			for _, line := range strings.Split(string(f.Content), "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "HOME:") {
					t.Errorf("%s %s: HOME set as a job variable: %s", cs.Name(), f.Path, line)
				}
				if strings.Contains(line, `rm -rf "$HOME"`) {
					t.Errorf("%s %s: after_script removes $HOME, which is the image's own home there", cs.Name(), f.Path)
				}
				seen = seen || strings.Contains(line, `export HOME="$CI_PROJECT_DIR/.git/`)
			}
		}
	}
	if !seen {
		t.Error("no case sets the job HOME in before_script")
	}
}
