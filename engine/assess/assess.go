// Package assess analyses an existing repository's CI/CD pipelines and
// reports, control by control, how far they are from the golden path. It
// reads files only: it runs nothing, calls nothing and writes nothing.
// Platform readers (one package each, see the readers package) turn
// pipeline files into the CI-neutral observed model; the checks, scoring
// and report work on that model alone.
package assess

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
)

// ReportSchema names the JSON report format; it changes only with a new version.
const ReportSchema = "gpstudio.assess/v1"

// Options control one assessment.
type Options struct {
	// Platform limits the readers to one platform id; "" or "auto" runs
	// every reader whose files are present.
	Platform string
	// Profile adjusts the standard (nil: the standard profile).
	Profile *Profile
	// Exceptions are accepted gaps.
	Exceptions []Exception
	// Now is the date exceptions are checked against (zero: today).
	Now time.Time
	// NoSnippets drops the matched text from evidence.
	NoSnippets bool
}

// Profile adjusts the standard for a client: severities, disabled controls,
// the gate threshold. Profiles live outside this repository.
type Profile struct {
	Name     string                    `yaml:"name" json:"name"`
	FailOn   string                    `yaml:"fail_on" json:"fail_on,omitempty"`
	Controls map[string]ProfileControl `yaml:"controls" json:"controls,omitempty"`
}

// ProfileControl changes one control.
type ProfileControl struct {
	Disabled bool   `yaml:"disabled" json:"disabled,omitempty"`
	Severity string `yaml:"severity" json:"severity,omitempty"`
	Reason   string `yaml:"reason" json:"reason,omitempty"`
}

// Exception accepts a failed or partial control until it expires.
type Exception struct {
	Control string `yaml:"control" json:"control"`
	Reason  string `yaml:"reason" json:"reason"`
	Owner   string `yaml:"owner" json:"owner,omitempty"`
	Expires string `yaml:"expires" json:"expires"` // YYYY-MM-DD
}

// ParseProfile reads a profile file.
func ParseProfile(b []byte) (*Profile, error) {
	p := &Profile{}
	if err := yaml.UnmarshalWithOptions(b, p, yaml.DisallowUnknownField()); err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	if p.FailOn != "" && severityRank[p.FailOn] == 0 {
		return nil, fmt.Errorf("profile: fail_on must be low, medium, high or critical")
	}
	for id, c := range p.Controls {
		if c.Severity != "" && Weights[c.Severity] == 0 {
			return nil, fmt.Errorf("profile: %s: unknown severity %q", id, c.Severity)
		}
	}
	return p, nil
}

// ParseExceptions reads an exceptions file: `exceptions:` with control,
// reason, owner and expires (YYYY-MM-DD) per entry.
func ParseExceptions(b []byte) ([]Exception, error) {
	var f struct {
		Exceptions []Exception `yaml:"exceptions"`
	}
	if err := yaml.UnmarshalWithOptions(b, &f, yaml.DisallowUnknownField()); err != nil {
		return nil, fmt.Errorf("exceptions: %w", err)
	}
	for i, e := range f.Exceptions {
		if e.Control == "" || strings.TrimSpace(e.Reason) == "" {
			return nil, fmt.Errorf("exceptions: entry %d needs control and reason", i+1)
		}
		if _, err := time.Parse("2006-01-02", e.Expires); err != nil {
			return nil, fmt.Errorf("exceptions: %s: expires must be a date (YYYY-MM-DD)", e.Control)
		}
	}
	return f.Exceptions, nil
}

