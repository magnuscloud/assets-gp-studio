package engine_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// gitlabSchemaPath is GitLab's own JSON Schema for .gitlab-ci.yml (MIT),
// copied from gitlab-org/gitlab app/assets/javascripts/editor/schema/ci.json
// on 2026-12-06, so the test runs offline.
const gitlabSchemaPath = "../testdata/schemas/gitlab-ci.json"

// gitlabResults generates every GitLab golden case, plus combinations of
// languages, registries, signing and deploy targets.
func gitlabResults(t *testing.T) map[string]*engine.Result {
	t.Helper()
	out := map[string]*engine.Result{}
	cases, _ := os.ReadDir(casesDir)
	for _, cs := range cases {
		cfg, _ := os.ReadFile(filepath.Join(casesDir, cs.Name(), "config.yaml"))
		if strings.Contains(string(cfg), "system: gitlab-ci") {
			out[cs.Name()] = generate(t, string(cfg))
		}
	}
	if len(out) == 0 {
		t.Fatal("no GitLab golden cases")
	}
	for _, lang := range []string{"java-maven", "node"} {
		for _, reg := range []string{"ecr", "harbor", "oci"} {
			for _, deploy := range []string{"none", "ecs"} {
				if deploy == "ecs" && reg != "ecr" {
					continue
				}
				host := ""
				if reg != "ecr" {
					host = ", host: registry.example.com"
				}
				cfg := fmt.Sprintf("project: {name: combo}\nci: {system: gitlab-ci, repository: group/sub/combo}\nlanguage: {id: %s}\n"+
					"cloud: {provider: aws, region: eu-west-1}\nregistry: {type: %s%s, repository: team/combo}\n"+
					"deploy: {target: %s}\n", lang, reg, host, deploy)
				out[lang+"/"+reg+"/"+deploy] = generate(t, cfg)
			}
		}
	}
	return out
}

// gitlabPipeline returns the generated pipeline file, parsed.
func gitlabPipeline(t *testing.T, r *engine.Result) (map[string]any, []byte) {
	t.Helper()
	for _, f := range r.Files {
		if f.Path == ".gitlab/gpstudio-ci.yml" {
			var doc map[string]any
			if err := yaml.Unmarshal(f.Content, &doc); err != nil {
				t.Fatalf("%s: %v", f.Path, err)
			}
			return doc, f.Content
		}
	}
	t.Fatal("no .gitlab/gpstudio-ci.yml generated")
	return nil, nil
}

