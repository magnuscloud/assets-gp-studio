package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
)

// Modernize fixes for GitLab CI, Azure Pipelines and Jenkins. They follow
// the same rules as the GitHub Actions fixes: edit the team's own files line
// by line, only what Assess found, only with GP Studio's own pins.

func (m *modernizer) platform(name string) []*assess.Pipeline {
	var out []*assess.Pipeline
	for _, p := range m.o.Pipelines {
		if p.Platform == name {
			out = append(out, p)
		}
	}
	return out
}

// stepAt finds the job and step at pos (the step is nil when pos is the
// job itself).
func (m *modernizer) stepAt(pos assess.Pos) (*assess.Job, *assess.Step) {
	for _, p := range m.o.Pipelines {
		for _, j := range p.Jobs {
			if j.Pos == pos {
				return j, nil
			}
			for _, s := range j.Steps {
				if s.Pos == pos {
					return j, s
				}
			}
		}
	}
	return nil, nil
}

var (
	jenkinsBranchRE = regexp.MustCompile(`\bbranch\s*\(?\s*['"]([\w./-]+)['"]`)
	azureBranchRE   = regexp.MustCompile(`refs/heads/([\w./-]+)'`)
	gitHeadRE       = regexp.MustCompile(`ref:\s*refs/remotes/origin/(\S+)`)
)

// defaultBranch is the branch that may publish and deploy, for Azure
// conditions and Jenkins when blocks (GitLab names it $CI_DEFAULT_BRANCH):
// from the clone's origin/HEAD, else the branch the pipelines already
// name most, else main, with a note to check it.
func (m *modernizer) defaultBranch() string {
	if m.branch != "" {
		return m.branch
	}
	if b, err := os.ReadFile(filepath.Join(m.dir, ".git", "refs", "remotes", "origin", "HEAD")); err == nil {
		if mm := gitHeadRE.FindStringSubmatch(string(b)); mm != nil {
			m.branch = mm[1]
			return m.branch
		}
	}
	count := map[string]int{}
	for _, p := range m.o.Pipelines {
		if p.Platform != "jenkins" && p.Platform != "azure-pipelines" {
			continue
		}
		f := m.file(p.Pos.File)
		if f == nil {
			continue
		}
		for _, l := range f.lines {
			for _, re := range []*regexp.Regexp{jenkinsBranchRE, azureBranchRE} {
				for _, mm := range re.FindAllStringSubmatch(l, -1) {
					if !strings.ContainsAny(mm[1], "*") {
						count[mm[1]]++
					}
				}
			}
		}
	}
	best := ""
	for b, n := range count {
		if best == "" || n > count[best] || (n == count[best] && b < best) {
			best = b
		}
	}
	if best == "" {
		best = "main"
		m.note("the default branch is taken to be main (no clone or branch condition says otherwise); change the conditions if it is not")
	}
	m.branch = best
	return best
}

// addKey adds "key: value" to the mapping or list item starting at line n:
// right after its first line, or after the whole item when the first line
// opens a block scalar (a key there would land inside the text).
func (f *editFile) addKey(n int, key, value string) {
	at := f.insertPoint(n)
	f.insertA[at] = append(f.insertA[at], spaces(f.keyIndent(n))+key+": "+value)
}

// insertPoint is the line after which a new key of the item starting at
// line n goes.
func (f *editFile) insertPoint(n int) int {
	first := strings.TrimRight(f.line(n), " ")
	for _, s := range []string{"|", "|-", "|+", ">", ">-", ">+"} {
		if strings.HasSuffix(first, s) {
			_, end := f.block(n)
			return end
		}
	}
	return n
}

// ---- GP-PI-08 and GP-CR-02: publish and deploy only from the default branch

