package engine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// Jenkins runs the CI-neutral jobs as one declarative Pipeline (a
// multibranch job). What GitHub Actions does with its own features is mapped
// here, so the template only prints:
//   - CI is one stage with an agent and nested stages, so its jobs share one
//     workspace: uploads and downloads between them need nothing. Each CD job
//     is a stage of its own, so a stage that waits for approval (an input
//     step) holds no agent; files reach it as stashes;
//   - step outputs become build environment variables
//     (<prefix>_OUT_<JOB>_<NAME>), set from the output file;
//   - AWS access comes from an OpenID Connect id token credential (OpenID
//     Connect Provider plugin), exchanged with the pinned AWS CLI;
//   - Jenkins has no environments: an environment's settings are global (or
//     folder) variables named <prefix>_<ENV>_<NAME>, and its approval is an
//     input step limited to a submitter group;
//   - CD started by hand (rollback) is a build of the default branch with
//     the RELEASE_IMAGE parameter: the CI stage is skipped.

// jkStage is a job ready for the Jenkins template.
type jkStage struct {
	Job
	Kind       string // ci (every build), publish (default branch only) or cd
	Group      bool   // runs in CI's shared stage
	Manual     bool   // waits for approval (input step)
	Container  string // build job: runs in the language's build image
	MirrorHost string // the build image comes through a mirror that needs a login
	Vars       []jkVar
	Credential string // OpenID Connect id token credential of its cloud role
	Steps      []jkStep
	Logins     bool // signs in to the cloud or a registry
}

// jkVar is a stage environment variable and its Groovy value.
type jkVar struct{ Name, Value string }

// jkStep is a step: whether it runs with the job's AWS credentials, and
// what Jenkins does with transfers.
type jkStep struct {
	Step
	WithRole bool
	Stash    bool   // upload: a stage outside CI's shared stage reads it
	Archive  bool   // upload: kept with the build
	Unstash  bool   // download: from another stage's agent
	Trigger  bool   // download of CI's release: absent when CD was started by hand
	OutVar   string // run with an output: the build variable it sets
	Skip     bool   // checkout in CI's shared stage: done once, at its start
}

// jkOutVar names the build variable that carries a job output.
func jkOutVar(job, name string) string { return glOutVar(job, name) }

// jkInput is the build parameter a person fills in to start CD by hand.
func jkInput(input string) string { return "RELEASE_" + strings.ToUpper(input) }

// jkEnvVar is the Jenkins variable holding an environment's setting:
// GPSTUDIO_ECS_CLUSTER of pre-prod -> GPSTUDIO_PRE_PROD_ECS_CLUSTER.
func jkEnvVar(env, name string) string {
	e := strings.ToUpper(strings.ReplaceAll(env, "-", "_"))
	if rest, ok := strings.CutPrefix(name, brand.VarPrefix+"_"); ok {
		return brand.VarPrefix + "_" + e + "_" + rest
	}
	return e + "_" + name
}

// jkCredential is the id of a Jenkins credential: GPSTUDIO_REGISTRY_TOKEN ->
// gpstudio-registry-token.
func jkCredential(name string) string {
	return strings.ToLower(strings.ReplaceAll(name, "_", "-"))
}

