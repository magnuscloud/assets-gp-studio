# Design: Microsoft Azure (milestone E, part 1)

Status: **proposed** (2026-12-06). Section 8 lists the choices for the owner.

SPEC section 5 names Azure as the second cloud, with VMs, functions, managed
containers and Kubernetes (AKS). This page says how the AWS golden path maps
onto Azure, in what order to build it, and what stays the same.

## 1. What does not change

- The engine plans one CI-neutral pipeline; the four CI systems render it.
  Gates, scans, SBOM, candidate then release, first environment from CI and
  the rest from CD, approvals, smoke tests and rollback by hand all stay.
- GP Studio still creates nothing in the cloud. An `azure-permissions.md`
  (like `aws-permissions.md`) lists the identities, role assignments and
  federated credentials the team's IaC must provide.
- No stored secrets: every job signs in with its CI system's OIDC token.

## 2. Identity: Entra workload identity federation

One **user-assigned managed identity** per role (CI, and one deploy identity
per environment), each with a **federated credential** that trusts exactly one
subject, as the AWS roles do:

| CI system | Issuer | Subject |
|---|---|---|
| GitHub Actions | `token.actions.githubusercontent.com` | `repo:<owner>/<repo>:ref:refs/heads/<default>` (CI), `repo:<owner>/<repo>:environment:<env>` (deploy) |
| GitLab CI | the GitLab address | `project_path:<group>/<project>:ref_type:branch:ref:<default>` (CI and deploy, as on AWS) |
| Azure DevOps | `vstoken.dev.azure.com/<org id>` | `sc://<org>/<project>/<service connection>`: an Azure Resource Manager service connection with workload identity federation per identity |
| Jenkins | the Jenkins OIDC issuer | the default-branch job, as on AWS |

Sign-in: `azure/login` (GitHub, pinned by SHA), the `AzureCLI@2` task
(Azure DevOps), and `az login --service-principal --federated-token` in the
pinned Azure CLI image (GitLab, Jenkins). Managed identities need no client
secret and no app registration.

## 3. Registry: Azure Container Registry

- Candidate and release as two repositories, `<name>-candidate` and `<name>`,
  in one registry, with **ABAC repository permissions** (GA since November
  2025): CI may push to both, the first environment pulls the candidate,
  later environments pull the release only. Registries still in RBAC-only
  mode would give every pull identity the whole registry, so the setup page
  asks for the ABAC mode and says why.
- Promote copies by digest with `crane` (as on AWS), after `az acr login`.
- Option: two registries (candidate, release) instead of ABAC, for teams that
  cannot switch the mode (section 8).

## 4. Signing: Azure Key Vault

`cosign sign --key azurekms://<vault>.vault.azure.net/<key>` with an EC P-256
key in Key Vault (Premium for an HSM-backed key). The CI identity gets
*Key Vault Crypto User* on that key only. CD verifies with the committed
`cosign.pub`, as on AWS, so deploy identities need no vault access. Cosign
reads the federated token through the Azure default credential chain; this is
the first thing to prove on a real tenant.

## 5. Deploy targets, in build order

1. **AKS with GitOps (Argo CD, Flux).** The `kubernetes` target already deploys
   through Git and is cloud-neutral apart from the registry and the identity
   that verifies signatures, so it comes almost for free. AKS nodes pull with
   the kubelet identity (*AcrPull*, ABAC-scoped to the release repository).
2. **Azure Container Apps** (managed containers, the Azure counterpart of ECS):
   `az containerapp update --image <registry>/<repo>@sha256:...` on an
   existing app, a new revision, wait for it to be healthy, smoke test. The
   deploy identity has a role on that one app only.
3. **Azure Functions** (zip): the zip flow with **Blob Storage** instead of S3
   (candidate and release containers, the same content-addressed keys, cosign
   `sign-blob`), deployed with `az functionapp deployment source config-zip`
   to a staging slot, then a slot swap.
4. **App Service** (container or zip), the same slot pattern.
5. **VM Scale Sets** from images, the Azure counterpart of `ec2-asg`, last.

## 6. What the team's IaC provides

Resource groups, the registry (ABAC mode), Key Vault and key, the managed
identities with their federated credentials and role assignments, and per
environment the AKS cluster with Argo CD or Flux, or the Container App, or the
Function App with a staging slot. `azure-permissions.md` lists each role
assignment at its narrowest scope, and the Terraform `ignore_changes` needed
so the IaC does not roll a release back.

## 7. Settings

`cloud.provider: azure`, `cloud.tenant_id`, `cloud.subscription_id` (may be
left blank and read from CI variables), `cloud.location`, `cloud.key_vault`
and `cloud.signing_key`; `registry.id: acr` with `registry.name`. Client IDs of
the identities are CI variables (not secrets), as role ARNs are on AWS.

## 8. Choices for the owner

- **A (recommended):** as above. Managed identities with federated
  credentials, one ACR with ABAC repository permissions, Key Vault signing,
  and targets in the order AKS GitOps, Container Apps, Functions, App
  Service, VM Scale Sets. Each target lands on all four CI systems before the
  next starts.
- **B:** the same, but with two registries (candidate and release) instead of
  ABAC. Simpler permissions, but one more registry to run and pay for.
- **C:** AKS GitOps and Container Apps only for now; functions, App Service
  and VMs wait until a client needs them.
