package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
)

// Modernize turns Assess findings into edits of the team's own pipeline
// files: pins, settings and missing scan steps. It works offline, from GP
// Studio's own pinned versions (templates/tools.yaml), and returns a change
// set to review; nothing is written until ApplyChangeSet is called with it.
//
// Automatic fixes cover GitHub Actions, GitLab CI, Azure Pipelines and
// Jenkins files and Dockerfiles (modernize_ci.go for the last three). Other
// findings are listed as skipped, with the catalogue's fix hint.

// ModernizeSchema versions the change set's JSON.
const ModernizeSchema = "gpstudio.modernize/v1"

// ChangeSet is what Modernize proposes for one repository.
type ChangeSet struct {
	Schema  string     `json:"schema"`
	Repo    string     `json:"repo"`
	ID      string     `json:"id"` // hash of every change: apply only what was previewed
	Files   []*ModFile `json:"files"`
	Skipped []ModSkip  `json:"skipped"`
	Notes   []string   `json:"notes,omitempty"`
}

// ModFile is one file's change.
type ModFile struct {
	Path      string   `json:"path"`
	Create    bool     `json:"create,omitempty"` // a new file: it must still not exist on apply
	BeforeSHA string   `json:"before_sha256"`
	Diff      string   `json:"diff"`
	Fixes     []ModFix `json:"fixes"`
	after     []byte
}

// ModFix is one fix inside a file.
type ModFix struct {
	Control string `json:"control"`
	Line    int    `json:"line"`
	Summary string `json:"summary"`
}

