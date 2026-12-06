package assess

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Evidence points at what a finding is about.
type Evidence struct {
	Pos  Pos    `json:"pos"`
	Text string `json:"text,omitempty"`
}

// outcome is what a check found.
type outcome struct {
	result   string
	message  string
	evidence []Evidence
	settings bool // unknown because it lives in the CI system's settings
}

type checkFunc func(a *analysis) outcome

// checks maps each control in controls.yaml to its check. Checks look only
// at the observed model, so they work for every platform with a reader.
var checks = map[string]checkFunc{
	"GP-PI-01": checkPermissionsSet,
	"GP-PI-02": checkWriteScopesOnPR,
	"GP-PI-03": checkPullRequestTarget,
	"GP-PI-04": checkActionsPinned,
	"GP-PI-05": checkImagesPinned,
	"GP-PI-06": checkInjection,
	"GP-PI-07": checkPersistCredentials,
	"GP-PI-08": checkPRNeverPublishes,
	"GP-CR-01": checkNoStaticKeys,
	"GP-CR-02": checkCloudLoginOnPR,
	"GP-CR-03": checkDeployIdentityPerEnv,
	"GP-CR-04": checkSecretsNotPrinted,
	"GP-CS-01": checkSecretScan,
	"GP-CS-02": func(a *analysis) outcome { return a.role("sast", "static analysis") },
	"GP-CS-03": func(a *analysis) outcome { return a.role("sca", "dependency scanning") },
	"GP-CS-04": checkIaCScan,
	"GP-QG-01": checkGatesEnforce,
	"GP-QG-02": checkThreshold,
	"GP-QG-03": checkExceptionsFile,
	"GP-QG-04": checkScansBeforePublish,
	"GP-CT-01": checkImageScanned,
	"GP-CT-02": checkBaseImagesPinned,
	"GP-CT-03": checkNonRoot,
	"GP-SC-01": checkSBOM,
	"GP-SC-02": checkSBOMAttested,
	"GP-SC-03": checkSigned,
	"GP-SC-04": checkVerifyBeforeDeploy,
	"GP-SC-05": checkBuildOnce,
	"GP-SC-06": checkDeployByDigest,
	"GP-DP-01": checkEnvironmentOrder,
	"GP-DP-02": checkApprovals,
	"GP-DP-03": checkSmokeTests,
	"GP-DP-04": checkDeployConcurrency,
	"GP-DP-05": checkClusterCredentials,
	"GP-MT-01": checkDependencyUpdates,
}

// analysis is the observed model plus what the checks derive from it.
type analysis struct {
	o      *Observed
	failOn string
	jobs   []*Job
	// extra roles a called pipeline's jobs inherit from what their caller needs
	callerRoles map[*Pipeline]map[string]bool
}

func newAnalysis(o *Observed, failOn string) *analysis {
	a := &analysis{o: o, failOn: failOn, callerRoles: map[*Pipeline]map[string]bool{}}
	for _, p := range o.Pipelines {
		a.jobs = append(a.jobs, p.Jobs...)
	}
	for _, j := range a.jobs {
		if j.Called == nil {
			continue
		}
		m := a.callerRoles[j.Called]
		if m == nil {
			m = map[string]bool{}
			a.callerRoles[j.Called] = m
		}
		for _, anc := range a.ancestors(j) {
			for r := range jobRoles(anc) {
				m[r] = true
			}
		}
	}
	return a
}

func pos(p Pos) Evidence { return Evidence{Pos: p} }

func at(p Pos, format string, args ...any) Evidence {
	return Evidence{Pos: p, Text: fmt.Sprintf(format, args...)}
}

// ---- derived facts ----

// restrictRE matches conditions that keep a job or step off pull requests.
var restrictRE = regexp.MustCompile(`github\.event_name\s*==\s*'(push|workflow_dispatch|release|schedule|workflow_run|merge_group)'|github\.event_name\s*!=\s*'pull_request|github\.ref\s*==|github\.ref_name\s*==|startsWith\(\s*github\.ref\s*,\s*'refs/(tags|heads)/|github\.ref_type\s*==\s*'tag'|github\.event\.workflow_run\.`)

var prEvents = []string{"pull_request", "pull_request_target", "merge_request_event"}

func restricted(cond string) bool { return restrictRE.MatchString(cond) }

// stepRestricted: the step never runs for pull requests.
func stepRestricted(s *Step) bool { return s.NoPR || restricted(s.If) }

// alwaysRE matches conditions that run a job even when a job it needs was
// skipped or failed.
var alwaysRE = regexp.MustCompile(`always\(\)|succeededOrFailed\(\)|failed\(\)|canceled\(\)`)

// restrictedJob: the job (or a job it needs) never runs for pull requests.
func (a *analysis) restrictedJob(j *Job) bool {
	if j.NoPR || restricted(j.If) {
		return true
	}
	if alwaysRE.MatchString(j.If) {
		return false
	}
	for _, anc := range a.ancestors(j) {
		if anc.NoPR || restricted(anc.If) {
			return true
		}
	}
	return false
}

// platforms lists the platforms of the pipelines, sorted.
func (a *analysis) platforms() []string {
	var out []string
	for _, p := range a.o.Pipelines {
		out = append(out, p.Platform)
	}
	sort.Strings(out)
	return dedupe(out)
}

// onlyGitHub keeps the GitHub Actions pipelines: token permissions,
// pull_request_target and action pinning are GitHub concepts.
func (a *analysis) gitHubPipelines() []*Pipeline {
	var out []*Pipeline
	for _, p := range a.o.Pipelines {
		if p.Platform == "github-actions" {
			out = append(out, p)
		}
	}
	return out
}

// tokenSettings names where each platform keeps its job token's access.
var tokenSettings = map[string]string{
	"gitlab-ci":       "GitLab: Settings > CI/CD > Job token permissions",
	"azure-pipelines": "Azure DevOps: Project settings > Pipelines > Settings (limit job authorization scope)",
}

// runsOnPR reports whether a job runs for pull requests.
func (a *analysis) runsOnPR(j *Job) bool {
	return j.Pipeline.HasTrigger(prEvents...) && !a.restrictedJob(j)
}

// ancestors are the jobs j needs, directly or not, in its pipeline.
func (a *analysis) ancestors(j *Job) []*Job {
	var out []*Job
	seen := map[string]bool{}
	var walk func(*Job)
	walk = func(x *Job) {
		for _, n := range x.Needs {
			if seen[n] {
				continue
			}
			seen[n] = true
			if d := x.Pipeline.Job(n); d != nil {
				out = append(out, d)
				walk(d)
			}
		}
	}
	walk(j)
	return out
}

func jobRoles(j *Job) map[string]bool {
	m := map[string]bool{}
	for _, s := range j.AllSteps() {
		for _, t := range s.Tools {
			for _, r := range t.Roles {
				m[r] = true
			}
		}
	}
	return m
}

// pipelineRoles are the roles of every job of p.
func pipelineRoles(p *Pipeline) map[string]bool {
	m := map[string]bool{}
	for _, j := range p.Jobs {
		for r := range jobRoles(j) {
			m[r] = true
		}
	}
	return m
}

