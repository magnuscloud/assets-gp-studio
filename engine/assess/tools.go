package assess

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
)

// ToolSet is templates/assess/tools.yaml, compiled.
type ToolSet struct {
	KnownActions []string `yaml:"known_actions"`
	Tools        []*Tool  `yaml:"tools"`
}

// Tool is a recognisable tool.
type Tool struct {
	ID     string   `yaml:"id"`
	Title  string   `yaml:"title"`
	Golden bool     `yaml:"golden"`
	Gate   *Gate    `yaml:"gate"`
	Match  []*Match `yaml:"match"`
}

// Gate says how a tool fails the build.
type Gate struct {
	Mode      string   `yaml:"mode"` // default, flag, settings
	Fail      []string `yaml:"fail"`
	Soft      []string `yaml:"soft"`
	Threshold string   `yaml:"threshold"`

	fail, soft []*regexp.Regexp
	threshold  *regexp.Regexp
}

// Match is one way to recognise a tool.
type Match struct {
	Action    string                         `yaml:"action"`
	Binary    string                         `yaml:"binary"`
	Sub       map[string][]string            `yaml:"sub"`
	Pattern   string                         `yaml:"pattern"`
	Roles     []string                       `yaml:"roles"`
	WithRoles map[string]map[string][]string `yaml:"with_roles"`
	Flags     map[string][]string            `yaml:"flags"`
	Gate      *Gate                          `yaml:"gate"`

	re    *regexp.Regexp
	flags []flagRE
}

type flagRE struct {
	re    *regexp.Regexp
	roles []string
}

// Roles a tool can have.
var knownRoles = map[string]bool{
	"secrets": true, "sast": true, "sca": true, "iac": true, "image-scan": true,
	"sbom": true, "sbom-attest": true, "sign": true, "attest": true, "verify": true,
	"image-build": true, "package-build": true, "push": true, "promote": true, "deploy": true, "smoke": true,
}

// LoadTools reads and compiles assess/tools.yaml from fsys.
func LoadTools(fsys fs.FS) (*ToolSet, error) {
	b, err := fs.ReadFile(fsys, "assess/tools.yaml")
	if err != nil {
		return nil, err
	}
	ts := &ToolSet{}
	if err := yaml.UnmarshalWithOptions(b, ts, yaml.DisallowUnknownField()); err != nil {
		return nil, fmt.Errorf("assess/tools.yaml: %w", err)
	}
	seen := map[string]bool{}
	for _, t := range ts.Tools {
		if t.ID == "" || seen[t.ID] {
			return nil, fmt.Errorf("assess/tools.yaml: missing or duplicate tool id %q", t.ID)
		}
		seen[t.ID] = true
		if err := t.Gate.compile(); err != nil {
			return nil, fmt.Errorf("assess/tools.yaml: %s: %w", t.ID, err)
		}
		for _, m := range t.Match {
			if err := m.compile(); err != nil {
				return nil, fmt.Errorf("assess/tools.yaml: %s: %w", t.ID, err)
			}
			if err := m.Gate.compile(); err != nil {
				return nil, fmt.Errorf("assess/tools.yaml: %s: %w", t.ID, err)
			}
			for _, roles := range allRoles(m) {
				for _, r := range roles {
					if !knownRoles[r] {
						return nil, fmt.Errorf("assess/tools.yaml: %s: unknown role %q", t.ID, r)
					}
				}
			}
		}
	}
	return ts, nil
}

func allRoles(m *Match) [][]string {
	out := [][]string{m.Roles}
	for _, r := range m.Sub {
		out = append(out, r)
	}
	for _, f := range m.Flags {
		out = append(out, f)
	}
	for _, vals := range m.WithRoles {
		for _, r := range vals {
			out = append(out, r)
		}
	}
	return out
}

func (g *Gate) compile() error {
	if g == nil {
		return nil
	}
	switch g.Mode {
	case "default", "flag", "settings":
	default:
		return fmt.Errorf("gate mode %q (want default, flag or settings)", g.Mode)
	}
	var err error
	if g.fail, err = compileAll(g.Fail); err != nil {
		return err
	}
	if g.soft, err = compileAll(g.Soft); err != nil {
		return err
	}
	if g.Threshold != "" {
		if g.threshold, err = regexp.Compile(g.Threshold); err != nil {
			return err
		}
	}
	return nil
}

