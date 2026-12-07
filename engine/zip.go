package engine

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// Zip packages (docs/design/zip-packages.md; owner decisions 2026-12-06).
// Deploy targets with package_kind: zip (Lambda, EC2) ship a zip package
// kept in S3 instead of a container image:
//
//	package       the language's package commands put the files to ship
//	              in package/ (the build image, like the build job)
//	package-scan  zip package/ reproducibly, scan it (Trivy rootfs:
//	              vulnerabilities and secrets), SBOM (Syft), hand over
//	upload-candidate, deploy-<first>, promote (S3 copy, sign-blob,
//	              attest-blob), then CD as for images (planDeploy).
//
// A package is named by its SHA-256 in the key, s3://<bucket>/<project>/
// <sha256>/package.zip, so a reference says exactly which bytes it means.

// zipScript writes package/ into package.zip with sorted entries, fixed
// timestamps and normalised permissions, so the same files always give the
// same zip (and the same SHA-256). Runs in the pinned Python image.
const zipScript = `import os, sys, zipfile
root, out = sys.argv[1], sys.argv[2]
names = []
for d, dirs, files in os.walk(root):
    dirs.sort()
    names += [os.path.join(d, f) for f in sorted(files)]
if not names:
    sys.exit("No files in " + root + "/: nothing to package.")
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
    for n in names:
        i = zipfile.ZipInfo(os.path.relpath(n, root).replace(os.sep, "/"), (1980, 1, 1, 0, 0, 0))
        i.compress_type = zipfile.ZIP_DEFLATED
        i.external_attr = (0o755 if os.access(n, os.X_OK) else 0o644) << 16
        with open(n, "rb") as f:
            z.writestr(i, f.read())
print(len(names), "files")`

// packageKey is the S3 key of a package: <prefix>/<sha256>/package.zip.
func packageKeyPattern(prefix string) string {
	return regexp.QuoteMeta(prefix) + `/[0-9a-f]{64}/package\.zip`
}

// zipTools are the Plan helpers the package jobs share with the image path.
type zipTools struct {
	img       func(string) string
	dockerRun func(tool, mount string, extra ...string) string
	trivyCmd  func(scan, target string) string
	gate      func(stage, tool, rule string, enf bool) *Gate
	vulnRule  string
	enforce   bool
	sbom      bool
}