// upstreamRoles are the roles of the pipelines whose completion starts p.
func (a *analysis) upstreamRoles(p *Pipeline) map[string]bool {
	m := map[string]bool{}
	for _, name := range p.Upstream {
		for _, q := range a.o.Pipelines {
			if q != p && (q.Name == name || q.Pos.File == name) {
				for r := range pipelineRoles(q) {
					m[r] = true
				}
			}
		}
	}
	for r := range a.callerRoles[p] {
		m[r] = true
	}
	return m
}

// rolesBefore are the roles available before step index i of job j runs:
// upstream pipelines, the jobs j needs, and j's earlier steps.
func (a *analysis) rolesBefore(j *Job, i int) map[string]bool {
	m := a.upstreamRoles(j.Pipeline)
	for _, anc := range a.ancestors(j) {
		for r := range jobRoles(anc) {
			m[r] = true
		}
	}
	steps := j.AllSteps()
	for k := 0; k < i && k < len(steps); k++ {
		for _, t := range steps[k].Tools {
			for _, r := range t.Roles {
				m[r] = true
			}
		}
	}
	return m
}

type useAt struct {
	job  *Job
	step *Step
	use  ToolUse
}

// uses lists every use of a tool with role.
func (a *analysis) uses(role string) []useAt {
	var out []useAt
	for _, j := range a.jobs {
		for _, s := range j.Steps {
			for _, u := range s.Tools {
				for _, r := range u.Roles {
					if r == role {
						out = append(out, useAt{j, s, u})
					}
				}
			}
		}
	}
	return out
}

func (a *analysis) hasRole(role string) bool { return len(a.uses(role)) > 0 }

// opaque reports whether something the tool cannot see into might do
// what a missing control asks for.
func (a *analysis) opaque() bool { return len(a.o.Opaque)+len(a.o.Unresolved) > 0 }

// missing is the outcome when nothing was found: unknown when opaque steps
// or unresolved references might do it, else fail.
func (a *analysis) missing(what string) outcome {
	if a.opaque() {
		var ev []Evidence
		for _, r := range append(append([]Ref(nil), a.o.Opaque...), a.o.Unresolved...) {
			ev = append(ev, at(r.Pos, "%s", r.Ref))
		}
		return outcome{result: Unknown, message: fmt.Sprintf("no %s found; check whether the steps listed do it", what), evidence: limit(ev)}
	}
	return outcome{result: Fail, message: fmt.Sprintf("no %s found", what)}
}

// role checks that a tool with role runs somewhere.
func (a *analysis) role(role, what string) outcome {
	us := a.uses(role)
	if len(us) == 0 {
		return a.missing(what)
	}
	return found(us, what)
}

func found(us []useAt, what string) outcome {
	golden := false
	var titles []string
	var ev []Evidence
	seen := map[string]bool{}
	for _, u := range us {
		golden = golden || u.use.Golden
		if !seen[u.use.Title] {
			seen[u.use.Title] = true
			titles = append(titles, u.use.Title)
			ev = append(ev, Evidence{Pos: u.step.Pos, Text: u.use.Text})
		}
	}
	res := Pass
	if !golden {
		res = Equivalent
	}
	return outcome{result: res, message: fmt.Sprintf("%s: %s", what, strings.Join(titles, ", ")), evidence: ev}
}

func limit(ev []Evidence) []Evidence {
	if len(ev) > 10 {
		return ev[:10]
	}
	return ev
}

// stepText is everything a step says: action, inputs, run text, env.
func stepText(s *Step) string {
	var b strings.Builder
	b.WriteString(s.Uses + "\n" + withLines(s.With) + withLines(s.Env) + s.Run + "\n")
	return b.String()
}

func isCheckout(s *Step) bool {
	n := strings.ToLower(actionName(s.Uses))
	return strings.HasPrefix(n, "actions/checkout") || strings.HasPrefix(n, "checkout:")
}

// ---- cloud logins and keys ----

var cloudLoginActions = []string{"aws-actions/configure-aws-credentials", "azure/login", "google-github-actions/auth", "oracle-actions/configure-oci-credentials"}
var cloudLoginRunRE = regexp.MustCompile(`audience=api://AzureADTokenExchange|\bAZURE_FEDERATED_TOKEN_FILE=\$HOME/|\baws\s+sts\s+assume-role|\baz\s+login\b|\bgcloud\s+auth\s+(login|activate-service-account)\b|\bwithAWS\s*\(`)

// serviceConnectionInputs are Azure Pipelines task inputs that name a
// service connection to a cloud: the task logs in with it.
var serviceConnectionInputs = []string{"awsCredentials", "azureSubscription", "connectedServiceNameARM", "azureResourceManagerConnection", "ConnectedServiceName"}

func isCloudLogin(s *Step) bool {
	n := strings.ToLower(actionName(s.Uses))
	for _, a := range cloudLoginActions {
		if n == a {
			return true
		}
	}
	if serviceConnection(s) != "" {
		return true
	}
	return cloudLoginRunRE.MatchString(s.Run)
}

// serviceConnection is the cloud service connection an Azure task uses.
func serviceConnection(s *Step) string {
	if !strings.HasPrefix(s.Uses, "task:") {
		return ""
	}
	for _, k := range serviceConnectionInputs {
		if v := s.With[k]; v != "" {
			return v
		}
	}
	return ""
}

// roleRunRE finds the role a shell login assumes.
// Azure federated logins name the managed identity by its client ID.
var roleRunRE = regexp.MustCompile(`(?:--role-arn|ROLE_ARN=|AZURE_CLIENT_ID=|--username|\brole\s*:)\s*["']?(\$\{?\w+\}?|\$\(\w[\w.]*\)|arn:aws:iam::\d+:role/[\w+=,.@/-]+)`)

// loginRole is the role or identity a cloud login step uses.
func loginRole(s *Step) string {
	for _, k := range roleInputs {
		if v := s.With[k]; v != "" {
			return v
		}
	}
	if c := serviceConnection(s); c != "" {
		return c
	}
	for _, m := range roleRunRE.FindAllStringSubmatch(s.Run, -1) {
		if v := m[1]; v != "$ROLE_ARN" && v != "${ROLE_ARN}" {
			// A shell variable the step's own env sets: report its source.
			if e, ok := s.Env[strings.Trim(v, "${}")]; ok && e != "" {
				return e
			}
			return v
		}
	}
	return ""
}

// inheritedIdentity is a login that reuses the identity an earlier step of
// the same job exported (Azure: AZURE_CLIENT_ID through the job environment).
func inheritedIdentity(role string) bool {
	return role == "$AZURE_CLIENT_ID" || role == "${AZURE_CLIENT_ID}"
}

var staticKeyRE = regexp.MustCompile(`(?i)secrets\.(AWS_ACCESS_KEY_ID|AWS_SECRET_ACCESS_KEY|AZURE_CREDENTIALS|AZURE_CLIENT_SECRET|ARM_CLIENT_SECRET|GCP_SA_KEY|GCP_CREDENTIALS|GOOGLE_CREDENTIALS|GOOGLE_APPLICATION_CREDENTIALS|\w*SERVICE_ACCOUNT_KEY|\w*_SA_KEY|OCI_\w*KEY)\b`)
var staticKeyInputs = []string{"aws-secret-access-key", "client-secret", "creds", "credentials_json", "credentials-json"}

