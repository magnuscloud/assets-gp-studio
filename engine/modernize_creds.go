package engine

import (
	"fmt"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
)

// Two Modernize fixes that change more than a line:
//
//   - GP-CR-01: long-lived AWS keys stored in the CI system become an OIDC
//     role login (GitHub Actions, GitLab CI, Jenkins). The role ARN comes
//     from a CI variable, never from the repository; the trust policy the
//     team's IaC must create is in the change set's notes.
//   - GP-MT-01: a Dependabot (GitHub) or Renovate (other CI systems)
//     configuration when there is none, or the ecosystems Dependabot misses.

// RoleVar is the CI variable that holds the role ARN a modernized
// pipeline assumes with OIDC.
const RoleVar = "GPSTUDIO_AWS_ROLE_ARN"

// newFile proposes a file that does not exist yet.
func (m *modernizer) newFile(p string, content string, control, summary string) bool {
	if _, gen := m.generated[p]; gen {
		return false
	}
	if full, err := SafeJoin(m.dir, p); err != nil {
		return false
	} else if _, err := os.Lstat(full); err == nil {
		return false
	}
	if m.created == nil {
		m.created = map[string]*createdFile{}
	}
	m.created[p] = &createdFile{content: []byte(content), fixes: []ModFix{{Control: control, Line: 1, Summary: summary}}}
	m.handled[control] = true
	return true
}

type createdFile struct {
	content []byte
	fixes   []ModFix
}

// ---- GP-CR-01

var (
	ghStaticInputRE = regexp.MustCompile(`^\s*(aws-access-key-id|aws-secret-access-key|aws-session-token)\s*:`)
	glConfigureRE   = regexp.MustCompile(`aws\s+configure\s+set\s+(aws_access_key_id|aws_secret_access_key|aws_session_token)\b`)
	staticEnvKeyRE  = regexp.MustCompile(`^\s*(AWS_ACCESS_KEY_ID|AWS_SECRET_ACCESS_KEY|AWS_SESSION_TOKEN)\s*[:=]`)
	jkStaticEnvRE   = regexp.MustCompile(`^(\s*)(AWS_ACCESS_KEY_ID|AWS_SECRET_ACCESS_KEY|AWS_SESSION_TOKEN)\s*=\s*credentials\(`)
)

func (m *modernizer) credentials() {
	if !m.open("GP-CR-01") {
		return
	}
	done := map[*assess.Job]bool{}
	left := 0
	var platforms []string
	for _, e := range m.findings["GP-CR-01"].Evidence {
		j, _ := m.stepAt(e.Pos)
		var p *assess.Pipeline
		if j != nil {
			p = j.Pipeline
		} else {
			for _, q := range m.o.Pipelines {
				if q.Pos == e.Pos || (q.Pos.File == e.Pos.File && q.Platform == "jenkins") {
					p = q
				}
			}
		}
		if p == nil {
			left++
			continue
		}
		ok := false
		switch p.Platform {
		case "github-actions":
			if j != nil && !done[j] {
				done[j] = true
				ok = m.ghOIDC(j)
			} else {
				ok = done[j]
			}
		case "gitlab-ci":
			if j != nil && !done[j] {
				done[j] = true
				ok = m.glOIDC(j)
			} else {
				ok = j != nil && done[j]
			}
		case "jenkins":
			ok = m.jkOIDC(p)
		case "azure-pipelines":
			m.note("GP-CR-01 (Azure Pipelines): keys in variables cannot be swapped in the file alone. Create an AWS service connection that uses OIDC (AWS Toolkit for Azure DevOps, \"Use OIDC\"), use it in AWSShellScript@1 or AWSCLI@1 tasks (awsCredentials), then delete the key variables")
		}
		if ok {
			platforms = append(platforms, p.Platform)
		} else {
			left++
		}
	}
	if len(platforms) == 0 {
		return
	}
	if left == 0 {
		m.handled["GP-CR-01"] = true
	}
	m.trustNote(dedupeStrings(platforms))
}

