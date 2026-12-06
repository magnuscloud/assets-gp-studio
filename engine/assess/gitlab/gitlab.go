// Package gitlab reads GitLab CI/CD pipelines (.gitlab-ci.yml and the
// local files it includes) into the observed model.
package gitlab

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
)

func init() { assess.Register(Reader{}) }

// Reader reads .gitlab-ci.yml.
type Reader struct{}

// Platform implements assess.Reader.
func (Reader) Platform() string { return "gitlab-ci" }

// Title implements assess.Reader.
func (Reader) Title() string { return "GitLab CI/CD" }

// Files implements assess.Reader: the root .gitlab-ci.yml (a custom CI
// configuration path is a project setting Assess cannot see).
func (Reader) Files(repo *assess.Repository) []string {
	if repo.Exists(".gitlab-ci.yml") {
		return []string{".gitlab-ci.yml"}
	}
	return nil
}

// Limits on what one pipeline may pull in.
const (
	maxIncludeDepth = 10 // GitLab's own limit on nested includes
	maxFiles        = 150
	maxExtends      = 11
)

// globalKeys are top-level keywords that are not jobs.
var globalKeys = map[string]bool{
	"image": true, "services": true, "stages": true, "types": true, "before_script": true,
	"after_script": true, "variables": true, "cache": true, "include": true, "workflow": true,
	"default": true, "spec": true,
}

// defaultKeys are the keys a job takes from default: when it does not set them.
var defaultKeys = []string{"image", "services", "before_script", "after_script", "cache", "artifacts",
	"interruptible", "timeout", "retry", "tags", "id_tokens", "hooks"}

type reader struct {
	repo  *assess.Repository
	o     *assess.Observed
	read  map[string]bool
	top   *assess.Node // merged configuration: includes first, then the file itself
	p     *assess.Pipeline
	files int
	// pushAny: pushes to any branch (unreviewed code) start pipelines.
	pushAny bool
}

// Read implements assess.Reader.
func (Reader) Read(repo *assess.Repository, files []string, o *assess.Observed) error {
	for _, f := range files {
		r := &reader{repo: repo, o: o, read: map[string]bool{}}
		r.pipeline(f, nil)
	}
	return nil
}

func (r *reader) unresolved(ref string, p assess.Pos, why string) {
	r.o.Unresolved = append(r.o.Unresolved, assess.Ref{Ref: ref, Pos: p, Why: why})
}

func (r *reader) addFile(f string) {
	if !r.read[f] {
		r.read[f] = true
		for _, x := range r.o.Files {
			if x == f {
				return
			}
		}
		r.o.Files = append(r.o.Files, f)
	}
}

// load reads one configuration file: its content document (after an
// optional spec: header) with every node marked with the file.
func (r *reader) load(f string) (*assess.Node, string) {
	b, err := r.repo.ReadFile(f)
	if err != nil {
		return nil, "could not be read: " + err.Error()
	}
	r.addFile(f)
	docs, err := assess.ParseYAMLDocs(b)
	if err != nil {
		return nil, "not valid YAML: " + firstLine(err.Error())
	}
	doc := docs[0]
	if len(docs) > 1 && doc.IsMap() && len(doc.Keys) == 1 && doc.Keys[0] == "spec" {
		doc = docs[1] // a component or input header, then the configuration
	}
	if doc.Null {
		doc = &assess.Node{Map: map[string]*assess.Node{}, KeyLine: map[string]int{}}
	}
	if !doc.IsMap() {
		return nil, "not a YAML mapping"
	}
	doc.SetFile(f)
	return doc, ""
}

// pipeline reads a root file (or a child pipeline's) with its includes and
// adds it to the observed model, before any child pipeline it triggers.
func (r *reader) pipeline(f string, parent *assess.Pipeline) *assess.Pipeline {
	root, why := r.load(f)
	if root == nil {
		r.unresolved(f, assess.Pos{File: f}, why)
		return nil
	}
	r.p = &assess.Pipeline{Platform: "gitlab-ci", Pos: assess.Pos{File: f, Line: 1}, Name: f}
	r.o.Pipelines = append(r.o.Pipelines, r.p)
	r.top = r.merged(root, 0, map[string]bool{f: true})
	r.top = r.resolveRefs(r.top, 0)
	r.readPipeline(parent)
	return r.p
}

