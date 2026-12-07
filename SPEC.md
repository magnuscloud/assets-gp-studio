# GP Studio: Project Spec

Handoff from a design discussion. Read this fully before writing code. Items marked **DECIDED** are settled; items marked **OPEN** need confirmation from the owner before you build on them.

## 1. What this is

GP Studio (Golden Path Studio) is a reusable DevSecOps asset for client engagements (owner works at Deloitte India). It **generates secure CI/CD pipeline templates** into an engineer's repo: pipeline files, policy config, and supporting setup (OIDC role, signing, SBOM).

It is a **cross-platform CLI with an optional local web UI**. It is not a hosted service. Nothing is sent off the user's machine.

Name status: **DECIDED (2026-12-06, owner): GP Studio**, tagline *"The golden path to secure delivery."* (see the decisions log). SecureFlow was the working name; the code was renamed on 2026-12-06, and older projects with SecureFlow files still load (see the decisions log). Still to do before client use: trademark/npm/PyPI/GitHub conflict check and Deloitte naming rules. Alternatives considered: SecureFlow, Golden Path Studio, Sentrail, Gildway, Pathora, PipelineForge, GoldenPath Generator, SecureScaffold. The name lives in one place, `internal/brand/brand.go`, so it is easy to rename.

## 2. Goals and non-goals

Goals
- Standardize secure delivery across a client's teams.
- Generate correct, reviewable files into the repo (dry-run + diff before writing).
- Same output from CLI and UI (one engine, thin front ends).
- Work on Windows (PowerShell), Linux, macOS, and inside CI.

Non-goals (for now)
- No hosted control plane, no accounts, no telemetry.
- No cross-account AWS access, no storing credentials or keys.
- No catalog/marketplace integration yet (planned later as a plugin that runs this same engine).

## 3. What gets generated (scope of v1 templates)

| Area | Capability |
|---|---|
| Pipeline templates | GitHub Actions reusable workflows; Jenkins shared library / Jenkinsfile |
| Code security | SAST, secret scanning, dependency (SCA) checks |
| Container security | Image scan, base-image policy, image signing (Cosign) |
| IaC security | Terraform and Kubernetes manifest scanning (e.g. Checkov / tfsec) |
| Supply chain | SBOM generation (e.g. Syft), provenance/attestation, signature verification |
| Quality gates | Severity thresholds (fail/warn), exceptions file |
| Reporting | Consolidated findings summary (HTML) |

User inputs: CI system, language/runtime, repo location, container registry, target environments, severity thresholds, SBOM/signing on/off.
Outputs: generated pipeline files, `.gpstudio/policy.yaml`, `.gpstudio/aws-permissions.md` (what the OIDC role, registry and signing key must provide; no infrastructure code), next-step instructions.

**DECIDED (2026-12-04, owner):** CI systems: GitHub Actions, GitLab CI, Azure DevOps Pipelines, Jenkins. Deploy targets (AWS): EC2, Lambda, ECS, EKS. Languages for v1: Java (Maven) and Node; more later.

**DECIDED (2026-12-05, owner):** packages and deploy targets are listed in the 2026-12-05 "CI/CD layout, packages and deploy targets" entry of the decisions log (section 12). Pipelines only deploy updated packages; the target infrastructure already exists, created by other IaC.

Delivered in milestones (see section 8); each milestone works end to end with golden tests before the next starts.

## 4. Architecture

```
gpstudio (single binary)
├── engine/      template rendering, JSON-Schema validation, policy checks, diff
├── cli/         init, validate, upgrade, assess, report, ui
├── server/      HTTP server bound to 127.0.0.1 (started by `gpstudio ui`)
├── web/         built frontend, embedded in the binary
└── templates/   versioned template set + schemas (separate dir, versioned)
```

Rules
- **One engine.** CLI, local UI, and any future plugin are thin front ends over `engine/`. No generation logic in front ends.
- **Schema-driven.** Each template ships a JSON Schema. The CLI wizard and the UI forms are generated from it. Do not hand-build forms.
- **Versioned templates.** Generated files record the template version (header comment + `.gpstudio/lock` file). `gpstudio upgrade` shows a diff between the recorded version and the latest.
- **Embed the frontend** into the binary so the user installs one file.

## 5. CLI behaviour

Commands
- `gpstudio init`: interactive wizard (arrow-key prompts) when flags are missing; fully non-interactive with flags or a config file (`--yes`, `--config gpstudio.yaml`).
- `gpstudio init --dry-run`: print the file tree and a diff, write nothing.
- `gpstudio init --overwrite-edited`: also replace generated files changed by hand since the last run (kept by default; see the 2026-12-06 safe apply entry).
- `gpstudio validate`: check an existing pipeline against the standard.
- `gpstudio upgrade`: move to a newer template version, showing a diff.
- `gpstudio assess`: analyse an existing pipeline that GP Studio did not generate and report gaps against the golden path (design: `docs/design/assess.md`).
- `gpstudio report`: produce an HTML summary of findings.
- `gpstudio ui`: start the local web UI and open the browser.

Wizard example
```
? CI system:        GitHub Actions
? Language:         Java (Maven)
? Container image:  Yes
? Registry:         ECR
? Fail build on:    High and above
? Generate SBOM:    Yes
Preview: + .github/workflows/gpstudio-ci.yml
         + .gpstudio/policy.yaml
Apply? (Y/n)
```

## 6. Local web UI

`gpstudio ui` picks a free port, starts a server, opens the browser.

Screens
1. Project: choose repo folder; auto-detect language, CI system, existing pipelines.
2. Options: schema-generated forms with sensible defaults.
3. Preview: file tree, syntax-highlighted YAML, diff against existing files.
4. Apply: write files; optionally create a branch and commit; show next steps.
5. Report (later).

API (local only): `GET /schema`, `POST /preview`, `POST /apply`.

### Security requirements (must implement, not optional)
- Bind to `127.0.0.1` only. Never `0.0.0.0`.
- Random one-time token required by the API (guards against other browser tabs/sites calling the local server).
- Restrict file writes to the chosen repo directory; block path traversal and symlink escape.
- No telemetry; no repo content leaves the machine. State this in the UI.
- Never ask for, read, or store credentials. Rely on the user's existing cloud login/OIDC.

## 7. Technology

- **Language: Go (DECIDED 2026-12-04).** Single static binary per OS (Windows and Linux required, macOS free), no runtime or admin rights, permissive-licensed dependencies, suits distribution to many engineers and client environments.
- CLI framework: Cobra. Prompts: survey or huh. Templates: Go `text/template` (or a layout that keeps templates as plain files so non-Go devs can edit them).
- Frontend (DECIDED): React + Vite + TypeScript, forms via react-jsonschema-form, YAML/diff view via CodeMirror 6, built and embedded with `go:embed`. Keep it minimal.
- Generated files always use LF line endings on every OS. CI runs tests on Windows and Linux.
- Tests: golden-file tests for generated output (input config -> expected files), schema validation tests, and server security tests (token required, path traversal rejected).
- Release: GoReleaser or equivalent producing Windows/Linux/macOS binaries.

## 8. Suggested build order

1. Repo skeleton, `engine/` with schema loading and template rendering, and golden tests.
2. Templates: GitHub Actions (Java/Maven), then Node, then one Jenkins template. Each with a JSON Schema and defaults.
3. CLI: `init` (flags + wizard), `--dry-run` with diff.
4. `validate` and `upgrade` with template version tracking.
5. `gpstudio ui`: server, token auth, `/schema` `/preview` `/apply`, minimal frontend.
6. Polish: update check, HTML `report`, packaging/release.

Do step 1 and 2 first and show the owner generated output before building the UI.

## 9. Constraints and cautions

- **Do not include any client-specific code, names, account IDs, or data** in templates or tests. Use clearly fake placeholders.
- Check licenses of any scanners or tools bundled or invoked (some, such as certain SonarQube editions, have commercial terms). Prefer invoking open-source tools as pipeline steps rather than bundling them.
- This is for an employer's client assets: keep the repo in an approved location, not personal infrastructure, before any client material is added. A personal sandbox is fine for scaffolding and fake data.
- Pin versions of actions and tools in generated pipelines (by tag, ideally by commit SHA) and explain why in comments.
- Generated pipelines must follow least privilege (`permissions:` set minimally, OIDC instead of long-lived keys).

## 10. Future (do not build yet)

- A catalog plugin that runs this engine and opens a pull request in the user's repo (part of a larger self-service platform with Terraform + GitHub Actions executors, multi-account assume-role with ExternalId, and policy-as-code guardrails).
- Additional templates: more languages, GitLab CI, Azure DevOps, Kubernetes manifest policy packs, India regulatory policy packs (RBI, DPDP, SEBI).

## 11. Open questions for the owner

1. Confirm Go vs Python.
2. **DECIDED (2026-12-06, owner):** name GP Studio. Conflict checks and naming-rule approval still pending.
3. Which CI systems and languages the first clients use (drives template order).
4. Where the repo will live (approved GitHub Enterprise?). **Distribution DECIDED (2026-12-06, owner):** GitHub Releases of this repository, opt-in update check.
5. Which scanners to standardize on (e.g. Semgrep vs CodeQL for SAST, Trivy vs Grype for images).
6. **DECIDED (2026-12-05, owner):** GP Studio generates no Terraform or other infrastructure code. See the decisions log.
7. **DECIDED (2026-12-06, owner, recommended defaults adopted):** Candidate stage details: candidate repository separate from the release repository (e.g. `<name>-candidate`, or an Artifactory `-candidate` repo); dev smoke test = HTTP health-check URL with an optional test command; CD starts automatically after CI promotes, with GitHub environment approvals before INT and before PROD.
8. **DECIDED (2026-12-06, owner, recommendation adopted):** Build order for the targets: ECS, then EKS (Argo CD, Flux), then zip packages with Lambda, EC2 and AMI, then static sites.

## 12. Decisions log

Entries use the current names (`gpstudio`, `.gpstudio/`, `GPSTUDIO_*`), including those written before the 2026-12-06 rename; that entry lists the SecureFlow names that are still read.

2026-12-04 (owner)
- Go confirmed; React + rjsf frontend embedded in the binary.
- Purpose: Deloitte asset distributed to engineers for different client engagements and used in RFPs. The binary stays generic; client-specific settings live in a config/profile file or a local policy pack, never in the tool.
- Scope: CI = GitHub Actions, GitLab CI, Azure DevOps, Jenkins. Targets = AWS EC2, Lambda, ECS, EKS.
- Scanners: open-source defaults (Gitleaks, Trivy, Checkov, Syft, Cosign); SAST is pluggable (Semgrep default, CodeQL/SonarQube optional because they may need client licences). Semgrep rules licence to be reviewed by legal.
- Release trust: signed Windows binaries (firm code-signing cert), checksums, SBOM of the tool, THIRD_PARTY_NOTICES, SECURITY.md.

### Template architecture (composable)
Pipelines are composed from modules instead of one template per combination:
`CI adapter x language (build) x security stages x deploy target`.
Each module ships its own JSON Schema fragment; the engine merges them into one schema per selection, renders a CI-neutral pipeline model (stages, jobs, steps), and the CI adapter renders that model into the CI's native file. Golden tests cover every combination.

