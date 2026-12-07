// Package azure reads Azure Pipelines YAML into the observed model.
package azure

import (
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
)

func init() { assess.Register(Reader{}) }

// Reader reads Azure Pipelines YAML files.
type Reader struct{}

// Platform implements assess.Reader.
func (Reader) Platform() string { return "azure-pipelines" }

// Title implements assess.Reader.
func (Reader) Title() string { return "Azure DevOps Pipelines" }

// pipelineDirs are folders that conventionally hold pipeline YAML. The path
// of a pipeline is an Azure DevOps setting, so Assess looks in these and at
// the root, and keeps the files that look like pipelines.
var pipelineDirs = []string{".azure-pipelines/", ".azuredevops/", ".pipelines/", "pipelines/", "azure-pipelines/", "build/", "ci/", ".ado/"}

// Files implements assess.Reader: azure-pipelines.yml at the root and YAML
// in the usual folders whose top level is a pipeline (not a template
// another file includes).
func (Reader) Files(repo *assess.Repository) []string {
	var cands []string
	for _, f := range repo.Files() {
		if !strings.HasSuffix(f, ".yml") && !strings.HasSuffix(f, ".yaml") {
			continue
		}
		base := path.Base(f)
		if f == base && strings.HasPrefix(base, "azure-pipelines") {
			cands = append(cands, f)
			continue
		}
		for _, d := range pipelineDirs {
			if strings.HasPrefix(f, d) {
				cands = append(cands, f)
				break
			}
		}
	}
	var out []string
	templates := map[string]bool{}
	for _, f := range cands {
		root := load(repo, f)
		if root == nil || !looksLikePipeline(root) {
			continue
		}
		out = append(out, f)
		walkTemplates(root, f, func(t string) { templates[t] = true })
	}
	var pipes []string
	for _, f := range out {
		if !templates[f] {
			pipes = append(pipes, f)
		}
	}
	return pipes
}

func load(repo *assess.Repository, f string) *assess.Node {
	b, err := repo.ReadFile(f)
	if err != nil {
		return nil
	}
	n, err := assess.ParseYAML(b)
	if err != nil || !n.IsMap() {
		return nil
	}
	n.SetFile(f)
	return n
}

// looksLikePipeline: Azure keywords at the top level, and not a template
// that only declares parameters around its content.
func looksLikePipeline(n *assess.Node) bool {
	body := n.Get("stages") != nil || n.Get("jobs") != nil || n.Get("steps") != nil || n.Get("extends") != nil
	pipe := n.Get("trigger") != nil || n.Get("pr") != nil || n.Get("pool") != nil || n.Get("resources") != nil ||
		n.Get("schedules") != nil || n.Get("variables") != nil || n.Get("name") != nil || n.Get("extends") != nil
	return body && (pipe || n.Get("parameters") == nil)
}

// walkTemplates calls fn for every local template path n references.
func walkTemplates(n *assess.Node, from string, fn func(string)) {
	seen := map[*assess.Node]bool{}
	var walk func(*assess.Node, int)
	walk = func(x *assess.Node, d int) {
		if x == nil || seen[x] || d > 50 {
			return
		}
		seen[x] = true
		if t := x.Get("template").String(); t != "" && !strings.Contains(t, "@") {
			fn(localPath(from, t))
		}
		for _, v := range x.Map {
			walk(v, d+1)
		}
		for _, v := range x.Seq {
			walk(v, d+1)
		}
	}
	walk(n, 0)
}

// localPath resolves a template path: relative to the including file, or
// to the repository root when it starts with /.
func localPath(from, t string) string {
	if strings.HasPrefix(t, "/") {
		return strings.TrimPrefix(path.Clean(t), "/")
	}
	return strings.TrimPrefix(path.Clean("/"+path.Join(path.Dir(from), t)), "/")
}

const maxTemplateDepth = 20

