# GP Studio

**The golden path to secure delivery.**

GP Studio (Golden Path Studio) generates secure CI/CD pipelines into your repository. Single binary for
Windows, Linux and macOS. Runs locally: no telemetry, no credentials, nothing
leaves your machine.

> Formerly SecureFlow: projects saved under that name still open, and the
> tool lists the old files to move or delete. Name and checks: `SPEC.md`
> (section 1). Status: milestones A and B (GitHub Actions CI for Java/Maven
> and Node.js on AWS; CD to Amazon ECS and to EKS with Argo CD or Flux) and
> C: GitLab CI, Azure DevOps Pipelines and Jenkins, each with CD to Amazon
> ECS and to EKS with GitOps. Milestone D: Go, Python (pip, uv or Poetry),
> Node.js with npm, pnpm or Yarn, Java with Gradle and .NET builds on all four CI systems, and AWS Lambda and Amazon
> EC2 deploys (signed zip packages in S3; EC2 in place through SSM Run Command;
> Lambda also from container images; EC2 Auto Scaling from AMIs baked in CI),
> plus static sites on S3 and CloudFront. Milestone E (in progress): Microsoft
> Azure on all four CI systems (Azure Container Registry, Key Vault signing,
> managed identities with federated credentials; CD to AKS with GitOps, to
> Azure Container Apps, to Azure Functions from signed zip packages in Blob Storage, and to Azure App
> Service with slot swaps, and to VM Scale Sets from gallery images baked in CI).
> Google Cloud has started on GitHub Actions: Workload Identity Federation with a
> service account per role, Artifact Registry, Cloud KMS signing and GKE with GitOps.

## Download a release

Each `v*` tag publishes binaries for Windows, Linux and macOS (amd64 and arm64)
on the repository's Releases page, with `SHA256SUMS` (`sha256sum -c SHA256SUMS`).
`gpstudio version --check` says whether a newer release exists. It is the only
command that contacts anything, and only when you run it. It sends nothing about
you or your projects. While the repository is private it needs a token in
`GH_TOKEN` or `GITHUB_TOKEN`. To release, push a tag such as `v0.23.0`.

## Get the code

You need [Go](https://go.dev/dl/) 1.24 or later and Git. Node.js 18+ is only
needed for the Windows launcher below or to change the UI. The repository is
private: ask the owner for access first.

```bash
git clone https://github.com/magnuscloud/assets-gp-studio.git
```
```bash
cd assets-gp-studio
```

The same two commands work in PowerShell. Run everything below from this
folder.

**Already have a clone from before the rename** (the repository used to be
`magnuscloud/SecureFlow`)? GitHub redirects the old address for now, but point
your clone at the new one:

```bash
git remote set-url origin https://github.com/magnuscloud/assets-gp-studio.git
```

## Try it

```bash
go build -o gpstudio ./cmd/gpstudio
```
```bash
./gpstudio init --config testdata/cases/gha-java-maven-aws/config.yaml --dry-run
```

Generated files go to `output/<project name>/` in the folder you run the tool
from (created if missing, and git-ignored here so client files are never
committed to this repo). Review and adapt them there, then copy them into the
project's repo. Use `--dir` to write somewhere else. To re-generate later from
the saved settings: `gpstudio init --dir output/<project name>`.

After updating GP Studio, `gpstudio upgrade <project name>` regenerates a
project with the new templates: it shows the template and module versions the
files were made with and the new ones, a diff of every change, and writes
only after you confirm. `gpstudio validate <project name>` checks a project
without writing anything; `gpstudio validate --dir <repo>` checks the copy in
the project's repo (it needs `gpstudio.yaml` there, or `--config`). It reports
invalid settings, generated files that are missing, out of date or changed by
hand, gates made non-blocking or scanners removed in edited workflows, and in
every workflow actions not pinned by commit SHA, missing `permissions:` and
`pull_request_target`. It exits with status 1 on errors (`--strict`: on
warnings too) and prints JSON with `--json`, so it can run in CI.

`gpstudio report <project name> -o report.html` writes one self-contained HTML
page for the people who review a pipeline: its jobs, quality gates, cloud
identities and what each may do, environments, settings to create, pinned
images and generated files, with an Assess summary of the project folder
(`--no-assess` leaves it out). The page loads nothing from the network.

### Assess a pipeline GP Studio did not generate

```bash
gpstudio assess --dir ../orders-api
```

`assess` reads an existing repository's pipelines (GitHub Actions, GitLab CI,
Azure Pipelines and Jenkinsfiles) and
reports, control by control, how far they are from the golden path: 35
controls in eight groups (pipeline integrity, credentials, code security,
quality gates, container, supply chain, deploy, maintenance). Each control is
pass, equivalent (met with another recognised tool, such as CodeQL or Snyk),
partial, fail, unknown (cannot be told from the files) or n/a, with the file
and line and the GP Studio setting that closes the gap. The summary gives a
score out of 100, a coverage figure (how much could be checked) and a level:
1 Baseline, 2 Hardened, 3 Golden path. Settings that live in GitHub, such as
required reviewers, are listed to confirm by hand.