func (m *modernizer) prOther() {
	type target struct {
		job   *assess.Job
		steps []*assess.Step
		ids   []string
	}
	var order []*assess.Job
	targets := map[*assess.Job]*target{}
	for _, id := range []string{"GP-PI-08", "GP-CR-02"} {
		if !m.open(id) {
			continue
		}
		for _, e := range m.findings[id].Evidence {
			j, s := m.stepAt(e.Pos)
			if j == nil || j.Pipeline.Platform == "github-actions" {
				continue
			}
			t := targets[j]
			if t == nil {
				t = &target{job: j}
				targets[j] = t
				order = append(order, j)
			}
			if s != nil {
				t.steps = append(t.steps, s)
			}
			t.ids = append(t.ids, id)
		}
	}
	for _, j := range order {
		t := targets[j]
		ids := dedupeStrings(t.ids)
		var ok bool
		switch j.Pipeline.Platform {
		case "gitlab-ci":
			ok = m.gitlabRules(j, ids)
		case "azure-pipelines":
			ok = m.azureCondition(j, t.steps, ids)
		case "jenkins":
			ok = m.jenkinsWhen(j, ids)
		}
		if ok {
			for _, id := range ids {
				m.handled[id] = true
			}
		}
	}
}

// gitlabRules: a job with no rules, only or except runs only on the
// default branch. A rule without when keeps the job's own when.
func (m *modernizer) gitlabRules(j *assess.Job, ids []string) bool {
	f := m.file(j.Pos.File)
	if f == nil {
		return false
	}
	from, to := f.block(j.Pos.Line)
	in := indent(f.line(j.Pos.Line)) + 2
	for _, k := range []string{"rules", "only", "except"} {
		if f.key(from+1, to, in, k) > 0 {
			m.note("%s: job %s has its own %s:, so it was not changed; add a rule that runs it only when $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH", strings.Join(ids, ", "), j.ID, k)
			return false
		}
	}
	if n := f.key(from+1, to, in, "extends"); n > 0 {
		for _, base := range extendsNames(f.line(n)) {
			if bl := f.topKey(base); bl > 0 {
				bf, bt := f.block(bl)
				for _, k := range []string{"rules", "only", "except"} {
					if f.key(bf+1, bt, indent(f.line(bl))+2, k) > 0 {
						m.note("%s: job %s inherits %s: from %s, so it was not changed; add a rule that runs it only on the default branch", strings.Join(ids, ", "), j.ID, k, base)
						return false
					}
				}
			}
		}
	}
	f.insertA[j.Pos.Line] = append(f.insertA[j.Pos.Line],
		spaces(in)+"rules:",
		spaces(in)+"  - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH # never for merge requests or other branches")
	for _, id := range ids {
		f.fix(id, j.Pos.Line, "job %s: run only on the default branch, not for merge requests or other branches", j.ID)
	}
	return true
}