type reader struct {
	repo    *assess.Repository
	o       *assess.Observed
	p       *assess.Pipeline
	files   int
	pushAny bool
	repos   map[string]string // repository resource alias -> name@ref
	images  map[string]string // container resource alias -> image
}

// Read implements assess.Reader.
func (Reader) Read(repo *assess.Repository, files []string, o *assess.Observed) error {
	for _, f := range files {
		root := load(repo, f)
		if root == nil {
			o.Unresolved = append(o.Unresolved, assess.Ref{Ref: f, Pos: assess.Pos{File: f}, Why: "not valid YAML"})
			continue
		}
		r := &reader{repo: repo, o: o, repos: map[string]string{}, images: map[string]string{}}
		r.addFile(f)
		r.pipeline(f, root)
	}
	return nil
}

func (r *reader) addFile(f string) {
	for _, x := range r.o.Files {
		if x == f {
			return
		}
	}
	r.o.Files = append(r.o.Files, f)
}

func (r *reader) unresolved(ref string, at assess.Pos, why string) {
	r.o.Unresolved = append(r.o.Unresolved, assess.Ref{Ref: ref, Pos: at, Why: why})
}

func pos(n *assess.Node) assess.Pos {
	if n == nil {
		return assess.Pos{}
	}
	return assess.Pos{File: n.File, Line: n.Line}
}

var shaRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

func (r *reader) pipeline(f string, root *assess.Node) {
	p := &assess.Pipeline{Platform: "azure-pipelines", Pos: assess.Pos{File: f, Line: 1}, Name: root.Get("name").String()}
	if p.Name == "" {
		p.Name = f
	}
	r.p = p
	r.o.Pipelines = append(r.o.Pipelines, p)
	p.Env = variables(root.Get("variables"))
	r.triggers(root)
	res := root.Get("resources")
	for _, rp := range res.Get("repositories").Seqs() {
		alias := rp.Get("repository").String()
		ref := rp.Get("ref").String()
		if ref == "" {
			ref = "(default branch)"
		}
		r.repos[alias] = rp.Get("name").String() + "@" + ref
		if alias != "self" {
			// A tag is the closest Azure Pipelines comes to a pin: its
			// repository resources take a branch or tag, not a commit.
			p.Includes = append(p.Includes, assess.Include{Ref: rp.Get("name").String() + "@" + ref, Pos: pos(rp),
				Pinned: shaRE.MatchString(ref) || strings.HasPrefix(ref, "refs/tags/")})
		}
	}
	for _, c := range res.Get("containers").Seqs() {
		r.images[c.Get("container").String()] = c.Get("image").String()
	}
	if ext := root.Get("extends"); ext != nil {
		body, _ := r.template(ext.Get("template"), f, 0)
		if body != nil {
			root = assess.Merge(root, body)
		}
	}
	r.body(root, f, 0)
}

// Build reasons and branch conditions that keep a stage, job or step off
// pull requests (and off unreviewed branches).
var (
	branchCondRE = regexp.MustCompile(`eq\(\s*variables(\['|\.)Build\.SourceBranch('\])?\s*,\s*'refs/heads/[^'*]+'\s*\)|startsWith\(\s*variables(\['|\.)Build\.SourceBranch('\])?\s*,\s*'refs/tags/|eq\(\s*variables(\['|\.)Build\.SourceBranchName('\])?\s*,\s*'[^'*]+'\s*\)`)
	trustedRE    = regexp.MustCompile(`eq\(\s*variables(\['|\.)Build\.Reason('\])?\s*,\s*'(Manual|Schedule|ResourceTrigger|BuildCompletion)'\s*\)`)
	ciRE         = regexp.MustCompile(`eq\(\s*variables(\['|\.)Build\.Reason('\])?\s*,\s*'(IndividualCI|BatchedCI)'\s*\)|ne\(\s*variables(\['|\.)Build\.Reason('\])?\s*,\s*'PullRequest'\s*\)`)
	inReasonRE   = regexp.MustCompile(`in\(\s*variables(\['|\.)Build\.Reason('\])?\s*,([^)]*)\)`)
)

