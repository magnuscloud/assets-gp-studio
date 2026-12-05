package engine

import (
	"fmt"
	"sort"
	"strings"

	"github.com/magnuscloud/secureflow/internal/brand"
)

// Plan builds the CI-neutral pipeline model from a resolved config.
// The order and content of stages here is the SecureFlow security standard.
func (c *Catalog) Plan(cfg map[string]any, sel Selection) (*Pipeline, error) {
	str := func(p string) string { s, _ := lookup(cfg, p).(string); return s }
	flag := func(p string) bool { b, _ := lookup(cfg, p).(bool); return b }

	p := &Pipeline{
		Project:       str("project.name"),
		DefaultBranch: str("ci.default_branch"),
		ImageName:     str("container.image_name"),
		CI:            ref(sel.CI),
		Language:      ref(sel.Language),
		Cloud:         ref(sel.Cloud),
		Registry:      sel.Registry.Title,
		RegistryLogin: sel.Registry.Login,
		RegistryHost:  str("registry.host"),
		Repository:    str("registry.repository"),
	}
	if p.ImageName == "" {
		p.ImageName = p.Project
	}
	ecr := p.RegistryLogin == "ecr"
	// Values only the engineer knows may be left blank. They are then read
	// from CI variables (or, for the CI repository, asked for when the cloud
	// identity is applied), never guessed.
	if !ecr && p.RegistryHost == "" {
		p.RegistryHostVar = brand.VarPrefix + "_REGISTRY_HOST"
	}
	if p.Repository == "" {
		if ecr {
			p.Repository = p.Project
		} else {
			p.RepositoryVar = brand.VarPrefix + "_REGISTRY_REPOSITORY"
		}
	}
	if o := sel.CI.OIDC; o != nil && o.RepositoryKey != "" && str("ci."+o.RepositoryKey) == "" {
		p.CIRepositoryInput = o.RepositoryInput
	}
	repo := p.Repository
	if p.RepositoryVar != "" {
		repo = "the repository in " + p.RepositoryVar
	}

	// Every image the pipeline pulls goes through the mirrors, if any.
	puller := &imagePuller{tools: c.Tools, mirrors: mirrorsFrom(cfg), seen: map[string]bool{}}
	p.Mirrors = sortedMirrors(puller.mirrors)
	var pullErr error
	img := func(k string) string {
		r, err := puller.pull("tool", k)
		if err != nil && pullErr == nil {
			pullErr = err
		}
		return r
	}
	if flag("container.generate_dockerfile") {
		p.baseImages = map[string]string{}
		stages := make([]string, 0, len(sel.Language.BaseImages))
		for st := range sel.Language.BaseImages {
			stages = append(stages, st)
		}
		sort.Strings(stages)
		for _, st := range stages {
			r, err := puller.pull("base", expandConfigRefs(sel.Language.BaseImages[st], cfg))
			if err != nil {
				return nil, fmt.Errorf("language %s: %w", sel.Language.ID, err)
			}
			p.baseImages[st] = r
		}
	}

	rt, err := runtimeFor(sel.Language, cfg)
	if err != nil {
		return nil, err
	}
	p.Runtime = rt

	enforce := str("security.mode") == "enforce"
	failOn := str("security.fail_on")
	sev := severitiesFrom(failOn)
	exit := map[bool]string{true: "1", false: "0"}[enforce]
	gateRule := fmt.Sprintf("%s or above", strings.ToUpper(failOn))
	sign, sbom := flag("security.sign"), flag("security.sbom")

	dockerRun := func(tool, mount string, extra ...string) string {
		parts := append([]string{"docker run --rm", fmt.Sprintf(`-v "$PWD:%s:ro"`, mount)}, extra...)
		return strings.Join(append(parts, img(tool)), " ")
	}
	gate := func(stage, tool, rule string, enf bool) *Gate {
		g := &Gate{Stage: stage, Tool: tool, Rule: rule, Enforce: enf}
		p.Gates = append(p.Gates, *g)
		return g
	}

	p.Env = []EnvVar{{Name: "SF_IMAGE", Value: p.ImageName}}

	// Trivy downloads its vulnerability databases (OCI artifacts on ghcr.io)
	// at run time; fetch them through the ghcr.io mirror too, if there is one.
	trivyDB := ""
	if to, ok := puller.mirrors["ghcr.io"]; ok {
		trivyDB = " \\\n  --db-repository " + to + "/aquasecurity/trivy-db:2 --java-db-repository " + to + "/aquasecurity/trivy-java-db:1"
	}
	trivyRun := dockerRun("trivy", "/work")
	if trivyDB != "" && str("mirror.login") == "basic" {
		// Trivy reads the mirror login from the runner's docker config, read-only.
		trivyRun = dockerRun("trivy", "/work", "\\\n  --user \"$(id -u):$(id -g)\" -e HOME=/tmp -v \"$HOME/.docker:/dockercfg:ro\" -e DOCKER_CONFIG=/dockercfg \\\n ")
	}

	// Job 1: build and unit test.
	build := Job{
		ID: "build", Name: "Build and test", Purpose: "Compile and run unit tests",
		Permissions: []string{"contents:read"},
		Steps: []Step{
			{ID: "checkout", Name: "Check out code", Kind: StepCheckout},
			{ID: "setup", Name: fmt.Sprintf("Set up %s %s", map[string]string{"java": "Java", "node": "Node.js"}[rt.Name], rt.Version), Kind: StepSetupRuntime},
			{ID: "build", Name: "Build and unit test", Kind: StepRun, Run: strings.Join(sel.Language.Build, "\n")},
		},
	}

	// Job 2: code security scans. Each scanner runs in its own pinned container.
	scan := Job{
		ID: "code-scan", Name: "Code security scans", Purpose: "Secrets, SAST, dependencies, IaC",
		Permissions: []string{"contents:read"},
		Steps:       []Step{{ID: "checkout", Name: "Check out code (full history for secret scanning)", Kind: StepCheckout, FullHistory: flag("security.secrets_scan")}},
	}
	if flag("security.secrets_scan") {
		scan.Steps = append(scan.Steps, Step{
			ID: "secrets", Name: "Secret scan (Gitleaks)", Kind: StepRun, Tool: "gitleaks",
			Gate: gate("Secrets", "gitleaks", "any finding", enforce),
			Run: "# safe.directory: the repo is owned by the runner user, not the container user.\n" +
				dockerRun("gitleaks", "/work",
					"\\\n  -e GIT_CONFIG_COUNT=1 -e GIT_CONFIG_KEY_0=safe.directory -e GIT_CONFIG_VALUE_0=/work \\\n ") +
				" \\\n  git --redact --no-banner --exit-code " + exit + " /work",
		})
	}
	if str("security.sast") == "semgrep" {
		errFlag := ""
		if enforce {
			errFlag = " --error"
		}
		scan.Steps = append(scan.Steps, Step{
			ID: "sast", Name: "SAST (Semgrep)", Kind: StepRun, Tool: "semgrep",
			Gate: gate("SAST", "semgrep", semgrepRule(failOn), enforce),
			Run: "# --metrics=off and --disable-version-check: no data leaves the runner except rule download.\n" +
				dockerRun("semgrep", "/src", "-w /src") +
				" \\\n  semgrep scan --config " + shellQuote(str("security.semgrep_config")) +
				" --metrics=off --disable-version-check" + semgrepSeverityFlags(failOn) + errFlag + " .",
		})
	}
	if flag("security.sca") {
		scan.Steps = append(scan.Steps, Step{
			ID: "sca", Name: "Dependency scan (Trivy)", Kind: StepRun, Tool: "trivy",
			Gate: gate("Dependencies", "trivy", gateRule, enforce),
			Run: trivyRun +
				" \\\n  fs --scanners vuln --severity " + sev + " --exit-code " + exit +
				trivyDB + " \\\n  --ignorefile /work/" + brand.Dir + "/trivyignore.yaml --no-progress /work",
		})
	}
	if flag("security.iac_scan") {
		iacEnforce := str("security.iac_mode") == "enforce"
		soft := ""
		if !iacEnforce {
			soft = " --soft-fail"
		}
		scan.Steps = append(scan.Steps, Step{
			ID: "iac", Name: "IaC and Dockerfile scan (Checkov)", Kind: StepRun, Tool: "checkov",
			Gate: gate("IaC", "checkov", "any failed check", iacEnforce),
			Run: "# --skip-download: use bundled checks only, nothing is sent to a vendor platform.\n" +
				dockerRun("checkov", "/work") +
				" \\\n  -d /work --framework terraform,kubernetes,dockerfile,github_actions" +
				" --skip-download --compact --quiet" + soft,
		})
	}

	// Job 3: build the image once, scan exactly those bytes, keep them for publish.
	dockerfile := str("container.dockerfile")
	image := Job{
		ID: "image", Name: "Build and scan image", Purpose: "Build container, scan it, generate SBOM",
		Needs: []string{"build", "code-scan"}, Permissions: []string{"contents:read"},
		Steps: []Step{
			{ID: "checkout", Name: "Check out code", Kind: StepCheckout},
			{ID: "build-image", Name: "Build image", Kind: StepRun, Run: strings.Join([]string{
				`docker build --pull --file ` + shellQuote(dockerfile) + ` \`,
				`  --label "org.opencontainers.image.revision=$SF_COMMIT" \`,
				`  --tag "$SF_IMAGE:$SF_COMMIT" .`,
				`# Save the image so the publish job pushes exactly what was scanned.`,
				`docker save "$SF_IMAGE:$SF_COMMIT" --output image.tar`,
			}, "\n")},
			{ID: "image-scan", Name: "Image scan (Trivy)", Kind: StepRun, Tool: "trivy",
				Gate: gate("Image", "trivy", gateRule+" (vulnerabilities and embedded secrets)", enforce),
				Run: trivyRun +
					" \\\n  image --input /work/image.tar --scanners vuln,secret --severity " + sev +
					" --exit-code " + exit + trivyDB + " \\\n  --ignorefile /work/" + brand.Dir + "/trivyignore.yaml --no-progress"},
		},
	}
	if sbom {
		image.Steps = append(image.Steps,
			Step{ID: "sbom", Name: "Generate SBOM (Syft, SPDX)", Kind: StepRun, Tool: "syft",
				Run: dockerRun("syft", "/work") + " \\\n  scan docker-archive:/work/image.tar --output spdx-json --quiet > sbom.spdx.json"},
			Step{ID: "upload-sbom", Name: "Keep SBOM as build artifact", Kind: StepUpload, Artifact: "sbom", Paths: []string{"sbom.spdx.json"}},
		)
		p.Artifacts = append(p.Artifacts, Artifact{"SBOM", "SPDX JSON; build artifact, and attached to the image as a signed attestation"})
	}
	transfer := []string{"image.tar"}
	if sbom {
		transfer = append(transfer, "sbom.spdx.json")
	}
	image.Steps = append(image.Steps, Step{ID: "upload-image", Name: "Hand scanned image to publish job", Kind: StepUpload,
		Artifact: "scanned-image", Paths: transfer, PublishOnly: true})

	// Job 4: publish. The only job with cloud access, and only on the default branch.
	// It needs the cloud for an ECR push and for signing with the KMS key.
	region := str("cloud.region")
	cloudAccess := ecr || sign
	roleVar := brand.VarPrefix + "_AWS_CI_ROLE_ARN"
	kmsURI := "awskms:///" + str("cloud.kms_key_alias")
	cosignRun := func(args ...string) string {
		auth := "# Registry auth comes from the docker login above"
		if cloudAccess {
			auth += "; AWS credentials are the\n# short-lived OIDC session from the cloud login step"
		}
		return strings.Join([]string{
			auth + ". Runs as the runner's",
			"# user so it can read the docker login file, which is private to that user.",
			`docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp \`,
			`  -v "$PWD:/work:ro" -v "$HOME/.docker:/dockercfg:ro" -e DOCKER_CONFIG=/dockercfg \`,
			`  -e AWS_REGION -e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY -e AWS_SESSION_TOKEN \`,
			"  " + img("cosign") + ` \`,
			"  " + strings.Join(args, "\n  "),
		}, "\n")
	}
	publish := Job{
		ID: "publish", Name: "Publish and sign", Purpose: "Push to registry, sign, attest SBOM",
		Needs: []string{"image"}, PublishOnly: true,
		Env:   []EnvVar{{Name: "AWS_REGION", Value: region}, {Name: "SF_REPOSITORY", Value: p.Repository, Var: p.RepositoryVar}},
		Steps: []Step{{ID: "download", Name: "Get scanned image", Kind: StepDownload, Artifact: "scanned-image"}},
	}
	if cloudAccess {
		p.Variables = append(p.Variables, Variable{roleVar, "ARN of the CI role (Terraform output ci_role_arn). Not a secret; kept out of the repo so no account ID is committed."})
		publish.Permissions = []string{"id-token:write"}
		publish.Identity = "ci-push"
		publish.Steps = append(publish.Steps, Step{ID: "cloud-login", Name: "Log in to AWS (OIDC, no stored keys)", Kind: StepCloudLogin,
			With: map[string]string{"role_var": roleVar, "region": region}})
	}
	if ecr {
		publish.Steps = append(publish.Steps, Step{ID: "registry-login", Name: "Log in to Amazon ECR", Kind: StepRegistryLogin,
			With: map[string]string{"login": "ecr"}})
	} else {
		userVar, passSecret := brand.VarPrefix+"_REGISTRY_USERNAME", brand.VarPrefix+"_REGISTRY_PASSWORD"
		p.Variables = append(p.Variables, Variable{userVar, fmt.Sprintf("%s robot account name, with push and pull on %s only.", p.Registry, repo)})
		p.Secrets = append(p.Secrets, Variable{passSecret, "Token of that robot account. Set an expiry and rotate it."})
		if p.RegistryHostVar != "" {
			p.Variables = append(p.Variables, Variable{p.RegistryHostVar, p.Registry + " host name, with port if not 443, e.g. registry.example.com (left blank in the settings)."})
		}
		if p.RepositoryVar != "" {
			p.Variables = append(p.Variables, Variable{p.RepositoryVar, "Repository path in " + p.Registry + " the image is pushed to (for Harbor <project>/<name>; left blank in the settings)."})
		}
		publish.Env = append(publish.Env, EnvVar{Name: "SF_REGISTRY", Value: p.RegistryHost, Var: p.RegistryHostVar})
		publish.Steps = append(publish.Steps, Step{ID: "registry-login", Name: "Log in to " + p.Registry + " (robot account)", Kind: StepRegistryLogin,
			With: map[string]string{"login": "basic", "host": p.RegistryHost, "host_var": p.RegistryHostVar, "username_var": userVar, "password_secret": passSecret}})
		p.Warnings = append(p.Warnings, fmt.Sprintf("%s login uses a long-lived robot account token (CI secret %s), not OIDC: limit it to push on %s, set an expiry and rotate it.", p.Registry, passSecret, repo))
	}
	publish.Steps = append(publish.Steps, []Step{
		{ID: "push", Name: "Push image", Kind: StepRun, Run: strings.Join([]string{
			`docker load --input image.tar`,
			`ref="$SF_REGISTRY/$SF_REPOSITORY:$SF_COMMIT"`,
			`docker tag "$SF_IMAGE:$SF_COMMIT" "$ref"`,
			`docker push "$ref"`,
			`# Read the digest back from the registry: local image IDs can differ from what was pushed.`,
			`digest=$(docker buildx imagetools inspect "$ref" --format '{{.Manifest.Digest}}')`,
			`echo "$SF_REGISTRY/$SF_REPOSITORY@$digest" > image-ref.txt`,
			`echo "Published $(cat image-ref.txt)"`,
		}, "\n")},
	}...)
	if sign {
		cfgPath := "/work/" + brand.Dir + "/cosign-signing-config.json"
		publish.Steps = append([]Step{{ID: "checkout", Name: "Check out signing config", Kind: StepCheckout}}, publish.Steps...)
		publish.Permissions = append([]string{"contents:read"}, publish.Permissions...)
		publish.Steps = append(publish.Steps, Step{ID: "sign", Name: "Sign image (Cosign, AWS KMS key)", Kind: StepRun, Tool: "cosign",
			Run: cosignRun("sign --yes --key " + kmsURI + " --signing-config " + cfgPath + ` "$(cat image-ref.txt)"`)})
		if sbom {
			publish.Steps = append(publish.Steps, Step{ID: "attest-sbom", Name: "Attest SBOM (Cosign)", Kind: StepRun, Tool: "cosign",
				Run: cosignRun("attest --yes --key "+kmsURI+" --signing-config "+cfgPath+` \`,
					`--type spdxjson --predicate /work/sbom.spdx.json "$(cat image-ref.txt)"`)})
		}
	}
	p.Jobs = []Job{build, scan, image, publish}
	if pullErr != nil {
		return nil, pullErr
	}
	p.Images = puller.pulled

	// Mirror login: every job that pulls an image logs in to the mirror first.
	if str("mirror.login") == "basic" && len(p.Mirrors) > 0 {
		host := hostOf(p.Mirrors[0].To)
		userVar, passSecret := brand.VarPrefix+"_MIRROR_USERNAME", brand.VarPrefix+"_MIRROR_PASSWORD"
		p.Variables = append(p.Variables, Variable{userVar, "Mirror robot account name, with pull only."})
		p.Secrets = append(p.Secrets, Variable{passSecret, "Token of the mirror robot account. Set an expiry and rotate it."})
		login := Step{ID: "mirror-login", Name: "Log in to image mirror (pull only)", Kind: StepRegistryLogin,
			With: map[string]string{"login": "basic", "host": host, "username_var": userVar, "password_secret": passSecret}}
		for ji := range p.Jobs {
			j := &p.Jobs[ji]
			if !pullsImages(*j) {
				continue
			}
			if j.ID == "publish" && !ecr && host == p.RegistryHost {
				// One host, one docker login: the push account also pulls tools.
				for vi := range p.Variables {
					if p.Variables[vi].Name == brand.VarPrefix+"_REGISTRY_USERNAME" {
						p.Variables[vi].Description += " It also needs pull on the mirror projects, because the publish job pulls Cosign from the same host."
					}
				}
				continue
			}
			j.Steps = append([]Step{login}, j.Steps...)
		}
		p.Warnings = append(p.Warnings, "Mirror login needs CI secrets, which pull requests from forks do not get: fork PRs cannot pull through the mirror.")
	}
	if d := puller.direct(); len(d) > 0 && len(p.Mirrors) > 0 {
		if flag("mirror.required") {
			return nil, &ConfigError{[]Problem{{"mirror.registries", "no mirror for " + describeDirect(d)}}}
		}
		p.Warnings = append(p.Warnings, "Pulled from the public internet, not a mirror: "+describeDirect(d)+".")
	}
	if flag("mirror.required") && str("security.sast") == "semgrep" && strings.HasPrefix(str("security.semgrep_config"), "p/") {
		p.Warnings = append(p.Warnings, "Semgrep downloads the rule set "+str("security.semgrep_config")+" from semgrep.dev at run time; without internet access, set security.semgrep_config to rules kept in the repository.")
	}
	for ji := range p.Jobs {
		for si := range p.Jobs[ji].Steps {
			if s := &p.Jobs[ji].Steps[si]; s.Tool != "" {
				s.ToolVersion = c.Tools.Images[s.Tool].Tag
			}
		}
	}

	var perms []string
	if ecr {
		perms = append(perms, "ecr:GetAuthorizationToken", "ECR push to repository "+repo)
	}
	if sign {
		perms = append(perms, "kms:Sign, kms:GetPublicKey on "+str("cloud.kms_key_alias"))
	}
	if cloudAccess {
		p.Identities = []Identity{{
			Name: "ci-push", Cloud: "AWS IAM role",
			Trust:       fmt.Sprintf("OIDC: %s, branch %s only", ciRepoText(str("ci.repository"), p.CIRepositoryInput), p.DefaultBranch),
			Permissions: perms, UsedBy: "publish",
		}}
	}
	where := p.Registry
	if p.RegistryHost != "" {
		where += " (" + p.RegistryHost + ")"
	} else if p.RegistryHostVar != "" {
		where += " (host in " + p.RegistryHostVar + ")"
	}
	if p.CIRepositoryInput != "" && cloudAccess {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%s not set: the cloud identity asks for it as %s when you apply it, and trusts only that repository. Set it in the settings to fill it in here.", sel.CI.OIDC.RepositoryHint, p.CIRepositoryInput))
	}
	if p.RegistryHostVar != "" && str("mirror.login") == "basic" && len(p.Mirrors) > 0 {
		p.Warnings = append(p.Warnings, "The registry host is set in "+p.RegistryHostVar+": if it is the same host as the mirror, the publish job's registry account also needs pull on the mirror projects.")
	}
	p.Artifacts = append([]Artifact{{"Container image", fmt.Sprintf("%s in %s, referenced by digest", repo, where)}}, p.Artifacts...)
	if sign {
		p.Artifacts = append(p.Artifacts, Artifact{"Signature", "Cosign, key in AWS KMS (" + str("cloud.kms_key_alias") + "), no public transparency log"})
	}

	if !enforce {
		p.Warnings = append(p.Warnings, "Gate mode is warn: findings are reported but do not fail the build.")
	}
	if str("security.sast") == "none" {
		p.Warnings = append(p.Warnings, "SAST is disabled.")
	}
	if !sign {
		p.Warnings = append(p.Warnings, "Image signing is disabled: CD cannot verify image origin.")
	}
	if n := c.Tools.unpinnedActions(); n > 0 {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%d GitHub Actions are pinned by tag, not commit SHA (see tools.yaml).", n))
	}
	return p, nil
}

// pullsImages reports whether a job runs a pinned tool or builds an image.
func pullsImages(j Job) bool {
	for _, s := range j.Steps {
		if s.Tool != "" || s.ID == "build-image" {
			return true
		}
	}
	return false
}

func ref(m *Module) ModuleRef { return ModuleRef{m.ID, m.Title, m.Version} }

func runtimeFor(m *Module, cfg map[string]any) (Runtime, error) {
	switch m.Runtime {
	case "java":
		return Runtime{Name: "java", Version: fmt.Sprint(lookup(cfg, "language.java_version")), Dist: "temurin", Cache: "maven"}, nil
	case "node":
		return Runtime{Name: "node", Version: fmt.Sprint(lookup(cfg, "language.node_version")), Cache: "npm"}, nil
	}
	return Runtime{}, fmt.Errorf("language %s: unknown runtime %q", m.ID, m.Runtime)
}

var severityOrder = []string{"low", "medium", "high", "critical"}

// severitiesFrom lists the Trivy severities at or above the threshold.
func severitiesFrom(min string) string {
	var out []string
	on := false
	for _, s := range severityOrder {
		if s == min {
			on = true
		}
		if on {
			out = append(out, strings.ToUpper(s))
		}
	}
	return strings.Join(out, ",")
}

// Semgrep has three severities; map the threshold onto them.
func semgrepSeverityFlags(min string) string {
	switch min {
	case "critical", "high":
		return " --severity ERROR"
	case "medium":
		return " --severity ERROR --severity WARNING"
	}
	return ""
}

func semgrepRule(min string) string {
	switch min {
	case "critical", "high":
		return "ERROR findings"
	case "medium":
		return "ERROR or WARNING findings"
	}
	return "any finding"
}

// shellQuote quotes a value for POSIX sh if it contains anything unusual.
func shellQuote(s string) string {
	safe := true
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:=@", r)) {
			safe = false
			break
		}
	}
	if safe && s != "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (p Pin) ref() string {
	r := p.Image + ":" + p.Tag
	if p.Digest != "" {
		r += "@" + p.Digest
	}
	return r
}

func (t Tools) unpinnedActions() int {
	n := 0
	for _, a := range t.Actions {
		if a.SHA == "" {
			n++
		}
	}
	return n
}

// ciRepoText names the trusted CI repository, or the input that supplies it.
func ciRepoText(repo, input string) string {
	if repo != "" {
		return repo
	}
	return "repository given as " + input + " at apply time"
}
