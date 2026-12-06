package engine

import (
	"fmt"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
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
	w("     runs on: %ss and pushes to %s; publishes only from %s", p.Terms.Change, p.DefaultBranch, p.DefaultBranch)
	w("")
	jobs := func(list []Job) {
		for i, j := range list {
			cond := ""
			if j.PublishOnly {
				cond = "  [" + p.DefaultBranch + " only]"
			}
			if j.Environment != "" {
				cond += "  [environment " + j.Environment
				for _, e := range p.CD.Environments {
					if e.Name == j.Environment && e.Approval {
						cond += ", approval"
					}
				}
				cond += "]"
			}
			after := ""
			if len(j.Needs) > 0 {
				after = "  (after " + strings.Join(j.Needs, ", ") + ")"
			}
			w(" %d %s%s%s", i+1, j.Name, after, cond)
			perms := strings.Join(j.Permissions, ", ")
			if p.Terms.JobToken != "" {
				// No per-job token scopes: only the cloud ID token is the job's own.
				perms = p.Terms.JobToken
				if j.Identity != "" {
					perms += ", ID token"
				}
			}
			if perms == "" {
				perms = "none"
			}
			w("   permissions: %s%s", perms, identityNote(j))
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
			if i < len(list)-1 {
				w("   │")
			}
		}
	}
	jobs(p.Jobs)
	w("")
	if p.CD != nil {
		w("CD   %s CD, %s", brand.Name, strings.ReplaceAll(p.Terms.CDRun, "{{branch}}", p.DefaultBranch))
		what := "the released digest"
		if p.Zip {
			what = "the released package"
		}
		w("     deploys %s to %s; never builds", what, strings.Join(cdEnvTitles(p.CD), ", then "))
		if p.CD.IsGitOps() {
			w("     GitOps: commits rendered manifests to %s<env>; %s applies them. No cluster credentials in CI or CD.", p.CD.BranchPrefix, p.CD.GitOpsTitle)
		}
		w("")
		jobs(p.CD.Jobs)
		w("")
	}
	w("Output")
	for _, a := range p.Artifacts {
		w("   %-16s %s", a.Name, a.Description)
	}
	w("")
	if len(p.Mirrors) > 0 {
		w("Image mirrors (digests unchanged)")
		for _, m := range p.Mirrors {
			w("   %-16s -> %s", m.From, m.To)
		}
		w("")
	}
	w("Identities")
	if len(p.Identities) == 0 {
		w("   none: no cloud access from CI")
	}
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
	if len(p.Secrets) > 0 {
		w("")
		w("CI secrets to create (values never pass through %s)", brand.Name)
		for _, v := range p.Secrets {
			w("   %s", v.Name)
		}
	}
	if p.CD != nil {
		w("")
		w("Deploy environments (variables are set on each, not in the repository)")
		for _, e := range p.CD.Environments {
			how := "no approval"
			if e.Approval {
				how = p.Terms.Approval
			}
			names := make([]string, len(e.Variables))
			for i, v := range e.Variables {
				names[i] = v.Name
			}
			role := "no cloud role"
			if e.Identity != "" {
				role = "role " + e.Identity
			}
			line := fmt.Sprintf("   %-5s %s, %s, %s", e.Name, e.Pipeline, how, role)
			if e.Branch != "" {
				line += ", branch " + e.Branch
			}
			w("%s", line)
			if len(names) > 0 {
				w("         %s", strings.Join(names, ", "))
			}
		}
	} else {
		w("")
		w("CD   none: no deploy target chosen. With one, CD verifies the signature by digest, then deploys.")
	}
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

func cdEnvTitles(cd *CD) []string {
	var out []string
	for _, e := range cd.Environments {
		if e.Pipeline == "CD" {
			out = append(out, e.Title)
		}
	}
	return out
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