// staticKeyVarRE finds stored cloud keys read as CI variables on GitLab
// ($NAME), Azure Pipelines ($(NAME)) and Jenkins (credential bindings).
var staticKeyVarRE = regexp.MustCompile(`\$\{?\(?(AWS_SECRET_ACCESS_KEY|AZURE_CLIENT_SECRET|ARM_CLIENT_SECRET|GCP_SA_KEY|GCP_CREDENTIALS|GOOGLE_CREDENTIALS|\w*SERVICE_ACCOUNT_KEY|\w*_SA_KEY)\b|aws\s+configure\s+set\s+aws_secret_access_key|AmazonWebServicesCredentialsBinding|withAWS\s*\(\s*credentials\s*:|azureServicePrincipal\s*\(|(?m)^(AWS_SECRET_ACCESS_KEY|AZURE_CLIENT_SECRET|ARM_CLIENT_SECRET): credentials\(`)

// assignedRE finds a variable a script sets itself (from a federated login).
func assigned(text, name string) bool {
	return regexp.MustCompile(`(?m)(^|[\s;])(export\s+)?(\w+=\S*\s+)*` + regexp.QuoteMeta(name) + `=`).MatchString(text)
}

// ---- checks ----

func checkPermissionsSet(a *analysis) outcome {
	var fails, partials []Evidence
	n := 0
	var elsewhere []string
	for _, pl := range a.platforms() {
		if t := tokenSettings[pl]; t != "" {
			elsewhere = append(elsewhere, t)
		}
	}
	for _, p := range a.gitHubPipelines() {
		if p.CalledOnly {
			continue // a called workflow gets at most its caller's permissions
		}
		n++
		switch {
		case p.Permissions == nil:
			fails = append(fails, at(p.Pos, "no top-level permissions: the token gets the repository's default access"))
		case p.Permissions.All == "write-all":
			fails = append(fails, at(p.Permissions.Pos, "permissions: write-all gives every job write access"))
		case len(p.Permissions.Writes()) > 0:
			partials = append(partials, at(p.Permissions.Pos, "top-level write scopes: %s", strings.Join(p.Permissions.Writes(), ", ")))
		}
	}
	switch {
	case n == 0 && len(elsewhere) > 0:
		return outcome{result: Unknown, settings: true, message: "the job token's access is set outside the pipeline files; confirm it is read-only by default (" + strings.Join(elsewhere, "; ") + ")"}
	case n == 0:
		return outcome{result: NA}
	case len(fails) > 0:
		return outcome{result: Fail, message: fmt.Sprintf("%d of %d pipelines leave the token at the repository default or write-all", len(fails), n), evidence: append(fails, partials...)}
	case len(partials) > 0:
		return outcome{result: Partial, message: "write scopes granted to every job", evidence: partials}
	}
	return outcome{result: Pass, message: "every pipeline sets read-only or empty permissions"}
}

func effectivePerms(j *Job) *Permissions {
	if j.Permissions != nil {
		return j.Permissions
	}
	return j.Pipeline.Permissions
}

func checkWriteScopesOnPR(a *analysis) outcome {
	var bad []Evidence
	any := false
	for _, j := range a.jobs {
		w := effectivePerms(j).Writes()
		if len(w) == 0 {
			continue
		}
		any = true
		if a.runsOnPR(j) {
			bad = append(bad, at(j.Pos, "job %s runs on pull requests with %s", j.ID, strings.Join(w, ", ")))
		}
	}
	switch {
	case len(bad) > 0:
		return outcome{result: Fail, message: "jobs that run for pull requests hold write or OIDC scopes", evidence: bad}
	case !any:
		return outcome{result: Pass, message: "no job is granted write or OIDC scopes"}
	}
	return outcome{result: Pass, message: "write and OIDC scopes only in jobs that do not run for pull requests"}
}

var headCheckoutRE = regexp.MustCompile(`github\.event\.pull_request\.head|github\.head_ref`)

func checkPullRequestTarget(a *analysis) outcome {
	var bad []Evidence
	for _, p := range a.o.Pipelines {
		if !p.HasTrigger("pull_request_target") {
			continue
		}
		msg := "runs on pull_request_target, which gives code from forks a write token and secrets"
		for _, j := range p.Jobs {
			for _, s := range j.Steps {
				if isCheckout(s) && headCheckoutRE.MatchString(s.With["ref"]) {
					msg = "runs on pull_request_target and checks out the pull request's code with a write token and secrets"
				}
			}
		}
		bad = append(bad, at(p.Pos, "%s", msg))
	}
	if len(bad) > 0 {
		return outcome{result: Fail, message: "workflows run untrusted pull requests with secrets", evidence: bad}
	}
	if len(a.gitHubPipelines()) == 0 {
		return outcome{result: NA, message: "no GitHub Actions workflows"}
	}
	return outcome{result: Pass, message: "no pull_request_target workflows"}
}

var shaPinnedRE = regexp.MustCompile(`@[0-9a-f]{40}$`)

func checkActionsPinned(a *analysis) outcome {
	var bad []Evidence
	total := 0
	seen := map[string]bool{}
	check := func(ref string, p Pos) {
		if ref == "" || strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "docker://") {
			return
		}
		total++
		if key := p.File + " " + ref; !shaPinnedRE.MatchString(ref) && !seen[key] {
			seen[key] = true
			bad = append(bad, at(p, "%s is not pinned to a commit SHA", ref))
		}
	}
	for _, j := range a.jobs {
		if j.Pipeline.Platform != "github-actions" {
			continue // task and step names elsewhere are not repository references
		}
		check(j.Calls, j.Pos)
		for _, s := range j.Steps {
			check(s.Uses, s.Pos)
		}
	}
	for _, p := range a.o.Pipelines {
		for _, inc := range p.Includes {
			total++
			if key := inc.Pos.File + " " + inc.Ref; !inc.Pinned && !seen[key] {
				seen[key] = true
				bad = append(bad, at(inc.Pos, "%s is not pinned to a commit SHA", inc.Ref))
			}
		}
	}
	switch {
	case total == 0:
		return outcome{result: NA, message: "no third-party actions, templates or libraries"}
	case len(bad) > 0:
		return outcome{result: Fail, message: fmt.Sprintf("%d action, template or library references are not pinned to a commit SHA", len(bad)), evidence: bad}
	}
	return outcome{result: Pass, message: fmt.Sprintf("all %d action, template or library references pinned by SHA", total)}
}

// Check runs the checks of the given controls on o and returns the
// evidence of each that is not met (fail or partial), for front ends such
// as validate that apply a few controls to files they already know.
func Check(o *Observed, ids ...string) map[string][]Evidence {
	a := newAnalysis(o, "high")
	out := map[string][]Evidence{}
	for _, id := range ids {
		c := checks[id]
		if c == nil {
			continue
		}
		if r := c(a); r.result == Fail || r.result == Partial {
			out[id] = r.evidence
		}
	}
	return out
}

func checkImagesPinned(a *analysis) outcome {
	var bad []Evidence
	total := 0
	seen := map[string]bool{}
	check := func(img Image) {
		total++
		if !strings.Contains(img.Ref, "@sha256:") && !seen[img.Ref] {
			seen[img.Ref] = true
			bad = append(bad, at(img.Pos, "%s", img.Ref))
		}
	}
	for _, j := range a.jobs {
		for _, img := range j.Images {
			check(img)
		}
		for _, s := range j.Steps {
			for _, img := range s.Images {
				check(img)
			}
		}
	}
	switch {
	case total == 0:
		return outcome{result: NA, message: "the pipeline runs no container images"}
	case len(bad) > 0:
		return outcome{result: Fail, message: fmt.Sprintf("%d images are not pinned by digest", len(bad)), evidence: bad}
	}
	return outcome{result: Pass, message: fmt.Sprintf("all %d image references pinned by digest", total)}
}