// Report is the result of an assessment. Its JSON form is the contract
// Modernize, the UI and clients' own tooling read.
type Report struct {
	Schema     string        `json:"schema"`
	Repo       string        `json:"repo"`
	Platforms  []PlatformRef `json:"platforms"`
	Profile    string        `json:"profile"`
	Files      []string      `json:"files"`
	Unresolved []Ref         `json:"unresolved"`
	Opaque     []Ref         `json:"opaque"`
	Score      int           `json:"score"`    // 0-100 over scored controls
	Coverage   int           `json:"coverage"` // % of applicable controls not unknown
	Level      int           `json:"level"`    // 0 below Baseline, 1-3
	LevelTitle string        `json:"level_title"`
	// Blocked lists what stops the next level: control ids.
	Blocked    []string        `json:"blocked,omitempty"`
	Confirm    []string        `json:"confirm,omitempty"` // settings to confirm by hand, as control ids
	Categories []CategoryScore `json:"categories"`
	Findings   []*Finding      `json:"findings"`
	// Recommendation for Modernize: "patch" (fix the team's pipeline in
	// place), "adopt" (generate the golden path with Suggested), or empty
	// when there is nothing to do.
	Recommendation    string `json:"recommendation,omitempty"`
	RecommendationWhy string `json:"recommendation_why,omitempty"`
	// Suggested is a gpstudio.yaml proposal for Generate, filled in by the
	// engine (engine.SuggestSettings) from the observed pipeline.
	Suggested map[string]any `json:"suggested_settings,omitempty"`
	// Observed is the model the report was made from (not serialised).
	Observed *Observed `json:"-"`
}

// PlatformRef is a platform found in the repository.
type PlatformRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Files int    `json:"files"`
}

// CategoryScore summarises one category.
type CategoryScore struct {
	Category
	Score   int `json:"score"` // -1 when nothing in the category is scored
	Pass    int `json:"pass"`  // pass and equivalent
	Partial int `json:"partial"`
	Fail    int `json:"fail"`
	Unknown int `json:"unknown"`
}

// Finding is one control's result.
type Finding struct {
	*Control
	Result   string     `json:"result"`
	Message  string     `json:"message"`
	Settings bool       `json:"settings,omitempty"` // unknown because it lives in the CI settings
	Evidence []Evidence `json:"evidence,omitempty"`
	// Exception is set when the result was accepted (or the exception expired).
	Exception *Exception `json:"exception,omitempty"`
	Expired   bool       `json:"exception_expired,omitempty"`
	// Severity after the profile; Control.Severity is the standard's.
	Severity string `json:"effective_severity"`
}

// LevelTitles name the golden path levels.
var LevelTitles = []string{"Below baseline", "Baseline", "Hardened", "Golden path"}

// Assess reads the repository at dir and evaluates every control.
func Assess(dir string, cat *Catalogue, ts *ToolSet, opt Options) (*Report, error) {
	repo, err := OpenRepository(dir)
	if err != nil {
		return nil, err
	}
	o, err := Observe(repo, ts, opt.Platform)
	if err != nil {
		return nil, err
	}
	failOn := "high"
	profile := "standard"
	if opt.Profile != nil {
		if opt.Profile.FailOn != "" {
			failOn = opt.Profile.FailOn
		}
		if opt.Profile.Name != "" {
			profile = opt.Profile.Name
		} else {
			profile = "custom"
		}
	}
	r := &Report{Schema: ReportSchema, Repo: dir, Profile: profile, Files: o.Files,
		Unresolved: nonNil(o.Unresolved), Opaque: nonNil(o.Opaque), Findings: []*Finding{}}
	for _, id := range o.Platforms {
		n := 0
		for _, p := range o.Pipelines {
			if p.Platform == id {
				n++
			}
		}
		title := id
		for _, rd := range Readers() {
			if rd.Platform() == id {
				title = rd.Title()
			}
		}
		r.Platforms = append(r.Platforms, PlatformRef{ID: id, Title: title, Files: n})
	}
	if len(o.Pipelines) == 0 {
		return nil, errNoPipelines(repo, opt.Platform)
	}
	a := newAnalysis(o, failOn)
	now := opt.Now
	if now.IsZero() {
		now = time.Now()
	}
	for _, ctl := range cat.Controls {
		pc := ProfileControl{}
		if opt.Profile != nil {
			pc = opt.Profile.Controls[ctl.ID]
		}
		if pc.Disabled {
			continue
		}
		out := checks[ctl.ID](a)
		f := &Finding{Control: ctl, Result: out.result, Message: out.message, Evidence: out.evidence,
			Settings: out.settings || (out.result == Unknown && ctl.Evidence == "settings"), Severity: ctl.Severity}
		if pc.Severity != "" {
			f.Severity = pc.Severity
		}
		if opt.NoSnippets {
			for i := range f.Evidence {
				f.Evidence[i].Text = ""
			}
		}
		if f.Result == Fail || f.Result == Partial {
			for i := range opt.Exceptions {
				e := opt.Exceptions[i]
				if e.Control != ctl.ID {
					continue
				}
				exp, _ := time.Parse("2006-01-02", e.Expires)
				f.Exception = &e
				if now.After(exp.Add(24 * time.Hour)) {
					f.Expired = true
				} else {
					f.Result = Accepted
				}
			}
		}
		r.Findings = append(r.Findings, f)
	}
	r.score(cat)
	r.Observed = o
	r.recommend()
	return r, nil
}