// trustNote tells the team what its IaC must create; GP Studio creates no
// infrastructure.
func (m *modernizer) trustNote(platforms []string) {
	sort.Strings(platforms)
	for _, p := range platforms {
		switch p {
		case "github-actions":
			m.note("GP-CR-01 (GitHub Actions): set the variable %s (repository or environment) to an IAM role whose trust policy allows token.actions.githubusercontent.com, audience sts.amazonaws.com, and sub repo:<owner>/<repo>:ref:refs/heads/<default branch> (or :environment:<name> for deploy jobs). Your IaC creates the role; then delete the key secrets", RoleVar)
		case "gitlab-ci":
			m.note("GP-CR-01 (GitLab CI): set the CI/CD variable %s to an IAM role whose trust policy allows your GitLab's OIDC provider (gitlab.com or self-managed), audience sts.amazonaws.com, and sub project_path:<group>/<project>:ref_type:branch:ref:<default branch>. Your IaC creates the role; then delete the key variables", RoleVar)
		case "jenkins":
			m.note("GP-CR-01 (Jenkins): install the OpenID Connect Provider plugin, create an \"OpenID Connect id token as file\" credential with id gpstudio-aws-id-token and audience sts.amazonaws.com, set %s as a global or folder environment variable, and have your IaC create a role that trusts Jenkins' issuer. Then delete the key credentials. Not yet tried on a real Jenkins", RoleVar)
		}
	}
}

// ghOIDC: configure-aws-credentials takes role-to-assume instead of keys;
// keys in the job's env: become such a step. The job gets id-token: write.
func (m *modernizer) ghOIDC(j *assess.Job) bool {
	changed := false
	for _, s := range j.Steps {
		if s.FromAction != "" || !strings.HasPrefix(strings.ToLower(s.Uses), "aws-actions/configure-aws-credentials@") {
			continue
		}
		if s.With["aws-access-key-id"] == "" && s.With["aws-secret-access-key"] == "" {
			continue
		}
		f := m.file(s.Pos.File)
		if f == nil {
			return false
		}
		from, to := f.block(s.Pos.Line)
		in := f.keyIndent(s.Pos.Line)
		with := f.key(from, to, in, "with")
		if with == 0 {
			continue
		}
		wf, wt := f.block(with)
		first := 0
		for i := wf + 1; i <= wt; i++ {
			if ghStaticInputRE.MatchString(f.line(i)) {
				if first == 0 {
					first = i
				}
				f.deleted[i] = true
			}
		}
		if first == 0 {
			continue
		}
		f.insertB[first] = append(f.insertB[first], spaces(in+2)+"role-to-assume: ${{ vars."+RoleVar+" }}")
		f.fix("GP-CR-01", first, "log in with OIDC (role-to-assume from vars.%s) instead of stored keys", RoleVar)
		delete(s.With, "aws-access-key-id")
		delete(s.With, "aws-secret-access-key")
		s.With["role-to-assume"] = "${{ vars." + RoleVar + " }}"
		changed = true
	}
	// Keys in the job's env:.
	f := m.file(j.Pos.File)
	if f == nil {
		return changed
	}
	from, to := f.block(j.Pos.Line)
	in := indent(f.line(j.Pos.Line)) + 2
	if env := f.key(from+1, to, in, "env"); env > 0 {
		ef, et := f.block(env)
		region := ""
		removed := 0
		for i := ef + 1; i <= et; i++ {
			l := f.line(i)
			if staticEnvKeyRE.MatchString(l) && strings.Contains(l, "secrets.") {
				f.deleted[i] = true
				removed++
			}
			if t := strings.TrimSpace(l); strings.HasPrefix(t, "AWS_REGION:") || strings.HasPrefix(t, "AWS_DEFAULT_REGION:") {
				region = strings.TrimSpace(t[strings.Index(t, ":")+1:])
			}
		}
		if removed > 0 {
			steps := f.key(from+1, to, in, "steps")
			if steps == 0 {
				return changed
			}
			if region == "" {
				region = "${{ vars.AWS_REGION }}"
			}
			a := m.c.Tools.Actions["aws-credentials"]
			item := indent(f.line(steps + 1))
			if item <= in {
				item = in + 2
			}
			f.insertA[steps] = append(f.insertA[steps],
				spaces(item)+"- name: Log in to AWS (OIDC, no stored keys)",
				spaces(item+2)+"uses: "+a.Repo+"@"+a.SHA+" # "+a.Tag,
				spaces(item+2)+"with:",
				spaces(item+4)+"role-to-assume: ${{ vars."+RoleVar+" }}",
				spaces(item+4)+"aws-region: "+region)
			f.fix("GP-CR-01", env, "job %s: drop the key secrets from env: and log in with OIDC in a first step", j.ID)
			changed = true
		}
	}
	if changed && j.Pipeline.HasTrigger("pull_request", "pull_request_target") && !j.NoPR && j.If == "" {
		m.note("GP-CR-01: job %s also runs for pull requests and now holds id-token: write. Let the role trust only the default branch (sub repo:<owner>/<repo>:ref:refs/heads/<default branch>), so pull-request runs cannot assume it; better, move its push into a job that runs only on the default branch (GP-PI-02)", j.ID)
	}
	if changed {
		if m.oidcJobs == nil {
			m.oidcJobs = map[*assess.Job]bool{}
		}
		m.oidcJobs[j] = true
	}
	return changed
}