// injectionRE matches untrusted event data expanded into script text.
var injectionRE = regexp.MustCompile(`\$\{\{[^}]*(github\.event\.(issue\.(title|body)|pull_request\.(title|body|head\.ref|head\.label|head\.repo\.default_branch)|comment\.body|review\.body|review_comment\.body|pages\.[^}]*page_name|commits[^}]*\.(message|author\.(email|name))|head_commit\.(message|author\.(email|name))|workflow_run\.(head_branch|head_commit\.(message|author\.(email|name))|display_title))|github\.head_ref)[^}]*\}\}`)

// injectionOtherRE matches untrusted values that Azure Pipelines (macro
// syntax) and Jenkins (Groovy string interpolation) paste into script text
// before the shell runs it.
var injectionOtherRE = regexp.MustCompile(`\$\((Build\.SourceBranch|Build\.SourceBranchName|Build\.SourceVersionMessage|Build\.RequestedFor|System\.PullRequest\.SourceBranch|System\.PullRequest\.SourceBranchName|System\.PullRequest\.PullRequestTitle)\)|\$\{\{\s*variables\[?'?\.?(Build\.SourceBranch|Build\.SourceBranchName|Build\.SourceVersionMessage|System\.PullRequest\.SourceBranch)|\$\{\s*env\.(CHANGE_TITLE|CHANGE_BRANCH|CHANGE_AUTHOR\w*|BRANCH_NAME|GIT_BRANCH|TAG_NAME)\s*\}`)

func checkInjection(a *analysis) outcome {
	var bad []Evidence
	for _, j := range a.jobs {
		for _, s := range j.Steps {
			for _, text := range []string{s.Run, s.With["script"]} {
				if m := injectionRE.FindString(text); m != "" {
					bad = append(bad, at(s.Pos, "%s", m))
				} else if j.Pipeline.Platform != "github-actions" {
					if m := injectionOtherRE.FindString(text); m != "" {
						bad = append(bad, at(s.Pos, "%s", m))
					}
				}
			}
		}
	}
	if len(bad) > 0 {
		return outcome{result: Fail, message: "untrusted event data expanded directly into scripts", evidence: bad}
	}
	if len(a.jobs) == 0 {
		return outcome{result: NA}
	}
	return outcome{result: Pass, message: "no untrusted event data in script text"}
}

func checkPersistCredentials(a *analysis) outcome {
	var bad []Evidence
	n := 0
	for _, j := range a.jobs {
		for _, s := range j.Steps {
			if !isCheckout(s) {
				continue
			}
			n++
			if !strings.EqualFold(s.With["persist-credentials"], "false") {
				bad = append(bad, at(s.Pos, "checkout in job %s keeps the token", j.ID))
			}
		}
	}
	switch {
	case n == 0:
		return outcome{result: NA, message: "no checkout steps"}
	case len(bad) == n:
		return outcome{result: Fail, message: "no checkout sets persist-credentials: false", evidence: limit(bad)}
	case len(bad) > 0:
		return outcome{result: Partial, message: fmt.Sprintf("%d of %d checkouts keep the token", len(bad), n), evidence: limit(bad)}
	}
	return outcome{result: Pass, message: "every checkout sets persist-credentials: false"}
}

var publishRoles = []string{"push", "promote", "sign", "deploy"}

func checkPRNeverPublishes(a *analysis) outcome {
	var bad []Evidence
	any := false
	for _, j := range a.jobs {
		for _, s := range j.AllSteps() {
			for _, r := range publishRoles {
				if !s.HasRole(r) {
					continue
				}
				any = true
				if a.runsOnPR(j) && !stepRestricted(s) {
					bad = append(bad, at(s.Pos, "job %s: %s runs for pull requests", j.ID, r))
				}
				break
			}
		}
	}
	switch {
	case len(bad) > 0:
		return outcome{result: Fail, message: "pull requests can publish or deploy", evidence: limit(bad)}
	case !any:
		return outcome{result: NA, message: "nothing is published or deployed"}
	}
	return outcome{result: Pass, message: "publish and deploy steps run only outside pull requests"}
}

func checkNoStaticKeys(a *analysis) outcome {
	var bad []Evidence
	logins := false
	scan := func(text string, p Pos) {
		for _, m := range dedupe(staticKeyRE.FindAllString(text, -1)) {
			bad = append(bad, at(p, "%s", m))
		}
	}
	scanVars := func(text, jobText string, p Pos) {
		for _, m := range staticKeyVarRE.FindAllStringSubmatch(text, -1) {
			if m[1] != "" && assigned(jobText, m[1]) {
				continue // set by the job itself, e.g. from a federated login
			}
			bad = append(bad, at(p, "%s", m[0]))
		}
	}
	for _, p := range a.o.Pipelines {
		scan(withLines(p.Env), p.Pos)
		if p.Platform != "github-actions" {
			scanVars(withLines(p.Env), "", p.Pos)
		}
	}
	var settings []Evidence
	for _, j := range a.jobs {
		scan(withLines(j.Env), j.Pos)
		other := j.Pipeline.Platform != "github-actions"
		var jobText string
		if other {
			for _, s := range j.Steps {
				jobText += stepText(s)
			}
			scanVars(withLines(j.Env), jobText, j.Pos)
		}
		for _, s := range j.Steps {
			if other {
				scanVars(stepText(s), jobText, s.Pos)
			}
			if c := serviceConnection(s); c != "" {
				logins = true
				settings = append(settings, at(s.Pos, "service connection %s", c))
				continue
			}
			flagged := false
			if isCloudLogin(s) {
				logins = true
				for _, k := range staticKeyInputs {
					if s.With[k] != "" {
						bad = append(bad, at(s.Pos, "%s: %s", actionName(s.Uses), k))
						flagged = true
					}
				}
			}
			if !flagged {
				scan(stepText(s), s.Pos)
			}
		}
	}
	switch {
	case len(bad) > 0:
		return outcome{result: Fail, message: "long-lived cloud keys stored as CI secrets", evidence: limit(dedupeEvidence(bad))}
	case !logins:
		return outcome{result: NA, message: "the pipeline does not log in to a cloud"}
	case len(settings) > 0:
		return outcome{result: Unknown, settings: true, message: "logins use service connections: confirm each uses workload identity federation (OIDC), not stored keys", evidence: limit(dedupeEvidence(settings))}
	}
	return outcome{result: Pass, message: "cloud logins use federation (OIDC); no stored cloud keys"}
}

func checkCloudLoginOnPR(a *analysis) outcome {
	var bad []Evidence
	any := false
	for _, j := range a.jobs {
		for _, s := range j.AllSteps() {
			if !isCloudLogin(s) {
				continue
			}
			any = true
			if a.runsOnPR(j) && !stepRestricted(s) {
				bad = append(bad, at(s.Pos, "job %s logs in to the cloud on pull requests", j.ID))
			}
		}
	}
	switch {
	case len(bad) > 0:
		return outcome{result: Fail, message: "cloud identity available to pull requests", evidence: bad}
	case !any:
		return outcome{result: NA, message: "the pipeline does not log in to a cloud"}
	}
	return outcome{result: Pass, message: "cloud logins only on the default branch or in deploy environments"}
}