func (r *reader) restricted(cond string) bool {
	if cond == "" || strings.Contains(cond, "or(") {
		return false
	}
	if branchCondRE.MatchString(cond) || trustedRE.MatchString(cond) {
		return true
	}
	if r.pushAny {
		return false
	}
	if ciRE.MatchString(cond) {
		return true
	}
	if m := inReasonRE.FindStringSubmatch(cond); m != nil && !strings.Contains(m[3], "PullRequest") {
		return true
	}
	return false
}

func (r *reader) triggers(root *assess.Node) {
	src := map[string]bool{"workflow_dispatch": true}
	t := root.Get("trigger")
	switch {
	case t == nil:
		src["push"] = true
		r.pushAny = true
	case t.String() == "none":
	default:
		src["push"] = true
		inc := t.Strings()
		if t.IsMap() {
			inc = t.Get("branches").Get("include").Strings()
			if t.Get("branches") == nil && t.Get("tags") != nil {
				inc = []string{"refs/tags"}
			}
		}
		if len(inc) == 0 {
			r.pushAny = true
		}
		for _, b := range inc {
			if strings.Contains(b, "*") {
				r.pushAny = true
			}
		}
	}
	if pr := root.Get("pr"); pr == nil || pr.String() != "none" {
		src["pull_request"] = true
	}
	if r.pushAny {
		src["pull_request"] = true // pushes to any branch run unreviewed code
	}
	if root.Get("schedules") != nil {
		src["schedule"] = true
	}
	for s := range src {
		r.p.Triggers = append(r.p.Triggers, s)
	}
	sort.Strings(r.p.Triggers)
}

// variables reads a variables block: a mapping, or a list of name/value
// entries (groups and templates are settings or other files).
func variables(n *assess.Node) map[string]string {
	out := map[string]string{}
	switch {
	case n.IsMap():
		for k, v := range n.Map {
			out[k] = v.String()
		}
	default:
		for _, e := range n.Seqs() {
			if name := e.Get("name").String(); name != "" {
				out[name] = e.Get("value").String()
			}
		}
	}
	return out
}

// items flattens ${{ if }} / ${{ each }} blocks and expands templates in a
// list of stages, jobs or steps.
func (r *reader) items(n *assess.Node, from string, depth int) []*assess.Node {
	var out []*assess.Node
	for _, it := range n.Seqs() {
		if it.IsMap() && len(it.Keys) == 1 && strings.HasPrefix(it.Keys[0], "${{") {
			out = append(out, r.items(it.Map[it.Keys[0]], from, depth+1)...)
			continue
		}
		if t := it.Get("template"); t != nil && len(it.Keys) <= 2 { // template: (+ parameters:)
			body, f := r.template(t, from, depth)
			if body == nil {
				continue
			}
			for _, k := range []string{"stages", "jobs", "steps"} {
				if b := body.Get(k); b != nil {
					out = append(out, r.items(b, f, depth+1)...)
				}
			}
			continue
		}
		out = append(out, it)
	}
	return out
}

// template reads a local template; templates from other repositories are
// unresolved.
func (r *reader) template(t *assess.Node, from string, depth int) (*assess.Node, string) {
	name := t.String()
	at := pos(t)
	if name == "" {
		return nil, ""
	}
	if file, alias, ok := strings.Cut(name, "@"); ok && alias != "self" {
		ref := r.repos[alias]
		if ref == "" {
			ref = alias
		}
		r.unresolved(file+"@"+ref, at, "template in another repository: its content is not visible")
		return nil, ""
	} else if ok {
		name = file
	}
	if strings.Contains(name, "$") {
		r.unresolved(name, at, "template path built from an expression")
		return nil, ""
	}
	if depth >= maxTemplateDepth {
		r.unresolved(name, at, "templates nested too deeply")
		return nil, ""
	}
	f := localPath(from, name)
	if r.files++; r.files > 100 {
		r.unresolved(f, at, "too many templates")
		return nil, ""
	}
	body := load(r.repo, f)
	if body == nil {
		r.unresolved(name, at, "template not found or not valid YAML")
		return nil, ""
	}
	r.addFile(f)
	return body, f
}

