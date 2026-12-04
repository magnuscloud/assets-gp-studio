package engine

import (
	"fmt"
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
		Registry:      sel.Cloud.Registry,
	}
	if p.ImageName == "" {
		p.ImageName = p.Project
	}
	repo := str("cloud.ecr_repository")
	if repo == "" {
		repo = p.Project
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

	img := func(k string) string { return c.Tools.imageRef(k) }
	dockerRun := func(tool, mount string, extra ...string) string {
		parts := append([]string{"docker run --rm", fmt.Sprintf(`-v "$PWD:%s:ro"`, mount)}, extra...)
		return strings.Join(append(parts, img(tool)), " ")
	}
	gate := func(stage, tool, rule string, enf bool) *Gate {
		g := &Gate{Stage: stage, Tool: tool, Rule: rule, Enforce: enf}
		p.Gates = append(p.Gates, *g)
		return g
	}

	p.Env = []EnvVar{{"SF_IMAGE", p.ImageName}}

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
			Run: dockerRun("trivy", "/work") +
				" \\\n  fs --scanners vuln --severity " + sev + " --exit-code " + exit +
				" \\\n  --ignorefile /work/" + brand.Dir + "/trivyignore.yaml --no-progress /work",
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
				Run: dockerRun("trivy", "/work") +
					" \\\n  image --input /work/image.tar --scanners vuln,secret --severity " + sev +
					" --exit-code " + exit + " \\\n  --ignorefile /work/" + brand.Dir + "/trivyignore.yaml --no-progress"},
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
	region := str("cloud.region")
	roleVar := brand.VarPrefix + "_AWS_CI_ROLE_ARN"
	p.Variables = append(p.Variables, Variable{roleVar, "ARN of the CI push role (Terraform output ci_role_arn). Not a secret; kept out of the repo so no account ID is committed."})
	kmsURI := "awskms:///" + str("cloud.kms_key_alias")
	cosignRun := func(args ...string) string {
		return strings.Join([]string{
			"# Registry auth comes from the docker login above; AWS credentials are the",
			"# short-lived OIDC session from the cloud login step. Runs as the runner's",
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
		Permissions: []string{"id-token:write"}, Identity: "ci-push",
		Env: []EnvVar{{"AWS_REGION", region}, {"SF_REPOSITORY", repo}},
		Steps: []Step{
			{ID: "download", Name: "Get scanned image", Kind: StepDownload, Artifact: "scanned-image"},
			{ID: "cloud-login", Name: "Log in to AWS (OIDC, no stored keys)", Kind: StepCloudLogin,
				With: map[string]string{"role_var": roleVar, "region": region}},
			{ID: "registry-login", Name: "Log in to Amazon ECR", Kind: StepRegistryLogin},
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
		},
	}
	if sign {
		cfgPath := "/work/" + brand.Dir + "/cosign-signing-config.json"
		publish.Steps = append([]Step{{ID: "checkout", Name: "Check out signing config", Kind: StepCheckout}}, publish.Steps...)
		publish.Permissions = []string{"contents:read", "id-token:write"}
		publish.Steps = append(publish.Steps, Step{ID: "sign", Name: "Sign image (Cosign, AWS KMS key)", Kind: StepRun, Tool: "cosign",
			Run: cosignRun("sign --yes --key " + kmsURI + " --signing-config " + cfgPath + ` "$(cat image-ref.txt)"`)})
		if sbom {
			publish.Steps = append(publish.Steps, Step{ID: "attest-sbom", Name: "Attest SBOM (Cosign)", Kind: StepRun, Tool: "cosign",
				Run: cosignRun("attest --yes --key "+kmsURI+" --signing-config "+cfgPath+` \`,
					`--type spdxjson --predicate /work/sbom.spdx.json "$(cat image-ref.txt)"`)})
		}
	}
	p.Jobs = []Job{build, scan, image, publish}
	for ji := range p.Jobs {
		for si := range p.Jobs[ji].Steps {
			if s := &p.Jobs[ji].Steps[si]; s.Tool != "" {
				s.ToolVersion = c.Tools.Images[s.Tool].Tag
			}
		}
	}

	perms := []string{"ecr:GetAuthorizationToken", "ECR push to repository " + repo}
	if sign {
		perms = append(perms, "kms:Sign, kms:GetPublicKey on "+str("cloud.kms_key_alias"))
	}
	p.Identities = []Identity{{
		Name: "ci-push", Cloud: "AWS IAM role",
		Trust:       fmt.Sprintf("OIDC: %s, branch %s only", str("ci.repository"), p.DefaultBranch),
		Permissions: perms, UsedBy: "publish",
	}}
	p.Artifacts = append([]Artifact{{"Container image", fmt.Sprintf("%s in %s, referenced by digest", repo, p.Registry)}}, p.Artifacts...)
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

func (t Tools) imageRef(key string) string {
	p, ok := t.Images[key]
	if !ok {
		panic("tools.yaml: unknown image " + key)
	}
	return p.ref()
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
