# Design: Amazon EC2 from baked AMIs

Status: **approved and built** (2026-12-06, owner chose option A; template set 0.22.0).

**Change on build (owner decision 2026-12-06):** the bake uses the pinned AWS CLI and SSM Run Command instead of Packer. Packer reaches an instance through SSM only with the Session Manager plugin, which its official image lacks, and it downloads its AWS plugin on every run. The CLI path reuses the `ec2` target's install script and needs no download. It also creates no temporary security group: the bake instance uses the VPC's default group, with no key pair and no inbound access. Where this page says Packer, read `ami-bake.sh`.

SPEC (decisions 2026-12-05 and Q8) plans "AMI baked by Packer from the released zip" as a package, and "EC2 via AMI: new launch template version, Auto Scaling group instance refresh" as a target. This page says how, and what it means for the "never provision infrastructure" rule.

## 1. What runs, and what it leaves behind

- Packer starts **one temporary instance** in the CI account, in a subnet the team names, installs the package on it, snapshots it into an AMI and terminates it. Packer also creates and deletes a temporary security group (no inbound rules: it connects through SSM Session Manager, not SSH).
- What stays: the **AMI and its EBS snapshot**, which are a build artifact like an image in ECR. Nothing else: no VPC, subnet, role, Auto Scaling group or launch template is created. Those stay in the team's IaC.
- Recommendation: treat this as building an artifact, not provisioning infrastructure, since the temporary instance plays the same part as a CI runner. If the owner disagrees, skip AMIs (section 6, option B).

## 2. Flow (target `ec2-asg`)

1. CI as for the `ec2` target: package, reproducible zip, scans, SBOM, candidate upload to S3.
2. **Bake** (CI, default branch only, after the candidate upload): Packer (pinned `hashicorp/packer` image) from the team's base AMI (variable `GPSTUDIO_BASE_AMI`, or an SSM parameter such as the Amazon Linux 2023 one). It uploads the zip checked by SHA-256, runs `.gpstudio/deploy/ec2-install.sh` (the same script as the in-place target), and enables the systemd unit. The AMI is tagged with the project, the commit and the package's SHA-256, and is encrypted.
3. **Deploy to the first environment**: a new launch template version with the AMI, then an Auto Scaling **instance refresh** (minimum healthy 90%, automatic rollback on failure, checkpoints off), waiting until it succeeds; then the smoke test.
4. **Promote**: as for zips (copy to the release bucket, sign, attest). Also **share the AMI** with the later accounts (launch permission, plus the KMS grant for its snapshot) and write `ami.json` (`{ami_id, region, package_sha256}`) beside the release, **signed with the same KMS key** (`cosign sign-blob`).
5. **CD**, before each later environment: verify the package's signature as today, then verify `ami.json`'s signature and that it names the same SHA-256, then deploy that AMI ID as in step 3. CD never trusts an AMI by its tags alone.

## 3. Permissions

- **CI role** gains the Packer actions, limited where AWS allows it: `ec2:RunInstances` only with the bake tag and in the named subnet, `ec2:CreateImage`, `CreateTags`, `ModifyImageAttribute` (share), `TerminateInstances` and `Create/DeleteSecurityGroup` only on resources with the bake tag, `iam:PassRole` for the bake instance profile only, `kms:CreateGrant` on the EBS key.
- **Deploy roles**: `ec2:CreateLaunchTemplateVersion` on one launch template, `autoscaling:UpdateAutoScalingGroup`, `StartInstanceRefresh`, `Describe*` on one group, `iam:PassRole` for the instances' profile, and S3 read of the release (to verify).

## 4. What the team provides (IaC)

Base AMI, a subnet for the bake, the bake instance profile (SSM core only), a customer-managed KMS key for AMI encryption that the later accounts may use, and in each environment the launch template and Auto Scaling group (with health checks from the load balancer). An AMI lifecycle policy (Data Lifecycle Manager) removes old AMIs; GP Studio never deregisters one.

## 5. Not covered

Windows AMIs, more than one region, blue/green with two groups, and baking per environment.

## 6. Choices for the owner

- **A (recommended):** build it as above, with the temporary bake instance in the CI account.
- **B:** skip AMIs; EC2 stays in place through SSM (already built).