// recommend chooses between patching the team's pipeline and adopting the
// golden path: structural gaps (no promotion, no per-environment identities)
// or a low score are cheaper to fix by generating the pipeline.
func (r *Report) recommend() {
	var gaps, structural []string
	for _, f := range r.Findings {
		if f.Result != Fail && f.Result != Partial {
			continue
		}
		gaps = append(gaps, f.ID)
		if f.Fix.Kind == "adopt-module" {
			structural = append(structural, f.ID)
		}
	}
	switch {
	case len(gaps) == 0:
		r.Recommendation, r.RecommendationWhy = "", ""
	case len(structural) > 0 || r.Score < 50:
		r.Recommendation = "adopt"
		r.RecommendationWhy = fmt.Sprintf("%d gaps, score %d", len(gaps), r.Score)
		if len(structural) > 0 {
			r.RecommendationWhy += "; structural gaps (" + strings.Join(structural, ", ") + ") need a GP Studio module"
		}
		r.RecommendationWhy += ": generate the golden path with the suggested settings and compare it with the current pipeline."
	default:
		r.Recommendation = "patch"
		r.RecommendationWhy = fmt.Sprintf("%d gaps, each fixable in the existing pipeline: patch it in place (Modernize).", len(gaps))
	}
}

func nonNil(r []Ref) []Ref {
	if r == nil {
		return []Ref{}
	}
	return r
}

func errNoPipelines(repo *Repository, platform string) error {
	var names []string
	for _, rd := range Readers() {
		names = append(names, rd.Title())
	}
	if platform != "" && platform != "auto" {
		return fmt.Errorf("no %s pipeline files found in %s", platform, repo.Root())
	}
	return fmt.Errorf("no pipeline files found in %s (Assess reads: %s)", repo.Root(), strings.Join(names, ", "))
}

// Observe runs the readers and the tool recognition and gathers the
// repository facts.
func Observe(repo *Repository, ts *ToolSet, platform string) (*Observed, error) {
	o := &Observed{}
	matched := false
	for _, rd := range Readers() {
		if platform != "" && platform != "auto" && platform != rd.Platform() {
			continue
		}
		matched = true
		files := rd.Files(repo)
		if len(files) == 0 {
			continue
		}
		o.Platforms = append(o.Platforms, rd.Platform())
		if err := rd.Read(repo, files, o); err != nil {
			return nil, fmt.Errorf("%s: %w", rd.Title(), err)
		}
	}
	if !matched {
		var ids []string
		for _, rd := range Readers() {
			ids = append(ids, rd.Platform())
		}
		return nil, fmt.Errorf("unknown platform %q (known: %s)", platform, strings.Join(ids, ", "))
	}
	opaque := map[string]bool{}
	for _, p := range o.Pipelines {
		for _, j := range p.Jobs {
			for _, s := range j.Steps {
				resolveShell(repo, o, s)
				known := ts.Recognise(s)
				u := s.Uses
				if u == "" || known || strings.HasPrefix(u, "./") || strings.HasPrefix(u, "docker://") || ts.Known(u) {
					continue
				}
				if n := actionName(u); !opaque[n] {
					opaque[n] = true
					o.Opaque = append(o.Opaque, Ref{Ref: u, Pos: s.Pos, Why: "action not recognised: it may run a scanner"})
				}
			}
		}
	}
	o.Repo = repoFacts(repo, o)
	sort.Strings(o.Files)
	return o, nil
}

