// Package jenkins reads Jenkinsfiles (declarative pipelines, and the
// stages of scripted ones) into the observed model.
package jenkins

import (
	"path"
	"regexp"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
)

func init() { assess.Register(Reader{}) }

// Reader reads Jenkinsfiles.
type Reader struct{}

// Platform implements assess.Reader.
func (Reader) Platform() string { return "jenkins" }

// Title implements assess.Reader.
func (Reader) Title() string { return "Jenkins" }

// Files implements assess.Reader: Jenkinsfile, Jenkinsfile.*, *.Jenkinsfile
// anywhere, and Groovy files in .jenkins/ (the script path of a job is a
// Jenkins setting).
func (Reader) Files(repo *assess.Repository) []string {
	var out []string
	for _, f := range repo.Files() {
		base := path.Base(f)
		lower := strings.ToLower(base)
		switch {
		case lower == "jenkinsfile", strings.HasPrefix(lower, "jenkinsfile."), strings.HasSuffix(lower, ".jenkinsfile"):
			out = append(out, f)
		case strings.HasPrefix(f, ".jenkins/") && strings.HasSuffix(lower, ".groovy"):
			out = append(out, f)
		}
	}
	return out
}

// Read implements assess.Reader.
func (Reader) Read(repo *assess.Repository, files []string, o *assess.Observed) error {
	for _, f := range files {
		b, err := repo.ReadFile(f)
		if err != nil {
			o.Unresolved = append(o.Unresolved, assess.Ref{Ref: f, Pos: assess.Pos{File: f}, Why: "could not be read: " + err.Error()})
			continue
		}
		o.Files = append(o.Files, f)
		r := &reader{o: o, file: f, ids: map[string]int{}}
		r.read(parse(string(b)))
	}
	return nil
}

type reader struct {
	o    *assess.Observed
	file string
	p    *assess.Pipeline
	ids  map[string]int
	// approval from an input-only stage, for the next stage that deploys
	pendingApproval string
}

// scope is what a stage inherits from the stages around it.
type scope struct {
	noPR   bool
	images []assess.Image
	env    map[string]string
	lock   bool
}

func (r *reader) at(line int) assess.Pos { return assess.Pos{File: r.file, Line: line} }

func (r *reader) read(top []*call) {
	p := &assess.Pipeline{Platform: "jenkins", Pos: r.at(1), Name: r.file,
		// A multibranch job builds every branch and pull request.
		Triggers: []string{"pull_request", "push"}}
	r.p = p
	r.o.Pipelines = append(r.o.Pipelines, p)
	for _, c := range top {
		r.libraries(c)
	}
	var root *call
	for _, c := range top {
		if c.name == "pipeline" {
			root = c
		}
	}
	sc := scope{env: map[string]string{}}
	if root == nil { // scripted: node { stage('x') { ... } }
		r.sequence(top, sc, nil)
		return
	}
	if opts := root.child("options"); opts != nil {
		p.Concurrency = hasCall(opts.block, "disableConcurrentBuilds")
	}
	if tr := root.child("triggers"); tr != nil && (hasCall(tr.block, "cron") || hasCall(tr.block, "pollSCM")) {
		p.Triggers = append(p.Triggers, "schedule")
	}
	p.Env = environment(root.child("environment"))
	sc.images = r.agentImages(root.child("agent"))
	if st := root.child("stages"); st != nil {
		r.sequence(st.block, sc, nil)
	}
}

// libraries records shared libraries (code from outside the repository).
func (r *reader) libraries(c *call) {
	var refs []string
	switch c.name {
	case "@Library":
		for _, t := range c.args {
			if t.kind == tString {
				refs = append(refs, t.text)
			}
		}
	case "library":
		if v := c.str("identifier"); v != "" {
			refs = append(refs, v)
		} else if v := c.str(""); v != "" {
			refs = append(refs, v)
		}
	}
	for _, ref := range refs {
		_, ver, _ := strings.Cut(ref, "@")
		r.p.Includes = append(r.p.Includes, assess.Include{Ref: ref, Pos: r.at(c.line), Pinned: shaRE.MatchString(ver)})
		r.o.Unresolved = append(r.o.Unresolved, assess.Ref{Ref: ref, Pos: r.at(c.line), Why: "shared library: its steps are not visible"})
	}
	for _, x := range c.block {
		r.libraries(x)
	}
}

var shaRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

func hasCall(cs []*call, name string) bool {
	for _, c := range cs {
		if c.name == name {
			return true
		}
	}
	return false
}

func environment(c *call) map[string]string {
	out := map[string]string{}
	if c == nil {
		return out
	}
	for i, x := range c.block {
		// NAME = 'value', or NAME = credentials('id') (two statements here)
		if len(x.args) == 0 || x.args[0].text != "=" {
			continue
		}
		if len(x.args) == 1 && i+1 < len(c.block) {
			n := c.block[i+1]
			out[x.name] = n.name + "(" + n.argText() + ")"
			continue
		}
		var b strings.Builder
		for _, t := range x.args[1:] {
			b.WriteString(t.text)
		}
		out[x.name] = b.String()
	}
	return out
}

func (r *reader) agentImages(a *call) []assess.Image {
	if a == nil {
		return nil
	}
	var out []assess.Image
	for _, c := range a.block {
		if c.name != "docker" {
			continue
		}
		img := c.str("image")
		if img == "" {
			img = c.str("")
		}
		if img == "" {
			if ic := c.child("image"); ic != nil {
				img = ic.str("")
			}
		}
		if img != "" {
			out = append(out, assess.Image{Ref: img, Pos: r.at(c.line)})
		}
	}
	return out
}

// Conditions in when {} (or scripted if) that keep a stage off pull
// requests: a branch or tag, a trusted cause, or an expression on the branch.
var (
	branchExprRE = regexp.MustCompile(`(BRANCH_NAME|GIT_BRANCH|BRANCH)\s*==\s*['"][^'"*]+['"]|['"][^'"*]+['"]\s*==\s*(env\.)?(BRANCH_NAME|GIT_BRANCH)|TAG_NAME|buildingTag`)
)

func (r *reader) whenNoPR(w *call) bool {
	if w == nil {
		return false
	}
	return condNoPR(w.block, false)
}

// condNoPR: all (allOf, the default) or any (anyOf) of the conditions keep
// the stage off pull requests.
func condNoPR(cs []*call, anyOf bool) bool {
	found, all := false, true
	for _, c := range cs {
		var ok bool
		switch c.name {
		case "branch":
			v := c.str("")
			if v == "" {
				v = c.str("pattern")
			}
			ok = v != "" && v != "*" && v != "**" && v != ".*"
		case "buildingTag", "tag":
			ok = true
		case "triggeredBy":
			ok = strings.Contains(c.argText(), "Timer") || strings.Contains(c.argText(), "UserIdCause")
		case "expression":
			ok = branchExprRE.MatchString(blockText(c))
		case "allOf":
			ok = condNoPR(c.block, false)
		case "anyOf":
			ok = condNoPR(c.block, true)
		case "beforeAgent", "beforeInput", "beforeOptions":
			continue
		default:
			ok = false
		}
		if ok {
			found = true
		} else {
			all = false
		}
	}
	if anyOf {
		return all && found
	}
	return found
}

func blockText(c *call) string {
	var b strings.Builder
	var walk func(*call)
	walk = func(x *call) {
		b.WriteString(x.name + " " + x.argText() + "\n")
		for _, y := range x.block {
			walk(y)
		}
	}
	walk(c)
	return b.String()
}

var deployNameRE = regexp.MustCompile(`(?i)\bdeploy(?:ment)?(?:\s+(?:to|in|on))?\s+([A-Za-z][\w-]*)`)

// sequence reads stages that run one after the other; needs are the jobs
// that ran before. It returns the last jobs.
func (r *reader) sequence(cs []*call, sc scope, prev []string) []string {
	for _, c := range cs {
		switch {
		case c.name == "stage":
			prev = r.stage(c, sc, prev)
		case c.name == "parallel":
			var last []string
			for _, x := range c.block {
				if x.name == "stage" {
					last = append(last, r.stage(x, sc, prev)...)
				} else {
					last = append(last, r.sequence([]*call{x}, sc, prev)...)
				}
			}
			if len(last) > 0 {
				prev = last
			}
		case c.name == "if" && branchExprRE.MatchString(c.argText()):
			inner := sc
			inner.noPR = true
			prev = r.sequence(c.block, inner, prev)
		case c.name == "node" || c.name == "" || c.name == "timestamps" || c.name == "ansiColor" || c.name == "if" || c.name == "else" || c.name == "try" || c.name == "dir" || c.name == "withEnv":
			prev = r.sequence(c.block, sc, prev)
		case c.name == "docker.image" && len(c.block) == 0:
			// docker.image('x').inside { } parses as docker.image(x) then inside {}
		case c.name == "inside" || c.name == "docker.image":
			prev = r.sequence(c.block, sc, prev)
		}
	}
	return prev
}