// idTokens gives jobs that now log in with OIDC the id-token: write scope,
// where permissions() did not already.
func (m *modernizer) idTokens() {
	for j := range m.oidcJobs {
		if m.idTokenJobs[j] {
			continue
		}
		f := m.file(j.Pos.File)
		if f == nil {
			continue
		}
		from, to := f.block(j.Pos.Line)
		in := indent(f.line(j.Pos.Line)) + 2
		if n := f.key(from+1, to, in, "permissions"); n > 0 {
			v := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(f.line(n)), "permissions:"))
			if v != "" {
				m.note("GP-CR-01: job %s now logs in with OIDC: give it id-token: write (its permissions: are %s)", j.ID, v)
				continue
			}
			f.insertA[n] = append(f.insertA[n], spaces(in+2)+"id-token: write # OIDC login to AWS")
		} else {
			scopes := []string{"contents: read"}
			if p := j.Pipeline.Permissions; p != nil && len(p.Scopes) > 0 {
				scopes = nil
				for k, v := range p.Scopes {
					if k != "id-token" {
						scopes = append(scopes, k+": "+v)
					}
				}
				sort.Strings(scopes)
			}
			lines := []string{spaces(in) + "permissions:"}
			for _, s := range scopes {
				lines = append(lines, spaces(in+2)+s)
			}
			lines = append(lines, spaces(in+2)+"id-token: write # OIDC login to AWS")
			f.insertA[j.Pos.Line] = append(f.insertA[j.Pos.Line], lines...)
		}
		f.fix("GP-CR-01", j.Pos.Line, "job %s: id-token: write for the OIDC login", j.ID)
	}
}

