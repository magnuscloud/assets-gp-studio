package engine

import (
	"sort"
	"strings"
)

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
	RegistryLogin string // "ecr" (OIDC session), "basic" (robot account in a CI secret), "github-token" (ghcr.io from GitHub Actions, the job's GITHUB_TOKEN), "gitlab-job-token" (registry.gitlab.com from GitLab CI, the job's CI_JOB_TOKEN), "acr", "gar"
	RegistryHost  string // empty for ECR: the account's registry is known only at run time
	Repository    string // repository path inside the registry
	// Left blank in the settings: taken from these CI variables instead.
	RegistryHostVar string
	RepositoryVar   string
	// CI repository left blank: the trust policy shows a placeholder.
	CIRepositoryBlank bool
	Mirrors           []Mirror
	Images            []PulledImage // every image the pipeline pulls, after mirroring
	Runtime           Runtime
	// Zip: the deploy target takes a zip package in S3 instead of a
	// container image (docs/design/zip-packages.md).
	Zip bool
	// LambdaImage: the image is built on an AWS Lambda base image (target
	// lambda-image).
	LambdaImage bool
	// FunctionTarget and FunctionSignature: a Cloud Run function built as an
	// image (target cloud-run with deploy.function_target set). The generated
	// Dockerfile starts the Functions Framework, which serves FUNCTION_TARGET.
	FunctionTarget, FunctionSignature string
	// Azure: the cloud is Microsoft Azure (managed identities, ACR, Key Vault).
	Azure bool
	// GCP: the cloud is Google Cloud (Workload Identity Federation with a
	// service account per role, Artifact Registry, Cloud KMS).
	GCP bool
	// GCPProvider is the workload identity provider's resource path, with
	// $PROJECT_NUMBER when the number is a CI variable (gcpProviderPath).
	GCPProvider string
	// CloudID is the cloud module's id: aws, azure or gcp.
	CloudID string
	// CandidateRepository is the repository candidates are pushed to: the
	// release repository with -candidate (on Artifact Registry, the
	// candidate registry repository, same image name).
	CandidateRepository string
	Env                 []EnvVar   // pipeline-wide environment variables (literal values)
	Variables           []Variable // values the user sets in the CI system (not secrets)
	Secrets             []Variable // secrets the user creates in the CI system (never seen by the tool)
	Jobs                []Job
	CD                  *CD // deploy pipeline; nil when deploy.target is none
	Identities          []Identity
	Artifacts           []Artifact
	Gates               []Gate
	Warnings            []string
	// Terms are the CI system's words for environments and approvals.
	Terms Terms
	// EnvOIDC: deploy roles can trust one deploy environment (GitHub). When
	// false the CI system's identity tokens cannot name it, and deploy roles
	// trust the default branch (GitLab).
	EnvOIDC bool
	// RunnerImages are the images the CI runner starts jobs in (role ->
	// reference, after mirroring); BuildImage is the build job's image when
	// the CI module runs it in the language's build image. Both empty for
	// GitHub Actions, whose hosted runners have Docker and set up runtimes.
	RunnerImages map[string]string
	BuildImage   string

	baseImages map[string]string // Dockerfile stage -> image reference
}

// ModuleRef names a selected module.
type ModuleRef struct{ ID, Title, Version string }

// Runtime is the language toolchain a build job needs.
type Runtime struct {
	Name    string // java, node, python, go, dotnet
	Label   string // Java, Node.js, Python, Go, .NET
	Version string
	Check   []string // commands that print the toolchain versions
	Notes   []string // what the app repository needs for this build (NEXT_STEPS)
	// Dependabot package ecosystem of the app's dependencies (maven, npm, ...).
	Dependabot string
	// SetupAction and SetupWith: the GitHub Actions setup action (tools.yaml
	// key) and its inputs, config references expanded.
	SetupAction string
	SetupWith   []NameVal
	// Dependency cache of build-image CI systems (see ToolchainSpec.Cache).
	CacheID       string
	CachePath     string
	CacheEnv      []NameVal // values contain {dir}
	CacheKey      []string
	CacheAzureKey string
}

// CacheEnvAt returns the cache variables with {dir} set to root/CachePath.
func (r Runtime) CacheEnvAt(root string) []NameVal {
	dir := root + "/" + r.CachePath
	out := make([]NameVal, len(r.CacheEnv))
	for i, e := range r.CacheEnv {
		out[i] = NameVal{e.Name, strings.ReplaceAll(e.Value, "{dir}", dir)}
	}
	return out
}

// EnvVar is an environment variable of the pipeline or a job. With Var set,
// the value comes from that CI variable instead of Value; with Output, from
// an earlier job's output ("job.name"); with Input, from a value the person
// who started the pipeline by hand typed in; with Context, from the CI
// system (see the Ctx constants). CI templates pass these through
// the environment, never into script text, so they cannot inject commands.
type EnvVar struct{ Name, Value, Var, Output, Input, Context string }

