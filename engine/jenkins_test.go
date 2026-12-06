package engine_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/magnuscloud/assets-gp-studio/engine"
)

const jenkinsfilePath = ".jenkins/gpstudio.Jenkinsfile"

// jenkinsResults generates every Jenkins golden case, plus combinations of
// languages, registries and deploy targets.
func jenkinsResults(t *testing.T) map[string]*engine.Result {
	t.Helper()
	out := map[string]*engine.Result{}
	cases, _ := os.ReadDir(casesDir)
	for _, cs := range cases {
		cfg, _ := os.ReadFile(filepath.Join(casesDir, cs.Name(), "config.yaml"))
		if strings.Contains(string(cfg), "system: jenkins") {
			out[cs.Name()] = generate(t, string(cfg))
		}
	}
	if len(out) == 0 {
		t.Fatal("no Jenkins golden cases")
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
				cfg := fmt.Sprintf("project: {name: combo}\nci: {system: jenkins, repository: team/combo, jenkins_url: https://ci.example.com}\nlanguage: {id: %s}\n"+
					"cloud: {provider: aws, region: eu-west-1}\nregistry: {type: %s%s, repository: team/combo}\n"+
					"deploy: {target: %s}\n", lang, reg, host, deploy)
				out[lang+"/"+reg+"/"+deploy] = generate(t, cfg)
			}
		}
	}
	return out
}

func jenkinsfile(t *testing.T, r *engine.Result) string {
	t.Helper()
	for _, f := range r.Files {
		if f.Path == jenkinsfilePath {
			return string(f.Content)
		}
	}
	t.Fatal("no " + jenkinsfilePath)
	return ""
}