var roleInputs = []string{"role-to-assume", "client-id", "workload_identity_provider", "service_account"}

func checkDeployIdentityPerEnv(a *analysis) outcome {
	byEnv := map[string][]string{}
	var ev []Evidence
	for _, j := range a.jobs {
		if j.Environment == "" {
			continue
		}
		last := ""
		for _, s := range j.Steps {
			if !isCloudLogin(s) {
				continue
			}
			role := loginRole(s)
			if inheritedIdentity(role) && last != "" {
				continue // the same identity as the job's earlier login
			}
			last = role
			// A ${{ vars.X }} or ${{ secrets.X }} in a job with an environment
			// reads that environment's value, so it differs per environment;
			// so does a GitLab variable (environment scope) or an Azure
			// variable (the environment's variable group).
			envScoped := strings.Contains(role, "vars.") || strings.Contains(role, "secrets.")
			if p := j.Pipeline.Platform; (p == "gitlab-ci" || p == "azure-pipelines") && strings.HasPrefix(role, "$") {
				envScoped = true
			}
			if envScoped {
				role = j.Environment + ":" + role
			}
			byEnv[j.Environment] = append(byEnv[j.Environment], role)
			ev = append(ev, at(s.Pos, "%s: %s", j.Environment, role))
		}
	}
	if len(byEnv) < 2 {
		return outcome{result: NA, message: "fewer than two environments log in to a cloud"}
	}
	owner := map[string]string{}
	var shared []string
	for env, roles := range byEnv {
		for _, r := range roles {
			if r == "" {
				return outcome{result: Unknown, message: "a deploy login names no role", evidence: ev}
			}
			if o, ok := owner[r]; ok && o != env {
				shared = append(shared, r)
			}
			owner[r] = env
		}
	}
	if len(shared) > 0 {
		sort.Strings(shared)
		return outcome{result: Fail, message: "environments share a deploy identity: " + strings.Join(dedupe(shared), ", "), evidence: ev}
	}
	return outcome{result: Pass, message: "each environment uses its own deploy identity", evidence: ev}
}

var echoSecretRE = regexp.MustCompile(`\b(echo|printf|Write-Host|Write-Output)\b[^\n]*\$\{\{\s*secrets\.`)

func checkSecretsNotPrinted(a *analysis) outcome {
	var bad []Evidence
	for _, j := range a.jobs {
		for _, s := range j.Steps {
			if m := echoSecretRE.FindString(s.Run); m != "" {
				bad = append(bad, at(s.Pos, "%s", snippet(m)))
			}
		}
	}
	if len(bad) > 0 {
		return outcome{result: Fail, message: "steps print secrets", evidence: bad}
	}
	if len(a.jobs) == 0 {
		return outcome{result: NA}
	}
	return outcome{result: Pass, message: "no step prints a secret"}
}

func checkSecretScan(a *analysis) outcome {
	out := a.role("secrets", "secret scanning")
	if out.result != Pass && out.result != Equivalent {
		return out
	}
	hint := "set fetch-depth: 0"
	for _, u := range a.uses("secrets") {
		j := u.job
		switch j.Pipeline.Platform {
		case "gitlab-ci":
			if j.Env["GIT_DEPTH"] == "0" || (j.Env["GIT_DEPTH"] == "" && j.Pipeline.Env["GIT_DEPTH"] == "0") {
				return out
			}
			hint = "set the job variable GIT_DEPTH: \"0\""
		case "azure-pipelines":
			hint = "set fetchDepth: 0 on the checkout step"
		case "github-actions":
		default:
			return out // Jenkins: the clone depth is set in the job's SCM settings
		}
		for _, s := range j.Steps {
			if isCheckout(s) && s.With["fetch-depth"] == "0" {
				return out
			}
		}
	}
	out.result = Partial
	out.message += "; the checkout is shallow, so only the latest commit is scanned (" + hint + ")"
	return out
}

func checkIaCScan(a *analysis) outcome {
	if len(a.o.Repo.IaC) == 0 && len(a.o.Repo.Dockerfiles) == 0 {
		return outcome{result: NA, message: "no Terraform, Kubernetes manifests, Helm charts or Dockerfiles"}
	}
	return a.role("iac", "IaC/Dockerfile scanning")
}

var gateRoles = []string{"secrets", "sast", "sca", "image-scan"}

func checkGatesEnforce(a *analysis) outcome {
	var yes, no, settings []string
	var ev []Evidence
	for _, r := range gateRoles {
		us := a.uses(r)
		if len(us) == 0 {
			continue
		}
		state := "no"
		var last useAt
		for _, u := range us {
			switch {
			case u.use.Gate == "yes":
				state = "yes"
			case u.use.Gate == "settings" && state == "no":
				state = "settings"
			}
			last = u
		}
		switch state {
		case "yes":
			yes = append(yes, r)
		case "settings":
			settings = append(settings, r)
			ev = append(ev, at(last.step.Pos, "%s: pass or fail is set in %s", r, last.use.Title))
		default:
			no = append(no, r)
			ev = append(ev, Evidence{Pos: last.step.Pos, Text: r + ": " + last.use.Text})
		}
	}
	switch {
	case len(yes)+len(no)+len(settings) == 0:
		return outcome{result: NA, message: "no scanners"}
	case len(no) > 0 && len(yes)+len(settings) == 0:
		return outcome{result: Fail, message: "no scanner fails the build: " + strings.Join(no, ", "), evidence: ev}
	case len(no) > 0:
		return outcome{result: Partial, message: "scanners that never fail the build: " + strings.Join(no, ", "), evidence: ev}
	case len(settings) > 0:
		return outcome{result: Unknown, settings: true, message: "gating is decided in the tool's settings for: " + strings.Join(settings, ", "), evidence: ev}
	}
	return outcome{result: Pass, message: "every scanner fails the build: " + strings.Join(yes, ", ")}
}

func checkThreshold(a *analysis) outcome {
	limitRank := severityRank[a.failOn]
	var ev, bad []Evidence
	for _, r := range gateRoles {
		for _, u := range a.uses(r) {
			if u.use.Gate != "yes" || u.use.Threshold == "" {
				continue
			}
			e := at(u.step.Pos, "%s gates at %s", u.use.Title, u.use.Threshold)
			ev = append(ev, e)
			if severityRank[u.use.Threshold] > limitRank {
				bad = append(bad, e)
			}
		}
	}
	switch {
	case len(ev) == 0:
		return outcome{result: NA, message: "no gate with a severity threshold"}
	case len(bad) > 0:
		return outcome{result: Fail, message: fmt.Sprintf("gates allow findings at %s and above to pass", a.failOn), evidence: bad}
	}
	return outcome{result: Pass, message: fmt.Sprintf("gates fail at %s or lower", a.failOn), evidence: limit(ev)}
}

var ignoreFlagRE = regexp.MustCompile(`--ignorefile|\.trivyignore|--baseline|\.gitleaksignore|--exclude-policy|\.grype\.yaml|\.snyk\b|--skip-check|nosemgrep`)