// ModSkip is a finding Modernize does not fix automatically.
type ModSkip struct {
	Control string `json:"control"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	Why     string `json:"why"`
}

// Changes counts the fixes in the change set.
func (cs *ChangeSet) Changes() int {
	n := 0
	for _, f := range cs.Files {
		n += len(f.Fixes)
	}
	return n
}

// Modernize proposes fixes for the report's findings in dir. only limits
// the fixes to those controls (all fixable findings when empty).
func (c *Catalog) Modernize(dir string, r *assess.Report, only []string) (*ChangeSet, error) {
	if r.Observed == nil {
		return nil, fmt.Errorf("the report has no observed pipelines")
	}
	m := &modernizer{c: c, dir: dir, r: r, o: r.Observed, files: map[string]*editFile{},
		want: map[string]bool{}, handled: map[string]bool{}}
	for _, id := range only {
		m.want[strings.ToUpper(strings.TrimSpace(id))] = true
	}
	if lock, ok, err := ReadLock(dir); err == nil && ok {
		m.generated = lock.Files
	}
	m.findings = map[string]*assess.Finding{}
	for _, f := range r.Findings {
		m.findings[f.ID] = f
	}
	m.credentials()
	m.permissions()
	m.idTokens()
	m.updates()
	m.pinActions()
	m.pinImages()
	m.checkouts()
	m.gates()
	m.applyWiths()
	m.prSteps()
	m.concurrency()
	m.scanJob()
	// GitLab CI, Azure Pipelines and Jenkins (modernize_ci.go)
	m.azureCheckouts()
	m.gatesOther()
	m.injection()
	m.prOther()
	m.concurrencyOther()
	m.gitlabScanJobs()
	m.otherNotes()
	return m.result()
}

type modernizer struct {
	c        *Catalog
	dir      string
	r        *assess.Report
	o        *assess.Observed
	files    map[string]*editFile
	findings map[string]*assess.Finding
	want     map[string]bool
	handled  map[string]bool // controls with at least one fix
	notes    []string
	// with: inputs to set, per step, applied together by applyWiths
	withSets  map[*assess.Step][]withSet
	withOrder []*assess.Step
	// generated: files GP Studio generated (from .gpstudio/lock); changed
	// through gpstudio.yaml and upgrade, never edited here
	generated   map[string]string
	keptGenFile map[string]bool
	// branch: the default branch, for Azure and Jenkins conditions
	branch        string
	jenkinsLocked map[string]bool
	// created: new files (modernize_creds.go)
	created     map[string]*createdFile
	oidcJobs    map[*assess.Job]bool // jobs moved to an OIDC login
	idTokenJobs map[*assess.Job]bool // jobs permissions() gave id-token: write
	jenkinsOIDC map[string]bool
}

type withSet struct{ key, value, control, why string }

func (m *modernizer) setWith(s *assess.Step, x withSet) {
	if m.withSets == nil {
		m.withSets = map[*assess.Step][]withSet{}
	}
	if _, ok := m.withSets[s]; !ok {
		m.withOrder = append(m.withOrder, s)
	}
	for _, y := range m.withSets[s] {
		if y.key == x.key {
			return
		}
	}
	m.withSets[s] = append(m.withSets[s], x)
}

// open reports whether the control has a finding to fix and is selected.
func (m *modernizer) open(id string, results ...string) bool {
	if len(m.want) > 0 && !m.want[id] {
		return false
	}
	f := m.findings[id]
	if f == nil {
		return false
	}
	if len(results) == 0 {
		results = []string{assess.Fail, assess.Partial}
	}
	for _, r := range results {
		if f.Result == r {
			return true
		}
	}
	return false
}

func (m *modernizer) note(format string, args ...any) {
	m.notes = append(m.notes, fmt.Sprintf(format, args...))
}

// ---- line editing ----

type editFile struct {
	path    string
	before  []byte
	lines   []string
	nl      bool // ends with a newline
	insertA map[int][]string
	insertB map[int][]string
	deleted map[int]bool
	fixes   []ModFix
}

func (m *modernizer) file(p string) *editFile {
	if f, ok := m.files[p]; ok {
		return f
	}
	if _, gen := m.generated[p]; gen {
		if m.keptGenFile == nil {
			m.keptGenFile = map[string]bool{}
		}
		if !m.keptGenFile[p] {
			m.keptGenFile[p] = true
			m.note("%s was generated by GP Studio: change %s and run `gpstudio upgrade` instead of editing it", p, ConfigFileName)
		}
		return nil
	}
	repo, err := assess.OpenRepository(m.dir)
	if err != nil {
		return nil
	}
	b, err := repo.ReadFile(p)
	if err != nil {
		return nil
	}
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	f := &editFile{path: p, before: b, nl: strings.HasSuffix(text, "\n"),
		insertA: map[int][]string{}, insertB: map[int][]string{}, deleted: map[int]bool{}}
	f.lines = strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	m.files[p] = f
	return f
}

func (f *editFile) line(n int) string {
	if n < 1 || n > len(f.lines) {
		return ""
	}
	return f.lines[n-1]
}

func (f *editFile) fix(control string, line int, format string, args ...any) {
	f.fixes = append(f.fixes, ModFix{Control: control, Line: line, Summary: fmt.Sprintf(format, args...)})
}

func indent(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }

func blank(s string) bool { t := strings.TrimSpace(s); return t == "" || strings.HasPrefix(t, "#") }

// keyIndent is the indentation of the keys of the mapping that starts on
// line n (a "- key:" list item or a "key:" line).
func (f *editFile) keyIndent(n int) int {
	l := f.line(n)
	in := indent(l)
	if strings.HasPrefix(strings.TrimSpace(l), "- ") {
		return in + 2
	}
	return in
}

// block returns the lines (inclusive) of the mapping or list item starting
// at line n: up to the next line at the same or a lower indentation.
func (f *editFile) block(n int) (int, int) {
	l := f.line(n)
	base := indent(l)
	end := n
	for i := n + 1; i <= len(f.lines); i++ {
		if blank(f.lines[i-1]) {
			continue
		}
		if indent(f.lines[i-1]) <= base {
			break
		}
		end = i
	}
	return n, end
}

// key finds "key:" at indentation in within lines [from, to].
func (f *editFile) key(from, to, in int, key string) int {
	for i := from; i <= to; i++ {
		l := f.line(i)
		t := strings.TrimSpace(l)
		t = strings.TrimPrefix(t, "- ")
		pos := indent(l)
		if strings.HasPrefix(strings.TrimSpace(l), "- ") {
			pos += 2
		}
		if pos == in && (strings.HasPrefix(t, key+":")) {
			return i
		}
	}
	return 0
}

func spaces(n int) string { return strings.Repeat(" ", n) }

// render applies the edits.
func (f *editFile) render() []byte {
	var out []string
	for i, l := range f.lines {
		n := i + 1
		out = append(out, f.insertB[n]...)
		if !f.deleted[n] {
			out = append(out, l)
		}
		out = append(out, f.insertA[n]...)
	}
	s := strings.Join(out, "\n")
	if f.nl {
		s += "\n"
	}
	return []byte(s)
}

// ---- fixes ----

func (m *modernizer) gitHub() []*assess.Pipeline {
	var out []*assess.Pipeline
	for _, p := range m.o.Pipelines {
		if p.Platform == "github-actions" {
			out = append(out, p)
		}
	}
	return out
}

var roleInputKeys = []string{"role-to-assume", "client-id", "workload_identity_provider"}

// permissions: GP-PI-01, top-level read-only permissions, and an id-token
// scope for jobs that log in to a cloud with OIDC.
func (m *modernizer) permissions() {
	if !m.open("GP-PI-01") {
		return
	}
	for _, p := range m.gitHub() {
		if p.CalledOnly {
			continue
		}
		f := m.file(p.Pos.File)
		if f == nil {
			continue
		}
		switch {
		case p.Permissions == nil:
			jobs := 0
			for i, l := range f.lines {
				if strings.HasPrefix(l, "jobs:") {
					jobs = i + 1
					break
				}
			}
			if jobs == 0 {
				continue
			}
			f.insertB[jobs] = append(f.insertB[jobs], "permissions:", "  contents: read", "")
			f.fix("GP-PI-01", jobs, "add top-level permissions: contents: read")
		case p.Permissions.All == "write-all":
			n := p.Permissions.Pos.Line
			if !strings.Contains(f.line(n), "write-all") {
				continue
			}
			f.lines[n-1] = strings.Replace(f.line(n), "write-all", "", 1)
			f.lines[n-1] = strings.TrimRight(f.lines[n-1], " ")
			f.insertA[n] = append(f.insertA[n], spaces(indent(f.line(n))+2)+"contents: read")
			f.fix("GP-PI-01", n, "replace permissions: write-all with contents: read")
		default:
			continue
		}
		m.handled["GP-PI-01"] = true
		for _, j := range p.Jobs {
			if j.Permissions != nil || j.Calls != "" {
				continue
			}
			oidc := false
			for _, s := range j.Steps {
				for _, k := range roleInputKeys {
					oidc = oidc || s.With[k] != ""
				}
			}
			if !oidc || j.Pos.File != f.path {
				continue
			}
			in := indent(f.line(j.Pos.Line)) + 2
			f.insertA[j.Pos.Line] = append(f.insertA[j.Pos.Line], spaces(in)+"permissions:", spaces(in+2)+"contents: read", spaces(in+2)+"id-token: write")
			if m.idTokenJobs == nil {
				m.idTokenJobs = map[*assess.Job]bool{}
			}
			m.idTokenJobs[j] = true
			f.fix("GP-PI-01", j.Pos.Line, "job %s logs in to the cloud with OIDC: grant it id-token: write", j.ID)
		}
		m.note("%s: jobs that write (releases, packages, comments, pushes with GITHUB_TOKEN) need their own permissions: block; add the scopes they use", p.Pos.File)
	}
}

var shaRefRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

func major(ref string) string {
	ref = strings.TrimPrefix(ref, "v")
	maj, _, _ := strings.Cut(ref, ".")
	return maj
}

// hijackedTrivyTag: trivy-action tags 0.0.1 to 0.34.2 were force-pushed to
// malicious commits in March 2026 (CVE-2026-33634); moving tags (master,
// main, v0) may have pointed there too.
func hijackedTrivyTag(ref string) bool {
	var v [3]int
	parts := strings.SplitN(strings.TrimPrefix(ref, "v"), ".", 3)
	if len(parts) != 3 {
		return true
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return true
		}
		v[i] = n
	}
	return v[0] == 0 && (v[1] < 34 || v[1] == 34 && v[2] <= 2)
}

// pinActions: GP-PI-04, actions GP Studio pins itself, at the same major
// version as the workflow uses.
func (m *modernizer) pinActions() {
	if !m.open("GP-PI-04") {
		return
	}
	pins := map[string]Pin{}
	for _, p := range m.c.Tools.Actions {
		if p.SHA != "" {
			pins[strings.ToLower(p.Repo)] = p
		}
	}
	var unknown []string
	seen := map[string]bool{}
	for _, p := range m.gitHub() {
		for _, j := range p.Jobs {
			for _, s := range j.Steps {
				name, ref, ok := strings.Cut(s.Uses, "@")
				if !ok || shaRefRE.MatchString(ref) || strings.HasPrefix(s.Uses, "./") || strings.HasPrefix(s.Uses, "docker://") {
					continue
				}
				if strings.EqualFold(name, "aquasecurity/trivy-action") && hijackedTrivyTag(ref) && !seen["cve:"+s.Uses] {
					seen["cve:"+s.Uses] = true
					m.note("GP-PI-04: %s: trivy-action tags up to 0.34.2 pointed at malicious commits on 19-20 March 2026 (CVE-2026-33634). If this workflow ran then, treat every secret it could read as exposed and rotate it", s.Uses)
				}
				pin, known := pins[strings.ToLower(name)]
				if !known || major(ref) != major(pin.Tag) {
					if !seen[s.Uses] {
						seen[s.Uses] = true
						unknown = append(unknown, s.Uses)
					}
					continue
				}
				f := m.file(s.Pos.File)
				if f == nil {
					continue
				}
				from, to := f.block(s.Pos.Line)
				for i := from; i <= to; i++ {
					l := f.line(i)
					if strings.Contains(l, "uses:") && strings.Contains(l, name+"@"+ref) {
						l = strings.Replace(l, name+"@"+ref, name+"@"+pin.SHA, 1)
						if !strings.Contains(l, "#") {
							l += " # " + pin.Tag
						}
						f.lines[i-1] = l
						f.fix("GP-PI-04", i, "pin %s@%s to %s (%s)", name, ref, pin.SHA[:12], pin.Tag)
						m.handled["GP-PI-04"] = true
						break
					}
				}
			}
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		m.note("GP-PI-04: GP Studio has no pin for %s; resolve each tag's commit (git ls-remote --tags https://github.com/<owner>/<repo>) and pin it", strings.Join(unknown, ", "))
	}
}

func normImage(name string) string {
	name = strings.TrimPrefix(name, "docker.io/")
	name = strings.TrimPrefix(name, "index.docker.io/")
	return strings.TrimPrefix(name, "library/")
}

func splitImage(ref string) (name, tag string) {
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[:i], ref[i+1:]
	}
	return ref, "latest"
}

// pinImages: GP-PI-05 and GP-CT-02, images whose exact tag GP Studio pins.
func (m *modernizer) pinImages() {
	pins := map[string]Pin{}
	for _, set := range []map[string]Pin{m.c.Tools.Images, m.c.Tools.BaseImages} {
		for _, p := range set {
			if p.Digest != "" {
				pins[normImage(p.Image)+":"+p.Tag] = p
			}
		}
	}
	for _, id := range []string{"GP-PI-05", "GP-CT-02"} {
		if !m.open(id) {
			continue
		}
		var unknown []string
		for _, e := range m.findings[id].Evidence {
			ref := strings.TrimPrefix(e.Text, "FROM ")
			if strings.Contains(ref, "@") || strings.Contains(ref, "$") {
				continue
			}
			name, tag := splitImage(ref)
			pin, ok := pins[normImage(name)+":"+tag]
			if !ok {
				unknown = append(unknown, ref)
				continue
			}
			f := m.file(e.Pos.File)
			if f == nil {
				continue
			}
			re := regexp.MustCompile(regexp.QuoteMeta(ref) + `(\s|$|["'])`)
			for i := e.Pos.Line; i >= 1 && i <= len(f.lines) && i < e.Pos.Line+60; i++ {
				l := f.line(i)
				if loc := re.FindStringIndex(l); loc != nil {
					end := loc[0] + len(ref)
					f.lines[i-1] = l[:end] + "@" + pin.Digest + l[end:]
					f.fix(id, i, "pin %s to its digest", ref)
					m.handled[id] = true
					break
				}
			}
		}
		if len(unknown) > 0 {
			m.note("%s: GP Studio has no digest for %s; resolve each with `crane digest <image>` or `docker buildx imagetools inspect` and pin it", id, strings.Join(dedupeStrings(unknown), ", "))
		}
	}
}