func extendsNames(l string) []string {
	v := strings.TrimSpace(l[strings.Index(l, ":")+1:])
	v = strings.Trim(v, "[]")
	var out []string
	for _, x := range strings.Split(v, ",") {
		if x = strings.Trim(strings.TrimSpace(x), `"'`); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// topKey finds a top-level "key:" line.
func (f *editFile) topKey(key string) int {
	for i, l := range f.lines {
		if strings.HasPrefix(l, key+":") || strings.HasPrefix(l, `"`+key+`":`) || strings.HasPrefix(l, "'"+key+"':") {
			return i + 1
		}
	}
	return 0
}

// azureCondition: deploy jobs get a job condition (so the environment's
// checks are not even started for a pull request); push steps in other
// jobs get a step condition, so the build and tests still run.
func (m *modernizer) azureCondition(j *assess.Job, steps []*assess.Step, ids []string) bool {
	cond := "eq(variables['Build.SourceBranch'], 'refs/heads/" + m.defaultBranch() + "')"
	edit := func(file string, line int, what string) bool {
		f := m.file(file)
		if f == nil {
			return false
		}
		from, to := f.block(line)
		in := f.keyIndent(line)
		if n := f.key(from, to, in, "condition"); n > 0 {
			l := f.line(n)
			i := strings.Index(l, "condition:")
			old := strings.Trim(strings.TrimSpace(l[i+len("condition:"):]), `"'`)
			if strings.Contains(old, "or(") || strings.Contains(old, "${{") {
				m.note("%s: %s has a condition GP Studio does not rewrite; add %s to it", strings.Join(ids, ", "), what, cond)
				return false
			}
			f.lines[n-1] = l[:i] + "condition: and(" + old + ", " + cond + ")"
		} else {
			f.addKey(line, "condition", "and(succeeded(), "+cond+")")
		}
		for _, id := range ids {
			f.fix(id, line, "%s: run only on %s, not for pull requests or other branches", what, m.defaultBranch())
		}
		return true
	}
	if j.HasRole("deploy") || len(steps) == 0 {
		return edit(j.Pos.File, j.Pos.Line, "job "+j.ID)
	}
	ok := true
	for _, s := range steps {
		ok = edit(s.Pos.File, s.Pos.Line, "a step of job "+j.ID) && ok
	}
	return ok
}

// jenkinsWhen: the stage runs only on the default branch. A stage with a
// when block gets the branch added to it (conditions in when all apply).
func (m *modernizer) jenkinsWhen(j *assess.Job, ids []string) bool {
	f := m.file(j.Pos.File)
	if f == nil {
		return false
	}
	head := f.line(j.Pos.Line)
	if !strings.Contains(head, "stage") || !strings.HasSuffix(strings.TrimSpace(head), "{") {
		return false
	}
	br := "branch '" + m.defaultBranch() + "'"
	in := indent(head) + 2
	end := f.braceEnd(j.Pos.Line)
	for i := j.Pos.Line + 1; i < end; i++ {
		l := f.line(i)
		t := strings.TrimSpace(l)
		if indent(l) != in || !strings.HasPrefix(t, "when") {
			continue
		}
		switch {
		case strings.HasSuffix(t, "{"): // when {\n ... \n}
			f.insertA[i] = append(f.insertA[i], spaces(in+2)+br)
		case strings.HasSuffix(t, "}"): // when { x }
			inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(t, "when"), " "), "}"))
			inner = strings.TrimSpace(strings.TrimPrefix(inner, "{"))
			f.lines[i-1] = spaces(in) + "when {"
			f.insertA[i] = append(f.insertA[i], spaces(in+2)+inner, spaces(in+2)+br, spaces(in)+"}")
		default:
			return false
		}
		for _, id := range ids {
			f.fix(id, i, "stage %s: run only on %s, not for pull requests or other branches", j.ID, m.defaultBranch())
		}
		return true
	}
	f.insertA[j.Pos.Line] = append(f.insertA[j.Pos.Line], spaces(in)+"when { "+br+" }")
	for _, id := range ids {
		f.fix(id, j.Pos.Line, "stage %s: run only on %s, not for pull requests or other branches", j.ID, m.defaultBranch())
	}
	return true
}

// braceEnd is the line that closes the block opened on line n (by brace
// counting outside quotes and comments).
func (f *editFile) braceEnd(n int) int {
	depth := 0
	for i := n; i <= len(f.lines); i++ {
		depth += braceDelta(f.line(i))
		if depth <= 0 && i > n {
			return i
		}
	}
	return len(f.lines)
}

func braceDelta(l string) int {
	d := 0
	var q byte
	for i := 0; i < len(l); i++ {
		c := l[i]
		switch {
		case q != 0:
			if c == '\\' {
				i++
			} else if c == q {
				q = 0
			}
		case c == '\'' || c == '"':
			q = c
		case c == '/' && i+1 < len(l) && l[i+1] == '/':
			return d
		case c == '{':
			d++
		case c == '}':
			d--
		}
	}
	return d
}

// ---- GP-DP-04: one deploy at a time

