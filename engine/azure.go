package engine

import (
	"fmt"
	"slices"
	"strings"
)

// Azure DevOps Pipelines run the CI-neutral jobs as one multi-stage
// pipeline. What GitHub Actions does with its own features is mapped here,
// so the template only prints:
//   - every job is a stage of its own: approvals are checks on an Azure
//     DevOps environment, evaluated when a stage starts, and a stage per job
//     keeps the graph the same as on the other CI systems;
//   - uploads and downloads become pipeline artifacts; step outputs become
//     output variables, read through stageDependencies;
//   - cloud access comes from a service connection per role (AWS Toolkit,
//     OIDC), so a job's steps after its cloud login run in AWSShellScript
//     tasks that name it;
//   - CD started by hand (rollback) is a run with the releaseImage
//     parameter: the CI stages are left out of that run at compile time.

// azStage is one stage of the pipeline, holding one job.
type azStage struct {
	Job
	Name       string   // stage and job identifier (Job.Name is its title)
	Kind       string   // ci (pull requests and the default branch), publish (default-branch pushes) or cd
	DependsOn  []string // stages
	Deployment bool     // a deployment job (it deploys to Environment)
	Container  string   // build job: runs in the language's build image
	Vars       []azVar  // job variables
	Connection string   // service connection of its cloud role
	Region     string
	Steps      []azStep
	Checkout   bool
	FetchDepth int
	Logins     bool // signs in to the cloud or a registry: Docker logins go to a temporary folder
}

// azVar is a job variable: a YAML value, or the runtime parameter Param
// (set only in a run started by hand).
type azVar struct{ Name, Value, Param string }

// azStep is a step and whether it runs with the job's cloud credentials.
type azStep struct {
	Step
	Name     string // step name, for output variables
	WithRole bool   // runs in an AWSShellScript task with the job's connection
	Trigger  bool   // download of CI's artifact: absent when CD was started by hand
	Stage    string // download: the stage that uploaded the artifact
}

// azName turns an id into an Azure identifier (letters, digits, underscore).
func azName(id string) string { return strings.ReplaceAll(id, "-", "_") }