func checkExceptionsFile(a *analysis) outcome {
	gated := false
	var ev []Evidence
	for _, r := range gateRoles {
		for _, u := range a.uses(r) {
			if u.use.Gate == "yes" {
				gated = true
			}
			if ignoreFlagRE.MatchString(u.use.Text) {
				ev = append(ev, Evidence{Pos: u.step.Pos, Text: u.use.Text})
			}
		}
	}
	if !gated {
		return outcome{result: NA, message: "no enforcing gate"}
	}
	for _, f := range a.o.Repo.ExceptionFiles {
		ev = append(ev, pos(Pos{File: f}))
	}
	if len(ev) > 0 {
		return outcome{result: Pass, message: "accepted findings have an exceptions file", evidence: limit(ev)}
	}
	return outcome{result: Fail, message: "no exceptions file: accepting a finding means turning the gate off"}
}

func checkScansBeforePublish(a *analysis) outcome {
	required := map[string]bool{}
	for _, r := range gateRoles {
		if a.hasRole(r) {
			required[r] = true
		}
	}
	if len(required) == 0 {
		return outcome{result: NA, message: "no scanners"}
	}
	total, full := 0, 0
	var ev []Evidence
	for _, j := range a.jobs {
		for i, s := range j.AllSteps() {
			pub := false
			for _, r := range []string{"push", "promote", "deploy"} {
				pub = pub || s.HasRole(r)
			}
			if !pub {
				continue
			}
			total++
			before := a.rolesBefore(j, i)
			var missing []string
			for _, r := range gateRoles {
				if required[r] && !before[r] {
					missing = append(missing, r)
				}
			}
			if len(missing) == 0 {
				full++
			} else {
				ev = append(ev, at(s.Pos, "job %s publishes before: %s", j.ID, strings.Join(missing, ", ")))
			}
			break // one publishing step per job is enough
		}
	}
	switch {
	case total == 0:
		return outcome{result: NA, message: "nothing is published or deployed"}
	case full == total:
		return outcome{result: Pass, message: "every publish and deploy runs after the scans"}
	case full == 0:
		return outcome{result: Fail, message: "publish or deploy jobs do not wait for the scans", evidence: ev}
	}
	return outcome{result: Partial, message: "some publish or deploy jobs do not wait for every scan", evidence: ev}
}

func (a *analysis) buildsImage() bool {
	return a.hasRole("image-build") || len(a.o.Repo.Dockerfiles) > 0
}

func (a *analysis) publishes() bool {
	return a.hasRole("image-build") || a.hasRole("push") || a.hasRole("promote")
}

func checkImageScanned(a *analysis) outcome {
	if !a.buildsImage() {
		return outcome{result: NA, message: "no container image is built"}
	}
	return a.role("image-scan", "image scanning")
}

func checkBaseImagesPinned(a *analysis) outcome {
	if len(a.o.Repo.Dockerfiles) == 0 {
		return outcome{result: NA, message: "no Dockerfile"}
	}
	var bad []Evidence
	n := 0
	for _, d := range a.o.Repo.Dockerfiles {
		for _, f := range d.From {
			if f.Stage || strings.Contains(f.Image, "$") {
				continue
			}
			n++
			if !strings.Contains(f.Image, "@sha256:") {
				bad = append(bad, at(Pos{File: d.Path, Line: f.Line}, "FROM %s", f.Image))
			}
		}
	}
	switch {
	case n == 0:
		return outcome{result: NA, message: "base images come from build arguments"}
	case len(bad) > 0:
		return outcome{result: Fail, message: fmt.Sprintf("%d of %d base images are not pinned by digest", len(bad), n), evidence: bad}
	}
	return outcome{result: Pass, message: "every base image pinned by digest"}
}

func checkNonRoot(a *analysis) outcome {
	if len(a.o.Repo.Dockerfiles) == 0 {
		return outcome{result: NA, message: "no Dockerfile"}
	}
	var bad []Evidence
	for _, d := range a.o.Repo.Dockerfiles {
		final := ""
		for _, f := range d.From {
			if f.Line == d.Final {
				final = f.Image
			}
		}
		u := strings.ToLower(strings.TrimSpace(d.User))
		switch {
		case u != "" && u != "root" && u != "0" && !strings.HasPrefix(u, "0:") && !strings.HasPrefix(u, "root:"):
		case u == "" && strings.Contains(final, ":nonroot"):
		case u == "" && strings.HasPrefix(final, "public.ecr.aws/lambda/"):
			// AWS Lambda base images: Lambda runs the function as its own
			// least-privileged user, whatever the image's USER.
		default:
			bad = append(bad, at(Pos{File: d.Path, Line: d.Final}, "final stage runs as %s", orRoot(d.User)))
		}
	}
	if len(bad) > 0 {
		return outcome{result: Fail, message: "containers run as root", evidence: bad}
	}
	return outcome{result: Pass, message: "every Dockerfile's final stage runs as a non-root user"}
}

func orRoot(u string) string {
	if u == "" {
		return "root (no USER)"
	}
	return u
}

func checkSBOM(a *analysis) outcome {
	if !a.publishes() {
		return outcome{result: NA, message: "nothing is built for release"}
	}
	return a.role("sbom", "SBOM generation")
}

func checkSBOMAttested(a *analysis) outcome {
	if !a.publishes() {
		return outcome{result: NA, message: "nothing is built for release"}
	}
	if !a.hasRole("sbom") {
		return a.missing("SBOM to attest")
	}
	return a.role("sbom-attest", "SBOM attestation")
}

func checkSigned(a *analysis) outcome {
	if !a.publishes() {
		return outcome{result: NA, message: "nothing is built for release"}
	}
	return a.role("sign", "signing")
}

func (a *analysis) deployJobs() []*Job {
	var out []*Job
	for _, j := range a.jobs {
		if j.Environment != "" || j.HasRole("deploy") {
			out = append(out, j)
		}
	}
	return out
}

func checkVerifyBeforeDeploy(a *analysis) outcome {
	deploys := a.deployJobs()
	if len(deploys) == 0 {
		return outcome{result: NA, message: "no deploys"}
	}
	var ok, bad []Evidence
	for _, j := range deploys {
		before := a.rolesBefore(j, len(j.AllSteps()))
		signed := before["sign"]
		if !signed {
			continue // deploys of an unsigned candidate (or no signing: GP-SC-03)
		}
		if jobRoles(j)["verify"] || ancestorsHave(a, j, "verify") {
			ok = append(ok, at(j.Pos, "job %s verifies", j.ID))
		} else {
			bad = append(bad, at(j.Pos, "job %s deploys a signed release without verifying it", j.ID))
		}
	}
	if a.o.Repo.Kyverno {
		return outcome{result: Pass, message: "a Kyverno policy in the repository verifies image signatures in the cluster", evidence: append(ok, bad...)}
	}
	switch {
	case len(ok)+len(bad) == 0:
		return outcome{result: NA, message: "no deploy of a signed release"}
	case len(bad) == 0:
		return outcome{result: Pass, message: "every deploy of a signed release verifies it first", evidence: ok}
	case len(ok) == 0:
		return outcome{result: Fail, message: "signatures are never verified before deploying", evidence: bad}
	}
	return outcome{result: Partial, message: "some deploys skip signature verification", evidence: bad}
}