func (m *modernizer) concurrencyOther() {
	if !m.open("GP-DP-04") {
		return
	}
	for _, e := range m.findings["GP-DP-04"].Evidence {
		j, _ := m.stepAt(e.Pos)
		if j == nil || j.Environment == "" {
			continue
		}
		switch j.Pipeline.Platform {
		case "gitlab-ci":
			f := m.file(j.Pos.File)
			if f == nil {
				continue
			}
			from, to := f.block(j.Pos.Line)
			in := indent(f.line(j.Pos.Line)) + 2
			if f.key(from+1, to, in, "resource_group") > 0 {
				continue
			}
			at := j.Pos.Line
			if n := f.key(from+1, to, in, "environment"); n > 0 {
				_, at = f.block(n)
			}
			f.insertA[at] = append(f.insertA[at], spaces(in)+"resource_group: deploy-"+safeGroup(j.Environment)+" # one deploy at a time")
			f.fix("GP-DP-04", j.Pos.Line, "job %s: one deploy to %s at a time (resource_group)", j.ID, j.Environment)
			m.handled["GP-DP-04"] = true
		case "jenkins":
			if m.jenkinsOptions(j.Pipeline) {
				m.handled["GP-DP-04"] = true
			}
		}
	}
}

func safeGroup(env string) string {
	return strings.Trim(regexp.MustCompile(`[^\w.-]+`).ReplaceAllString(env, "-"), "-")
}

// jenkinsOptions adds disableConcurrentBuilds() to the pipeline's options,
// once: a build of a branch waits for the one before it.
func (m *modernizer) jenkinsOptions(p *assess.Pipeline) bool {
	f := m.file(p.Pos.File)
	if f == nil {
		return false
	}
	if m.jenkinsLocked == nil {
		m.jenkinsLocked = map[string]bool{}
	}
	if m.jenkinsLocked[p.Pos.File] {
		return true
	}
	start := 0
	for i, l := range f.lines {
		if strings.HasPrefix(strings.TrimSpace(l), "pipeline") && strings.HasSuffix(strings.TrimSpace(l), "{") {
			start = i + 1
			break
		}
	}
	if start == 0 {
		return false
	}
	end := f.braceEnd(start)
	in := indent(f.line(start)) + 2
	stages := 0
	for i := start + 1; i < end; i++ {
		l := f.line(i)
		t := strings.TrimSpace(l)
		if indent(l) != in {
			continue
		}
		switch {
		case strings.HasPrefix(t, "options") && strings.HasSuffix(t, "{"):
			f.insertA[i] = append(f.insertA[i], spaces(in+2)+"disableConcurrentBuilds() // one build, and so one deploy, at a time per branch")
			f.fix("GP-DP-04", i, "options: disableConcurrentBuilds(), so deploys never overlap")
			m.jenkinsLocked[p.Pos.File] = true
			return true
		case strings.HasPrefix(t, "options"):
			m.note("GP-DP-04: add disableConcurrentBuilds() to the pipeline's options in %s", p.Pos.File)
			return false
		case strings.HasPrefix(t, "stages") && stages == 0:
			stages = i
		}
	}
	if stages == 0 {
		return false
	}
	f.insertB[stages] = append(f.insertB[stages], spaces(in)+"options {", spaces(in+2)+"disableConcurrentBuilds() // one build, and so one deploy, at a time per branch", spaces(in)+"}")
	f.fix("GP-DP-04", stages, "options: disableConcurrentBuilds(), so deploys never overlap")
	m.jenkinsLocked[p.Pos.File] = true
	return true
}

// ---- GP-PI-06: untrusted values pasted into script text

var (
	azureMacroRE  = regexp.MustCompile(`\$\(((?:Build|System)\.[\w.]+)\)`)
	jenkinsEnvRE  = regexp.MustCompile(`\$\{\s*env\.(\w+)\s*\}`)
	windowsPoolRE = regexp.MustCompile(`(?i)vmImage:\s*['"]?windows|\bwindows-\d{4}\b`)
)

