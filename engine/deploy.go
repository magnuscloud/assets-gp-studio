package engine

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// Deploy layout (SPEC decisions log, 2026-12-05 and 2026-12-06), for the
// default environments dev, int and prod (deploy.environments, in order):
//
//	CI, default branch: push candidate -> deploy the first environment (DEV)
//	                    + smoke test -> promote (copy the same digest to
//	                    release, sign, attest SBOM)
//	CD, separate:       release ref -> each later environment in turn (INT,
//	                    PROD), each verifying the signature before it deploys.
//
// Every environment that needs cloud access has its own deploy role, trusted
// only for that GitHub environment, so CI never holds access to the later
// environments. The target infrastructure already exists; deploys only
// change the image.
//
// Targets:
//   - ecs: the deploy job registers a task definition revision with the new
//     image and updates the service (each role may update its one service).
//   - kubernetes: GitOps. The deploy job renders the environment's Kustomize
//     overlay with the image pinned by digest and commits the result to the
//     deploy branch gpstudio-deploy/<env>, using the run's own repository
//     token. Argo CD or Flux applies it and reports back as a commit status.
//     The pipeline never holds cluster credentials; the first environment
//     needs no cloud role at all, and the later ones' roles only read the
//     release repository to verify signatures.

// deployEnv is one entry of deploy.environments.
type deployEnv struct {
	name, title, pipeline string
	approval              bool
}

// deployEnvironments reads deploy.environments (schema defaults applied):
// the first is deployed from CI, the rest from CD.
func deployEnvironments(cfg map[string]any) []deployEnv {
	list, _ := lookup(cfg, "deploy.environments").([]any)
	var out []deployEnv
	for i, item := range list {
		m, _ := item.(map[string]any)
		name, _ := m["name"].(string)
		approval, _ := m["approval"].(bool)
		pipeline := "CD"
		if i == 0 {
			pipeline = "CI"
		}
		out = append(out, deployEnv{name, strings.ToUpper(name), pipeline, approval})
	}
	return out
}

// checkEnvironments reports what the schema cannot: duplicate names.
func checkEnvironments(cfg map[string]any) error {
	seen := map[string]int{}
	var probs []Problem
	for i, e := range deployEnvironments(cfg) {
		if j, dup := seen[e.name]; dup {
			probs = append(probs, Problem{fmt.Sprintf("deploy.environments.%d.name", i),
				fmt.Sprintf("%s is already environment %d: each environment needs its own name", e.name, j+1)})
		}
		seen[e.name] = i
	}
	if probs != nil {
		return &ConfigError{probs}
	}
	return nil
}

