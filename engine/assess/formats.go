package assess

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"sort"
	"strings"
)

// Formats are the report formats Write supports.
var Formats = []string{"text", "json", "md", "html", "sarif"}

// Write renders the report in format. brand is the product name; all
// lists passing and n/a controls too (text and md).
func (r *Report) Write(w io.Writer, format, brand, version string, all bool) error {
	switch format {
	case "text", "":
		r.WriteText(w, brand, all)
		return nil
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	case "md", "markdown":
		r.WriteMarkdown(w, brand, all)
		return nil
	case "html":
		return r.WriteHTML(w, brand)
	case "sarif":
		return r.WriteSARIF(w, brand, version)
	}
	return fmt.Errorf("unknown format %q (want %s)", format, strings.Join(Formats, ", "))
}

// gaps lists findings that need attention: fail, partial, unknown (not
// settings), accepted, in reading order.
func (r *Report) gaps(all bool) []*Finding {
	var out []*Finding
	for _, f := range r.Sorted() {
		if all || (f.Result != Pass && f.Result != Equivalent && f.Result != NA && !(f.Result == Unknown && f.Settings)) {
			out = append(out, f)
		}
	}
	return out
}

func (r *Report) confirmFindings() []*Finding {
	var out []*Finding
	for _, f := range r.Sorted() {
		if f.Result == Unknown && f.Settings {
			out = append(out, f)
		}
	}
	return out
}

func mdEscape(s string) string {
	return strings.NewReplacer("|", "\\|", "\n", " ").Replace(s)
}

func resultLabel(f *Finding) string {
	if f.Result == Unknown && f.Settings {
		return "confirm"
	}
	return f.Result
}