// injection: Azure macros become environment variables (Azure sets each
// variable as one, upper-case with dots as underscores), so the shell reads
// the value instead of running it; Jenkins ${env.X} in a double-quoted
// Groovy string becomes \${X}, read by the shell, not pasted in by Groovy.
func (m *modernizer) injection() {
	if !m.open("GP-PI-06") {
		return
	}
	for _, e := range m.findings["GP-PI-06"].Evidence {
		j, s := m.stepAt(e.Pos)
		if j == nil || s == nil {
			continue
		}
		f := m.file(s.Pos.File)
		if f == nil {
			continue
		}
		from, to := f.block(s.Pos.Line)
		switch j.Pipeline.Platform {
		case "github-actions":
			m.githubEnv(f, s, e.Text)
		case "azure-pipelines":
			first := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(f.line(s.Pos.Line)), "- "))
			form := "$%s"
			switch {
			case strings.HasPrefix(first, "powershell:") || strings.HasPrefix(first, "pwsh:") ||
				strings.EqualFold(s.With["scriptType"], "ps") || strings.EqualFold(s.With["scriptType"], "pscore"):
				form = "$env:%s"
			case strings.HasPrefix(first, "bash:") || strings.EqualFold(s.With["scriptType"], "bash"):
			case strings.HasPrefix(first, "script:"):
				if windowsPoolRE.MatchString(strings.Join(f.lines, "\n")) {
					m.note("GP-PI-06: %s:%d may run on Windows; read %s from the environment instead of the macro", s.Pos.File, s.Pos.Line, e.Text)
					continue
				}
			default:
				continue
			}
			m.replaceIn(f, from, to, azureMacroRE, e.Text, func(name string) string {
				return fmt.Sprintf(form, strings.ToUpper(strings.ReplaceAll(name, ".", "_")))
			}, '\'')
		case "jenkins":
			m.replaceIn(f, from, to, jenkinsEnvRE, e.Text, func(name string) string { return `\${` + name + `}` }, '"')
		}
	}
}

var ghExprRE = regexp.MustCompile(`^\$\{\{\s*([\w.-]+)\s*\}\}$`)

// githubEnv moves a ${{ expression }} out of a run: script into the step's
// env:, so the shell reads it as a variable instead of running it.
func (m *modernizer) githubEnv(f *editFile, s *assess.Step, text string) {
	mm := ghExprRE.FindStringSubmatch(text)
	if mm == nil || s.FromAction != "" {
		return
	}
	parts := strings.Split(mm[1], ".")
	if len(parts) > 2 {
		parts = parts[len(parts)-2:]
	}
	name := strings.ToUpper(strings.ReplaceAll(strings.Join(parts, "_"), "-", "_"))
	from, to := f.block(s.Pos.Line)
	in := f.keyIndent(s.Pos.Line)
	changed := 0
	for i := from; i <= to; i++ {
		l := f.line(i)
		var b strings.Builder
		last := 0
		for _, loc := range regexp.MustCompile(regexp.QuoteMeta(text)).FindAllStringIndex(l, -1) {
			q := insideQuote(l[:loc[0]])
			if q == '\'' {
				continue
			}
			b.WriteString(l[last:loc[0]])
			if q == '"' {
				b.WriteString("$" + name)
			} else {
				b.WriteString(`"$` + name + `"`)
			}
			last = loc[1]
		}
		if last == 0 {
			continue
		}
		b.WriteString(l[last:])
		f.lines[i-1] = b.String()
		f.fix("GP-PI-06", i, "%s: pass it to the script as $%s (env:), not pasted into it", text, name)
		changed++
	}
	if changed == 0 {
		m.note("GP-PI-06: %s:%d: move %s into the step's env: and read it as a variable", s.Pos.File, s.Pos.Line, text)
		return
	}
	entry := spaces(in+2) + name + ": " + text
	if n := f.key(from, to, in, "env"); n > 0 {
		f.insertA[n] = append(f.insertA[n], entry)
	} else {
		at := f.insertPoint(s.Pos.Line)
		f.insertA[at] = append(f.insertA[at], spaces(in)+"env:", entry)
	}
	m.handled["GP-PI-06"] = true
}