func dedupeStrings(l []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range l {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// checkouts: GP-PI-07 (persist-credentials: false) and GP-CS-01 (full
// history where secrets are scanned) on actions/checkout steps.
func (m *modernizer) checkouts() {
	for _, p := range m.gitHub() {
		for _, j := range p.Jobs {
			secrets := j.HasRole("secrets")
			for _, s := range j.Steps {
				if !strings.HasPrefix(strings.ToLower(s.Uses), "actions/checkout@") || s.FromAction != "" {
					continue
				}
				if secrets && m.open("GP-CS-01", assess.Partial) && s.With["fetch-depth"] != "0" {
					m.setWith(s, withSet{"fetch-depth", "0", "GP-CS-01", "full history for the secret scan"})
				}
				if m.open("GP-PI-07") && s.With["persist-credentials"] != "false" {
					m.setWith(s, withSet{"persist-credentials", "false", "GP-PI-07", "do not keep the token in .git/config"})
				}
			}
		}
	}
}

// applyWiths writes the queued with: inputs, adding the with: block where
// the step has none.
func (m *modernizer) applyWiths() {
	for _, s := range m.withOrder {
		f := m.file(s.Pos.File)
		if f == nil {
			continue
		}
		from, to := f.block(s.Pos.Line)
		in := f.keyIndent(s.Pos.Line)
		with := f.key(from, to, in, "with")
		if with == 0 {
			uses := f.key(from, to, in, "uses")
			if uses == 0 {
				continue
			}
			f.insertA[uses] = append(f.insertA[uses], spaces(in)+"with:")
			for _, x := range m.withSets[s] {
				f.insertA[uses] = append(f.insertA[uses], spaces(in+2)+x.key+": "+x.value)
				f.fix(x.control, uses, "set %s: %s (%s)", x.key, x.value, x.why)
				m.handled[x.control] = true
			}
			continue
		}
		wf, wt := f.block(with)
		for _, x := range m.withSets[s] {
			if existing := f.key(wf+1, wt, in+2, x.key); existing > 0 {
				f.lines[existing-1] = spaces(in+2) + x.key + ": " + x.value
				f.fix(x.control, existing, "set %s: %s (%s)", x.key, x.value, x.why)
			} else {
				f.insertA[with] = append(f.insertA[with], spaces(in+2)+x.key+": "+x.value)
				f.fix(x.control, with, "set %s: %s (%s)", x.key, x.value, x.why)
			}
			m.handled[x.control] = true
		}
	}
}

var softTailRE = regexp.MustCompile(`\s*\|\|\s*(true|:|exit\s+0)\s*$`)
var exitZeroRE = regexp.MustCompile(`--exit-code[= ]0\b`)

// gates: GP-QG-01, scanners that never fail the build.
func (m *modernizer) gates() {
	if !m.open("GP-QG-01") {
		return
	}
	for _, p := range m.gitHub() {
		for _, j := range p.Jobs {
			for _, s := range j.Steps {
				for _, u := range s.Tools {
					if u.Gate != "no" || !isGateRole(u.Roles) || s.FromAction != "" {
						continue
					}
					f := m.file(s.Pos.File)
					if f == nil {
						continue
					}
					if s.Uses != "" && (s.With["exit-code"] != "" || strings.HasPrefix(strings.ToLower(s.Uses), "aquasecurity/trivy-action@")) && s.With["exit-code"] != "1" {
						m.setWith(s, withSet{"exit-code", `"1"`, "GP-QG-01", u.Title + " fails the job on findings"})
					}
					from, to := f.block(s.Pos.Line)
					in := f.keyIndent(s.Pos.Line)
					if s.ContinueOnError {
						if n := f.key(from, to, in, "continue-on-error"); n > 0 && !f.deleted[n] {
							f.deleted[n] = true
							f.fix("GP-QG-01", n, "%s: remove continue-on-error so findings fail the job", u.Title)
							m.handled["GP-QG-01"] = true
						}
					}
					for i := from; i <= to; i++ {
						l := f.line(i)
						if softTailRE.MatchString(l) && toolOnLine(l, u) {
							f.lines[i-1] = softTailRE.ReplaceAllString(l, "")
							f.fix("GP-QG-01", i, "%s: drop the trailing || true", u.Title)
							m.handled["GP-QG-01"] = true
						}
						if exitZeroRE.MatchString(l) && strings.Contains(strings.ToLower(u.Text), "exit-code") {
							f.lines[i-1] = exitZeroRE.ReplaceAllString(l, "--exit-code 1")
							f.fix("GP-QG-01", i, "%s: --exit-code 1 so findings fail the job", u.Title)
							m.handled["GP-QG-01"] = true
						}
					}
				}
			}
		}
	}
	if m.handled["GP-QG-01"] {
		m.note("GP-QG-01: once the scanners gate, existing findings fail the build; accept known ones in the tool's ignore file with a reason, rather than turning the gate off")
	}
}

func isGateRole(roles []string) bool {
	for _, r := range roles {
		switch r {
		case "secrets", "sast", "sca", "image-scan":
			return true
		}
	}
	return false
}

func toolOnLine(l string, u assess.ToolUse) bool {
	return strings.Contains(strings.ToLower(l), strings.ToLower(u.Tool)) || strings.Contains(strings.ToLower(l), strings.ToLower(strings.Fields(u.Title + " x")[0]))
}

// prSteps: GP-PI-08 and GP-CR-02, steps that publish, deploy or log in to
// a cloud for pull requests get a condition that keeps them off pull
// requests. The step, not the job, so the build and scans still run.
func (m *modernizer) prSteps() {
	const cond = "github.event_name != 'pull_request' && github.event_name != 'pull_request_target'"
	done := map[string]bool{}
	for _, id := range []string{"GP-PI-08", "GP-CR-02"} {
		if !m.open(id) {
			continue
		}
		for _, e := range m.findings[id].Evidence {
			key := fmt.Sprintf("%s:%d", e.Pos.File, e.Pos.Line)
			if done[key] {
				m.handled[id] = true
				continue
			}
			var step *assess.Step
			for _, p := range m.gitHub() {
				for _, j := range p.Jobs {
					for _, st := range j.Steps {
						if st.Pos == e.Pos && st.FromAction == "" {
							step = st
						}
					}
				}
			}
			if step == nil {
				continue
			}
			f := m.file(step.Pos.File)
			if f == nil {
				continue
			}
			first := f.line(step.Pos.Line)
			if !strings.HasPrefix(strings.TrimSpace(first), "- ") {
				continue
			}
			done[key] = true
			from, to := f.block(step.Pos.Line)
			in := f.keyIndent(step.Pos.Line)
			if n := f.key(from, to, in, "if"); n > 0 {
				l := f.line(n)
				i := strings.Index(l, "if:")
				old := strings.TrimSpace(l[i+3:])
				old = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(old, "${{"), "}}"))
				f.lines[n-1] = l[:i] + "if: (" + old + ") && " + cond
			} else {
				// "- run: |" cannot take a key after it: start the item with if:.
				dash := strings.Index(first, "- ")
				f.lines[step.Pos.Line-1] = first[:dash] + "- if: " + cond
				f.insertA[step.Pos.Line] = append([]string{spaces(in) + strings.TrimSpace(first[dash+2:])}, f.insertA[step.Pos.Line]...)
			}
			f.fix(id, step.Pos.Line, "%s: run this step only outside pull requests", strings.TrimPrefix(e.Text, "job "))
			m.handled[id] = true
		}
	}
}

