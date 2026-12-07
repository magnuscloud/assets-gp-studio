package engine

import (
	"fmt"
	"strings"
)

// ArchitectureMermaid draws the planned pipeline as a Mermaid flowchart for
// .gpstudio/architecture.md, which GitHub, GitLab and Azure DevOps render.
// It shows the same boxes and flows as the UI diagram: the CI runner and the
// cloud account as boundaries, the default-branch-only jobs, and the flows
// that matter for security (push by digest, OIDC, signing, mirror pulls).
func (p *Pipeline) ArchitectureMermaid() string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	ecr := p.RegistryLogin == "ecr" || p.Zip
	key := p.SigningKey()
	ids := p.ciIdentities()
	cloudRow := len(ids) > 0 || ecr

	w("flowchart LR")
	w(`  source["Source repository<br/>%ss, and pushes to %s"]`, mmd(p.Terms.Change), mmd(p.DefaultBranch))

	w(`  subgraph runner["%s runner"]`, mmd(p.CI.Title))
	w("    direction LR")
	var mainOnly []Job
	for _, j := range p.Jobs {
		if j.PublishOnly {
			mainOnly = append(mainOnly, j)
			continue
		}
		w("    %s", jobNode(j))
	}
	if len(mainOnly) > 0 {
		w(`    subgraph main_only["%s pushes only"]`, mmd(p.DefaultBranch))
		for _, j := range mainOnly {
			w("      %s", jobNode(j))
		}
		w("    end")
	}
	w("  end")

	registry := fmt.Sprintf(`registry[("%s<br/>%s")]`, mmd(p.Registry), p.registryWhere())
	if cloudRow {
		w(`  subgraph cloud["%s account"]`, mmd(p.Cloud.Title))
		for _, id := range ids {
			w(`    %s["%s: %s<br/>trust: %s<br/>no stored keys"]`, mmdID("role_"+id.Name), mmd(id.Cloud), mmd(id.Name), mmd(id.Trust))
		}
		if key != "" && len(ids) > 0 {
			w(`    signing_key["Signing key<br/>%s<br/>never leaves KMS"]`, mmd(key))
		}
		if ecr {
			w("    %s", registry)
		}
		w("  end")
	}
	if !ecr {
		w("  %s", registry)
	}
	if len(p.Mirrors) > 0 {
		w(`  mirror[("Image mirror<br/>%s")]`, mmd(strings.Join(p.mirrorHosts(), ", ")))
	}
	if p.CD != nil {
		lines := p.cdSummary()
		for i := range lines {
			lines[i] = mmd(lines[i])
		}
		w(`  cd["%s"]`, strings.Join(lines, "<br/>"))
	} else {
		w(`  cd["CD: none<br/>no deploy target chosen"]`)
	}
	w("")

	// Flows: solid for job order and hand-over, dashed for credentials and trust.
	for _, j := range p.Jobs {
		if len(j.Needs) == 0 {
			w("  source --> %s", mmdID("job_"+j.ID))
		}
	}
	for _, j := range p.Jobs {
		for _, n := range j.Needs {
			w("  %s --> %s", mmdID("job_"+n), mmdID("job_"+j.ID))
		}
	}
	pushLabel, promoteLabel, releaseLabel := p.flowLabels()
	if pub := p.publishJob(); pub != nil {
		w(`  %s -- "%s" --> registry`, mmdID("job_"+pub.ID), pushLabel)
	}
	if p.CD != nil {
		w(`  job_promote -- "%s" --> registry`, promoteLabel)
	}
	for _, id := range ids {
		for _, j := range p.Jobs {
			if j.Identity == id.Name {
				w(`  %s -. "%s" .-> %s`, mmdID("job_"+j.ID), mmd(p.oidcLabel(id)), mmdID("role_"+id.Name))
			}
		}
	}
	if key != "" && len(ids) > 0 {
		w(`  %s -. "kms:Sign" .-> signing_key`, mmdID("role_"+ids[0].Name))
	}
	if len(p.Mirrors) > 0 {
		for i, j := range p.mirrorJobs() {
			if i == 0 {
				w(`  mirror -. "pull only" .-> %s`, mmdID("job_"+j.ID))
			} else {
				w("  mirror -.-> %s", mmdID("job_"+j.ID))
			}
		}
	}
	if p.CD != nil {
		w(`  registry -- "%s" --> cd`, releaseLabel)
	} else {
		w(`  registry -. "with a deploy target" .-> cd`)
	}
	w("")

	// Colours match the UI: amber for default-branch-only, blue for cloud use.
	// Text colours are set too, so the light fills stay readable in dark themes.
	w("  classDef default fill:#ffffff,stroke:#c3cad4,color:#1d2430")
	w("  classDef cloudUse fill:#e9f0ff,stroke:#6f8fd8,color:#1d2430")
	w("  classDef store fill:#f0f7f3,stroke:#5fa883,color:#1d2430")
	w("  classDef future fill:#fbfbfc,stroke:#b6bdc8,stroke-dasharray:5 4,color:#5d6675")
	w("  style runner fill:#f8fafc,stroke:#cfd6df,color:#5d6675")
	if len(mainOnly) > 0 {
		w("  style main_only fill:#fffaf0,stroke:#f1c27d,stroke-dasharray:6 4,color:#8a5300")
	}
	if cloudRow {
		w("  style cloud fill:#f3f7ff,stroke:#9db8f2,color:#1d4ed8")
	}
	var cloudNodes []string
	for _, j := range p.Jobs {
		if j.Identity != "" {
			cloudNodes = append(cloudNodes, mmdID("job_"+j.ID))
		}
	}
	for _, id := range ids {
		cloudNodes = append(cloudNodes, mmdID("role_"+id.Name))
	}
	if key != "" && len(ids) > 0 {
		cloudNodes = append(cloudNodes, "signing_key")
	}
	if len(cloudNodes) > 0 {
		w("  class %s cloudUse", strings.Join(cloudNodes, ","))
	}
	stores := "registry"
	if len(p.Mirrors) > 0 {
		stores += ",mirror"
	}
	w("  class %s store", stores)
	if p.CD != nil {
		w("  class cd cloudUse")
	} else {
		w("  class cd future")
	}
	return b.String()
}

