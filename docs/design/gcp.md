# Design: Google Cloud (milestone E, part 2)

Status: **approved** (2026-12-07, owner chose option A as recommended); **built** in template sets 0.33.0 to 0.39.0 (see SPEC.md).
Part 1 (Workload Identity Federation, Artifact Registry, Cloud KMS, GKE with
GitOps) is built on GitHub Actions in template set 0.33.0.

SPEC section 5 names Google Cloud as the third cloud, after AWS and Azure,
with VMs, functions, managed containers and Kubernetes (GKE). This page says
how the golden path maps onto Google Cloud, in what order to build it, and
what stays the same. It follows the shape of `azure.md`, which the owner
approved as option A.

## 1. What does not change

- The engine plans one CI-neutral pipeline; the four CI systems render it.
  Gates, scans, SBOM, candidate then release, first environment from CI and
  the rest from CD, approvals, smoke tests and rollback by hand all stay.
- GP Studio still creates nothing in the cloud. A `gcp-permissions.md` (like
  `aws-permissions.md` and `azure-permissions.md`) lists the workload identity
  pools, providers, service accounts and IAM bindings the team's IaC must
  provide.
- No stored secrets: every job signs in with its CI system's OIDC token. No
  service account keys anywhere.

## 2. Identity: Workload Identity Federation

One **workload identity pool** for the project's pipelines, with one
**provider** per CI system (OIDC issuer). Each provider has an **attribute
condition** that admits only this repository (Google requires a condition for
GitHub providers), so a token from another repository on the same issuer is
refused before any binding is read.

Two ways to grant access; GP Studio would generate one of them (section 8):