// merged returns the configuration of file root with its includes merged
// under it, as GitLab does.
func (r *reader) merged(root *assess.Node, depth int, seen map[string]bool) *assess.Node {
	inc := root.Get("include")
	if inc == nil {
		return root
	}
	var items []*assess.Node
	if inc.Seq != nil {
		items = inc.Seq
	} else {
		items = []*assess.Node{inc}
	}
	var base *assess.Node
	for _, it := range items {
		for _, n := range r.include(it, root.File, depth, seen) {
			base = assess.Merge(base, n)
		}
	}
	own := &assess.Node{Line: root.Line, File: root.File, Map: map[string]*assess.Node{}, KeyLine: map[string]int{}}
	for _, k := range root.Keys {
		if k == "include" {
			continue
		}
		own.Keys = append(own.Keys, k)
		own.Map[k] = root.Map[k]
		own.KeyLine[k] = root.KeyLine[k]
	}
	if base == nil {
		return own
	}
	return assess.Merge(base, own)
}

var shaRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

// include resolves one include entry to the configurations it adds.
func (r *reader) include(it *assess.Node, from string, depth int, seen map[string]bool) []*assess.Node {
	at := assess.Pos{File: from, Line: it.Line}
	var local string
	switch {
	case !it.IsMap() && it.Seq == nil:
		s := it.String()
		if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
			r.p.Includes = append(r.p.Includes, assess.Include{Ref: s, Pos: at})
			r.unresolved(s, at, "remote include: its jobs are not visible")
			return nil
		}
		local = s
	case it.Get("local") != nil:
		local = it.Get("local").String()
	case it.Get("project") != nil:
		ref := it.Get("ref").String()
		name := it.Get("project").String()
		for _, f := range it.Get("file").Strings() {
			name += ":" + f
		}
		if ref == "" {
			ref = "(default branch)"
		}
		r.p.Includes = append(r.p.Includes, assess.Include{Ref: name + "@" + ref, Pos: at, Pinned: shaRE.MatchString(ref)})
		r.unresolved(name+"@"+ref, at, "include from another project: its jobs are not visible")
		return nil
	case it.Get("remote") != nil:
		u := it.Get("remote").String()
		r.p.Includes = append(r.p.Includes, assess.Include{Ref: u, Pos: at, Pinned: it.Get("integrity").String() != ""})
		r.unresolved(u, at, "remote include: its jobs are not visible")
		return nil
	case it.Get("template") != nil:
		return []*assess.Node{r.synthetic("gitlab-template:"+it.Get("template").String(), at)}
	case it.Get("component") != nil:
		c := it.Get("component").String()
		name, ref, _ := strings.Cut(c, "@")
		// $CI_SERVER_FQDN/group/project/component -> group/project/component
		if i := strings.Index(name, "/"); i > 0 && (strings.Contains(name[:i], ".") || strings.HasPrefix(name, "$")) {
			name = name[i+1:]
		}
		r.p.Includes = append(r.p.Includes, assess.Include{Ref: c, Pos: at, Pinned: shaRE.MatchString(ref)})
		return []*assess.Node{r.synthetic("gitlab-component:"+name+"@"+ref, at)}
	default:
		r.unresolved(strings.TrimSpace(it.String()), at, "include not understood")
		return nil
	}
	if strings.Contains(local, "$") {
		r.unresolved(local, at, "include path built from variables")
		return nil
	}
	if depth >= maxIncludeDepth {
		r.unresolved(local, at, "includes nested too deeply")
		return nil
	}
	pat := strings.TrimPrefix(path.Clean("/"+local), "/")
	targets := []string{pat}
	if strings.ContainsAny(pat, "*?[") {
		targets = r.repo.Glob(pat)
		if strings.Contains(pat, "**") { // GitLab's ** matches across folders
			targets = nil
			re := globRE(pat)
			for _, f := range r.repo.Files() {
				if re.MatchString(f) {
					targets = append(targets, f)
				}
			}
		}
	}
	var out []*assess.Node
	for _, t := range targets {
		if seen[t] {
			continue
		}
		if r.files++; r.files > maxFiles {
			r.unresolved(t, at, "too many included files")
			return out
		}
		doc, why := r.load(t)
		if doc == nil {
			r.unresolved(local, at, "local include "+why)
			continue
		}
		seen[t] = true
		out = append(out, r.merged(doc, depth+1, seen))
	}
	if len(targets) == 0 {
		r.unresolved(local, at, "local include not found")
	}
	return out
}