// replaceIn rewrites the matches of re that are the evidence text, within
// lines [from, to]. quote is the quote the match must (") or must not (')
// be inside for the rewrite to be safe.
func (m *modernizer) replaceIn(f *editFile, from, to int, re *regexp.Regexp, text string, repl func(string) string, quote byte) {
	for i := from; i <= to; i++ {
		l := f.line(i)
		locs := re.FindAllStringSubmatchIndex(l, -1)
		if len(locs) == 0 {
			continue
		}
		var b strings.Builder
		last := 0
		changed := false
		for _, loc := range locs {
			match := l[loc[0]:loc[1]]
			if strings.ReplaceAll(match, " ", "") != strings.ReplaceAll(text, " ", "") {
				continue
			}
			inside := insideQuote(l[:loc[0]])
			if (quote == '"' && inside != '"') || (quote == '\'' && inside == '\'') {
				continue
			}
			b.WriteString(l[last:loc[0]])
			b.WriteString(repl(l[loc[2]:loc[3]]))
			last = loc[1]
			changed = true
		}
		if !changed {
			continue
		}
		b.WriteString(l[last:])
		f.lines[i-1] = b.String()
		f.fix("GP-PI-06", i, "%s: read it from the environment, not pasted into the script", text)
		m.handled["GP-PI-06"] = true
	}
}

// insideQuote is the quote character open at the end of s (0 when none).
func insideQuote(s string) byte {
	var q byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case q == '"' && c == '\\':
			i++
		case q != 0 && c == q:
			q = 0
		case q == 0 && (c == '\'' || c == '"'):
			q = c
		}
	}
	return q
}

// ---- GP-PI-07 on Azure: persistCredentials: true

func (m *modernizer) azureCheckouts() {
	if !m.open("GP-PI-07") {
		return
	}
	for _, p := range m.platform("azure-pipelines") {
		for _, j := range p.Jobs {
			for _, s := range j.Steps {
				if !strings.HasPrefix(s.Uses, "checkout:") || s.With["persist-credentials"] != "true" {
					continue
				}
				f := m.file(s.Pos.File)
				if f == nil {
					continue
				}
				from, to := f.block(s.Pos.Line)
				if n := f.key(from, to, f.keyIndent(s.Pos.Line), "persistCredentials"); n > 0 {
					f.deleted[n] = true
					f.fix("GP-PI-07", n, "remove persistCredentials: true (later steps cannot use the job's token through git)")
					m.handled["GP-PI-07"] = true
				}
			}
		}
	}
}

// ---- GP-CS-01..04 on GitLab: scan jobs in the .pre stage

