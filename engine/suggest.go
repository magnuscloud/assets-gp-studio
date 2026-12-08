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

	// The team's Dockerfile stays only when the new pipeline can build it
	// and pass its own gates with it; otherwise generate the hardened one.
	if DockerfileProblem(dir, o) != "" {
		sub(cfg, "container")["generate_dockerfile"] = true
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

// buildOutputRE matches a COPY or ADD source that a build on the host
// produces: Maven, Gradle, .NET and JavaScript output folders, archives.
var buildOutputRE = regexp.MustCompile(`^(\./)?(target|build|dist|out|bin|publish)/|\.(jar|war|ear)$`)

// buildRunRE matches a RUN that builds inside the image.
var buildRunRE = regexp.MustCompile(`\b(mvn|mvnw|gradle|gradlew|npm|pnpm|yarn|go\s+build|dotnet\s+(build|publish)|make)\b`)

// DockerfileProblem says why the repository's own Dockerfile (container
// path "Dockerfile") cannot stay in a golden-path pipeline, or "" when it
// can. The image job builds it from a fresh checkout, so it must not copy
// build output that only a host build makes; and the code scans fail images
// that run as root (Semgrep, Checkov), so it must end with a non-root USER.
func DockerfileProblem(dir string, o *assess.Observed) string {
	if o == nil {
		return ""
	}
	var df *assess.Dockerfile
	for i := range o.Repo.Dockerfiles {
		if o.Repo.Dockerfiles[i].Path == "Dockerfile" {
			df = &o.Repo.Dockerfiles[i]
		}
	}
	if df == nil {
		return ""
	}
	b, err := readUnder(dir, df.Path)
	if err != nil {
		return ""
	}
	built := false
	for _, l := range dockerInstructions(string(b)) {
		f := strings.Fields(l)
		switch strings.ToUpper(f[0]) {
		case "FROM":
			built = false
		case "RUN":
			built = built || buildRunRE.MatchString(l)
		case "COPY", "ADD":
			if built {
				continue
			}
			var args []string
			from := false
			for _, a := range f[1:] {
				if strings.HasPrefix(a, "--") {
					from = from || strings.HasPrefix(a, "--from")
					continue
				}
				args = append(args, a)
			}
			if from || len(args) < 2 {
				continue
			}
			for _, src := range args[:len(args)-1] {
				if buildOutputRE.MatchString(src) {
					return "it copies " + src + ", which only a build outside the image makes, and the new pipeline builds the image from a fresh checkout"
				}
			}
		}
	}
	if u := strings.ToLower(strings.SplitN(df.User, ":", 2)[0]); u == "" || u == "root" || u == "0" {
		return "its image runs as root, which the new pipeline's code scans fail"
	}
	return ""
}

// dockerInstructions splits a Dockerfile into instructions, joining
// continued lines and dropping comments.
func dockerInstructions(s string) []string {
	var out []string
	cur := ""
	for _, l := range strings.Split(s, "\n") {
		t := strings.TrimSpace(l)
		if cur == "" && (t == "" || strings.HasPrefix(t, "#")) {
			continue
		}
		if strings.HasSuffix(t, "\\") {
			cur += strings.TrimSuffix(t, "\\") + " "
			continue
		}
		cur += t
		if strings.TrimSpace(cur) != "" {
			out = append(out, cur)
		}
		cur = ""
	}
	if strings.TrimSpace(cur) != "" {
		out = append(out, cur)
	}
	return out
}
