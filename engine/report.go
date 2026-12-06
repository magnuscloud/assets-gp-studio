package engine

import (
	"bytes"
	"html/template"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// ReportHTML is a self-contained page about a project's pipeline, for the
// people who review it (security, platform, release managers): what it runs,
// its gates, the cloud identities and what each may do, the environments,
// what the team must set up, the pinned tools and the generated files. With
// a, the Assess result of the project folder is summarised at the top. The
// page loads nothing from the network.
func (r *Result) ReportHTML(a *assess.Report) ([]byte, error) {
	p := r.Pipeline
	data := struct {
		R       *Result
		P       *Pipeline
		A       *assess.Report
		Brand   string
		Version string
		Arch    string
		Mermaid string
		Gaps    []*assess.Finding
		Confirm []*assess.Finding
	}{R: r, P: p, A: a, Brand: brand.Name, Version: brand.Version,
		Arch: r.ArchitectureText(), Mermaid: p.ArchitectureMermaid()}
	if a != nil {
		for _, f := range a.Sorted() {
			switch {
			case f.Result == assess.Unknown && f.Settings:
				data.Confirm = append(data.Confirm, f) // set in the CI system, not in files
			case f.Result != assess.Pass && f.Result != assess.Equivalent && f.Result != assess.NA && f.Result != assess.Accepted:
				data.Gaps = append(data.Gaps, f)
			}
		}
	}
	var buf bytes.Buffer
	if err := reportTmpl.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

var reportTmpl = template.Must(template.New("report").Funcs(template.FuncMap{
	"join": strings.Join,
	"mode": func(enforce bool) string {
		if enforce {
			return "enforce"
		}
		return "warn"
	},
}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Brand}} pipeline report: {{.P.Project}}</title>
<style>
:root { --navy: #14213d; --green: #0b6e4f; --gold: #c9a227; --ink: #1d2433; --muted: #5b6475; --line: #dde2ea; --warn: #b54708; --fail: #b42318; }
* { box-sizing: border-box; }
body { margin: 0; font: 15px/1.5 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; color: var(--ink); background: #f6f7f9; }
header { background: var(--navy); color: #fff; padding: 20px 32px; }
header .brand { font-weight: 700; } header .brand b { color: var(--gold); }
header h1 { margin: 6px 0 0; font-size: 22px; font-weight: 600; word-break: break-all; }
header .sub { color: #c8cfdc; font-size: 14px; }
main { max-width: 1100px; margin: 0 auto; padding: 24px 32px 48px; }
.summary { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 12px; margin-bottom: 20px; }
.tile { background: #fff; border: 1px solid var(--line); border-radius: 8px; padding: 14px 16px; }
.tile .k { color: var(--muted); font-size: 13px; } .tile .v { font-size: 20px; font-weight: 700; }
.tile .s { color: var(--muted); font-size: 13px; }
section { background: #fff; border: 1px solid var(--line); border-radius: 8px; padding: 16px 20px; margin-bottom: 16px; }
h2 { font-size: 17px; margin: 0 0 12px; }
h3 { font-size: 15px; margin: 14px 0 6px; }
table { width: 100%; border-collapse: collapse; }
th, td { text-align: left; padding: 7px 8px; border-bottom: 1px solid var(--line); vertical-align: top; }
th { font-size: 13px; color: var(--muted); font-weight: 600; }
ul { margin: 4px 0; padding-left: 20px; }
code, pre { font: 13px/1.45 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
pre { background: #f3f4f7; border-radius: 6px; padding: 10px 12px; overflow-x: auto; white-space: pre; }
.tag { display: inline-block; padding: 1px 8px; border-radius: 10px; font-size: 12px; font-weight: 600; color: #fff; background: var(--green); }
.tag.warn { background: var(--warn); } .tag.fail { background: var(--fail); } .tag.grey { background: var(--muted); }
.warnings li { color: var(--warn); }
.muted { color: var(--muted); }
footer { color: var(--muted); font-size: 13px; }
</style>
</head>
<body>
<header>
  <div class="brand">{{.Brand}} <b>report</b></div>
  <h1>{{.P.Project}}</h1>
  <div class="sub">{{.P.CI.Title}} · {{.P.Language.Title}} · {{.P.Cloud.Title}}{{if .P.CD}} · {{.P.CD.Target.Title}}{{end}} · template set {{.R.TemplateSet}}</div>
</header>
<main>
<div class="summary">
  <div class="tile"><div class="k">Quality gates</div><div class="v">{{len .P.Gates}}</div><div class="s">in pipeline order</div></div>
  <div class="tile"><div class="k">Cloud identities</div><div class="v">{{len .P.Identities}}</div><div class="s">OIDC, no stored keys</div></div>
  <div class="tile"><div class="k">Environments</div><div class="v">{{if .P.CD}}{{len .P.CD.Environments}}{{else}}0{{end}}</div><div class="s">{{if .P.CD}}{{range $i, $e := .P.CD.Environments}}{{if $i}} → {{end}}{{$e.Title}}{{end}}{{else}}no deploy{{end}}</div></div>
{{- if .A}}
  <div class="tile"><div class="k">Assess (project folder)</div><div class="v">Level {{.A.Level}} {{.A.LevelTitle}}</div><div class="s">score {{.A.Score}}/100, coverage {{.A.Coverage}}%</div></div>
{{- end}}
</div>
{{- if .P.Warnings}}
<section>
<h2>Warnings</h2>
<ul class="warnings">{{range .P.Warnings}}<li>{{.}}</li>{{end}}</ul>
</section>
{{- end}}
{{- if .A}}
<section>
<h2>Assess gaps ({{len .Gaps}})</h2>
{{- if not .Gaps}}<p>Every control that applies passes in the project folder.</p>{{end}}
{{- range .Gaps}}
<p><span class="tag {{if eq (print .Result) "fail"}}fail{{else}}warn{{end}}">{{.Result}}</span> <b>{{.ID}}</b> {{.Title}}: {{.Message}}</p>
{{- end}}
{{- if .Confirm}}
<h3>To confirm in the CI system</h3>
{{- range .Confirm}}
<p><span class="tag grey">confirm</span> <b>{{.ID}}</b> {{.Title}}: {{.Message}}</p>
{{- end}}
{{- end}}
</section>
{{- end}}
<section>
<h2>Architecture</h2>
<pre>{{.Arch}}</pre>
<details><summary class="muted">Mermaid source (paste into any Mermaid viewer)</summary><pre>{{.Mermaid}}</pre></details>
</section>
<section>
<h2>Quality gates</h2>
<table>
<tr><th>Stage</th><th>Tool</th><th>Fails on</th><th>Mode</th></tr>
{{- range .P.Gates}}
<tr><td>{{.Stage}}</td><td>{{.Tool}}</td><td>{{.Rule}}</td><td><span class="tag{{if not .Enforce}} warn{{end}}">{{mode .Enforce}}</span></td></tr>
{{- end}}
</table>
</section>
{{- if .P.Identities}}
<section>
<h2>Cloud identities</h2>
<table>
<tr><th>Identity</th><th>Trust</th><th>May</th><th>Used by</th></tr>
{{- range .P.Identities}}
<tr><td><b>{{.Name}}</b><br><span class="muted">{{.Cloud}}</span></td><td>{{.Trust}}{{if .Subject}}<br><code>{{.Subject}}</code>{{end}}</td>
<td><ul>{{range .Permissions}}<li>{{.}}</li>{{end}}</ul></td><td>{{.UsedBy}}</td></tr>
{{- end}}
</table>
</section>
{{- end}}
{{- if .P.CD}}
<section>
<h2>Environments</h2>
<table>
<tr><th>Environment</th><th>Deployed by</th><th>Approval</th><th>Settings</th></tr>
{{- range .P.CD.Environments}}
<tr><td><b>{{.Title}}</b></td><td>{{.Pipeline}}{{if .Identity}} ({{.Identity}}){{end}}</td><td>{{if .Approval}}required{{else}}none{{end}}</td>
<td>{{range .Variables}}<code>{{.Name}}</code> {{.Description}}<br>{{end}}{{range .Secrets}}<code>{{.Name}}</code> (secret) {{.Description}}<br>{{end}}</td></tr>
{{- end}}
</table>
</section>
{{- end}}
{{- if or .P.Variables .P.Secrets}}
<section>
<h2>Pipeline settings to set</h2>
<table>
<tr><th>Name</th><th>What</th></tr>
{{- range .P.Variables}}<tr><td><code>{{.Name}}</code></td><td>{{.Description}}</td></tr>{{end}}
{{- range .P.Secrets}}<tr><td><code>{{.Name}}</code> <span class="tag grey">secret</span></td><td>{{.Description}}</td></tr>{{end}}
</table>
</section>
{{- end}}
<section>
<h2>Artifacts</h2>
<table>
<tr><th>Artifact</th><th>Where</th></tr>
{{- range .P.Artifacts}}<tr><td>{{.Name}}</td><td>{{.Description}}</td></tr>{{end}}
</table>
</section>
{{- if .P.Images}}
<section>
<h2>Pinned images</h2>
<table>
<tr><th>Image</th><th>Use</th><th>Reference</th></tr>
{{- range .P.Images}}<tr><td>{{.Key}}</td><td>{{.Use}}{{if .Mirrored}} (mirrored){{end}}</td><td><code>{{.Ref}}</code></td></tr>{{end}}
</table>
</section>
{{- end}}
<section>
<h2>Generated files</h2>
<ul>{{range .R.Files}}<li><code>{{.Path}}</code></li>{{end}}</ul>
</section>
<footer>{{.Brand}} {{.Version}}, template set {{.R.TemplateSet}}. This page loads nothing from the network.</footer>
</main>
</body>
</html>
`))