// planPackage returns the package and package-scan jobs.
func planPackage(p *Pipeline, cfg map[string]any, sel Selection, t zipTools) ([]Job, error) {
	cmds := sel.Language.PackageCmds[sel.Deploy.ID]
	if cmds == nil && (sel.Deploy.ID == "ec2-asg" || sel.Deploy.ID == "vmss" || sel.Deploy.ID == "mig") {
		cmds = sel.Language.PackageCmds["ec2"] // the same files, baked into an image
	}
	if sel.Deploy.ID == "app-service-zip" {
		// App Service runs the package as deployed (no build on the server):
		// the EC2 layout (app.jar, dependencies beside the code) where a
		// language has one. Go has no App Service runtime.
		if strings.HasPrefix(sel.Language.ID, "go") {
			return nil, &ConfigError{[]Problem{{"deploy.target", "Azure App Service has no Go runtime: use App Service (containers), Container Apps or VM Scale Sets"}}}
		}
		if cmds == nil {
			cmds = sel.Language.PackageCmds["ec2"]
		}
	}
	if cmds == nil {
		cmds = sel.Language.PackageCmds["all"]
	}
	if len(cmds) == 0 {
		return nil, &ConfigError{[]Problem{{"deploy.target", fmt.Sprintf("%s has no zip package for %s yet", sel.Language.Title, sel.Deploy.Title)}}}
	}
	run := make([]string, 0, len(cmds)+1)
	run = append(run, "rm -rf package")
	for _, c := range cmds {
		run = append(run, expandConfigRefs(c, cfg))
	}
	run = append(run, `test -n "$(ls -A package)" || { echo "The package commands left package/ empty." >&2; exit 1; }`)
	pkg := Job{
		ID: "package", Name: "Build package", Purpose: "Put the files to ship in package/",
		Needs: []string{"build"}, Permissions: []string{"contents:read"},
		Steps: []Step{
			{ID: "checkout", Name: "Check out code", Kind: StepCheckout},
			{ID: "setup", Name: fmt.Sprintf("Set up %s %s", p.Runtime.Label, p.Runtime.Version), Kind: StepSetupRuntime},
			{ID: "package", Name: "Build package files", Kind: StepRun, Run: strings.Join(run, "\n")},
			{ID: "upload", Name: "Hand package files to the scan", Kind: StepUpload, Artifact: "package-files", Paths: []string{"package/"}},
		},
	}
	scan := Job{
		ID: "package-scan", Name: "Zip and scan package", Purpose: "Zip the package, scan it, generate SBOM",
		Needs: []string{"package", "code-scan"}, Permissions: []string{"contents:read"},
		Steps: []Step{
			{ID: "checkout", Name: "Check out code", Kind: StepCheckout},
			// GitHub's upload-artifact stores package/'s contents without the
			// folder, so the download names it again ("path"; other CI systems keep it).
			{ID: "download", Name: "Get package files", Kind: StepDownload, Artifact: "package-files", With: map[string]string{"path": "package"}},
			{ID: "zip", Name: "Zip package (reproducible)", Kind: StepRun, Tool: "python", Run: strings.Join([]string{
				`# Sorted entries, fixed timestamps: the same files give the same SHA-256.`,
				`docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/work" -w /work \`,
				"  " + t.img("python") + ` \`,
				`  python -c ` + shellQuote(zipScript) + ` package package.zip`,
				`sha256sum package.zip | cut -d' ' -f1 > package.zip.sha256`,
				`echo "package.zip SHA-256 $(cat package.zip.sha256)"`,
			}, "\n")},
			{ID: "package-scan", Name: "Package scan (Trivy)", Kind: StepRun, Tool: "trivy",
				Gate: t.gate("Package", "trivy", "vulnerabilities "+t.vulnRule+"; any embedded secret", t.enforce),
				Run:  t.trivyCmd("rootfs --scanners vuln,secret", " /work/package")},
		},
	}
	transfer := []string{"package.zip", "package.zip.sha256"}
	if t.sbom {
		scan.Steps = append(scan.Steps,
			Step{ID: "sbom", Name: "Generate SBOM (Syft, SPDX)", Kind: StepRun, Tool: "syft",
				Run: t.dockerRun("syft", "/work") + " \\\n  scan dir:/work/package --output spdx-json --quiet > sbom.spdx.json"},
			Step{ID: "upload-sbom", Name: "Keep SBOM as build artifact", Kind: StepUpload, Artifact: "sbom", Paths: []string{"sbom.spdx.json"}},
		)
		transfer = append(transfer, "sbom.spdx.json")
		p.Artifacts = append(p.Artifacts, Artifact{"SBOM", "SPDX JSON; build artifact, and a signed attestation beside the released package"})
	}
	scan.Steps = append(scan.Steps, Step{ID: "upload-package", Name: "Hand scanned package to publish", Kind: StepUpload,
		Artifact: "scanned-package", Paths: transfer, PublishOnly: true})
	return []Job{pkg, scan}, nil
}

// s3Env is a bucket's variable for a job: its value from the settings, or
// the CI variable when it was left blank.
func s3Env(name, value, varName string) EnvVar {
	if value != "" {
		return EnvVar{Name: name, Value: value}
	}
	return EnvVar{Name: name, Var: varName}
}

// zipBuckets fills the buckets of cd from the settings (on Azure, the
// storage account and its two containers).
func zipBuckets(p *Pipeline, cd *CD, cfg map[string]any) {
	str := func(k string) string { s, _ := lookup(cfg, k).(string); return s }
	cd.PackagePrefix = p.Project
	if p.Azure {
		cd.Blob = true
		cd.CandidateBucket, cd.ReleaseBucket = str("deploy.candidate_container"), str("deploy.release_container")
		cd.StorageAccount = str("deploy.storage_account")
		if cd.StorageAccount == "" {
			cd.StorageAccountVar = ev("STORAGE_ACCOUNT")
			p.Variables = append(p.Variables, Variable{cd.StorageAccountVar, "Azure storage account for the packages (left blank in the settings)."})
		}
		return
	}
	store := "S3"
	if p.GCP {
		cd.GCS, store = true, "Cloud Storage"
	}
	cd.CandidateBucket, cd.ReleaseBucket = str("deploy.candidate_bucket"), str("deploy.release_bucket")
	if cd.CandidateBucket == "" {
		cd.CandidateBucketVar = ev("CANDIDATE_BUCKET")
		p.Variables = append(p.Variables, Variable{cd.CandidateBucketVar, store + " bucket for candidate packages (left blank in the settings)."})
	}
	if cd.ReleaseBucket == "" {
		cd.ReleaseBucketVar = ev("RELEASE_BUCKET")
		p.Variables = append(p.Variables, Variable{cd.ReleaseBucketVar, store + " bucket for released packages (left blank in the settings)."})
	}
}

// ObjStore: the packages live in Blob Storage or Cloud Storage and are
// moved by name (KEY=<prefix>/<sha256>) with that cloud's CLI.
func (cd *CD) ObjStore() bool { return cd.Blob || cd.GCS }

// storeTool is the CLI that moves the packages of an objStore.
func (cd *CD) storeTool() string {
	if cd.GCS {
		return "gcloud"
	}
	return "azcli"
}

// storeEnv is the candidate's or the release's bucket (container) of a job.
func (cd *CD) storeEnv(release bool) []EnvVar {
	if cd.GCS {
		if release {
			return []EnvVar{s3Env(ev("BUCKET"), cd.ReleaseBucket, cd.ReleaseBucketVar)}
		}
		return []EnvVar{s3Env(ev("BUCKET"), cd.CandidateBucket, cd.CandidateBucketVar)}
	}
	if release {
		return cd.blobEnv(cd.ReleaseBucket)
	}
	return cd.blobEnv(cd.CandidateBucket)
}

// storeBase is the shell text of the job's bucket (container) address.
func (cd *CD) storeBase() string {
	if cd.GCS {
		return "gs://$" + ev("BUCKET")
	}
	return cd.blobBase("$" + ev("CONTAINER"))
}

// storeFiles moves files of the package folder $KEY to or from the job's
// bucket (container); verb is upload or download.
func storeFiles(cd *CD, img func(string) string, verb, files string) string {
	if cd.GCS {
		return gcsFiles(img, verb, files)
	}
	return blobFiles(img, verb, files)
}

// gcsFiles runs gcloud storage cp once per file of the package folder $KEY
// in the job's bucket, signed in as the job's service account.
func gcsFiles(img func(string) string, verb, files string) string {
	env := []string{ev("BUCKET"), "KEY"}
	cp := `gcloud storage cp "gs://$` + ev("BUCKET") + `/$KEY/$f" "$f"`
	if verb == "upload" {
		cp = `gcloud storage cp "$f" "gs://$` + ev("BUCKET") + `/$KEY/$f" --custom-metadata "commit=$` + ev("COMMIT") + `"`
		env = append(env, ev("COMMIT"))
	}
	flags := ""
	for _, e := range env {
		flags += " -e " + e
	}
	return `docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -e CLOUDSDK_CORE_DISABLE_PROMPTS=1 -v "$PWD:/work" -w /work \` + "\n" +
		"  " + cloudEnvFlags("gcp") + flags + ` --entrypoint sh \` + "\n" +
		"  " + img("gcloud") + ` -c 'for f in ` + files + `; do ` + cp + ` --quiet || exit 1; done'`
}

// blobBase is the shell text of a container's address:
// https://<account>.blob.core.windows.net/<container>.
func (cd *CD) blobBase(container string) string {
	return "https://$" + ev("STORAGE_ACCOUNT") + ".blob.core.windows.net/" + container
}

// accountText names the storage account for documents.
func (cd *CD) accountText() string {
	if cd.StorageAccount != "" {
		return cd.StorageAccount
	}
	return "the account in " + cd.StorageAccountVar
}

// blobEnv is the storage account and container of a job.
func (cd *CD) blobEnv(container string) []EnvVar {
	return []EnvVar{s3Env(ev("STORAGE_ACCOUNT"), cd.StorageAccount, cd.StorageAccountVar), {Name: ev("CONTAINER"), Value: container}}
}

// azWorkRun runs the pinned Azure CLI in the job's folder, signed in as the
// job's identity; env names the job's variables the command reads.
func azWorkRun(img func(string) string, env []string, args string) string {
	flags := ""
	for _, e := range env {
		flags += " -e " + e
	}
	return `docker run --rm -i --user "$(id -u):$(id -g)" -e HOME=/tmp -v "$PWD:/work" -w /work \` + "\n" +
		"  " + cloudEnvFlags("azure") + flags + ` --entrypoint sh \` + "\n" +
		"  " + img("azcli") + ` -c 'az login --service-principal --username "$AZURE_CLIENT_ID" --tenant "$AZURE_TENANT_ID" \` + "\n" +
		`    --federated-token "$(cat ` + azureTokenPath + `)" --allow-no-subscriptions --output none && \` + "\n" +
		"  " + args + `'`
}

// blobFiles runs one az storage blob command per file of the package
// folder $KEY in the job's container (verb upload or download).
func blobFiles(img func(string) string, verb, files string, extra ...string) string {
	env := append([]string{ev("STORAGE_ACCOUNT"), ev("CONTAINER"), "KEY"}, extra...)
	cmd := `for f in ` + files + `; do az storage blob ` + verb + ` --auth-mode login --account-name "$` + ev("STORAGE_ACCOUNT") + `" \` + "\n" +
		`    --container-name "$` + ev("CONTAINER") + `" --name "$KEY/$f" --file "$f"`
	if verb == "upload" {
		cmd += ` --overwrite --metadata "commit=$` + ev("COMMIT") + `"`
		env = append(env, ev("COMMIT"))
	}
	cmd += ` --only-show-errors --output none || exit 1; done`
	return azWorkRun(img, env, cmd)
}

// blobDownload fetches files of the package ref names (in the job's
// bucket or container) and checks package.zip has the SHA-256 the ref names.
func blobDownload(cd *CD, ref, files string, img func(string) string) Step {
	return Step{ID: "download", Name: "Download the package" + map[bool]string{true: " and its signature", false: ""}[strings.Contains(files, "sig")], Kind: StepRun, Tool: cd.storeTool(), Run: strings.Join([]string{
		`sha=$(printf '%s\n' "$` + ref + `" | sed -E 's#^.*/([0-9a-f]{64})/package\.zip$#\1#')`,
		`export KEY="` + cd.PackagePrefix + `/$sha"`,
		storeFiles(cd, img, "download", files),
		`case "$(sha256sum package.zip | cut -d' ' -f1)" in`,
		`  "$sha") ;;`,
		`  *) echo "Downloaded package does not have the SHA-256 its name says ($sha)." >&2; exit 1 ;;`,
		`esac`,
	}, "\n")}
}

// bucketText names a bucket for documents.
func bucketText(name, varName string) string {
	if name != "" {
		return name
	}
	return "the bucket in " + varName
}

// awsRun runs the pinned AWS CLI with the job's session and the job's folder.
func awsRun(img func(string) string, args string) string {
	return `docker run --rm -e AWS_REGION -e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY -e AWS_SESSION_TOKEN \` + "\n" +
		`  -v "$PWD:/aws" -w /aws ` + img("awscli") + " " + args
}

// zipUploadCandidate uploads the scanned package to the candidate bucket.
func zipUploadCandidate(cd *CD, publish Job, region string, img func(string) string, sbom bool) Job {
	files := `for f in package.zip.sha256` + map[bool]string{true: " sbom.spdx.json", false: ""}[sbom] + `; do`
	if cd.ObjStore() {
		return Job{
			ID: "upload-candidate", Name: "Upload candidate", Purpose: "Upload the scanned package to the candidate " + map[bool]string{true: "bucket", false: "container"}[cd.GCS],
			Needs: []string{"package-scan"}, PublishOnly: true,
			Permissions: []string{"id-token:write"}, Identity: publish.Identity,
			Env:     cd.storeEnv(false),
			Outputs: []JobOutput{{Name: "ref", Step: "upload"}},
			Steps: []Step{
				{ID: "download", Name: "Get scanned package", Kind: StepDownload, Artifact: "scanned-package"},
				stepByID(publish, "cloud-login"),
				{ID: "upload", Name: "Upload candidate package", Kind: StepRun, Tool: cd.storeTool(), Output: "candidate-ref.txt", OutputName: "ref",
					Run: strings.Join([]string{
						`# The name holds the content's SHA-256: the same bytes always get the same name.`,
						`KEY="` + cd.PackagePrefix + `/$(cat package.zip.sha256)"`,
						`export KEY`,
						storeFiles(cd, img, "upload", "package.zip package.zip.sha256"+map[bool]string{true: " sbom.spdx.json", false: ""}[sbom]),
						`echo "` + cd.storeBase() + `/$KEY/package.zip" > candidate-ref.txt`,
						`echo "Candidate $(cat candidate-ref.txt)"`,
					}, "\n")},
			},
		}
	}
	return Job{
		ID: "upload-candidate", Name: "Upload candidate", Purpose: "Upload the scanned package to the candidate bucket",
		Needs: []string{"package-scan"}, PublishOnly: true,
		Permissions: []string{"id-token:write"}, Identity: publish.Identity,
		Env: []EnvVar{{Name: "AWS_REGION", Value: region},
			s3Env(ev("BUCKET"), cd.CandidateBucket, cd.CandidateBucketVar)},
		Outputs: []JobOutput{{Name: "ref", Step: "upload"}},
		Steps: []Step{
			{ID: "download", Name: "Get scanned package", Kind: StepDownload, Artifact: "scanned-package"},
			stepByID(publish, "cloud-login"),
			{ID: "upload", Name: "Upload candidate package", Kind: StepRun, Tool: "awscli", Output: "candidate-ref.txt", OutputName: "ref",
				Run: strings.Join([]string{
					`sha=$(cat package.zip.sha256)`,
					`key="` + cd.PackagePrefix + `/$sha/package.zip"`,
					`# The key names the content: the same bytes always get the same key.`,
					awsRun(img, `s3 cp package.zip "s3://$`+ev("BUCKET")+`/$key" \`),
					`  --metadata "commit=$` + ev("COMMIT") + `" --checksum-algorithm SHA256 --only-show-errors`,
					files,
					"  " + awsRun(img, `s3 cp "$f" "s3://$`+ev("BUCKET")+`/`+cd.PackagePrefix+`/$sha/$f" --only-show-errors`),
					`done`,
					`echo "s3://$` + ev("BUCKET") + `/$key" > candidate-ref.txt`,
					`echo "Candidate $(cat candidate-ref.txt)"`,
				}, "\n")},
		},
	}
}

// zipPromote copies the tested package to the release bucket, then signs it
// and attests the SBOM with the KMS key, the bundles beside it.
func zipPromote(cd *CD, publish Job, deployFirst string, region string, img func(string) string, sbom bool) Job {
	j := Job{
		ID: "promote", Name: "Promote, sign and release", Purpose: "Copy the tested package to the release bucket, sign it, attest the SBOM",
		Needs: []string{"upload-candidate", deployFirst}, PublishOnly: true,
		Permissions: []string{"contents:read", "id-token:write"}, Identity: publish.Identity,
		Env: []EnvVar{{Name: "AWS_REGION", Value: region},
			s3Env(ev("BUCKET"), cd.ReleaseBucket, cd.ReleaseBucketVar),
			{Name: ev("CANDIDATE"), Output: "upload-candidate.ref"}},
		Steps: []Step{
			{ID: "checkout", Name: "Check out signing config", Kind: StepCheckout},
			{ID: "download", Name: "Get scanned package", Kind: StepDownload, Artifact: "scanned-package"},
			stepByID(publish, "cloud-login"),
			{ID: "check", Name: "Check it is the package that was deployed", Kind: StepRun, Run: strings.Join([]string{
				`sha=$(sha256sum package.zip | cut -d' ' -f1)`,
				`case "$` + ev("CANDIDATE") + `" in`,
				`  */` + cd.PackagePrefix + `/"$sha"/package.zip) ;;`,
				`  *) echo "package.zip ($sha) is not the candidate $` + ev("CANDIDATE") + `." >&2; exit 1 ;;`,
				`esac`,
			}, "\n")},
		},
	}
	for _, s := range publish.Steps {
		if s.ID == "sign" || s.ID == "attest-sbom" {
			j.Steps = append(j.Steps, s)
		}
	}
	files := "package.zip.sha256 package.zip.sig.json"
	if sbom {
		files += " package.zip.att.json sbom.spdx.json"
	}
	if cd.ObjStore() {
		j.Purpose = "Upload the tested package to the release " + map[bool]string{true: "bucket", false: "container"}[cd.GCS] + ", sign it, attest the SBOM"
		j.Env = append(cd.storeEnv(true), EnvVar{Name: ev("CANDIDATE"), Output: "upload-candidate.ref"})
		for i, st := range j.Steps {
			if st.ID == "sign" {
				j.Steps = append(j.Steps[:i:i], append([]Step{refreshLogin(stepByID(publish, "cloud-login"))}, j.Steps[i:]...)...)
				break
			}
		}
		j.Steps = append(j.Steps,
			Step{ID: "copy", Name: "Upload to the release " + map[bool]string{true: "bucket", false: "container"}[cd.GCS] + " (the same bytes)", Kind: StepRun, Tool: cd.storeTool(), Run: strings.Join([]string{
				`# The checked package, then the signature files beside it.`,
				`KEY="` + cd.PackagePrefix + `/$(cat package.zip.sha256)"`,
				`export KEY`,
				storeFiles(cd, img, "upload", "package.zip "+files),
				`echo "` + cd.storeBase() + `/$KEY/package.zip" > package-ref.txt`,
				`echo "Released $(cat package-ref.txt)"`,
			}, "\n")},
			Step{ID: "upload-release", Name: "Hand the release to CD", Kind: StepUpload,
				Artifact: "release-ref", Paths: []string{"package-ref.txt"}, PublishOnly: true})
		return j
	}
	j.Steps = append(j.Steps,
		Step{ID: "copy", Name: "Copy to the release bucket (same bytes)", Kind: StepRun, Tool: "awscli", Run: strings.Join([]string{
			`sha=$(cat package.zip.sha256)`,
			`release="s3://$` + ev("BUCKET") + `/` + cd.PackagePrefix + `/$sha"`,
			`# Server-side copy of the deployed candidate, then the signature files beside it.`,
			awsRun(img, `s3 cp "$`+ev("CANDIDATE")+`" "$release/package.zip" \`),
			`  --metadata "commit=$` + ev("COMMIT") + `" --metadata-directive REPLACE --checksum-algorithm SHA256 --only-show-errors`,
			`for f in ` + files + `; do`,
			"  " + awsRun(img, `s3 cp "$f" "$release/$f" --only-show-errors`),
			`done`,
			`echo "$release/package.zip" > package-ref.txt`,
			`echo "Released $(cat package-ref.txt)"`,
		}, "\n")},
		Step{ID: "upload-release", Name: "Hand the release to CD", Kind: StepUpload,
			Artifact: "release-ref", Paths: []string{"package-ref.txt"}, PublishOnly: true})
	return j
}

// zipVerifySteps check a package reference from CD, download the package
// and its signature files, and verify them, before a later environment's
// deploy.
func zipVerifySteps(cd *CD, first, title string, img func(string) string, sbom bool) []Step {
	keyPath := "/work/" + brand.Dir + "/cosign.pub"
	ref := ev("PACKAGE_REF")
	verify := func(cmd, bundle string) string {
		return strings.Join([]string{
			`docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -v "$PWD:/work:ro" \`,
			"  " + img("cosign") + ` \`,
			"  " + cmd + " --key " + keyPath + " --bundle /work/" + bundle + ` --insecure-ignore-tlog=true \`,
			`  /work/package.zip`,
		}, "\n")
	}
	if cd.ObjStore() {
		check := Step{ID: "check-ref", Name: "Check the package comes from the release container", Kind: StepRun, Run: strings.Join([]string{
			`# Only released packages (promoted by CI after ` + first + ` passed) may go further.`,
			`case "$` + ev("STORAGE_ACCOUNT") + `" in *[!a-z0-9]*|"") echo "Storage account name: lowercase letters and digits only." >&2; exit 1 ;; esac`,
			`release_re="^https://$` + ev("STORAGE_ACCOUNT") + `\.blob\.core\.windows\.net/` + regexp.QuoteMeta(cd.ReleaseBucket) + `/` + packageKeyPattern(cd.PackagePrefix) + `$"`,
			`if [ "$(printf '%s\n' "$` + ref + `" | grep -Ex "$release_re")" != "$` + ref + `" ]; then`,
			`  echo "Refusing $` + ref + `: not a release package of ` + cd.PackagePrefix + ` in container ` + cd.ReleaseBucket + ` of $` + ev("STORAGE_ACCOUNT") + `." >&2`,
			`  exit 1`,
			`fi`,
			`test -s ` + brand.Dir + `/cosign.pub || { echo "` + brand.Dir + `/cosign.pub is missing: see ` + brand.Dir + `/NEXT_STEPS.md." >&2; exit 1; }`,
		}, "\n")}
		if cd.GCS {
			check = Step{ID: "check-ref", Name: "Check the package comes from the release bucket", Kind: StepRun, Run: strings.Join([]string{
				`# Only released packages (promoted by CI after ` + first + ` passed) may go further.`,
				`case "$` + ev("BUCKET") + `" in *[!a-z0-9._-]*|"") echo "Bucket name: lowercase letters, digits, dots, hyphens and underscores only." >&2; exit 1 ;; esac`,
				`bucket_re=$(printf '%s' "$` + ev("BUCKET") + `" | sed 's/[.]/\\./g')`,
				`release_re="^gs://$bucket_re/` + packageKeyPattern(cd.PackagePrefix) + `$"`,
				`if [ "$(printf '%s\n' "$` + ref + `" | grep -Ex "$release_re")" != "$` + ref + `" ]; then`,
				`  echo "Refusing $` + ref + `: not a release package of ` + cd.PackagePrefix + ` in gs://$` + ev("BUCKET") + `." >&2`,
				`  exit 1`,
				`fi`,
				`test -s ` + brand.Dir + `/cosign.pub || { echo "` + brand.Dir + `/cosign.pub is missing: see ` + brand.Dir + `/NEXT_STEPS.md." >&2; exit 1; }`,
			}, "\n")}
		}
		steps := []Step{
			check,
			blobDownload(cd, ref, "package.zip package.zip.sig.json"+map[bool]string{true: " package.zip.att.json", false: ""}[sbom], img),
		}
		steps = append(steps, Step{ID: "verify", Name: "Verify signature (Cosign, public key in " + brand.Dir + "/cosign.pub)", Kind: StepRun, Tool: "cosign",
			Gate: &Gate{Stage: "Signature (" + title + ")", Tool: "cosign", Rule: "package not signed with the release key", Enforce: true},
			Run:  "# --insecure-ignore-tlog: packages are signed without a public transparency log.\n" + verify("verify-blob", "package.zip.sig.json")})
		if sbom {
			steps = append(steps, Step{ID: "verify-sbom", Name: "Verify SBOM attestation (Cosign)", Kind: StepRun, Tool: "cosign",
				Gate: &Gate{Stage: "SBOM attestation (" + title + ")", Tool: "cosign", Rule: "no signed SPDX SBOM", Enforce: true},
				Run:  verify("verify-blob-attestation --type spdxjson", "package.zip.att.json")})
		}
		return steps
	}
	steps := []Step{
		{ID: "check-ref", Name: "Check the package comes from the release bucket", Kind: StepRun, Run: strings.Join([]string{
			`# Only released packages (promoted by CI after ` + first + ` passed) may go further.`,
			`bucket_re=$(printf '%s' "$` + ev("RELEASE_BUCKET") + `" | sed 's/[.]/\\./g')`,
			`release_re="^s3://$bucket_re/` + packageKeyPattern(cd.PackagePrefix) + `$"`,
			`if [ "$(printf '%s\n' "$` + ref + `" | grep -Ex "$release_re")" != "$` + ref + `" ]; then`,
			`  echo "Refusing $` + ref + `: not a release package of ` + cd.PackagePrefix + ` in s3://$` + ev("RELEASE_BUCKET") + `." >&2`,
			`  exit 1`,
			`fi`,
			`test -s ` + brand.Dir + `/cosign.pub || { echo "` + brand.Dir + `/cosign.pub is missing: see ` + brand.Dir + `/NEXT_STEPS.md." >&2; exit 1; }`,
		}, "\n")},
		{ID: "download", Name: "Download the package and its signature", Kind: StepRun, Tool: "awscli", Run: strings.Join([]string{
			`dir="${` + ref + `%/package.zip}"`,
			`for f in package.zip package.zip.sig.json` + map[bool]string{true: " package.zip.att.json", false: ""}[sbom] + `; do`,
			"  " + awsRun(img, `s3 cp "$dir/$f" "$f" --only-show-errors`),
			`done`,
			`sha=$(sha256sum package.zip | cut -d' ' -f1)`,
			`case "$` + ref + `" in`,
			`  */"$sha"/package.zip) ;;`,
			`  *) echo "Downloaded package has SHA-256 $sha, not the one its key names." >&2; exit 1 ;;`,
			`esac`,
		}, "\n")},
		{ID: "verify", Name: "Verify signature (Cosign, public key in " + brand.Dir + "/cosign.pub)", Kind: StepRun, Tool: "cosign",
			Gate: &Gate{Stage: "Signature (" + title + ")", Tool: "cosign", Rule: "package not signed with the release key", Enforce: true},
			Run:  "# --insecure-ignore-tlog: packages are signed without a public transparency log.\n" + verify("verify-blob", "package.zip.sig.json")},
	}
	if sbom {
		steps = append(steps, Step{ID: "verify-sbom", Name: "Verify SBOM attestation (Cosign)", Kind: StepRun, Tool: "cosign",
			Gate: &Gate{Stage: "SBOM attestation (" + title + ")", Tool: "cosign", Rule: "no signed SPDX SBOM", Enforce: true},
			Run:  verify("verify-blob-attestation --type spdxjson", "package.zip.att.json")})
	}
	return steps
}