// repoFacts gathers what the controls need from outside the pipeline files.
func repoFacts(repo *Repository, o *Observed) Repo {
	var r Repo
	eco := map[string]bool{}
	if len(o.Pipelines) > 0 {
		for _, p := range o.Pipelines {
			if p.Platform == "github-actions" {
				eco["github-actions"] = true
			}
		}
	}
	for _, f := range repo.Files() {
		base := path.Base(f)
		switch {
		case base == "Dockerfile" || strings.HasPrefix(base, "Dockerfile.") || strings.HasSuffix(base, ".Dockerfile") || base == "Containerfile":
			if b, err := repo.ReadFile(f); err == nil {
				r.Dockerfiles = append(r.Dockerfiles, parseDockerfile(f, b))
				eco["docker"] = true
			}
		case base == "pom.xml":
			eco["maven"] = true
		case base == "build.gradle" || base == "build.gradle.kts":
			eco["gradle"] = true
		case base == "package.json":
			eco["npm"] = true
		case base == "go.mod":
			eco["gomod"] = true
		case base == "requirements.txt" || base == "pyproject.toml" || base == "Pipfile":
			eco["pip"] = true
		case base == "Gemfile":
			eco["bundler"] = true
		case base == "composer.json":
			eco["composer"] = true
		case base == "Cargo.toml":
			eco["cargo"] = true
		case strings.HasSuffix(base, ".csproj"):
			eco["nuget"] = true
		case strings.HasSuffix(base, ".tf"):
			r.IaC = append(r.IaC, "terraform")
		case base == "Chart.yaml":
			r.IaC = append(r.IaC, "helm")
		case base == "kustomization.yaml" || base == "kustomization.yml":
			r.IaC = append(r.IaC, "kubernetes")
		case f == ".github/dependabot.yml" || f == ".github/dependabot.yaml":
			if b, err := repo.ReadFile(f); err == nil {
				r.Dependabot = parseDependabot(f, b)
			}
		case base == "renovate.json" || base == "renovate.json5" || f == ".github/renovate.json" || base == ".renovaterc" || base == ".renovaterc.json":
			if r.Renovate == "" {
				r.Renovate = f
			}
		case base == ".trivyignore" || base == ".trivyignore.yaml" || base == "trivyignore.yaml" || base == ".gitleaksignore" ||
			base == ".grype.yaml" || base == ".snyk" || base == ".semgrepignore" || base == ".checkov.yaml" || base == ".checkov.yml":
			r.ExceptionFiles = append(r.ExceptionFiles, f)
		case (strings.HasSuffix(base, ".yaml") || strings.HasSuffix(base, ".yml")) && !strings.HasPrefix(f, ".github/"):
			if b, err := repo.ReadFile(f); err == nil {
				s := string(b)
				if strings.Contains(s, "apiVersion:") && strings.Contains(s, "kind:") {
					r.IaC = append(r.IaC, "kubernetes")
					if strings.Contains(s, "kyverno.io") && strings.Contains(s, "verifyImages") {
						r.Kyverno = true
					}
				}
			}
		}
	}
	// Markdown setup documents may carry the Kyverno policy (GP Studio's
	// kubernetes-setup.md does); only an applied policy counts, so they don't.
	r.IaC = dedupe(r.IaC)
	for e := range eco {
		r.Ecosystems = append(r.Ecosystems, e)
	}
	sort.Strings(r.Ecosystems)
	return r
}