// EnvVar.Context values: facts about the run that only the CI system knows.
const (
	CtxCommit        = "commit"         // the commit this run is for
	CtxTriggerCommit = "trigger_commit" // CD: the commit CI built (when CI started CD), else this run's
	CtxRef           = "ref"            // the branch or tag this run is for (refs/heads/...)
	CtxToken         = "token"          // the run's own short-lived repository token
	CtxAppToken      = "app_token"      // the token the job's app-token step minted
)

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
	// Environment is the deploy environment (e.g. dev, int, prod) the job deploys
	// to. GitHub Actions maps it to a GitHub environment: its variables,
	// approvals and branch rules apply, and its OIDC token names it.
	Environment string
	// Timeout in minutes; 0 means the default, 30. Jobs that wait on AWS
	// (an AMI bake, an instance refresh) need longer.
	Timeout  int
	StartsCD bool // first CD job: runs only after a successful CI run on the default branch, or by hand
	Outputs  []JobOutput
	Env      []EnvVar
	Steps    []Step
}

// JobOutput is a value later jobs read: the content of a step's output file.
type JobOutput struct{ Name, Step string }

// Step kinds. CI templates map the non-"run" kinds to native features.
const (
	StepCheckout      = "checkout"
	StepSetupRuntime  = "setup-runtime"
	StepCloudLogin    = "cloud-login"
	StepRegistryLogin = "registry-login"
	StepUpload        = "upload"
	StepDownload      = "download"
	StepRun           = "run"
	// StepAppToken mints a short-lived GitHub App installation token with
	// contents: write on this repository only (With: client_id_var,
	// private_key_secret); steps read it through CtxAppToken.
	StepAppToken = "app-token"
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
	// Output names a file the step writes; its content becomes the step
	// output OutputName (one line, such as an image reference).
	Output     string
	OutputName string
	// Env is given to this step only (for example the repository token,
	// which no other step of the job sees).
	Env  []EnvVar
	With map[string]string
}

// CD is the deploy pipeline: a separate workflow that takes a released,
// signed image from CI and deploys it to the later environments.
type CD struct {
	Target       ModuleRef
	Workflow     string        // CI workflow whose success starts CD
	Environments []Environment // in deploy order, CI's first
	Jobs         []Job
	ToolRefs     map[string]string // tools.yaml key -> image reference (after mirroring) used by deploy scripts
	SmokePath    string
	SmokeCommand string
	Container    string // ECS container whose image is replaced

	// What CD takes and how a person names one to deploy by hand: Input is
	// the run-by-hand input's key (image, package), Noun "release image",
	// Example the form of a reference.
	Input, Noun, Example string
	What                 string // image, package
	InputHelp            string // "a release image pinned by digest, <registry>/...@sha256:<digest>"
	// RefVar is the variable deploy jobs read the reference from.
	RefVar string

	// Zip packages (Lambda, EC2).
	CandidateBucket, ReleaseBucket       string // blank: from the variables below
	CandidateBucketVar, ReleaseBucketVar string
	// Blob: packages live in Azure Blob Storage, in the containers
	// CandidateBucket and ReleaseBucket of one storage account.
	Blob bool
	// GCS: packages live in Google Cloud Storage, in the buckets
	// CandidateBucket and ReleaseBucket (as on S3, moved with gcloud).
	GCS                               bool
	StorageAccount, StorageAccountVar string // blank account: from the variable
	Slot                              string // Azure Functions: the slot deployed, then swapped
	PackagePrefix                     string // key prefix: <project>
	Alias                             string // Lambda alias moved to each new version
	// EC2: the systemd unit restarted on each instance and the folder that
	// holds releases/<sha256> and the current link.
	Service, InstallDir string
	// BaseAMI and BakeInstanceType: the AMI the ec2-asg bake starts from
	// (an AMI ID or resolve:ssm:<parameter>) and the bake instance's type.
	BaseAMI, BakeInstanceType string
	// BaseImage: the image the vmss bake starts from (URN or resource ID).
	BaseImage string
	// Handler is the Lambda handler a Lambda image starts (its CMD).
	Handler string
	// CacheControl is the static site's Cache-Control for files other than HTML.
	CacheControl string
	// CI is the CI system's id; scripts that talk to the repository host
	// differ by it (Kubernetes: how the deploy branch is pushed).
	CI string

	// Kubernetes (GitOps) target.
	GitOps       string // argocd or flux
	GitOpsTitle  string // Argo CD, Flux
	ManifestsDir string // Kustomize base and overlays in the repository
	ImageName    string // placeholder image name the manifests use
	Namespace    string
	Port         int
	SyncStatus   bool   // wait for the controller's commit status before the smoke test
	LockBranches bool   // deploy branches of environments with approval are pushed by a GitHub App only
	BranchPrefix string // deploy branches: BranchPrefix + environment name
	RepoURL      string // the repository the controller reads, for the cluster setup
}

