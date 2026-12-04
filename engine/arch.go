package engine

import (
	"fmt"
	"strings"

	"github.com/magnuscloud/secureflow/internal/brand"
)

// ArchitectureText draws the planned pipeline for a terminal. It is built
// from the same model as the generated files, so it always matches them.
func (r *Result) ArchitectureText() string {
	p := r.Pipeline
	var b strings.Builder
	rule := strings.Repeat("─", 76)
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }

	w("%s architecture: %s%s", brand.Name, p.Project, pad(76-len(brand.Name)-len(p.Project)-16, "template set "+r.TemplateSet))
	w("%s", rule)
	w("CI   %s · %s · %s", p.CI.Title, p.Language.Title, p.Runtime.Name+" "+p.Runtime.Version)
	w("     runs on: pull requests and pushes to %s; publishes only from %s", p.DefaultBranch, p.DefaultBranch)
	w("")
	for i, j := range p.Jobs {
		cond := ""
		if j.PublishOnly {
			cond = "  [" + p.DefaultBranch + " only]"
		}
		after := ""
		if len(j.Needs) > 0 {
			after = "  (after " + strings.Join(j.Needs, ", ") + ")"
		}
		w(" %d %s%s%s", i+1, j.Name, after, cond)
		w("   permissions: %s%s", strings.Join(j.Permissions, ", "), identityNote(j))
		for _, s := range j.Steps {
			if s.Kind == StepCheckout || s.Kind == StepUpload || s.Kind == StepDownload {
				continue
			}
			tool := ""
			if s.Tool != "" {
				tool = s.Tool + " " + s.ToolVersion
			}
			gate := ""
			if s.Gate != nil {
				gate = "gate: " + s.Gate.Rule + " = " + map[bool]string{true: "FAIL", false: "WARN"}[s.Gate.Enforce]
			}
			w("%s", strings.TrimRight(fmt.Sprintf("   • %-37s %-17s %s", trim(s.Name, 37), tool, gate), " "))
		}
		if i < len(p.Jobs)-1 {
			w("   │")
		}
	}
	w("")
	w("Output")
	for _, a := range p.Artifacts {
		w("   %-16s %s", a.Name, a.Description)
	}
	w("")
	w("Identities")
	for _, id := range p.Identities {
		w("   %s (%s), used by: %s", id.Name, id.Cloud, id.UsedBy)
		w("     trust: %s", id.Trust)
		w("     can:   %s", strings.Join(id.Permissions, "; "))
	}
	if len(p.Variables) > 0 {
		w("")
		w("CI variables to set (not secrets)")
		for _, v := range p.Variables {
			w("   %s", v.Name)
		}
	}
	w("")
	w("CD   not generated yet (milestone B): deploys will verify the signature by digest.")
	if len(p.Warnings) > 0 {
		w("")
		for _, x := range p.Warnings {
			w("! %s", x)
		}
	}
	w("%s", rule)
	seeds := 0
	for _, f := range r.Files {
		if f.Seed {
			seeds++
		}
	}
	w("Files: %d generated, %d user-owned (created once, never overwritten)", len(r.Files)-seeds, seeds)
	return b.String()
}

func identityNote(j Job) string {
	if j.Identity == "" {
		return ", no cloud access"
	}
	return ", assumes " + j.Identity
}

func pad(n int, s string) string {
	if n < 1 {
		n = 1
	}
	return strings.Repeat(" ", n) + s
}

func trim(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