func ancestorsHave(a *analysis, j *Job, role string) bool {
	for _, anc := range a.ancestors(j) {
		if jobRoles(anc)[role] {
			return true
		}
	}
	return false
}

// environments lists the deploy environments in deploy order: pipelines
// started by others after their upstream, then by position in the needs chain.
func (a *analysis) environments() []string {
	var jobs []*Job
	for _, j := range a.deployJobs() {
		if j.Environment != "" {
			jobs = append(jobs, j)
		}
	}
	sort.SliceStable(jobs, func(x, y int) bool {
		dx, dy := a.depth(jobs[x].Pipeline, 0), a.depth(jobs[y].Pipeline, 0)
		if dx != dy {
			return dx < dy
		}
		return len(a.ancestors(jobs[x])) < len(a.ancestors(jobs[y]))
	})
	var out []string
	for _, j := range jobs {
		out = append(out, j.Environment)
	}
	return dedupe(out)
}

// depth is how many pipelines run before p (via workflow_run).
func (a *analysis) depth(p *Pipeline, n int) int {
	if n > 10 || len(p.Upstream) == 0 {
		return n
	}
	best := n
	for _, name := range p.Upstream {
		for _, q := range a.o.Pipelines {
			if q != p && (q.Name == name || q.Pos.File == name) {
				if d := a.depth(q, n+1); d > best {
					best = d
				}
			}
		}
	}
	return best
}

func checkBuildOnce(a *analysis) outcome {
	if len(a.environments()) < 2 {
		return outcome{result: NA, message: "fewer than two deploy environments"}
	}
	var builds, bad []Evidence
	for _, j := range a.jobs {
		if !j.HasRole("image-build") && !j.HasRole("package-build") {
			continue
		}
		builds = append(builds, at(j.Pos, "job %s builds", j.ID))
		switch {
		case j.Environment != "":
			bad = append(bad, at(j.Pos, "job %s builds inside environment %s", j.ID, j.Environment))
		case len(j.Pipeline.Upstream) > 0:
			bad = append(bad, at(j.Pos, "job %s rebuilds in a deploy pipeline", j.ID))
		}
	}
	switch {
	case len(bad) > 0:
		return outcome{result: Fail, message: "images or packages are rebuilt per environment", evidence: bad}
	case len(builds) > 1:
		return outcome{result: Partial, message: "the image or package is built in more than one job", evidence: builds}
	case len(builds) == 0:
		return outcome{result: Unknown, message: "no image or package build found to tell whether environments share it"}
	}
	return outcome{result: Pass, message: "one build; environments deploy what it produced", evidence: builds}
}

var digestRE = regexp.MustCompile(`(?i)@sha256|digest`)
var latestRE = regexp.MustCompile(`:latest\b`)

func checkDeployByDigest(a *analysis) outcome {
	deploys := a.deployJobs()
	if len(deploys) == 0 {
		return outcome{result: NA, message: "no deploys"}
	}
	var ok, bad, unknown []Evidence
	for _, j := range deploys {
		for _, s := range j.AllSteps() {
			if !s.HasRole("deploy") {
				continue
			}
			text := stepText(s)
			for _, sc := range s.Scripts {
				text += sc.Text
			}
			switch {
			case latestRE.MatchString(text):
				bad = append(bad, at(s.Pos, "job %s deploys a :latest tag", j.ID))
			case digestRE.MatchString(text):
				ok = append(ok, pos(s.Pos))
			default:
				unknown = append(unknown, at(s.Pos, "job %s: cannot tell how the image is referenced", j.ID))
			}
		}
	}
	switch {
	case len(bad) > 0:
		return outcome{result: Fail, message: "deploys use mutable tags", evidence: bad}
	case len(unknown) > 0 || len(ok) == 0:
		if len(ok)+len(unknown) == 0 {
			return outcome{result: Unknown, message: "deploy jobs found, but no recognised deploy step"}
		}
		return outcome{result: Unknown, message: "cannot tell whether every deploy uses a digest", evidence: unknown}
	}
	return outcome{result: Pass, message: "deploys reference images by digest"}
}

func checkEnvironmentOrder(a *analysis) outcome {
	if len(a.environments()) < 2 {
		return outcome{result: NA, message: "fewer than two deploy environments"}
	}
	var bad []Evidence
	for _, p := range a.o.Pipelines {
		var envJobs []*Job
		for _, j := range p.Jobs {
			if j.Environment != "" {
				envJobs = append(envJobs, j)
			}
		}
		for x := 0; x < len(envJobs); x++ {
			for y := x + 1; y < len(envJobs); y++ {
				jx, jy := envJobs[x], envJobs[y]
				if jx.Environment == jy.Environment {
					continue
				}
				if !isAncestor(a, jx, jy) && !isAncestor(a, jy, jx) {
					bad = append(bad, at(jy.Pos, "%s and %s deploy independently", jx.Environment, jy.Environment))
				}
			}
		}
	}
	if len(bad) > 0 {
		return outcome{result: Fail, message: "environments are not deployed in order", evidence: bad}
	}
	return outcome{result: Pass, message: "each environment's deploy waits for the one before: " + strings.Join(a.environments(), " -> ")}
}

func isAncestor(a *analysis, anc, j *Job) bool {
	for _, x := range a.ancestors(j) {
		if x == anc {
			return true
		}
	}
	return false
}

func checkApprovals(a *analysis) outcome {
	deploys := a.deployJobs()
	if len(deploys) == 0 {
		return outcome{result: NA, message: "no deploys"}
	}
	var bad []Evidence
	for _, j := range deploys {
		if j.Environment == "" {
			bad = append(bad, at(j.Pos, "job %s deploys without an environment, so no approval can be required", j.ID))
		}
	}
	if len(bad) > 0 {
		return outcome{result: Fail, message: "deploys outside any environment", evidence: bad}
	}
	envs := a.environments()
	later := envs
	if len(envs) > 1 {
		later = envs[1:]
	}
	// Approvals written in the pipeline (Jenkins input steps).
	inFile, missing := []Evidence{}, []Evidence{}
	settings := false
	for _, j := range deploys {
		if !contains(later, j.Environment) {
			continue
		}
		switch {
		case j.Approval != "":
			inFile = append(inFile, at(j.Pos, "%s: %s", j.Environment, j.Approval))
		case j.Pipeline.Platform == "jenkins":
			missing = append(missing, at(j.Pos, "job %s deploys to %s with no input step that names its approvers (submitter)", j.ID, j.Environment))
		default:
			settings = true
		}
	}
	switch {
	case len(missing) > 0:
		return outcome{result: Fail, message: "no approval before deploying to: " + strings.Join(later, ", "), evidence: missing}
	case !settings && len(inFile) > 0:
		return outcome{result: Pass, message: "a named approver group approves each later environment", evidence: inFile}
	}
	where := map[string]string{
		"github-actions":  "confirm required reviewers on",
		"gitlab-ci":       "confirm protected environments with approval rules on",
		"azure-pipelines": "confirm approvals and checks on the environments",
	}
	var msgs []string
	for _, pl := range a.platforms() {
		if w := where[pl]; w != "" {
			msgs = append(msgs, w)
		}
	}
	if len(msgs) == 0 {
		msgs = []string{"confirm approvals on"}
	}
	return outcome{result: Unknown, settings: true,
		message: strings.Join(msgs, "; ") + ": " + strings.Join(later, ", "), evidence: inFile}
}

