package engine

import (
	"strings"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// EC2 from AMIs (target ec2-asg; docs/design/ec2-ami.md, approved by the
// owner 2026-12-06). The zip flow, plus:
//
//	bake     after upload-candidate: a temporary instance in the CI
//	         account installs the candidate package through SSM Run
//	         Command (the ec2 target's install script), is stopped and
//	         imaged into an encrypted AMI, then terminated
//	deploy   a new launch template version with the AMI, then an Auto
//	         Scaling instance refresh with automatic rollback
//	promote  as for zips, plus: share the AMI with the later accounts and
//	         write ami.json {ami_id, region, package_sha256}, signed with
//	         the release key beside the package
//	CD       verifies the package and ami.json, and that ami.json names
//	         the package's SHA-256, before it deploys the AMI it names

const amiIDPattern = `ami-[0-9a-f]{8,17}`

// amiBake returns the bake job: candidate package in, AMI ID out.
func amiBake(publish Job, region string, script func(string) string) Job {
	return Job{
		ID: "bake", Name: "Bake AMI", Purpose: "Install the candidate package on a temporary instance and image it into an encrypted AMI",
		Needs: []string{"upload-candidate"}, PublishOnly: true, Timeout: 90,
		Permissions: []string{"contents:read", "id-token:write"}, Identity: publish.Identity,
		Env: []EnvVar{{Name: "AWS_REGION", Value: region},
			{Name: ev("CANDIDATE"), Output: "upload-candidate.ref"},
			{Name: ev("BAKE_SUBNET"), Var: ev("BAKE_SUBNET")},
			{Name: ev("BAKE_INSTANCE_PROFILE"), Var: ev("BAKE_INSTANCE_PROFILE")},
			{Name: ev("AMI_KMS_KEY"), Var: ev("AMI_KMS_KEY")}},
		Outputs: []JobOutput{{Name: "ami", Step: "bake"}},
		Steps: []Step{
			{ID: "checkout", Name: "Check out bake scripts", Kind: StepCheckout},
			stepByID(publish, "cloud-login"),
			{ID: "bake", Name: "Bake AMI (temporary instance, SSM Run Command, no inbound access)", Kind: StepRun, Tool: "awscli",
				Output: "ami-id.txt", OutputName: "ami",
				Run: `sh ` + script("ami-bake.sh") + ` "$` + ev("CANDIDATE") + `"`},
		},
	}
}

// amiPromoteSteps share the tested AMI with the later accounts, then write
// and sign ami.json beside the release package. They go after the promote
// job's copy step, which wrote package-ref.txt.
func amiPromoteSteps(sign Step, img func(string) string) []Step {
	sign.ID, sign.Name = "sign-ami", "Sign ami.json (Cosign sign-blob, AWS KMS key)"
	sign.Run = strings.ReplaceAll(sign.Run, "package.zip.sig.json package.zip", "ami.json.sig.json ami.json")
	ami := ev("AMI_ID")
	return []Step{
		{ID: "share-ami", Name: "Share the AMI with the later accounts", Kind: StepRun, Tool: "awscli", Run: strings.Join([]string{
			`printf '%s\n' "$` + ami + `" | grep -Eqx '` + amiIDPattern + `' || { echo "Not an AMI ID: $` + ami + `" >&2; exit 1; }`,
			`accounts=$(printf '%s' "${` + ev("AMI_SHARE_ACCOUNTS") + `:-}" | tr ',' ' ')`,
			`for a in $accounts; do`,
			`  printf '%s\n' "$a" | grep -Eqx '[0-9]{12}' || { echo "` + ev("AMI_SHARE_ACCOUNTS") + `: $a is not an AWS account ID." >&2; exit 1; }`,
			"  " + awsRun(img, `ec2 modify-image-attribute --image-id "$`+ami+`" \`),
			`    --launch-permission "Add=[{UserId=$a}]"`,
			`  echo "Shared $` + ami + ` with $a"`,
			`done`,
			`[ -n "$accounts" ] || echo "` + ev("AMI_SHARE_ACCOUNTS") + ` is empty: the AMI stays in this account only."`,
		}, "\n")},
		{ID: "ami-json", Name: "Write ami.json (AMI, region, package SHA-256)", Kind: StepRun, Run: strings.Join([]string{
			`printf '{"ami_id":"%s","region":"%s","package_sha256":"%s"}\n' "$` + ami + `" "$AWS_REGION" "$(cat package.zip.sha256)" > ami.json`,
			`cat ami.json`,
		}, "\n")},
		sign,
		{ID: "upload-ami", Name: "Put ami.json and its signature beside the release", Kind: StepRun, Tool: "awscli", Run: strings.Join([]string{
			`release=$(dirname "$(cat package-ref.txt)")`,
			`for f in ami.json ami.json.sig.json; do`,
			"  " + awsRun(img, `s3 cp "$f" "$release/$f" --only-show-errors`),
			`done`,
		}, "\n")},
	}
}

// amiVerifySteps run in CD after the package's own checks: they download
// ami.json beside the release, verify its signature, check it names this
// package and this region, and write ami-id.txt for the deploy step.
func amiVerifySteps(title, region string, img func(string) string) []Step {
	ref := ev("PACKAGE_REF")
	return []Step{
		{ID: "download-ami", Name: "Download ami.json and its signature", Kind: StepRun, Tool: "awscli", Run: strings.Join([]string{
			`dir="${` + ref + `%/package.zip}"`,
			`for f in ami.json ami.json.sig.json; do`,
			"  " + awsRun(img, `s3 cp "$dir/$f" "$f" --only-show-errors`),
			`done`,
		}, "\n")},
		{ID: "verify-ami", Name: "Verify ami.json signature (Cosign)", Kind: StepRun, Tool: "cosign",
			Gate: &Gate{Stage: "AMI record (" + title + ")", Tool: "cosign", Rule: "ami.json not signed with the release key, or names another package or region", Enforce: true},
			Run: strings.Join([]string{
				`docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -v "$PWD:/work:ro" \`,
				"  " + img("cosign") + ` \`,
				"  verify-blob --key /work/" + brand.Dir + `/cosign.pub --bundle /work/ami.json.sig.json --insecure-ignore-tlog=true \`,
				`  /work/ami.json`,
			}, "\n")},
		{ID: "ami-id", Name: "Check ami.json names this package", Kind: StepRun, Tool: "jq", Run: strings.Join([]string{
			`field() { docker run --rm -i ` + img("jq") + ` -r "$1" < ami.json; }`,
			`sha=$(sha256sum package.zip | cut -d' ' -f1)`,
			`if [ "$(field .package_sha256)" != "$sha" ] || [ "$(field .region)" != ` + shellQuote(region) + ` ]; then`,
			`  echo "ami.json is for another package or region: $(cat ami.json)" >&2`,
			`  exit 1`,
			`fi`,
			`field .ami_id | grep -Ex '` + amiIDPattern + `' > ami-id.txt || { echo "ami.json has no valid ami_id." >&2; exit 1; }`,
			`echo "AMI $(cat ami-id.txt) holds package $sha"`,
		}, "\n")},
	}
}