// glOIDC: "aws configure set" key lines and key variables become a GitLab
// ID token that the AWS CLI and SDKs exchange for the role's credentials
// themselves (AWS_ROLE_ARN and AWS_WEB_IDENTITY_TOKEN_FILE).
func (m *modernizer) glOIDC(j *assess.Job) bool {
	f := m.file(j.Pos.File)
	if f == nil {
		return false
	}
	from, to := f.block(j.Pos.Line)
	in := indent(f.line(j.Pos.Line)) + 2
	if f.key(from+1, to, in, "id_tokens") > 0 {
		m.note("GP-CR-01: job %s already has id_tokens:; add one with aud: sts.amazonaws.com and log in with it", j.ID)
		return false
	}
	first := 0
	item := 0
	for i := from + 1; i <= to; i++ {
		l := f.line(i)
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "- ") && glConfigureRE.MatchString(t) {
			if first == 0 {
				first, item = i, indent(l)
			}
			f.deleted[i] = true
		}
	}
	vars := f.key(from+1, to, in, "variables")
	if vars > 0 {
		vf, vt := f.block(vars)
		for i := vf + 1; i <= vt; i++ {
			if staticEnvKeyRE.MatchString(f.line(i)) {
				f.deleted[i] = true
				if first == 0 {
					first = -1
				}
			}
		}
	}
	if first == 0 {
		return false
	}
	login := []string{
		`- export AWS_ROLE_ARN="$` + RoleVar + `" AWS_ROLE_SESSION_NAME="gitlab-$CI_JOB_ID" AWS_WEB_IDENTITY_TOKEN_FILE="$(mktemp)"`,
		`- printf '%s' "$GPSTUDIO_ID_TOKEN" > "$AWS_WEB_IDENTITY_TOKEN_FILE"`,
	}
	if first > 0 {
		for _, l := range login {
			f.insertB[first] = append(f.insertB[first], spaces(item)+l)
		}
	} else {
		key := f.key(from+1, to, in, "before_script")
		if key == 0 {
			key = f.key(from+1, to, in, "script")
		}
		if key == 0 || !strings.HasSuffix(strings.TrimSpace(f.line(key)), ":") {
			m.note("GP-CR-01: job %s: add the OIDC login lines at the start of its script by hand", j.ID)
			return false
		}
		item = indent(f.line(key + 1))
		for i := len(login) - 1; i >= 0; i-- {
			f.insertA[key] = append([]string{spaces(item) + login[i]}, f.insertA[key]...)
		}
		first = key
	}
	f.insertA[j.Pos.Line] = append(f.insertA[j.Pos.Line],
		spaces(in)+"id_tokens: # OIDC login to AWS instead of stored keys",
		spaces(in+2)+"GPSTUDIO_ID_TOKEN:",
		spaces(in+4)+"aud: sts.amazonaws.com")
	f.fix("GP-CR-01", first, "job %s: log in to AWS with a GitLab ID token (role from $%s) instead of stored keys", j.ID, RoleVar)
	return true
}

// jkOIDC: AWS key credentials in environment {} become the role ARN and an
// OpenID Connect id token file, which the AWS CLI and SDKs exchange
// themselves.
func (m *modernizer) jkOIDC(p *assess.Pipeline) bool {
	if m.jenkinsOIDC == nil {
		m.jenkinsOIDC = map[string]bool{}
	}
	if done, ok := m.jenkinsOIDC[p.Pos.File]; ok {
		return done
	}
	f := m.file(p.Pos.File)
	if f == nil {
		return false
	}
	var hits []int
	for i, l := range f.lines {
		if jkStaticEnvRE.MatchString(l) {
			hits = append(hits, i+1)
		}
	}
	if len(hits) == 0 {
		m.jenkinsOIDC[p.Pos.File] = false
		return false
	}
	ind := jkStaticEnvRE.FindStringSubmatch(f.line(hits[0]))[1]
	for _, n := range hits {
		f.deleted[n] = true
	}
	f.insertB[hits[0]] = append(f.insertB[hits[0]],
		ind+`AWS_ROLE_ARN = "${env.`+RoleVar+`}" // set globally or per folder: no account ID in the repository`,
		ind+`AWS_WEB_IDENTITY_TOKEN_FILE = credentials('gpstudio-aws-id-token') // OpenID Connect Provider plugin, id token as file`)
	f.fix("GP-CR-01", hits[0], "log in to AWS with an OpenID Connect id token (role from %s) instead of stored keys", RoleVar)
	m.jenkinsOIDC[p.Pos.File] = true
	return true
}

// ---- GP-MT-01

