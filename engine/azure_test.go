package engine_test

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// azureSchemaPath is Microsoft's JSON Schema for Azure Pipelines YAML (MIT),
// gzipped (see testdata/schemas/README.md).
const azureSchemaPath = "../testdata/schemas/azure-pipelines.json.gz"

const azurePipelinePath = ".azure-pipelines/gpstudio-ci.yml"

// azureResults generates every Azure DevOps golden case, plus combinations
// of languages, registries and deploy targets.
func azureResults(t *testing.T) map[string]*engine.Result {
	t.Helper()
	out := map[string]*engine.Result{}
	cases, _ := os.ReadDir(casesDir)
	for _, cs := range cases {
		cfg, _ := os.ReadFile(filepath.Join(casesDir, cs.Name(), "config.yaml"))
		if strings.Contains(string(cfg), "system: azure-devops") {
			out[cs.Name()] = generate(t, string(cfg))
		}
	}
	if len(out) == 0 {
		t.Fatal("no Azure DevOps golden cases")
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
				cfg := fmt.Sprintf("project: {name: combo}\nci: {system: azure-devops, repository: org/proj}\nlanguage: {id: %s}\n"+
					"cloud: {provider: aws, region: eu-west-1}\nregistry: {type: %s%s, repository: team/combo}\n"+
					"deploy: {target: %s}\n", lang, reg, host, deploy)
				out[lang+"/"+reg+"/"+deploy] = generate(t, cfg)
			}
		}
	}
	return out
}

// azDoc returns the generated pipeline, parsed, and its text.
func azDoc(t *testing.T, r *engine.Result) (map[string]any, string) {
	t.Helper()
	for _, f := range r.Files {
		if f.Path == azurePipelinePath {
			var doc map[string]any
			if err := yaml.Unmarshal(f.Content, &doc); err != nil {
				t.Fatalf("%s: %v", f.Path, err)
			}
			return doc, string(f.Content)
		}
	}
	t.Fatal("no " + azurePipelinePath)
	return nil, ""
}

// azStage is a parsed stage with its one job.
type azStage struct {
	Name, Condition string
	DependsOn       []string
	Job             map[string]any
	JobName         string
	Deployment      bool
	Steps           []map[string]any
}

func azStages(t *testing.T, doc map[string]any) []azStage {
	t.Helper()
	var out []azStage
	for _, s := range asList(doc["stages"]) {
		m := s.(map[string]any)
		st := azStage{Name: m["stage"].(string)}
		st.Condition, _ = m["condition"].(string)
		for _, d := range asList(m["dependsOn"]) {
			st.DependsOn = append(st.DependsOn, d.(string))
		}
		jobs := asList(m["jobs"])
		if len(jobs) != 1 {
			t.Fatalf("stage %s: %d jobs, want 1", st.Name, len(jobs))
		}
		st.Job = jobs[0].(map[string]any)
		steps := st.Job["steps"]
		if n, ok := st.Job["deployment"].(string); ok {
			st.JobName, st.Deployment = n, true
			steps = st.Job["strategy"].(map[string]any)["runOnce"].(map[string]any)["deploy"].(map[string]any)["steps"]
		} else {
			st.JobName = st.Job["job"].(string)
		}
		for _, x := range asList(steps) {
			st.Steps = append(st.Steps, x.(map[string]any))
		}
		out = append(out, st)
	}
	return out
}

// awsShellInputs are the inputs of the AWS Toolkit's AWSShellScript@1 task
// (aws/aws-toolkit-azure-devops, src/tasks/AWSShellScript/task.json).
var awsShellInputs = []string{"awsCredentials", "regionName", "arguments", "scriptType", "filePath", "inlineScript",
	"disableAutoCwd", "workingDirectory", "failOnStandardError"}

// azureCLIInputs are the inputs of AzureCLI@2 (Microsoft's schema; its
// boolean inputs fail there once every scalar is a string, so the task is
// checked here like AWSShellScript).
var azureCLIInputs = []string{"azureSubscription", "scriptType", "scriptLocation", "scriptPath", "inlineScript", "arguments",
	"addSpnToEnvironment", "useGlobalConfig", "workingDirectory", "failOnStandardError", "visibleAzLogin", "keepAzSessionActive"}