func globRE(pat string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pat); i++ {
		switch c := pat[i]; c {
		case '*':
			if i+1 < len(pat) && pat[i+1] == '*' {
				b.WriteString(".*")
				i++
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

// synthetic stands in for a GitLab template or CI/CD component: a job
// whose single step "uses" it, so tool recognition can name what it runs
// and anything unrecognised is reported as opaque.
func (r *reader) synthetic(uses string, at assess.Pos) *assess.Node {
	key := "include " + strings.TrimPrefix(strings.TrimPrefix(uses, "gitlab-template:"), "gitlab-component:")
	job := &assess.Node{Line: at.Line, File: at.File, Map: map[string]*assess.Node{
		"x-gpstudio-uses": {Line: at.Line, File: at.File, Str: uses},
		"stage":           {Line: at.Line, File: at.File, Str: "test"},
	}, Keys: []string{"x-gpstudio-uses", "stage"}, KeyLine: map[string]int{}}
	return &assess.Node{Line: at.Line, File: at.File, Keys: []string{key},
		Map: map[string]*assess.Node{key: job}, KeyLine: map[string]int{key: at.Line}}
}

// resolveRefs replaces !reference [.job, key, ...] tags with what they name.
func (r *reader) resolveRefs(n *assess.Node, depth int) *assess.Node {
	if n == nil || depth > 20 {
		return n
	}
	if n.Tag == "!reference" && n.Seq != nil {
		cur := r.top
		var names []string
		for _, e := range n.Seq {
			names = append(names, e.String())
			cur = cur.Get(e.String())
		}
		if cur == nil {
			r.unresolved("!reference ["+strings.Join(names, ", ")+"]", assess.Pos{File: n.File, Line: n.Line}, "reference not found")
			return &assess.Node{Line: n.Line, File: n.File, Null: true}
		}
		return r.resolveRefs(cur, depth+1)
	}
	switch {
	case n.Map != nil:
		out := *n
		out.Map = map[string]*assess.Node{}
		for k, v := range n.Map {
			out.Map[k] = r.resolveRefs(v, depth+1)
		}
		return &out
	case n.Seq != nil:
		out := *n
		out.Seq = nil
		for _, v := range n.Seq {
			rv := r.resolveRefs(v, depth+1)
			if v.Tag == "!reference" && rv.Seq != nil {
				out.Seq = append(out.Seq, rv.Seq...) // a referenced list is spliced in
			} else {
				out.Seq = append(out.Seq, rv)
			}
		}
		return &out
	}
	return n
}

// expand resolves a job's extends chain.
func (r *reader) expand(n *assess.Node, depth int) *assess.Node {
	ext := n.Get("extends")
	if ext == nil || depth > maxExtends {
		return n
	}
	var base *assess.Node
	for _, name := range ext.Strings() {
		t := r.top.Get(name)
		if t == nil || !t.IsMap() {
			r.unresolved("extends: "+name, assess.Pos{File: n.File, Line: ext.Line}, "template not found")
			continue
		}
		base = assess.Merge(base, r.expand(t, depth+1))
	}
	if base == nil {
		return n
	}
	return assess.Merge(base, n)
}

type jobDef struct {
	id    string
	n     *assess.Node
	stage string
	pos   assess.Pos
}

func (r *reader) readPipeline(parent *assess.Pipeline) {
	p, top := r.p, r.top
	p.Env = variables(top.Get("variables"))
	r.triggers(parent)

	stages := top.Get("stages").Strings()
	if len(stages) == 0 {
		stages = []string{"build", "test", "deploy"}
	}
	stages = append(append([]string{".pre"}, stages...), ".post")
	stageIdx := map[string]int{}
	for i, s := range stages {
		stageIdx[s] = i
	}

	def := top.Get("default")
	for _, k := range []string{"image", "services", "before_script", "after_script"} {
		if v := top.Get(k); v != nil { // deprecated global forms of default:
			if def == nil {
				def = &assess.Node{Map: map[string]*assess.Node{}, KeyLine: map[string]int{}}
			}
			if def.Get(k) == nil {
				def = assess.Merge(def, &assess.Node{Keys: []string{k}, Map: map[string]*assess.Node{k: v}, KeyLine: map[string]int{}})
			}
		}
	}

	var defs []jobDef
	for _, id := range top.Keys {
		if globalKeys[id] || strings.HasPrefix(id, ".") {
			continue
		}
		n := top.Map[id]
		if !n.IsMap() {
			continue
		}
		n = r.expand(n, 0)
		if n.Get("script") == nil && n.Get("trigger") == nil && n.Get("x-gpstudio-uses") == nil && n.Get("run") == nil {
			continue
		}
		if def != nil && !inheritsNone(n, "default") {
			for _, k := range defaultKeys {
				if n.Get(k) == nil && def.Get(k) != nil {
					n = assess.Merge(&assess.Node{Keys: []string{k}, Map: map[string]*assess.Node{k: def.Get(k)}, KeyLine: map[string]int{}}, n)
				}
			}
		}
		stage := n.Get("stage").String()
		if stage == "" {
			stage = "test"
		}
		file := top.File
		if src := top.Map[id]; src.File != "" {
			file = src.File
		}
		line := top.KeyLine[id]
		defs = append(defs, jobDef{id: id, n: n, stage: stage, pos: assess.Pos{File: file, Line: line}})
	}
	for _, d := range defs {
		p.Jobs = append(p.Jobs, r.job(d, defs, stageIdx))
	}
}

func inheritsNone(n *assess.Node, what string) bool {
	v := n.Get("inherit").Get(what)
	return v != nil && v.String() == "false"
}

// variables reads a variables: mapping (plain values or {value: ...}).
func variables(n *assess.Node) map[string]string {
	if !n.IsMap() {
		return nil
	}
	out := map[string]string{}
	for _, k := range n.Keys {
		v := n.Map[k]
		if v.IsMap() {
			out[k] = v.Get("value").String()
		} else {
			out[k] = v.String()
		}
	}
	return out
}

// Pipeline sources and the conditions that keep a rule off merge requests
// and unreviewed branches.
var (
	sourceRE      = regexp.MustCompile(`\$CI_PIPELINE_SOURCE\s*==\s*["']([\w-]+)["']`)
	mrRE          = regexp.MustCompile(`\$CI_MERGE_REQUEST_\w+|\$CI_OPEN_MERGE_REQUESTS|\$CI_EXTERNAL_PULL_REQUEST_\w+`)
	branchOnlyRE  = regexp.MustCompile(`\$CI_COMMIT_BRANCH\s*==\s*("[^"]*"|'[^']*'|\$CI_DEFAULT_BRANCH)|\$CI_DEFAULT_BRANCH\s*==\s*\$CI_COMMIT_(BRANCH|REF_NAME)|\$CI_COMMIT_REF_NAME\s*==\s*("[^"]*"|'[^']*'|\$CI_DEFAULT_BRANCH)|\$CI_COMMIT_REF_PROTECTED\s*==\s*["']true["']|\$CI_COMMIT_TAG(\s*$|\s*\)|\s*&&|\s*!=\s*null|\s*=~)`)
	trustedSrcRE  = regexp.MustCompile(`\$CI_PIPELINE_SOURCE\s*==\s*["'](web|schedule|api|trigger|pipeline|parent_pipeline)["']`)
	pushSrcRE     = regexp.MustCompile(`\$CI_PIPELINE_SOURCE\s*==\s*["']push["']|\$CI_PIPELINE_SOURCE\s*!=\s*["']merge_request_event["']`)
	branchVarRE   = regexp.MustCompile(`\$CI_COMMIT_(BRANCH|TAG|REF_NAME)`)
	splitOrRE     = regexp.MustCompile(`\|\|`)
	unreviewedSrc = "merge_request_event"
)

// triggers reads workflow:rules into the pipeline's sources. Pushes to
// branches other than the default one count as unreviewed code, like
// merge requests.
func (r *reader) triggers(parent *assess.Pipeline) {
	p := r.p
	if parent != nil { // a child pipeline runs when its parent does
		p.Triggers = append([]string(nil), parent.Triggers...)
		p.CalledOnly = true
		return
	}
	src := map[string]bool{}
	pushAny := false
	rules := r.top.Get("workflow").Get("rules")
	if rules == nil || len(rules.Seq) == 0 {
		src["push"], pushAny = true, true
		src["web"], src["schedule"] = true, true
		if r.mentionsMR() {
			src[unreviewedSrc] = true
		}
	}
	for _, rule := range rules.Seqs() {
		if rule.Get("when").String() == "never" {
			continue
		}
		cond := rule.Get("if").String()
		if cond == "" {
			src["push"], src[unreviewedSrc], src["web"], src["schedule"] = true, true, true, true
			pushAny = true
			continue
		}
		for _, part := range splitOrRE.Split(cond, -1) {
			found := false
			for _, m := range sourceRE.FindAllStringSubmatch(part, -1) {
				src[m[1]] = true
				found = true
				if m[1] == "push" && !branchOnlyRE.MatchString(part) {
					pushAny = true
				}
			}
			if mrRE.MatchString(part) {
				src[unreviewedSrc] = true
				found = true
			}
			if !found {
				src["push"] = true
				if !branchOnlyRE.MatchString(part) {
					pushAny = true
					if !branchVarRE.MatchString(part) {
						src[unreviewedSrc] = true
					}
				}
			}
		}
	}
	if pushAny {
		src[unreviewedSrc] = true
	}
	for s := range src {
		p.Triggers = append(p.Triggers, s)
	}
	sort.Strings(p.Triggers)
	r.pushAny = pushAny
}

func (r *reader) mentionsMR() bool {
	for _, id := range r.top.Keys {
		j := r.top.Map[id]
		for _, rule := range j.Get("rules").Seqs() {
			if strings.Contains(rule.Get("if").String(), "merge_request") {
				return true
			}
		}
		for _, o := range j.Get("only").Strings() {
			if o == "merge_requests" {
				return true
			}
		}
	}
	return false
}

// restrictedIf: a rules: if expression that never holds for merge requests
// or pushes to unreviewed branches.
func (r *reader) restrictedIf(cond string) bool {
	if cond == "" {
		return false
	}
	for _, part := range splitOrRE.Split(cond, -1) {
		ok := branchOnlyRE.MatchString(part) || trustedSrcRE.MatchString(part) ||
			(!r.pushAny && pushSrcRE.MatchString(part))
		if !ok {
			return false
		}
	}
	return true
}

// noPR: the job's rules (or only/except) keep it off merge requests and
// unreviewed branches.
func (r *reader) noPR(n *assess.Node) bool {
	if rules := n.Get("rules"); rules != nil {
		any := false
		mrExcluded := false
		for _, rule := range rules.Seqs() {
			cond := rule.Get("if").String()
			if rule.Get("when").String() == "never" {
				if sourceRE.MatchString(cond) && strings.Contains(cond, "merge_request_event") && !strings.Contains(cond, "&&") {
					mrExcluded = true
				}
				continue
			}
			any = true
			if !r.restrictedIf(cond) && !(mrExcluded && !r.pushAny && cond == "") {
				return false
			}
		}
		return any
	}
	if only := n.Get("only"); only != nil {
		refs := only.Strings()
		if only.IsMap() {
			refs = only.Get("refs").Strings()
		}
		if len(refs) == 0 {
			return false
		}
		for _, ref := range refs {
			switch {
			case ref == "branches" || ref == "merge_requests" || ref == "pushes" || ref == "external_pull_requests" || strings.HasPrefix(ref, "/"):
				return false
			}
		}
		return true
	}
	return false
}

func (r *reader) job(d jobDef, defs []jobDef, stageIdx map[string]int) *assess.Job {
	n := d.n
	j := &assess.Job{ID: d.id, Name: d.id, Pipeline: r.p, Pos: d.pos}
	j.NoPR = r.noPR(n)
	j.Env = variables(n.Get("variables"))
	if env := n.Get("environment"); env != nil {
		name := env.String()
		if env.IsMap() {
			name = env.Get("name").String()
		}
		switch env.Get("action").String() {
		case "stop", "prepare", "access", "verify":
			name = "" // does not deploy
		}
		j.Environment = name
	}
	j.Concurrency = n.Get("resource_group").String() != ""
	if ids := n.Get("id_tokens"); ids.IsMap() && len(ids.Keys) > 0 {
		j.Permissions = &assess.Permissions{Pos: assess.Pos{File: ids.File, Line: ids.Line - 1},
			Scopes: map[string]string{"id-token": "write"}}
	}
	// Needs: listed, or every job of the earlier stages.
	if needs := n.Get("needs"); needs != nil {
		for _, e := range needs.Seqs() {
			name := e.String()
			if e.IsMap() {
				if e.Get("project") != nil || e.Get("pipeline") != nil {
					continue
				}
				name = e.Get("job").String()
			}
			if name != "" {
				j.Needs = append(j.Needs, name)
			}
		}
	} else if si, ok := stageIdx[d.stage]; ok {
		for _, o := range defs {
			if oi, ok := stageIdx[o.stage]; ok && oi < si {
				j.Needs = append(j.Needs, o.id)
			}
		}
	}
	for _, k := range []string{"image"} {
		if img := imageRef(n.Get(k)); img != "" {
			j.Images = append(j.Images, assess.Image{Ref: img, Pos: pos(n.Get(k))})
		}
	}
	for _, s := range n.Get("services").Seqs() {
		if img := imageRef(s); img != "" {
			j.Images = append(j.Images, assess.Image{Ref: img, Pos: pos(s)})
		}
	}
	if u := n.Get("x-gpstudio-uses"); u != nil {
		j.Name = d.id
		j.Steps = append(j.Steps, &assess.Step{Pos: pos(u), Uses: u.String(), With: map[string]string{}})
		return j
	}
	if t := n.Get("trigger"); t != nil {
		r.trigger(j, t)
		return j
	}
	soft := n.Get("allow_failure").String() == "true" || n.Get("allow_failure").IsMap()
	for _, k := range []string{"before_script", "script", "after_script"} {
		v := n.Get(k)
		lines := v.Seqs()
		if v != nil && v.Seq == nil && !v.Null {
			lines = []*assess.Node{v}
		}
		for _, l := range lines {
			if l.Seq != nil || l.Map != nil {
				continue
			}
			s := &assess.Step{Pos: pos(l), Run: l.String(), ContinueOnError: soft, Name: firstComment(l.String())}
			j.Steps = append(j.Steps, s)
		}
	}
	return j
}

func (r *reader) trigger(j *assess.Job, t *assess.Node) {
	at := pos(t)
	if !t.IsMap() || t.Get("project") != nil {
		j.Calls = t.String()
		if t.IsMap() {
			j.Calls = t.Get("project").String()
		}
		r.unresolved(j.Calls, at, "downstream pipeline in another project: its jobs are not visible")
		return
	}
	inc := t.Get("include")
	var file string
	switch {
	case inc == nil:
	case inc.Seq == nil && !inc.IsMap():
		file = inc.String()
	default:
		first := inc
		if inc.Seq != nil && len(inc.Seq) > 0 {
			first = inc.Seq[0]
		}
		if first.IsMap() {
			file = first.Get("local").String()
			if first.Get("artifact") != nil {
				r.unresolved("child pipeline from an artifact", at, "generated at run time: its jobs are not visible")
				return
			}
		} else {
			file = first.String()
		}
	}
	file = strings.TrimPrefix(path.Clean("/"+file), "/")
	if file == "" || strings.Contains(file, "$") {
		r.unresolved("trigger", at, "child pipeline not understood")
		return
	}
	j.Calls = file
	child := &reader{repo: r.repo, o: r.o, read: r.read, files: r.files, pushAny: r.pushAny}
	j.Called = child.pipeline(file, r.p)
}

func imageRef(n *assess.Node) string {
	if n.IsMap() {
		return n.Get("name").String()
	}
	return n.String()
}

func pos(n *assess.Node) assess.Pos {
	if n == nil {
		return assess.Pos{}
	}
	return assess.Pos{File: n.File, Line: n.Line}
}

func firstComment(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "#!") || l == "" {
			continue
		}
		if strings.HasPrefix(l, "#") {
			return strings.TrimSpace(strings.TrimPrefix(l, "#"))
		}
		return ""
	}
	return ""
}

func firstLine(s string) string { l, _, _ := strings.Cut(strings.TrimSpace(s), "\n"); return l }