// updates adds a Dependabot (GitHub Actions) or Renovate configuration, or
// the ecosystems an existing Dependabot configuration misses.
func (m *modernizer) updates() {
	r := m.o.Repo
	if len(m.generated) > 0 {
		// A GP Studio project: ci.dependabot and ci.renovate decide, and the
		// seed file is the team's (a mirror leaves image updates out on purpose).
		return
	}
	switch {
	case m.open("GP-MT-01", assess.Fail):
		if len(m.gitHub()) > 0 {
			m.newFile(".github/dependabot.yml", dependabotFile(r.Ecosystems, r.Dockerfiles, "", true), "GP-MT-01",
				"add Dependabot for "+strings.Join(r.Ecosystems, ", ")+": weekly update pull requests")
			return
		}
		azure := len(m.platform("azure-pipelines")) > 0
		m.newFile("renovate.json5", renovateFile(azure, len(m.platform("gitlab-ci")) > 0), "GP-MT-01",
			"add Renovate: weekly update requests for dependencies, images and pinned CI references")
	case m.open("GP-MT-01", assess.Partial) && r.Dependabot != nil:
		have := map[string]bool{}
		for _, e := range r.Dependabot.Ecosystems {
			have[e] = true
		}
		var missing []string
		for _, e := range r.Ecosystems {
			if !have[e] {
				missing = append(missing, e)
			}
		}
		f := m.file(r.Dependabot.Path)
		if f == nil || len(missing) == 0 {
			return
		}
		up := f.topKey("updates")
		if up == 0 {
			return
		}
		_, end := f.block(up)
		item := 2
		for i := up + 1; i <= end; i++ {
			if t := strings.TrimSpace(f.line(i)); strings.HasPrefix(t, "- ") {
				item = indent(f.line(i))
				break
			}
		}
		add := dependabotFile(missing, r.Dockerfiles, spaces(item), false)
		f.insertA[end] = append(f.insertA[end], strings.Split(strings.TrimSuffix(add, "\n"), "\n")...)
		f.fix("GP-MT-01", end, "Dependabot also updates %s", strings.Join(missing, ", "))
		m.handled["GP-MT-01"] = true
	}
}

// dependabotFile writes update entries for the ecosystems (whole file when
// header, else only entries at indentation in).
func dependabotFile(ecos []string, dfs []assess.Dockerfile, in string, header bool) string {
	var b strings.Builder
	if header {
		b.WriteString("# Added by GP Studio Modernize. Dependabot keeps dependencies, base images and\n")
		b.WriteString("# pinned actions current with weekly pull requests. Yours to edit.\n")
		b.WriteString("version: 2\nupdates:\n")
		in = "  "
	}
	for _, e := range ecos {
		dirs := []string{"/"}
		if e == "docker" {
			dirs = nil
			for _, d := range dfs {
				dirs = append(dirs, "/"+strings.TrimPrefix(path.Dir(d.Path), "."))
			}
			dirs = dedupeStrings(dirs)
			if len(dirs) == 0 {
				dirs = []string{"/"}
			}
		}
		for _, d := range dirs {
			fmt.Fprintf(&b, "%s- package-ecosystem: %s\n%s  directory: %s\n%s  schedule:\n%s    interval: weekly\n", in, e, in, strings.Replace(d, "//", "/", 1), in, in)
			switch e {
			case "github-actions", "docker":
				fmt.Fprintf(&b, "%s  groups:\n%s    %s:\n%s      patterns: [\"*\"]\n", in, in, e, in)
			default:
				fmt.Fprintf(&b, "%s  open-pull-requests-limit: 5\n%s  groups:\n%s    minor-and-patch:\n%s      update-types: [minor, patch]\n", in, in, in, in)
			}
		}
	}
	return b.String()
}

func renovateFile(azure, gitlab bool) string {
	req := "pull requests"
	if gitlab {
		req = "merge requests"
	}
	var b strings.Builder
	b.WriteString("// Added by GP Studio Modernize. Renovate keeps dependencies, images and pinned\n")
	b.WriteString("// CI references current with weekly " + req + ". Your CI system has no\n")
	b.WriteString("// built-in updater: run Renovate for this repository\n")
	b.WriteString("// (https://docs.renovatebot.com/getting-started/running/). Yours to edit.\n")
	b.WriteString("{\n  $schema: 'https://docs.renovatebot.com/renovate-schema.json',\n  extends: ['config:recommended'],\n")
	b.WriteString("  schedule: ['before 6am on monday'],\n  prConcurrentLimit: 5,\n")
	if azure {
		b.WriteString("  // Off by default in Renovate: container and task versions in Azure Pipelines files.\n  'azure-pipelines': { enabled: true },\n")
	}
	b.WriteString("  packageRules: [\n    {\n      matchUpdateTypes: ['minor', 'patch'],\n      groupName: 'minor and patch',\n    },\n")
	b.WriteString("    {\n      // Images: pinned by digest, one request for all.\n      matchDatasources: ['docker'],\n      pinDigests: true,\n      groupName: 'container images',\n    },\n  ],\n}\n")
	return b.String()
}
