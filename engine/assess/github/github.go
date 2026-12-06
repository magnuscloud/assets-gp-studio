// Package github reads GitHub Actions workflows into the observed model.
package github

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
)

func init() { assess.Register(Reader{}) }

// Reader reads .github/workflows.
type Reader struct{}

// Platform implements assess.Reader.
func (Reader) Platform() string { return "github-actions" }

// Title implements assess.Reader.
func (Reader) Title() string { return "GitHub Actions" }

// Files implements assess.Reader: workflows directly in .github/workflows
// (GitHub ignores subfolders).
func (Reader) Files(repo *assess.Repository) []string {
	var out []string
	for _, f := range repo.Files() {
		dir, name := path.Split(f)
		if dir == ".github/workflows/" && (strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")) {
			out = append(out, f)
		}
	}
	return out
}

// maxActionDepth bounds local composite actions that call other local actions.
const maxActionDepth = 4

type reader struct {
	repo *assess.Repository
	o    *assess.Observed
	read map[string]bool
}

// Read implements assess.Reader.
func (Reader) Read(repo *assess.Repository, files []string, o *assess.Observed) error {
	r := &reader{repo: repo, o: o, read: map[string]bool{}}
	byFile := map[string]*assess.Pipeline{}
	var pipelines []*assess.Pipeline
	for _, f := range files {
		b, err := repo.ReadFile(f)
		if err != nil {
			o.Unresolved = append(o.Unresolved, assess.Ref{Ref: f, Pos: assess.Pos{File: f}, Why: "could not be read: " + err.Error()})
			continue
		}
		r.addFile(f)
		root, err := assess.ParseYAML(b)
		if err != nil || !root.IsMap() {
			why := "not a YAML mapping"
			if err != nil {
				why = "not valid YAML: " + firstLine(err.Error())
			}
			o.Unresolved = append(o.Unresolved, assess.Ref{Ref: f, Pos: assess.Pos{File: f}, Why: why})
			continue
		}
		p := r.pipeline(f, root)
		byFile[f] = p
		pipelines = append(pipelines, p)
	}
	// Local reusable workflows: link them to their callers, and let a
	// workflow that only runs when called take its callers' triggers.
	callers := map[*assess.Pipeline][]*assess.Pipeline{}
	for _, p := range pipelines {
		for _, j := range p.Jobs {
			if !strings.HasPrefix(j.Calls, "./") {
				continue
			}
			target := strings.TrimPrefix(path.Clean(j.Calls), "./")
			if c, ok := byFile[target]; ok && c != p {
				j.Called = c
				callers[c] = append(callers[c], p)
			} else {
				o.Unresolved = append(o.Unresolved, assess.Ref{Ref: j.Calls, Pos: j.Pos, Why: "reusable workflow not found in the repository"})
			}
		}
	}
	for c, ps := range callers {
		if !c.CalledOnly {
			continue
		}
		seen := map[string]bool{}
		var trig []string
		for _, p := range ps {
			for _, t := range p.Triggers {
				if !seen[t] {
					seen[t] = true
					trig = append(trig, t)
				}
			}
		}
		sort.Strings(trig)
		c.Triggers = trig
	}
	o.Pipelines = append(o.Pipelines, pipelines...)
	return nil
}

func (r *reader) addFile(f string) {
	if !r.read[f] {
		r.read[f] = true
		r.o.Files = append(r.o.Files, f)
	}
}