func (r *reader) stage(c *call, outer scope, prev []string) []string {
	name := c.str("")
	sc := outer
	sc.env = map[string]string{}
	for k, v := range outer.env {
		sc.env[k] = v
	}
	if r.whenNoPR(c.child("when")) {
		sc.noPR = true
	}
	if imgs := r.agentImages(c.child("agent")); len(imgs) > 0 {
		sc.images = imgs
	}
	for k, v := range environment(c.child("environment")) {
		sc.env[k] = v
	}
	if opts := c.child("options"); opts != nil && hasCall(opts.block, "lock") {
		sc.lock = true
	}
	approval := ""
	hasInput := false
	if in := c.child("input"); in != nil {
		hasInput = true
		if sub := in.child("submitter"); sub != nil && sub.str("") != "" {
			approval = "input, approved by " + sub.str("")
		}
	}
	if st := c.child("stages"); st != nil {
		return r.sequence(st.block, sc, prev)
	}
	if par := c.child("parallel"); par != nil {
		return r.sequence([]*call{par}, sc, prev)
	}
	id := name
	if id == "" {
		id = "stage"
	}
	if n := r.ids[id]; n > 0 {
		r.ids[id] = n + 1
		id = id + " (" + itoa(n+1) + ")"
	} else {
		r.ids[id] = 1
	}
	j := &assess.Job{ID: id, Name: name, Pipeline: r.p, Pos: r.at(c.line), Needs: append([]string(nil), prev...),
		NoPR: sc.noPR, Env: sc.env, Images: sc.images, Concurrency: sc.lock}
	var body []*call
	if s := c.child("steps"); s != nil {
		body = s.block
	} else if c.child("when") == nil && c.child("agent") == nil {
		body = c.block // scripted stage: the closure is the steps
	}
	st := &stepReader{r: r, job: j}
	st.read(body, nil, 0)
	if post := c.child("post"); post != nil {
		for _, cond := range post.block {
			st.read(cond.block, nil, 0)
		}
	}
	if st.sawInput {
		hasInput = true
		if approval == "" {
			approval = st.input
		}
	}
	if m := deployNameRE.FindStringSubmatch(name); m != nil {
		j.Environment = strings.ToLower(m[1])
	}
	switch {
	case j.Environment != "" && approval != "":
		j.Approval = approval
	case j.Environment != "" && r.pendingApproval != "":
		j.Approval = r.pendingApproval
	}
	if j.Environment != "" {
		r.pendingApproval = ""
	} else if hasInput && len(j.Steps) == 0 {
		r.pendingApproval = approval
	}
	r.p.Jobs = append(r.p.Jobs, j)
	return []string{j.ID}
}

func itoa(i int) string {
	const digits = "0123456789"
	if i < 10 {
		return digits[i : i+1]
	}
	return itoa(i/10) + digits[i%10:i%10+1]
}