// Every generated GitLab file passes GitLab's own schema.
func TestGitLabSchema(t *testing.T) {
	b, err := os.ReadFile(gitlabSchemaPath)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("https://gitlab.com/.gitlab-ci.yml", doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile("https://gitlab.com/.gitlab-ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	for name, r := range gitlabResults(t) {
		for _, f := range r.Files {
			if f.Path != ".gitlab-ci.yml" && !strings.HasPrefix(f.Path, ".gitlab/") {
				continue
			}
			var v any
			if err := yaml.Unmarshal(f.Content, &v); err != nil {
				t.Fatalf("%s %s: %v", name, f.Path, err)
			}
			// Through JSON, so the validator sees plain JSON types.
			j, _ := json.Marshal(v)
			inst, _ := jsonschema.UnmarshalJSON(strings.NewReader(string(j)))
			if err := sch.Validate(inst); err != nil {
				t.Errorf("%s %s: %v", name, f.Path, err)
			}
		}
	}
}

// glKeywords are top-level keys of a pipeline file that are not jobs.
var glKeywords = map[string]bool{"workflow": true, "stages": true, "variables": true, "include": true, "default": true,
	"image": true, "services": true, "cache": true, "before_script": true, "after_script": true}

// glCond evaluates the rule expressions the template writes: conditions
// joined by &&, each `$VAR == "value"` or `$VAR` (set and not empty).
func glCond(t *testing.T, expr string, vars map[string]string) bool {
	for _, c := range strings.Split(expr, "&&") {
		c = strings.TrimSpace(c)
		if name, val, ok := strings.Cut(c, "=="); ok {
			name, val = strings.TrimPrefix(strings.TrimSpace(name), "$"), strings.Trim(strings.TrimSpace(val), `"`)
			if vars[name] != val {
				return false
			}
			continue
		}
		if !strings.HasPrefix(c, "$") || strings.ContainsAny(c, " !=|") {
			t.Fatalf("unexpected rule expression %q", c)
		}
		if vars[strings.TrimPrefix(c, "$")] == "" {
			return false
		}
	}
	return true
}

// glRuns reports whether a job (or the workflow) runs, and how ("on_success",
// "manual"), for the given pipeline variables.
func glRuns(t *testing.T, rules []any, vars map[string]string) (bool, string) {
	if rules == nil {
		return true, "on_success"
	}
	for _, r := range rules {
		m := r.(map[string]any)
		cond, _ := m["if"].(string)
		if cond != "" && !glCond(t, cond, vars) {
			continue
		}
		when, _ := m["when"].(string)
		if when == "never" {
			return false, ""
		}
		if when == "" {
			when = "on_success"
		}
		return true, when
	}
	return false, ""
}

// The pipeline is well formed and runs the right jobs for each kind of
// pipeline: merge requests build and scan only, pushes to the default branch
// also publish (and deploy), a pipeline run by hand with a release image runs
// CD only, and every job's needs are in the same pipeline.
func TestGitLabPipeline(t *testing.T) {
	for name, r := range gitlabResults(t) {
		doc, raw := gitlabPipeline(t, r)
		if strings.Contains(string(raw), "${{") || strings.Contains(string(raw), "GITHUB_") {
			t.Errorf("%s: GitHub Actions syntax in the GitLab pipeline", name)
		}
		stageIdx := map[string]int{}
		for i, s := range doc["stages"].([]any) {
			stageIdx[s.(string)] = i
		}
		jobs := map[string]map[string]any{}
		for k, v := range doc {
			if !glKeywords[k] && !strings.HasPrefix(k, ".") {
				jobs[k] = v.(map[string]any)
			}
		}
		branch := r.Pipeline.DefaultBranch
		cd := r.Pipeline.CD != nil
		input, build, candidate := "image", "build-image", "push-candidate"
		if r.Pipeline.Zip {
			input, build, candidate = r.Pipeline.CD.Input, "package-scan", "upload-candidate"
		}
		ciJobs := []string{"build", "code-scan", build}
		if r.Pipeline.Zip {
			ciJobs = append(ciJobs, "package")
		}
		kinds := map[string]map[string]string{
			"merge request": {"CI_PIPELINE_SOURCE": "merge_request_event", "CI_MERGE_REQUEST_TARGET_BRANCH_NAME": branch},
			"push":          {"CI_PIPELINE_SOURCE": "push", "CI_COMMIT_BRANCH": branch},
			"push, other":   {"CI_PIPELINE_SOURCE": "push", "CI_COMMIT_BRANCH": "feature"},
			"by hand":       {"CI_PIPELINE_SOURCE": "web", "CI_COMMIT_BRANCH": branch},
			"rollback":      {"CI_PIPELINE_SOURCE": "web", "CI_COMMIT_BRANCH": branch, "GPSTUDIO_RELEASE_" + strings.ToUpper(input): "x@sha256:1"},
		}
		for kind, vars := range kinds {
			if kind == "rollback" && !cd {
				continue // no CD: nothing reads the release image
			}
			wf, _ := doc["workflow"].(map[string]any)
			if ok, _ := glRuns(t, wf["rules"].([]any), vars); !ok {
				if kind != "push, other" {
					t.Errorf("%s: no pipeline for %s", name, kind)
				}
				continue
			}
			if kind == "push, other" {
				t.Errorf("%s: pipeline for a push to another branch", name)
			}
			running := map[string]string{}
			for id, j := range jobs {
				rules, _ := j["rules"].([]any)
				if ok, when := glRuns(t, rules, vars); ok {
					running[id] = when
				}
			}
			for id := range running {
				j := jobs[id]
				_, hasToken := j["id_tokens"]
				if hasToken && kind == "merge request" {
					t.Errorf("%s: job %s gets a cloud ID token in merge request pipelines", name, id)
				}
				if kind == "rollback" && slices.Contains(append(ciJobs, "publish", candidate, "promote"), id) {
					t.Errorf("%s: job %s runs in a CD pipeline started by hand", name, id)
				}
				needs, _ := j["needs"].([]any)
				for _, n := range needs {
					m := n.(map[string]any)
					dep := m["job"].(string)
					if _, ok := jobs[dep]; !ok {
						t.Fatalf("%s: job %s needs unknown job %s", name, id, dep)
					}
					if stageIdx[jobs[dep]["stage"].(string)] > stageIdx[j["stage"].(string)] {
						t.Errorf("%s: job %s needs %s from a later stage", name, id, dep)
					}
					if _, ok := running[dep]; !ok && m["optional"] != true {
						t.Errorf("%s (%s): job %s needs %s, which is not in the pipeline", name, kind, id, dep)
					}
				}
			}
			want := slices.Clone(ciJobs)
			switch {
			case kind == "push" && cd:
				want = append(want, candidate, "promote", "release")
			case kind == "push":
				want = append(want, "publish")
			case kind == "rollback" && cd:
				want = []string{"release"}
			}
			for _, w := range want {
				if _, ok := running[w]; !ok {
					t.Errorf("%s (%s): job %s does not run", name, kind, w)
				}
			}
			if kind == "merge request" && len(running) != len(ciJobs) {
				t.Errorf("%s: merge requests run %v, want the build and scans only", name, running)
			}
			if cd && (kind == "push" || kind == "rollback") {
				for _, e := range r.Pipeline.CD.Environments {
					when, ok := running["deploy-"+e.Name]
					if kind == "rollback" && e.Pipeline == "CI" {
						if ok {
							t.Errorf("%s: rollback deploys the candidate environment %s", name, e.Name)
						}
						continue
					}
					if !ok {
						t.Errorf("%s (%s): no deploy to %s", name, kind, e.Name)
					} else if (when == "manual") != e.Approval {
						t.Errorf("%s: deploy to %s is %s, approval %v", name, e.Name, when, e.Approval)
					}
				}
			}
		}
		for id, j := range jobs {
			if env, ok := j["environment"].(map[string]any); ok {
				if j["resource_group"] != "deploy-"+env["name"].(string) {
					t.Errorf("%s: deploy job %s has no resource group for its environment", name, id)
				}
			}
			if j["when"] == "manual" || slices.ContainsFunc(asList(j["rules"]), func(r any) bool { return r.(map[string]any)["when"] == "manual" }) {
				if j["allow_failure"] != false {
					t.Errorf("%s: manual job %s does not block the pipeline", name, id)
				}
			}
		}
	}
}

func asList(v any) []any { l, _ := v.([]any); return l }

// Kubernetes (GitOps) deploys are not available on GitLab yet.
func TestGitLabRefusesGitOps(t *testing.T) {
	raw, _ := engine.ParseConfig([]byte("project: {name: kk}\nci: {system: gitlab-ci}\nlanguage: {id: node}\ncloud: {provider: aws}\nregistry: {type: ecr}\ndeploy: {target: kubernetes}\n"))
	_, err := catalog(t).Generate(raw)
	if err == nil || !strings.Contains(err.Error(), "deploy.target") {
		t.Fatalf("want a deploy.target error, got %v", err)
	}
}

// Every script block of the GitLab pipeline is valid POSIX shell.
func TestGitLabScriptsParse(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("no POSIX sh")
	}
	for name, r := range gitlabResults(t) {
		doc, _ := gitlabPipeline(t, r)
		for id, v := range doc {
			j, ok := v.(map[string]any)
			if !ok {
				continue
			}
			for _, key := range []string{"before_script", "script", "after_script"} {
				for i, item := range asList(j[key]) {
					cmd := exec.Command(sh, "-n")
					cmd.Stdin = strings.NewReader(item.(string))
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Errorf("%s: %s %s[%d]: %v\n%s", name, id, key, i, err, out)
					}
				}
			}
		}
	}
}