func compileAll(pats []string) ([]*regexp.Regexp, error) {
	var out []*regexp.Regexp
	for _, p := range pats {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, err
		}
		out = append(out, re)
	}
	return out, nil
}

func (m *Match) compile() error {
	kinds := 0
	for _, s := range []string{m.Action, m.Binary, m.Pattern} {
		if s != "" {
			kinds++
		}
	}
	if kinds != 1 {
		return fmt.Errorf("a match needs exactly one of action, binary, pattern")
	}
	var err error
	switch {
	case m.Binary != "":
		// The command as typed, or as an image path such as
		// docker.io/aquasec/trivy:0.77.0@sha256:..., then optional flags,
		// then the sub-command.
		pre := `(?:^|[\s/'"=(;&|])` + regexp.QuoteMeta(m.Binary) + `(?:[:@][^\s'"]*)?`
		if len(m.Sub) > 0 {
			var subs []string
			for s := range m.Sub {
				subs = append(subs, regexp.QuoteMeta(s))
			}
			sort.Slice(subs, func(i, j int) bool { return len(subs[i]) > len(subs[j]) })
			m.re, err = regexp.Compile(pre + `(?:\s+-\S+)*\s+(` + strings.Join(subs, "|") + `)(?:\s|$|['";])`)
		} else {
			m.re, err = regexp.Compile(pre + `(?:\s|$|['";])`)
		}
	case m.Pattern != "":
		m.re, err = regexp.Compile(m.Pattern)
	}
	if err != nil {
		return err
	}
	for p, roles := range m.Flags {
		re, err := regexp.Compile(p)
		if err != nil {
			return err
		}
		m.flags = append(m.flags, flagRE{re, roles})
	}
	sort.Slice(m.flags, func(i, j int) bool { return m.flags[i].re.String() < m.flags[j].re.String() })
	return nil
}

// actionName strips the @ref from an action reference.
func actionName(uses string) string {
	n, _, _ := strings.Cut(uses, "@")
	return n
}

func (m *Match) matchesAction(uses string) bool {
	n := strings.ToLower(actionName(uses))
	a := strings.ToLower(m.Action)
	return n == a || strings.HasPrefix(n, strings.TrimSuffix(a, "/")+"/") || (strings.HasSuffix(a, "-") && strings.HasPrefix(n, a))
}

// Known reports whether an action needs no recognising.
func (ts *ToolSet) Known(uses string) bool {
	n := strings.ToLower(actionName(uses))
	for _, k := range ts.KnownActions {
		if strings.HasPrefix(n, strings.ToLower(k)) {
			return true
		}
	}
	return false
}

// Recognise fills step.Tools and returns whether an action reference was
// recognised.
func (ts *ToolSet) Recognise(s *Step) (actionKnown bool) {
	s.Tools = nil
	if s.Uses != "" && !strings.HasPrefix(s.Uses, "./") && !strings.HasPrefix(s.Uses, "docker://") {
		withText := withLines(s.With)
		for _, t := range ts.Tools {
			for _, m := range t.Match {
				if m.Action == "" || !m.matchesAction(s.Uses) {
					continue
				}
				actionKnown = true
				roles := append([]string(nil), m.Roles...)
				for key, vals := range m.WithRoles {
					v := strings.ToLower(strings.TrimSpace(s.With[key]))
					roles = append(roles, vals[v]...)
				}
				for _, f := range m.flags {
					if f.re.MatchString(withText) {
						roles = append(roles, f.roles...)
					}
				}
				s.Tools = append(s.Tools, use(t, m, dedupe(roles), withText, s, s.Uses))
			}
		}
	}
	for _, l := range s.lines() {
		for _, t := range ts.Tools {
			for _, m := range t.Match {
				if m.re == nil {
					continue
				}
				idx := m.re.FindStringSubmatchIndex(l)
				if idx == nil {
					continue
				}
				var sm []string
				for k := 0; k+1 < len(idx); k += 2 {
					if idx[k] < 0 {
						sm = append(sm, "")
					} else {
						sm = append(sm, l[idx[k]:idx[k+1]])
					}
				}
				roles := append([]string(nil), m.Roles...)
				if len(m.Sub) > 0 && len(sm) > 1 {
					roles = append(roles, m.Sub[sm[1]]...)
				}
				for _, f := range m.flags {
					if f.re.MatchString(l) {
						roles = append(roles, f.roles...)
					}
				}
				s.Tools = append(s.Tools, use(t, m, dedupe(roles), l, s, around(l, idx[0])))
			}
		}
	}
	return actionKnown
}

