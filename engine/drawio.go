package engine

import (
	"fmt"
	"html"
	"sort"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// ArchitectureDrawio draws the planned pipeline as a draw.io (diagrams.net)
// file, for teams that keep their diagrams in draw.io or Confluence. It uses
// the same layout rules as the UI diagram (web/src/ArchDiagram.tsx): jobs in
// columns by dependency depth inside the runner, the default-branch-only jobs
// grouped, the cloud account in a row below, the mirror under the source.
// Boundaries are draw.io containers, so moving one moves what is inside.
func (p *Pipeline) ArchitectureDrawio() string {
	const (
		nw, nh = 180, 104 // node size
		gx, gy = 100, 18  // gaps between columns and between nodes in a column
		zp, zl = 14, 24   // zone padding and label height
		rowGap = 46       // between the runner and the row below it
		left   = 20       // page margin
	)
	X := func(col int) int { return left + col*(nw+gx) }

	depth := p.jobDepths()
	var cols [][]Job
	for _, j := range p.Jobs {
		d := depth[j.ID]
		for len(cols) <= d {
			cols = append(cols, nil)
		}
		cols[d] = append(cols[d], j)
	}
	tallest := 1
	for _, c := range cols {
		tallest = max(tallest, len(c))
	}
	mainFrom := -1
	for i := range cols {
		all := true
		for _, c := range cols[i:] {
			for _, j := range c {
				all = all && j.PublishOnly
			}
		}
		if all {
			mainFrom = i
			break
		}
	}
	innerH := tallest*nh + (tallest-1)*gy
	if mainFrom >= 0 {
		innerH = max(innerH, nh+2*30)
	}
	top := left + zl + zp
	mid := top + innerH/2
	ecr := p.RegistryLogin == "ecr" || p.Zip
	key := p.SigningKey()

	d := &drawio{}
	// Zones first, so they sit behind everything else.
	runnerX, runnerY := X(1)-zp, left
	runner := d.zone("runner", p.CI.Title+" runner", runnerX, runnerY, X(len(cols))+nw-X(1)+2*zp, zl+zp+innerH+zp, "#f8fafc", "#cfd6df", "#5d6675", false, "")
	var mainZone *zoneRef
	if mainFrom >= 0 {
		x0 := X(mainFrom+1) - 8
		mainZone = d.zone("main_only", p.DefaultBranch+" pushes only", x0, top-6, X(len(cols))+nw+8-x0, innerH+12, "#fffaf0", "#f1c27d", "#8a5300", true, runner.id)
	}
	lowTop := runnerY + zl + zp + innerH + zp + rowGap
	lowY := lowTop + zl + zp

	d.node("source", "<b>Source repository</b><br>"+esc(p.CI.Title)+"<br>"+esc(capFirst(p.Terms.Change))+"s, and pushes to "+esc(p.DefaultBranch), X(0), mid-nh/2, nw, nh, "#f4f5f7", "#c3cad4", "")
	for ci, col := range cols {
		h := len(col)*nh + (len(col)-1)*gy
		for ri, j := range col {
			fill, stroke := "#ffffff", "#c3cad4"
			if j.Identity != "" {
				fill, stroke = "#e9f0ff", "#9db8f2"
			}
			parent := runner
			if j.PublishOnly && mainZone != nil {
				parent = mainZone
			}
			d.node("job_"+j.ID, jobHTML(j), X(ci+1), mid-h/2+ri*(nh+gy), nw, nh, fill, stroke, parent.id, parent.x, parent.y)
		}
	}

	pub := p.publishJob()
	pubCol := len(cols)
	if pub != nil {
		pubCol = depth[pub.ID] + 1
	}
	regCol := len(cols) + 1
	registry := "<b>" + esc(p.Registry) + "</b><br>" + p.registryWhereHTML()
	if p.Zip {
		registry += "<br>Access: OIDC roles, no stored keys"
	} else if ecr {
		registry += "<br>Login: OIDC session"
	} else if p.RegistryLogin == "github-token" {
		registry += "<br>Login: job token (GITHUB_TOKEN)"
	} else if p.RegistryLogin == "gitlab-job-token" {
		registry += "<br>Login: job token (CI_JOB_TOKEN)"
	} else {
		registry += "<br>Login: robot account (CI secret)"
	}

	ids := p.ciIdentities()
	if len(ids) > 0 || ecr {
		lo, hi := 1<<30, -1
		if ecr {
			lo, hi = regCol, regCol
		}
		type placed struct {
			id                 string
			col                int
			html, fill, stroke string
		}
		var items []placed
		taken := map[int]bool{}
		if ecr {
			taken[regCol] = true
		}
		for _, id := range ids {
			// Under the first job that assumes it, or the next free column.
			col := pubCol
			for _, j := range p.Jobs {
				if j.Identity == id.Name {
					col = depth[j.ID] + 1
					break
				}
			}
			col = max(1, col)
			for taken[col] {
				col++
			}
			taken[col] = true
			items = append(items, placed{"role_" + id.Name, col, "<b>" + esc(id.Cloud+": "+id.Name) + "</b><br>" + esc(id.Trust) + "<br>" + fmt.Sprintf("%d permission%s, no stored keys", len(id.Permissions), plural(len(id.Permissions))), "#ffffff", "#9db8f2"})
			lo, hi = min(lo, col), max(hi, col)
		}
		if key != "" && len(ids) > 0 {
			col := max(1, lo-1)
			for taken[col] {
				col--
			}
			items = append(items, placed{"signing_key", col, "<b>Signing key</b><br>" + esc(key) + "<br>The private key never leaves KMS", "#ffffff", "#9db8f2"})
			lo = min(lo, col)
		}
		cloud := d.zone("cloud", p.Cloud.Title+" account", X(lo)-zp, lowTop, X(hi)+nw-X(lo)+2*zp, zl+zp+nh+zp, "#f3f7ff", "#9db8f2", "#1d4ed8", false, "")
		for _, it := range items {
			d.node(it.id, it.html, X(it.col), lowY, nw, nh, it.fill, it.stroke, cloud.id, cloud.x, cloud.y)
		}
		if ecr {
			d.node("registry", registry, X(regCol), lowY, nw, nh, "#f0f7f3", "#a6d5bc", cloud.id, cloud.x, cloud.y)
		}
	}
	cdBox, cdFill, cdStroke := cdHTML, "#fbfbfc", "#b6bdc8;dashed=1"
	if p.CD != nil {
		lines := p.cdSummary()
		for i := range lines {
			lines[i] = esc(lines[i])
		}
		lines[0] = "<b>" + lines[0] + "</b>"
		cdBox, cdFill, cdStroke = strings.Join(lines, "<br>"), "#e9f0ff", "#9db8f2"
	}
	if ecr {
		d.node("cd", cdBox, X(regCol), mid-nh/2, nw, nh, cdFill, cdStroke, "")
	} else {
		d.node("registry", registry, X(regCol), mid-nh/2, nw, nh, "#f0f7f3", "#a6d5bc", "")
		d.node("cd", cdBox, X(regCol), lowY, nw, nh, cdFill, cdStroke, "")
	}
	if len(p.Mirrors) > 0 {
		n := len(p.Mirrors)
		d.node("mirror", "<b>Image mirror</b><br>"+esc(strings.Join(p.mirrorHosts(), ", "))+fmt.Sprintf("<br>%d public registr%s pulled through, digests unchanged", n, map[bool]string{true: "y", false: "ies"}[n == 1]), X(0), lowY, nw, nh, "#f7f3fd", "#c9b6ef", "")
	}

	// Edges: solid for job order and hand-over, dashed blue for credentials and trust.
	for _, j := range p.Jobs {
		if len(j.Needs) == 0 {
			d.edge("source", "job_"+j.ID, "r", "l", "", false)
		}
	}
	for _, j := range p.Jobs {
		for _, n := range j.Needs {
			d.edge("job_"+n, "job_"+j.ID, "r", "l", "", false)
		}
	}
	pushLabel, promoteLabel, releaseLabel := p.flowLabels()
	if pub != nil {
		d.edge("job_"+pub.ID, "registry", "r", "l", pushLabel, false)
	}
	if p.CD != nil {
		d.edge("job_promote", "registry", "r", "l", promoteLabel, false)
	}
	for _, id := range ids {
		for _, j := range p.Jobs {
			if j.Identity == id.Name {
				d.edge("job_"+j.ID, "role_"+id.Name, "b", "t", p.oidcLabel(id), true)
			}
		}
	}
	if key != "" && len(ids) > 0 {
		d.edge("role_"+ids[0].Name, "signing_key", "l", "r", "kms:Sign", true)
	}
	if len(p.Mirrors) > 0 {
		for i, j := range p.mirrorJobs() {
			label := ""
			if i == 0 {
				label = "pull only"
			}
			d.edge("mirror", "job_"+j.ID, "t", "b", label, true)
		}
	}
	cdLabel, cdDashed := "with a deploy target", true
	if p.CD != nil {
		cdLabel, cdDashed = releaseLabel, false
	}
	if ecr {
		d.edge("registry", "cd", "t", "b", cdLabel, cdDashed)
	} else {
		d.edge("registry", "cd", "b", "t", cdLabel, cdDashed)
	}

	note := esc(brand.Name) + " needs no cloud access. This diagram shows what the pipeline uses when it runs."
	if jobs := p.CloudJobs(); len(jobs) > 0 {
		note += " Blue boxes use " + esc(p.Cloud.Title) + " at run time, through OIDC with no stored keys, only on pushes to " + esc(p.DefaultBranch) + "."
	}
	note += " Solid arrows: job order and hand-over. Dashed arrows: credentials and trust."
	d.text("note", note, left, d.bottom+24, X(regCol)+nw-left, 40)

	return d.file(p.Project)
}

const cdHTML = "<b>CD</b><br>None: no deploy target chosen.<br>With one, CD verifies the signature by digest, then deploys."

// jobDepths gives each job its dependency depth, so diagrams read left to right.
func (p *Pipeline) jobDepths() map[string]int {
	depth := map[string]int{}
	byID := map[string]Job{}
	for _, j := range p.Jobs {
		byID[j.ID] = j
	}
	var dep func(j Job) int
	dep = func(j Job) int {
		if v, ok := depth[j.ID]; ok {
			return v
		}
		depth[j.ID] = 0 // guards against cycles
		v := 0
		for _, n := range j.Needs {
			if nj, ok := byID[n]; ok {
				v = max(v, dep(nj)+1)
			}
		}
		depth[j.ID] = v
		return v
	}
	for _, j := range p.Jobs {
		dep(j)
	}
	return depth
}

func jobHTML(j Job) string {
	s := "<b>" + esc(j.Name) + "</b>"
	if t := j.Tools(); len(t) > 0 {
		s += "<br><font face=\"monospace\" style=\"font-size:10px\">" + esc(strings.Join(t, " · ")) + "</font>"
	} else {
		s += "<br>" + esc(j.Purpose)
	}
	fail, warn := 0, 0
	for _, st := range j.Steps {
		if st.Gate != nil {
			if st.Gate.Enforce {
				fail++
			} else {
				warn++
			}
		}
	}
	if fail > 0 {
		s += fmt.Sprintf("<br><font color=\"#b42318\"><b>%d FAIL gate%s</b></font>", fail, plural(fail))
	}
	if warn > 0 {
		s += fmt.Sprintf(" <font color=\"#8a5300\"><b>%d WARN</b></font>", warn)
	}
	var write []string
	for _, perm := range j.Permissions {
		if strings.HasSuffix(perm, ":write") {
			write = append(write, perm)
		}
	}
	sort.Strings(write)
	if len(write) > 0 {
		s += "<br><font color=\"#1d4ed8\">" + esc(strings.Join(write, ", ")) + "</font>"
	}
	return s
}

func (p *Pipeline) registryWhereHTML() string {
	if p.Zip {
		lines := p.zipWhere()
		for i := range lines {
			lines[i] = esc(lines[i])
		}
		return strings.Join(lines, "<br>")
	}
	host := p.RegistryHost
	if host == "" && p.RegistryHostVar != "" {
		host = "host in " + p.RegistryHostVar
	}
	if host == "" {
		host = "account registry"
	}
	s := esc(host)
	repo := p.Repository
	if repo == "" && p.RepositoryVar != "" {
		repo = "repository in " + p.RepositoryVar
	}
	if repo != "" {
		s += "<br>" + esc(repo)
	}
	return s
}

// esc escapes text placed inside a cell's HTML label.
func esc(s string) string { return html.EscapeString(s) }

type zoneRef struct {
	id   string
	x, y int
}

// drawio collects mxGraph cells. Children of a container use coordinates
// relative to it, as draw.io expects.
type drawio struct {
	cells  []string
	zones  []*zoneRef // absolute positions, for placing children
	edges  int
	bottom int
}

func (d *drawio) add(cell string) { d.cells = append(d.cells, cell) }

func (d *drawio) track(y, h int) { d.bottom = max(d.bottom, y+h) }

// zone adds a container. With parent set, x and y are relative to it.
func (d *drawio) zone(id, label string, x, y, w, h int, fill, stroke, font string, dashed bool, parent string) *zoneRef {
	style := "rounded=1;arcSize=3;whiteSpace=wrap;html=1;container=1;collapsible=0;verticalAlign=top;align=left;spacingLeft=10;spacingTop=2;fontStyle=1;fontSize=11;" +
		"fillColor=" + fill + ";strokeColor=" + stroke + ";fontColor=" + font + ";"
	if dashed {
		style += "dashed=1;"
	}
	relX, relY, par := x, y, "1"
	if parent != "" {
		par = parent
		relX, relY = x-d.zoneAt(parent).x, y-d.zoneAt(parent).y
	}
	d.add(fmt.Sprintf(`<mxCell id="%s" value="%s" style="%s" vertex="1" parent="%s"><mxGeometry x="%d" y="%d" width="%d" height="%d" as="geometry"/></mxCell>`,
		id, attr(strings.ToUpper(label)), style, par, relX, relY, w, h))
	z := &zoneRef{id: id, x: x, y: y}
	d.zones = append(d.zones, z)
	if parent == "" {
		d.track(y, h)
	}
	return z
}

func (d *drawio) zoneAt(id string) *zoneRef {
	for _, z := range d.zones {
		if z.id == id {
			return z
		}
	}
	return &zoneRef{}
}

// node adds a box at absolute x, y; with a parent zone, it is stored relative
// to the zone's absolute position (px, py).
func (d *drawio) node(id, label string, x, y, w, h int, fill, stroke, parent string, pxy ...int) {
	par := "1"
	if parent != "" {
		par = parent
		x, y = x-pxy[0], y-pxy[1]
	} else {
		d.track(y, h)
	}
	style := "rounded=1;arcSize=6;whiteSpace=wrap;html=1;align=left;verticalAlign=top;spacingLeft=8;spacingTop=4;fontSize=11;fontColor=#1d2430;" +
		"fillColor=" + fill + ";strokeColor=" + stroke + ";"
	d.add(fmt.Sprintf(`<mxCell id="%s" value="%s" style="%s" vertex="1" parent="%s"><mxGeometry x="%d" y="%d" width="%d" height="%d" as="geometry"/></mxCell>`,
		mmdID(id), attr(label), style, par, x, y, w, h))
}

func (d *drawio) text(id, label string, x, y, w, h int) {
	d.add(fmt.Sprintf(`<mxCell id="%s" value="%s" style="text;html=1;whiteSpace=wrap;align=left;verticalAlign=top;fontSize=11;fontColor=#5d6675;" vertex="1" parent="1"><mxGeometry x="%d" y="%d" width="%d" height="%d" as="geometry"/></mxCell>`,
		id, attr(label), x, y, w, h))
}

var sidePoint = map[string]string{"l": "0;%sY=0.5", "r": "1;%sY=0.5", "t": "0.5;%sY=0", "b": "0.5;%sY=1"}

func (d *drawio) edge(from, to, fromSide, toSide, label string, dashed bool) {
	style := "edgeStyle=orthogonalEdgeStyle;rounded=1;curved=1;html=1;endArrow=block;endFill=1;fontSize=10;labelBackgroundColor=#ffffff;" +
		"exitX=" + fmt.Sprintf(sidePoint[fromSide], "exit") + ";entryX=" + fmt.Sprintf(sidePoint[toSide], "entry") + ";"
	if dashed {
		style += "dashed=1;strokeColor=#6f8fd8;"
	} else {
		style += "strokeColor=#8b95a5;"
	}
	d.edges++
	d.add(fmt.Sprintf(`<mxCell id="e%d" value="%s" style="%s" edge="1" parent="1" source="%s" target="%s"><mxGeometry relative="1" as="geometry"/></mxCell>`,
		d.edges, attr(label), style, mmdID(from), mmdID(to)))
}

func (d *drawio) file(project string) string {
	var b strings.Builder
	b.WriteString(`<mxfile host="` + attr(brand.Name) + `" type="device">` + "\n")
	b.WriteString(`  <diagram id="architecture" name="` + attr(project+" architecture") + `">` + "\n")
	b.WriteString(`    <mxGraphModel grid="1" gridSize="10" guides="1" tooltips="1" connect="1" arrows="1" fold="1" page="0" pageScale="1" math="0" shadow="0">` + "\n")
	b.WriteString("      <root>\n        <mxCell id=\"0\"/>\n        <mxCell id=\"1\" parent=\"0\"/>\n")
	for _, c := range d.cells {
		b.WriteString("        " + c + "\n")
	}
	b.WriteString("      </root>\n    </mxGraphModel>\n  </diagram>\n</mxfile>\n")
	return b.String()
}

// attr escapes a value for an XML attribute.
func attr(s string) string {
	return strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;", "\n", "&#10;").Replace(s)
}