// azureStages lays out every job of p for Azure DevOps.
func azureStages(p *Pipeline) ([]azStage, error) {
	all := p.AllJobs()
	uploader := map[string]string{}
	byID := map[string]Job{}
	for _, j := range all {
		byID[j.ID] = j
		for _, s := range j.Steps {
			if s.Kind == StepUpload {
				if _, ok := uploader[s.Artifact]; !ok {
					uploader[s.Artifact] = j.ID
				}
			}
		}
	}
	isCD := func(id string) bool {
		return p.CD != nil && slices.ContainsFunc(p.CD.Jobs, func(c Job) bool { return c.ID == id })
	}
	var stages []azStage
	for _, j := range all {
		a := azStage{Job: j, Name: azName(j.ID), Kind: "ci", Deployment: j.Environment != "", FetchDepth: 1}
		switch {
		case isCD(j.ID):
			a.Kind = "cd"
		case j.PublishOnly:
			a.Kind = "publish"
		}
		dep := func(id string) {
			// A CD run started by hand has no CI stages to wait for.
			if isCD(j.ID) && !isCD(id) {
				return
			}
			if n := azName(id); !slices.Contains(a.DependsOn, n) {
				a.DependsOn = append(a.DependsOn, n)
			}
		}
		for _, n := range j.Needs {
			dep(n)
		}
		ref := func(out string) (string, error) {
			src, name, _ := strings.Cut(out, ".")
			pj, ok := byID[src]
			if !ok {
				return "", fmt.Errorf("job %s: output %s of an unknown job", j.ID, out)
			}
			step := ""
			for _, o := range pj.Outputs {
				if o.Name == name {
					step = azName(o.Step)
				}
			}
			if step == "" {
				return "", fmt.Errorf("job %s: job %s has no output %s", j.ID, src, name)
			}
			if isCD(j.ID) && !isCD(src) {
				return "", fmt.Errorf("job %s: CD cannot read CI output %s", j.ID, out)
			}
			dep(src)
			if pj.Environment != "" { // runOnce deployment jobs prefix their outputs with the job name
				step = azName(src) + "." + step
			}
			return fmt.Sprintf("$[ stageDependencies.%s.%s.outputs['%s.%s'] ]", azName(src), azName(src), step, name), nil
		}
		for _, e := range j.Env {
			switch {
			case e.Output != "":
				v, err := ref(e.Output)
				if err != nil {
					return nil, err
				}
				a.Vars = append(a.Vars, azVar{Name: e.Name, Value: quoteYAML(v)})
			case e.Input != "":
				// Set only in a run started by hand (see the template).
				a.Vars = append(a.Vars, azVar{Name: e.Name, Param: azInput(e.Input)})
			case e.Context != "":
				v, err := azContext(e.Context)
				if err != nil {
					return nil, fmt.Errorf("job %s: %w", j.ID, err)
				}
				a.Vars = append(a.Vars, azVar{Name: e.Name, Value: quoteYAML(v)})
			case e.Var != "":
				if e.Var != e.Name { // pipeline variables are already in the environment
					a.Vars = append(a.Vars, azVar{Name: e.Name, Value: quoteYAML("$(" + e.Var + ")")})
				}
			default:
				a.Vars = append(a.Vars, azVar{Name: e.Name, Value: quoteYAML(e.Value)})
			}
		}
		role := false
		for _, s := range j.Steps {
			for _, e := range s.Env {
				if e.Context == CtxToken || e.Context == CtxAppToken {
					return nil, fmt.Errorf("job %s: Azure DevOps cannot hand a repository token to a step yet", j.ID)
				}
				if e.Output != "" || e.Input != "" {
					return nil, fmt.Errorf("job %s: step %s: Azure DevOps reads outputs and inputs at job level only", j.ID, s.ID)
				}
			}
			as := azStep{Step: s, Name: azName(s.ID), WithRole: role}
			switch s.Kind {
			case StepCheckout:
				a.Checkout = true
				if s.FullHistory {
					a.FetchDepth = 0
				}
				if s.With["ref_output"] != "" {
					return nil, fmt.Errorf("job %s: Azure DevOps cannot check out another commit yet", j.ID)
				}
			case StepSetupRuntime:
				a.Container = p.BuildImage
			case StepCloudLogin:
				role = true
				a.Logins = true
				as.WithRole = true
				a.Connection, a.Region = s.With["connection"], s.With["region"]
			case StepRegistryLogin:
				a.Logins = true
			case StepDownload:
				src, ok := uploader[s.Artifact]
				if !ok {
					return nil, fmt.Errorf("job %s: no job uploads artifact %s", j.ID, s.Artifact)
				}
				as.Stage = azName(src)
				as.Trigger = s.With["from"] == "trigger"
				if as.Trigger {
					// CD after CI: the stage that handed the release over.
					if !slices.Contains(a.DependsOn, as.Stage) {
						a.DependsOn = append(a.DependsOn, as.Stage)
					}
				} else {
					dep(src)
				}
			case StepAppToken:
				return nil, fmt.Errorf("job %s: Azure DevOps has no deploy app token", j.ID)
			}
			a.Steps = append(a.Steps, as)
		}
		if a.Connection != "" && slices.ContainsFunc(j.Steps, func(s Step) bool { return s.Kind == StepCloudLogin && s.With["connection"] == "" }) {
			return nil, fmt.Errorf("job %s: cloud login without a service connection", j.ID)
		}
		stages = append(stages, a)
	}
	return stages, nil
}

// azInput is the runtime parameter a person fills in to start CD by hand.
func azInput(input string) string { return "release" + capFirst(input) }

// azContext renders a run fact as an Azure Pipelines macro.
func azContext(ctx string) (string, error) {
	switch ctx {
	case CtxCommit, CtxTriggerCommit:
		return "$(Build.SourceVersion)", nil // one pipeline: CD runs on the commit CI built
	case CtxRef:
		return "$(Build.SourceBranch)", nil
	}
	return "", fmt.Errorf("Azure DevOps: run context %q is not supported", ctx)
}

// azStepCtx is what the Azure step partial renders.
type azStepCtx struct {
	Root  *tmplContext
	Stage azStage
	Step  azStep
}