// stepScript is the shell script of a bash, AWSShellScript or AzureCLI step.
func stepScript(s map[string]any) (string, bool) {
	if b, ok := s["bash"].(string); ok {
		return b, true
	}
	if s["task"] == "AWSShellScript@1" || s["task"] == "AzureCLI@2" {
		in := s["inputs"].(map[string]any)
		return in["inlineScript"].(string), true
	}
	return "", false
}

// Every generated Azure DevOps file passes Microsoft's schema. AWS Toolkit
// tasks are not in it: their inputs are checked here, then they are
// validated as bash steps.
func TestAzureSchema(t *testing.T) {
	f, err := os.Open(azureSchemaPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	sdoc, err := jsonschema.UnmarshalJSON(strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("https://example.com/azure-pipelines.json", sdoc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile("https://example.com/azure-pipelines.json")
	if err != nil {
		t.Fatal(err)
	}
	for name, r := range azureResults(t) {
		doc, _ := azDoc(t, r)
		for _, st := range azStages(t, doc) {
			for _, s := range st.Steps {
				if s["task"] == "AzureCLI@2" {
					in := s["inputs"].(map[string]any)
					for k := range in {
						if !slices.Contains(azureCLIInputs, k) {
							t.Errorf("%s: %s: AzureCLI input %q does not exist", name, st.Name, k)
						}
					}
					if in["azureSubscription"] == nil || in["scriptType"] != "bash" || in["scriptLocation"] != "inlineScript" || in["inlineScript"] == nil {
						t.Errorf("%s: %s: AzureCLI needs azureSubscription and an inline bash script", name, st.Name)
					}
					if v, ok := in["addSpnToEnvironment"]; ok && v != true {
						t.Errorf("%s: %s: addSpnToEnvironment must be true or absent", name, st.Name)
					}
					s["bash"] = in["inlineScript"]
					delete(s, "task")
					delete(s, "inputs")
					continue
				}
				if s["task"] != "AWSShellScript@1" {
					continue
				}
				in := s["inputs"].(map[string]any)
				for k := range in {
					if !slices.Contains(awsShellInputs, k) {
						t.Errorf("%s: %s: AWSShellScript input %q does not exist", name, st.Name, k)
					}
				}
				if in["awsCredentials"] == nil || in["regionName"] == nil || in["scriptType"] != "inline" || in["inlineScript"] == nil {
					t.Errorf("%s: %s: AWSShellScript needs awsCredentials, regionName and an inline script", name, st.Name)
				}
				if l := len(in["inlineScript"].(string)); l > 5000 {
					t.Errorf("%s: %s: inline script of %d characters (the task allows 5000)", name, st.Name, l)
				}
				// Validate the rest as a bash step.
				s["bash"] = in["inlineScript"]
				delete(s, "task")
				delete(s, "inputs")
			}
		}
		// Azure Pipelines reads every scalar as a string, and so does its schema.
		j, _ := json.Marshal(azStrings(doc))
		inst, _ := jsonschema.UnmarshalJSON(strings.NewReader(string(j)))
		if err := sch.Validate(inst); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// azEval evaluates the condition expressions the template writes.
type azEval struct {
	toks      []string
	vars      map[string]string
	succeeded bool
}

var azTokRE = regexp.MustCompile(`'[^']*'|[A-Za-z_][A-Za-z0-9_.]*|[(),\[\]]`)

func (e *azEval) next() string { t := e.toks[0]; e.toks = e.toks[1:]; return t }

func (e *azEval) expr(t *testing.T) string {
	tok := e.next()
	if strings.HasPrefix(tok, "'") {
		return strings.Trim(tok, "'")
	}
	if tok == "variables" {
		e.next() // [
		name := strings.Trim(e.next(), "'")
		e.next() // ]
		return e.vars[name]
	}
	var args []string
	if e.next() != "(" {
		t.Fatalf("condition: want ( after %s", tok)
	}
	for e.toks[0] != ")" {
		args = append(args, e.expr(t))
		if e.toks[0] == "," {
			e.next()
		}
	}
	e.next()
	b := func(v bool) string {
		if v {
			return "True"
		}
		return "False"
	}
	switch tok {
	case "succeeded":
		return b(e.succeeded)
	case "and":
		return b(!slices.Contains(args, "False"))
	case "or":
		return b(slices.Contains(args, "True"))
	case "eq":
		return b(strings.EqualFold(args[0], args[1]))
	case "ne":
		return b(!strings.EqualFold(args[0], args[1]))
	case "in":
		return b(slices.Contains(args[1:], args[0]))
	}
	t.Fatalf("condition: unknown function %s", tok)
	return ""
}

func azCond(t *testing.T, cond string, vars map[string]string, succeeded bool) bool {
	if cond == "" {
		cond = "succeeded()"
	}
	cond, _, _ = strings.Cut(cond, " #")
	e := &azEval{toks: azTokRE.FindAllString(cond, -1), vars: vars, succeeded: succeeded}
	return e.expr(t) == "True"
}

var azOutRE = regexp.MustCompile(`^\$\[ stageDependencies\.(\w+)\.(\w+)\.outputs\['([\w.]+)\.(\w+)'\] \]$`)

// The pipeline is well formed and runs the right stages for each kind of
// run: pull requests build and scan only, pushes to the default branch also
// publish (and deploy), a run by hand with a release image runs CD only.
// Every output and artifact a stage reads comes from a stage it depends on.
func TestAzurePipeline(t *testing.T) {
	for name, r := range azureResults(t) {
		doc, raw := azDoc(t, r)
		for _, bad := range []string{"${{ github", "GITHUB_", "$CI_", "secrets."} {
			if strings.Contains(raw, bad) {
				t.Errorf("%s: %q in the Azure pipeline", name, bad)
			}
		}
		stages := azStages(t, doc)
		byName := map[string]azStage{}
		published := map[string]string{} // artifact -> stage
		for _, st := range stages {
			if _, dup := byName[st.Name]; dup {
				t.Errorf("%s: stage %s twice", name, st.Name)
			}
			for _, d := range st.DependsOn {
				if _, ok := byName[d]; !ok {
					t.Errorf("%s: %s depends on %s, which is not an earlier stage", name, st.Name, d)
				}
			}
			// Outputs read through stageDependencies.
			for _, v := range asList(st.Job["variables"]) {
				m, ok := v.(map[string]any)
				if !ok {
					continue
				}
				val, _ := m["value"].(string)
				if !strings.Contains(val, "stageDependencies") {
					continue
				}
				g := azOutRE.FindStringSubmatch(val)
				if g == nil {
					t.Errorf("%s: %s: odd output reference %s", name, st.Name, val)
					continue
				}
				src, ok := byName[g[1]]
				if !ok || !slices.Contains(st.DependsOn, g[1]) || src.JobName != g[2] {
					t.Errorf("%s: %s reads %s, not from a stage it depends on", name, st.Name, val)
					continue
				}
				step := g[3]
				if src.Deployment {
					step = strings.TrimPrefix(step, src.JobName+".")
				}
				found := false
				for _, s := range src.Steps {
					sc, _ := stepScript(s)
					if s["name"] == step && strings.Contains(sc, "##vso[task.setvariable variable="+g[4]+";isOutput=true]") {
						found = true
					}
				}
				if !found {
					t.Errorf("%s: %s reads %s, which no step sets", name, st.Name, val)
				}
			}
			for i, s := range st.Steps {
				if a, ok := s["artifact"].(string); ok && s["publish"] != nil {
					published[a] = st.Name
				}
				if s["task"] == "DownloadPipelineArtifact@2" {
					a := s["inputs"].(map[string]any)["artifactName"].(string)
					src, ok := published[a]
					if !ok || !slices.Contains(st.DependsOn, src) {
						t.Errorf("%s: %s downloads %s, not published by a stage it depends on", name, st.Name, a)
					}
				}
				if st.Deployment && i == 0 && s["download"] != "none" {
					t.Errorf("%s: deployment %s must start with download: none", name, st.Name)
				}
				if s["task"] == "AWSShellScript@1" {
					conn := s["inputs"].(map[string]any)["awsCredentials"].(string)
					want := engine.CloudConnection("")
					if env, ok := st.Job["environment"].(string); ok {
						want = engine.CloudConnection(env)
					}
					if conn != want {
						t.Errorf("%s: %s uses service connection %s, want %s", name, st.Name, conn, want)
					}
				}
			}
			if st.Deployment {
				env, _ := st.Job["environment"].(string)
				if env == "" || !slices.ContainsFunc(asList(st.Job["variables"]), func(v any) bool {
					m, _ := v.(map[string]any)
					return m["group"] == "gpstudio-"+env
				}) {
					t.Errorf("%s: deployment %s needs its environment and variable group", name, st.Name)
				}
			}
			byName[st.Name] = st
		}

		// Which stages run, for each kind of run.
		branch := "refs/heads/" + r.Pipeline.DefaultBranch
		cd := r.Pipeline.CD != nil
		kinds := map[string]map[string]string{
			"pull request": {"Build.Reason": "PullRequest", "Build.SourceBranch": "refs/pull/7/merge", "GPSTUDIO_BY_HAND": "False"},
			"push":         {"Build.Reason": "IndividualCI", "Build.SourceBranch": branch, "GPSTUDIO_BY_HAND": "False"},
			"push, other":  {"Build.Reason": "IndividualCI", "Build.SourceBranch": "refs/heads/feature", "GPSTUDIO_BY_HAND": "False"},
			"by hand":      {"Build.Reason": "Manual", "Build.SourceBranch": branch, "GPSTUDIO_BY_HAND": "False"},
			"rollback":     {"Build.Reason": "Manual", "Build.SourceBranch": branch, "GPSTUDIO_BY_HAND": "True"},
		}
		cdJobs := map[string]bool{}
		if cd {
			for _, j := range r.Pipeline.CD.Jobs {
				cdJobs[strings.ReplaceAll(j.ID, "-", "_")] = true
			}
		}
		for kind, vars := range kinds {
			if kind == "rollback" && !cd {
				continue
			}
			ran := map[string]bool{}
			for _, st := range stages {
				ok := true
				for _, d := range st.DependsOn {
					ok = ok && ran[d]
				}
				ran[st.Name] = azCond(t, st.Condition, vars, ok)
			}
			for _, j := range r.Pipeline.AllJobs() {
				id := strings.ReplaceAll(j.ID, "-", "_")
				want := !cdJobs[id] && !j.PublishOnly
				switch kind {
				case "push":
					want = true
				case "rollback":
					want = cdJobs[id]
				}
				if ran[id] != want {
					t.Errorf("%s: %s: stage %s runs=%v, want %v", name, kind, id, ran[id], want)
				}
			}
		}
	}
}

// Every shell script parses with bash.
func TestAzureScriptsParse(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("no bash")
	}
	for name, r := range azureResults(t) {
		doc, _ := azDoc(t, r)
		for _, st := range azStages(t, doc) {
			for i, s := range st.Steps {
				sc, ok := stepScript(s)
				if !ok {
					continue
				}
				if strings.Contains(sc, "${{") || strings.Contains(sc, "$[") {
					t.Errorf("%s: %s step %d: template expression in a script", name, st.Name, i)
				}
				cmd := exec.Command(bash, "-n")
				cmd.Stdin = strings.NewReader(sc)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("%s: %s step %d: %v\n%s", name, st.Name, i, err, out)
				}
			}
		}
	}
}

// azStrings turns every scalar into a string, as Azure Pipelines reads them.
func azStrings(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			out[k] = azStrings(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = azStrings(e)
		}
		return out
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}
