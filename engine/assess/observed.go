package assess

import "sort"

// The observed model describes a pipeline someone else wrote, as far as the
// files show it. It is CI-neutral: each platform's Reader fills it, and the
// controls only look at this model, so a new platform needs a reader and no
// new controls. It is kept apart from the generation model (engine.Pipeline),
// which describes a plan GP Studio controls completely; an existing pipeline
// has arbitrary scripts, conditions and references the tool cannot see into.

// Pos is a place in the repository: a slash-separated path and a line.
type Pos struct {
	File string `json:"file"`
	Line int    `json:"line,omitempty"`
}

// Observed is everything Assess read from one repository.
type Observed struct {
	Platforms []string    `json:"platforms"`
	Files     []string    `json:"files"` // pipeline files, local actions and scripts read
	Pipelines []*Pipeline `json:"-"`
	// Unresolved are references whose content is outside the repository
	// (reusable workflows of other repositories, remote includes): what they
	// do is unknown, so a control that finds nothing becomes unknown.
	Unresolved []Ref `json:"unresolved"`
	// Opaque are third-party actions or tasks the tool does not recognise.
	// They might run a scanner, so they make missing controls unknown too.
	Opaque []Ref `json:"opaque"`
	Repo   Repo  `json:"-"`
}

// Ref is a reference the tool could not look into.
type Ref struct {
	Ref string `json:"ref"`
	Pos Pos    `json:"pos"`
	Why string `json:"why,omitempty"`
}

// Repo holds facts about the repository outside its pipeline files.
type Repo struct {
	Dockerfiles    []Dockerfile
	Ecosystems     []string // package ecosystems present: maven, npm, docker, github-actions...
	IaC            []string // kinds of infrastructure or manifest code present: terraform, kubernetes, helm
	Dependabot     *Dependabot
	Renovate       string // path of the Renovate config, if any
	ExceptionFiles []string
	Kyverno        bool // a Kyverno policy that verifies image signatures
}

// Dockerfile is a parsed Dockerfile.
type Dockerfile struct {
	Path  string
	From  []FromLine
	User  string // USER of the final stage; empty when not set
	Final int    // line of the final FROM
}

// FromLine is one FROM instruction.
type FromLine struct {
	Image string
	Line  int
	Stage bool // names an earlier build stage, or scratch
}

// Dependabot is a dependabot.yml.
type Dependabot struct {
	Path       string
	Ecosystems []string
}

// Pipeline is one pipeline file: a GitHub workflow, a .gitlab-ci.yml, a Jenkinsfile.
type Pipeline struct {
	Platform string
	Pos      Pos
	Name     string
	Triggers []string
	// Upstream names the pipelines whose completion starts this one
	// (GitHub workflow_run).
	Upstream []string
	// CalledOnly: a reusable pipeline that only runs when another calls it;
	// it takes its callers' triggers.
	CalledOnly  bool
	Permissions *Permissions // nil: not set, the platform default applies
	Concurrency bool
	Env         map[string]string
	Jobs        []*Job
	// Includes are templates, components and libraries from outside the
	// repository the pipeline pulls in (GitLab include, Azure template
	// repositories, Jenkins shared libraries), with whether each is pinned
	// to a commit.
	Includes []Include
}

// Include is an external template or library a pipeline uses.
type Include struct {
	Ref    string
	Pos    Pos
	Pinned bool
}

// HasTrigger reports whether the pipeline runs on any of events.
func (p *Pipeline) HasTrigger(events ...string) bool {
	for _, t := range p.Triggers {
		for _, e := range events {
			if t == e {
				return true
			}
		}
	}
	return false
}