// gitlabScanJobs adds one job per missing scan, each in its tool's pinned
// image, in the .pre stage: every job of a later stage waits for them.
// Jobs that use needs: and publish get the scans added to their needs.
func (m *modernizer) gitlabScanJobs() {
	type scan struct{ control, job, name, image, run string }
	// Checkov warns only, as in a generated pipeline (see modernize.go).
	all := []scan{
		{"GP-CS-01", "gpstudio-secret-scan", "Secret scan (Gitleaks)", "gitleaks", "gitleaks git --redact --no-banner --exit-code 1 ."},
		{"GP-CS-02", "gpstudio-sast", "SAST (Semgrep)", "semgrep", "semgrep scan --config p/default --metrics=off --disable-version-check --severity ERROR --error ."},
		{"GP-CS-03", "gpstudio-dependency-scan", "Dependency scan (Trivy)", "trivy", "trivy fs --scanners vuln --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 --no-progress ."},
		{"GP-CS-04", "gpstudio-iac-scan", "IaC and Dockerfile scan (Checkov)", "checkov", "checkov -d . --framework terraform,kubernetes,dockerfile,gitlab_ci --skip-download --compact --quiet --soft-fail"},
	}
	var add []scan
	for _, s := range all {
		if m.open(s.control, assess.Fail) && m.c.Tools.Images[s.image].Digest != "" {
			add = append(add, s)
		}
	}
	if len(add) == 0 {
		return
	}
	var target *assess.Pipeline
	for _, p := range m.platform("gitlab-ci") {
		if filepath.Base(p.Pos.File) == ".gitlab-ci.yml" {
			target = p
			break
		}
	}
	if target == nil {
		return
	}
	f := m.file(target.Pos.File)
	if f == nil {
		return
	}
	end := len(f.lines)
	for end > 1 && strings.TrimSpace(f.line(end)) == "" {
		end--
	}
	var names []string
	for _, s := range add {
		p := m.c.Tools.Images[s.image]
		lines := []string{"",
			"# Added by GP Studio Modernize: " + s.name + " with a pinned image.",
			s.job + ":",
			"  stage: .pre",
			"  image:",
			"    name: " + p.Image + ":" + p.Tag + "@" + p.Digest,
			`    entrypoint: [""]`,
		}
		if s.control == "GP-CS-01" {
			lines = append(lines, "  variables:", `    GIT_DEPTH: "0" # full history for the secret scan`)
		}
		lines = append(lines, "  script:", "    - "+s.run)
		f.insertA[end] = append(f.insertA[end], lines...)
		f.fix(s.control, end+1, "add job %s (%s) in the .pre stage", s.job, s.name)
		m.handled[s.control] = true
		names = append(names, s.job)
	}
	// Publishing jobs that use needs: do not wait for earlier stages.
	for _, j := range target.Jobs {
		if j.Pos.File != f.path || !(j.HasRole("push") || j.HasRole("promote") || j.HasRole("deploy")) {
			continue
		}
		from, to := f.block(j.Pos.Line)
		in := indent(f.line(j.Pos.Line)) + 2
		n := f.key(from+1, to, in, "needs")
		if n == 0 {
			continue
		}
		v := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(f.line(n)), "needs:"))
		switch {
		case v == "[]":
			f.lines[n-1] = spaces(in) + "needs: [" + strings.Join(names, ", ") + "]"
		case strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]"):
			f.lines[n-1] = spaces(in) + "needs: [" + strings.TrimSuffix(strings.TrimPrefix(v, "["), "]") + ", " + strings.Join(names, ", ") + "]"
		case v == "":
			for _, nm := range names {
				f.insertA[n] = append(f.insertA[n], spaces(in+2)+"- "+nm)
			}
		default:
			continue
		}
		f.fix("GP-QG-04", j.Pos.Line, "job %s waits for the scans before it pushes or deploys", j.ID)
	}
}

// ---- GP-QG-01 outside GitHub: scanners that never fail the build

var softFixes = []struct {
	re   *regexp.Regexp
	repl string
	why  string
}{
	{regexp.MustCompile(`(?i)(failOnIssues\s*:\s*['"]?)false`), "${1}true", "failOnIssues: true"},
	{regexp.MustCompile(`(fail-build\s*:\s*['"]?)false`), "${1}true", "fail-build: true"},
	{regexp.MustCompile(`(soft_fail\s*:\s*['"]?)true`), "${1}false", "soft_fail: false"},
	{regexp.MustCompile(`\s+--soft-fail\b`), "", "drop --soft-fail"},
}

var dependencyCheckArgsRE = regexp.MustCompile(`(additionalArguments\s*:\s*)(['"])([^'"]*)(['"])`)