func checkSmokeTests(a *analysis) outcome {
	deploys := a.deployJobs()
	if len(deploys) == 0 {
		return outcome{result: NA, message: "no deploys"}
	}
	var bad []Evidence
	for _, j := range deploys {
		steps := j.AllSteps()
		first := -1
		for i, s := range steps {
			if s.HasRole("deploy") {
				first = i
				break
			}
		}
		ok := false
		for i, s := range steps {
			if i >= first && first >= 0 && s.HasRole("smoke") {
				ok = true
			}
		}
		if first < 0 { // no recognised deploy step: any smoke step counts
			ok = jobRoles(j)["smoke"]
		}
		for _, k := range a.jobs {
			if !ok && k.Pipeline == j.Pipeline && contains(k.Needs, j.ID) && jobRoles(k)["smoke"] {
				ok = true
			}
		}
		if !ok {
			bad = append(bad, at(j.Pos, "job %s has no smoke test after deploying", j.ID))
		}
	}
	switch {
	case len(bad) == 0:
		return outcome{result: Pass, message: "every deploy is followed by a smoke test"}
	case len(bad) == len(deploys):
		return outcome{result: Fail, message: "no deploy is smoke tested", evidence: bad}
	}
	return outcome{result: Partial, message: "some deploys are not smoke tested", evidence: bad}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func checkDeployConcurrency(a *analysis) outcome {
	var envJobs []*Job
	for _, j := range a.deployJobs() {
		if j.Environment != "" {
			envJobs = append(envJobs, j)
		}
	}
	if len(envJobs) == 0 {
		return outcome{result: NA, message: "no environment deploys"}
	}
	var bad, azure []Evidence
	for _, j := range envJobs {
		switch {
		case j.Concurrency || j.Pipeline.Concurrency:
		case j.Pipeline.Platform == "azure-pipelines":
			azure = append(azure, at(j.Pos, "%s", j.Environment))
		default:
			bad = append(bad, at(j.Pos, "job %s (%s) has no concurrency group", j.ID, j.Environment))
		}
	}
	switch {
	case len(bad) == 0 && len(azure) > 0:
		return outcome{result: Unknown, settings: true, message: "confirm an exclusive lock check on the environments", evidence: azure}
	case len(bad) == 0:
		return outcome{result: Pass, message: "deploys are serialised per environment"}
	case len(bad) == len(envJobs):
		return outcome{result: Fail, message: "deploys can run at the same time", evidence: bad}
	}
	return outcome{result: Partial, message: "some deploys can overlap", evidence: bad}
}

var kubeSecretRE = regexp.MustCompile(`(?i)secrets\.\w*(KUBECONFIG|KUBE_CONFIG|K8S_TOKEN|KUBE_TOKEN|CLUSTER_TOKEN|K8S_CONFIG)\w*`)
var kubeOIDCRE = regexp.MustCompile(`aws\s+eks\s+update-kubeconfig|azure/aks-set-context|get-gke-credentials|gcloud\s+container\s+clusters\s+get-credentials|az\s+aks\s+get-credentials|kubectl\s+config\s+use-context\s+[\w./-]+:[\w.-]+|azureSubscriptionEndpoint`)

// kubeVarRE finds cluster credentials kept as CI variables or Jenkins
// credentials; kubeConnRE an Azure Kubernetes service connection, whose
// kind (kubeconfig, service account or Azure login) is a setting.
var kubeVarRE = regexp.MustCompile(`\$\{?\(?(KUBE_CONFIG|K8S_CONFIG|K8S_TOKEN|KUBE_TOKEN|CLUSTER_TOKEN|KUBECONFIG_\w+)\b|kubeconfigFile\s*\(|withKubeConfig\s*\(|kubeconfigContent\s*\(|(?i)credentialsId\s*:\s*['"][^'"]*kube[^'"]*['"]|variable\s*:\s*['"]KUBECONFIG['"]`)
var kubeConnRE = regexp.MustCompile(`(?m)^kubernetesServiceConnection: \S`)

func checkClusterCredentials(a *analysis) outcome {
	kube := false
	gitops := false
	var bad, oidc, conn []Evidence
	for _, j := range a.jobs {
		for _, s := range j.AllSteps() {
			text := stepText(s)
			if j.Pipeline.Platform != "github-actions" {
				if m := kubeVarRE.FindString(text); m != "" {
					kube = true
					bad = append(bad, at(s.Pos, "%s", m))
				}
				if kubeConnRE.MatchString(withLines(s.With)) {
					kube = true
					conn = append(conn, at(s.Pos, "service connection %s", s.With["kubernetesServiceConnection"]))
				}
			}
			for _, u := range s.Tools {
				switch u.Tool {
				case "kubectl", "helm":
					kube = true
				case "gitops":
					kube, gitops = true, true
				}
			}
			if m := kubeSecretRE.FindString(text + withLines(j.Env)); m != "" {
				kube = true
				bad = append(bad, at(s.Pos, "%s", m))
			}
			if kubeOIDCRE.MatchString(text) {
				oidc = append(oidc, pos(s.Pos))
			}
		}
	}
	switch {
	case !kube:
		return outcome{result: NA, message: "no Kubernetes deploys"}
	case len(bad) > 0:
		return outcome{result: Fail, message: "cluster credentials stored as CI secrets", evidence: dedupeEvidence(bad)}
	case gitops:
		return outcome{result: Pass, message: "GitOps: the cluster pulls, the pipeline holds no cluster credentials"}
	case len(oidc) > 0 && len(conn) == 0:
		return outcome{result: Pass, message: "cluster access comes from a short-lived cloud login", evidence: oidc}
	case len(conn) > 0:
		return outcome{result: Unknown, settings: true, message: "confirm the Kubernetes service connections use an Azure login, not a stored kubeconfig or token", evidence: conn}
	}
	return outcome{result: Unknown, message: "cannot tell where the cluster credentials come from"}
}

func dedupeEvidence(ev []Evidence) []Evidence {
	seen := map[string]bool{}
	var out []Evidence
	for _, e := range ev {
		k := fmt.Sprint(e.Pos, e.Text)
		if !seen[k] {
			seen[k] = true
			out = append(out, e)
		}
	}
	return out
}

func checkDependencyUpdates(a *analysis) outcome {
	if a.o.Repo.Renovate != "" {
		return outcome{result: Pass, message: "Renovate is configured", evidence: []Evidence{pos(Pos{File: a.o.Repo.Renovate})}}
	}
	want := dedupe(a.o.Repo.Ecosystems)
	d := a.o.Repo.Dependabot
	if d == nil {
		return outcome{result: Fail, message: "no Dependabot or Renovate configuration"}
	}
	have := map[string]bool{}
	for _, e := range d.Ecosystems {
		have[e] = true
	}
	var missing []string
	for _, e := range want {
		if !have[e] {
			missing = append(missing, e)
		}
	}
	if len(missing) > 0 {
		return outcome{result: Partial, message: "Dependabot does not cover: " + strings.Join(missing, ", "), evidence: []Evidence{pos(Pos{File: d.Path})}}
	}
	return outcome{result: Pass, message: "Dependabot covers " + strings.Join(want, ", "), evidence: []Evidence{pos(Pos{File: d.Path})}}
}
