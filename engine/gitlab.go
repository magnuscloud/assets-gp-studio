package engine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// GitLab CI lays the CI-neutral jobs out as one pipeline. What GitHub
// Actions does with its own features is mapped here, so the template only
// prints:
//   - uploads and downloads become job artifacts, fetched through needs (a
//     download names the job that uploaded the artifact);
//   - step outputs become dotenv reports; a job reads them as
//     <prefix>_OUT_<JOB>_<NAME>, copied into the variable the model names;
//   - CD is the later part of the same pipeline: after promote on a push to
//     the default branch, or in a pipeline run by hand with the release
//     image in <prefix>_RELEASE_IMAGE (the rollback path);
//   - an environment with approval is a manual job (protected environments
//     limit who may run it); id-token:write is an ID token for the cloud.

// glJob is a job ready for the GitLab template.
type glJob struct {
	Job
	Name      string // job name and stage (Job.Name is its title)
	Kind      string // ci (pull requests and the default branch), publish (default-branch pushes) or cd
	Manual    bool   // runs when a person starts it (environments with approval)
	Docker    bool   // runs in the Docker CLI image with a Docker-in-Docker service
	Image     string // otherwise: this image (the build job)
	GitDepth  string // "0": full history
	NoClone   bool   // the job reads only artifacts
	Needs     []glNeed
	Vars      []glVar // job variables (YAML values, quoted or $references)
	Exports   []glVar // shell exports at the start of the script (outputs and inputs)
	Paths     []string
	DropPaths []string // publish-only artifact paths, removed in other pipelines
	ExpireIn  string
	Dotenv    bool
	Logins    bool // logs in somewhere: the job removes its Docker config afterwards
}

type glNeed struct {
	Job       string
	Artifacts bool
	Optional  bool // the job may not be in the pipeline (CD started by hand)
}

type glVar struct{ Name, Value string }

// glReserved are top-level keywords of a GitLab pipeline file: a job of that
// name would be read as the keyword.
var glReserved = map[string]string{"image": "build-image"}

// glName is a job's name in the GitLab pipeline.
func glName(id string) string {
	switch id {
	case "services", "cache", "before_script", "after_script", "variables", "stages", "include", "workflow", "default", "pages", "types":
		return id + "-job"
	}
	if n, ok := glReserved[id]; ok {
		return n
	}
	return id
}

// glOutVar names the dotenv variable that carries a job output.
func glOutVar(job, name string) string {
	up := func(s string) string { return strings.ToUpper(strings.ReplaceAll(s, "-", "_")) }
	return brand.VarPrefix + "_OUT_" + up(glName(job)) + "_" + up(name)
}

// glInputVar is the pipeline variable a person fills in to start CD by hand.
func glInputVar(input string) string {
	return brand.VarPrefix + "_RELEASE_" + strings.ToUpper(input)
}

// glContext renders a run fact as a GitLab variable expression.
func glContext(ctx string) (string, error) {
	switch ctx {
	case CtxCommit, CtxTriggerCommit:
		// One pipeline: CD runs on the commit CI built.
		return "$CI_COMMIT_SHA", nil
	case CtxRef:
		return "refs/heads/$CI_COMMIT_BRANCH", nil
	}
	return "", fmt.Errorf("GitLab CI: run context %q is not supported", ctx)
}