// ciIdentities are the identities CI jobs assume. CD's identities are listed
// in the CD box of the diagrams instead.
func (p *Pipeline) ciIdentities() []Identity {
	var out []Identity
	for _, id := range p.Identities {
		for _, j := range p.Jobs {
			if j.Identity == id.Name {
				out = append(out, id)
				break
			}
		}
	}
	return out
}

// oidcLabel describes what an identity's trust policy allows.
func (p *Pipeline) oidcLabel(id Identity) string {
	if id.Environment != "" && p.EnvOIDC {
		return "OIDC, environment " + id.Environment + " only"
	}
	return "OIDC, " + p.DefaultBranch + " only"
}

// cdSummary describes the CD pipeline in a few lines, for the diagrams' CD box.
func (p *Pipeline) cdSummary() []string {
	var envs, roles []string
	for _, e := range p.CD.Environments {
		if e.Pipeline == "CD" {
			envs = append(envs, e.Title)
			roles = append(roles, e.Identity)
		}
	}
	if p.CD.IsGitOps() {
		return []string{
			"CD: " + strings.Join(envs, " → "),
			"verifies the signature, then commits manifests to " + p.CD.BranchPrefix + "<env>",
			p.CD.GitOpsTitle + " deploys; approval per environment; no cluster credentials",
		}
	}
	how := map[bool]string{true: "verifies the signature, then deploys the package", false: "verifies the signature, then deploys by digest"}[p.Zip]
	if p.CD.Target.ID == "ec2-asg" {
		how = "verifies the package and ami.json, then refreshes the group to that AMI"
	}
	if p.CD.Target.ID == "vmss" {
		how = "verifies the package and image.json, then rolls the scale set to that image"
	}
	if p.CD.Target.ID == "mig" {
		how = "verifies the package and image.json, then rolls the instance group to that image"
	}
	return []string{
		"CD: " + strings.Join(envs, " → "),
		how,
		"approval and own role per environment (" + strings.Join(roles, ", ") + ")",
	}
}