var softLineRE = regexp.MustCompile(`\|\|\s*(true|:|exit\s+0)\s*$`)

func use(t *Tool, m *Match, roles []string, gateText string, s *Step, text string) ToolUse {
	u := ToolUse{Tool: t.ID, Title: t.Title, Roles: roles, Golden: t.Golden, Text: snippet(text)}
	g := m.Gate
	if g == nil {
		g = t.Gate
	}
	if g == nil {
		return u
	}
	any := func(res []*regexp.Regexp) bool {
		for _, re := range res {
			if re.MatchString(gateText) {
				return true
			}
		}
		return false
	}
	switch g.Mode {
	case "default":
		u.Gate = yesNo(!any(g.soft))
	case "flag":
		u.Gate = yesNo(any(g.fail))
	case "settings":
		u.Gate = "settings"
		if any(g.fail) {
			u.Gate = "yes"
		}
	}
	if s.ContinueOnError || softLineRE.MatchString(gateText) {
		u.Gate = "no"
	}
	if g.threshold != nil {
		if sm := g.threshold.FindStringSubmatch(gateText); len(sm) > 1 {
			u.Threshold = lowestSeverity(sm[1])
		}
	}
	return u
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// severityRank orders severities, lowest first.
var severityRank = map[string]int{"info": 0, "low": 1, "moderate": 2, "medium": 2, "high": 3, "critical": 4}

// lowestSeverity returns the lowest severity named in a list such as
// "HIGH,CRITICAL" (normalised to low, medium, high or critical).
func lowestSeverity(list string) string {
	best, rank := "", 99
	for _, s := range strings.FieldsFunc(strings.ToLower(list), func(r rune) bool { return r == ',' || r == ' ' || r == '|' }) {
		if r, ok := severityRank[s]; ok && r < rank {
			best, rank = s, r
		}
	}
	if best == "moderate" {
		best = "medium"
	}
	return best
}

func withLines(with map[string]string) string {
	var keys []string
	for k := range with {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s: %s\n", k, with[k])
	}
	return b.String()
}

func dedupe(l []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range l {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// around returns the part of a long line from just before position i, so
// the snippet shows the matched command rather than docker run options.
func around(l string, i int) string {
	if i <= 40 {
		return l
	}
	start := strings.LastIndexAny(l[:i-20], " \t")
	if start < 0 {
		return l
	}
	return "..." + l[start:]
}

func snippet(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 200 {
		s = s[:197] + "..."
	}
	return s
}

// lines are the step's logical shell lines: its run text and the scripts it
// calls, continuation lines joined, comments dropped. Action inputs that hold
// a script (actions/github-script) count too.
func (s *Step) lines() []string {
	var out []string
	out = append(out, LogicalLines(s.Run)...)
	if sc := s.With["script"]; sc != "" {
		out = append(out, LogicalLines(sc)...)
	}
	for _, sc := range s.Scripts {
		out = append(out, LogicalLines(sc.Text)...)
	}
	return out
}

// LogicalLines splits shell text into logical lines: continuation lines
// joined, blank and comment lines dropped.
func LogicalLines(text string) []string {
	var out []string
	for _, l := range numberedLines(text) {
		out = append(out, l.text)
	}
	return out
}

type numbered struct {
	line int // 1-based line where the logical line starts
	text string
}

func numberedLines(text string) []numbered {
	var out []numbered
	var cur strings.Builder
	start := 0
	for i, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(l)
		if cur.Len() == 0 {
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			start = i + 1
		}
		if strings.HasSuffix(t, "\\") {
			cur.WriteString(strings.TrimSpace(strings.TrimSuffix(t, "\\")) + " ")
			continue
		}
		cur.WriteString(t)
		out = append(out, numbered{start, cur.String()})
		cur.Reset()
	}
	if cur.Len() > 0 {
		out = append(out, numbered{start, cur.String()})
	}
	return out
}

// scriptRE finds repository scripts a shell line runs.
var scriptRE = regexp.MustCompile(`(?:^|[\s;&|(])(?:(?:sh|bash|zsh|pwsh|python3?|node)\s+)?((?:\./|\.\./)?\.?\w[\w./-]*\.(?:sh|bash|ps1|py|js|mjs))(?:\s|$|;|\)|["'])`)

// resolveShell finds the repository scripts each step runs and the images
// it starts with docker run, reading scripts through repo.
func resolveShell(repo *Repository, o *Observed, s *Step) {
	seen := map[string]bool{}
	for _, l := range LogicalLines(s.Run) {
		for _, m := range scriptRE.FindAllStringSubmatch(l, -1) {
			p := m[1]
			if strings.Contains(p, "$") || strings.HasPrefix(p, "/") {
				continue
			}
			p = strings.TrimPrefix(path.Clean(p), "./")
			if seen[p] || strings.HasPrefix(p, "..") {
				continue
			}
			b, err := repo.ReadFile(p)
			if err != nil {
				continue
			}
			seen[p] = true
			s.Scripts = append(s.Scripts, Script{Path: p, Text: string(b)})
			addFile(o, p)
		}
	}
	for _, img := range runImages(s.Run) {
		s.Images = append(s.Images, Image{Ref: img, Pos: s.Pos})
	}
	for _, sc := range s.Scripts {
		for _, l := range numberedLines(sc.Text) {
			for _, img := range runImages(l.text) {
				s.Images = append(s.Images, Image{Ref: img, Pos: Pos{File: sc.Path, Line: l.line}})
			}
		}
	}
}

func addFile(o *Observed, f string) {
	for _, x := range o.Files {
		if x == f {
			return
		}
	}
	o.Files = append(o.Files, f)
}

// runValueOpts are docker/podman run options that take a value.
var runValueOpts = map[string]bool{
	"-v": true, "--volume": true, "-e": true, "--env": true, "-w": true, "--workdir": true,
	"-u": true, "--user": true, "--entrypoint": true, "--network": true, "--net": true,
	"--name": true, "--platform": true, "--mount": true, "--env-file": true, "-p": true,
	"--publish": true, "--add-host": true, "--cap-add": true, "--cap-drop": true,
	"--security-opt": true, "--label": true, "-l": true, "--memory": true, "-m": true,
	"--cpus": true, "--tmpfs": true, "--ulimit": true, "--device": true, "--pull": true,
	"--hostname": true, "-h": true, "--ipc": true, "--pid": true, "--runtime": true,
	"--shm-size": true, "--log-driver": true, "--log-opt": true, "--dns": true,
	"--group-add": true, "--label-file": true, "--gpus": true, "--cidfile": true,
	"--restart": true, "--stop-signal": true, "--userns": true, "--uts": true,
}

var dockerRunRE = regexp.MustCompile(`\b(?:docker|podman)\s+(?:container\s+)?run\s`)

// runImages returns the images started by docker/podman run in text,
// skipping references built from variables.
func runImages(text string) []string {
	var out []string
	for _, l := range LogicalLines(text) {
		for _, loc := range dockerRunRE.FindAllStringIndex(l, -1) {
			words := shellWords(l[loc[1]:])
			for i := 0; i < len(words); i++ {
				w := words[i]
				if strings.HasPrefix(w, "-") {
					if runValueOpts[w] {
						i++
					}
					continue
				}
				if !strings.Contains(w, "$") {
					out = append(out, w)
				}
				break
			}
		}
	}
	return out
}

// shellWords splits a line into words, honouring quotes (enough for
// finding an image name, not a full shell parser).
func shellWords(s string) []string {
	var out []string
	var cur strings.Builder
	in := rune(0)
	has := false
	depth := 0
	for _, r := range s {
		switch {
		case in != 0:
			if r == in {
				in = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '(' && strings.HasSuffix(cur.String(), "$"):
			depth++
			cur.WriteRune(r)
		case r == ')' && depth > 0:
			depth--
			cur.WriteRune(r)
		case depth > 0:
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			in, has = r, true
		case r == ' ' || r == '\t':
			if has || cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		case r == ';' || r == '|' || r == '&':
			if has || cur.Len() > 0 {
				out = append(out, cur.String())
			}
			return out
		default:
			cur.WriteRune(r)
		}
	}
	if has || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}