type stageInfo struct {
	name      string
	dependsOn []string
	cond      string
	jobs      []*assess.Job
}

// body reads the stages (or jobs, or steps) of a pipeline.
func (r *reader) body(root *assess.Node, from string, depth int) {
	var stages []*stageInfo
	switch {
	case root.Get("stages") != nil:
		for i, sn := range r.items(root.Get("stages"), from, depth) {
			st := &stageInfo{name: sn.Get("stage").String(), cond: sn.Get("condition").String()}
			if st.name == "" {
				st.name = "stage" + itoa(i+1)
			}
			if d := sn.Get("dependsOn"); d != nil {
				st.dependsOn = d.Strings()
			} else if i > 0 {
				st.dependsOn = []string{stages[i-1].name}
			}
			stages = append(stages, st)
			r.jobs(st, sn.Get("jobs"), sn.File, depth)
		}
	case root.Get("jobs") != nil:
		st := &stageInfo{name: "__default"}
		stages = append(stages, st)
		r.jobs(st, root.Get("jobs"), from, depth)
	case root.Get("steps") != nil:
		st := &stageInfo{name: "__default"}
		stages = append(stages, st)
		job := &assess.Node{Line: 1, File: from, Keys: []string{"job", "steps"}, Map: map[string]*assess.Node{
			"job": {Str: "job"}, "steps": root.Get("steps")}, KeyLine: map[string]int{}}
		for _, k := range []string{"container", "services", "variables", "pool"} {
			if v := root.Get(k); v != nil {
				job.Keys = append(job.Keys, k)
				job.Map[k] = v
			}
		}
		r.jobs(st, &assess.Node{Seq: []*assess.Node{job}}, from, depth)
	}
	byName := map[string]*stageInfo{}
	for _, st := range stages {
		byName[st.name] = st
	}
	for _, st := range stages {
		for _, j := range st.jobs {
			for _, d := range st.dependsOn {
				if ds := byName[d]; ds != nil {
					for _, dj := range ds.jobs {
						j.Needs = append(j.Needs, dj.ID)
					}
				}
			}
			r.p.Jobs = append(r.p.Jobs, j)
		}
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func (r *reader) jobs(st *stageInfo, list *assess.Node, from string, depth int) {
	ids := map[string]string{}
	raw := r.items(list, from, depth)
	for i, jn := range raw {
		id := jn.Get("job").String()
		if id == "" {
			id = jn.Get("deployment").String()
		}
		if id == "" {
			id = "job" + itoa(i+1)
		}
		full := id
		if st.name != "__default" {
			full = st.name + "." + id
		}
		ids[id] = full
	}
	for i, jn := range raw {
		id := jn.Get("job").String()
		if id == "" {
			id = jn.Get("deployment").String()
		}
		if id == "" {
			id = "job" + itoa(i+1)
		}
		j := &assess.Job{ID: ids[id], Name: jn.Get("displayName").String(), Pipeline: r.p, Pos: pos(jn)}
		cond := jn.Get("condition").String()
		j.If = cond
		if cond == "" {
			j.If = st.cond
		}
		j.NoPR = r.restricted(st.cond) || r.restricted(cond)
		for _, d := range jn.Get("dependsOn").Strings() {
			if full, ok := ids[d]; ok {
				j.Needs = append(j.Needs, full)
			}
		}
		if env := jn.Get("environment"); env != nil {
			name := env.String()
			if env.IsMap() {
				name = env.Get("name").String()
			}
			name, _, _ = strings.Cut(name, ".") // environment.resource
			j.Environment = name
		}
		j.Env = variables(jn.Get("variables"))
		if c := jn.Get("container"); c != nil {
			img := c.String()
			if c.IsMap() {
				img = c.Get("image").String()
			} else if a := r.images[img]; a != "" {
				img = a
			}
			if img != "" {
				j.Images = append(j.Images, assess.Image{Ref: img, Pos: pos(c)})
			}
		}
		svcs := jn.Get("services")
		if !svcs.IsMap() {
			svcs = &assess.Node{}
		}
		for _, k := range svcs.Keys {
			img := svcs.Map[k].String()
			if a := r.images[img]; a != "" {
				img = a
			}
			j.Images = append(j.Images, assess.Image{Ref: img, Pos: pos(svcs.Map[k])})
		}
		var steps []*assess.Node
		if s := jn.Get("steps"); s != nil {
			steps = r.items(s, jn.File, depth)
		}
		if strat := jn.Get("strategy"); strat != nil {
			for _, kind := range []string{"runOnce", "rolling", "canary"} {
				k := strat.Get(kind)
				for _, phase := range []string{"preDeploy", "deploy", "routeTraffic", "postRouteTraffic"} {
					steps = append(steps, r.items(k.Get(phase).Get("steps"), jn.File, depth)...)
				}
				for _, on := range []string{"success", "failure"} {
					steps = append(steps, r.items(k.Get("on").Get(on).Get("steps"), jn.File, depth)...)
				}
			}
		}
		for _, sn := range steps {
			if s := r.step(sn); s != nil {
				j.Steps = append(j.Steps, s)
			}
		}
		st.jobs = append(st.jobs, j)
	}
}

// scriptInputs are task inputs that hold inline shell; pathInputs name a
// script file in the repository.
var (
	scriptInputs = []string{"script", "inlineScript", "Inline", "InlineScript", "scriptInline"}
	pathInputs   = []string{"filePath", "scriptPath", "ScriptPath", "scriptLocation_path"}
)

func (r *reader) step(sn *assess.Node) *assess.Step {
	if !sn.IsMap() {
		return nil
	}
	s := &assess.Step{Pos: pos(sn), Name: sn.Get("displayName").String(), If: sn.Get("condition").String(),
		Env: sn.Get("env").StringMap(), With: map[string]string{}}
	s.NoPR = r.restricted(s.If)
	s.ContinueOnError = sn.Get("continueOnError").String() == "true"
	for _, k := range []string{"script", "bash", "pwsh", "powershell"} {
		if v := sn.Get(k); v != nil {
			s.Run = v.String()
			return s
		}
	}
	if c := sn.Get("checkout"); c != nil {
		if c.String() == "none" {
			return nil
		}
		s.Uses = "checkout:" + c.String()
		s.With["persist-credentials"] = "false"
		if sn.Get("persistCredentials").String() == "true" {
			s.With["persist-credentials"] = "true"
		}
		if d := sn.Get("fetchDepth"); d != nil {
			s.With["fetch-depth"] = d.String()
		}
		return s
	}
	if t := sn.Get("task"); t != nil {
		s.Uses = "task:" + t.String()
		in := sn.Get("inputs")
		for _, k := range in.Keys {
			v := in.Map[k]
			if v.Map == nil && v.Seq == nil {
				s.With[k] = v.String()
			}
		}
		var run []string
		for _, k := range scriptInputs {
			if v := s.With[k]; v != "" {
				run = append(run, v)
			}
		}
		for _, k := range pathInputs {
			if v := s.With[k]; v != "" && !strings.Contains(v, "$") {
				run = append(run, "sh "+strings.TrimPrefix(path.Clean("/"+v), "/"))
			}
		}
		s.Run = strings.Join(run, "\n")
		return s
	}
	if sn.Get("download") != nil || sn.Get("publish") != nil || sn.Get("getPackage") != nil || sn.Get("restoreCache") != nil || sn.Get("saveCache") != nil {
		return nil // artifact shortcuts
	}
	return nil
}