// WriteMarkdown writes the report as Markdown, for a pull request, a ticket
// or an engagement report. Plain tables only, so it renders everywhere.
func (r *Report) WriteMarkdown(w io.Writer, brand string, all bool) {
	var plats []string
	for _, p := range r.Platforms {
		plats = append(plats, fmt.Sprintf("%s (%d)", p.Title, p.Files))
	}
	fmt.Fprintf(w, "# %s assessment: %s\n\n", brand, mdEscape(r.Repo))
	fmt.Fprintf(w, "**Level %d %s** · Score **%d/100** · Coverage **%d%%** · Platforms: %s · Profile: %s\n\n",
		r.Level, r.LevelTitle, r.Score, r.Coverage, strings.Join(plats, ", "), r.Profile)
	if r.Level < 3 && len(r.Blocked) > 0 {
		fmt.Fprintf(w, "Level %d is blocked by: %s.\n\n", r.Level+1, strings.Join(r.Blocked, ", "))
	}
	if r.Recommendation != "" {
		fmt.Fprintf(w, "Recommended next step: **%s**. %s\n\n", r.Recommendation, r.RecommendationWhy)
	}
	fmt.Fprintln(w, "| Category | Score | Pass | Partial | Fail | Unknown |")
	fmt.Fprintln(w, "|---|---:|---:|---:|---:|---:|")
	for _, c := range r.Categories {
		score := "–"
		if c.Score >= 0 {
			score = fmt.Sprint(c.Score)
		}
		fmt.Fprintf(w, "| %s | %s | %d | %d | %d | %d |\n", c.Title, score, c.Pass, c.Partial, c.Fail, c.Unknown)
	}
	fmt.Fprintln(w)
	gaps := r.gaps(all)
	if all {
		fmt.Fprintln(w, "## Controls")
	} else {
		fmt.Fprintln(w, "## Gaps")
	}
	fmt.Fprintln(w)
	if len(gaps) == 0 {
		fmt.Fprintln(w, "No gaps found.")
		fmt.Fprintln(w)
	} else {
		fmt.Fprintln(w, "| Result | Severity | Control | Finding | Where | Golden path |")
		fmt.Fprintln(w, "|---|---|---|---|---|---|")
		for _, f := range gaps {
			var where []string
			for i, e := range f.Evidence {
				if i == 3 {
					where = append(where, fmt.Sprintf("+%d more", len(f.Evidence)-3))
					break
				}
				if e.Pos.File != "" {
					where = append(where, "`"+posString(e.Pos)+"`")
				}
			}
			fmt.Fprintf(w, "| %s | %s | %s %s | %s | %s | %s |\n", resultLabel(f), f.Severity, f.ID, mdEscape(f.Title),
				mdEscape(f.Message), strings.Join(where, "<br>"), mdEscape(f.Golden))
		}
		fmt.Fprintln(w)
	}
	if c := r.confirmFindings(); len(c) > 0 {
		fmt.Fprintln(w, "## Confirm by hand")
		fmt.Fprintln(w)
		for _, f := range c {
			fmt.Fprintf(w, "- [ ] %s %s: %s\n", f.ID, f.Title, mdEscape(f.Message))
		}
		fmt.Fprintln(w)
	}
	if refs := append(append([]Ref(nil), r.Unresolved...), r.Opaque...); len(refs) > 0 {
		fmt.Fprintln(w, "## Not analysed")
		fmt.Fprintln(w)
		for _, x := range refs {
			fmt.Fprintf(w, "- `%s` (%s): %s\n", x.Ref, posString(x.Pos), mdEscape(x.Why))
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintf(w, "_Read from files only; nothing was run or sent anywhere. This report names files and lines of the repository: share it accordingly._\n")
}

func posString(p Pos) string {
	if p.Line > 0 {
		return fmt.Sprintf("%s:%d", p.File, p.Line)
	}
	return p.File
}

// WriteHTML writes a self-contained page: inline CSS, no scripts, nothing
// loaded from anywhere, so it can be mailed or attached as it is.
func (r *Report) WriteHTML(w io.Writer, brand string) error {
	data := struct {
		R       *Report
		Brand   string
		Gaps    []*Finding
		Passing []*Finding
		Confirm []*Finding
		Refs    []Ref
	}{R: r, Brand: brand, Gaps: r.gaps(false), Confirm: r.confirmFindings(),
		Refs: append(append([]Ref(nil), r.Unresolved...), r.Opaque...)}
	for _, f := range r.Sorted() {
		if f.Result == Pass || f.Result == Equivalent {
			data.Passing = append(data.Passing, f)
		}
	}
	var buf bytes.Buffer
	if err := htmlTmpl.Execute(&buf, data); err != nil {
		return err
	}
	_, err := w.Write(buf.Bytes())
	return err
}

var htmlTmpl = template.Must(template.New("report").Funcs(template.FuncMap{
	"pos":   posString,
	"label": resultLabel,
	"bar": func(score int) int {
		if score < 0 {
			return 0
		}
		return score
	},
	"next": func(l int) int { return l + 1 },
}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Brand}} assessment: {{.R.Repo}}</title>
<style>
:root { --navy: #14213d; --green: #0b6e4f; --gold: #c9a227; --ink: #1d2433; --muted: #5b6475; --line: #dde2ea;
  --fail: #b42318; --partial: #b54708; --unknown: #5b6475; --pass: #0b6e4f; }
* { box-sizing: border-box; }
body { margin: 0; font: 15px/1.5 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; color: var(--ink); background: #f6f7f9; }
header { background: var(--navy); color: #fff; padding: 20px 32px; }
header .brand { font-weight: 700; } header .brand b { color: var(--gold); }
header h1 { margin: 6px 0 0; font-size: 22px; font-weight: 600; word-break: break-all; }
main { max-width: 1100px; margin: 0 auto; padding: 24px 32px 48px; }
.summary { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 12px; margin-bottom: 20px; }
.tile { background: #fff; border: 1px solid var(--line); border-radius: 8px; padding: 14px 16px; }
.tile .k { color: var(--muted); font-size: 13px; } .tile .v { font-size: 26px; font-weight: 700; }
.tile .s { color: var(--muted); font-size: 13px; }
section { background: #fff; border: 1px solid var(--line); border-radius: 8px; padding: 16px 20px; margin-bottom: 16px; }
h2 { font-size: 17px; margin: 0 0 12px; }
table { width: 100%; border-collapse: collapse; }
th, td { text-align: left; padding: 7px 8px; border-bottom: 1px solid var(--line); vertical-align: top; }
th { font-size: 13px; color: var(--muted); font-weight: 600; }
.barw { background: #eef0f4; border-radius: 4px; height: 8px; width: 160px; }
.bar { background: var(--green); border-radius: 4px; height: 8px; }
.tag { display: inline-block; padding: 1px 8px; border-radius: 10px; font-size: 12px; font-weight: 600; color: #fff; }
.tag.fail { background: var(--fail); } .tag.partial { background: var(--partial); } .tag.unknown, .tag.confirm { background: var(--unknown); }
.tag.accepted { background: var(--navy); } .tag.pass, .tag.equivalent { background: var(--pass); }
.sev { font-size: 12px; color: var(--muted); text-transform: uppercase; letter-spacing: .03em; }
.gap { border-top: 1px solid var(--line); padding: 12px 0; }
.gap:first-of-type { border-top: 0; }
.gap h3 { font-size: 15px; margin: 0 0 4px; }
.gap p { margin: 4px 0; }
.why { color: var(--muted); }
code, .ev { font: 13px/1.45 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
.ev { background: #f3f4f7; border-radius: 6px; padding: 6px 10px; margin: 6px 0; white-space: pre-wrap; word-break: break-all; }
.golden { color: var(--green); }
footer { color: var(--muted); font-size: 13px; }
</style>
</head>
<body>
<header>
  <div class="brand">{{.Brand}} <b>assess</b></div>
  <h1>{{.R.Repo}}</h1>
</header>
<main>
<div class="summary">
  <div class="tile"><div class="k">Level</div><div class="v">{{.R.Level}} {{.R.LevelTitle}}</div>
    <div class="s">{{if and (lt .R.Level 3) .R.Blocked}}Level {{next .R.Level}} blocked by {{len .R.Blocked}} control(s){{else}}Highest level reached{{end}}</div></div>
  <div class="tile"><div class="k">Score</div><div class="v">{{.R.Score}}/100</div><div class="s">weighted by severity</div></div>
  <div class="tile"><div class="k">Coverage</div><div class="v">{{.R.Coverage}}%</div><div class="s">controls that could be checked</div></div>
  <div class="tile"><div class="k">Platforms</div><div class="v" style="font-size:16px">{{range $i, $p := .R.Platforms}}{{if $i}}, {{end}}{{$p.Title}} ({{$p.Files}}){{end}}</div>
    <div class="s">profile: {{.R.Profile}}</div></div>
</div>
{{if .R.Recommendation}}<section><h2>Recommended next step: {{.R.Recommendation}}</h2><p>{{.R.RecommendationWhy}}</p></section>{{end}}
<section>
<h2>Categories</h2>
<table>
<tr><th>Category</th><th>Score</th><th></th><th>Pass</th><th>Partial</th><th>Fail</th><th>Unknown</th></tr>
{{range .R.Categories}}<tr><td>{{.Title}}</td><td>{{if ge .Score 0}}{{.Score}}{{else}}–{{end}}</td>
<td><div class="barw"><div class="bar" style="width:{{bar .Score}}%"></div></div></td>
<td>{{.Pass}}</td><td>{{.Partial}}</td><td>{{.Fail}}</td><td>{{.Unknown}}</td></tr>
{{end}}</table>
</section>
<section>
<h2>Gaps ({{len .Gaps}})</h2>
{{if not .Gaps}}<p>No gaps found.</p>{{end}}
{{range .Gaps}}<div class="gap">
  <h3><span class="tag {{label .}}">{{label .}}</span> <span class="sev">{{.Severity}}</span> {{.ID}} {{.Title}}</h3>
  <p>{{.Message}}</p>
  {{range .Evidence}}<div class="ev">{{if .Pos.File}}{{pos .Pos}}{{end}}{{if .Text}}{{if .Pos.File}}  {{end}}{{.Text}}{{end}}</div>{{end}}
  <p class="why">{{.Why}}</p>
  <p class="golden">Golden path: {{.Golden}}</p>
  {{if .Exception}}<p>{{if .Expired}}Exception expired {{.Exception.Expires}}{{else}}Accepted until {{.Exception.Expires}}{{end}}: {{.Exception.Reason}}</p>{{end}}
</div>{{end}}
</section>
{{if .Confirm}}<section>
<h2>Confirm by hand</h2>
<p class="why">These live in the CI system's settings, which this report does not read.</p>
<table>{{range .Confirm}}<tr><td>☐</td><td>{{.ID}} {{.Title}}</td><td>{{.Message}}</td></tr>{{end}}</table>
</section>{{end}}
{{if .Refs}}<section>
<h2>Not analysed</h2>
<table>{{range .Refs}}<tr><td><code>{{.Ref}}</code></td><td><code>{{pos .Pos}}</code></td><td>{{.Why}}</td></tr>{{end}}</table>
</section>{{end}}
{{if .Passing}}<section>
<h2>In place ({{len .Passing}})</h2>
<table>{{range .Passing}}<tr><td><span class="tag {{.Result}}">{{.Result}}</span></td><td>{{.ID}} {{.Title}}</td><td>{{.Message}}</td></tr>{{end}}</table>
</section>{{end}}
<footer>Read from files only; nothing was run or sent anywhere. This report names files and lines of the repository: share it accordingly. Report format {{.R.Schema}}.</footer>
</main>
</body>
</html>
`))

// SARIF 2.1.0, enough for GitHub code scanning and Azure DevOps.
type sarifLog struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool    sarifTool     `json:"tool"`
	Results []sarifResult `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name           string      `json:"name"`
	Version        string      `json:"version,omitempty"`
	InformationURI string      `json:"informationUri,omitempty"`
	Rules          []sarifRule `json:"rules"`
}

type sarifRule struct {
	ID                   string         `json:"id"`
	Name                 string         `json:"name"`
	ShortDescription     sarifText      `json:"shortDescription"`
	FullDescription      sarifText      `json:"fullDescription"`
	Help                 sarifText      `json:"help"`
	DefaultConfiguration sarifConfig    `json:"defaultConfiguration"`
	Properties           map[string]any `json:"properties"`
}

type sarifText struct {
	Text string `json:"text"`
}

type sarifConfig struct {
	Level string `json:"level"`
}

type sarifResult struct {
	RuleID     string          `json:"ruleId"`
	RuleIndex  int             `json:"ruleIndex"`
	Level      string          `json:"level"`
	Message    sarifText       `json:"message"`
	Locations  []sarifLocation `json:"locations"`
	Properties map[string]any  `json:"properties,omitempty"`
}

type sarifLocation struct {
	Physical sarifPhysical `json:"physicalLocation"`
}

type sarifPhysical struct {
	Artifact sarifArtifact `json:"artifactLocation"`
	Region   *sarifRegion  `json:"region,omitempty"`
}

type sarifArtifact struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
}

func sarifLevel(severity string) string {
	switch severity {
	case "critical", "high":
		return "error"
	case "medium":
		return "warning"
	}
	return "note"
}

// WriteSARIF writes fail and partial findings (and file-based unknowns, as
// notes) as SARIF 2.1.0 results, one per evidence location, so a client can
// upload them to GitHub code scanning or Azure DevOps.
func (r *Report) WriteSARIF(w io.Writer, brand, version string) error {
	run := sarifRun{Tool: sarifTool{Driver: sarifDriver{Name: brand + " assess", Version: version}}, Results: []sarifResult{}}
	index := map[string]int{}
	findings := append([]*Finding(nil), r.Findings...)
	sort.SliceStable(findings, func(i, j int) bool { return findings[i].ID < findings[j].ID })
	for _, f := range findings {
		index[f.ID] = len(run.Tool.Driver.Rules)
		run.Tool.Driver.Rules = append(run.Tool.Driver.Rules, sarifRule{
			ID: f.ID, Name: strings.ReplaceAll(f.Title, " ", ""),
			ShortDescription:     sarifText{f.Title},
			FullDescription:      sarifText{f.Why},
			Help:                 sarifText{"Golden path: " + f.Golden + "\nFix: " + f.Fix.Text},
			DefaultConfiguration: sarifConfig{sarifLevel(f.Severity)},
			Properties: map[string]any{"category": f.Category, "severity": f.Severity, "golden-path-level": f.Level,
				"tags": []string{"security", "ci-cd", "gpstudio"}},
		})
	}
	fallback := ""
	if len(r.Files) > 0 {
		fallback = r.Files[0]
	}
	for _, f := range findings {
		level := sarifLevel(f.Severity)
		switch {
		case f.Result == Fail:
		case f.Result == Partial:
			if level == "error" {
				level = "warning"
			}
		case f.Result == Unknown && !f.Settings:
			level = "note"
		default:
			continue
		}
		type placed struct {
			loc  sarifLocation
			text string
		}
		var locs []placed
		for _, e := range f.Evidence {
			if e.Pos.File == "" {
				continue
			}
			loc := sarifLocation{Physical: sarifPhysical{Artifact: sarifArtifact{URI: e.Pos.File}}}
			if e.Pos.Line > 0 {
				loc.Physical.Region = &sarifRegion{StartLine: e.Pos.Line}
			}
			locs = append(locs, placed{loc, e.Text})
		}
		if len(locs) == 0 && fallback != "" {
			locs = append(locs, placed{loc: sarifLocation{Physical: sarifPhysical{Artifact: sarifArtifact{URI: fallback}, Region: &sarifRegion{StartLine: 1}}}})
		}
		// One result per location, so code scanning shows each in place.
		for _, p := range locs {
			msg := f.Title + ": " + f.Message
			if p.text != "" {
				msg += " (" + p.text + ")"
			}
			run.Results = append(run.Results, sarifResult{RuleID: f.ID, RuleIndex: index[f.ID], Level: level,
				Message: sarifText{msg}, Locations: []sarifLocation{p.loc}, Properties: map[string]any{"result": f.Result}})
		}
	}
	log := sarifLog{Schema: "https://json.schemastore.org/sarif-2.1.0.json", Version: "2.1.0", Runs: []sarifRun{run}}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(log)
}
