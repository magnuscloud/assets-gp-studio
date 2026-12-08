package engine

import (
	"fmt"
	"sort"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// Plan builds the CI-neutral pipeline model from a resolved config.
// The order and content of stages here is the GP Studio security standard.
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
	p.Zip = sel.Deploy != nil && sel.Deploy.Package == "zip"
	p.LambdaImage = sel.Deploy != nil && sel.Deploy.ID == "lambda-image"
	if sel.Deploy != nil && sel.Deploy.ID == "cloud-run" {
		p.FunctionTarget = str("deploy.function_target")
		if p.FunctionTarget != "" {
			p.FunctionSignature = orDefault(str("deploy.function_signature"), "http")
		}
	}
	if p.Zip {
		// The registry settings do not apply: packages go to S3.
		p.Registry, p.RegistryLogin, p.RegistryHost, p.Repository = "Amazon S3", "", "", ""
	}
	azure := sel.Cloud != nil && sel.Cloud.ID == "azure"
	gcp := sel.Cloud != nil && sel.Cloud.ID == "gcp"
	p.Azure, p.GCP, p.CloudID = azure, gcp, "aws"
	if sel.Cloud != nil {
		p.CloudID = sel.Cloud.ID
	}
	cloud := p.CloudID
	if gcp {
		if err := gcpOnly(sel); err != nil {
			return nil, err
		}
		if p.Zip {
			p.Registry = "Google Cloud Storage"
		}
	} else if azure {
		if err := azureOnly(sel); err != nil {
			return nil, err
		}
		if p.Zip {
			p.Registry = "Azure Blob Storage"
		}
	} else if err := awsOnly(sel); err != nil {
		return nil, err
	}
	if sel.CI.ID == "github-actions" && p.RegistryLogin == "basic" && p.RegistryHost == "ghcr.io" {
		// GitHub Container Registry from GitHub Actions: the publish job logs
		// in with its own GITHUB_TOKEN (packages: write), no robot token.
		p.Registry, p.RegistryLogin = "GitHub Container Registry", "github-token"
	}
	if sel.CI.ID == "gitlab-ci" && p.RegistryLogin == "basic" && p.RegistryHost == "registry.gitlab.com" {
		// GitLab.com container registry from GitLab CI/CD: the publish job
		// logs in with its own CI_JOB_TOKEN (valid for that job only), no
		// robot token. The project's registry lives under its own path.
		p.Registry, p.RegistryLogin = "GitLab container registry", "gitlab-job-token"
	}
	acr := p.RegistryLogin == "acr"
	if acr {
		p.RegistryHost = acrHost(str("registry.name"))
	}
	gar := p.RegistryLogin == "gar"
	if gar {
		// <location>-docker.pkg.dev/<project>/<registry repository>/<image>:
		// candidate and release are two registry repositories, each with its
		// own IAM policy.
		project := orDefault(str("registry.project"), str("cloud.project_id"))
		arRepo := orDefault(str("registry.repository"), p.Project)
		image := orDefault(str("registry.image"), p.Project)
		p.RegistryHost = garHost(str("registry.location")) + "/" + project
		p.Repository, p.RepositoryVar = arRepo+"/"+image, ""
		p.CandidateRepository = arRepo + "-candidate/" + image
	}
	ecr := p.RegistryLogin == "ecr"
	// Values only the engineer knows may be left blank. They are then read
	// from CI variables (or, for the CI repository, asked for when the cloud
	// identity is applied), never guessed.
	if !ecr && p.RegistryHost == "" && !p.Zip {
		p.RegistryHostVar = brand.VarPrefix + "_REGISTRY_HOST"
	}
	if p.Repository == "" && !p.Zip {
		if ecr || acr {
			p.Repository = p.Project
		} else {
			p.RepositoryVar = brand.VarPrefix + "_REGISTRY_REPOSITORY"
		}
	}
	if p.CandidateRepository == "" {
		p.CandidateRepository = p.Repository + "-candidate"
	}
	if o := sel.CI.OIDC; o != nil && o.RepositoryKey != "" && str("ci."+o.RepositoryKey) == "" {
		p.CIRepositoryBlank = true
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
	// Images the runner starts jobs in (CI systems whose jobs run in containers).
	if len(sel.CI.RunnerImages) > 0 {
		p.RunnerImages = map[string]string{}
		roles := make([]string, 0, len(sel.CI.RunnerImages))
		for r := range sel.CI.RunnerImages {
			roles = append(roles, r)
		}
		sort.Strings(roles)
		for _, r := range roles {
			p.RunnerImages[r] = img(sel.CI.RunnerImages[r])
		}
	}
	if sel.CI.BuildImage {
		r, err := puller.pull("base", expandConfigRefs(sel.Language.BaseImages["build"], cfg))
		if err != nil {
			return nil, fmt.Errorf("language %s: %w", sel.Language.ID, err)
		}
		p.BuildImage = r
	}
	p.Terms = termsOf(sel.CI)
	p.EnvOIDC = sel.CI.OIDC != nil && sel.CI.OIDC.EnvironmentSubject != sel.CI.OIDC.Subject
	if p.FunctionTarget != "" && !flag("container.generate_dockerfile") {
		p.Warnings = append(p.Warnings, "deploy.function_target: your own Dockerfile must start the Functions Framework; the setting only shapes the generated Dockerfile.")
	}
	if p.FunctionSignature == "cloudevent" && str("deploy.smoke_path") != "" {
		p.Warnings = append(p.Warnings, "deploy.smoke_path: a CloudEvent function does not answer a plain GET with 200; leave the path blank and use deploy.smoke_command to send it a test event.")
	}
	if flag("container.generate_dockerfile") && !p.Zip {
		p.baseImages = map[string]string{}
		stages := make([]string, 0, len(sel.Language.BaseImages))
		for st := range sel.Language.BaseImages {
			// Lambda images start from AWS's Lambda base image instead of
			// the runtime image; other targets never pull it.
			if (st == "lambda" && !p.LambdaImage) || (st == "runtime" && p.LambdaImage) {
				continue
			}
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

	p.Env = []EnvVar{{Name: ev("IMAGE"), Value: p.ImageName}}

	// Trivy downloads its vulnerability databases (OCI artifacts on ghcr.io)
	// at run time; fetch them through the ghcr.io mirror too, if there is one.
	trivyDB := ""
	if to, ok := puller.mirrors["ghcr.io"]; ok {
		trivyDB = " \\\n  --db-repository " + to + "/aquasecurity/trivy-db:2 --java-db-repository " + to + "/aquasecurity/trivy-java-db:1"
	}
	mirrorLogin := trivyDB != "" && str("mirror.login") == "basic"
	// With ignore_unfixed (the default) an enforcing Trivy step scans twice:
	// first it lists every finding, including those with no fix yet, without
	// failing; then the gate fails only on findings that have a fix. Both
	// passes share one database cache outside the workspace, written as the
	// runner user so no root-owned files are left behind.
	twoPass := enforce && flag("security.ignore_unfixed")
	tmp := "${RUNNER_TEMP:-/tmp}"
	if sel.CI.TempDir != "" {
		tmp = sel.CI.TempDir
	}
	trivyRun := dockerRun("trivy", "/work")
	switch {
	case twoPass:
		extra := "\\\n  --user \"$(id -u):$(id -g)\" -e HOME=/tmp -v \"" + tmp + "/trivy-cache:/cache\""
		if mirrorLogin {
			extra += " \\\n  -v \"$HOME/.docker:/dockercfg:ro\" -e DOCKER_CONFIG=/dockercfg"
		}
		trivyRun = dockerRun("trivy", "/work", extra+" \\\n ")
	case mirrorLogin:
		// Trivy reads the mirror login from the runner's docker config, read-only.
		trivyRun = dockerRun("trivy", "/work", "\\\n  --user \"$(id -u):$(id -g)\" -e HOME=/tmp -v \"$HOME/.docker:/dockercfg:ro\" -e DOCKER_CONFIG=/dockercfg \\\n ")
	}
	trivyTail := func(target string) string {
		return trivyDB + " \\\n  --ignorefile /work/" + brand.Dir + "/trivyignore.yaml --no-progress" + target
	}
	// trivyCmd renders a Trivy step: scan is the subcommand and its scanners,
	// target the path to scan (empty for --input).
	trivyCmd := func(scan, target string) string {
		if !twoPass {
			return trivyRun + " \\\n  " + scan + " --severity " + sev + " --exit-code " + exit + trivyTail(target)
		}
		return `mkdir -p "` + tmp + `/trivy-cache"` + "\n" +
			"# 1. List every finding at or above the threshold, including those with no fix yet. Never fails.\n" +
			trivyRun + " \\\n  " + scan + " --cache-dir /cache --severity " + sev + " --exit-code 0" + trivyTail(target) + "\n" +
			"# 2. Gate: fail only on findings that have a fix (--ignore-unfixed), reusing the databases from step 1.\n" +
			trivyRun + " \\\n  " + scan + " --cache-dir /cache --severity " + sev +
			" --ignore-unfixed --exit-code 1 --skip-db-update --skip-java-db-update" + trivyTail(target)
	}
	vulnRule := gateRule
	if twoPass {
		vulnRule += " with a fix available"
	}

	// Job 1: build and unit test.
	build := Job{
		ID: "build", Name: "Build and test", Purpose: "Compile and run unit tests",
		Permissions: []string{"contents:read"},
		Steps: []Step{
			{ID: "checkout", Name: "Check out code", Kind: StepCheckout},
			{ID: "setup", Name: fmt.Sprintf("Set up %s %s", rt.Label, rt.Version), Kind: StepSetupRuntime},
			{ID: "build", Name: "Build and unit test", Kind: StepRun, Run: expandConfigRefs(strings.Join(sel.Language.Build, "\n"), cfg)},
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
			Gate: gate("Dependencies", "trivy", vulnRule, enforce),
			Run:  trivyCmd("fs --scanners vuln", " /work"),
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
				" \\\n  -d /work --framework terraform,kubernetes,dockerfile" + checkovFramework(sel.CI) +
				" --skip-download --compact --quiet" + soft,
		})
	}

	region := str("cloud.region")
	roleVar := brand.VarPrefix + "_AWS_CI_ROLE_ARN"
	roleHelp := "ARN of the CI role (see " + brand.Dir + "/aws-permissions.md). Not a secret; kept out of the repo so no account ID is committed."
	loginName, keyName := "Log in to AWS (OIDC, no stored keys)", "AWS KMS key"
	if azure {
		roleVar = ev("AZURE_CI_CLIENT_ID")
		roleHelp = "Client ID of the CI managed identity (see " + brand.Dir + "/azure-permissions.md). Not a secret."
		loginName, keyName = "Log in to Azure (OIDC federated credential, no stored keys)", "Azure Key Vault key"
	}
	if gcp {
		p.GCPProvider = gcpProviderPath(cfg)
		roleVar = ev("GCP_CI_SERVICE_ACCOUNT")
		roleHelp = "Email of the CI service account (see " + brand.Dir + "/gcp-permissions.md). Not a secret."
		loginName, keyName = "Log in to Google Cloud (OIDC, Workload Identity Federation, no stored keys)", "Cloud KMS key"
		if str("cloud.project_number") == "" {
			p.Variables = append(p.Variables, Variable{ev("GCP_PROJECT_NUMBER"), "Number of the project that holds the workload identity pool (left blank in the settings). Not a secret."})
		}
	}
	if azure && str("cloud.tenant_id") == "" {
		p.Variables = append(p.Variables, Variable{ev("AZURE_TENANT_ID"), "Directory (tenant) ID of the managed identities (left blank in the settings). Not a secret."})
	}
	kmsURI := signingKeyURI(cfg, cloud)
	cloudFlags := cloudEnvFlags(cloud)
	cloudAccess := ecr || acr || gar || sign
	if p.Zip {
		// Zip package (Lambda, EC2): no image, no registry; S3 and signing
		// need the cloud.
		cloudAccess = true
		jobs, err := planPackage(p, cfg, sel, zipTools{img: img, dockerRun: dockerRun, trivyCmd: trivyCmd, gate: gate, vulnRule: vulnRule, enforce: enforce, sbom: sbom})
		if err != nil {
			return nil, err
		}
		publish := Job{ID: "publish", Identity: "ci-push", PublishOnly: true, Permissions: []string{"id-token:write"}}
		if !sel.CI.CloudConnections || gcp {
			p.Variables = append(p.Variables, Variable{roleVar, roleHelp})
		}
		publish.Steps = []Step{cloudLogin(cfg, cloud, loginName, roleVar, "", cloudConnectionFor(cloud, ""))}
		blobRun := func(args ...string) string {
			return strings.Join([]string{
				"# Cloud credentials are the short-lived OIDC session from the cloud login step.",
				`docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -v "$PWD:/work" -w /work \`,
				"  " + cloudFlags + ` \`,
				"  " + img("cosign") + ` \`,
				"  " + strings.Join(args, "\n  "),
			}, "\n")
		}
		cfgPath := "/work/" + brand.Dir + "/cosign-signing-config.json"
		publish.Steps = append(publish.Steps, Step{ID: "sign", Name: "Sign package (Cosign sign-blob, " + keyName + ")", Kind: StepRun, Tool: "cosign",
			Run: blobRun("sign-blob --yes --key "+kmsURI+" --signing-config "+cfgPath+` \`, `--bundle package.zip.sig.json package.zip`)})
		if sbom {
			publish.Steps = append(publish.Steps, Step{ID: "attest-sbom", Name: "Attest SBOM (Cosign attest-blob)", Kind: StepRun, Tool: "cosign",
				Run: blobRun("attest-blob --yes --key "+kmsURI+" --signing-config "+cfgPath+` \`,
					`--type spdxjson --predicate sbom.spdx.json --bundle package.zip.att.json package.zip`)})
		}
		p.Jobs = append(append([]Job{build, scan}, jobs...), publish)
	} else {
		// Job 3: build the image once, scan exactly those bytes, keep them for publish.
		dockerfile := str("container.dockerfile")
		image := Job{
			ID: "image", Name: "Build and scan image", Purpose: "Build container, scan it, generate SBOM",
			Needs: []string{"build", "code-scan"}, Permissions: []string{"contents:read"},
			Steps: []Step{
				{ID: "checkout", Name: "Check out code", Kind: StepCheckout},
				{ID: "build-image", Name: "Build image", Kind: StepRun, Run: strings.Join([]string{
					`docker build --pull --file ` + shellQuote(dockerfile) + ` \`,
					`  --label "org.opencontainers.image.revision=$` + ev("COMMIT") + `" \`,
					`  --tag "$` + ev("IMAGE") + `:$` + ev("COMMIT") + `" .`,
					`# Save the image so the publish job pushes exactly what was scanned.`,
					`docker save "$` + ev("IMAGE") + `:$` + ev("COMMIT") + `" --output image.tar`,
				}, "\n")},
				{ID: "image-scan", Name: "Image scan (Trivy)", Kind: StepRun, Tool: "trivy",
					Gate: gate("Image", "trivy", "vulnerabilities "+vulnRule+"; any embedded secret", enforce),
					Run:  trivyCmd("image --input /work/image.tar --scanners vuln,secret", "")},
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
		cosignRun := func(args ...string) string {
			auth := "# Registry auth comes from the docker login above"
			if cloudAccess {
				auth += "; cloud credentials are the\n# short-lived OIDC session from the cloud login step"
			}
			return strings.Join([]string{
				auth + ". Runs as the runner's",
				"# user so it can read the docker login file, which is private to that user.",
				`docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp \`,
				`  -v "$PWD:/work:ro" -v "$HOME/.docker:/dockercfg:ro" -e DOCKER_CONFIG=/dockercfg \`,
				"  " + cloudFlags + ` \`,
				"  " + img("cosign") + ` \`,
				"  " + strings.Join(args, "\n  "),
			}, "\n")
		}
		publish := Job{
			ID: "publish", Name: "Publish and sign", Purpose: "Push to registry, sign, attest SBOM",
			Needs: []string{"image"}, PublishOnly: true,
			Env:   []EnvVar{{Name: ev("REPOSITORY"), Value: p.Repository, Var: p.RepositoryVar}},
			Steps: []Step{{ID: "download", Name: "Get scanned image", Kind: StepDownload, Artifact: "scanned-image"}},
		}
		if cloudAccess {
			if !sel.CI.CloudConnections || gcp {
				p.Variables = append(p.Variables, Variable{roleVar, roleHelp})
			}
			publish.Permissions = []string{"id-token:write"}
			publish.Identity = "ci-push"
			publish.Steps = append(publish.Steps, cloudLogin(cfg, cloud, loginName, roleVar, "", cloudConnectionFor(cloud, "")))
			if !azure && !gcp {
				publish.Env = append([]EnvVar{{Name: "AWS_REGION", Value: region}}, publish.Env...)
			}
		}
		if gar {
			publish.Env = append(publish.Env, EnvVar{Name: ev("REGISTRY"), Value: p.RegistryHost})
			publish.Steps = append(publish.Steps, Step{ID: "registry-login", Name: "Log in to Artifact Registry (token from the service account)", Kind: StepRegistryLogin,
				Tool: "gcloud", With: map[string]string{"login": "gar"},
				Run: garLoginRun(img, garHost(str("registry.location")))})
		} else if acr {
			publish.Env = append(publish.Env, EnvVar{Name: ev("REGISTRY"), Value: p.RegistryHost})
			publish.Steps = append(publish.Steps, Step{ID: "registry-login", Name: "Log in to Azure Container Registry (token from the managed identity)", Kind: StepRegistryLogin,
				Tool: "azcli", With: map[string]string{"login": "acr", "registry": str("registry.name")},
				Run: acrLoginRun(img, str("registry.name"))})
		} else if ecr {
			publish.Steps = append(publish.Steps, Step{ID: "registry-login", Name: "Log in to Amazon ECR", Kind: StepRegistryLogin,
				With: map[string]string{"login": "ecr"}})
		} else if p.RegistryLogin == "github-token" {
			// GitHub Container Registry from GitHub Actions: the job's own
			// GITHUB_TOKEN with packages: write, so no robot token is stored.
			publish.Env = append(publish.Env, EnvVar{Name: ev("REGISTRY"), Value: p.RegistryHost})
			publish.Permissions = append(publish.Permissions, "packages:write")
			publish.Steps = append(publish.Steps, Step{ID: "registry-login", Name: "Log in to GitHub Container Registry (job token)", Kind: StepRegistryLogin,
				With: map[string]string{"login": "github-token", "host": p.RegistryHost}})
		} else if p.RegistryLogin == "gitlab-job-token" {
			// GitLab container registry from GitLab CI/CD: the job's own
			// CI_JOB_TOKEN, so no registry token is stored.
			publish.Env = append(publish.Env, EnvVar{Name: ev("REGISTRY"), Value: p.RegistryHost})
			publish.Steps = append(publish.Steps, Step{ID: "registry-login", Name: "Log in to GitLab container registry (job token)", Kind: StepRegistryLogin,
				With: map[string]string{"login": "gitlab-job-token", "host": p.RegistryHost}})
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
			publish.Env = append(publish.Env, EnvVar{Name: ev("REGISTRY"), Value: p.RegistryHost, Var: p.RegistryHostVar})
			publish.Steps = append(publish.Steps, Step{ID: "registry-login", Name: "Log in to " + p.Registry + " (robot account)", Kind: StepRegistryLogin,
				With: map[string]string{"login": "basic", "host": p.RegistryHost, "host_var": p.RegistryHostVar, "username_var": userVar, "password_secret": passSecret}})
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s login uses a long-lived robot account token (CI secret %s), not OIDC: limit it to push on %s, set an expiry and rotate it.", p.Registry, passSecret, repo))
		}
		publish.Steps = append(publish.Steps, []Step{
			{ID: "push", Name: "Push image", Kind: StepRun, Run: strings.Join([]string{
				`docker load --input image.tar`,
				`ref="$` + ev("REGISTRY") + `/$` + ev("REPOSITORY") + `:$` + ev("COMMIT") + `"`,
				`docker tag "$` + ev("IMAGE") + `:$` + ev("COMMIT") + `" "$ref"`,
				`docker push "$ref"`,
				`# Read the digest back from the registry: local image IDs can differ from what was pushed.`,
				`digest=$(docker buildx imagetools inspect "$ref" --format '{{.Manifest.Digest}}')`,
				`echo "$` + ev("REGISTRY") + `/$` + ev("REPOSITORY") + `@$digest" > image-ref.txt`,
				`echo "Published $(cat image-ref.txt)"`,
			}, "\n")},
		}...)
		if sign {
			cfgPath := "/work/" + brand.Dir + "/cosign-signing-config.json"
			publish.Steps = append([]Step{{ID: "checkout", Name: "Check out signing config", Kind: StepCheckout}}, publish.Steps...)
			publish.Permissions = append([]string{"contents:read"}, publish.Permissions...)
			if azure || gcp {
				publish.Steps = append(publish.Steps, refreshLogin(stepByID(publish, "cloud-login")))
			}
			publish.Steps = append(publish.Steps, Step{ID: "sign", Name: "Sign image (Cosign, " + keyName + ")", Kind: StepRun, Tool: "cosign",
				Run: cosignRun("sign --yes --key " + kmsURI + " --signing-config " + cfgPath + ` "$(cat image-ref.txt)"`)})
			if sbom {
				publish.Steps = append(publish.Steps, Step{ID: "attest-sbom", Name: "Attest SBOM (Cosign)", Kind: StepRun, Tool: "cosign",
					Run: cosignRun("attest --yes --key "+kmsURI+" --signing-config "+cfgPath+` \`,
						`--type spdxjson --predicate /work/sbom.spdx.json "$(cat image-ref.txt)"`)})
			}
		}
		p.Jobs = []Job{build, scan, image, publish}
	}
	deploying := sel.Deploy != nil && sel.Deploy.ID != NoModule
	var deployIdentities []Identity
	if deploying {
		deployIdentities = c.planDeploy(p, cfg, sel, p.Jobs[len(p.Jobs)-1], img)
	}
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
		for _, j := range p.jobRefs() {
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
		p.Warnings = append(p.Warnings, "Mirror login needs CI secrets, which "+p.Terms.Change+"s from forks do not get: they cannot pull through the mirror.")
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
	for _, j := range p.jobRefs() {
		for si := range j.Steps {
			if s := &j.Steps[si]; s.Tool != "" {
				s.ToolVersion = c.Tools.Images[s.Tool].Tag
			}
		}
	}

	var perms []string
	if p.Zip && p.CD.Blob {
		cd := p.CD
		perms = append(perms, "Storage Blob Data Contributor on the containers "+cd.CandidateBucket+" and "+cd.ReleaseBucket+" of "+cd.accountText()+" only")
	} else if p.Zip && p.CD.GCS {
		cd := p.CD
		perms = append(perms, "Storage Object User (roles/storage.objectUser) on the buckets "+bucketText(cd.CandidateBucket, cd.CandidateBucketVar)+" and "+bucketText(cd.ReleaseBucket, cd.ReleaseBucketVar)+" only")
	} else if p.Zip {
		cd := p.CD
		perms = append(perms, "S3 write of "+cd.PackagePrefix+"/* in "+bucketText(cd.CandidateBucket, cd.CandidateBucketVar)+" and "+bucketText(cd.ReleaseBucket, cd.ReleaseBucketVar)+
			", S3 read of "+cd.PackagePrefix+"/* in the candidate bucket")
	} else if gar && deploying {
		perms = append(perms, "Artifact Registry Writer (roles/artifactregistry.writer) on the registry repositories "+strings.SplitN(p.CandidateRepository, "/", 2)[0]+" and "+strings.SplitN(repo, "/", 2)[0]+" only, in "+p.RegistryHost)
	} else if gar {
		perms = append(perms, "Artifact Registry Writer (roles/artifactregistry.writer) on the registry repository "+strings.SplitN(repo, "/", 2)[0]+" only, in "+p.RegistryHost)
	} else if acr && deploying {
		perms = append(perms, "Container Registry Repository Writer on repositories "+repo+"-candidate and "+repo+" only (ABAC condition), in "+p.RegistryHost)
	} else if acr {
		perms = append(perms, "Container Registry Repository Writer on repository "+repo+" only (ABAC condition), in "+p.RegistryHost)
	} else if ecr && deploying {
		perms = append(perms, "ecr:GetAuthorizationToken", "ECR push to repositories "+repo+"-candidate and "+repo)
	} else if ecr {
		perms = append(perms, "ecr:GetAuthorizationToken", "ECR push to repository "+repo)
	}
	if sign {
		if gcp {
			perms = append(perms, "Cloud KMS CryptoKey Signer and Public Key Viewer (roles/cloudkms.signer, roles/cloudkms.publicKeyViewer) on the key "+strings.SplitN(str("cloud.kms_key"), "/cryptoKeyVersions/", 2)[0]+" only")
		} else if azure {
			perms = append(perms, "Key Vault Crypto User on the key "+str("cloud.signing_key")+" in "+str("cloud.key_vault")+" only")
		} else {
			perms = append(perms, "kms:Sign, kms:GetPublicKey on "+str("cloud.kms_key_alias"))
		}
	}
	if sel.Deploy != nil && sel.Deploy.ID == "vmss" {
		perms = append(perms,
			"Virtual Machine Contributor and Network Contributor (join the subnet) in the bake resource group in "+ev("BAKE_RESOURCE_GROUP")+"; Network Contributor on the subnet in "+ev("BAKE_SUBNET")+" (join only)",
			"Managed Identity Operator on the bake identity in "+ev("BAKE_IDENTITY")+" only, to attach it to the bake VM",
			"Contributor on the gallery image definition in "+ev("GALLERY_IMAGE")+" only, to add image versions")
	}
	if sel.Deploy != nil && sel.Deploy.ID == "mig" {
		perms = append(perms,
			"Compute Instance Admin (v1) and Compute Storage Admin (roles/compute.instanceAdmin.v1, roles/compute.storageAdmin) in the image project (of "+ev("IMAGE_FAMILY")+"), to run the bake VM and make images",
			"Compute Network User (roles/compute.networkUser) on the subnet in "+ev("BAKE_SUBNET")+" only",
			"Service Account User (roles/iam.serviceAccountUser) on the bake service account in "+ev("BAKE_SERVICE_ACCOUNT")+" only, to attach it to the bake VM")
	}
	if sel.Deploy != nil && sel.Deploy.ID == "ec2-asg" {
		perms = append(perms,
			"EC2 bake: run one tagged instance in the bake subnet, stop, image and terminate it; tag and share the AMIs it makes",
			"SSM: run AWS-RunShellScript on the tagged bake instance only; iam:PassRole on the bake instance profile's role only",
			"KMS: use the AMI key for EBS (through EC2 only)")
	}
	if cloudAccess {
		trust := fmt.Sprintf("OIDC: %s, branch %s only", ciRepoText(str("ci.repository"), sel.CI.OIDC), p.DefaultBranch)
		if sel.CI.CloudConnections {
			trust = fmt.Sprintf("OIDC: %s, service connection %s only (branch control: %s)", ciRepoText(str("ci.repository"), sel.CI.OIDC), cloudConnectionFor(cloud, ""), p.DefaultBranch)
		}
		p.Identities = []Identity{{
			Name: "ci-push", Cloud: map[string]string{"azure": "Azure managed identity", "gcp": "Google Cloud service account", "aws": "AWS IAM role"}[cloud],
			Trust:       trust,
			Permissions: perms, UsedBy: "publish",
		}}
		if deploying {
			p.Identities[0].UsedBy = map[bool]string{true: "upload-candidate", false: "push-candidate"}[p.Zip] + ", promote"
			if sel.Deploy.ID == "ec2-asg" || sel.Deploy.ID == "vmss" || sel.Deploy.ID == "mig" {
				p.Identities[0].UsedBy = "upload-candidate, bake, promote"
			}
		}
	}
	p.Identities = append(p.Identities, deployIdentities...)
	if o := sel.CI.OIDC; o != nil {
		for i := range p.Identities {
			id := &p.Identities[i]
			if id.Environment != "" {
				id.Subject = oidcSubject(cfg, o, o.EnvironmentSubject, id.Environment)
			} else {
				id.Subject = oidcSubject(cfg, o, o.Subject, "")
			}
		}
	}
	where := p.Registry
	if p.RegistryHost != "" {
		where += " (" + p.RegistryHost + ")"
	} else if p.RegistryHostVar != "" {
		where += " (host in " + p.RegistryHostVar + ")"
	}
	if p.CIRepositoryBlank && cloudAccess {
		p.Warnings = append(p.Warnings, sel.CI.OIDC.RepositoryHint+" not set: the role's trust policy in "+brand.Dir+"/aws-permissions.md shows "+sel.CI.OIDC.placeholder()+" to fill in. Set it in the settings to fill it in for you.")
	}
	if p.RegistryHostVar != "" && str("mirror.login") == "basic" && len(p.Mirrors) > 0 {
		p.Warnings = append(p.Warnings, "The registry host is set in "+p.RegistryHostVar+": if it is the same host as the mirror, the publish job's registry account also needs pull on the mirror projects.")
	}
	if p.Zip && p.CD.Blob {
		cd := p.CD
		acct := orDefault(cd.StorageAccount, "$"+cd.StorageAccountVar)
		p.Artifacts = append([]Artifact{
			{"Candidate package", fmt.Sprintf("https://%s.blob.core.windows.net/%s/%s/<sha256>/package.zip, deployed to %s; not signed", acct, cd.CandidateBucket, cd.PackagePrefix, cd.First().Title)},
			{"Release package", fmt.Sprintf("the same bytes in https://%s.blob.core.windows.net/%s/%s/<sha256>/, with signature and SBOM attestation beside it; deployed to %s by CD", acct, cd.ReleaseBucket, cd.PackagePrefix, cd.LaterTitles("and"))},
		}, p.Artifacts...)
	} else if p.Zip {
		cd := p.CD
		scheme := map[bool]string{true: "gs", false: "s3"}[cd.GCS]
		p.Artifacts = append([]Artifact{
			{"Candidate package", fmt.Sprintf(scheme+"://%s/%s/<sha256>/package.zip, deployed to %s; not signed", orDefault(cd.CandidateBucket, "$"+cd.CandidateBucketVar), cd.PackagePrefix, cd.First().Title)},
			{"Release package", fmt.Sprintf("the same bytes in "+scheme+"://%s/%s/<sha256>/, with signature and SBOM attestation beside it; deployed to %s by CD", orDefault(cd.ReleaseBucket, "$"+cd.ReleaseBucketVar), cd.PackagePrefix, cd.LaterTitles("and"))},
		}, p.Artifacts...)
	} else if deploying {
		candidateText := repo + "-candidate"
		if gar {
			candidateText = p.CandidateRepository
		}
		p.Artifacts = append([]Artifact{
			{"Candidate image", fmt.Sprintf("%s in %s, deployed to %s by digest; not signed", candidateText, where, p.CD.First().Title)},
			{"Release image", fmt.Sprintf("%s in %s: the same digest, copied after %s passed; deployed to %s by CD", repo, where, p.CD.First().Title, p.CD.LaterTitles("and"))},
		}, p.Artifacts...)
		if cd := p.CD; cd.IsGitOps() {
			var branches []string
			for _, e := range cd.Environments {
				branches = append(branches, e.Branch)
			}
			p.Artifacts = append(p.Artifacts, Artifact{"Deploy branches",
				fmt.Sprintf("%s in this repository: the rendered manifests of each deploy, one commit each; %s applies them", strings.Join(branches, ", "), cd.GitOpsTitle)})
		}
	} else {
		p.Artifacts = append([]Artifact{{"Container image", fmt.Sprintf("%s in %s, referenced by digest", repo, where)}}, p.Artifacts...)
	}
	if sign {
		p.Artifacts = append(p.Artifacts, Artifact{"Signature", "Cosign, key in " + signingKeyText(cfg, cloud) + ", no public transparency log"})
	}

	if !enforce {
		p.Warnings = append(p.Warnings, "Gate mode is warn: findings are reported but do not fail the build.")
	}
	if str("security.sast") == "none" {
		p.Warnings = append(p.Warnings, "SAST is disabled.")
	}
	if !sign && !p.Zip {
		p.Warnings = append(p.Warnings, "Image signing is disabled: CD cannot verify image origin.")
	}
	if n := c.Tools.unpinnedActions(); n > 0 {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%d GitHub Actions are pinned by tag, not commit SHA (see tools.yaml).", n))
	}
	return p, nil
}

// jobRefs points at every CI and CD job, for changes that apply to both.
func (p *Pipeline) jobRefs() []*Job {
	var out []*Job
	for i := range p.Jobs {
		out = append(out, &p.Jobs[i])
	}
	if p.CD != nil {
		for i := range p.CD.Jobs {
			out = append(out, &p.CD.Jobs[i])
		}
	}
	return out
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
	t := m.Toolchain
	if t == nil || m.Runtime == "" || t.Label == "" || t.Version == "" || len(t.Check) == 0 || t.Setup == nil || t.Cache == nil {
		return Runtime{}, fmt.Errorf("language %s: runtime and toolchain (label, version, check, setup, cache) are required", m.ID)
	}
	x := func(s string) string { return expandConfigRefs(s, cfg) }
	rt := Runtime{Name: m.Runtime, Label: t.Label, Version: x(t.Version), Check: t.Check, Dependabot: t.Dependabot, Notes: t.Notes,
		SetupAction: t.Setup.Action, CacheID: t.Cache.ID, CachePath: t.Cache.Path, CacheEnv: t.Cache.Env,
		CacheKey: t.Cache.Key, CacheAzureKey: t.Cache.AzureKey}
	for _, w := range t.Setup.With {
		rt.SetupWith = append(rt.SetupWith, NameVal{w.Name, x(w.Value)})
	}
	rt.Notes = nil
	for _, n := range t.Notes {
		rt.Notes = append(rt.Notes, x(n))
	}
	if rt.CacheAzureKey == "" {
		rt.CacheAzureKey = strings.Join(rt.CacheKey, " | ")
	}
	return rt, nil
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
// ev names an environment variable that the generated steps set and read,
// with the brand prefix (CI variables the team sets use the same prefix).
func ev(name string) string { return brand.VarPrefix + "_" + name }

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

// oidcSubject expands a CI module's OIDC subject template. A blank CI
// repository shows as <owner>/<name> for whoever creates the role to fill in.
func oidcSubject(cfg map[string]any, o *OIDCSpec, tmpl, env string) string {
	sub := deepCopy(cfg).(map[string]any)
	ci, _ := sub["ci"].(map[string]any)
	if ci == nil {
		ci = map[string]any{}
		sub["ci"] = ci
	}
	if s, _ := ci[o.RepositoryKey].(string); s == "" && o.RepositoryKey != "" {
		ci[o.RepositoryKey] = o.placeholder()
	}
	o.subjectRepository(ci)
	sub["environment"] = env
	return expandConfigRefs(tmpl, sub)
}

// subjectRepository writes the repository as a token subject names it:
// owner@owner_id/name@repo_id when the CI settings hold the numeric IDs
// (GitHub's immutable subjects), otherwise unchanged.
func (o *OIDCSpec) subjectRepository(ci map[string]any) {
	if o == nil || o.ImmutableIDsKey == "" || o.RepositoryKey == "" {
		return
	}
	ids, _ := ci[o.ImmutableIDsKey].(string)
	repo, _ := ci[o.RepositoryKey].(string)
	ownerID, repoID, ok := strings.Cut(ids, "/")
	owner, name, ok2 := strings.Cut(repo, "/")
	if !ok || !ok2 || ownerID == "" || repoID == "" {
		return
	}
	ci[o.RepositoryKey] = owner + "@" + ownerID + "/" + name + "@" + repoID
}

// ciRepoText names the trusted CI repository, or says it is still to be filled in.
func ciRepoText(repo string, o *OIDCSpec) string {
	if repo != "" {
		return repo
	}
	return o.placeholder() + " (to fill in)"
}

// placeholder is what a blank CI repository shows, e.g. <owner>/<name>.
func (o *OIDCSpec) placeholder() string {
	if o == nil || o.RepositoryPlaceholder == "" {
		return "<owner>/<name>"
	}
	return o.RepositoryPlaceholder
}

// checkovFramework is ",<framework>" for the CI system's own files, or ""
// when Checkov has no rules for them (checkov_framework: none).
func checkovFramework(m *Module) string {
	switch m.CheckovFramework {
	case "":
		return ",github_actions"
	case "none":
		return ""
	}
	return "," + m.CheckovFramework
}

// termsOf fills a CI module's terms, defaulting to the GitHub Actions words.
func termsOf(m *Module) Terms {
	t := m.Terms
	def := func(v *string, d string) {
		if *v == "" {
			*v = d
		}
	}
	def(&t.Platform, "GitHub")
	def(&t.Environment, "GitHub environment")
	def(&t.Approval, "required reviewers")
	def(&t.Change, "pull request")
	def(&t.CDRun, "a separate workflow: after a successful CI run on a push to {{branch}}, or by hand")
	return t
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