// gitlabJobs lays out jobs (CI or CD) of p for GitLab CI.
func gitlabJobs(p *Pipeline, jobs []Job) ([]glJob, error) {
	all := p.AllJobs()
	// Who uploads each artifact.
	uploader := map[string]string{}
	for _, j := range all {
		for _, s := range j.Steps {
			if s.Kind == StepUpload {
				if _, ok := uploader[s.Artifact]; !ok {
					uploader[s.Artifact] = j.ID
				}
			}
		}
	}
	var out []glJob
	for _, j := range jobs {
		g := glJob{Job: j, Name: glName(j.ID), Kind: "ci", Docker: true, NoClone: true}
		switch {
		case p.CD != nil && (j.StartsCD || slices.ContainsFunc(p.CD.Jobs, func(c Job) bool { return c.ID == j.ID })):
			g.Kind = "cd"
		case j.PublishOnly:
			g.Kind = "publish"
		}
		if j.Environment != "" {
			for _, e := range p.CD.Environments {
				if e.Name == j.Environment {
					g.Manual = e.Approval
				}
			}
		}
		need := func(id string, artifacts, optional bool) {
			for i := range g.Needs {
				if g.Needs[i].Job == glName(id) {
					g.Needs[i].Artifacts = g.Needs[i].Artifacts || artifacts
					return
				}
			}
			g.Needs = append(g.Needs, glNeed{glName(id), artifacts, optional})
		}
		for _, n := range j.Needs {
			need(n, false, false)
		}
		env := func(e EnvVar) error {
			switch {
			case e.Output != "":
				o := strings.SplitN(e.Output, ".", 2)
				need(o[0], true, false)
				g.Exports = append(g.Exports, glVar{e.Name, `"$` + glOutVar(o[0], o[1]) + `"`})
			case e.Input != "":
				g.Exports = append(g.Exports, glVar{e.Name, `"$` + glInputVar(e.Input) + `"`})
			case e.Context != "":
				v, err := glContext(e.Context)
				if err != nil {
					return fmt.Errorf("job %s: %w", j.ID, err)
				}
				g.Vars = append(g.Vars, glVar{e.Name, quoteYAML(v)})
			case e.Var != "":
				if e.Var != e.Name { // a CI/CD variable is already in the environment
					g.Vars = append(g.Vars, glVar{e.Name, quoteYAML("$" + e.Var)})
				}
			default:
				g.Vars = append(g.Vars, glVar{e.Name, quoteYAML(e.Value)})
			}
			return nil
		}
		for _, e := range j.Env {
			if err := env(e); err != nil {
				return nil, err
			}
		}
		var normal, publishOnly []string
		for _, s := range j.Steps {
			for _, e := range s.Env {
				if e.Context == CtxToken || e.Context == CtxAppToken {
					return nil, fmt.Errorf("job %s: GitLab CI cannot hand a repository token to a step yet", j.ID)
				}
			}
			switch s.Kind {
			case StepCheckout:
				g.NoClone = false
				if s.FullHistory {
					g.GitDepth = "0"
				}
				if s.With["ref_output"] != "" {
					return nil, fmt.Errorf("job %s: GitLab CI cannot check out another commit yet", j.ID)
				}
			case StepSetupRuntime:
				g.Docker = false
				g.Image = p.BuildImage
			case StepUpload:
				for _, path := range s.Paths {
					// A job that runs on default-branch pushes only keeps all it uploads.
					if s.PublishOnly && !j.PublishOnly {
						publishOnly = append(publishOnly, path)
					} else {
						normal = append(normal, path)
					}
				}
			case StepDownload:
				src, ok := uploader[s.Artifact]
				if !ok {
					return nil, fmt.Errorf("job %s: no job uploads artifact %s", j.ID, s.Artifact)
				}
				need(src, true, s.With["from"] == "trigger")
			case StepCloudLogin, StepRegistryLogin:
				g.Logins = true
			case StepAppToken:
				return nil, fmt.Errorf("job %s: GitLab CI has no deploy app token", j.ID)
			}
			if s.Output != "" {
				g.Dotenv = true
			}
		}
		for _, path := range publishOnly {
			if !slices.Contains(normal, path) && !slices.Contains(g.DropPaths, path) {
				g.DropPaths = append(g.DropPaths, path)
			}
		}
		for _, path := range append(normal, publishOnly...) {
			if !slices.Contains(g.Paths, path) {
				g.Paths = append(g.Paths, path)
			}
		}
		switch {
		case len(normal) == 0 && len(publishOnly) > 0:
			g.ExpireIn = "1 day"
		case len(publishOnly) > 0:
			g.ExpireIn = "7 days"
		case len(normal) > 0:
			g.ExpireIn = "30 days"
		}
		out = append(out, g)
	}
	return out, nil
}

// quoteYAML renders a YAML double-quoted string.
func quoteYAML(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