func parseDockerfile(p string, b []byte) Dockerfile {
	d := Dockerfile{Path: p}
	stages := map[string]bool{"scratch": true}
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	for i, l := range lines {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		switch strings.ToUpper(f[0]) {
		case "FROM":
			img := ""
			for _, w := range f[1:] {
				if !strings.HasPrefix(w, "--") {
					img = w
					break
				}
			}
			fl := FromLine{Image: img, Line: i + 1, Stage: stages[strings.ToLower(img)]}
			for k := 1; k+1 < len(f); k++ {
				if strings.EqualFold(f[k], "AS") {
					stages[strings.ToLower(f[k+1])] = true
				}
			}
			d.From = append(d.From, fl)
			d.Final = i + 1
			d.User = ""
		case "USER":
			d.User = f[1]
		}
	}
	return d
}

func parseDependabot(p string, b []byte) *Dependabot {
	d := &Dependabot{Path: p}
	n, err := ParseYAML(b)
	if err != nil || n == nil || n.Get("updates") == nil {
		return d
	}
	for _, u := range n.Get("updates").Seq {
		if e := u.Get("package-ecosystem").String(); e != "" {
			d.Ecosystems = append(d.Ecosystems, e)
		}
	}
	return d
}

// score fills score, coverage, level and category summaries.
func (r *Report) score(cat *Catalogue) {
	num, den := 0.0, 0.0
	applicable, known := 0, 0
	byCat := map[string]*CategoryScore{}
	catNum, catDen := map[string]float64{}, map[string]float64{}
	for _, c := range cat.Categories {
		byCat[c.ID] = &CategoryScore{Category: c}
	}
	for _, f := range r.Findings {
		w := float64(Weights[f.Severity])
		cs := byCat[f.Category]
		credit := -1.0
		switch f.Result {
		case Pass, Equivalent:
			credit = 1
			cs.Pass++
		case Partial:
			credit = 0.5
			cs.Partial++
		case Fail:
			credit = 0
			cs.Fail++
		case Unknown:
			cs.Unknown++
		}
		if f.Result != NA {
			applicable++
			if f.Result != Unknown || f.Settings {
				known++
			}
		}
		if credit >= 0 {
			num += w * credit
			den += w
			catNum[f.Category] += w * credit
			catDen[f.Category] += w
		}
	}
	r.Score = pct(num, den)
	r.Coverage = 100
	if applicable > 0 {
		r.Coverage = int(float64(known)*100/float64(applicable) + 0.5)
	}
	for _, c := range cat.Categories {
		cs := byCat[c.ID]
		cs.Score = -1
		if catDen[c.ID] > 0 {
			cs.Score = pct(catNum[c.ID], catDen[c.ID])
		}
		r.Categories = append(r.Categories, *cs)
	}
	// Level: the highest level whose controls (and all lower levels') are all
	// met. A settings control left to confirm does not block it but is listed;
	// any other unknown does.
	r.Level = 0
	for lvl := 1; lvl <= 3; lvl++ {
		var blocked, confirm []string
		for _, f := range r.Findings {
			if f.Level > lvl {
				continue
			}
			switch {
			case f.Result == Pass || f.Result == Equivalent || f.Result == Accepted || f.Result == NA:
			case f.Result == Unknown && f.Settings:
				confirm = append(confirm, f.ID)
			default:
				blocked = append(blocked, f.ID)
			}
		}
		if len(blocked) > 0 {
			r.Blocked = blocked
			break
		}
		r.Level = lvl
		r.Confirm = confirm
	}
	if r.Level == 3 {
		r.Blocked = nil
	}
	r.LevelTitle = LevelTitles[r.Level]
	if r.Level == 0 {
		r.Confirm = nil
		for _, f := range r.Findings {
			if f.Result == Unknown && f.Settings && f.Level == 1 {
				r.Confirm = append(r.Confirm, f.ID)
			}
		}
	}
}

func pct(num, den float64) int {
	if den == 0 {
		return 100
	}
	return int(num*100/den + 0.5)
}

// ReadFileOrNil reads an optional file named by the user (profile,
// exceptions), outside the repository.
func ReadFileOrNil(name string) ([]byte, error) {
	if name == "" {
		return nil, nil
	}
	b, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s does not exist", name)
	}
	return b, err
}