// concurrency: GP-DP-04, one deploy at a time per environment.
func (m *modernizer) concurrency() {
	if !m.open("GP-DP-04") {
		return
	}
	for _, p := range m.gitHub() {
		if p.Concurrency {
			continue
		}
		for _, j := range p.Jobs {
			if j.Environment == "" || j.Concurrency {
				continue
			}
			f := m.file(j.Pos.File)
			if f == nil {
				continue
			}
			in := indent(f.line(j.Pos.Line)) + 2
			group := "deploy-" + strings.NewReplacer("${{", "", "}}", "", " ", "").Replace(j.Environment)
			f.insertA[j.Pos.Line] = append(f.insertA[j.Pos.Line], spaces(in)+"concurrency:", spaces(in+2)+"group: "+group, spaces(in+2)+"cancel-in-progress: false")
			f.fix("GP-DP-04", j.Pos.Line, "job %s: one deploy to %s at a time, never cancelled", j.ID, j.Environment)
			m.handled["GP-DP-04"] = true
		}
	}
}

// scanJob: GP-CS-01..04 failing outright: add a job that runs GP Studio's
// pinned scanners to the workflow that runs for pull requests.
func (m *modernizer) scanJob() {
	type scan struct {
		control, name, run string
	}
	img := func(k string) string {
		p := m.c.Tools.Images[k]
		return p.Image + ":" + p.Tag + "@" + p.Digest
	}
	// Checkov warns only, as in a generated pipeline (security.iac_mode
	// defaults to warn): without a commercial API key it cannot gate by
	// severity, and its Dockerfile checks fail most images (HEALTHCHECK).
	all := []scan{
		{"GP-CS-01", "Secret scan (Gitleaks)", `docker run --rm -v "$PWD:/work:ro" \
  -e GIT_CONFIG_COUNT=1 -e GIT_CONFIG_KEY_0=safe.directory -e GIT_CONFIG_VALUE_0=/work \
  ` + img("gitleaks") + ` \
  git --redact --no-banner --exit-code 1 /work`},
		{"GP-CS-02", "SAST (Semgrep)", `docker run --rm -v "$PWD:/src:ro" -w /src ` + img("semgrep") + ` \
  semgrep scan --config p/default --metrics=off --disable-version-check --severity ERROR --error .`},
		{"GP-CS-03", "Dependency scan (Trivy)", `docker run --rm -v "$PWD:/work:ro" ` + img("trivy") + ` \
  fs --scanners vuln --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 --no-progress /work`},
		{"GP-CS-04", "IaC and Dockerfile scan (Checkov)", `docker run --rm -v "$PWD:/work:ro" ` + img("checkov") + ` \
  -d /work --framework terraform,kubernetes,dockerfile,github_actions --skip-download --compact --quiet --soft-fail`},
	}
	var add []scan
	for _, s := range all {
		if m.open(s.control, assess.Fail) {
			add = append(add, s)
		}
	}
	if len(add) == 0 {
		return
	}
	var target *assess.Pipeline
	for _, p := range m.gitHub() {
		if p.HasTrigger("pull_request") && !p.CalledOnly {
			target = p
			break
		}
	}
	if target == nil {
		for _, p := range m.gitHub() {
			if !p.CalledOnly {
				target = p
				break
			}
		}
	}
	if target == nil || len(target.Jobs) == 0 {
		return
	}
	f := m.file(target.Pos.File)
	if f == nil {
		return
	}
	jin := indent(f.line(target.Jobs[0].Pos.Line))
	// The end of the jobs: block: the last line before the next top-level key.
	end := len(f.lines)
	inJobs := false
	for i, l := range f.lines {
		if strings.HasPrefix(l, "jobs:") {
			inJobs = true
			continue
		}
		if inJobs && l != "" && indent(l) == 0 && !strings.HasPrefix(l, "#") {
			end = i
			break
		}
	}
	for end > 1 && strings.TrimSpace(f.line(end)) == "" {
		end--
	}
	co := m.c.Tools.Actions["checkout"]
	j := func(n int, s string) string { return spaces(jin+n) + s }
	lines := []string{"",
		j(0, "# Added by GP Studio Modernize: code security scans with pinned tools."),
		j(0, "gpstudio-code-scan:"),
		j(2, "name: Code security scans"),
		j(2, "runs-on: ubuntu-24.04"),
		j(2, "permissions:"),
		j(4, "contents: read"),
		j(2, "steps:"),
		j(4, "- uses: "+co.Repo+"@"+co.SHA+" # "+co.Tag),
		j(6, "with:"),
		j(8, "fetch-depth: 0"),
		j(8, "persist-credentials: false"),
	}
	for _, s := range add {
		lines = append(lines, j(4, "- name: "+s.name), j(6, "run: |"))
		for _, l := range strings.Split(s.run, "\n") {
			lines = append(lines, j(8, l))
		}
		f.fix(s.control, end+1, "add %s to job gpstudio-code-scan", s.name)
		m.handled[s.control] = true
	}
	f.insertA[end] = append(f.insertA[end], lines...)
	// Jobs that push or deploy wait for the scans.
	for _, jb := range target.Jobs {
		if !(jb.HasRole("push") || jb.HasRole("promote") || jb.HasRole("deploy")) || jb.Pos.File != f.path {
			continue
		}
		from, to := f.block(jb.Pos.Line)
		in := indent(f.line(jb.Pos.Line)) + 2
		n := f.key(from+1, to, in, "needs")
		switch {
		case n == 0:
			f.insertA[jb.Pos.Line] = append(f.insertA[jb.Pos.Line], spaces(in)+"needs: [gpstudio-code-scan]")
		case strings.HasSuffix(strings.TrimSpace(f.line(n)), "]"):
			l := strings.TrimRight(f.line(n), " ")
			f.lines[n-1] = l[:len(l)-1] + ", gpstudio-code-scan]"
		case strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(f.line(n)), "needs:")) == "":
			f.insertA[n] = append(f.insertA[n], spaces(in+2)+"- gpstudio-code-scan")
		default:
			v := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(f.line(n)), "needs:"))
			f.lines[n-1] = spaces(in) + "needs: [" + v + ", gpstudio-code-scan]"
		}
		f.fix("GP-QG-04", jb.Pos.Line, "job %s waits for gpstudio-code-scan before it pushes or deploys", jb.ID)
	}
}