// groovyQuote renders a Groovy single-quoted string.
func groovyQuote(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`).Replace(s) + "'"
}

// groovyShell makes a shell script safe inside a Groovy ”' string: no
// interpolation happens there, but backslashes are escapes.
func groovyShell(s string) (string, error) {
	if strings.Contains(s, "'''") {
		return "", fmt.Errorf("Jenkins: script contains '''")
	}
	return strings.ReplaceAll(s, `\`, `\\`), nil
}

// jenkinsStages lays out every job of p for Jenkins.
func jenkinsStages(p *Pipeline) ([]jkStage, error) {
	all := p.AllJobs()
	isCD := func(id string) bool {
		return p.CD != nil && slices.ContainsFunc(p.CD.Jobs, func(c Job) bool { return c.ID == id })
	}
	// Who uploads each artifact, and who reads it.
	uploader := map[string]string{}
	crossReads := map[string]bool{}
	for _, j := range all {
		for _, s := range j.Steps {
			if s.Kind == StepUpload {
				if _, ok := uploader[s.Artifact]; !ok {
					uploader[s.Artifact] = j.ID
				}
			}
		}
	}
	for _, j := range all {
		for _, s := range j.Steps {
			if s.Kind == StepDownload {
				src, ok := uploader[s.Artifact]
				if !ok {
					return nil, fmt.Errorf("job %s: no job uploads artifact %s", j.ID, s.Artifact)
				}
				if isCD(j.ID) || isCD(src) {
					crossReads[s.Artifact] = true
				}
			}
		}
	}
	envVars := map[string][]string{} // environment -> its variable names
	if p.CD != nil {
		for _, e := range p.CD.Environments {
			for _, v := range e.Variables {
				envVars[e.Name] = append(envVars[e.Name], v.Name)
			}
			if len(e.Secrets) > 0 {
				return nil, fmt.Errorf("Jenkins: environment %s needs secrets, which Jenkins cannot scope to it yet", e.Name)
			}
		}
	}
	mirrorHost := ""
	for _, j := range all {
		for _, s := range j.Steps {
			if s.ID == "mirror-login" {
				mirrorHost = s.With["host"]
			}
		}
	}
	var out []jkStage
	for _, j := range all {
		st := jkStage{Job: j, Kind: "ci", Group: !isCD(j.ID)}
		switch {
		case isCD(j.ID):
			st.Kind = "cd"
		case j.PublishOnly:
			st.Kind = "publish"
		}
		if j.Environment != "" {
			for _, e := range p.CD.Environments {
				if e.Name == j.Environment {
					st.Manual = e.Approval
				}
			}
		}
		for _, e := range j.Env {
			switch {
			case e.Output != "":
				o := strings.SplitN(e.Output, ".", 2)
				st.Vars = append(st.Vars, jkVar{e.Name, `"${env.` + jkOutVar(o[0], o[1]) + ` ?: ''}"`})
			case e.Input != "":
				st.Vars = append(st.Vars, jkVar{e.Name, `"${params.` + jkInput(e.Input) + `?.trim() ?: ''}"`})
			case e.Context == CtxCommit || e.Context == CtxTriggerCommit:
				st.Vars = append(st.Vars, jkVar{e.Name, `"${env.GIT_COMMIT ?: ''}"`}) // one build: CD runs on the commit CI built
			case e.Context == CtxRef:
				st.Vars = append(st.Vars, jkVar{e.Name, `"refs/heads/${env.BRANCH_NAME}"`})
			case e.Context != "":
				return nil, fmt.Errorf("job %s: Jenkins: run context %q is not supported", j.ID, e.Context)
			case e.Var != "":
				name := e.Var
				if j.Environment != "" && slices.Contains(envVars[j.Environment], e.Var) {
					name = jkEnvVar(j.Environment, e.Var)
				} else if e.Var == e.Name {
					continue // a global variable is already in the environment
				}
				st.Vars = append(st.Vars, jkVar{e.Name, `"${env.` + name + ` ?: ''}"`})
			default:
				st.Vars = append(st.Vars, jkVar{e.Name, groovyQuote(e.Value)})
			}
		}
		role := false
		for _, s := range j.Steps {
			for _, e := range s.Env {
				if e.Context == CtxToken || e.Context == CtxAppToken {
					return nil, fmt.Errorf("job %s: Jenkins cannot hand a repository token to a step yet", j.ID)
				}
				if e.Output != "" || e.Input != "" || e.Context != "" {
					return nil, fmt.Errorf("job %s: step %s: Jenkins reads outputs, inputs and run facts at stage level only", j.ID, s.ID)
				}
			}
			js := jkStep{Step: s, WithRole: role}
			switch s.Kind {
			case StepCheckout:
				if s.With["ref_output"] != "" {
					return nil, fmt.Errorf("job %s: Jenkins cannot check out another commit yet", j.ID)
				}
				js.Skip = st.Group
			case StepSetupRuntime:
				st.Container, st.MirrorHost = p.BuildImage, mirrorHost
			case StepCloudLogin:
				role = true
				st.Logins = true
				st.Credential = cloudConnectionFor(p.CloudID, s.With["environment"])
				if s.With["role_var"] == "" && s.With["client_id_var"] == "" && s.With["account_var"] == "" {
					return nil, fmt.Errorf("job %s: cloud login without a role variable", j.ID)
				}
			case StepRegistryLogin:
				st.Logins = true
			case StepUpload:
				js.Stash = crossReads[s.Artifact]
				js.Archive = !s.PublishOnly
			case StepDownload:
				js.Unstash = !st.Group || isCD(uploader[s.Artifact])
				js.Trigger = s.With["from"] == "trigger"
			case StepAppToken:
				return nil, fmt.Errorf("job %s: Jenkins has no deploy app token", j.ID)
			}
			if s.Output != "" {
				js.OutVar = jkOutVar(j.ID, s.OutputName)
			}
			st.Steps = append(st.Steps, js)
		}
		out = append(out, st)
	}
	return out, nil
}

// jkCtx is what the Jenkins step partial renders.
type jkCtx struct {
	Root  *tmplContext
	Stage jkStage
	Step  jkStep
}