2026-12-04 (owner, continued)
- Clouds: AWS, Azure, GCP, OCI. Target kinds per cloud: VMs, serverless functions, managed containers, Kubernetes (EKS/AKS/GKE/OKE).
- CI and CD are separate. CI builds, scans, generates SBOM/provenance, signs, and pushes artifacts (container images, VM images via Packer, function packages, optional Helm charts as OCI artifacts). CD pulls by digest, verifies signature and provenance, applies the policy gate, and deploys per environment with separate least-privilege identities. Users can generate CI only, CD only, or both.
- Kubernetes CD uses GitOps (Argo CD and Flux). Kubernetes targets also include any conformant cluster (on-prem / self-managed, e.g. Rancher/RKE2) and Red Hat OpenShift (ROSA/ARO/self-managed).
- Non-Kubernetes targets deploy through a CD pipeline in the chosen CI system.
- Languages: tier 1 = Java (Maven, Gradle; covers Kotlin), Node.js/TypeScript (npm, yarn, pnpm), Python (pip, Poetry, uv), .NET (C#), Go. Tier 2 = PHP (Composer), Ruby (Bundler), Rust (Cargo). Mobile (Android/iOS) out of scope for now.
- OCI federated (keyless) CI login to be verified; if any CI system needs a long-lived API key for OCI, ask the owner before using one.
- Cosign signing defaults to a cloud KMS key (keyless/public Rekor log optional, since it can expose image names).

### Milestones (replaces section 8 ordering for templates)
A. Engine + GitHub Actions CI (Java, Node) -> signed container image to ECR. Show owner output.
B. CD for AWS ECS (pipeline) and EKS (Argo CD, Flux). B1 (ECS) and B2 (Kubernetes with GitOps) built 2026-12-06.
C. CI + CD parts for GitLab CI, Azure DevOps, Jenkins. (GitLab CI, Azure DevOps Pipelines and Jenkins, each with ECS CD, built 2026-12-06; Kubernetes GitOps on those three built the same day, without the GitOps sync wait.)
D. Remaining tier-1 languages (Python, .NET, Go, Gradle); VM images (Packer) and function packages; EC2 and Lambda targets. (Done 2026-12-06: Go, Python with pip or uv, Java with Gradle and .NET; Lambda and EC2 (in place through SSM) with signed zip packages in S3. Poetry, pnpm and Yarn added after. Container-image Lambdas added after. Not yet: Packer VM images.)
E. Azure, then GCP, then OCI; generic Kubernetes and OpenShift.
F. CLI wizard + dry-run, validate/upgrade, local UI. Then tier-2 languages. (`validate` and `upgrade` built 2026-12-06.)

2026-12-04 (owner): Architecture confirmation step
- After options are chosen and before files are shown or written, both CLI and UI show an architecture view of the pipeline and ask the user to confirm.
- The view is generated by the engine from the same pipeline model that renders the files, so it cannot drift from the output.
- It shows: CI and CD stages in order, tools and pinned versions, quality gates and thresholds, artifacts and how they are handed over (by digest), signing/verification points, identities and permissions per stage, environments, approvals and promotion, and the files to be generated.
- CLI: text diagram in the terminal; `--arch-out` writes Mermaid/HTML. UI: rendered diagram (Mermaid bundled in the binary, works offline).
- Optionally written to `.gpstudio/architecture.md` (Mermaid renders natively on GitHub, GitLab and Azure DevOps).
- Flow: options -> architecture (confirm) -> file tree + diff -> apply. Golden tests cover the architecture output too.

2026-12-04: Milestone A notes
- Generated pipelines run each scanner as a pinned container (`docker run image@digest`), which keeps the same commands portable to GitLab, Azure DevOps and Jenkins.
- Cosign v3: private signing (no transparency log) uses a committed signing-config file without Rekor; `--tlog-upload=false` no longer works. Verification needs `--insecure-ignore-tlog=true`.
- **DECIDED 2026-12-06 (see that day's base-image entry); was OPEN:** default base images. All current distroless images carry some HIGH OS findings on most days, so `fail_on: high` blocks fresh projects until upstream rebuilds. Options: keep distroless and accept, switch default (e.g. Chainguard/Wolfi: check licence for pinned tags; Red Hat UBI micro; Alpine), or default to `fail_on: critical` with `--ignore-unfixed`.
- **To verify on a real account:** ECR `IMMUTABLE_WITH_EXCLUSION` for Cosign's `sha256-*` tags; Terraform has not been run (`terraform validate` not yet executed).

2026-12-04 (owner): local UI built ahead of milestone B
- `gpstudio ui` serves the embedded React app on 127.0.0.1 (random port), with a 32-byte one-time token passed in the URL fragment and sent as a custom header. Also enforced: Host check (DNS rebinding), Origin check, JSON-only POSTs, 1 MiB body limit, strict CSP (no eval), no CORS.
- The repo directory is fixed when the UI starts (`--dir`); the browser cannot choose arbitrary paths. Apply regenerates files on the server from the config; it never writes paths or content sent by the browser.
- Forms are generated from the merged JSON Schema (rjsf). The server's engine is the only validator; the form uses a CSP-safe matcher instead of compiling schemas at runtime.
- The UI draws the architecture natively from the pipeline model (clickable job cards with tools, gates, permissions and identities), plus the CLI text view; `.gpstudio/architecture.md` keeps the Mermaid diagram for repos.
- Apply also writes `gpstudio.yaml`, so `gpstudio init` reproduces the same output.
- Not yet in the UI: creating a branch and commit, and the Report screen.

2026-12-05 (owner request; design to be confirmed): customer registries and image mirrors
- Clients use their own registries (ECR, Harbor, Artifactory, Nexus, ...). The publish registry is now its own module section, `registry.type`: `ecr` (OIDC session, no stored credentials), `harbor`, or `oci` (any other OCI registry). `cloud.ecr_repository` / `cloud.create_ecr_repository` moved to `registry.repository` / `registry.create_repository`.
- Harbor and other registries log in with a robot account: name in a CI variable, token in a CI secret that the user creates. The tool never asks for or sees the value. The architecture view and NEXT_STEPS warn that this is a long-lived token (limit scope, set expiry, rotate).
- The publish job only gets a cloud identity (OIDC, `id-token: write`, Terraform) when it needs one: ECR push or KMS signing. A non-ECR registry without signing has no cloud access and no Terraform file.
- `mirror.registries` maps public registries (docker.io, ghcr.io, gcr.io, ...) to the client's pull-through cache or proxy (ECR pull-through cache, Harbor proxy project, Artifactory remote, Nexus proxy). Every scanner and base image is rewritten and keeps its digest pin. Trivy's vulnerability databases are fetched through the ghcr.io mirror. `mirror.required: true` fails generation if anything would still come from a public registry.
- `mirror.login: basic` adds a pull-only robot-account login to every job that pulls images. Fork PRs get no secrets, so they cannot pull through an authenticated mirror.
- Language modules declare their Dockerfile base images (`base_images` in module.yaml), so the engine knows every image a pipeline pulls.
- **DECIDED 2026-12-06: deferred, keep `login: none`; was OPEN:** an ECR pull-through cache with OIDC login would give the PR jobs (build, scan) a read-only cloud identity. Today only the publish job has one. Until decided, use `login: none` with runners that already have ECR pull access (self-hosted runners with an instance role and credential helper).
- **To verify on a real registry:** Harbor proxy projects serving Trivy's OCI database artifacts; Cosign signatures and attestations stored in Harbor/Artifactory.

2026-12-05 (owner): output location
- Generated files are written to `output/<project name>/` under the folder the tool is run from (normally the root of this repo), not into a client repo. One folder per project, so projects never mix; an existing project folder that is a symlink is refused. Engineers review and customize them there and copy them into the project repo themselves. `--dir` still overrides. `output/` is git-ignored so client-specific files never enter this repo.

2026-12-05 (owner): settings on the home page, saved locally
- The UI's first page holds every project setting (the schema-generated form; the old separate Project and Options steps are merged). Steps are now Project → Architecture → Files → Apply.
- A Save button (and Ctrl+S) writes the settings to `<project folder>/gpstudio.yaml`, the same file `init` reads. Incomplete settings can be saved; only a valid project name is needed (it names the folder). What is still missing is listed and blocks only generation.
- A "Saved projects" picker lists project folders with saved settings and reopens them. The page shows unsaved changes and warns before leaving with them.
- API: `GET /api/projects`, `POST /api/load {name}`, `POST /api/save {config}`. The browser sends only a project name, never a path; names are validated and symlinked folders refused.
- Browser edition: settings are saved in the browser's local storage.

2026-12-05 (owner): Node.js launcher for locked-down Windows laptops
- Application-control policies can block a locally built `gpstudio.exe` and `go run`, while allowing the signed `node.exe`. `node gpstudio.cjs <command>` builds `cmd/gpstudio-node` to WebAssembly (`dist-node/`, git-ignored) and runs it in Node.
- For `ui`, Node only listens on 127.0.0.1 and passes each request to the existing `server` handler, so the token, Host/Origin checks, headers, body limit and guarded writes are the same code as the binary. No generation logic in JavaScript.
- Go's js/wasm port uses POSIX paths; on Windows the launcher maps `C:\x` to `/C:/x` for Go and back for Node's file calls.

2026-12-05 (owner): settings wizard, defaults and reuse
- The UI opens on a start page: New project, saved projects (Open, Copy to new), and optional starting settings for new projects.
- Settings are asked one section at a time (Project, Build, Cloud and registry, Image mirror, Security gates), then a Review page lists every value with Edit links. Pages are built from the schema's top-level sections, so new modules need no UI changes; a section no page claims gets an "Other" page.
- Next saves (once the project has a valid name) and checks the section; it moves on only when that section has nothing to fix.
- Every field has a default, except values only the engineer can know (project name, GitHub repository, Harbor/registry host and path). Those carry a schema `examples` value shown as a hint, never filled in, so a pipeline never trusts an example repository. New defaults: `language.id` java-maven, `cloud.region` us-east-1.
- Starting settings: `output/gpstudio-defaults.yaml`, saved from the Review page without project-specific values (project name, CI repository, registry repository, image name). Only offered with the default per-project output folder. API: `GET/POST /api/defaults` (an empty config clears them). Saved projects now carry a summary and last-saved time.
- Autosave: once a project is saved, every change is saved about a second after editing stops, and leaving the project saves instead of discarding. The first save (Next or Save) and renames are explicit, so half-typed names never create folders. Settings are saved with defaults filled in, so the file lists every value.
- The start page lists every project folder in the output folder, newest first, including folders generated before settings files were saved (recovered from `.gpstudio/lock`, or `.secureflow/lock` for older projects: project name from the folder, module choices from the lock). Opening a project goes to its overview (Review) with an Edit link per section. `init` now writes `secureflow.yaml` alongside the generated files, as the UI's Apply already did.

2026-12-05 (owner): fixed UI port
- The local UI listens on 127.0.0.1:8000 by default (binary and Node launcher), so the address stays the same between runs. If the port cannot be used, an interactive terminal is offered the next free port or can type another; without a terminal the tool stops and names a free port for `--port`. `--port 0` still picks any free port. The one-time token is unchanged, so a predictable port does not weaken access control.

2026-12-05 (owner): delete projects
- Each project on the start page has Delete. It moves the folder to `<output>/.deleted/<name>-<yyyymmdd-hhmmss>` instead of erasing it, because engineers may have customised the generated files there; the page offers Undo, and the folder can be emptied by hand. API: `POST /api/delete {name}`, `POST /api/restore {id}`. Names and ids are validated; symlinked folders are refused. Not offered in single-folder (`--dir`) mode, where the folder is the user's own. The browser edition removes the saved settings from local storage, with the same Undo.

2026-12-05 (owner): optional repository and registry host
- `ci.repository` is optional. Left blank, the AWS Terraform declares a required input `github_repository` (validated as owner/name, no default) and the OIDC trust subject reads it: `repo:${var.github_repository}:ref:refs/heads/<branch>`. Terraform cannot apply without it, so the role never trusts an open or guessed repository. The CI module names this input (`oidc.repository_key`, `repository_input`, `repository_hint` in module.yaml), so other CI systems can do the same.
- Harbor and OCI `host` and `repository` are optional. Left blank, the publish job reads them from the CI variables `GPSTUDIO_REGISTRY_HOST` and `GPSTUDIO_REGISTRY_REPOSITORY` (listed in NEXT_STEPS). ECR's repository still defaults to the project name. The model carries `RegistryHostVar`, `RepositoryVar` and `CIRepositoryInput`; `EnvVar.Var` renders as a CI variable reference.
- Golden case `gha-node-harbor-blank` covers all of these left blank.

2026-12-05 (owner): CI/CD layout, packages and deploy targets
- **Scope:** pipelines deploy updated packages only. The target infrastructure (clusters, services, functions, Auto Scaling groups, buckets, CloudFront distributions) already exists, created and owned by other IaC. Generated pipelines never create or change it; they take its names and ARNs as settings or CI variables.
- **Layout (owner's flow, adopted):**
  - CI (on push to the default branch): build and test → security scans → build package (+ package scan, SBOM) → push to a **candidate** location → deploy to **DEV** by digest + smoke test → only if DEV passes, **promote**: sign, attest SBOM, and copy the same digest/file to the **release** location.
  - CD (separate pipeline): take the released package, verify signature and SBOM, deploy to **INT**, then **PROD**, each behind an environment approval.
  - Build once: DEV, INT and PROD run the identical package (same digest or checksum). Pull requests build and scan but never deploy.
  - Identities: CI role = push candidate, deploy DEV, sign, promote. (Superseded 2026-12-06 for B1: DEV has its own deploy role; CI's role pushes, signs and promotes only.) INT and PROD deploy roles are separate and used only by CD; CI never holds INT/PROD access. OIDC everywhere, no stored cloud keys.
- **Packages:**
  - Container image → container registry (ECR, Harbor, other OCI). Signed with Cosign (KMS key).
  - Zip → Amazon S3 (candidate and release buckets the client owns; owner decision 2026-12-06, was Artifactory). Signed with `cosign sign-blob` (KMS key); signature, SBOM attestation and checksum stored next to the zip.
  - AMI → baked in CI from the candidate zip with the AWS CLI and SSM Run Command (owner decision 2026-12-06, replaces Packer), shared and recorded in a signed ami.json after the first environment; deploy target `ec2-asg`.
  - Static site bundle → zip in S3 (same signing as zips; owner decision 2026-12-06 moved zips from Artifactory to S3).
  - Optional: Helm chart as an OCI artifact for EKS.
- **Deploy targets (AWS):**
  | Target | Package | Deploy step |
  |---|---|---|
  | ECS | image | new task definition revision with the image digest, update service, wait for steady state |
  | EKS | image (+ Helm chart) | GitOps: update the image digest in the environment's manifests; Argo CD or Flux syncs. The pipeline holds no cluster credentials |
  | Lambda | zip or image | update function code, publish a version, move the environment alias |
  | EC2 (in place) | zip | SSM Run Command or CodeDeploy pulls the zip on the instances |
  | EC2 via AMI | AMI | new launch template version, Auto Scaling group instance refresh |
  | Static site | site bundle | sync to the S3 bucket, CloudFront invalidation |
- **Per target, as settings (not new targets):** rollout strategy (rolling default; blue/green for ECS and ASG; canary for Lambda via alias weights), automatic rollback on failed health checks (ECS circuit breaker, ASG refresh rollback, Lambda alias, previous S3 version), optional database-migration step before deploy (separate role).
- **Not in scope for now:** App Runner, Elastic Beanstalk, Batch, Docker on plain EC2, library publishing.
- Open items: section 11, questions 6-8.

2026-12-05 (owner): no infrastructure code
- GP Studio generates no Terraform files (or any other IaC). `infra/secureflow/aws-ci.tf` is gone; the options `cloud.create_oidc_provider` and `registry.create_repository` are retired (saved settings that still hold them load and generate; the values are ignored).
- Instead, when the pipeline needs AWS access, `.gpstudio/aws-permissions.md` lists what the owning IaC must provide: the GitHub OIDC provider, the CI role's trust policy (exact subject, no wildcards) and permissions policy as JSON, the ECR repository settings and the KMS signing key spec. Account IDs and key IDs appear as `<ACCOUNT_ID>` / `<KEY_ID>` placeholders.
- A blank `ci.repository` now shows `<owner>/<name>` in the trust policy to fill in (supersedes the Terraform `github_repository` input of the earlier entry).
- Template set 0.3.0 (aws 0.2.0, ecr 0.2.0, github-actions 0.2.0).
- Earlier entries that mention Terraform describe the 0.2.0 template set.

2026-12-06 (owner request): start page explains the tool
- The start page leads with "DevSecOps golden-path templates" and a one-paragraph pitch, then a collapsible *About* guide: what a golden path is, what every generated pipeline gets (code, container and supply-chain security, least privilege, quality gates, reviewability), how it works (Settings → Review → Architecture → Files → Apply), tips for using it well, and what is available today versus next.
- The guide is open when there are no projects and folded once there are, so returning users see their projects first. The feature cards come from the template catalog: `features:` in `catalog.yaml` (cards and items), plus `features:` in a module.yaml to add items to a named card (AWS adds its `aws-permissions.md` line). An item's `tool` names an image in tools.yaml and the page shows its pinned version. Tests: every tools.yaml image appears on a card, module items name a known card, and catalog/module YAML has no unknown fields (an unquoted comma in inline YAML silently cut text).
- The "Using it well" tips also come from the catalog: `tips:` (title + text) in `catalog.yaml`, then each module's `tips:` in module.yaml (AWS adds the `aws-permissions.md` hand-over tip). Text may use `backticks` for code and *asterisks* for emphasis. "How it works" comes from `how_it_works:` in `catalog.yaml`; the UI fills `{sections}` (its settings pages, built from the schema) and `{output}` (where Apply puts files in this edition), and any other placeholder is an engine error. "Coming next" comes from `roadmap:` in `catalog.yaml`; an item may name the module that delivers it (`section` + `id`), and it is hidden once that module is in the catalog. Only the golden-path intro and the privacy line remain hand-written in `web/src/About.tsx`.
- "Available in this version" is generated from the template catalog: `Catalog.Available()` lists every module's `title` from its module.yaml, by section, and `/api/info` (and the browser edition's info) returns it. Adding a module to `catalog.yaml` updates the start page with no UI change. Every module needs a `title` (tested). "Coming next" stays hand-written: it is roadmap, not catalog.

2026-12-06 (owner): product name and tagline
- Name: **GP Studio** (short for Golden Path Studio). Tagline: **"The golden path to secure delivery."** The tagline explains "GP", so the two appear together on covers, the README and the start page; "GP" alone is ambiguous (Group Policy, general practitioner). First mention in the README and RFPs: "GP Studio (Golden Path Studio)".
- Identity: name only, no symbol (a shield read as antivirus). Wordmark: Space Grotesk Bold, two-tone ("GP" navy / "Studio" green on light; white / gold on navy; gold text only on navy). Small sizes (browser tab, app icon, avatar): a "G" monogram on a navy rounded square with a gold dot. Concepts: the "SecureFlow logo and tagline concepts" design canvas.
- Considered and set aside: SecureFlow (generic, likely name clashes), Sentrail (close to Sentry and Sentinel), Golden Path Studio in full (repeats the tagline).
- Pending before client use: trademark, company, domain, npm/PyPI/GitHub checks for "GP Studio", and the firm's naming-rule approval.
- Rename in code (owner chose the full rename): display name and tagline (`brand.Name`, `brand.Tagline`); command and binary `gpstudio` (`cmd/gpstudio`, `cmd/gpstudio-node`, `cmd/gpstudio-wasm`, launcher `gpstudio.cjs`); per-repo folder `.gpstudio/`; workflow `.github/workflows/gpstudio-ci.yml`; CI variables `GPSTUDIO_*`; settings `gpstudio.yaml` and `gpstudio-defaults.yaml`; default KMS alias `alias/gpstudio-cosign`; token header `X-GPStudio-Token` (`brand.ID`, since headers cannot hold a space). Template set 0.4.0 (github-actions 0.3.0, aws 0.3.0). The owner renamed the GitHub repository to `magnuscloud/assets-gp-studio` (all asset repositories start with `assets-`), and the Go module path is now `github.com/magnuscloud/assets-gp-studio`.
- Older projects keep working: `secureflow.yaml`, `secureflow-defaults.yaml` and `.secureflow/lock` are still read (never written), and preview and `init` list what an earlier version left behind (the `.secureflow/` folder and its exceptions file, the old workflow that would otherwise run too, the `SECUREFLOW_*` variables) without moving or deleting anything. The browser edition moves its saved projects to the new storage keys once.
- UI: two-tone wordmark in the top bar (Space Grotesk Bold, bundled as an OFL font with its licence in `web/public/licenses`; the UI still loads nothing from the internet), tagline beside it, and the "G" monogram as the page icon (`web/public/favicon.svg`, letter outlined so no font is needed).

2026-12-06 (owner): architecture step drawn as a diagram
- The UI's architecture step is a real diagram, still drawn natively from the engine's pipeline model (SVG, no new dependency, CSP unchanged): jobs with their actual dependencies (not just columns), the CI runner as a boundary with the default-branch-only jobs marked inside it, the cloud account with the CI identity and the signing key, the registry (inside the cloud account for ECR), the image mirror and the CD placeholder.
- Edges show the flows that matter for security: checkout, job order, push by digest, OIDC to the CI identity (default branch only), `kms:Sign`, pulls through the mirror. Dashed edges are credentials and trust.
- Every box is clickable (and keyboard reachable) and opens its details beside a quality-gates table; the outputs, identities, variables, secrets and warnings panels stay below. The CLI text view is unchanged.
- Owner decision (same day): no Mermaid in the UI. The native diagram has better layout control, richer boxes and click-through details, and needs no extra bundle or CSP change; the Files step already shows `architecture.md` as committed.
- `.gpstudio/architecture.md` keeps Mermaid, because GitHub, GitLab and Azure DevOps render it for reviewers who do not run GP Studio. It now carries the same picture as the UI: runner and cloud-account boundaries, the default-branch-only group, signing key and `kms:Sign`, OIDC, mirror pulls, gate counts per job, and a line saying the generator needs no cloud access and which jobs use the cloud at run time. Drawn by `Pipeline.ArchitectureMermaid` in `engine/mermaid.go` from the pipeline model; colours set with text colours so it stays readable in dark themes. Template set 0.4.1.
- Owner request (same day): `.drawio` export. `Pipeline.ArchitectureDrawio` (`engine/drawio.go`) writes a draw.io file with the same layout rules and colours as the UI diagram; boundaries are draw.io containers, so moving one in draw.io moves its contents. Offered as "Download .drawio" on the UI's Architecture step (local UI and browser edition) and as `--arch-out <file>.drawio`; it is not written into the repository. Golden tests keep `architecture.drawio` per case, and a structure test checks that every arrow joins two boxes, every box lies inside its container and no boxes overlap.

2026-12-06 (owner): GitHub Actions pinned by commit SHA
- Every action in `templates/tools.yaml` now carries its commit SHA, resolved from the latest release of the major version already in use (no major upgrades in this change): checkout v4.4.0, setup-java v4.9.1, setup-node v4.4.0, upload-artifact v4.6.2, download-artifact v4.3.0, configure-aws-credentials v4.3.1, amazon-ecr-login v2.2.0, docker/login-action v3.7.0. Generated workflows read `uses: <repo>@<sha> # <tag>`, the form Dependabot and Renovate update. The "pinned by tag" warning is gone from the architecture view and NEXT_STEPS.
- The tool's own CI (`.github/workflows/test.yml`) is pinned the same way (setup-go v5.6.0).
- Test `TestActionsPinnedBySHA`: every tools.yaml action has a full 40-character SHA and an exact `vX.Y.Z` tag, and no golden workflow references an action by tag.
- Template set 0.4.2 (github-actions 0.3.1).
- Follow-up, not done: newer major versions exist (checkout v7, setup-java v6, setup-node v7, upload-artifact v7, download-artifact v8, configure-aws-credentials v6, docker/login-action v4, setup-go v7). Upgrading is a separate, reviewed change; upload- and download-artifact must move together.

2026-12-06 (owner): open questions settled (recommendations adopted)
- Candidate stage (section 11, Q7): candidates go to their own repository, separate from releases (`<name>-candidate` in ECR, or an Artifactory `-candidate` repository), so CI can push to candidate only and CD reads release only, and old candidates expire by lifecycle rule. DEV smoke test: an HTTP health-check URL that must return 200, plus an optional test command. CD starts automatically after CI promotes, with a GitHub environment approval before INT and before PROD.
- Target order (section 11, Q8): ECS, then EKS (Argo CD, Flux), then zip packages with Lambda, EC2 and AMI, then static sites. Milestone B starts with ECS.
- ECR pull-through cache for PR jobs: deferred. Mirrors keep `login: none` or `basic`; PR jobs get no cloud identity until a client needs one.
- Default base images: keep distroless and `fail_on: high`; gate only on findings that have a fix.
  - Scan of 2026-12-06 (Trivy 0.77.0, HIGH and CRITICAL): the pinned distroless Node 22/24 images had two OpenSSL findings *with* a fix (the pins were stale; today's images are clean), and the distroless Java 17/21/25 images (pins current) had nine libexpat/libuuid findings with *no* fix. So two changes: the Node runtime pins were refreshed, and a new setting `security.ignore_unfixed` (default true) was added.
  - With `ignore_unfixed` and `mode: enforce`, each Trivy step runs twice: pass 1 lists every finding at or above the threshold, including unfixed ones, with exit code 0; pass 2 is the gate, `--ignore-unfixed --exit-code 1`, reusing pass 1's databases (`--cache-dir`, `--skip-db-update --skip-java-db-update`). The cache is in `${RUNNER_TEMP:-/tmp}/trivy-cache`, outside the workspace so the filesystem scan does not read it, and Trivy runs as the runner user so no root-owned files are left behind. In warn mode, or with the setting off, each step is a single scan as before. `trivy convert` cannot filter unfixed findings, so a single scan cannot both list and gate.
  - Verified with Trivy 0.77.0 against the registries: the Java base image passes the gate with its nine findings listed; the old Node pin still fails (fix available).
  - `policy.yaml` records `ignore_unfixed`. Gate labels read "HIGH or above with a fix available". Test `TestIgnoreUnfixed`. Template set 0.4.3 (github-actions 0.3.2).
  - Pins go stale: refresh base-image digests when a scan finds fixable findings, and enable Dependabot or Renovate in client repos (already in NEXT_STEPS).

2026-12-06 (owner): milestone B1, CD to Amazon ECS (recommendations adopted)
- New settings section `deploy` with `target: none | ecs` (default `none`, so existing projects are unchanged). `ecs` needs `registry: ecr` and `security.sign: true`; validation says so at `deploy.target`. Settings: `deploy.container` (the container whose image changes), `deploy.smoke_path` (default `/health`), `deploy.smoke_command` (optional, runs from the repository root).
- CI (on the default branch): build -> scans -> push to `<repo>-candidate` -> `deploy-dev` (GitHub environment `dev`) -> smoke test -> `promote`: `crane copy` to the release repository keeps the same digest, then Cosign signs and attests with KMS, and the release reference is uploaded as an artifact.
- CD (`.github/workflows/gpstudio-cd.yml`, new): starts on a successful CI run on the default branch (`workflow_run`), or by hand with a release image by digest (`workflow_dispatch`, also the rollback path). Jobs: `release` (reads the reference) -> `deploy-int` -> `deploy-prod`. Each deploy job verifies the signature and the attestation against the committed `.gpstudio/cosign.pub` before deploying, then runs the smoke test. Required reviewers on the `int` and `prod` environments are the approvals. No workflow-wide concurrency (a release waiting for PROD approval must not hold up INT); each deploy job has its own `deploy-<env>` group.
- Deploy script `.gpstudio/deploy/ecs-deploy.sh`: refuses anything not pinned by digest, copies the running task definition, changes only the chosen container's image (jq), registers a new revision, updates the service, waits for a steady state, then checks that the PRIMARY deployment runs the new revision with rollout `COMPLETED` (a circuit-breaker rollback also ends "stable"). Rolling update only; blue/green is later. `.gpstudio/deploy/smoke-test.sh`: GET `GPSTUDIO_BASE_URL` + `smoke_path` must answer 200 within about two minutes, then the optional command. A warning appears when neither is set.
- Variables per GitHub environment (`dev`, `int`, `prod`): `GPSTUDIO_AWS_DEPLOY_ROLE_ARN`, `GPSTUDIO_ECS_CLUSTER`, `GPSTUDIO_ECS_SERVICE`, `GPSTUDIO_BASE_URL`.
- Identities: `ci-push` (default branch) pushes to both repositories and signs. **Owner confirmed (2026-12-06), changed from the proposal:** DEV has its own role, `deploy-dev`, instead of CI's role deploying DEV, so DEV can live in its own account and CI's role never holds ECS rights. `deploy-int` and `deploy-prod` likewise, each trusting only `repo:<owner>/<repo>:environment:<env>`. The DEV role has ECS rights only; the INT and PROD roles may also pull from the release repository (to verify signatures). The release repository's policy lets the INT and PROD deploy and task execution roles pull across accounts; the candidate repository lets only the DEV task execution role pull. `aws-permissions.md` gives every trust and permission policy as JSON (test `TestPermissionPoliciesAreJSON`) and a note to make the IaC ignore the service's task definition.
- `cosign.pub` is committed to `.gpstudio/` (export command in NEXT_STEPS); verification uses `--insecure-ignore-tlog=true` like the rest of private signing.
- NEXT_STEPS notes that environment required reviewers need a public repository or a paid GitHub plan for private ones; without them, INT and PROD deploy without approval.
- ECR only in B1: other registries need pull credentials on the task definition (later).
- New pinned tools (by digest): crane v0.22.1, AWS CLI 2.43.3, jq 1.8.2. They run as containers like every other tool, and go through the mirror when one is set.
- Architecture view, Mermaid and draw.io show the CD box as real, the environments and their identities, "copy digest, sign" and "release by digest". The UI has a CD details panel and a Deploy settings page.
- Tests: golden cases `gha-java-ecs` and `gha-node-ecs-mirror`; `TestDeployIdentitiesAreSeparated`, `TestDeployRequirements`, `TestDeployScriptsParse`. Generated workflows pass actionlint. `ecs-deploy.sh` was run against a fake AWS CLI (success, circuit-breaker rollback, tag instead of digest, wrong container, missing variable). Template set 0.5.0 (github-actions 0.4.0, aws 0.4.0, ecs 0.1.0).
- **To verify on a real account:** an ECS deploy end to end, `crane copy` into an `IMMUTABLE` ECR repository, Cosign v3 `verify` and `verify-attestation` with a KMS key and the exported public key.

2026-12-06 (owner): milestone B2, Kubernetes (EKS) with GitOps (recommendations adopted)
- New deploy target `kubernetes` (Argo CD or Flux; documented for EKS, nothing in the pipeline is EKS-specific). Settings: `deploy.gitops` (`argocd` default, `flux`), `deploy.manifests_dir` (default `deploy/k8s`; relative, no `..` or hidden folders), `deploy.image_name` and `deploy.namespace` (default the project name), `deploy.port` (8080), `deploy.sync_status` (default on), `deploy.smoke_path`, `deploy.smoke_command`. Needs ECR and signing, like ECS.
- **Rendered manifests on deploy branches.** Each deploy job renders `<manifests_dir>/overlays/<env>` with the image pinned by digest (`kustomize edit set image` in a copy, then `kustomize build`) and commits the result as one file, `manifests.yaml`, to `gpstudio-deploy/<env>` in the same repository, using the run's own token (`contents: write`, given to that step only; `persist-credentials: false` stays). One branch per environment, so deploys never conflict; no force pushes; a deploy whose manifests are unchanged commits nothing. Argo CD or Flux applies the branch. No separate config repository (it would need a stored GitHub App key), and no Argo CD Image Updater or Flux image automation (they bypass DEV, INT, PROD and the approvals).
- **The pipeline holds no cluster credentials.** DEV needs no AWS role at all (only `contents: write` on its environment). INT and PROD keep a role per environment, now limited to pulling from the release repository, so the deploy job can verify the signature and SBOM before committing.
- **Rollout feedback.** With `sync_status` on, the deploy job waits (up to 15 minutes) for a GitHub commit status on its deploy commit: `gpstudio/<env>` from Argo CD Notifications (templates and triggers generated), or `kustomization/<project>-<env>/…` from the Flux notification-controller (matched by prefix). Success means synced and healthy (Flux with `wait: true`); failure or a timeout fails the deploy. The cluster holds one narrow GitHub credential for this: an Argo CD GitHub App, or a Flux fine-grained token, with only "Commit statuses: write" on this repository. With it off, a warning says the smoke test may test the previous release.
- CD deploys the manifests of the commit CI built (the release job outputs `release.commit`; INT and PROD check it out). Started by hand (rollback), it uses the image typed in and the current default branch's manifests.
- **Starter manifests** (seed files, created once, never overwritten, no generated-file header): base Deployment, Service and NetworkPolicy plus `dev`, `int` and `prod` overlays (replicas 1, 2, 2). Hardened: non-root (65532), read-only root filesystem with an emptyDir `/tmp`, all capabilities dropped, RuntimeDefault seccomp, no service account token, requests and limits, probes on `smoke_path` (TCP when blank). They pass Checkov 3.4.14's Kubernetes checks (88 passed, 0 failed); the image placeholder skips CKV_K8S_14 and CKV_K8S_43 with a reason, since the digest is set at deploy time.
- **`.gpstudio/kubernetes-setup.md`** (new): ruleset for `gpstudio-deploy/*` (block force pushes and deletions), Argo CD Applications or Flux GitRepository and Kustomization per environment, the notification setup, node-role image pulls, an optional Kyverno (1.13+) policy for INT and PROD that admits only signed release images by digest, and rollback. `aws-permissions.md` and NEXT_STEPS have GitOps variants.
- Known gap, documented: anyone with write access to the repository can push to a deploy branch and skip the approvals. The Kyverno policy is the cluster-side control; limiting write access is the other.
- Changes to all deploy targets: a CD run started by hand must run from the default branch (the release job fails otherwise); the CD workflow carries an inline Checkov skip for CKV_GHA_7 (its `image` input is a release digest, and CD builds nothing), so `iac_mode: enforce` does not fail on it.
- Fixed (B1 bug): the settings file (`gpstudio.yaml`) left out the `deploy` section, so a reopened project lost its deploy target. Every section is now written; test `TestConfigFileKeepsEverySection` regenerates every golden case from its saved settings.
- New pin: kustomize v5.8.3 (`registry.k8s.io/kustomize/kustomize`, by digest; that image is linux/amd64 only, like the runners used). The model gains `EnvVar.Context` (commit, trigger commit, ref, token), per-step `Env` and a checkout `ref_output`.
- Verified here: `gitops-deploy.sh` against a local bare repository with the real kustomize v5.8.3 (first deploy creates the branch, an unchanged deploy commits nothing, a new image adds a commit, tag and unknown environment refused, wrong image name refused, a stale `images:` entry in an overlay is overridden, the checkout is left untouched); `gitops-wait.sh` against a fake statuses API (success, failure, HTTP 403 fails at once, waits then succeeds, Flux prefix match); every YAML example in the setup document parses; Checkov on the generated repository; actionlint; UI screenshots. Golden cases `gha-java-k8s-argocd` and `gha-node-k8s-flux` (Flux, blank repository, custom folder, image name, namespace and port, no status wait, no HTTP smoke test); tests `TestGitOpsDeploy` and extended `TestDeployIdentitiesAreSeparated`, `TestDeployRequirements`, `TestDeployScriptsParse`, `TestLeastPrivilege` (now covers CD jobs; `contents: write` only for GitOps deploy jobs, the token only to the push and wait steps). Template set 0.6.0 (github-actions 0.5.0, aws 0.5.0, kubernetes 0.1.0).
- **To verify on a real cluster:** Argo CD Notifications' GitHub status (label from the application label, revision of the deploy commit), the Flux commit status context format, the Kyverno policy, and a GitHub ruleset that blocks force pushes on `gpstudio-deploy/*` while deploy jobs still push.

### 2026-12-06: safe apply and review fixes (template set 0.7.0)

- **Apply reads the last run's lock.** `init` and the UI compare each generated file with the hash the lock recorded. A file that was changed outside the tool since (or that the tool never wrote) is `edited` and kept; `init --overwrite-edited` or a checkbox on the UI's Apply step replaces it. A file the last run generated that is no longer generated (a module turned off, for example deploy `ecs` to `none`) is deleted when unchanged, with any folders it leaves empty, and kept and reported (`stale`) when edited. The settings file and the lock are always rewritten. Seed files are untouched as before. A lock that lists an unsafe path fails the apply.
- **Release image check (CD, INT and PROD).** The reference must match `^<12-digit account>.dkr.ecr.<region>.amazonaws.com/<release repository>@sha256:<64 hex>$` before the job logs in to its registry. The old shell pattern accepted `other.host/x.dkr.ecr...`, and the login step would then have sent the role's ECR token to that host.
- **ECS:** new task definition revisions keep the running revision's tags (`describe-task-definition --include TAGS`); the deploy role gains `ecs:TagResource`, allowed only while registering a task definition.
- **Names:** the environment variables the generated steps share use the brand prefix (`GPSTUDIO_COMMIT`, `GPSTUDIO_IMAGE_REF`, ...) instead of `SF_`; temporary files are `.gpstudio-*`.
- Template set 0.7.0 (github-actions 0.6.0, aws 0.6.0, ecs 0.2.0, kubernetes 0.2.0). Tests `TestApplyUsesLock`, `TestApplyRemovesFilesOfAModuleTurnedOff`, `TestReleaseRefPattern`; UI checked with screenshots (Files and Apply steps with removed and edited files).

### 2026-12-06: configurable deploy environments (template set 0.8.0)

- **DECIDED 2026-12-06 (owner); replaces "B1 fixes the names":** `deploy.environments` is an ordered list, default `dev` (no reviewers), `int`, `prod`. Two to eight entries, each a `name` (lowercase letters, digits, hyphens; unique) and `approval` (required reviewers, default on). The first is deployed from CI with the candidate image; promotion (copy, sign, attest) follows it; CD deploys the release to each later environment in turn, each job needing the one before it and verifying the signature first. Strictly linear, no parallel environments.
- Titles are the names in upper case (QA, UAT, PRE-PROD). Everything per environment follows the list: GitHub environments and variables, deploy roles and their trust, concurrency groups, Kubernetes overlays (`overlays/<name>`, from one seed template; replicas 1 for the first, 2 for the rest), deploy branches, Argo CD and Flux objects, the release-pull principals in `aws-permissions.md`, NEXT_STEPS, the architecture views. A module file path may contain `{{env}}` to be rendered once per environment (the template sees `.Env`).
- The UI shows the list as one row per environment (name, required reviewers, up, down, remove, add).
- Golden cases `gha-java-k8s-four-envs` (dev, qa without reviewers, uat, prod) and `gha-node-ecs-three-custom` (test, pre-prod, live); tests `TestCustomEnvironments` and new cases in `TestDeployRequirements` (one environment, bad or upper-case name, duplicate name). Template set 0.8.0 (github-actions 0.7.0, aws 0.7.0, ecs 0.3.0, kubernetes 0.3.0). Projects with the default list generate the same files as before, apart from wording and version numbers.

### 2026-12-06: locked deploy branches (template set 0.9.0)

- **DECIDED 2026-12-06 (owner):** closes the documented gap that anyone with write access could push a deploy branch and skip the approvals. New Kubernetes setting `deploy.lock_branches`, default on. For each environment with required reviewers, the deploy job mints a short-lived token of a deploy GitHub App (`actions/create-github-app-token` v3.4.0, pinned by SHA; `permission-contents: write`, this repository only) and pushes with it; the run's own token only reads. The App's Client ID (variable) and private key (secret) are set on those environments only, so a job gets them after approval. `kubernetes-setup.md` section 1 gives the App to create and a ruleset (creation, update, deletion, non-fast-forward on those branches; the App as the only bypass actor) as JSON plus a `gh api` command; the team applies both, GP Studio creates neither. Environments without reviewers (by default the first) still push with the run's token and stay open, as documented. Remaining, documented: the App key is shared by the locked environments.
- The push token reaches `gitops-deploy.sh` as `GPSTUDIO_PUSH_TOKEN` (was `GITHUB_TOKEN`). Model: step kind `app-token`, `EnvVar` context `app_token`, `Environment.Secrets` and `Locked`. Off: a pipeline warning.
- Template set 0.9.0 (github-actions 0.8.0, kubernetes 0.4.0). Golden case `gha-node-k8s-flux` keeps the lock off; `TestCustomEnvironments` checks which jobs are locked. To verify on a real repository: the ruleset refuses a direct push and the App's token passes it.

### 2026-12-06: validate, upgrade, Dependabot, rename (template set 0.10.0)

- **DECIDED 2026-12-06 (owner chose this work):** `gpstudio upgrade [project] [--dir] [--dry-run] [--yes] [--overwrite-edited]` regenerates a project from its saved `gpstudio.yaml` with the current templates. It prints the template set and module versions from the lock and the new ones, the file tree, and a diff of every pending change, then applies after confirmation with the same safe apply as `init` (hand edits kept, files of modules turned off removed). Without settings it stops and points to the UI, which recovers what it can; it never regenerates from recovered defaults silently.
- `gpstudio validate [project] [--dir] [--config] [--strict] [--json]` writes nothing. Errors: invalid settings; generated files missing; in a hand-edited generated workflow, a gate weakened (`--exit-code 1` or Semgrep `--error` removed; more `--soft-fail`, `continue-on-error: true` or `|| true` than generated; comment lines ignored) or a pinned scanner image no longer present; in a generated workflow, an action not pinned to a commit SHA, no top-level `permissions:`, or a `pull_request_target` trigger. Warnings: no lock; files generated with an older template set or out of date; edited files; files no longer generated; and the same three workflow rules in the team's own workflows. Exit status 1 on errors, or on warnings with `--strict`. The project folder is `--dir`, `output/<project>`, or the current folder when it holds `gpstudio.yaml`.
- **Dependabot:** new setting `ci.dependabot` (default on) adds `.github/dependabot.yml` as a seed file (created once, then the team's): weekly grouped updates for GitHub Actions, the Dockerfile's base images (commented out when a mirror is set, since Dependabot needs the mirror's credentials), and Maven or npm. Scanner images inside `docker run` steps are not covered; `upgrade` brings their new pins. A Dependabot update to a generated workflow makes it "edited", so `upgrade` keeps it until `--overwrite-edited`.
- **UI rename moves the project.** Saving or applying a project opened as A under the name B now moves `output/A` to `output/B` with its generated files (the new folder must not exist, or be empty); before, it acted as Save As and left A behind. The browser edition moves its stored settings the same way.
- Template set 0.10.0 (github-actions 0.9.0). Tests: `cli/upgrade_test.go` (fresh project passes `--strict`, weakened gates and unpinned actions, `--strict`, invalid settings, upgrade from an older template set, missing settings), `TestRenameMovesTheProjectFolder`.

### 2026-12-06: milestone C, part 1: GitLab CI (template set 0.11.0)

- **Order:** milestone C lists GitLab CI, Azure DevOps, Jenkins; GitLab CI comes first (owner asked to proceed with the next milestone). New CI module `gitlab-ci` (`ci.system: gitlab-ci`), with `ci.repository` (GitLab project path, subgroups allowed), `ci.gitlab_url` (default `https://gitlab.com`; self-managed GitLab issues the ID tokens) and `ci.runner_tags`.
- **Files:** `.gitlab/gpstudio-ci.yml` holds the whole pipeline (generated); `.gitlab-ci.yml` is a seed that only includes it (teams with their own file add the include). The included file sets `workflow:rules` (merge requests to the default branch, pushes to it, pipelines run by hand), which then apply to the team's jobs too; NEXT_STEPS and the seed say so. Shared job settings sit in a hidden `.gpstudio-docker` template, never in `default:`, so the team's own jobs are untouched.
- **Runners:** every job but the build runs in the pinned Docker CLI image with a pinned Docker-in-Docker service (TLS), and runs each tool as a pinned container, exactly as on GitHub's runners (same commands from the same CI-neutral model). Runners must allow privileged containers and share `/certs/client` (GitLab.com hosted runners do). Only the job's folder is shared with the Docker service, so `HOME` is set to `$CI_PROJECT_DIR/.git/gpstudio-home` (Docker logins that tool containers mount; under `.git` so no scanner reads or prints them) and removed after each job; `ecs-deploy.sh` keeps its temporary files in the job's folder for the same reason. The build job runs in the language's pinned build image (the Dockerfile's build stage), with a Maven or npm cache. New pins: `docker:29.10.1-cli` and `docker:29.10.1-dind` by digest. All go through the image mirror when one is set; the runner itself pulls the job images, so an authenticated mirror needs `DOCKER_AUTH_CONFIG`.
- **Mapping of the model** (engine/gitlab.go): uploads and downloads become artifacts fetched through `needs`; step outputs become dotenv reports (`GPSTUDIO_OUT_<JOB>_<NAME>`); `id-token:write` becomes an `id_tokens:` entry (audience `sts.amazonaws.com`) in that job only, and the job signs in with `aws sts assume-role-with-web-identity` (pinned AWS CLI); ECR login uses the role's account. Job `image` is named `build-image` (`image` is a GitLab keyword). Checkov checks the pipeline with its `gitlab_ci` framework.
- **CD in the same pipeline:** after `promote` on a push to the default branch, `release` and then each later environment's deploy job, in order. Environments with approval are `when: manual` jobs with `allow_failure: false` in a GitLab environment; protected environments (who may deploy) and deployment approvals need GitLab Premium, which NEXT_STEPS says. `resource_group: deploy-<env>` gives one deploy at a time. Rollback: run a pipeline on the default branch by hand with `GPSTUDIO_RELEASE_IMAGE` (a release image by digest); only the CD jobs run, with the same checks. Build and scan jobs are interruptible (`auto_cancel: on_new_commit`), pushes and deploys never.
- **Known limit, documented and warned:** GitLab ID tokens cannot name the environment (the `sub` is project, ref type and ref only; AWS reads no other claim on self-managed GitLab), so the deploy roles trust the default branch like CI's role. Separation rests on protected environment-scoped variables (each role ARN), protected environments and who can change the pipeline on the default branch; NEXT_STEPS asks for a protected branch and Code Owner approval for `.gitlab/`.
- **Not yet on GitLab:** Kubernetes (GitOps) deploys, which push deploy branches and wait for commit statuses through GitHub. `deploy_targets` in the CI module.yaml lists what a CI system supports; others fail validation at `deploy.target`.
- Shared changes: CI modules carry `terms` (platform, environment, approval, how CD runs, what a change is called) used by the docs, the architecture views and the UI; `checkov_framework`, `runner_images`, `build_image`, OIDC `environment_trust` and `repository_placeholder`. `smoke-test.sh` falls back to BusyBox `wget` where curl is missing. `validate` checks hand-edited GitLab pipeline files too (new marker `allow_failure: true`). Repo detection recognises GitLab remotes (gitlab.com and self-managed hosts with "gitlab" in the name). New starter sample `gitlab-java-ecs`.
- Template set 0.11.0 (gitlab-ci 0.1.0, ecs 0.4.0, kubernetes 0.5.0). GitHub Actions output is unchanged apart from versions, the smoke-test fallback, the deploy temp folder and one warning's wording. Golden cases `gl-java-ecs`, `gl-java-harbor-mirror` (self-managed GitLab, runner tags, Harbor publish and mirror login), `gl-node-ecs-custom` (blank project, custom environments, warn mode). Tests: `TestGitLabSchema` (every GitLab file against GitLab's own CI schema, vendored in `testdata/schemas/gitlab-ci.json`), `TestGitLabPipeline` (stages and needs; which jobs run for merge requests, pushes, pushes to other branches, runs by hand and rollbacks; no ID token in merge request pipelines; manual deploys block; resource groups), `TestGitLabScriptsParse`, `TestGitLabRefusesGitOps`, `TestDetectGitLab`, `TestValidateGitLabPipeline`. UI checked with a screenshot.
- **To verify on a real GitLab:** a full run on GitLab.com hosted runners (Docker-in-Docker volume sharing for `$HOME/.docker` and the deploy temp folder), the ID token sign-in to AWS, prefilled `GPSTUDIO_RELEASE_IMAGE` in Run pipeline from an included file, and Checkov's `gitlab_ci` checks on the generated file.

### 2026-12-06: Assess, phase 1 (GitHub Actions)

- **DECIDED 2026-12-06 (owner, recommendations adopted):** roadmap Generate → Assess → Modernize → Migrate. Assess design in `docs/design/assess.md`; its section 12 records the six decisions: offline only (settings such as required reviewers are listed to confirm by hand); weighted score + coverage + three levels (Baseline, Hardened, Golden path), not mapped to SLSA or a maturity model; recognised equivalent tools (CodeQL, Snyk, SonarQube, ...) get full credit; portfolio mode later; a new `assess` command (`validate` stays the drift check for GP Studio projects); client profiles are YAML files outside this repository.
- `gpstudio assess [--dir] [--platform] [--profile] [--exceptions] [--format text|json] [--out] [--fail-under] [--strict] [--no-snippets] [--all]` reads files only: nothing is run or sent, the repository is not changed, links are not followed.
- `engine/assess/`: a CI-neutral observed model; one reader package per platform registering itself (`github/` built; GitLab, Azure DevOps and Jenkins readers follow milestone C's renderers); platform-neutral shell analysis and tool recognition (`templates/assess/tools.yaml`, about 45 tools, gate modes default/flag/settings); 35 controls in `templates/assess/controls.yaml`, each with a Go check keyed by id.
- The generated golden cases assess at Level 3 with 100% coverage, apart from gaps their own settings create (listed in `TestGeneratedPipelinesAssessClean`). Fixtures in `testdata/assess/`.
- Not yet: HTML/Markdown/SARIF reports, UI screen and `/api/assess`, suggested settings, `validate` using the catalogue (phase 2); other platforms (phase 3); Modernize (phase 4).

### 2026-12-06: milestone C, part 2: Azure DevOps Pipelines (template set 0.12.0)

- **Module** `azure-devops` (`ci.system: azure-devops`): `ci.repository` is `organization/project` (the project name may contain spaces), `ci.organization_id` the organization's GUID (the OIDC issuer is `https://vstoken.dev.azure.com/<GUID>`; blank shows `<ORGANIZATION_ID>` to fill in), `ci.vm_image` (default `ubuntu-24.04`) or `ci.pool` (self-hosted Linux pool with Docker). One file, `.azure-pipelines/gpstudio-ci.yml`, created as a pipeline by the team (NEXT_STEPS says how).
- **Cloud access through service connections:** each AWS role is an AWS service connection of the AWS Toolkit for Azure DevOps with *Use OIDC*: `gpstudio-aws-ci` and `gpstudio-aws-deploy-<env>`. The token's subject is `sc://<org>/<project>/<connection>` and its audience `api://AzureADTokenExchange`, so each role trusts one connection, and unlike GitLab the deploy roles are separated per environment. Who may use a connection is set by its checks (branch control: the default branch only, with branch protection verified; for environments with approval, an approvals check) and by allowing this pipeline only; NEXT_STEPS lists them. No role ARN variables: the connections hold the ARNs. Steps after a job's cloud login run in `AWSShellScript@1` tasks naming the job's connection (each task signs in again, short-lived); the login step itself prints the assumed role. New module setting `cloud_connections`; OIDC `audience` can now come from the CI module.
- **Mapping of the model** (engine/azure.go): a stage per job (environment checks are evaluated when a stage starts, and the graph stays the same as on the other CI systems); uploads and downloads become pipeline artifacts (`publish` and `DownloadPipelineArtifact@2` into the working folder); step outputs become output variables read with `stageDependencies` (with the job-name prefix for deployment jobs); deploy jobs are deployment jobs (`runOnce`) in an Azure DevOps environment with a variable group `gpstudio-<env>` for its settings, `download: none` and an explicit checkout. Docker logins go to `$(Agent.TempDirectory)/gpstudio-home` (HOME), which the agent empties after each job, so self-hosted agents keep no registry credentials. Secrets are mapped through `env:` into the one step that needs them. Checkov uses its `azure_pipelines` framework. The build job is a container job in the pinned build image, with `Cache@2` for Maven or npm; an authenticated mirror needs a Docker Registry service connection `gpstudio-mirror` for that image.
- **Runs:** CI on pushes to the default branch (`trigger`) and pull requests (`pr` for GitHub and Bitbucket; Azure Repos uses a build validation branch policy, which NEXT_STEPS asks for). Publish stages run only for CI-triggered builds of the default branch. CD is the later stages of the same pipeline: `release` after `promote`, then each later environment in order. Rollback: run the pipeline by hand with the runtime parameter `releaseImage` (default `none`); variable `GPSTUDIO_BY_HAND` (compile time, so the value typed cannot change any condition) skips the CI stages and lets `release` start without `promote`. The release job reads the image through `iif(...)`, so it is empty in normal runs; `iif` needs Azure DevOps Services (not Server 2022).
- **Known limits:** tasks can be pinned to a major version only (`AWSShellScript@1`, `Cache@2`, `DownloadPipelineArtifact@2`); Kubernetes (GitOps) deploys not yet supported (`deploy_targets: [none, ecs]`).
- Template set 0.12.0 (azure-devops 0.1.0, aws 0.7.1). GitHub Actions and GitLab CI output unchanged apart from versions. Golden cases `az-java-ecs`, `az-node-harbor-mirror` (self-hosted pool, Harbor publish and mirror login, blank project and organization ID), `az-node-ecs-custom` (custom environments, warn mode). Tests: `TestAzureSchema` (every file against Microsoft's Azure Pipelines schema, vendored gzipped in `testdata/schemas/`; AWS Toolkit task inputs checked against the task's own definition), `TestAzurePipeline` (stage graph, every output and artifact read from a stage depended on, deployment jobs, service connection per stage, and which stages run for pull requests, pushes, pushes to other branches, runs by hand and rollbacks, by evaluating the generated conditions), `TestAzureScriptsParse`, `TestDetectAzureDevOps` (dev.azure.com HTTPS and SSH, visualstudio.com remotes), `TestValidateAzurePipeline` (new marker `continueOnError: true`). New starter sample `azure-java-ecs`.
- **To verify on a real Azure DevOps:** a full run on Microsoft-hosted agents, the OIDC sign-in through the AWS Toolkit service connection (issuer and subject as documented by AWS), the HOME override for Docker logins, the release stage (and the deploy stages after it, whose default condition looks at their direct dependencies only) starting from a run by hand with `releaseImage`, and Checkov's `azure_pipelines` checks.

### 2026-12-06: milestone C, part 3: Jenkins (template set 0.13.0)

- **Module** `jenkins` (`ci.system: jenkins`): `ci.repository` is the multibranch job's path (`folder/name`), `ci.jenkins_url` the controller's root URL, `ci.agent_label` (default `docker`; agents need Docker and bash). One file, `.jenkins/gpstudio.Jenkinsfile`, a declarative Pipeline set as the multibranch job's Script Path (an existing `Jenkinsfile` is left alone). Plugins: Pipeline, a multibranch branch source, Git, Credentials Binding, Docker Pipeline, OpenID Connect Provider.
- **Layout** (engine/jenkins.go): `agent none`; CI is one stage on one agent with nested stages, so its jobs share a workspace (uploads and downloads between them need nothing; the source is checked out once, after `deleteDir()`); the build stage runs in the pinned build image (`agent { docker { reuseNode true } }`, with the mirror's registry and credential when the mirror needs a login). Each CD job is its own stage with its own agent, so a stage waiting for approval holds no executor; the release reaches CD as a stash. Step outputs become build variables (`GPSTUDIO_OUT_<JOB>_<NAME>`) read from the output file. Scripts run as `#!/bin/bash` with `set -eo pipefail` inside Groovy triple-single-quoted strings (no interpolation; backslashes escaped). Checkov has no Jenkins framework: new `checkov_framework: none` leaves it out.
- **Cloud access:** the OpenID Connect Provider plugin issues id tokens (issuer `<jenkins_url>/oidc`, `sub` = the URL of the default branch's job; `{{ci.repository|jobpath}}` writes the job path); one *OpenID Connect id token* credential per role (`gpstudio-aws-ci`, `gpstudio-aws-deploy-<env>`) in the job's folder, exchanged with the pinned AWS CLI; the session is kept in the build's temporary folder for the stage's later steps and removed after it. Docker logins go there too (HOME). Like GitLab, the token cannot name the stage, so deploy roles trust the default branch; separation rests on per-role credentials and role ARN variables, input submitters and who can change the Jenkinsfile; NEXT_STEPS asks to deny Run/Replay and protect the branch. Warned at generation.
- **Environments:** Jenkins has none: an environment's settings are variables named `GPSTUDIO_<ENV>_<NAME>` (for example `GPSTUDIO_PRE_PROD_ECS_CLUSTER`), copied into the stage's own names; approval is a stage `input` with `submitter gpstudio-<env>-approvers`, evaluated before the agent. `disableConcurrentBuilds()` keeps deploys of a branch one at a time. Rollback: build the default branch with the `RELEASE_IMAGE` parameter; the CI stage is skipped and the release stage takes the image typed in.
- Also: `{{...}}` in module.yaml strings now shows a blank value as a placeholder (`<JENKINS_URL>`) and supports `|jobpath`; header comments support `//`. Roadmap gains Kubernetes on the other CI systems, Lambda and EC2 deploys. Golden cases `jk-java-ecs`, `jk-node-harbor-mirror` (blank job and URL, agent label expression, Harbor publish and mirror login), `jk-node-ecs-custom` (job in nested folders, Jenkins under a path, custom environments, warn mode). Tests: `TestJenkinsfile` (balanced Groovy, every script parses with bash, unique stages, outputs and stashes produced before use, every credential in NEXT_STEPS, CD stages limited to the default branch, approvals present), `TestJenkinsRefusesGitOps`, `TestDetectJenkins`, `TestValidateJenkinsfile` (new markers `catchError`, `returnStatus: true`). New starter sample `jenkins-java-ecs`.
- **To verify on a real Jenkins:** a multibranch build with the Docker Pipeline agent, `env.GIT_COMMIT` set from `checkout(scm)`, `WORKSPACE_TMP` in stage environments, the OIDC sign-in to AWS (issuer reachable by AWS), input before agent, and a rollback build with parameters.

### 2026-12-06: milestone D, part 1: Go and Python (template set 0.14.0)

- **Started at the owner's go-ahead** (Generate is the primary module; milestone D widens who can use it). Order within D: languages first (Go, Python, Gradle, .NET), then Lambda and EC2.
- **Language-neutral CI templates.** The four CI templates no longer know any language. A language module describes its toolchain in `module.yaml` (`toolchain:`): label and version, the commands that print versions in the build image, the GitHub Actions setup action and its inputs, the dependency cache (folder, the variables that point the tools at it, key files, Azure key), the Dependabot ecosystem, and notes for NEXT_STEPS ("Your build"). Adding a language needs no CI template change. Jenkins now keeps every dependency cache in `WORKSPACE_TMP` (Maven's was in the workspace, where the scans that follow on the same agent could read it).
- **Go** (`language.id: go`): `go_version` 1.26 or 1.27 (default), `main_package` (default `.`). Build `go mod verify`, `go vet ./...`, `go test ./...`; image: a static binary (`CGO_ENABLED=0`, `-trimpath`) on distroless static (Debian 13, non-root). GitHub: `actions/setup-go` v5.6.0 by SHA; other CI systems build in the pinned `golang` image with `GOMODCACHE`/`GOCACHE` cached. Dependabot `gomod`.
- **Python** as two modules, like Maven and Gradle: `python-pip` (`requirements.txt`, optional `requirements-dev.txt`) and `python-uv` (`pyproject.toml` + `uv.lock`, `--locked`). Python 3.13 only: the runtime image is distroless Python on Debian 13, which ships 3.13, and installed packages must match the interpreter. Packages go to `/app/deps` (`--target`, `PYTHONPATH`), so nothing depends on interpreter paths; uv installs exactly the exported lock with `--require-hashes` and no dev dependencies. `language.start` holds the arguments to python (default `app.py`, e.g. `-m uvicorn app.main:app ...`), written as the exec-form `CMD`. CI builds use a virtual environment outside the checkout (`mktemp -d`), so scans never read installed packages, then run pytest. uv is pinned in two places that must agree: the `ghcr.io/astral-sh/uv` build image and `language.uv_version` for `astral-sh/setup-uv` v10.4.2 on GitHub (by SHA). Dependabot `pip` or `uv`. Poetry is on the roadmap.
- New pins (2026-12-06): `golang:1.26-trixie`, `golang:1.27-trixie`, `distroless/static-debian13:nonroot`, `python:3.13-slim-trixie`, `astral-sh/uv:0.13.13-python3.13-trixie-slim`, `distroless/python3-debian13:nonroot`; actions setup-go, setup-python v5.6.0, setup-uv. Assess recognises `astral-sh/setup-uv` as a setup action.
- `detect` suggests `python-uv` (uv.lock), `python-pip` (requirements.txt) or `go` (go.mod). Starter samples `python-uv-ecs` and `go-eks-argocd`.
- Golden cases `gha-go-k8s-argocd`, `gl-go-ecs`, `gha-python-uv-ecs`, `az-python-pip-ecs`, `jk-python-uv-ecs`; all generated pipelines still assess at Level 3. The uv export and hash-checked install were run here with a sample project. Template set 0.14.0 (github-actions 0.9.1, gitlab-ci, azure-devops and jenkins 0.1.1, go and python 0.1.0).
- **To verify on real runners:** a Go and a Python build on each CI system (the Jenkins build container runs as the agent's user: pip and uv write only to the temporary virtual environment and the cache in `WORKSPACE_TMP`), and Trivy and Checkov on the new Dockerfiles.

### 2026-12-06: milestone D, part 2: Gradle and .NET (template set 0.15.0)

- **Java with Gradle** (`java-gradle`; Groovy or Kotlin DSL): the committed wrapper builds (`./gradlew build`); `java_version` 17, 21 or 25 and `jar_path` (default `build/libs/app.jar`) as for Maven, same distroless Java runtime. GitHub: `setup-java` with its Gradle cache; other CI systems build in the pinned `eclipse-temurin:<v>-jdk-noble` image with `GRADLE_USER_HOME` cached. NEXT_STEPS asks for `distributionSha256Sum`, a fixed `archiveFileName`, and a mirrored `distributionUrl` for runners without internet. Wrapper JAR validation is only automatic on GitHub (`gradle/actions/wrapper-validation`, suggested, not generated). Dependabot `gradle`.
- **.NET** (`dotnet`, C#): `dotnet_version` 8.0 or 10.0 (LTS releases, default 10.0) and `project` (the .csproj to publish; the image runs the DLL of the same name). Build `dotnet restore`, `build`, `test` in Release; image: SDK build stage, ASP.NET Core **chiseled** runtime (Ubuntu, no shell or package manager, non-root `app` user, port 8080). **No telemetry:** `DOTNET_CLI_TELEMETRY_OPTOUT=1` in every build and in the Dockerfile. GitHub: `actions/setup-dotnet` v4.3.1 by SHA (no cache: its cache needs lock files); other CI systems cache `NUGET_PACKAGES` and `DOTNET_CLI_HOME` (GitLab keys that cache by name, since it cannot glob for project files). NEXT_STEPS asks for NuGet lock files so Trivy can read dependencies. Dependabot `nuget`.
- `detect` suggests `java-gradle` (build.gradle[.kts]) and `dotnet` (a .sln, .slnx or .csproj at the root). Starter samples `dotnet-ecs` and `gradle-gitlab-ecs`. New pins: temurin JDK 17/21/25, .NET SDK and ASP.NET Core chiseled 8.0 and 10.0 (mcr.microsoft.com, by digest).
- Golden cases `gha-gradle-ecs`, `jk-gradle-ecs`, `gha-dotnet-k8s-flux`, `az-dotnet-ecs`, `gl-dotnet-ecs`; every generated pipeline still assesses at Level 3. Tier-1 languages are now all in, except Poetry and Node's yarn and pnpm.
- **Owner decision (2026-12-06), replaces "Zip -> Artifactory" of 2026-12-05:** Lambda and EC2 zip packages live in **S3**: candidate and release buckets the client's IaC owns, reached with the same OIDC roles, so no stored token. Artifactory may be added later as an option.
- **To verify on real runners:** Gradle and .NET builds on each CI system (the Jenkins build container runs as the agent user; `GRADLE_USER_HOME`, `NUGET_PACKAGES` and `DOTNET_CLI_HOME` point at `WORKSPACE_TMP`), the chiseled image under the Kubernetes manifests' user 65532, Trivy and Checkov on the new Dockerfiles.

### 2026-12-06: milestone D, part 3: AWS Lambda (template set 0.16.0)

- **Design:** `docs/design/zip-packages.md`, approved by the owner as recommended. New deploy module `lambda` (`package_kind: zip`): no Dockerfile, registry or base-image pulls; the registry settings do not apply.
- **CI:** `package` runs the language module's package commands (per target, e.g. Go `bootstrap` with `lambda.norpc`, Python wheels for the Lambda platform, Java jar in `lib/`) -> `package-scan` zips reproducibly (sorted entries, fixed timestamps, pinned Python image), scans with Trivy rootfs (vulnerabilities and secrets), makes a Syft SBOM and the SHA-256 -> `upload-candidate` puts it at `s3://<candidate>/<project>/<sha256>/package.zip` -> DEV deploy -> `promote` checks the bytes, signs (`cosign sign-blob`, KMS key, no transparency log), attests the SBOM (`attest-blob`) and copies to the release bucket.
- **Deploy (`lambda-deploy.sh`):** update function code from S3, wait, check Lambda's `CodeSha256` equals the key's SHA-256, publish a version with `--code-sha256`, move the alias (`deploy.alias`, default `live`). CD checks the reference is a release package of this project, downloads, checks the SHA-256 and runs `verify-blob` and `verify-blob-attestation` before every later environment. Rollback = CD by hand with an earlier release package.
- **Settings:** `deploy.alias`, `deploy.candidate_bucket` and `deploy.release_bucket` (blank -> CI variables `GPSTUDIO_CANDIDATE_BUCKET`/`GPSTUDIO_RELEASE_BUCKET`), smoke test as for ECS. Per environment: `GPSTUDIO_LAMBDA_FUNCTION`. Deploy roles: Lambda update, publish and alias on one function, S3 read of the project's prefix. GP Studio creates no buckets, functions or roles; `aws-permissions.md` gives the policies and the release bucket policy.
- Available on all four CI systems. Assess: new tool `zip-package` with role `package-build`, so "build once" passes for zip pipelines. Diagrams, text view and Dependabot (no docker ecosystem) speak of packages, not images.
- Golden cases `gha-node-lambda`, `gl-python-lambda` (buckets from variables), `az-go-lambda`, `jk-java-lambda`; starter sample `python-lambda`. Every generated pipeline still assesses at Level 3.
- **Later:** container-image Lambdas; canary via alias weights. **To verify on real runners:** each CI system end to end against a real function and buckets.

### 2026-12-06: milestone D, part 4: Amazon EC2 (template set 0.17.0)

- **Design:** `docs/design/zip-packages.md` section 5, approved by the owner. New deploy module `ec2` (`package_kind: zip`), same package, S3, signing and CD verification as Lambda.
- **Deploy (`ec2-deploy.sh`):** `ssm send-command` with `AWS-RunShellScript` to the running instances tagged `GPSTUDIO_EC2_TARGET_TAG` (`key=value`, per environment), `--max-concurrency 1 --max-errors 0`; waits (up to an hour, then cancels), prints each instance's result and fails on any error, or when no instance matched. The command is `ec2-install.sh` (generated, readable in the repository) with the checked reference and SHA-256 in front.
- **On each instance (`ec2-install.sh`, as root):** download with the instance's own role, check the SHA-256, unpack (paths checked, modes kept) to `<install_dir>/releases/<sha256>`, switch the `current` link atomically, restart the systemd unit, check it stays up; if not, switch back to the previous release and fail, which stops the rollout. Keeps the last three releases, so a rollback (CD by hand with an earlier release package) needs no download.
- **Settings:** `deploy.service` (default the project name), `deploy.install_dir` (default `/opt/<project>`), buckets and smoke test as for Lambda. Deploy roles: `ssm:SendCommand` on `AWS-RunShellScript` and on instances with the environment's tag only (condition `ssm:resourceTag`), command follow-up, and S3 read of releases for the verifying environments. `ec2-setup.md` lists what the instances need (SSM agent, instance profile that reads only this project's packages, runtime, systemd unit) with a hardened example unit per language. GP Studio creates no instances, roles or units.
- Available on all four CI systems. New test: every generated shell script passes shellcheck (`-s sh`). Golden cases `gha-java-ec2`, `gl-node-ec2` (own unit and folder, buckets from variables), `az-dotnet-ec2`, `jk-go-ec2` (four environments); starter sample `java-ec2`. Every generated pipeline still assesses at Level 3. Milestone D is complete.
- **To verify on real runners:** SSM end to end on Amazon Linux 2023 and Ubuntu instances.

### 2026-12-06: Kubernetes GitOps on GitLab CI, Azure DevOps and Jenkins (template set 0.18.0)

- **Owner go-ahead** (2026-12-06, "proceed with your recommendations"): close the Generate gaps, starting with GitOps on the other three CI systems.
- Same flow as on GitHub: render the overlay with the release image pinned by digest, commit `manifests.yaml` to `gpstudio-deploy/<env>`, Argo CD or Flux applies it; CD verifies the signature first. One pipeline there, so CD checks out the commit CI built.
- **Push credential per CI system:** GitLab: the job token (`gitlab-ci-token`; a Maintainer allows Git push with it under Job token permissions; it acts as the user who started the job). Azure DevOps: `System.AccessToken`, mapped to the push step only (build service needs Contribute and Create branch). Jenkins: the username and password credential `gpstudio-git-push`, bound to the push step only, over HTTPS to `GIT_URL`. `gitops-deploy.sh` sends it as an HTTP header for its own git calls only.
- **Locking and sync wait stay GitHub-only:** `deploy.lock_branches` needs the GitHub deploy App, and `deploy.sync_status` reads GitHub commit statuses. Elsewhere both are off (a warning says so for sync); `kubernetes-setup.md` section 1 explains per CI system how to protect `gpstudio-deploy/*` (GitLab protected branches and environments; Azure branch security that lets only the build service push; Jenkins: push rights only for the credential's account) and what remains. The controller's repository URL follows the CI system (GitLab URL, dev.azure.com, a placeholder for Jenkins).
- Golden cases `gl-node-k8s-argocd`, `az-java-k8s-flux`, `jk-python-k8s-argocd`; sample `gitlab-k8s-argocd`. The three "refuses GitOps" tests are gone.
- **Later:** sync wait through GitLab and Azure DevOps commit statuses (Flux providers `gitlab`, `azuredevops`; Argo CD via webhook notifications). **To verify on real runners:** the job-token push on GitLab, the build-service push on Azure DevOps, the credential push from Jenkins.

### 2026-12-06: Assess, phase 2 (reports, suggestions, UI API)

- **Formats:** `--format md|html|sarif` beside text and JSON. HTML is one page with inline CSS, no scripts and no external links; SARIF 2.1.0 maps critical/high to error, medium to warning, low to note, one result per evidence location.
- **Suggested settings:** `engine.SuggestSettings` starts from `Detect` and adds what the report saw (CI system, region, registry, deploy target, environments, GitOps tool); the result always passes `Generate`. The report recommends `adopt` or `patch`.
- **validate:** its generic workflow rules now run the catalogue checks GP-PI-01, -03 and -04 through the GitHub reader; messages unchanged.
- **UI API:** `GET /api/assess/repos`, `POST /api/assess`, `GET /api/catalogue`; token required, read-only, ids not paths; `gpstudio ui --assess <folder>`. Design `docs/design/assess.md` section 3.4.

### 2026-12-06: Python with Poetry; Node.js with pnpm and Yarn (template set 0.19.0)

- New language modules `python-poetry`, `node-pnpm`, `node-yarn`, on all four CI systems and every target (images, Lambda and EC2 zips). `detect` picks them from `poetry.lock`, `pnpm-lock.yaml` and `yarn.lock`.
- **Poetry:** `poetry_version` (2.5.2) with poetry-plugin-export 1.10.2, installed with pip into their own virtual environment, pinned by version (not by hash; the notes say so). Build: `poetry check --lock`, `poetry sync`, `poetry run pytest`, environments outside the checkout. Images and zips: `poetry export --only main` (with hashes) then `pip install --require-hashes`, so the runtime has exactly the locked main dependencies; distroless Python as for pip and uv. Dependabot `pip`.
- **pnpm and Yarn through Corepack** (bundled with Node.js 22 and 24): no package-manager pin in the templates; the build requires `packageManager` in package.json with a hash (`pnpm@x.y.z+sha512.…`), so Corepack downloads exactly that release and checks it. pnpm: `--frozen-lockfile`, images and zips with `node-linker=hoisted` (no symbolic links, which the zip would drop) and `pnpm prune --prod`. Yarn 2+ only: `--immutable`, `YARN_NODE_LINKER=node-modules` (not Plug'n'Play), `yarn workspaces focus --all --production`, telemetry off. On GitHub, `setup-node` runs without its cache (it needs the package manager installed first); the other CI systems cache the store and Corepack's downloads. Dependabot `npm` (covers both lock files).
- Engine: build commands and language notes now expand `{{...}}` settings.
- Checked here with real installs: Poetry lock check, sync and hashed export; pnpm frozen install, hoisted prod prune; Yarn 4 immutable install, build, production focus. Golden cases `gha-poetry-ecs`, `jk-poetry-ec2`, `gl-pnpm-ecs`, `gha-pnpm-k8s-flux`, `az-yarn-lambda`. Tier-1 languages are now complete.

### 2026-12-06: AWS Lambda from container images (template set 0.20.0)

- New deploy target `lambda-image` ("container-image Lambdas", deferred in the zip-packages design), on all four CI systems. It is an image target like ECS: build, scan, push to `<repo>-candidate` in ECR, deploy to the first environment, promote (copy by digest, sign, attest); CD verifies the signature before each later environment.
- **Dockerfile:** every language's Dockerfile gains a Lambda final stage on AWS's Lambda base image for it (`public.ecr.aws/lambda/nodejs|python|java|dotnet|provided:al2023`, pinned by digest in tools.yaml): the build stage is unchanged; the app goes to `${LAMBDA_TASK_ROOT}` and `deploy.handler` becomes the CMD (Go: the binary is the entry point). Only the lambda stage is pulled for this target, and never for others.
- **Deploy (`lambda-image-deploy.sh`):** `update-function-code --image-uri <repo>@sha256:<digest>`, wait, check `LastUpdateStatus` and that `Code.ResolvedImageUri` ends with that digest, publish a version, move the alias (`deploy.alias`, default `live`).
- **Permissions:** deploy roles may update code, publish and move the alias of one function, and pull from the candidate (first environment) or release repository, which Lambda requires of the caller. The release repository policy also lets the Lambda service of the later accounts pull (`aws:sourceArn` of their functions). Functions must be image functions; IaC ignores `image_uri` and the alias's version.
- **Assess:** GP-CT-03 (non-root) accepts a final stage on an AWS Lambda base image without USER, since Lambda runs the function as its own least-privileged user; unit test added.
- Golden cases `gha-python-lambda-image`, `gha-pnpm-lambda-image`, `gl-go-lambda-image`, `az-dotnet-lambda-image`, `jk-gradle-lambda-image`. **To verify on real accounts:** cross-account image pulls by Lambda, and native modules built on Debian running on Amazon Linux 2023 (tip in the module).

### 2026-12-06: static sites on S3 and CloudFront (template set 0.21.0)

- New deploy target `static-site` (the last target in the build order of section 11, Q8), on all four CI systems. It is a zip target like Lambda and EC2: the same package, `package-scan`, candidate and release buckets, cosign `sign-blob`/`attest-blob` and CD verification.
- **Package:** the Node.js modules (npm, pnpm, Yarn) gain a `static-site` package list: install, build, copy `deploy.build_dir` (default `dist`) into the package. No server code or `node_modules` ship.
- **Deploy (`site-deploy.sh`):** fetch the package by its SHA-256 key, check the hash, unpack with the pinned Python image, require `index.html`, then two `aws s3 sync --delete` passes into the site bucket: assets with `deploy.cache_control` (default `public, max-age=300`), then HTML with `no-cache`. If a CloudFront distribution is set, invalidate `/*` and wait. Smoke test as for the other targets (`deploy.smoke_path`, default `/`).
- **Settings:** CI variables `GPSTUDIO_SITE_BUCKET` and `GPSTUDIO_CLOUDFRONT_DISTRIBUTION`, set per deploy environment (the client's IaC owns both; GP Studio creates neither). Deploy roles may list, write and delete in the site bucket, create and read invalidations of the distribution, and read packages.
- **Assess:** the `zip-package` tool pattern now matches only zips opened for writing, so a deploy script that reads a zip does not count as a build step.
- Golden cases `gha-node-static-site`, `gl-pnpm-static-site`. **To verify on real accounts:** a site bucket behind CloudFront with origin access control.

### 2026-12-06: Amazon EC2 Auto Scaling from baked AMIs (template set 0.22.0)

- **Design:** `docs/design/ec2-ami.md`, owner chose option A (temporary bake instance in the CI account). **Owner decision (2026-12-06):** bake with the AWS CLI and SSM Run Command instead of Packer (Packer needs the Session Manager plugin, which its image lacks).
- New deploy target `ec2-asg` (`package_kind: zip`), on all four CI systems; it uses the language's `ec2` package. CI: package, scan, candidate upload, then **bake** (`ami-bake.sh`): one instance from `deploy.base_ami` (an AMI ID or `resolve:ssm:<parameter>`, default Amazon Linux 2023) in `GPSTUDIO_BAKE_SUBNET` with `GPSTUDIO_BAKE_INSTANCE_PROFILE`, no key pair or inbound rule, root volume encrypted with `GPSTUDIO_AMI_KMS_KEY`; `ec2-install.sh` (with `bake=1`: install and enable, no start) through SSM; stop, `create-image`, terminate (always, by trap). The AMI and snapshot are tagged with the project, commit and package SHA-256; a package baked before is reused.
- **Deploy (`asg-deploy.sh`):** new version of `GPSTUDIO_LAUNCH_TEMPLATE` with the AMI, then `start-instance-refresh` of `GPSTUDIO_ASG_NAME` to that version (min healthy 90%, auto rollback, skip matching), waiting up to two hours.
- **Promote:** as for zips, plus share the AMI with `GPSTUDIO_AMI_SHARE_ACCOUNTS` and sign `ami.json` (`ami_id`, `region`, `package_sha256`) with the release key beside the package. **CD** verifies the package, then `ami.json`'s signature, and that it names the package's SHA-256 and the region, before it refreshes the group.
- Jobs can now set their own time limit (bake 90 minutes, Auto Scaling deploy 150, in-place EC2 deploy 75; default 30) on GitHub Actions, GitLab CI and Azure DevOps.
- Golden cases `gha-go-ec2-asg`, `gl-java-ec2-asg` (own base AMI and instance type), `az-python-ec2-asg`, `jk-dotnet-ec2-asg`. **To verify on real accounts:** a bake end to end, cross-account launch of the shared encrypted AMI (KMS grant for the Auto Scaling service-linked role), and an instance refresh with rollback.

### 2026-12-06: Assess, phase 3 (GitLab, Azure Pipelines, Jenkins readers)

- Readers `engine/assess/gitlab`, `azure`, `jenkins`; the controls are unchanged and learn each platform's equivalents (design `docs/design/assess.md` section 4). Tool recognition adds GitLab security templates and components, Azure tasks and Jenkins plugin steps.
- Settings, not files: the job token's access (GitLab, Azure), service-connection kinds and exclusive locks (Azure), protected-environment approvals (GitLab, Azure). Jenkins approvals are `input` steps with a `submitter`, checked in the file.
- Every generated case on every CI system assesses clean except the gaps its settings create and GP-MT-01 outside GitHub: **Generate gap:** no Renovate configuration for GitLab, Azure DevOps or Jenkins projects.
- Fixtures `gitlab-team`, `azure-team`, `jenkins-team`. Not yet verified against large real-world pipelines; the Jenkins reader reads Groovy without running it (declarative structure, scripted stages best effort).

### 2026-12-06: Modernize (Assess phase 4)

- New command `gpstudio modernize --dir <repo>`: turns Assess findings into a reviewable change set (unified diffs) on the team's own files; `--apply` writes after confirmation. Offline: pins come from `templates/tools.yaml`. Design `docs/design/assess.md` section 8.1.
- Fixes on GitHub Actions workflows and Dockerfiles: permissions, SHA pins (same major), image digests, checkout settings, weakened gates, pull-request guards, deploy concurrency, a scan job for missing scans. Other platforms and structural gaps are listed as skipped with the fix hint. Files GP Studio generated are never edited.
- UI API: `POST /api/modernize` (preview) and `/api/modernize/apply` (needs `approved`, a matching id, and a writable folder; `--assess`/`--add` folders and those added with the start page's Add repository, `POST /api/repos/add`, are read-only). Sample existing pipelines (`templates/demos`, ids `demo:<id>`) are writable only as working copies in `<user cache>/gpstudio/samples`; `POST /api/demos/reset` restores a copy. `/api/assess` takes `profile` and `exceptions` YAML.

### 2026-12-06: Renovate for GitLab CI, Azure DevOps and Jenkins projects (template set 0.23.0)

- New setting `ci.renovate` (default on) for the three CI systems without Dependabot: a seed file `renovate.json5` (created once, then the team's) with weekly updates, minor and patch dependency updates grouped, and container images kept pinned by digest in one group. Azure DevOps turns on Renovate's opt-in `azure-pipelines` manager. With a mirror, image lookups are off, with a comment on adding `hostRules`. The team runs Renovate (hosted app or self-hosted); GP Studio does not.
- Assess GP-MT-01 passes for every generated pipeline on every CI system; the test's platform-gap allowance is gone.

### 2026-12-06: `gpstudio report` (milestone F, build order step 6)

- New command `gpstudio report [project] [-d dir] [-c settings] [-o file] [--no-assess]`: a self-contained HTML page (no scripts, nothing loaded from the network) built by the engine (`Result.ReportHTML`) for reviewers: summary tiles, warnings, the text architecture (Mermaid source folded), quality gates, cloud identities with trust and permissions, environments with their settings, pipeline variables and secrets, artifacts, pinned images and generated files. Unless `--no-assess`, the CLI assesses the project folder and the page shows its level, score, gaps and the settings to confirm in the CI system. Release packaging and the update check wait on open question 4 (asked 2026-12-06).

### 2026-12-06: Modernize on GitLab CI, Azure Pipelines and Jenkins

- The same command and API now fix the other three CI systems (design `docs/design/assess.md` section 8.1): publish and deploy only from the default branch (GitLab `rules`, Azure `condition`, Jenkins `when { branch }`), one deploy at a time (GitLab `resource_group`, Jenkins `disableConcurrentBuilds()`; Azure's exclusive lock stays a setting), scanners that fail the build again, untrusted values read from the environment instead of pasted into scripts, Azure checkouts that do not keep the token, and missing scans as GitLab `.pre` jobs with pinned images. GitHub Actions gains the script-injection fix (expressions moved to `env:`).
- Score on the fixtures after Modernize: gitlab-team 48 to 55, azure-team 38 to 80, jenkins-team 27 to 62.

### 2026-12-06: releases and update check (milestone F; open question 4, distribution, decided)

- **Owner decision (2026-12-06):** publish releases as GitHub Releases of this repository, with an opt-in update check.
- `.github/workflows/release.yml`: on a `vX.Y.Z` tag, tests, then `scripts/release-build.sh` builds static binaries (CGO off, `-trimpath`, version stamped into `brand.Version`) for Linux, macOS and Windows on amd64 and arm64, as `.tar.gz`/`.zip` with `SHA256SUMS`; the publish job (only `contents: write`) creates the release with `gh`. No signing yet (no release key is set up).
- `gpstudio version [--check]`: `--check` asks the GitHub API for the latest release of `brand.Repository` and says whether it is newer; it sends only a fixed User-Agent (and `GH_TOKEN`/`GITHUB_TOKEN` when set, needed while the repository is private), downloads nothing and never runs by itself.

### 2026-12-06: Migrate

- New command `gpstudio migrate --dir <repo> --to <ci.system>` and UI API `POST /api/migrate(/apply)`: reads the old pipeline with the Assess readers, generates the golden path on the target CI system from the suggested settings, maps each old job (mapped, partial, manual, dropped), lists variables to recreate or that OIDC replaces, custom steps and outside references as manual work, and writes `.gpstudio/MIGRATION.md`. The old pipeline files are kept. Design and decisions (recommendations adopted): `docs/design/migrate.md`.

### 2026-12-06: Microsoft Azure approach (milestone E, part 1)

- **Owner decision (2026-12-06), option A of `docs/design/azure.md`:** user-assigned managed identities with federated credentials (one per role, one subject each, no secrets); one Azure Container Registry with ABAC repository permissions for `<name>-candidate` and `<name>`; Cosign signing with an Azure Key Vault key (`azurekms://`), CD verifying with the committed public key; targets in order AKS with GitOps, Azure Container Apps, Azure Functions (zip in Blob Storage, staging slot swap), App Service, VM Scale Sets, each on all four CI systems before the next. GP Studio creates no Azure resources; `azure-permissions.md` lists them.

### 2026-12-06: Azure, part 1: ACR, Key Vault signing, AKS with GitOps on GitHub Actions (template set 0.24.0)

- New cloud module `azure` (`tenant_id` or CI variable `GPSTUDIO_AZURE_TENANT_ID`, `key_vault`, `signing_key`) and registry module `acr` (`name`, `repository`); `deploy.target: kubernetes` now accepts `ecr` or `acr` (`requires_registry` takes a comma-separated list). Azure CLI pinned (`mcr.microsoft.com/azure-cli` 2.94.0 by digest).
- **Sign-in:** a GitHub OIDC token for audience `api://AzureADTokenExchange` is written to a file under `$RUNNER_TEMP` with `AZURE_CLIENT_ID`/`AZURE_TENANT_ID`/`AZURE_FEDERATED_TOKEN_FILE` in the job environment; tool containers get the file read-only. The Azure CLI logs in with `--federated-token`; Cosign reads it through the Azure default credential chain (workload identity). The token is renewed right before signing. Client IDs are CI variables (`GPSTUDIO_AZURE_CI_CLIENT_ID`, per environment `GPSTUDIO_AZURE_CLIENT_ID`).
- **Registry:** `az acr login --expose-token`, then `docker login` with the token; candidate and release repositories in one registry, role assignments with ABAC repository conditions (`azure-permissions.md`). **Signing:** `azurekms://<vault>.vault.azure.net/<key>`; the public key for `cosign.pub` comes from `az keyvault key download`.
- **AKS GitOps:** as on EKS; the deploy identity of each later environment may only pull the release repository, to verify the signature; the release reference must be `<registry>.azurecr.io/<repository>@sha256:<64 hex>`. Kyverno and kubelet pulls documented for ACR.
- Assess learns Azure federated logins (the token request, `--username "$AZURE_CLIENT_ID"`, identities exported to later steps).
- Azure is refused with GitLab CI, Azure DevOps and Jenkins, and for other deploy targets, until they are built. Golden cases `gha-go-aks-argocd`, `gha-java-azure-acr`. **To verify on a real tenant:** Cosign reading the federated token for Key Vault, and ACR ABAC conditions.

### 2026-12-07: Compute Engine managed instance groups (template set 0.39.0); Google Cloud option A complete

- New deploy module `mig` (Google Cloud only, zip packages, signing required), the counterpart of `ec2-asg` and `vmss`. Packages live in Cloud Storage (`deploy.candidate_bucket`, `deploy.release_bucket`, or CI variables when blank) as `gs://<bucket>/<project>/<sha256>/package.zip`, moved with `gcloud storage cp` under the job's service account. The Blob Storage code paths are shared (`CD.ObjStore`).
- **Bake** (job `bake`, CI service account): a temporary VM from `deploy.base_image` in the project of `GPSTUDIO_IMAGE_FAMILY`, zone `GPSTUDIO_BAKE_ZONE`, subnet `GPSTUDIO_BAKE_SUBNET`, no external IP, OS Login only, service account `GPSTUDIO_BAKE_SERVICE_ACCOUNT` with a read-only storage scope. Its startup script runs `vm-install.sh` (metadata-server token, SHA-256 check, enable the unit) and reports through a guest attribute: nothing connects to the VM. The stopped disk becomes an image of the family, labelled with the package SHA-256 in two halves (labels hold 63 characters), so re-runs reuse it; the VM is always deleted.
- **Deploy** (`mig-deploy.sh`, `GPSTUDIO_MIG` = `projects/<p>/(zones|regions)/<loc>/instanceGroupManagers/<name>`): reads the group's one version, copies its instance template (global or regional, Compute Engine API) with only the boot image changed, `rolling-action start-update`, waits for the version target and stability (two hours), and on failure starts an update back to the previous template. `image.json` (`projects/<p>/global/images/<name>`, package SHA-256) is signed at promote and verified by CD, as for VMSS.
- Deploy accounts need Compute Instance Admin (v1) in the group's project (no narrower predefined role covers templates and group updates; custom role documented). Golden cases `gha-python-uv-mig`, `gl-java-gradle-mig`, `jk-go-mig`, `az-node-mig`. **To verify on a real project:** the startup-script bake and guest attribute, `gcloud storage cp` with the external_account credentials, template copy for regional templates, and the rollback path.
- Also fixed: NEXT_STEPS step 1 named `aws-permissions.md` for Google Cloud pipelines.

### 2026-12-07: Cloud Run functions as images (template set 0.38.0)

- `deploy.target: cloud-run` takes `function_target` (blank: an ordinary service) and `function_signature` (`http` or `cloudevent`). With a function name, the generated Dockerfile sets `FUNCTION_TARGET` and `FUNCTION_SIGNATURE_TYPE` and starts the Functions Framework: Node.js runs `node_modules/@google-cloud/functions-framework/build/src/main.js`, Python runs `python -m functions_framework`; Go, Java and .NET programs start the framework themselves. CI, signing and CD are those of a Cloud Run service (no source deploys: Google's Cloud Build would build what runs, not CI).
- Warnings: a function name with `container.generate_dockerfile` off, and a CloudEvent function with an HTTP smoke path. `gcp-permissions.md` and NEXT_STEPS cover the framework dependency, creating the service from an image, and the Eventarc trigger's invoker role. Golden cases `gl-node-pnpm-cloud-run-function`, `jk-python-poetry-cloud-run-event`. **To verify on a real project:** an Eventarc trigger on a service deployed this way.

### 2026-12-07: Google Cloud on Azure DevOps (template set 0.37.0); Google Cloud on every CI system

- Azure DevOps has no Google Cloud connection type. As Google documents, each service account gets an **Azure Resource Manager service connection** with workload identity federation (`gpstudio-gcp-ci`, `gpstudio-gcp-deploy-<env>`, backed by a managed identity with no role assignments) only to issue the federated token: every task that needs Google Cloud is an `AzureCLI@2` task with `addSpnToEnvironment`, which writes `$idToken` and the `external_account` configuration to `$AGENT_TEMPDIRECTORY/gcp`. The provider allows the audience `api://AzureADTokenExchange` and its condition is `assertion.sub.startsWith('sc://<organization>/<project>/')`; each service account trusts one connection's subject. Service account emails are pipeline variables (variable groups per environment), since the connection does not hold them.
- Golden cases `az-java-maven-gke-flux`, `az-python-uv-cloud-run`. **To verify on a real organization:** the ARM connection's `idToken` accepted by Google STS, and branch control on those connections.

### 2026-12-07: Google Cloud on Jenkins (template set 0.36.0)

- Jenkins stages that use Google Cloud bind an *OpenID Connect id token* credential (`gpstudio-gcp-ci`, `gpstudio-gcp-deploy-<env>`, audience the provider's URL) and write it with the `external_account` configuration to `$GPSTUDIO_GCP_DIR` (inside the stage's temporary `HOME`, umask 077, removed when the stage ends). The refresh before signing rebinds the credential. Service account emails are global variables (`GPSTUDIO_GCP_CI_SERVICE_ACCOUNT`, `GPSTUDIO_<ENV>_GCP_SERVICE_ACCOUNT`).
- Jenkins tokens carry no repository claim, so the provider's attribute condition is `assertion.sub.startsWith('<jenkins>/job/<folder>/job/<name>/')`; each service account still trusts one exact subject. Golden cases `jk-go-gke-argocd`, `jk-dotnet-cloud-run`. **To verify on a real Jenkins:** the token exchange with Google STS, and the issuer reachable from Google.

### 2026-12-07: Google Cloud on GitLab CI (template set 0.35.0)

- GitLab jobs that use Google Cloud get an `id_tokens` token whose audience is the provider's URL (with `${GPSTUDIO_GCP_PROJECT_NUMBER}` when the number is a CI/CD variable). The job writes it and the `external_account` configuration to `$HOME/gcp` (umask 077), as on GitHub Actions; no refresh step (the token lives as long as the job). Artifact Registry login, GKE GitOps and Cloud Run work as on GitHub Actions.
- `gcp-permissions.md` maps and conditions on `project_path` for GitLab (on `repository` for GitHub). Golden cases `gl-java-maven-gke-flux`, `gl-node-cloud-run`. **To verify on a real GitLab:** a CI/CD variable inside `id_tokens: aud`, and the subject GitLab sends for environment jobs.

### 2026-12-07: Google Cloud Run on GitHub Actions (template set 0.34.0)

- New deploy module `cloud-run` (Google Cloud only, needs `artifact-registry` and signing; GitHub Actions first). Per environment `GPSTUDIO_CLOUD_RUN_SERVICE` holds the service's resource name (`projects/<project>/locations/<region>/services/<name>`). The deploy runs `gcloud run deploy --image <digest> --no-traffic` (optionally `--container` for multi-container services, `deploy.container`), checks the new revision is ready and runs that image, then `update-traffic --to-revisions <rev>=100` and checks all traffic is on it; then the smoke test. The previous revision stays for a rollback by moving traffic back.
- Deploy accounts: Cloud Run Developer on their one service and Service Account User on its runtime account; later ones also read the release repository, to verify. The Cloud Run service agent pulls images (Artifact Registry Reader across projects, documented). Golden cases `gha-node-cloud-run`, `gha-python-uv-cloud-run`. **To verify on a real project:** the revision's Ready condition and image as `gcloud` prints them, and the deploy with an impersonated account.

### 2026-12-07: Google Cloud, part 1 on GitHub Actions (template set 0.33.0)

- **Owner decision (2026-12-07), option A of `docs/design/gcp.md`:** Workload Identity Federation with one service account per role (each lets exactly one subject impersonate it), Artifact Registry with a candidate and a release registry repository, Cloud KMS signing, targets in order GKE with GitOps, Cloud Run, Cloud Run functions as images, managed instance groups; each on all four CI systems.
- New cloud module `gcp` (`project_id`, `project_number` or CI variable `GPSTUDIO_GCP_PROJECT_NUMBER`, `workload_pool`, `workload_provider`, `kms_key` as a full key version name) and registry `artifact-registry` (`location`, `project`, `repository`, `image`; candidates in `<repository>-candidate`). Service account emails are CI variables (`GPSTUDIO_GCP_CI_SERVICE_ACCOUNT`, per environment `GPSTUDIO_GCP_SERVICE_ACCOUNT`).
- **Sign-in:** the job requests a GitHub OIDC token for the provider's URL and writes it, with an `external_account` credential configuration that impersonates the service account, into a folder under `$RUNNER_TEMP` (umask 077). Tool containers get it read-only at `/var/run/gcp` (`GOOGLE_APPLICATION_CREDENTIALS`, `CLOUDSDK_AUTH_CREDENTIAL_FILE_OVERRIDE`); the token is renewed before signing. Docker logs in to Artifact Registry with `gcloud auth print-access-token` (pinned Google Cloud CLI image). Cosign signs with `gcpkms://`.
- **GKE GitOps:** the `kubernetes` target accepts `artifact-registry`; later environments verify with a service account that may only read the release repository; the release reference must be `<location>-docker.pkg.dev/<project>/<repository>/<image>@sha256:<64 hex>`. `gcp-permissions.md` lists the pool, provider (with an attribute condition on the repository), service accounts and repository-scoped roles. Other CI systems and deploy targets are refused with Google Cloud until built. Golden cases `gha-go-gke-argocd`, `gha-java-gcp-ar`. **To verify on a real project:** Cosign `gcpkms://` and gcloud with the `external_account` file, and impersonation from a GitHub environment subject.

### 2026-12-06: Azure App Service from zip packages (template set 0.32.0)

- New deploy module `app-service-zip` (Azure only, all four CI systems): a code web app on App Service for Linux, with the Functions flow (signed zip in Blob Storage, `deploy.slot` then swap). Per environment `GPSTUDIO_WEB_APP` (the app's resource ID). The deploy refuses container and Function apps, checks the slot, `az webapp deploy --type zip --clean true` to the slot, then swaps.
- Packages run as CI built them (`SCM_DO_BUILD_DURING_DEPLOYMENT=false`, documented): Node.js and .NET use their existing package; Java and Python use the EC2 layout (`app.jar`; dependencies beside the code). Go is refused (no App Service runtime). Golden cases `gha-node-app-service-zip`, `gl-python-pip-app-service-zip`, `jk-java-maven-app-service-zip`, `az-dotnet-app-service-zip`. **To verify on a real tenant:** OneDeploy to a slot with Entra-only sign-in (basic auth off), and Python imports from the package root.

### 2026-12-06: Azure VM Scale Sets from baked images (template set 0.31.0)

- New deploy module `vmss` (Azure only, all four CI systems), the Azure counterpart of `ec2-asg`: the Blob Storage zip flow, plus a CI `bake` job after the candidate upload. The bake starts a temporary VM from `deploy.base_image` (default `Canonical:ubuntu-24_04-lts:server:latest`, size `deploy.vm_size`, default `Standard_D2s_v5`) in `GPSTUDIO_BAKE_RESOURCE_GROUP` / `GPSTUDIO_BAKE_SUBNET` with the bake identity `GPSTUDIO_BAKE_IDENTITY`, no public IP and no NSG; installs the package with Run Command (the EC2 install script, reading Blob Storage with the VM's identity); deprovisions, generalizes and captures it as an Azure Compute Gallery image version in `GPSTUDIO_GALLERY_IMAGE` (`1.<yyyymmdd>.<hhmmss>`, tagged with the package SHA-256 so a re-run reuses it); the VM is always deleted.
- Promote writes `image.json` {image_id, package_sha256} beside the release package, signed with the Key Vault key. CD verifies the package, then `image.json` and that it names this package, before it deploys.
- Deploy: per environment `GPSTUDIO_VMSS` (scale set resource ID, upgrade policy Rolling required); the scale set's image reference is set to the version and the job waits for the rolling upgrade (Completed; Faulted or Cancelled fail; 2 h limit) and checks every instance runs the latest model; then the smoke test.
- The bake replicates to the gallery's region only; other regions are the IaC's job (documented). Golden cases `gha-python-uv-vmss`, `gl-node-vmss`, `jk-go-vmss`, `az-dotnet-vmss`. **To verify on a real tenant:** the bake end to end (Run Command, generalize, version create), the rolling upgrade poll, and IMDS-token Blob reads on the bake VM.

### 2026-12-06: Azure App Service for containers (template set 0.30.0)

- New deploy module `app-service` (Azure only, needs `acr` and signing; all four CI systems): Web App for Containers on Linux. Per environment `GPSTUDIO_WEB_APP` holds the app's resource ID. The deploy checks the slot `deploy.slot` (default `staging`) exists and pulls with its managed identity (`acrUseManagedIdentityCreds`), sets the slot's image by digest (`az webapp config container set`), checks the slot runs exactly `DOCKER|<image>`, swaps into production (warm-up first) and checks production runs it; then the smoke test. The previous release stays in the slot for a swap back.
- Deploy identities: Website Contributor on their one app; the later ones also Repository Reader on the release repository, to verify. The app and slot pull with their own managed identities.
- App Service from zip packages (code apps) waits: it would reuse the Functions flow. Golden cases `gha-node-app-service`, `gl-java-maven-app-service`, `jk-go-app-service`, `az-dotnet-app-service`. **To verify on a real tenant:** `linuxFxVersion` after setting a digest reference, and the swap with managed-identity pulls.

### 2026-12-06: Azure Functions with zip packages in Blob Storage (template set 0.29.0)

- New deploy module `functions` (Azure only, all four CI systems): the zip flow of Lambda/EC2 with **Azure Blob Storage** instead of S3. One storage account (`deploy.storage_account`, or CI variable `GPSTUDIO_STORAGE_ACCOUNT`) with a candidate and a release container (`deploy.candidate_container`, default `candidate`; `deploy.release_container`, default `release`). Packages are `https://<account>.blob.core.windows.net/<container>/<project>/<sha256>/package.zip`; the pinned Azure CLI uploads and downloads with `--auth-mode login` (Entra only, no account keys). Promote uploads the checked package to the release container (no server-side copy), then the Key Vault signature and SBOM attestation beside it.
- Deploy: the job downloads the package, checks its SHA-256 against the reference, `az functionapp deployment source config-zip` to the slot `deploy.slot` (default `staging`), then `slot swap` into production (Azure warms the slot up first). The previous release stays in the slot, so swapping again rolls back. Per environment `GPSTUDIO_FUNCTION_APP` holds the app's resource ID. Deploy identities: Website Contributor on their one app, Storage Blob Data Reader on one container.
- Packages: Node.js (npm, pnpm, Yarn) and .NET use their existing package commands; Python (pip, uv, Poetry) gets a `functions` package with dependencies in `.python_packages/lib/site-packages`. Java and Go are refused for now (their Functions packaging needs plugins or custom handlers).
- A zip target ignores the registry settings, so the default `registry.type` no longer clashes with Azure. Golden cases `gha-python-functions`, `gl-node-functions`, `jk-dotnet-functions`, `az-python-pip-functions`. **To verify on a real tenant:** config-zip with Entra-only auth on the slot, and the swap's warm-up.

### 2026-12-06: Azure on Azure DevOps (template set 0.28.0); Azure on every CI system

- Azure (ACR, Key Vault signing, AKS GitOps, Container Apps) now works with Azure Pipelines, so on all four CI systems. Each identity is an *Azure Resource Manager* service connection with workload identity federation (`gpstudio-azure-ci`, `gpstudio-azure-deploy-<env>`), with branch control and, for approved environments, approvals, as for AWS. Every step that needs Azure is an `AzureCLI@2` task naming the connection with `addSpnToEnvironment: true`; it writes the task's `idToken` to a file under the agent's temp folder and exports `AZURE_CLIENT_ID`/`AZURE_TENANT_ID`/`AZURE_FEDERATED_TOKEN_FILE` for the pinned tool containers. Each task gets a fresh token, so no renewal step. No client ID or tenant variables.
- Subjects are `sc://<organization>/<project>/<connection>` (the Azure DevOps module's subjects now use `{{cloud.provider}}`). `AzureCLI@2` needs the Azure CLI on the agent (Microsoft-hosted agents have it).
- `azure-permissions.md` names the right place for each value on every CI system (service connection, CI/CD variable, global variable, environment). Golden cases `az-java-container-apps`, `az-go-aks-flux`. **To verify on a real organization:** `idToken` from `addSpnToEnvironment` on a workload identity federation connection.

### 2026-12-06: Azure on Jenkins (template set 0.27.0)

- Azure (ACR, Key Vault signing, AKS GitOps, Container Apps) now works with Jenkins. Each identity has an *OpenID Connect id token* credential (`gpstudio-azure-ci`, `gpstudio-azure-deploy-<env>`, audience `api://AzureADTokenExchange`); the login step writes the token to a file under the stage's `$HOME` and the identity to `$GPSTUDIO_AZURE_ENV`, which later steps of the stage source (like `$GPSTUDIO_AWS_ENV` for AWS). The token is re-bound before signing. Client IDs are global variables (`GPSTUDIO_AZURE_CI_CLIENT_ID`, `GPSTUDIO_<ENV>_AZURE_CLIENT_ID`).
- As with AWS on Jenkins, every federated credential's subject is the default branch job's URL: Jenkins id tokens cannot name the environment.
- Assess: writing `AZURE_FEDERATED_TOKEN_FILE=$HOME/...` counts as a cloud login, so per-environment identities are seen on Jenkins. Golden cases `jk-go-container-apps`, `jk-node-aks-argocd`. **To verify on real Jenkins:** the id token credential with the Entra audience.

### 2026-12-06: Azure on GitLab CI (template set 0.26.0)

- Azure (ACR, Key Vault signing, AKS GitOps, Container Apps) now works with GitLab CI. Each job that signs in gets a GitLab ID token with audience `api://AzureADTokenExchange` (`id_tokens`), written to a file under the job's `$HOME` (inside the project folder, so Docker-in-Docker tool containers can mount it; removed after the job). Client IDs are CI/CD variables (`GPSTUDIO_AZURE_CI_CLIENT_ID`, environment-scoped `GPSTUDIO_AZURE_CLIENT_ID`). The ID token lives as long as the job, so no renewal step.
- As with AWS on GitLab, every federated credential's subject is `project_path:<group>/<project>:ref_type:branch:ref:<default branch>`: GitLab ID tokens cannot name the environment in the subject. Separation rests on protected environments and environment-scoped protected variables (warning in `NEXT_STEPS.md`).
- Fixed: Azure `NEXT_STEPS.md` asked for `kms:GetPublicKey` when committing the public key. Golden cases `gl-python-container-apps`, `gl-java-aks-flux`. **To verify on a real GitLab:** the federated credential exchange with a GitLab.com ID token.

### 2026-12-06: Azure Container Apps deploy target on GitHub Actions (template set 0.25.0)

- New deploy module `container-apps` (needs `acr` and signing; GitHub Actions only for now). Per environment, the variable `GPSTUDIO_CONTAINER_APP` holds the app's resource ID, so no subscription is chosen at sign-in. `deploy.container` names the container whose image changes (default: project name).
- The deploy job signs in as the environment's managed identity, runs `az containerapp update --image <ref>@sha256:...` (a new revision), waits up to 10 minutes for the revision to be Provisioned and Healthy, then checks the app's latest ready revision is that one with that image, then smoke tests. Apps must use single revision mode (the script refuses multiple mode), so traffic stays on the old revision until the new one is ready.
- Deploy identities: Container Apps Contributor on their one app; the later ones also Repository Reader on the release repository, to verify. The app pulls with its own managed identity (Repository Reader on the candidate repository for the first environment, the release repository after). No registry passwords.
- Fixed in the same change: Azure `NEXT_STEPS.md` pointed to `aws-permissions.md` and showed the Harbor robot-account note for ACR; `azure-permissions.md` named the tenant variable as the CI client ID when the tenant was blank.
- Golden case `gha-node-container-apps`. **To verify on a real tenant:** revision health states for apps that scale to zero, and the az CLI's `containerapp` commands in the pinned image without the extension.

### 2026-12-06: Modernize replaces stored cloud keys with OIDC and adds update bots

- GP-CR-01: long-lived AWS keys in GitHub Actions, GitLab CI and Jenkins pipelines become an OIDC role login; the role ARN comes from the CI variable `GPSTUDIO_AWS_ROLE_ARN` (never the repository) and the change set's notes give the trust policy the team's IaC creates. Azure Pipelines gets guidance (OIDC service connection is a setting). Accepted trade-off: a job that also runs for pull requests now holds `id-token: write`; the role must trust only the default branch.
- GP-MT-01: a missing Dependabot (GitHub) or Renovate (other CI systems) configuration is created; Dependabot missing ecosystems gets them added; GP Studio projects are left to their settings. Change sets can create new files.
- Fixed: a Dependabot file with no `updates:` crashed Assess.
