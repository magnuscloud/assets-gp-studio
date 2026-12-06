package engine

import (
	"regexp"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
)

// SuggestSettings proposes a gpstudio.yaml for a repository that Assess
// analysed: what Detect finds (language, CI system, repository), plus what
// the observed pipeline shows (cloud region, registry, deploy target and
// environments). Security settings stay at the golden-path defaults: the
// proposal is the golden path for this repository, not a copy of its gaps.
// Values only the engineer knows are left out for the settings form to ask.
func SuggestSettings(dir string, r *assess.Report) (map[string]any, error) {
	d, err := Detect(dir)
	if err != nil {
		return nil, err
	}
	cfg := deepCopy(d.Suggested).(map[string]any)
	if d.Config != nil {
		return cfg, nil // already a GP Studio project: its own settings
	}
	o := r.Observed
	if o == nil {
		return cfg, nil
	}
	tools := map[string]bool{}
	for _, t := range o.ToolsUsed() {
		tools[t] = true
	}
	if len(o.Platforms) > 0 {
		if sys := platformSystem[o.Platforms[0]]; sys != "" {
			sub(cfg, "ci")["system"] = sys
		}
	}

	// Cloud region and registry from the steps.
	var region string
	ecr, harbor := false, false
	o.Steps(func(_ *assess.Job, s *assess.Step) {
		text := s.Uses + "\n" + s.Run + "\n" + strings.Join(mapValues(s.With), "\n")
		if v := s.With["aws-region"]; region == "" && awsRegionRE.MatchString(v) {
			region = v
		}
		if m := ecrHostRE.FindStringSubmatch(text); m != nil && region == "" {
			region = m[1]
		}
		ecr = ecr || strings.Contains(s.Uses, "amazon-ecr-login") || ecrHostRE.MatchString(text)
		harbor = harbor || strings.Contains(strings.ToLower(text), "harbor")
	})
	if region != "" {
		sub(cfg, "cloud")["region"] = region
	}
	switch {
	case ecr:
		sub(cfg, "registry")["type"] = "ecr"
	case harbor:
		sub(cfg, "registry")["type"] = "harbor"
	case tools["docker"] || tools["kaniko"] || tools["buildah"] || tools["jib"]:
		sub(cfg, "registry")["type"] = "oci"
	}

	// Deploy target and environments.
	target := ""
	switch {
	case tools["ecs"]:
		target = "ecs"
	case tools["kubectl"] || tools["helm"] || tools["gitops"]:
		target = "kubernetes"
	case tools["lambda"]:
		target = "lambda"
	case tools["codedeploy"]:
		target = "ec2"
	}
	if target != "" {
		// GP Studio's AWS deploy targets release through ECR (signed,
		// promoted by digest), whatever registry the team pushes to today.
		sub(cfg, "registry")["type"] = "ecr"
		dep := sub(cfg, "deploy")
		dep["target"] = target
		if envs := o.Environments(); len(envs) >= 2 && len(envs) <= 8 && validEnvNames(envs) {
			var list []any
			for i, e := range envs {
				list = append(list, map[string]any{"name": e, "approval": i > 0})
			}
			dep["environments"] = list
		}
		if target == "kubernetes" && tools["gitops"] {
			dep["gitops"] = "argocd"
		}
	}
	return cfg, nil
}

// platformSystem maps Assess platform ids to ci.system values.
var platformSystem = map[string]string{
	"github-actions":  "github-actions",
	"gitlab-ci":       "gitlab-ci",
	"azure-pipelines": "azure-devops",
	"jenkins":         "jenkins",
}

var (
	awsRegionRE = regexp.MustCompile(`^[a-z]{2}(-gov)?-[a-z]+-\d$`)
	ecrHostRE   = regexp.MustCompile(`\d{12}\.dkr\.ecr\.([a-z]{2}(?:-gov)?-[a-z]+-\d)\.amazonaws\.com`)
	envNameRE   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
)

func validEnvNames(envs []string) bool {
	for _, e := range envs {
		if !envNameRE.MatchString(e) {
			return false
		}
	}
	return true
}

func sub(m map[string]any, key string) map[string]any {
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	v := map[string]any{}
	m[key] = v
	return v
}

func mapValues(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}