- **Service account impersonation (recommended).** One service account per
  role (CI, and one deploy account per environment), as the AWS roles and the
  Azure managed identities do. Each account grants
  `roles/iam.workloadIdentityUser` to exactly one federated subject, and the
  account holds the resource roles. Every Google API and every tool (gcloud,
  crane, Cosign's `gcpkms://`, kubectl) works with it, and the permissions
  page reads the same as on AWS and Azure.
- **Direct resource access.** Roles bound to the federated principal itself
  (`principal://iam.googleapis.com/projects/<n>/locations/global/workloadIdentityPools/<pool>/subject/<subject>`).
  Google's documentation now recommends this, and it needs no service accounts.
  Google documents that some APIs have limitations under direct federation,
  and a principal set cannot be named the way an account can.

| CI system | Issuer | Subject (CI, deploy) |
|---|---|---|
| GitHub Actions | `token.actions.githubusercontent.com` | `repo:<owner>/<repo>:ref:refs/heads/<default>`, `repo:<owner>/<repo>:environment:<env>` |
| GitLab CI | the GitLab address | `project_path:<group>/<project>:ref_type:branch:ref:<default>` (CI and deploy, as on AWS and Azure) |
| Azure DevOps | `vstoken.dev.azure.com/<org id>` | `sc://<org>/<project>/<service connection>`, one connection per account; Azure DevOps has no Google connection type, so how a job gets that token is to be proven first (section 8) |
| Jenkins | the Jenkins OIDC issuer | the default-branch job, as on AWS and Azure |

Sign-in: `google-github-actions/auth` (GitHub, pinned by SHA) and, on the
other three CI systems, a credential configuration file (`external_account`,
written by the job, with the token in a file) that gcloud and the Google
client libraries read as Application Default Credentials. The token is
refreshed before signing, as on Azure.

## 3. Registry: Artifact Registry

- Candidate and release as **two Docker repositories** in one project and
  region, `<name>-candidate` and `<name>`
  (`<region>-docker.pkg.dev/<project>/<repo>/<image>@sha256:...`). Each
  repository is its own IAM resource, so per-repository permissions need no
  extra mode (Azure needed ABAC for this). CI writes both; the first
  environment reads the candidate; later environments read the release only.
- Immutable tags on, and a cleanup policy that deletes candidates after
  30 days.
- Promote copies by digest with `crane` (as on AWS and Azure), after
  `gcloud auth print-access-token` feeds `docker login`.
- Option: a remote repository as a pull-through mirror for base images,
  in place of the Harbor mirror (later, if a client asks).

## 4. Signing: Cloud KMS

`cosign sign --key gcpkms://projects/<p>/locations/<l>/keyRings/<r>/cryptoKeys/<k>/cryptoKeyVersions/<v>`
with an `EC_SIGN_P256_SHA256` key (protection level HSM if the client wants
it). The CI account gets `roles/cloudkms.signer` and
`roles/cloudkms.publicKeyViewer` on that key only. CD verifies with the
committed `cosign.pub`, as on AWS and Azure, so deploy accounts need no KMS
access. Zip packages are signed the same way with `sign-blob`.

Option for later: **Binary Authorization** on GKE and Cloud Run, with an
attestor that uses the same KMS key, so the platform itself refuses unsigned
images. It adds a second enforcement point to CD's check; it is not needed
for the first build.

## 5. Deploy targets, in build order

1. **GKE with GitOps (Argo CD, Flux).** The `kubernetes` target is already
   cloud-neutral apart from the registry and the account that verifies
   signatures, so it comes almost for free, as AKS did. Nodes pull with their
   node service account (or Workload Identity for GKE), scoped to the release
   repository.
2. **Cloud Run services** (managed containers, the counterpart of ECS and
   Container Apps): `gcloud run deploy --image <repo>@sha256:... --no-traffic
   --tag candidate` on an existing service, wait until the new revision is
   ready, smoke test it at its tag URL, then move all traffic to it. The
   previous revision stays, so rollback moves traffic back. The deploy
   account has `roles/run.developer` on that one service and
   `roles/iam.serviceAccountUser` on the service's runtime account only.
3. **Cloud Run functions, as images.** A source deploy builds the function on
   Google's side with Cloud Build: the package that runs would not be the one
   CI scanned and signed. So functions get the Dockerfile route (the
   language's existing Dockerfile, or Google's buildpacks run in CI) and
   deploy exactly like a Cloud Run service. No separate zip flow.
4. **Compute Engine managed instance groups** from images, the counterpart
   of `ec2-asg` and `vmss`: CI bakes the zip package into an image (temporary
   VM, no external IP, startup script installs from Cloud Storage), CD makes
   a new instance template and runs a rolling update of the group. Zip
   packages live in **Cloud Storage** buckets (candidate and release), with
   the same content-addressed names as on S3 and Blob Storage.

Not planned: App Engine (superseded by Cloud Run for new work) and single
VMs updated in place (managed instance groups cover them).

## 6. What the team's IaC provides

The project(s), the workload identity pool and providers, the service
accounts and their bindings, the Artifact Registry repositories, the KMS key
ring and key, the Cloud Storage buckets for zip targets, and per environment
the GKE cluster with Argo CD or Flux, the Cloud Run service (with its runtime
account), or the instance group with its health check. `gcp-permissions.md`
lists each binding at its narrowest scope, and the Terraform `ignore_changes`
needed so the IaC does not roll a release back (Cloud Run image and traffic,
instance group template).

## 7. Settings

`cloud.provider: gcp`, `cloud.project_id` and `cloud.project_number` (may be
left blank and read from CI variables), `cloud.region`, `cloud.workload_pool`
and per-CI provider ID, `cloud.kms_key` (full key version name);
`registry.type: artifact-registry` with `registry.location`. Service account
emails are CI variables (not secrets), as role ARNs and client IDs are.
Deploy environments may each be in their own project.

## 8. Choices for the owner

- **A (recommended):** as above. Workload Identity Federation with one
  service account per role, Artifact Registry with a candidate and a release
  repository, Cloud KMS signing, and targets in the order GKE GitOps, Cloud
  Run, Cloud Run functions as images, managed instance groups. Each target
  lands on all four CI systems before the next starts, as with Azure.
- **B:** the same, but with direct resource access (no service accounts).
  Fewer resources to manage and Google's current advice, but some APIs and
  tools have limitations under direct federation and the permissions page
  becomes a list of principal strings. Could be added later as a setting.
- **C:** GKE GitOps and Cloud Run only for now; instance groups wait until a
  client needs them.

Also to decide: whether Binary Authorization should be built with the first
Cloud Run target or left for later (recommended: later, section 4).

**To verify on a real project before calling it done:** Cosign `gcpkms://`
with an `external_account` credential on GitLab, Jenkins and Azure DevOps;
the Azure DevOps OIDC token against a Google provider; and Cloud Run tag
URLs reachable from the runners for the pre-traffic smoke test.