func (m *modernizer) gatesOther() {
	if !m.open("GP-QG-01") {
		return
	}
	for _, p := range m.o.Pipelines {
		gh := p.Platform == "github-actions" // gates() does the rest there
		for _, j := range p.Jobs {
			softJob := false
			for _, s := range j.Steps {
				for _, u := range s.Tools {
					if u.Gate != "no" || !isGateRole(u.Roles) || s.FromAction != "" {
						continue
					}
					f := m.file(s.Pos.File)
					if f == nil {
						continue
					}
					from, to := f.block(s.Pos.Line)
					if p.Platform == "jenkins" {
						to = from // a Jenkins step is one call on one line
					}
					for i := from; i <= to; i++ {
						l := f.line(i)
						if !gh && softTailRE.MatchString(l) && toolOnLine(l, u) {
							f.lines[i-1] = softTailRE.ReplaceAllString(l, "")
							f.fix("GP-QG-01", i, "%s: drop the trailing || true", u.Title)
							m.handled["GP-QG-01"] = true
							l = f.line(i)
						}
						if !gh && exitZeroRE.MatchString(l) {
							f.lines[i-1] = exitZeroRE.ReplaceAllString(l, "--exit-code 1")
							f.fix("GP-QG-01", i, "%s: --exit-code 1 so findings fail the job", u.Title)
							m.handled["GP-QG-01"] = true
							l = f.line(i)
						}
						for _, sf := range softFixes {
							if sf.re.MatchString(l) {
								f.lines[i-1] = sf.re.ReplaceAllString(l, sf.repl)
								f.fix("GP-QG-01", i, "%s: %s so findings fail the build", u.Title, sf.why)
								m.handled["GP-QG-01"] = true
								l = f.line(i)
							}
						}
						if strings.HasPrefix(s.Uses, "jenkins:dependencyCheck") {
							if mm := dependencyCheckArgsRE.FindStringSubmatchIndex(l); mm != nil && !strings.Contains(l, "failOnCVSS") {
								f.lines[i-1] = l[:mm[7]] + " --failOnCVSS 7" + l[mm[7]:]
								f.fix("GP-QG-01", i, "%s: --failOnCVSS 7 so high and critical findings fail the build", u.Title)
								m.handled["GP-QG-01"] = true
							}
						}
					}
					if s.ContinueOnError {
						switch p.Platform {
						case "gitlab-ci":
							softJob = true
						case "azure-pipelines":
							if n := f.key(from, to, f.keyIndent(s.Pos.Line), "continueOnError"); n > 0 && !f.deleted[n] {
								f.deleted[n] = true
								f.fix("GP-QG-01", n, "%s: remove continueOnError so findings fail the job", u.Title)
								m.handled["GP-QG-01"] = true
							}
						}
					}
				}
			}
			if softJob {
				f := m.file(j.Pos.File)
				if f == nil {
					continue
				}
				from, to := f.block(j.Pos.Line)
				if n := f.key(from+1, to, indent(f.line(j.Pos.Line))+2, "allow_failure"); n > 0 && strings.HasSuffix(strings.TrimSpace(f.line(n)), "true") {
					f.deleted[n] = true
					f.fix("GP-QG-01", n, "job %s: remove allow_failure: true so findings fail the pipeline", j.ID)
					m.handled["GP-QG-01"] = true
				}
			}
		}
	}
}

// otherNotes explains what is left by hand on the other platforms.
func (m *modernizer) otherNotes() {
	if m.open("GP-PI-04") {
		var refs []string
		for _, e := range m.findings["GP-PI-04"].Evidence {
			if j, _ := m.stepAt(e.Pos); j == nil || j.Pipeline.Platform != "github-actions" {
				refs = append(refs, strings.TrimSuffix(e.Text, " is not pinned to a commit SHA"))
			}
		}
		if len(refs) > 0 {
			sort.Strings(refs)
			m.note("GP-PI-04: pin %s to a full commit SHA (or, where the platform cannot, a protected tag); GP Studio cannot resolve another team's refs offline", strings.Join(dedupeStrings(refs), ", "))
		}
	}
	if m.open("GP-CS-01", assess.Partial) {
		if len(m.platform("gitlab-ci")) > 0 && !m.handled["GP-CS-01"] {
			m.note(`GP-CS-01: the secret scan sees only the latest commit; set GIT_DEPTH: "0" on its job (for the GitLab template, override job secret_detection with variables: GIT_DEPTH: "0")`)
		}
	}
}