// result renders the files, checks they still parse, and lists the skipped
// findings.
func (m *modernizer) result() (*ChangeSet, error) {
	cs := &ChangeSet{Schema: ModernizeSchema, Repo: filepath.Base(m.dir), Files: []*ModFile{}, Skipped: []ModSkip{}}
	var paths []string
	for p := range m.files {
		paths = append(paths, p)
	}
	for p := range m.created {
		if _, ok := m.files[p]; !ok {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		if c, ok := m.created[p]; ok {
			cs.Files = append(cs.Files, &ModFile{Path: p, Create: true, Diff: unified(p, nil, c.content), Fixes: c.fixes, after: c.content})
			fmt.Fprintf(h, "%s\x00new\x00%s\x00", p, c.content)
			continue
		}
		f := m.files[p]
		if len(f.fixes) == 0 {
			continue
		}
		after := f.render()
		if strings.HasSuffix(p, ".yml") || strings.HasSuffix(p, ".yaml") {
			if _, err := assess.ParseYAML(after); err != nil {
				for _, x := range f.fixes {
					delete(m.handled, x.Control)
				}
				m.note("%s: the edits would not parse as YAML, so none were made to it (%v)", p, err)
				continue
			}
		}
		sum := sha256.Sum256(f.before)
		mf := &ModFile{Path: p, BeforeSHA: hex.EncodeToString(sum[:]), Diff: unified(p, f.before, after), Fixes: f.fixes, after: after}
		sort.SliceStable(mf.Fixes, func(i, j int) bool { return mf.Fixes[i].Line < mf.Fixes[j].Line })
		cs.Files = append(cs.Files, mf)
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00", p, mf.BeforeSHA, after)
	}
	cs.ID = hex.EncodeToString(h.Sum(nil))[:16]
	for _, fd := range m.r.Findings {
		if fd.Result != assess.Fail && fd.Result != assess.Partial {
			continue
		}
		if len(m.want) > 0 && !m.want[fd.ID] {
			continue
		}
		if m.handled[fd.ID] {
			continue
		}
		why := fd.Fix.Text
		switch fd.Fix.Kind {
		case "adopt-module":
			why = "structural: generate this part with GP Studio (see the suggested settings). " + why
		}
		cs.Skipped = append(cs.Skipped, ModSkip{Control: fd.ID, Title: fd.Title, Kind: fd.Fix.Kind, Why: why})
	}
	cs.Notes = m.notes
	return cs, nil
}

// ApplyChangeSet writes the change set's files under dir. Each file must
// still be exactly what was read when the change set was made.
func ApplyChangeSet(dir string, cs *ChangeSet) ([]string, error) {
	var files []File
	for _, f := range cs.Files {
		p, err := SafeJoin(dir, f.Path)
		if err != nil {
			return nil, err
		}
		if f.Create {
			if _, err := os.Lstat(p); err == nil {
				return nil, fmt.Errorf("%s was created since the preview; run Modernize again", f.Path)
			}
			files = append(files, File{Path: f.Path, Content: f.after})
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != f.BeforeSHA {
			return nil, fmt.Errorf("%s changed since the preview; run Modernize again", f.Path)
		}
		files = append(files, File{Path: f.Path, Content: f.after})
	}
	return WriteFiles(dir, files)
}