// builtin are pipeline steps and Groovy words that need no recognising.
var builtin = map[string]bool{
	"echo": true, "script": true, "dir": true, "timeout": true, "retry": true, "sleep": true, "deleteDir": true,
	"cleanWs": true, "checkout": true, "git": true, "stash": true, "unstash": true, "archiveArtifacts": true,
	"junit": true, "readFile": true, "writeFile": true, "fileExists": true, "error": true, "unstable": true,
	"catchError": true, "warnError": true, "withEnv": true, "withCredentials": true, "lock": true,
	"milestone": true, "build": true, "emailext": true, "mail": true, "slackSend": true, "publishHTML": true,
	"recordIssues": true, "jacoco": true, "waitUntil": true, "isUnix": true, "pwd": true, "tool": true,
	"withMaven": true, "withGradle": true, "nodejs": true, "configFileProvider": true, "sshagent": true,
	"wrap": true, "ansiColor": true, "timestamps": true, "step": true, "findFiles": true, "readJSON": true,
	"readYaml": true, "writeJSON": true, "writeYaml": true, "zip": true, "unzip": true, "httpRequest": true,
	"properties": true, "if": true, "else": true, "for": true, "while": true, "try": true, "catch": true,
	"finally": true, "def": true, "return": true, "println": true, "print": true, "input": true,
	"withAWS": true, "parallel": true, "node": true, "stage": true, "usernamePassword": true, "string": true,
	"file": true, "sshUserPrivateKey": true, "usernameColonPassword": true, "certificate": true, "new": true,
	"true": true, "false": true, "null": true, "in": true, "it": true, "env": true, "params": true,
	"currentBuild": true, "scm": true, "load": true, "dependencyCheckPublisher": true, "withSonarQubeEnv": true,
	"waitForQualityGate": true, "cobertura": true, "publishCoverage": true, "recordCoverage": true,
	"withDockerRegistry": true, "withKubeConfig": true, "withKubeCredentials": true, "inside": true,
	"withRun": true, "image": true, "this": true, "steps": true, "case": true, "switch": true, "default": true,
	"break": true, "continue": true, "throw": true, "assert": true, "trim": true, "split": true,
	"contains": true, "each": true, "findAll": true, "collect": true, "toString": true, "size": true,
}

var shellSteps = map[string]bool{"sh": true, "bat": true, "powershell": true, "pwsh": true}

type stepReader struct {
	r        *reader
	job      *assess.Job
	input    string // an input step that names its approvers
	sawInput bool
}

// read collects the steps of a block. A wrapper (withCredentials, withAWS)
// becomes a step of its own, so the checks see what it binds; wrap holds
// the wrappers around the current block.
func (s *stepReader) read(cs []*call, wrap map[string]string, depth int) {
	if depth > 30 {
		return
	}
	for _, c := range cs {
		switch {
		case shellSteps[c.name]:
			run := c.str("script")
			if run == "" {
				run = c.str("")
			}
			st := &assess.Step{Pos: s.r.at(c.line), Name: c.str("label"), Run: run, With: map[string]string{}}
			if c.str("returnStatus") != "" || strings.Contains(c.argText(), "returnStatus : true") {
				st.ContinueOnError = true
			}
			st.NoPR = s.job.NoPR
			s.job.Steps = append(s.job.Steps, st)
		case c.name == "input":
			s.sawInput = true
			if v := c.str("submitter"); v != "" {
				s.input = "input, approved by " + v
			}
		case c.name == "lock":
			s.job.Concurrency = true
			s.read(c.block, wrap, depth+1)
		case c.name == "withCredentials" || c.name == "withAWS" || c.name == "withKubeConfig" || c.name == "withKubeCredentials" || c.name == "withDockerRegistry" || c.name == "sshagent":
			w := map[string]string{}
			for k, v := range wrap {
				w[k] = v
			}
			text := c.name + "(" + c.argText() + ")"
			w[c.name] = c.argText()
			st := &assess.Step{Pos: s.r.at(c.line), Name: c.name, Run: text, With: map[string]string{}}
			s.job.Steps = append(s.job.Steps, st)
			s.read(c.block, w, depth+1)
		case c.name == "docker.image":
			if img := c.str(""); img != "" && !strings.Contains(img, "${") {
				s.job.Images = append(s.job.Images, assess.Image{Ref: img, Pos: s.r.at(c.line)})
			}
			s.read(c.block, wrap, depth+1)
		case builtin[c.name] || c.name == "" || strings.Contains(c.name, ".") || startsUpper(c.name):
			s.read(c.block, wrap, depth+1)
		case len(c.args) > 0 || len(c.block) > 0:
			// A step from a plugin or a shared library: recognised by
			// tools.yaml, or reported as opaque.
			st := &assess.Step{Pos: s.r.at(c.line), Name: c.name, Uses: "jenkins:" + c.name,
				With: map[string]string{"args": c.argText()}}
			st.NoPR = s.job.NoPR
			s.job.Steps = append(s.job.Steps, st)
			s.read(c.block, wrap, depth+1)
		}
	}
}

func startsUpper(s string) bool { return s != "" && s[0] >= 'A' && s[0] <= 'Z' }