It reads files only: nothing is run, nothing is sent anywhere, the repository
is not changed. `--format json --out report.json` writes the machine-readable
report; `--exceptions <file>` accepts gaps with a reason and an expiry;
`--profile <file>` adjusts severities for a client; `--fail-under <score>` and
`--strict` make it exit with status 1, so it can run in CI. `--format` also
takes `md`, `html` (one self-contained page) and `sarif` (for code-scanning
tools). Reports end with the `gpstudio.yaml` settings that would generate a
golden-path pipeline for the repository. `gpstudio ui --assess <folder>` lets
the local UI assess that folder, read-only. The design is in
`docs/design/assess.md`.

```bash
gpstudio modernize --dir ../orders-api           # preview the fixes as a diff
gpstudio modernize --dir ../orders-api --apply   # write them, after a confirmation
```

`modernize` fixes what Assess found in the team's own pipelines (GitHub
Actions, GitLab CI, Azure Pipelines, Jenkinsfiles) and Dockerfiles:
least-privilege permissions, actions pinned by SHA and images by digest (from
GP Studio's own pins, offline), checkout settings, weakened gates, untrusted
values pasted into scripts, publishing and deploying only from the default
branch, one deploy at a time, jobs for missing scans, an OIDC role login in
place of stored AWS keys, and a Dependabot or Renovate configuration when
there is none. Everything else is listed with the fix to make by hand.
Files GP Studio generated are left to `gpstudio upgrade`.

```bash
gpstudio migrate --dir ../orders-api --to github-actions           # preview
gpstudio migrate --dir ../orders-api --to github-actions --apply   # write it
```

`migrate` moves a pipeline to another CI system as the golden path, not a
line-by-line copy: each old job is mapped to the new jobs that do the same
work, and custom steps, plugins, outside templates and the variables to
recreate are listed in `.gpstudio/MIGRATION.md`. The old pipeline files are
kept until you remove them. Design: `docs/design/migrate.md`.

Or use the local web UI (same engine, same output):

```bash
./gpstudio ui
```

It listens on 127.0.0.1 only, opens your browser with a one-time key in the
link, and can write only inside the output folder. It uses port **8000**
(`http://127.0.0.1:8000`). If that port is in use, it suggests the next free
one (press Enter) or lets you type another; `--port 8080` picks one up front,
`--port 0` any free port.

- **Layout:** four equally important modules. The start page shows a card
  for each, grouped as **New pipeline** (Generate) and **Existing pipelines**
  (Assess, Modernize, Migrate); each opens the module's own
  page (`#/generate`, `#/assess`, `#/modernize`, `#/migrate`). **Generate**
  lists your pipelines with CI system, language, cloud, deploy target,
  template set (and whether an update is available) and files edited by hand,
  with **+ New pipeline**. **Assess**, **Modernize** and **Migrate** list your
  repositories and pipelines with level, score and coverage; fixes Modernize
  can make; or the current CI system and where it can move; each with
  **+ Add repository**, and four **sample pipelines** (GitHub Actions,
  GitLab CI, Azure DevOps, Jenkins) to try them on: the tool works on a copy
  in your user cache folder, and **Reset** puts a sample back. Checking only
  reads files; Assess numbers are remembered in your user cache folder so the
  next start shows them. Generate, Modernize and Migrate share one review
  step: the files with their diffs, **Download patch** (Modernize and
  Migrate), a tick for "I reviewed", then apply. The top bar has **Home**
  (the start page), **Supported** (what this version supports and what comes
  next, by CI system, language, cloud, registry and deploy target, read from
  the template catalog), **Settings** (starting settings, the Assess control
  catalogue with filters, how client profiles and accepted risks work, privacy)
  and **Guide** (what a golden path is, what you get, tips).
  An open project has four equal tabs: **Generate** (the wizard, opened
  first), **Assess**, **Modernize** and **Migrate**. Back, Forward and
  reload work; the address names the open project. See
  `docs/design/ui-redesign.md`.
- **Repositories** (Assess, Modernize and Migrate pages): repositories with pipelines GP
  Studio did not generate: folders in the output folder that are git
  repositories or have a pipeline (or the `--dir` folder itself), plus folders
  added with **+ Add repository** (type the folder's full path, or `~/...`)
  or named with `--add <folder>`, both kept in
  `<user config>/gpstudio/workspace.yaml` for later runs, and `--assess
  <folder>` (this run only). **Remove** (or `--forget <folder>`) takes one off
  the list; the folder itself is not touched. Each shows its CI system, language and pipeline files;
  **Assess** opens the Assess screen (every CI system Assess can read): level, score,
  coverage, what blocks the next level, scores by category, every gap with
  its file and line, and HTML, Markdown or SARIF export; **Start golden path
  from this** opens Generate with the settings Assess suggests. A saved
  project's own Assess tab assesses its generated files. Load a client
  profile or an exceptions file (YAML) on the screen; they are used for that
  page only and never stored. **Fix in place (Modernize)** previews fixes as
  one change set: choose which controls to fix, review each file's diff, tick
  that you reviewed it, then apply (only for folders inside the output folder;
  for folders named on the command line it shows the `gpstudio modernize
  --apply` command). Files GP Studio generated are never touched.
  **Move to another CI (Migrate)** picks a target CI system and previews the
  move: how each job maps, the controls the golden path adds, variables and
  secrets to recreate, what needs a person, and each file's diff; tick that
  you reviewed it, then write the new pipeline (old pipeline files stay; a
  `.gpstudio/MIGRATION.md` lists the follow-ups). Read-only folders show the
  `gpstudio migrate --apply` command instead. A saved project has the same
  screen in its Migrate tab.
  **Start golden path** opens Generate with the settings detected in it.
  Added folders are read-only: the only path the browser ever sends is the
  one typed into Add repository, which the server checks (an existing folder,
  not the file system root or your home folder); after that it uses ids.
- **Start page (My pipelines):** every project in the output folder, newest
  first. Click one to open its overview and edit any section; changes are
  saved as you make them. **Copy to new** starts a project with the same
  settings, without the project name, repository and image name. **Delete**
  moves the project folder to `output/.deleted/<name>-<date>` (with Undo on
  the page); empty that folder yourself when you no longer need it. Projects
  generated before settings were saved are listed too: opening one recovers
  its CI system, language, cloud and registry from `.gpstudio/lock`.
- **Starter samples:** **+ New pipeline** asks "Start blank or from a sample?" and shows them as cards, filterable by CI system, language and deploy target. Ready-made projects with example values (Java
  service on AWS and on each CI system, Python service to ECS, Go service to
  EKS with Argo CD, .NET service to ECS, Python function on Lambda, Java service on EC2, GitLab CI to EKS with Argo CD, Gradle on GitLab CI, Node.js web app, Harbor without internet on runners,
  Artifactory without cloud access, onboarding an existing app). **Open
  sample** shows every setting and lets you preview the pipeline; nothing is
  saved until you press Save. From the CLI:
  `gpstudio init --sample java-service-aws --dry-run`. Samples live in
  `templates/samples/` and are listed in `templates/catalog.yaml`.
- **Settings, one section at a time:** Project → Build → Cloud and registry →
  Image mirror (optional) → Security gates → Review. Every field has a default
  except the project name. The GitHub repository and a Harbor or other
  registry's host and path are optional and show an example: left blank,
  the role's trust policy shows `<owner>/<name>` to fill in, and the pipeline reads
  the registry host and path from the repository variables
  `GPSTUDIO_REGISTRY_HOST` and `GPSTUDIO_REGISTRY_REPOSITORY`. **Next** saves
  and checks the section; the left-hand list shows which sections are done or
  need attention, and you can jump to any of them.
- **Review** lists every setting with an Edit link, then **Preview pipeline**
  → Architecture (confirm) → Files (content and diff) → Apply.
- **Starting settings:** on Review, *Use as starting settings* makes new
  projects start with the same CI, cloud, registry, mirror and security
  choices (saved in `output/gpstudio-defaults.yaml`).

Settings are saved in `output/<project name>/gpstudio.yaml`, even if
incomplete. A new project is first saved by Next or Save; after that every
change is saved automatically, and leaving the project saves too. Renaming a
saved project needs Save (it is saved under the new name). The CLI reads the same file:
`gpstudio init --dir output/<project name>`. (The browser edition keeps
everything in the browser's local storage.)

### Windows laptops that block unsigned programs

If App Control (or a similar policy) refuses to run `gpstudio.exe` or
`go run`, use the Node.js launcher instead. It compiles the same Go code to
WebAssembly and runs it inside `node.exe`, so no new executable is created.
Needs Node.js 18+ and Go (Go is only used to build). In PowerShell, from the
`assets-gp-studio` folder:

```powershell
node gpstudio.cjs ui
```

Same UI, same security checks (127.0.0.1 only, one-time key, writes only
inside `output\`). Options: `--port 8080` (default 8000), `--no-open`, `--dir <folder>`, and
`--no-build` to reuse the last build in `dist-node\`. Other commands work too,
for example `node gpstudio.cjs init --config gpstudio.yaml --dry-run`
(`init` needs `--yes` or `--dry-run`, as it cannot prompt). Paths in the UI
appear as `/C:/Users/...`; that is the same folder.

`init` also saves `gpstudio.yaml` in the output folder, so the project
appears in the UI. `init` shows the pipeline architecture first, then the file tree and a diff,
and writes only after you confirm (or with `--yes`). `--arch-out arch.md`
saves the architecture as a Mermaid diagram, and `--arch-out arch.drawio` as a draw.io
file (also a download button on the UI's Architecture step).

## What a generated pipeline does

Build and test → secret scan (Gitleaks) → SAST (Semgrep) → dependency scan
(Trivy) → IaC scan (Checkov) → build image → image scan (Trivy) → SBOM (Syft)
→ on the default branch only: push to the registry by digest, sign with a
cloud KMS key and attest the SBOM (Cosign). Only the publish job can reach the
cloud, through OIDC; no long-lived keys.

**No infrastructure code is generated.** The AWS resources the pipeline uses
(the CI role, the ECR repository, the KMS signing key) come from the IaC that
owns your accounts. `.gpstudio/aws-permissions.md` lists exactly what that
code must provide: the role's trust and permission policies as JSON, and the
repository and key settings. No account IDs are written into any file.

### GitLab CI

With `ci.system: gitlab-ci` the same stages are generated into
`.gitlab/gpstudio-ci.yml`, included from a starter `.gitlab-ci.yml`. Jobs run
in a pinned Docker CLI image with a Docker-in-Docker service (runners must
allow privileged containers; GitLab.com's hosted runners do), the build runs in
the language's pinned build image, and AWS access comes from a GitLab ID token
in the jobs that need it. With a deploy target, CD is the later part of the same
pipeline: INT and PROD are manual jobs in protected environments, and a pipeline
run by hand with `GPSTUDIO_RELEASE_IMAGE` rolls back. GitLab ID tokens cannot
name the environment, so the deploy roles trust the default branch; NEXT_STEPS
says how to protect it. Kubernetes (GitOps) deploys are GitHub-only for now.

### Azure DevOps Pipelines

With `ci.system: azure-devops` the same stages are generated into
`.azure-pipelines/gpstudio-ci.yml`, one multi-stage pipeline with a stage per
job. Jobs run on Microsoft-hosted `ubuntu-24.04` agents (or `ci.pool`, a
self-hosted Linux pool with Docker), the build runs in the language's pinned
build image as a container job, and AWS access comes from an AWS service
connection per role (AWS Toolkit for Azure DevOps, *Use OIDC*): the role trusts
that one connection, and the connection's checks (branch control, approvals)
decide which runs may use it. With a deploy target, INT and PROD are later
stages that deploy to Azure DevOps environments behind approval checks, and a
run started by hand with the `releaseImage` parameter rolls back. Set
`ci.organization_id` (the organization's GUID) to fill in the OIDC issuer.
Kubernetes (GitOps) deploys are GitHub-only for now.

### Jenkins

With `ci.system: jenkins` the same stages are generated into
`.jenkins/gpstudio.Jenkinsfile`, a declarative Pipeline for a multibranch job
(set it as the job's Script Path). CI runs as one stage on an agent labelled
`ci.agent_label` (Docker and bash) whose nested stages share a workspace; the
build runs in the language's pinned build image (Docker Pipeline plugin). AWS
access comes from OpenID Connect id tokens that Jenkins issues (OpenID Connect
Provider plugin; set `ci.jenkins_url` and `ci.repository`, the job path). With
a deploy target, INT and PROD are later stages that wait for an input step
only their approvers may confirm, and a build of the default branch with the
`RELEASE_IMAGE` parameter rolls back. Jenkins id tokens name the job, not the
stage, so the deploy roles trust the default branch; NEXT_STEPS says how to
protect it. Kubernetes (GitOps) deploys are GitHub-only for now.

## Your own registry and image mirror

Images can be pushed to Amazon ECR (OIDC, no stored credentials), Harbor, or
any other OCI registry such as Artifactory or Nexus (robot account: you create
the CI secret, GP Studio never sees it). Scanner and base images can be pulled
through your own pull-through cache or proxy instead of the public internet.
Digest pins are kept.

```yaml
registry:
  type: harbor                      # ecr | harbor | oci
  host: harbor.example.com
  repository: claims/claims-api
mirror:
  registries:
    docker.io: harbor.example.com/dockerhub-proxy
    ghcr.io: harbor.example.com/ghcr-proxy
    gcr.io: harbor.example.com/gcr-proxy
  login: basic                      # none | basic (pull-only robot account)
  required: true                    # fail if anything would come from the internet
```

See `testdata/cases/gha-java-harbor-mirror` for the full generated output.

## Layout

| Path | Purpose |
|---|---|
| `engine/` | Schema validation, pipeline model, rendering, diff, guarded writes |
| `cli/` | Thin command-line front end (`init`, `upgrade`, `validate`, `assess`, `modernize`, `migrate`, `report`, `ui`) |
| `engine/assess/` | Assess: observed pipeline model, control checks, scoring; one reader package per CI platform |
| `cmd/gpstudio-node/`, `gpstudio.cjs` | Same code as WebAssembly under Node.js, for machines that block unsigned programs |
| `server/` | Local HTTP server for the UI: 127.0.0.1 only, token, same-origin, guarded writes |
| `web/` | React UI source; built output in `web/dist` is embedded in the binary |
| `templates/` | Versioned template set: modules (`ci/`, `lang/`, `cloud/`, `registry/`), schemas, pinned tools; `assess/` holds the control catalogue and tool recognition |
| `testdata/cases/` | Example configs (fake data) with golden output |
| `testdata/assess/` | Fake repositories with expected Assess results |

## Tests

```bash
go test ./...
```

After an intended template change, refresh the golden files and review the diff:

```bash
go test ./engine -run TestGolden -update
```

To change the UI, edit `web/src`, then rebuild and commit `web/dist`:

```bash
cd web && npm ci && npm run build
```
