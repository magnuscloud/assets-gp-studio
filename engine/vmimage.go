package engine

import (
	"strings"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// Azure VM Scale Sets from gallery images (target vmss): the Azure
// counterpart of ec2-asg (ami.go). The zip flow with Blob Storage, plus:
//
//	bake     after upload-candidate: a temporary VM installs the candidate
//	         package through Run Command (vm-install.sh), is generalized and
//	         captured as an Azure Compute Gallery image version, then deleted
//	deploy   the scale set's model gets the image version; its Rolling
//	         upgrade policy rolls it out
//	promote  as for zips, plus image.json {image_id, package_sha256},
//	         signed with the release key beside the package
//	CD       verifies the package and image.json, and that image.json
//	         names the package's SHA-256, before it deploys the image

//
// Compute Engine managed instance groups (target mig) bake the same way into
// a Compute Engine image (temporary VM with a startup script, no external
// IP), keep the packages in Cloud Storage, and roll out a new instance
// template with the group's rolling update.

const imageIDPattern = `/subscriptions/[^/]+/resourceGroups/[^/]+/providers/Microsoft\.Compute/galleries/[^/]+/images/[^/]+/versions/[0-9]+\.[0-9]+\.[0-9]+`

// gceImagePattern is a Compute Engine image's resource name.
const gceImagePattern = `projects/[a-z][a-z0-9-]{4,28}[a-z0-9]/global/images/[a-z]([-a-z0-9]{0,61}[a-z0-9])?`

// imagePattern is the image reference image.json holds on this cloud.
func (cd *CD) imagePattern() string {
	if cd.GCS {
		return gceImagePattern
	}
	return imageIDPattern
}

// imageBake returns the bake job: candidate package in, image version out.
func imageBake(cd *CD, publish Job, script func(string) string) Job {
	v := func(n string) EnvVar { return EnvVar{Name: ev(n), Var: ev(n)} }
	if cd.GCS {
		return Job{
			ID: "bake", Name: "Bake image", Purpose: "Install the candidate package on a temporary VM and capture it as a Compute Engine image",
			Needs: []string{"upload-candidate"}, PublishOnly: true, Timeout: 90,
			Permissions: []string{"contents:read", "id-token:write"}, Identity: publish.Identity,
			Env: []EnvVar{{Name: ev("CANDIDATE"), Output: "upload-candidate.ref"},
				v("BAKE_ZONE"), v("BAKE_SUBNET"), v("BAKE_SERVICE_ACCOUNT"), v("IMAGE_FAMILY")},
			Outputs: []JobOutput{{Name: "image", Step: "bake"}},
			Steps: []Step{
				{ID: "checkout", Name: "Check out bake scripts", Kind: StepCheckout},
				stepByID(publish, "cloud-login"),
				{ID: "bake", Name: "Bake image (temporary VM, startup script, no external IP)", Kind: StepRun, Tool: "gcloud",
					Output: "image-id.txt", OutputName: "image",
					Run: `sh ` + script("image-bake.sh") + ` "$` + ev("CANDIDATE") + `"`},
			},
		}
	}
	return Job{
		ID: "bake", Name: "Bake image", Purpose: "Install the candidate package on a temporary VM and capture it as a gallery image version",
		Needs: []string{"upload-candidate"}, PublishOnly: true, Timeout: 90,
		Permissions: []string{"contents:read", "id-token:write"}, Identity: publish.Identity,
		Env: []EnvVar{{Name: ev("CANDIDATE"), Output: "upload-candidate.ref"},
			v("BAKE_RESOURCE_GROUP"), v("BAKE_SUBNET"), v("BAKE_IDENTITY"), v("GALLERY_IMAGE")},
		Outputs: []JobOutput{{Name: "image", Step: "bake"}},
		Steps: []Step{
			{ID: "checkout", Name: "Check out bake scripts", Kind: StepCheckout},
			stepByID(publish, "cloud-login"),
			{ID: "bake", Name: "Bake image (temporary VM, Run Command, no inbound access)", Kind: StepRun, Tool: "azcli",
				Output: "image-id.txt", OutputName: "image",
				Run: `sh ` + script("image-bake.sh") + ` "$` + ev("CANDIDATE") + `"`},
		},
	}
}

// imagePromoteSteps write and sign image.json beside the release package.
// They go after the promote job's upload step, which wrote package-ref.txt
// and exported nothing, so they set KEY again.
func imagePromoteSteps(cd *CD, sign Step, img func(string) string) []Step {
	sign.ID, sign.Name = "sign-image", "Sign image.json (Cosign sign-blob, Azure Key Vault key)"
	if cd.GCS {
		sign.Name = "Sign image.json (Cosign sign-blob, Cloud KMS key)"
	}
	sign.Run = strings.ReplaceAll(sign.Run, "package.zip.sig.json package.zip", "image.json.sig.json image.json")
	id := ev("IMAGE_ID")
	return []Step{
		{ID: "image-json", Name: "Write image.json (image" + map[bool]string{true: "", false: " version"}[cd.GCS] + ", package SHA-256)", Kind: StepRun, Run: strings.Join([]string{
			`printf '%s\n' "$` + id + `" | grep -Eqx '` + cd.imagePattern() + `' || { echo "Not ` + map[bool]string{true: "a Compute Engine image", false: "a gallery image version"}[cd.GCS] + `: $` + id + `" >&2; exit 1; }`,
			`printf '{"image_id":"%s","package_sha256":"%s"}\n' "$` + id + `" "$(cat package.zip.sha256)" > image.json`,
			`cat image.json`,
		}, "\n")},
		sign,
		{ID: "upload-image", Name: "Put image.json and its signature beside the release", Kind: StepRun, Tool: cd.storeTool(), Run: strings.Join([]string{
			`KEY="` + cd.PackagePrefix + `/$(cat package.zip.sha256)"`,
			`export KEY`,
			storeFiles(cd, img, "upload", "image.json image.json.sig.json"),
		}, "\n")},
	}
}

// imageVerifySteps run in CD after the package's own checks: they download
// image.json beside the release, verify its signature, check it names this
// package, and write image-id.txt for the deploy step.
func imageVerifySteps(cd *CD, title string, img func(string) string) []Step {
	return []Step{
		{ID: "download-image", Name: "Download image.json and its signature", Kind: StepRun, Tool: cd.storeTool(), Run: strings.Join([]string{
			`KEY="` + cd.PackagePrefix + `/$(sha256sum package.zip | cut -d' ' -f1)"`,
			`export KEY`,
			storeFiles(cd, img, "download", "image.json image.json.sig.json"),
		}, "\n")},
		{ID: "verify-image", Name: "Verify image.json signature (Cosign)", Kind: StepRun, Tool: "cosign",
			Gate: &Gate{Stage: "Image record (" + title + ")", Tool: "cosign", Rule: "image.json not signed with the release key, or names another package", Enforce: true},
			Run: strings.Join([]string{
				`docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -v "$PWD:/work:ro" \`,
				"  " + img("cosign") + ` \`,
				"  verify-blob --key /work/" + brand.Dir + `/cosign.pub --bundle /work/image.json.sig.json --insecure-ignore-tlog=true \`,
				`  /work/image.json`,
			}, "\n")},
		{ID: "image-id", Name: "Check image.json names this package", Kind: StepRun, Tool: "jq", Run: strings.Join([]string{
			`field() { docker run --rm -i ` + img("jq") + ` -r "$1" < image.json; }`,
			`sha=$(sha256sum package.zip | cut -d' ' -f1)`,
			`if [ "$(field .package_sha256)" != "$sha" ]; then`,
			`  echo "image.json is for another package: $(cat image.json)" >&2`,
			`  exit 1`,
			`fi`,
			`field .image_id | grep -Ex '` + cd.imagePattern() + `' > image-id.txt || { echo "image.json has no valid image_id." >&2; exit 1; }`,
			`echo "Image $(cat image-id.txt) holds package $sha"`,
		}, "\n")},
	}
}