// Signs reports whether the pipeline signs the image.
func (p *Pipeline) Signs() bool {
	for _, a := range p.Artifacts {
		if a.Name == "Signature" {
			return true
		}
	}
	return false
}

// SigningKey is the KMS key a CI identity may sign with, or "".
func (p *Pipeline) SigningKey() string {
	for _, id := range p.Identities {
		for _, perm := range id.Permissions {
			if strings.HasPrefix(perm, "kms:") {
				if _, k, ok := strings.Cut(perm, " on "); ok {
					return k
				}
				return "KMS key"
			}
		}
	}
	return ""
}

// CloudJobs names the jobs that use the cloud at run time.
func (p *Pipeline) CloudJobs() []string {
	var out []string
	for _, j := range p.Jobs {
		if j.Identity != "" {
			out = append(out, j.Name)
		}
	}
	return out
}

func (p *Pipeline) publishJob() *Job {
	for i := range p.Jobs {
		if p.Jobs[i].Identity != "" {
			return &p.Jobs[i]
		}
	}
	for i := range p.Jobs {
		if p.Jobs[i].PublishOnly {
			return &p.Jobs[i]
		}
	}
	if len(p.Jobs) == 0 {
		return nil
	}
	return &p.Jobs[len(p.Jobs)-1]
}

// mirrorJobs are the jobs that pull through the mirror: those that log in to
// it, else those that run pinned tool images.
func (p *Pipeline) mirrorJobs() []Job {
	var login, tools []Job
	for _, j := range p.Jobs {
		hasTool := false
		for _, s := range j.Steps {
			if s.ID == "mirror-login" {
				login = append(login, j)
				break
			}
			if s.Tool != "" {
				hasTool = true
			}
		}
		if hasTool {
			tools = append(tools, j)
		}
	}
	if len(login) > 0 {
		return login
	}
	return tools
}

func (p *Pipeline) mirrorHosts() []string {
	var hosts []string
	seen := map[string]bool{}
	for _, m := range p.Mirrors {
		h, _, _ := strings.Cut(m.To, "/")
		if !seen[h] {
			seen[h] = true
			hosts = append(hosts, h)
		}
	}
	return hosts
}

// registryWhere is the escaped host and repository lines of the registry label.
func (p *Pipeline) registryWhere() string {
	if p.Zip {
		lines := p.zipWhere()
		for i := range lines {
			lines[i] = mmd(lines[i])
		}
		return strings.Join(lines, "<br/>")
	}
	host := p.RegistryHost
	if host == "" && p.RegistryHostVar != "" {
		host = "host in " + p.RegistryHostVar
	}
	if host == "" {
		host = "account registry"
	}
	repo := p.Repository
	if repo == "" && p.RepositoryVar != "" {
		repo = "repository in " + p.RepositoryVar
	}
	if repo != "" {
		return mmd(host) + "<br/>" + mmd(repo)
	}
	return mmd(host)
}

func jobNode(j Job) string {
	label := mmd(j.Name)
	if t := j.Tools(); len(t) > 0 {
		for _, tool := range t {
			label += "<br/>" + mmd(tool)
		}
	}
	fail, warn := 0, 0
	for _, s := range j.Steps {
		if s.Gate != nil {
			if s.Gate.Enforce {
				fail++
			} else {
				warn++
			}
		}
	}
	var gates []string
	if fail > 0 {
		gates = append(gates, fmt.Sprintf("%d FAIL gate%s", fail, plural(fail)))
	}
	if warn > 0 {
		gates = append(gates, fmt.Sprintf("%d WARN", warn))
	}
	if len(gates) > 0 {
		label += "<br/>" + strings.Join(gates, ", ")
	}
	return fmt.Sprintf(`%s["%s"]`, mmdID("job_"+j.ID), label)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// mmdID makes a safe Mermaid node ID.
func mmdID(s string) string {
	return strings.NewReplacer("-", "_", ".", "_", " ", "_", "/", "_").Replace(s)
}

// mmd escapes text for a quoted Mermaid label. The <br/> breaks added by the
// callers are kept; anything else that looks like markup is escaped.
func mmd(s string) string {
	return strings.NewReplacer(`"`, "#quot;", "<", "#lt;", ">", "#gt;").Replace(s)
}