// planDeploy turns the publish job into push-candidate, deploy-dev and
// promote, and builds the CD pipeline. It returns the deploy identities,
// which follow the CI identity.
func (c *Catalog) planDeploy(p *Pipeline, cfg map[string]any, sel Selection, publish Job, img func(string) string) []Identity {
	str := func(k string) string { s, _ := lookup(cfg, k).(string); return s }
	sbom, _ := lookup(cfg, "security.sbom").(bool)
	region := str("cloud.region")
	envs := deployEnvironments(cfg)
	first := envs[0]
	roleVar, clusterVar, serviceVar, urlVar := ev("AWS_DEPLOY_ROLE_ARN"), ev("ECS_CLUSTER"), ev("ECS_SERVICE"), ev("BASE_URL")
	azure, gcp, cloud := p.Azure, p.GCP, p.CloudID
	if azure {
		roleVar = ev("AZURE_CLIENT_ID")
	}
	if gcp {
		roleVar = ev("GCP_SERVICE_ACCOUNT")
	}
	appIDVar, appKeySecret := ev("DEPLOY_APP_CLIENT_ID"), ev("DEPLOY_APP_PRIVATE_KEY")
	script := func(name string) string { return brand.Dir + "/deploy/" + name }

	cd := &CD{
		Target:       ref(sel.Deploy),
		Workflow:     brand.Name + " CI",
		SmokePath:    str("deploy.smoke_path"),
		SmokeCommand: str("deploy.smoke_command"),
	}
	gitops := sel.Deploy.ID == "kubernetes"
	if gitops {
		cd.GitOps = str("deploy.gitops")
		cd.GitOpsTitle = map[string]string{"argocd": "Argo CD", "flux": "Flux"}[cd.GitOps]
		cd.ManifestsDir = str("deploy.manifests_dir")
		cd.ImageName = orDefault(str("deploy.image_name"), p.Project)
		cd.Namespace = orDefault(str("deploy.namespace"), p.Project)
		cd.Port, _ = strconv.Atoi(fmt.Sprint(lookup(cfg, "deploy.port")))
		cd.SyncStatus, _ = lookup(cfg, "deploy.sync_status").(bool)
		cd.LockBranches, _ = lookup(cfg, "deploy.lock_branches").(bool)
		if sel.CI.ID != "github-actions" {
			// Both rest on GitHub: the deploy App's token, and the commit
			// statuses Argo CD and Flux report. Elsewhere the deploy branches
			// are protected by the CI host's own rules (kubernetes-setup.md)
			// and the smoke test is the health check.
			if cd.SyncStatus {
				p.Warnings = append(p.Warnings, "deploy.sync_status: waiting for "+cd.GitOpsTitle+" to report healthy needs GitHub commit statuses; with "+sel.CI.Title+" the deploy jobs go straight to the smoke test, so give it time to sync (see "+brand.Dir+"/kubernetes-setup.md).")
			}
			cd.SyncStatus, cd.LockBranches = false, false
		}
		cd.CI = sel.CI.ID
		cd.BranchPrefix = brand.Command + "-deploy/"
		cd.RepoURL = gitopsRepoURL(sel.CI.ID, str("ci.repository"), str("ci.gitlab_url"))
		cd.ToolRefs = map[string]string{"kustomize": img("kustomize")}
		if cd.SyncStatus {
			cd.ToolRefs["jq"] = img("jq")
		}
	} else {
		cd.Container = orDefault(str("deploy.container"), p.Project)
		if sel.Deploy.ID == "cloud-run" {
			cd.Container = str("deploy.container") // blank: a single-container service
		}
		cd.Slot = str("deploy.slot")
		if sel.Deploy.ID == "lambda-image" {
			cd.Alias = str("deploy.alias")
			cd.Handler = orDefault(str("deploy.handler"), lambdaHandlers[sel.Language.Runtime])
		}
		cd.ToolRefs = map[string]string{"awscli": img("awscli"), "jq": img("jq")}
		if azure {
			cd.ToolRefs = map[string]string{"azcli": img("azcli")}
		}
		if gcp {
			cd.ToolRefs = map[string]string{"gcloud": img("gcloud")}
		}
	}
	cd.Input, cd.Noun, cd.Example, cd.RefVar, cd.What = "image", "release image", "<registry>/"+p.Repository+"@sha256:<digest>", ev("IMAGE_REF"), "image"
	zip := p.Zip
	asg := sel.Deploy.ID == "ec2-asg"
	vmss := sel.Deploy.ID == "vmss"
	mig := sel.Deploy.ID == "mig"
	if zip {
		zipBuckets(p, cd, cfg)
		cd.Input, cd.Noun, cd.RefVar = "package", "release package", ev("PACKAGE_REF")
		cd.Example = "s3://" + orDefault(cd.ReleaseBucket, "<release bucket>") + "/" + cd.PackagePrefix + "/<sha256>/package.zip"
		if cd.Blob {
			cd.Example = "https://" + orDefault(cd.StorageAccount, "<account>") + ".blob.core.windows.net/" + cd.ReleaseBucket + "/" + cd.PackagePrefix + "/<sha256>/package.zip"
			cd.Slot = str("deploy.slot")
		}
		if cd.GCS {
			cd.Example = "gs://" + orDefault(cd.ReleaseBucket, "<release bucket>") + "/" + cd.PackagePrefix + "/<sha256>/package.zip"
		}
		cd.Alias = str("deploy.alias")
		cd.CacheControl = str("deploy.cache_control")
		if vmss {
			cd.BaseImage = str("deploy.base_image")
			cd.BakeInstanceType = str("deploy.vm_size")
			p.Variables = append(p.Variables,
				Variable{ev("BAKE_RESOURCE_GROUP"), "Resource group for the temporary bake VM (CI subscription, in the subnet's region); the CI identity may create and delete VMs there."},
				Variable{ev("BAKE_SUBNET"), "Resource ID of the bake VM's subnet: outbound HTTPS to Azure Storage, no inbound rules needed."},
				Variable{ev("BAKE_IDENTITY"), "Resource ID of the bake VM's user-assigned managed identity: Storage Blob Data Reader on the candidate container only."},
				Variable{ev("GALLERY_IMAGE"), "Resource ID of the Azure Compute Gallery image definition the bake adds versions to (generalized Linux)."})
		}
		if mig {
			cd.BaseImage = str("deploy.base_image")
			cd.BakeInstanceType = str("deploy.machine_type")
			p.Variables = append(p.Variables,
				Variable{ev("BAKE_ZONE"), "Zone of the temporary bake VM (CI project, in the subnet's region), e.g. europe-west1-b; the CI service account may create and delete VMs there."},
				Variable{ev("BAKE_SUBNET"), "Resource name of the bake VM's subnet, projects/<project>/regions/<region>/subnetworks/<name>: Private Google Access on (the VM has no external IP), no inbound firewall rules needed."},
				Variable{ev("BAKE_SERVICE_ACCOUNT"), "Email of the bake VM's service account: Storage Object Viewer on the candidate bucket only."},
				Variable{ev("IMAGE_FAMILY"), "Image family the bake adds images to, projects/<project>/global/images/family/<family>; the bake VM runs in that project."})
		}
		if sel.Deploy.ID == "ec2" || asg || vmss || mig {
			cd.Service = orDefault(str("deploy.service"), p.Project)
			cd.InstallDir = orDefault(str("deploy.install_dir"), "/opt/"+p.Project)
		}
		if asg {
			cd.BaseAMI = str("deploy.base_ami")
			cd.BakeInstanceType = str("deploy.instance_type")
			p.Variables = append(p.Variables,
				Variable{ev("BAKE_SUBNET"), "Subnet for the temporary bake instance (CI account): outbound HTTPS to SSM and S3, or VPC endpoints for them."},
				Variable{ev("BAKE_INSTANCE_PROFILE"), "Instance profile of the bake instance: AmazonSSMManagedInstanceCore and S3 read of the candidate packages only."},
				Variable{ev("AMI_KMS_KEY"), "ARN of the KMS key that encrypts the AMIs; its key policy lets the later accounts use it."},
				Variable{ev("AMI_SHARE_ACCOUNTS"), "AWS account IDs of the later environments, separated by spaces or commas; promote shares each released AMI with them. Empty if they are all this account."})
		}
		cd.What = "package"
		cd.ToolRefs = map[string]string{"awscli": img("awscli")}
		if azure {
			cd.ToolRefs = map[string]string{"azcli": img("azcli")}
		}
		if gcp {
			cd.ToolRefs = map[string]string{"gcloud": img("gcloud"), "jq": img("jq")}
		}
	}
	cd.InputHelp = "a " + cd.Noun + " pinned by digest, " + cd.Example
	if zip {
		cd.InputHelp = "a " + cd.Noun + " in S3, " + cd.Example
		if cd.Blob {
			cd.InputHelp = "a " + cd.Noun + " in Blob Storage, " + cd.Example
		} else if cd.GCS {
			cd.InputHelp = "a " + cd.Noun + " in Cloud Storage, " + cd.Example
		}
	}
	p.CD = cd

	// Publish job steps, by id, to reuse in the new jobs.
	step := map[string]Step{}
	for _, s := range publish.Steps {
		step[s.ID] = s
	}
	ciLogin := []Step{step["cloud-login"], step["registry-login"]}
	candidateJob := "push-candidate"
	if zip {
		candidateJob = "upload-candidate"
	}

	// 1. Push the scanned image to the candidate repository. Not signed:
	// only images that pass DEV are signed, when they are promoted.
	pushCandidate := Job{
		ID: "push-candidate", Name: "Push candidate", Purpose: "Push the scanned image to the candidate repository",
		Needs: []string{"image"}, PublishOnly: true,
		Permissions: []string{"id-token:write"}, Identity: publish.Identity,
		Env:     []EnvVar{{Name: "AWS_REGION", Value: region}, {Name: ev("REPOSITORY"), Value: p.CandidateRepository}},
		Outputs: []JobOutput{{Name: "ref", Step: "push"}},
		Steps: append(append([]Step{step["download"]}, ciLogin...), Step{
			ID: "push", Name: "Push candidate image", Kind: StepRun, Output: "candidate-ref.txt", OutputName: "ref",
			Run: strings.Join([]string{
				`docker load --input image.tar`,
				`ref="$` + ev("REGISTRY") + `/$` + ev("REPOSITORY") + `:$` + ev("COMMIT") + `"`,
				`docker tag "$` + ev("IMAGE") + `:$` + ev("COMMIT") + `" "$ref"`,
				`docker push "$ref"`,
				`# Read the digest back from the registry: local image IDs can differ from what was pushed.`,
				`digest=$(docker buildx imagetools inspect "$ref" --format '{{.Manifest.Digest}}')`,
				`echo "$` + ev("REGISTRY") + `/$` + ev("REPOSITORY") + `@$digest" > candidate-ref.txt`,
				`echo "Candidate $(cat candidate-ref.txt)"`,
			}, "\n"),
		}),
	}

	// Deploy job for one environment: verify (CD only), deploy, smoke test.
	// needsRole: the environment's deploy job assumes a cloud role. ECS
	// always (it changes the service); GitOps only to verify signatures.
	needsRole := func(verify bool) bool { return !gitops || verify }
	lambdaVar := ev("LAMBDA_FUNCTION")
	appVar := ev("CONTAINER_APP")
	runVar := ev("CLOUD_RUN_SERVICE")
	vmssVar := ev("VMSS")
	migVar := ev("MIG")
	funcVar := ev("FUNCTION_APP")
	webVar := ev("WEB_APP")
	ec2Var := ev("EC2_TARGET_TAG")
	ltVar, asgVar := ev("LAUNCH_TEMPLATE"), ev("ASG_NAME")
	siteBucketVar, cdnVar := ev("SITE_BUCKET"), ev("CLOUDFRONT_DISTRIBUTION")
	// locked: the environment's deploy branch only takes pushes from the
	// deploy GitHub App, whose key only approved jobs of that environment get.
	locked := func(e deployEnv) bool { return gitops && cd.LockBranches && e.approval }
	deployJob := func(e deployEnv, verify bool, needs []string, refFrom string) Job {
		env, title := e.name, e.title
		j := Job{
			ID: "deploy-" + env, Name: "Deploy to " + title, Purpose: "Deploy the image by digest to " + title + " and smoke test it",
			Needs: needs, PublishOnly: !verify, Environment: env,
			Env: []EnvVar{{Name: cd.RefVar, Output: refFrom}},
		}
		if zip {
			j.Purpose = "Deploy the package to " + title + " and smoke test it"
		}
		checkout := Step{ID: "checkout", Name: "Check out deploy scripts", Kind: StepCheckout}
		if gitops {
			j.Purpose = "Render " + title + "'s manifests with the image pinned by digest, commit them to " + cd.BranchPrefix + env + ", wait for " + cd.GitOpsTitle + ", smoke test"
			// contents:write: push the deploy branch. The token is handed to the
			// push step only; the checkout does not keep it. A locked branch is
			// pushed with the deploy App's token instead, so the run's own
			// token only reads.
			j.Permissions = []string{"contents:write"}
			if locked(e) {
				j.Permissions = []string{"contents:read"}
			}
			if cd.SyncStatus {
				j.Permissions = append(j.Permissions, "statuses:read")
			}
			checkout.Name = "Check out manifests and deploy scripts"
			if verify {
				// The manifests of the commit CI built and tested in DEV.
				checkout.Name = "Check out manifests and deploy scripts (the commit CI built)"
				if sel.CI.ID == "github-actions" {
					// CD is a separate workflow there; elsewhere CD runs in the
					// pipeline of the commit CI built, so its checkout is that commit.
					checkout.With = map[string]string{"ref_output": "release.commit"}
				}
			}
		}
		j.Steps = []Step{checkout}
		if needsRole(verify) {
			j.Permissions = append(j.Permissions, "id-token:write")
			if !gitops {
				j.Permissions = append([]string{"contents:read"}, j.Permissions...)
			}
			j.Identity = "deploy-" + env
			loginName := "Log in to AWS as the " + title + " deploy role (OIDC, no stored keys)"
			if gitops {
				loginName = "Log in to AWS as the " + title + " deploy role (OIDC; release pull only, to verify the signature)"
			}
			if gcp {
				loginName = "Log in to Google Cloud as the " + title + " deploy service account (OIDC, no stored keys)"
				if gitops {
					loginName = "Log in to Google Cloud as the " + title + " deploy service account (OIDC; release pull only, to verify the signature)"
				}
			} else if azure {
				loginName = "Log in to Azure as the " + title + " deploy identity (OIDC, no stored secrets)"
				if gitops {
					loginName = "Log in to Azure as the " + title + " deploy identity (OIDC; release pull only, to verify the signature)"
				}
			} else {
				j.Env = append([]EnvVar{{Name: "AWS_REGION", Value: region}}, j.Env...)
			}
			j.Steps = append(j.Steps, cloudLogin(cfg, cloud, loginName, roleVar, env, cloudConnectionFor(cloud, env)))
		}
		switch {
		case sel.Deploy.ID == "lambda" || sel.Deploy.ID == "lambda-image":
			j.Env = append(j.Env, EnvVar{Name: lambdaVar, Var: lambdaVar})
		case sel.Deploy.ID == "ec2":
			j.Env = append(j.Env, EnvVar{Name: ec2Var, Var: ec2Var})
		case asg:
			j.Env = append(j.Env, EnvVar{Name: ltVar, Var: ltVar}, EnvVar{Name: asgVar, Var: asgVar})
			if !verify {
				j.Env = append(j.Env, EnvVar{Name: ev("AMI_ID"), Output: "bake.ami"})
			}
		case sel.Deploy.ID == "static-site":
			j.Env = append(j.Env, EnvVar{Name: siteBucketVar, Var: siteBucketVar}, EnvVar{Name: cdnVar, Var: cdnVar})
		case sel.Deploy.ID == "container-apps":
			j.Env = append(j.Env, EnvVar{Name: appVar, Var: appVar})
		case sel.Deploy.ID == "cloud-run":
			j.Env = append(j.Env, EnvVar{Name: runVar, Var: runVar})
		case sel.Deploy.ID == "functions":
			j.Env = append(j.Env, EnvVar{Name: funcVar, Var: funcVar})
		case sel.Deploy.ID == "app-service" || sel.Deploy.ID == "app-service-zip":
			j.Env = append(j.Env, EnvVar{Name: webVar, Var: webVar})
		case vmss || mig:
			j.Env = append(j.Env, map[bool]EnvVar{true: {Name: migVar, Var: migVar}, false: {Name: vmssVar, Var: vmssVar}}[mig])
			if !verify {
				j.Env = append(j.Env, EnvVar{Name: ev("IMAGE_ID"), Output: "bake.image"})
			}
		case !gitops:
			j.Env = append(j.Env, EnvVar{Name: clusterVar, Var: clusterVar}, EnvVar{Name: serviceVar, Var: serviceVar})
		}
		if cd.SmokePath != "" {
			j.Env = append(j.Env, EnvVar{Name: urlVar, Var: urlVar})
		}
		if verify && cd.ObjStore() {
			j.Env = append(j.Env, cd.storeEnv(true)...)
			j.Steps = append(j.Steps, zipVerifySteps(cd, first.title, title, img, sbom)...)
			if vmss || mig {
				j.Steps = append(j.Steps, imageVerifySteps(cd, title, img)...)
			}
		} else if cd.ObjStore() && !vmss && !mig {
			// The first environment deploys the candidate: fetch it to push it.
			j.Env = append(j.Env, cd.storeEnv(false)...)
			j.Steps = append(j.Steps, blobDownload(cd, cd.RefVar, "package.zip", img))
		} else if verify && zip {
			j.Env = append(j.Env, s3Env(ev("RELEASE_BUCKET"), cd.ReleaseBucket, cd.ReleaseBucketVar))
			j.Steps = append(j.Steps, zipVerifySteps(cd, first.title, title, img, sbom)...)
			if asg {
				j.Steps = append(j.Steps, amiVerifySteps(title, region, img)...)
			}
		} else if verify {
			keyPath := "/work/" + brand.Dir + "/cosign.pub"
			verifyRun := func(cmd string, extra ...string) string {
				return strings.Join(append([]string{
					`docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp \`,
					`  -v "$PWD:/work:ro" -v "$HOME/.docker:/dockercfg:ro" -e DOCKER_CONFIG=/dockercfg \`,
					"  " + img("cosign") + ` \`,
					"  " + cmd + " --key " + keyPath + ` --insecure-ignore-tlog=true \`,
				}, extra...), "\n")
			}
			refPattern, regWhere := releaseRefPattern(region, p.Repository), "ECR ("+region+")"
			registryLogin := Step{ID: "registry-login", Name: "Log in to the release registry (pull only)", Kind: StepRun, Tool: "awscli", Run: strings.Join([]string{
				`# The token covers any registry this role may read, including the`,
				`# CI account's release repository (cross-account pull).`,
				`docker run --rm -e AWS_REGION -e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY -e AWS_SESSION_TOKEN \`,
				"  " + img("awscli") + ` ecr get-login-password \`,
				`  | docker login --username AWS --password-stdin "${` + ev("IMAGE_REF") + `%%/*}"`,
			}, "\n")}
			if gcp {
				refPattern, regWhere = `^`+regexp.QuoteMeta(p.RegistryHost)+`/`+regexp.QuoteMeta(p.Repository)+`@sha256:[0-9a-f]{64}$`, p.RegistryHost
				registryLogin = Step{ID: "registry-login", Name: "Log in to the release registry (pull only)", Kind: StepRun, Tool: "gcloud",
					Run: "# A short-lived token for this service account, which may only read " + strings.SplitN(p.Repository, "/", 2)[0] + ".\n" + garLoginRun(img, garHost(str("registry.location")))}
			}
			if azure {
				refPattern, regWhere = `^`+regexp.QuoteMeta(p.RegistryHost)+`/`+regexp.QuoteMeta(p.Repository)+`@sha256:[0-9a-f]{64}$`, p.RegistryHost
				registryLogin = Step{ID: "registry-login", Name: "Log in to the release registry (pull only)", Kind: StepRun, Tool: "azcli",
					Run: "# A short-lived ACR token for this identity, which may only pull " + p.Repository + ".\n" + acrLoginRun(img, str("registry.name"))}
			}
			j.Steps = append(j.Steps,
				Step{ID: "check-ref", Name: "Check the image comes from the release repository", Kind: StepRun, Run: strings.Join([]string{
					`# Only released images (promoted by CI after DEV passed) may go further.`,
					`# The registry must be ` + regWhere + `: the next step sends it a login token.`,
					`release_re=` + shellQuote(refPattern),
					`if [ "$(printf '%s\n' "$` + ev("IMAGE_REF") + `" | grep -Ex "$release_re")" != "$` + ev("IMAGE_REF") + `" ]; then`,
					`  echo "Refusing $` + ev("IMAGE_REF") + `: not a release image of ` + p.Repository + ` in ` + regWhere + `, pinned by digest." >&2`,
					`  exit 1`,
					`fi`,
					`test -s ` + brand.Dir + `/cosign.pub || { echo "` + brand.Dir + `/cosign.pub is missing: see ` + brand.Dir + `/NEXT_STEPS.md." >&2; exit 1; }`,
				}, "\n")},
				registryLogin,
				Step{ID: "verify", Name: "Verify signature (Cosign, public key in " + brand.Dir + "/cosign.pub)", Kind: StepRun, Tool: "cosign",
					Gate: &Gate{Stage: "Signature (" + title + ")", Tool: "cosign", Rule: "image not signed with the release key", Enforce: true},
					Run:  "# --insecure-ignore-tlog: images are signed without a public transparency log.\n" + verifyRun("verify", `  "$`+ev("IMAGE_REF")+`" > /dev/null`)},
			)
			if sbom {
				j.Steps = append(j.Steps, Step{ID: "verify-sbom", Name: "Verify SBOM attestation (Cosign)", Kind: StepRun, Tool: "cosign",
					Gate: &Gate{Stage: "SBOM attestation (" + title + ")", Tool: "cosign", Rule: "no signed SPDX SBOM", Enforce: true},
					Run:  verifyRun("verify-attestation --type spdxjson", `  "$`+ev("IMAGE_REF")+`" > /dev/null`)})
			}
		}
		if gitops {
			source := EnvVar{Name: ev("SOURCE_COMMIT"), Context: CtxCommit}
			if verify {
				source = EnvVar{Name: ev("SOURCE_COMMIT"), Output: "release.commit"}
			}
			push := EnvVar{Name: ev("PUSH_TOKEN"), Context: CtxToken}
			if locked(e) {
				j.Steps = append(j.Steps, Step{ID: "app-token", Name: "Get a push token from the deploy GitHub App (" + cd.BranchPrefix + env + " is locked to it)", Kind: StepAppToken,
					With: map[string]string{"client_id_var": appIDVar, "private_key_secret": appKeySecret}})
				push = EnvVar{Name: ev("PUSH_TOKEN"), Context: CtxAppToken}
			}
			deploy := Step{ID: "deploy", Name: "Render manifests and commit them to " + cd.BranchPrefix + env, Kind: StepRun, Tool: "kustomize",
				Env: []EnvVar{push, source},
				Run: `sh ` + script("gitops-deploy.sh") + " " + env + ` "$` + ev("IMAGE_REF") + `"`}
			switch sel.CI.ID {
			case "gitlab-ci":
				// The job token pushes (Settings > CI/CD > Job token permissions:
				// allow Git push requests); it is in every job's environment.
				// One pipeline: the commit CI built is this pipeline's.
				deploy.Env = nil
				j.Env = append(j.Env, EnvVar{Name: ev("SOURCE_COMMIT"), Context: CtxCommit})
			case "azure-devops":
				// The build's own access token, handed to this step only (the
				// build service needs Contribute on the repository).
				deploy.Env = []EnvVar{{Name: ev("PUSH_TOKEN"), Var: "System.AccessToken"}}
				j.Env = append(j.Env, EnvVar{Name: ev("SOURCE_COMMIT"), Context: CtxCommit})
			case "jenkins":
				// A username and token credential, bound to this step only.
				deploy.Env = nil
				deploy.With = map[string]string{"git_credential": brand.Command + "-git-push"}
				j.Env = append(j.Env, EnvVar{Name: ev("SOURCE_COMMIT"), Context: CtxCommit})
			}
			j.Steps = append(j.Steps, deploy)
			if cd.SyncStatus {
				j.Steps = append(j.Steps, Step{ID: "sync", Name: "Wait for " + cd.GitOpsTitle + " to report " + title + " healthy", Kind: StepRun, Tool: "jq",
					Env:  []EnvVar{{Name: "GITHUB_TOKEN", Context: CtxToken}},
					Gate: &Gate{Stage: "GitOps sync (" + title + ")", Tool: cd.GitOpsTitle, Rule: "not synced and healthy within 15 minutes", Enforce: true},
					Run:  `sh ` + script("gitops-wait.sh") + " " + env + ` "$(cat deploy-commit.txt)"`})
			}
		} else if sel.Deploy.ID == "lambda" {
			j.Steps = append(j.Steps, Step{ID: "deploy", Name: "Deploy to AWS Lambda", Kind: StepRun, Tool: "awscli",
				Run: `sh ` + script("lambda-deploy.sh") + ` "$` + cd.RefVar + `"`})
		} else if sel.Deploy.ID == "lambda-image" {
			j.Steps = append(j.Steps, Step{ID: "deploy", Name: "Deploy to AWS Lambda (image by digest)", Kind: StepRun, Tool: "awscli",
				Run: `sh ` + script("lambda-image-deploy.sh") + ` "$` + ev("IMAGE_REF") + `"`})
		} else if vmss {
			image := `"$` + ev("IMAGE_ID") + `"`
			if verify {
				image = `"$(cat image-id.txt)"`
			}
			j.Purpose = "Roll the image out to " + title + "'s scale set and smoke test it"
			j.Timeout = 150 // the rolling upgrade may take up to two hours
			j.Steps = append(j.Steps, Step{ID: "deploy", Name: "Deploy the image (scale set model, rolling upgrade)", Kind: StepRun, Tool: "azcli",
				Run: `sh ` + script("vmss-deploy.sh") + " " + image})
		} else if mig {
			image := `"$` + ev("IMAGE_ID") + `"`
			if verify {
				image = `"$(cat image-id.txt)"`
			}
			j.Purpose = "Roll the image out to " + title + "'s managed instance group and smoke test it"
			j.Timeout = 150 // the rolling update may take up to two hours
			j.Steps = append(j.Steps, Step{ID: "deploy", Name: "Deploy the image (new instance template, rolling update)", Kind: StepRun, Tool: "gcloud",
				Run: `sh ` + script("mig-deploy.sh") + " " + image})
		} else if sel.Deploy.ID == "app-service" {
			j.Steps = append(j.Steps, Step{ID: "deploy", Name: "Deploy to Azure App Service (" + cd.Slot + " slot, then swap)", Kind: StepRun, Tool: "azcli",
				Run: `sh ` + script("webapp-deploy.sh") + ` "$` + ev("IMAGE_REF") + `"`})
		} else if sel.Deploy.ID == "app-service-zip" {
			j.Steps = append(j.Steps, Step{ID: "deploy", Name: "Deploy to Azure App Service (zip to the " + cd.Slot + " slot, then swap)", Kind: StepRun, Tool: "azcli",
				Run: `sh ` + script("webapp-zip-deploy.sh") + ` "$` + cd.RefVar + `"`})
		} else if sel.Deploy.ID == "functions" {
			j.Steps = append(j.Steps, Step{ID: "deploy", Name: "Deploy to Azure Functions (" + cd.Slot + " slot, then swap)", Kind: StepRun, Tool: "azcli",
				Run: `sh ` + script("functionapp-deploy.sh") + ` "$` + cd.RefVar + `"`})
		} else if sel.Deploy.ID == "cloud-run" {
			j.Steps = append(j.Steps, Step{ID: "deploy", Name: "Deploy to Google Cloud Run (new revision, image by digest, then traffic)", Kind: StepRun, Tool: "gcloud",
				Run: `sh ` + script("cloudrun-deploy.sh") + ` "$` + ev("IMAGE_REF") + `"`})
		} else if sel.Deploy.ID == "container-apps" {
			j.Steps = append(j.Steps, Step{ID: "deploy", Name: "Deploy to Azure Container Apps (new revision, image by digest)", Kind: StepRun, Tool: "azcli",
				Run: `sh ` + script("containerapp-deploy.sh") + ` "$` + ev("IMAGE_REF") + `"`})
		} else if sel.Deploy.ID == "static-site" {
			j.Steps = append(j.Steps, Step{ID: "deploy", Name: "Publish the site to S3 and refresh CloudFront", Kind: StepRun, Tool: "awscli",
				Run: `sh ` + script("site-deploy.sh") + ` "$` + cd.RefVar + `"`})
		} else if asg {
			ami := `"$` + ev("AMI_ID") + `"`
			if verify {
				ami = `"$(cat ami-id.txt)"`
			}
			j.Purpose = "Roll the AMI out to " + title + "'s Auto Scaling group and smoke test it"
			j.Timeout = 150 // the refresh may take up to two hours
			j.Steps = append(j.Steps, Step{ID: "deploy", Name: "Deploy the AMI (launch template version, instance refresh)", Kind: StepRun, Tool: "awscli",
				Run: `sh ` + script("asg-deploy.sh") + " " + ami})
		} else if sel.Deploy.ID == "ec2" {
			j.Timeout = 75 // the rollout may take up to an hour
			j.Steps = append(j.Steps, Step{ID: "deploy", Name: "Deploy to Amazon EC2 (SSM Run Command, one instance at a time)", Kind: StepRun, Tool: "awscli",
				Run: `sh ` + script("ec2-deploy.sh") + ` "$` + cd.RefVar + `"`})
		} else {
			j.Steps = append(j.Steps, Step{ID: "deploy", Name: "Deploy to Amazon ECS", Kind: StepRun, Tool: "awscli",
				Run: `sh ` + script("ecs-deploy.sh") + ` "$` + ev("IMAGE_REF") + `"`})
		}
		j.Steps = append(j.Steps, Step{ID: "smoke", Name: "Smoke test " + title, Kind: StepRun,
			Run: `sh ` + script("smoke-test.sh") + " " + env})
		if rule := smokeRule(cd); rule != "" {
			j.Steps[len(j.Steps)-1].Gate = &Gate{Stage: "Smoke test (" + title + ")", Tool: "smoke test", Rule: rule, Enforce: true}
		}
		return j
	}

	// 2. The first environment, from CI, with the candidate (and its AMI).
	firstNeeds := []string{candidateJob}
	if asg || vmss || mig {
		firstNeeds = append(firstNeeds, "bake")
	}
	deployFirst := deployJob(first, false, firstNeeds, candidateJob+".ref")

	// 3. Promote: copy the tested digest to the release repository unchanged,
	// then sign it and attest the SBOM (the publish job's signing steps).
	promote := Job{
		ID: "promote", Name: "Promote, sign and release", Purpose: "Copy the tested digest to the release repository, sign it, attest the SBOM",
		Needs: []string{"push-candidate", deployFirst.ID}, PublishOnly: true,
		Permissions: []string{"contents:read", "id-token:write"}, Identity: publish.Identity,
		Env: []EnvVar{{Name: "AWS_REGION", Value: region}, {Name: ev("REPOSITORY"), Value: p.Repository},
			{Name: ev("CANDIDATE"), Output: "push-candidate.ref"}},
		Steps: []Step{{ID: "checkout", Name: "Check out signing config", Kind: StepCheckout}},
	}
	if sbom {
		promote.Steps = append(promote.Steps, Step{ID: "download", Name: "Get SBOM", Kind: StepDownload, Artifact: "sbom"})
	}
	promote.Steps = append(promote.Steps, ciLogin...)
	promote.Steps = append(promote.Steps, Step{ID: "copy", Name: "Copy candidate to release (same digest)", Kind: StepRun, Tool: "crane",
		Run: strings.Join([]string{
			`release="$` + ev("REGISTRY") + `/$` + ev("REPOSITORY") + `:$` + ev("COMMIT") + `"`,
			`# crane copies the manifest and layers as they are, so the digest cannot change.`,
			`docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp \`,
			`  -v "$HOME/.docker:/dockercfg:ro" -e DOCKER_CONFIG=/dockercfg \`,
			"  " + img("crane") + ` copy "$` + ev("CANDIDATE") + `" "$release"`,
			`digest="${` + ev("CANDIDATE") + `#*@}"`,
			`echo "$` + ev("REGISTRY") + `/$` + ev("REPOSITORY") + `@$digest" > image-ref.txt`,
			`echo "Released $(cat image-ref.txt)"`,
		}, "\n")})
	for _, s := range publish.Steps {
		if s.ID == "sign" || s.ID == "attest-sbom" {
			promote.Steps = append(promote.Steps, s)
		}
	}
	promote.Steps = append(promote.Steps, Step{ID: "upload-release", Name: "Hand the release to CD", Kind: StepUpload,
		Artifact: "release-ref", Paths: []string{"image-ref.txt"}, PublishOnly: true})

	if azure || gcp {
		// No region: the registry is the ACR or Artifact Registry host; the
		// federated token is renewed before signing.
		for _, j := range []*Job{&pushCandidate, &promote} {
			for i, e := range j.Env {
				if e.Name == "AWS_REGION" {
					j.Env[i] = EnvVar{Name: ev("REGISTRY"), Value: p.RegistryHost}
				}
			}
		}
		for i, st := range promote.Steps {
			if st.ID == "sign" {
				promote.Steps = append(promote.Steps[:i:i], append([]Step{refreshLogin(step["cloud-login"])}, promote.Steps[i:]...)...)
				break
			}
		}
	}
	if zip {
		pushCandidate = zipUploadCandidate(cd, publish, region, img, sbom)
		promote = zipPromote(cd, publish, deployFirst.ID, region, img, sbom)
	}
	if asg {
		promote.Needs = append(promote.Needs, "bake")
		promote.Env = append(promote.Env, EnvVar{Name: ev("AMI_ID"), Output: "bake.ami"},
			EnvVar{Name: ev("AMI_SHARE_ACCOUNTS"), Var: ev("AMI_SHARE_ACCOUNTS")})
		last := promote.Steps[len(promote.Steps)-1] // hand the release to CD
		promote.Steps = append(append(promote.Steps[:len(promote.Steps)-1:len(promote.Steps)-1],
			amiPromoteSteps(stepByID(promote, "sign"), img)...), last)
	}
	if vmss || mig {
		promote.Needs = append(promote.Needs, "bake")
		promote.Env = append(promote.Env, EnvVar{Name: ev("IMAGE_ID"), Output: "bake.image"})
		last := promote.Steps[len(promote.Steps)-1] // hand the release to CD
		promote.Steps = append(append(promote.Steps[:len(promote.Steps)-1:len(promote.Steps)-1],
			imagePromoteSteps(cd, stepByID(promote, "sign"), img)...), last)
	}
	jobs := []Job{pushCandidate, deployFirst, promote}
	if asg {
		jobs = []Job{pushCandidate, amiBake(publish, region, script), deployFirst, promote}
	} else if vmss || mig {
		jobs = []Job{pushCandidate, imageBake(cd, publish, script), deployFirst, promote}
	}
	for i, j := range p.Jobs {
		if j.ID == publish.ID {
			p.Jobs = append(p.Jobs[:i:i], jobs...)
		}
	}

	// CD: the release reference, then each later environment in turn.
	refFile, refCase := "image-ref.txt", `  *@sha256:*) ;;`+"\n"+`  *) echo "Not pinned by digest: $ref" >&2; exit 1 ;;`
	if zip {
		refFile, refCase = "package-ref.txt", `  s3://*/`+cd.PackagePrefix+`/*/package.zip) ;;`+"\n"+`  *) echo "Not a package in S3 (s3://<bucket>/`+cd.PackagePrefix+`/<sha256>/package.zip): $ref" >&2; exit 1 ;;`
		if cd.Blob {
			refCase = `  https://*.blob.core.windows.net/*/` + cd.PackagePrefix + `/*/package.zip) ;;` + "\n" + `  *) echo "Not a package in Blob Storage (https://<account>.blob.core.windows.net/<container>/` + cd.PackagePrefix + `/<sha256>/package.zip): $ref" >&2; exit 1 ;;`
		} else if cd.GCS {
			refCase = `  gs://*/` + cd.PackagePrefix + `/*/package.zip) ;;` + "\n" + `  *) echo "Not a package in Cloud Storage (gs://<bucket>/` + cd.PackagePrefix + `/<sha256>/package.zip): $ref" >&2; exit 1 ;;`
		}
	}
	release := Job{
		ID: "release", Name: "Release to deploy", Purpose: "Take the release reference from CI, or from the person who started CD",
		StartsCD: true, Permissions: []string{"actions:read"},
		Env:     []EnvVar{{Name: ev("INPUT_REF"), Input: cd.Input}, {Name: ev("RUN_REF"), Context: CtxRef}},
		Outputs: []JobOutput{{Name: "ref", Step: "ref"}},
		Steps: []Step{
			{ID: "download", Name: "Get the release from the CI run", Kind: StepDownload, Artifact: "release-ref", With: map[string]string{"from": "trigger"}},
			{ID: "ref", Name: "Release reference", Kind: StepRun, Output: "release-ref.txt", OutputName: "ref", Run: strings.Join([]string{
				`# Started by hand (for example to roll back): the ` + strings.TrimPrefix(cd.Noun, "release ") + ` typed in. Each deploy job`,
				`# checks it is a ` + cd.Noun + ` and verifies its signature before it deploys.`,
				`# Only from ` + p.DefaultBranch + `: the deploy jobs run this branch's workflow and scripts.`,
				`if [ -n "$` + ev("INPUT_REF") + `" ] && [ "$` + ev("RUN_REF") + `" != "refs/heads/` + p.DefaultBranch + `" ]; then`,
				`  echo "Start CD from ` + p.DefaultBranch + `, not $` + ev("RUN_REF") + `." >&2`,
				`  exit 1`,
				`fi`,
				`if [ -n "$` + ev("INPUT_REF") + `" ]; then ref="$` + ev("INPUT_REF") + `"; else ref=$(cat ` + refFile + `); fi`,
				`case "$ref" in`,
				refCase,
				`esac`,
				`printf '%s\n' "$ref" > release-ref.txt`,
				`echo "Release $ref"`,
			}, "\n")},
		},
	}
	if gitops {
		// The commit CI built: its manifests go to every later environment with its image.
		// Started by hand, the current commit of the default branch.
		release.Env = append(release.Env, EnvVar{Name: ev("COMMIT"), Context: CtxTriggerCommit})
		release.Outputs = append(release.Outputs, JobOutput{Name: "commit", Step: "commit"})
		release.Steps = append(release.Steps, Step{ID: "commit", Name: "Commit whose manifests are deployed", Kind: StepRun,
			Output: "release-commit.txt", OutputName: "commit", Run: `printf '%s\n' "$` + ev("COMMIT") + `" > release-commit.txt`})
	}
	cd.Jobs = []Job{release}
	deployJobs := []Job{deployFirst}
	for i, e := range envs[1:] {
		needs := []string{"release"}
		if i > 0 {
			needs = append(needs, deployJobs[i].ID) // the environment before it
		}
		j := deployJob(e, true, needs, "release.ref")
		cd.Jobs = append(cd.Jobs, j)
		deployJobs = append(deployJobs, j)
	}
	// Deploy gates join the pipeline's gate list, in deploy order.
	for _, j := range deployJobs {
		for _, s := range j.Steps {
			if s.Gate != nil {
				p.Gates = append(p.Gates, *s.Gate)
			}
		}
	}
	if smokeRule(cd) == "" {
		p.Warnings = append(p.Warnings, "No smoke test: a deploy that starts but does not serve still promotes to the next environment. Set deploy.smoke_path.")
	}
	if w := p.Terms.CDWarning; w != "" {
		p.Warnings = append(p.Warnings, strings.ReplaceAll(w, "{{branch}}", p.DefaultBranch))
	}
	if gitops && !cd.LockBranches {
		p.Warnings = append(p.Warnings, "deploy.lock_branches is off: anyone with write access to the repository can push a deploy branch and skip the approvals.")
	}
	if gitops && !cd.SyncStatus {
		p.Warnings = append(p.Warnings, "deploy.sync_status is off: the pipeline does not wait for "+cd.GitOpsTitle+" to apply a release, so the smoke test may test the previous one and a failed rollout still promotes.")
	}

	// Environments and their identities.
	var ids []Identity
	trustRepo := ciRepoText(str("ci.repository"), sel.CI.OIDC)
	for i, e := range envs {
		verify := e.pipeline == "CD"
		var vars []Variable
		if needsRole(verify) && (!sel.CI.CloudConnections || gcp) {
			if gcp {
				vars = append(vars, Variable{roleVar, "Email of the " + e.title + " deploy service account (see " + brand.Dir + "/gcp-permissions.md)."})
			} else if azure {
				vars = append(vars, Variable{roleVar, "Client ID of the " + e.title + " deploy managed identity (see " + brand.Dir + "/azure-permissions.md)."})
			} else {
				vars = append(vars, Variable{roleVar, "ARN of the " + e.title + " deploy role (see " + brand.Dir + "/aws-permissions.md)."})
			}
		}
		if sel.Deploy.ID == "lambda" || sel.Deploy.ID == "lambda-image" {
			vars = append(vars, Variable{lambdaVar, "Name or ARN of the " + e.title + " Lambda function (it must already exist, with the alias " + cd.Alias + ")."})
		} else if sel.Deploy.ID == "static-site" {
			vars = append(vars,
				Variable{siteBucketVar, "S3 bucket that serves the " + e.title + " site (it must already exist; each deploy replaces its content)."},
				Variable{cdnVar, "ID of the " + e.title + " CloudFront distribution in front of it, to invalidate after each deploy; leave empty if there is none."})
		} else if asg {
			vars = append(vars,
				Variable{ltVar, "Name of the " + e.title + " launch template; each deploy adds a version with the new AMI."},
				Variable{asgVar, "Name of the " + e.title + " Auto Scaling group (it must already exist); each deploy refreshes its instances."})
		} else if mig {
			vars = append(vars, Variable{migVar, "Resource name of the " + e.title + " managed instance group (it must already exist, with autohealing), projects/<project>/zones/<zone>/instanceGroupManagers/<name> or projects/<project>/regions/<region>/instanceGroupManagers/<name>."})
		} else if vmss {
			vars = append(vars, Variable{vmssVar, "Resource ID of the " + e.title + " VM scale set (it must already exist, with a Rolling upgrade policy), /subscriptions/<id>/resourceGroups/<group>/providers/Microsoft.Compute/virtualMachineScaleSets/<name>."})
		} else if sel.Deploy.ID == "app-service" || sel.Deploy.ID == "app-service-zip" {
			vars = append(vars, Variable{webVar, "Resource ID of the " + e.title + " web app (it must already exist, with the slot " + cd.Slot + "), /subscriptions/<id>/resourceGroups/<group>/providers/Microsoft.Web/sites/<name>."})
		} else if sel.Deploy.ID == "functions" {
			vars = append(vars, Variable{funcVar, "Resource ID of the " + e.title + " Function App (it must already exist, with the slot " + cd.Slot + "), /subscriptions/<id>/resourceGroups/<group>/providers/Microsoft.Web/sites/<name>."})
		} else if sel.Deploy.ID == "cloud-run" {
			vars = append(vars, Variable{runVar, "Resource name of the " + e.title + " Cloud Run service (it must already exist), projects/<project>/locations/<region>/services/<name>."})
		} else if sel.Deploy.ID == "container-apps" {
			vars = append(vars, Variable{appVar, "Resource ID of the " + e.title + " Container App (it must already exist, in single revision mode), /subscriptions/<id>/resourceGroups/<group>/providers/Microsoft.App/containerApps/<name>."})
		} else if sel.Deploy.ID == "ec2" {
			vars = append(vars, Variable{ec2Var, "Tag of the " + e.title + " instances, as key=value (e.g. app=" + p.Project + "-" + e.name + "); every running instance with it gets the release."})
		} else if !gitops {
			vars = append(vars,
				Variable{clusterVar, "Name of the " + e.title + " ECS cluster."},
				Variable{serviceVar, "Name of the " + e.title + " ECS service (it must already exist)."})
		}
		if cd.SmokePath != "" {
			host := p.Project + "." + e.name + ".example.com"
			if i == len(envs)-1 {
				host = p.Project + ".example.com"
			}
			what := "service"
			if sel.Deploy.ID == "lambda" || sel.Deploy.ID == "lambda-image" {
				what = "function (Function URL or API Gateway stage)"
			} else if sel.Deploy.ID == "ec2" || asg {
				what = "service (its load balancer)"
			} else if sel.Deploy.ID == "static-site" {
				what = "site (its CloudFront or S3 website address)"
			} else if sel.Deploy.ID == "cloud-run" {
				what = "service (its run.app URL or custom domain)"
			} else if sel.Deploy.ID == "container-apps" {
				what = "app (its ingress or custom domain)"
			} else if sel.Deploy.ID == "functions" {
				what = "Function App (its production host name)"
			} else if sel.Deploy.ID == "app-service" || sel.Deploy.ID == "app-service-zip" {
				what = "web app (its production host name)"
			} else if vmss {
				what = "service (the load balancer or Application Gateway in front of the scale set)"
			} else if mig {
				what = "service (the load balancer in front of the instance group)"
			}
			vars = append(vars, Variable{urlVar, "Base URL of the " + e.title + " " + what + ", e.g. https://" + host + "; the runner must be able to reach it."})
		}
		env := Environment{Name: e.name, Title: e.title, Pipeline: e.pipeline, Approval: e.approval, Variables: vars, Locked: locked(e)}
		if env.Locked {
			env.Variables = append(env.Variables, Variable{appIDVar, "Client ID of the deploy GitHub App (see " + brand.Dir + "/kubernetes-setup.md, section 1)."})
			env.Secrets = append(env.Secrets, Variable{appKeySecret, "Private key of the deploy GitHub App. Keep it in this environment only, never as a repository secret."})
		}
		if gitops {
			env.Branch = cd.BranchPrefix + e.name
			env.StatusContext = gitopsStatusContext(cd, p.Project, e.name)
		}
		if !needsRole(verify) {
			cd.Environments = append(cd.Environments, env)
			continue
		}
		env.Identity = "deploy-" + e.name
		cd.Environments = append(cd.Environments, env)
		var perms []string
		if sel.Deploy.ID == "lambda" {
			bucket := bucketText(cd.CandidateBucket, cd.CandidateBucketVar) + " (candidate)"
			if verify {
				bucket = bucketText(cd.ReleaseBucket, cd.ReleaseBucketVar) + " (release; cross-account if needed)"
			}
			perms = []string{
				"Lambda: update code, publish versions, move the alias " + cd.Alias + " of the " + e.title + " function only",
				"S3 read of " + cd.PackagePrefix + "/* in " + bucket,
			}
		} else if sel.Deploy.ID == "lambda-image" {
			repo := p.CandidateRepository + " (candidate)"
			if verify {
				repo = p.Repository + " (release; cross-account if needed)"
			}
			perms = []string{
				"Lambda: update code, publish versions, move the alias " + cd.Alias + " of the " + e.title + " function only",
				"ECR pull from " + repo + ", which Lambda needs to take the image",
			}
		} else if sel.Deploy.ID == "static-site" {
			bucket := bucketText(cd.CandidateBucket, cd.CandidateBucketVar) + " (candidate)"
			if verify {
				bucket = bucketText(cd.ReleaseBucket, cd.ReleaseBucketVar) + " (release; cross-account if needed)"
			}
			perms = []string{
				"S3: list, write and delete in the " + e.title + " site bucket only",
				"CloudFront: invalidate the " + e.title + " distribution only",
				"S3 read of " + cd.PackagePrefix + "/* in " + bucket,
			}
		} else if asg {
			perms = []string{
				"EC2: new versions of the " + e.title + " launch template only; launch instances from it (needed to refresh the group)",
				"Auto Scaling: start and read instance refreshes of the " + e.title + " group only",
				"iam:PassRole on the instance profile's role of that launch template only",
			}
			if verify {
				perms = append(perms, "S3 read of "+cd.PackagePrefix+"/* in "+bucketText(cd.ReleaseBucket, cd.ReleaseBucketVar)+" (release, to verify the signatures; cross-account if needed)",
					"KMS: use the AMI key for the group's volumes (grant to the Auto Scaling service-linked role)")
			}
		} else if sel.Deploy.ID == "ec2" {
			perms = []string{
				"SSM: run AWS-RunShellScript on the " + e.title + " instances (by tag) only, and read its results",
			}
			if verify {
				perms = append(perms, "S3 read of "+cd.PackagePrefix+"/* in "+bucketText(cd.ReleaseBucket, cd.ReleaseBucketVar)+" (release, to verify the signature; cross-account if needed)")
			}
		} else if mig {
			perms = []string{
				"Compute Instance Admin (v1) (roles/compute.instanceAdmin.v1) in the " + e.title + " group's project, to make instance templates and update the group (no narrower predefined role covers both)",
				"Service Account User (roles/iam.serviceAccountUser) on the group's runtime service account only, which the new template names",
				"Compute Image User (roles/compute.imageUser) on the image project (of " + ev("IMAGE_FAMILY") + "), so the template may use its images",
			}
			if verify {
				perms = append(perms, "Storage Object Viewer (roles/storage.objectViewer) on the bucket "+bucketText(cd.ReleaseBucket, cd.ReleaseBucketVar)+" only (release, to verify the signatures)")
			}
		} else if vmss {
			perms = []string{
				"Virtual Machine Contributor on the " + e.title + " scale set only (scope: its resource ID), to change its model",
				"Reader on the gallery image definition (in " + ev("GALLERY_IMAGE") + "), so the scale set may use its versions",
			}
			if verify {
				perms = append(perms, "Storage Blob Data Reader on the container "+cd.ReleaseBucket+" of "+cd.accountText()+" only (release, to verify the signatures)")
			}
		} else if sel.Deploy.ID == "app-service" {
			repo := p.CandidateRepository
			if verify {
				repo = p.Repository
			}
			perms = []string{
				"Website Contributor on the " + e.title + " web app only (scope: the app's resource ID), to set its " + cd.Slot + " slot's image and swap it into production",
				"no role on the registry for deploying: the app pulls " + repo + " with its own managed identity",
			}
			if verify {
				perms = append(perms, "Container Registry Repository Reader on repository "+p.Repository+" only (ABAC condition) in "+p.RegistryHost+", to verify the signature")
			}
		} else if sel.Deploy.ID == "functions" || sel.Deploy.ID == "app-service-zip" {
			container := cd.CandidateBucket + " (candidate)"
			if verify {
				container = cd.ReleaseBucket + " (release, to verify the signature)"
			}
			kind := map[bool]string{true: "web app", false: "Function App"}[sel.Deploy.ID == "app-service-zip"]
			perms = []string{
				"Website Contributor on the " + e.title + " " + kind + " only (scope: the app's resource ID), to deploy to its " + cd.Slot + " slot and swap it into production",
				"Storage Blob Data Reader on the container " + container + " of " + cd.accountText() + " only",
			}
			if sel.Deploy.ID == "functions" {
				// Verified on Azure: az functionapp reads the app's plan first
				// (Microsoft.Web/serverfarms/read) and fails without it.
				perms = append(perms, "Reader on the "+e.title+" Function App's plan only (scope: the plan's resource ID): the Azure CLI reads the plan before it deploys")
			}
		} else if sel.Deploy.ID == "cloud-run" {
			repo := strings.SplitN(p.CandidateRepository, "/", 2)[0]
			if verify {
				repo = strings.SplitN(p.Repository, "/", 2)[0]
			}
			perms = []string{
				"Cloud Run Developer (roles/run.developer) on the " + e.title + " service only, to deploy revisions and move traffic",
				"Service Account User (roles/iam.serviceAccountUser) on that service's runtime service account only, which new revisions run as",
				"no role on the registry for deploying: the Cloud Run service agent pulls from " + repo + " (see below)",
			}
			if verify {
				perms = append(perms, "Artifact Registry Reader (roles/artifactregistry.reader) on the registry repository "+repo+" only, to verify the signature")
			}
		} else if sel.Deploy.ID == "container-apps" {
			repo := p.CandidateRepository
			if verify {
				repo = p.Repository
			}
			perms = []string{
				"Container Apps: read and update the " + e.title + " app only (Container Apps Contributor, scoped to that app), which creates revisions",
				"no role on the registry for deploying: the app pulls " + repo + " with its own managed identity (see below)",
			}
			if verify {
				perms = append(perms, "Container Registry Repository Reader on repository "+p.Repository+" only (ABAC condition) in "+p.RegistryHost+", to verify the signature")
			}
		} else if gitops && gcp {
			perms = []string{"Artifact Registry Reader (roles/artifactregistry.reader) on the registry repository " + strings.SplitN(p.Repository, "/", 2)[0] + " only, in " + p.RegistryHost + ", to verify the signature", "no cluster access: " + cd.GitOpsTitle + " deploys"}
		} else if gitops && azure {
			perms = []string{"Container Registry Repository Reader on repository " + p.Repository + " only (ABAC condition) in " + p.RegistryHost + ", to verify the signature", "no cluster access: " + cd.GitOpsTitle + " deploys"}
		} else if gitops {
			perms = []string{"ECR pull from " + p.Repository + " (release; cross-account if needed), to verify the signature", "no cluster access: " + cd.GitOpsTitle + " deploys"}
		} else {
			perms = []string{
				"ECS: register task definitions; update the " + e.title + " service only",
				"iam:PassRole on that service's task and execution roles only",
			}
			if verify {
				perms = append(perms, "ECR pull from "+p.Repository+" (release; cross-account if needed)")
			}
		}
		ids = append(ids, Identity{
			Name: "deploy-" + e.name, Cloud: map[string]string{"azure": "Azure managed identity (" + e.title + ")", "gcp": "Google Cloud service account (" + e.title + ")", "aws": "AWS IAM role (" + e.title + " account)"}[cloud],
			Trust:       "OIDC: " + trustRepo + ", " + envTrust(cfg, sel.CI.OIDC, e.name),
			Environment: e.name, Permissions: perms, UsedBy: "deploy-" + e.name,
		})
	}
	return ids
}

// envTrust describes whom a deploy role trusts, after the repository: one
// deploy environment where the CI system's identity token names it.
func envTrust(cfg map[string]any, o *OIDCSpec, env string) string {
	t := "GitHub environment {{environment}} only"
	if o != nil && o.EnvironmentTrust != "" {
		t = o.EnvironmentTrust
	}
	sub := deepCopy(cfg).(map[string]any)
	sub["environment"] = env
	return expandConfigRefs(t, sub)
}

// CloudConnection names the CI system's connection that holds a cloud role
// (Azure DevOps service connections): CI's, or env's deploy role.
func CloudConnection(env string) string { return cloudConnectionFor("aws", env) }

// cloudConnectionFor is CloudConnection for the pipeline's cloud: Azure
// identities get connections (and Jenkins credentials) of their own name.
func cloudConnectionFor(cloud, env string) string {
	if cloud == "" {
		cloud = "aws"
	}
	if env == "" {
		return brand.Command + "-" + cloud + "-ci"
	}
	return brand.Command + "-" + cloud + "-deploy-" + env
}

func smokeRule(cd *CD) string {
	switch {
	case cd.SmokePath != "" && cd.SmokeCommand != "":
		return "GET " + cd.SmokePath + " not 200, or test command fails"
	case cd.SmokePath != "":
		return "GET " + cd.SmokePath + " not 200"
	case cd.SmokeCommand != "":
		return "test command fails"
	}
	return ""
}

// releaseRefPattern matches a release image reference exactly (an extended
// regular expression): an ECR registry in region, the release repository,
// and a sha256 digest. The registry is checked before the deploy job logs in
// to it, so a typed-in reference cannot send the login token elsewhere.
func releaseRefPattern(region, repository string) string {
	return `^[0-9]{12}\.dkr\.ecr\.` + regexp.QuoteMeta(region) + `\.amazonaws\.com/` +
		regexp.QuoteMeta(repository) + `@sha256:[0-9a-f]{64}$`
}

// gitopsStatusContext is the commit status the controller sets on a deploy
// commit. Argo CD's comes from the notification template in
// kubernetes-setup.md, so it is exact. Flux names it
// "kustomization/<name>/<provider id>", so the wait script matches the prefix.
func gitopsStatusContext(cd *CD, project, env string) string {
	if cd.GitOps == "flux" {
		return "kustomization/" + project + "-" + env + "/"
	}
	return brand.Command + "/" + env
}

// gitopsRepoURL is the HTTPS address the GitOps controller reads the deploy
// branches from, as far as the settings tell; the rest is a placeholder.
func gitopsRepoURL(ci, repo, gitlabURL string) string {
	switch ci {
	case "gitlab-ci":
		return strings.TrimSuffix(orDefault(gitlabURL, "https://gitlab.com"), "/") + "/" + orDefault(repo, "<group>/<project>") + ".git"
	case "azure-devops":
		// ci.repository is organization/project; the Git repository is often
		// named after the project.
		org, project, ok := strings.Cut(repo, "/")
		if !ok {
			org, project = "<organization>", "<project>"
		}
		return "https://dev.azure.com/" + org + "/" + strings.ReplaceAll(project, " ", "%20") + "/_git/<repository>"
	case "jenkins":
		return "https://<git host>/<repository>.git"
	}
	return "https://github.com/" + orDefault(repo, "<owner>/<name>") + ".git"
}

// lambdaHandlers is each runtime's default handler for Lambda images, as
// the AWS base images take it (the image's CMD).
var lambdaHandlers = map[string]string{
	"node":   "index.handler",
	"python": "app.handler",
	"java":   "example.Handler::handleRequest",
	"dotnet": "<Assembly>::<Namespace>.Function::FunctionHandler",
	"go":     "bootstrap",
}