// Job returns the job with id, or nil.
func (p *Pipeline) Job(id string) *Job {
	for _, j := range p.Jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

// Permissions are the token permissions of a pipeline or job.
type Permissions struct {
	Pos    Pos
	All    string            // read-all, write-all; empty when scopes are listed
	Scopes map[string]string // scope -> read, write, none
}

// Writes lists the scopes granted write access (all of them for write-all).
func (p *Permissions) Writes() []string {
	if p == nil {
		return nil
	}
	if p.All == "write-all" {
		return []string{"(all)"}
	}
	var out []string
	for k, v := range p.Scopes {
		if v == "write" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// Job is a unit of work.
type Job struct {
	ID       string
	Name     string
	Pos      Pos
	Pipeline *Pipeline `json:"-"`
	Needs    []string
	If       string
	// NoPR: the reader found that the job never runs for pull or merge
	// requests (or unreviewed branches), from rules the shared condition
	// patterns do not read (GitLab rules, Azure conditions, Jenkins when).
	NoPR        bool
	Environment string
	// Approval describes an approval written in the pipeline itself before
	// the job runs (a Jenkins input step with submitters); empty when
	// approvals, if any, live in the CI system's settings.
	Approval    string
	Permissions *Permissions
	Concurrency bool
	Env         map[string]string
	Images      []Image // job container and service images
	// Calls is a reusable pipeline the job runs instead of steps; Called is
	// that pipeline when it is in the repository.
	Calls  string
	Called *Pipeline
	Steps  []*Step
}

// Step is one step of a job.
type Step struct {
	Pos             Pos
	Name            string
	Uses            string // action, task or template reference, with its pin
	Run             string // shell text as written
	If              string
	NoPR            bool // like Job.NoPR, for one step
	With            map[string]string
	Env             map[string]string
	ContinueOnError bool
	FromAction      string   // set when the step comes from a local composite action
	Scripts         []Script // scripts in the repository that Run calls
	Images          []Image  // images the step runs (docker run, docker://)
	Tools           []ToolUse
}

// Script is a repository script a step runs.
type Script struct {
	Path string
	Text string
}

// Image is a container image a pipeline runs.
type Image struct {
	Ref string
	Pos Pos
}

// ToolUse is a recognised tool in a step.
type ToolUse struct {
	Tool   string   `json:"tool"`
	Title  string   `json:"title"`
	Roles  []string `json:"roles"`
	Golden bool     `json:"golden"` // GP Studio's own choice of tool
	// Gate: "yes" (fails the build on findings), "no", "settings" (decided
	// in the tool's server or the CI settings), or "" for tools that are not
	// gates (SBOM, signing).
	Gate      string `json:"gate,omitempty"`
	Threshold string `json:"threshold,omitempty"`
	Text      string `json:"text"` // the line that matched
}

// HasRole reports whether the step runs a tool with role.
func (s *Step) HasRole(role string) bool {
	for _, t := range s.Tools {
		for _, r := range t.Roles {
			if r == role {
				return true
			}
		}
	}
	return false
}

// AllSteps lists a job's steps, including those of the reusable pipeline it calls.
func (j *Job) AllSteps() []*Step {
	if j.Called == nil {
		return j.Steps
	}
	out := append([]*Step(nil), j.Steps...)
	for _, cj := range j.Called.Jobs {
		out = append(out, cj.AllSteps()...)
	}
	return out
}

// HasRole reports whether any step of the job runs a tool with role.
func (j *Job) HasRole(role string) bool {
	for _, s := range j.AllSteps() {
		if s.HasRole(role) {
			return true
		}
	}
	return false
}

// Environments lists the deploy environments in deploy order.
func (o *Observed) Environments() []string { return newAnalysis(o, "high").environments() }

// ToolsUsed lists the ids of every recognised tool, sorted.
func (o *Observed) ToolsUsed() []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range o.Pipelines {
		for _, j := range p.Jobs {
			for _, s := range j.Steps {
				for _, t := range s.Tools {
					if !seen[t.Tool] {
						seen[t.Tool] = true
						out = append(out, t.Tool)
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// Steps calls fn for every step of every job.
func (o *Observed) Steps(fn func(j *Job, s *Step)) {
	for _, p := range o.Pipelines {
		for _, j := range p.Jobs {
			for _, s := range j.Steps {
				fn(j, s)
			}
		}
	}
}
