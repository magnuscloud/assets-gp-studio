package engine

// The pipeline model is CI-neutral. The engine builds it from the config and
// modules; each CI template renders it into that CI's native file, and the
// architecture view is drawn from the same model, so the two cannot drift.

// Pipeline is the planned CI pipeline.
type Pipeline struct {
	Project       string
	DefaultBranch string
	ImageName     string

	CI       ModuleRef
	Language ModuleRef
	Cloud    ModuleRef

	Registry      string // registry product name, e.g. Amazon ECR
	RegistryLogin string // "ecr" (OIDC session) or "basic" (robot account in a CI secret)
	RegistryHost  string // empty for ECR: the account's registry is known only at run time
	Repository    string // repository path inside the registry
	// Left blank in the settings: taken from these CI variables instead.
	RegistryHostVar string
	RepositoryVar   string
	// CI repository left blank: the cloud identity asks for it as this input.
	CIRepositoryInput string
	Mirrors           []Mirror
	Images            []PulledImage // every image the pipeline pulls, after mirroring
	Runtime           Runtime
	Env               []EnvVar   // pipeline-wide environment variables (literal values)
	Variables         []Variable // values the user sets in the CI system (not secrets)
	Secrets           []Variable // secrets the user creates in the CI system (never seen by the tool)
	Jobs              []Job
	Identities        []Identity
	Artifacts         []Artifact
	Gates             []Gate
	Warnings          []string

	baseImages map[string]string // Dockerfile stage -> image reference
}

// ModuleRef names a selected module.
type ModuleRef struct{ ID, Title, Version string }

// Runtime is the language toolchain a build job needs.
type Runtime struct {
	Name    string // java, node
	Version string
	Dist    string // e.g. temurin
	Cache   string // maven, npm
}

// EnvVar is a literal environment variable.
// EnvVar is an environment variable of the pipeline or a job. With Var set,
// the value comes from that CI variable instead of Value.
type EnvVar struct{ Name, Value, Var string }

// Variable is a non-secret value configured in the CI system's settings.
type Variable struct{ Name, Description string }

// Job is a unit of work that runs on its own runner.
type Job struct {
	ID          string
	Name        string
	Purpose     string
	Needs       []string
	PublishOnly bool     // runs only on pushes to the default branch
	Permissions []string // neutral scopes, e.g. "contents:read", "id-token:write"
	Identity    string   // cloud identity this job assumes, if any
	Env         []EnvVar
	Steps       []Step
}

// Step kinds. CI templates map the non-"run" kinds to native features.
const (
	StepCheckout      = "checkout"
	StepSetupRuntime  = "setup-runtime"
	StepCloudLogin    = "cloud-login"
	StepRegistryLogin = "registry-login"
	StepUpload        = "upload"
	StepDownload      = "download"
	StepRun           = "run"
)

// Step is one action inside a job.
type Step struct {
	ID          string
	Name        string
	Kind        string
	Tool        string // tool key in tools.yaml, if the step runs a pinned tool
	ToolVersion string
	Gate        *Gate
	Run         string // POSIX shell, for StepRun
	FullHistory bool   // checkout: fetch all history (needed for secret scanning)
	Artifact    string // upload/download: transfer name
	Paths       []string
	PublishOnly bool // only on pushes to the default branch
	Always      bool // run even if earlier steps failed (reports)
	With        map[string]string
}

// Gate is a quality gate enforced by a step.
type Gate struct {
	Stage   string
	Tool    string
	Rule    string
	Enforce bool
}

// Identity is a cloud identity used by the pipeline.
type Identity struct {
	Name        string
	Cloud       string
	Trust       string
	Permissions []string
	UsedBy      string
}

// Artifact is something the pipeline produces.
type Artifact struct{ Name, Description string }

// Tools lists the distinct pinned tools a job runs, in order, as "name version".
func (j Job) Tools() []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range j.Steps {
		if s.Tool == "" || seen[s.Tool] {
			continue
		}
		seen[s.Tool] = true
		out = append(out, s.Tool+" "+s.ToolVersion)
	}
	return out
}