func stepByID(j Job, id string) Step {
	for _, s := range j.Steps {
		if s.ID == id {
			return s
		}
	}
	panic("no step " + id + " in job " + j.ID)
}

// flowLabels are the diagram labels of the publish, promote and release
// arrows: digests for images, content-addressed objects for zip packages.
func (p *Pipeline) flowLabels() (push, promote, release string) {
	if p.Zip {
		return "upload by sha256", "copy, sign", "release package"
	}
	return "push by digest", "copy digest, sign", "release by digest"
}

// zipWhere is the bucket lines of the storage box of a zip pipeline.
func (p *Pipeline) zipWhere() []string {
	if p.CD == nil {
		return []string{"candidate and release buckets"}
	}
	if p.CD.Blob {
		return []string{
			"account: " + p.CD.accountText(),
			"containers: " + p.CD.CandidateBucket + ", " + p.CD.ReleaseBucket,
		}
	}
	return []string{
		"candidate: " + bucketText(p.CD.CandidateBucket, p.CD.CandidateBucketVar),
		"release: " + bucketText(p.CD.ReleaseBucket, p.CD.ReleaseBucketVar),
	}
}

// CandidateText and ReleaseText name the buckets for documents: the bucket,
// or the CI variable that holds it.
func (cd *CD) CandidateText() string {
	if cd.Blob {
		return "container " + cd.CandidateBucket + " of " + cd.accountText()
	}
	return bucketText(cd.CandidateBucket, cd.CandidateBucketVar)
}
func (cd *CD) ReleaseText() string {
	if cd.Blob {
		return "container " + cd.ReleaseBucket + " of " + cd.accountText()
	}
	return bucketText(cd.ReleaseBucket, cd.ReleaseBucketVar)
}