// groovyScan walks Groovy source: it returns the ”' strings (unescaped as
// Groovy reads them) and fails on unbalanced braces or parentheses outside
// strings and comments.
func groovyScan(t *testing.T, name, src string) []string {
	t.Helper()
	var scripts []string
	var stack []byte
	pairs := map[byte]byte{'}': '{', ')': '(', ']': '['}
	for i := 0; i < len(src); i++ {
		switch {
		case strings.HasPrefix(src[i:], "'''"):
			end := strings.Index(src[i+3:], "'''")
			if end < 0 {
				t.Fatalf("%s: unterminated ''' string", name)
			}
			raw := src[i+3 : i+3+end]
			scripts = append(scripts, strings.ReplaceAll(raw, `\\`, `\`))
			if strings.Contains(strings.ReplaceAll(raw, `\\`, ""), `\`) {
				t.Errorf("%s: a backslash in a ''' string is not escaped", name)
			}
			i += 3 + end + 2
		case src[i] == '\'':
			j := i + 1
			for ; j < len(src) && src[j] != '\''; j++ {
				if src[j] == '\\' {
					j++
				}
				if src[j] == '\n' {
					t.Fatalf("%s: unterminated string at %d", name, i)
				}
			}
			i = j
		case src[i] == '"':
			j := i + 1
			for ; j < len(src) && src[j] != '"'; j++ {
				if src[j] == '\\' {
					j++
				}
			}
			i = j
		case strings.HasPrefix(src[i:], "//"):
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case strings.ContainsRune("{([", rune(src[i])):
			stack = append(stack, src[i])
		case strings.ContainsRune("})]", rune(src[i])):
			if len(stack) == 0 || stack[len(stack)-1] != pairs[src[i]] {
				t.Fatalf("%s: unbalanced %c at byte %d", name, src[i], i)
			}
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) != 0 {
		t.Fatalf("%s: %d unclosed brackets", name, len(stack))
	}
	return scripts
}

var (
	jkStageRE   = regexp.MustCompile(`(?m)^\s*stage\('((?:[^'\\]|\\.)*)'\)`)
	jkSetOutRE  = regexp.MustCompile(`env\.(GPSTUDIO_OUT_\w+) = readFile`)
	jkUseOutRE  = regexp.MustCompile(`\$\{env\.(GPSTUDIO_OUT_\w+)`)
	jkStashRE   = regexp.MustCompile(`stash name: '([^']+)'`)
	jkUnstashRE = regexp.MustCompile(`unstash '([^']+)'`)
	jkCredRE    = regexp.MustCompile(`credentialsId: '([^']+)'`)
)

// The Jenkinsfile is well formed: balanced, every shell script parses, stage
// names are unique, every output and stash is produced before it is read,
// every credential it binds is one NEXT_STEPS asks for, and CD stages run
// on the default branch only.
func TestJenkinsfile(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("no bash")
	}
	for name, r := range jenkinsResults(t) {
		src := jenkinsfile(t, r)
		for _, bad := range []string{"${{", "GITHUB_", "$CI_", "##vso"} {
			if strings.Contains(src, bad) {
				t.Errorf("%s: %q in the Jenkinsfile", name, bad)
			}
		}
		scripts := groovyScan(t, name, src)
		if len(scripts) < 5 {
			t.Fatalf("%s: found %d scripts", name, len(scripts))
		}
		for i, sc := range scripts {
			if !strings.HasPrefix(sc, "#!/bin/bash\n") {
				t.Errorf("%s: script %d does not start with #!/bin/bash", name, i)
			}
			cmd := exec.Command(bash, "-n")
			cmd.Stdin = strings.NewReader(sc)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s: script %d: %v\n%s\n%s", name, i, err, out, sc)
			}
		}
		var stages []string
		for _, m := range jkStageRE.FindAllStringSubmatch(src, -1) {
			if slices.Contains(stages, m[1]) {
				t.Errorf("%s: stage %q twice", name, m[1])
			}
			stages = append(stages, m[1])
		}
		set := map[string]int{}
		for _, m := range jkSetOutRE.FindAllStringSubmatchIndex(src, -1) {
			set[src[m[2]:m[3]]] = m[0]
		}
		for _, m := range jkUseOutRE.FindAllStringSubmatchIndex(src, -1) {
			v := src[m[2]:m[3]]
			if at, ok := set[v]; !ok || at > m[0] {
				t.Errorf("%s: %s is read before any stage sets it", name, v)
			}
		}
		stashed := map[string]int{}
		for _, m := range jkStashRE.FindAllStringSubmatchIndex(src, -1) {
			stashed[src[m[2]:m[3]]] = m[0]
		}
		for _, m := range jkUnstashRE.FindAllStringSubmatchIndex(src, -1) {
			if at, ok := stashed[src[m[2]:m[3]]]; !ok || at > m[0] {
				t.Errorf("%s: unstash %s before any stash", name, src[m[2]:m[3]])
			}
		}
		var next string
		for _, f := range r.Files {
			if f.Path == ".gpstudio/NEXT_STEPS.md" {
				next = string(f.Content)
			}
		}
		for _, m := range jkCredRE.FindAllStringSubmatch(src, -1) {
			if !strings.Contains(next, "`"+m[1]+"`") {
				t.Errorf("%s: credential %s is not in NEXT_STEPS", name, m[1])
			}
		}
		if r.Pipeline.CD != nil {
			if !strings.Contains(src, "expression { !params.RELEASE_"+strings.ToUpper(r.Pipeline.CD.Input)+"?.trim() }") {
				t.Errorf("%s: the CI stage must skip in a CD build by hand", name)
			}
			for _, j := range r.Pipeline.CD.Jobs {
				i := strings.Index(src, "stage("+groovyQ(j.Name)+")")
				body := src[i:]
				if k := strings.Index(body[1:], "\n    stage("); k > 0 {
					body = body[:k]
				}
				if !strings.Contains(body, "branch '"+r.Pipeline.DefaultBranch+"'") {
					t.Errorf("%s: CD stage %q does not limit itself to the default branch", name, j.Name)
				}
				for _, e := range r.Pipeline.CD.Environments {
					if e.Name == j.Environment && e.Approval && !strings.Contains(body, "submitter 'gpstudio-"+e.Name+"-approvers'") {
						t.Errorf("%s: %q deploys without an approval", name, j.Name)
					}
				}
			}
		}
	}
}

func groovyQ(s string) string { return "'" + strings.ReplaceAll(s, "'", `\'`) + "'" }

// Kubernetes (GitOps) deploys are not on Jenkins yet: refused at
// deploy.target, not generated half-working.
func TestJenkinsRefusesGitOps(t *testing.T) {
	raw, _ := engine.ParseConfig([]byte("project: {name: kk}\nci: {system: jenkins}\nlanguage: {id: node}\ncloud: {provider: aws}\nregistry: {type: ecr}\ndeploy: {target: kubernetes}\n"))
	_, err := catalog(t).Generate(raw)
	if err == nil || !strings.Contains(err.Error(), "deploy.target") {
		t.Fatalf("want a deploy.target error, got %v", err)
	}
}