func (r *reader) pipeline(file string, root *assess.Node) *assess.Pipeline {
	p := &assess.Pipeline{Platform: "github-actions", Pos: assess.Pos{File: file, Line: 1}, Name: root.Get("name").String()}
	if p.Name == "" {
		p.Name = file
	}
	on := root.Get("on")
	switch {
	case on == nil:
	case on.Map != nil:
		p.Triggers = append(p.Triggers, on.Keys...)
		if wr := on.Get("workflow_run"); wr != nil {
			p.Upstream = wr.Get("workflows").Strings()
		}
	default:
		p.Triggers = on.Strings()
	}
	p.CalledOnly = len(p.Triggers) == 1 && p.Triggers[0] == "workflow_call"
	if _, ok := root.Map["permissions"]; ok {
		p.Permissions = permissions(file, root.KeyLine["permissions"], root.Get("permissions"))
	}
	_, p.Concurrency = root.Map["concurrency"]
	p.Env = root.Get("env").StringMap()
	jobs := root.Get("jobs")
	if jobs == nil {
		return p
	}
	for _, id := range jobs.Keys {
		jn := jobs.Map[id]
		j := &assess.Job{ID: id, Pipeline: p, Pos: assess.Pos{File: file, Line: jobs.KeyLine[id]}}
		p.Jobs = append(p.Jobs, j)
		if !jn.IsMap() {
			continue
		}
		j.Name = jn.Get("name").String()
		j.Needs = jn.Get("needs").Strings()
		j.If = jn.Get("if").String()
		if env := jn.Get("environment"); env != nil {
			if env.IsMap() {
				j.Environment = env.Get("name").String()
			} else {
				j.Environment = env.String()
			}
		}
		if _, ok := jn.Map["permissions"]; ok {
			j.Permissions = permissions(file, jn.KeyLine["permissions"], jn.Get("permissions"))
		}
		_, j.Concurrency = jn.Map["concurrency"]
		j.Env = jn.Get("env").StringMap()
		if c := jn.Get("container"); c != nil {
			img := c.String()
			if c.IsMap() {
				img = c.Get("image").String()
			}
			if img != "" {
				j.Images = append(j.Images, assess.Image{Ref: img, Pos: assess.Pos{File: file, Line: c.Line}})
			}
		}
		if svcs := jn.Get("services"); svcs.IsMap() {
			for _, name := range svcs.Keys {
				s := svcs.Map[name]
				img := s.String()
				if s.IsMap() {
					img = s.Get("image").String()
				}
				if img != "" {
					j.Images = append(j.Images, assess.Image{Ref: img, Pos: assess.Pos{File: file, Line: s.Line}})
				}
			}
		}
		if u := jn.Get("uses"); u != nil {
			j.Calls = u.String()
			if !strings.HasPrefix(j.Calls, "./") {
				r.o.Unresolved = append(r.o.Unresolved, assess.Ref{Ref: j.Calls, Pos: assess.Pos{File: file, Line: u.Line},
					Why: "reusable workflow in another repository: its jobs are not visible"})
			}
		}
		if steps := jn.Get("steps"); steps != nil {
			for _, sn := range steps.Seq {
				j.Steps = append(j.Steps, r.steps(file, sn, "", 0)...)
			}
		}
	}
	return p
}

// steps converts one step; a local composite action is replaced by its steps.
func (r *reader) steps(file string, sn *assess.Node, fromAction string, depth int) []*assess.Step {
	if !sn.IsMap() {
		return nil
	}
	s := &assess.Step{
		Pos:        assess.Pos{File: file, Line: sn.Line},
		Name:       sn.Get("name").String(),
		Uses:       sn.Get("uses").String(),
		Run:        sn.Get("run").String(),
		If:         sn.Get("if").String(),
		With:       sn.Get("with").StringMap(),
		Env:        sn.Get("env").StringMap(),
		FromAction: fromAction,
	}
	s.ContinueOnError = strings.EqualFold(sn.Get("continue-on-error").String(), "true")
	if strings.HasPrefix(s.Uses, "docker://") {
		s.Images = append(s.Images, assess.Image{Ref: strings.TrimPrefix(s.Uses, "docker://"), Pos: s.Pos})
	}
	if !strings.HasPrefix(s.Uses, "./") {
		return []*assess.Step{s}
	}
	// Local action: inline a composite action's steps.
	dir := strings.TrimPrefix(path.Clean(s.Uses), "./")
	if depth >= maxActionDepth {
		r.o.Unresolved = append(r.o.Unresolved, assess.Ref{Ref: s.Uses, Pos: s.Pos, Why: "local actions nested too deeply"})
		return []*assess.Step{s}
	}
	for _, name := range []string{"action.yml", "action.yaml"} {
		f := path.Join(dir, name)
		b, err := r.repo.ReadFile(f)
		if err != nil {
			continue
		}
		r.addFile(f)
		root, err := assess.ParseYAML(b)
		if err != nil {
			break
		}
		runs := root.Get("runs")
		if runs.Get("using").String() != "composite" {
			r.o.Opaque = append(r.o.Opaque, assess.Ref{Ref: s.Uses, Pos: s.Pos,
				Why: fmt.Sprintf("local %s action: its code is not analysed", orUnknown(runs.Get("using").String()))})
			return []*assess.Step{s}
		}
		var out []*assess.Step
		for _, inner := range runs.Get("steps").Seq {
			out = append(out, r.steps(f, inner, s.Uses, depth+1)...)
		}
		for _, st := range out {
			if s.ContinueOnError {
				st.ContinueOnError = true
			}
			if st.If == "" {
				st.If = s.If
			}
		}
		return out
	}
	r.o.Unresolved = append(r.o.Unresolved, assess.Ref{Ref: s.Uses, Pos: s.Pos, Why: "local action not found"})
	return []*assess.Step{s}
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// permissions reads a permissions value: read-all, write-all, {} or scopes.
func permissions(file string, line int, n *assess.Node) *assess.Permissions {
	p := &assess.Permissions{Pos: assess.Pos{File: file, Line: line}, Scopes: map[string]string{}}
	switch {
	case n == nil || n.Null:
	case n.IsMap():
		for k, v := range n.StringMap() {
			p.Scopes[k] = v
		}
	default:
		p.All = n.String()
	}
	return p
}

func firstLine(s string) string { l, _, _ := strings.Cut(strings.TrimSpace(s), "\n"); return l }