// IsGitOps reports whether the target deploys through a GitOps controller.
func (cd *CD) IsGitOps() bool { return cd != nil && cd.GitOps != "" }

// First is the environment CI deploys the candidate to.
func (cd *CD) First() Environment { return cd.Environments[0] }

// Later are the environments CD deploys the release to, in order.
func (cd *CD) Later() []Environment { return cd.Environments[1:] }

// LaterTitles names the later environments for prose: "INT and PROD", or
// with conj "or", "INT or PROD"; "QA, UAT and PROD" for three.
func (cd *CD) LaterTitles(conj string) string {
	var t []string
	for _, e := range cd.Later() {
		t = append(t, e.Title)
	}
	return joinWords(t, conj)
}

// Chain is the deploy order, e.g. "DEV -> INT -> PROD".
func (cd *CD) Chain(sep string) string { return titles(cd.Environments, sep) }

// LaterChain is the CD deploy order, e.g. "INT -> PROD".
func (cd *CD) LaterChain(sep string) string { return titles(cd.Later(), sep) }

func titles(envs []Environment, sep string) string {
	var t []string
	for _, e := range envs {
		t = append(t, e.Title)
	}
	return strings.Join(t, sep)
}

// Each formats every environment's title with format (one %s) and joins
// them as prose: which is "all" or "later" (CD's environments only).
func (cd *CD) Each(format, conj, which string) string {
	envs := cd.Environments
	if which == "later" {
		envs = cd.Later()
	}
	var w []string
	for _, e := range envs {
		w = append(w, strings.ReplaceAll(format, "%s", e.Title))
	}
	return joinWords(w, conj)
}

// joinWords joins "a", "b" and "c" as "a, b and c".
func joinWords(w []string, conj string) string {
	if len(w) < 2 {
		return strings.Join(w, "")
	}
	return strings.Join(w[:len(w)-1], ", ") + " " + conj + " " + w[len(w)-1]
}

// Environment is one deploy environment.
type Environment struct {
	Name      string // from deploy.environments, e.g. dev, int, prod
	Title     string
	Pipeline  string     // "CI" or "CD": which pipeline deploys here
	Approval  bool       // a person approves each deploy
	Identity  string     // cloud identity of its deploy job; empty when it needs none
	Variables []Variable // set on the environment in the CI system
	Secrets   []Variable // environment secrets
	// GitOps targets: the branch the cluster applies, and the commit status
	// the controller reports on it (StatusContext is a prefix for Flux).
	Branch        string
	StatusContext string
	// Locked: only the deploy GitHub App may push Branch (a ruleset the team
	// applies); the deploy job pushes with that App's token, not the run's.
	Locked bool
}

// LockedList formats each locked environment with format, where %s is the
// title, %n the name and %b the deploy branch, joined as prose.
func (cd *CD) LockedList(format, conj string) string {
	var w []string
	for _, e := range cd.Locked() {
		w = append(w, strings.NewReplacer("%s", e.Title, "%n", e.Name, "%b", e.Branch).Replace(format))
	}
	return joinWords(w, conj)
}

// Locked are the environments whose deploy branches only the deploy App may push.
func (cd *CD) Locked() []Environment {
	var out []Environment
	for _, e := range cd.Environments {
		if e.Locked {
			out = append(out, e)
		}
	}
	return out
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
	Environment string // deploy roles: the only environment the role trusts
	Subject     string // exact OIDC subject the role's trust policy allows
}

// Artifact is something the pipeline produces.
type Artifact struct{ Name, Description string }

// ToolKeys lists the tools.yaml keys of every pinned tool the CI and CD
// pipelines run, sorted.
func (p *Pipeline) ToolKeys() []string {
	seen := map[string]bool{}
	var out []string
	for _, j := range p.AllJobs() {
		for _, s := range j.Steps {
			if s.Tool != "" && !seen[s.Tool] {
				seen[s.Tool] = true
				out = append(out, s.Tool)
			}
		}
	}
	if p.CD != nil {
		for k := range p.CD.ToolRefs {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return out
}

// AllJobs lists the CI jobs, then the CD jobs.
func (p *Pipeline) AllJobs() []Job {
	out := append([]Job(nil), p.Jobs...)
	if p.CD != nil {
		out = append(out, p.CD.Jobs...)
	}
	return out
}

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

// capFirst upper-cases the first letter: "merge request" -> "Merge request".
func capFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// TimeoutMin is the job's time limit in minutes.
func (j Job) TimeoutMin() int {
	if j.Timeout > 0 {
		return j.Timeout
	}
	return 30
}
