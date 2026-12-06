# Design: Assess

Status: **proposal, not built** (2026-12-06). Open questions for the owner are in section 12.

GP Studio's roadmap has four modules:

| Module | Purpose | Status |
|---|---|---|
| Generate | Generate standardized CI/CD pipelines | Built (`init`, `ui`, `upgrade`, `validate`) |
| **Assess** | Analyse existing pipelines and identify gaps | This document |
| Modernize | Improve existing pipelines with missing controls | After Assess; uses its findings |
| Migrate | Convert supported pipelines between CI/CD platforms | Later; reuses Assess's readers |

## 1. What Assess does

`gpstudio assess` reads a repository whose pipelines GP Studio did **not** generate (a client's existing GitHub Actions, GitLab CI, Azure Pipelines or Jenkins files) and reports, control by control, how far it is from the golden path: what is in place, what is missing, what is weakened, and what cannot be told from the files. Every gap names the GP Studio setting or module that closes it, so the report doubles as the input for Modernize and for a `gpstudio.yaml` that Generate can use.

It is read-only, offline and static:

- It reads files in the chosen folder only. It never runs the pipeline, the build, or any code from the repository, and it does not call the CI system, the cloud or the network.
- Nothing leaves the machine (same rule as the rest of the tool). Reports are written under `output/` (git-ignored) or a path the user gives.
- It never asks for or reads credentials. Controls that live in platform settings rather than files (branch protection, environment reviewers) are reported as *unknown*, with a manual check (see question 1 in section 12).
- It assesses the **application pipeline only** (build, test, package, deploy). It does not inspect or score cloud accounts, clusters, IAM, VPCs, registries or KMS. Where the pipeline *uses* infrastructure (an assumed role, a registry push) it checks how the pipeline uses it, for example OIDC versus stored keys, never the infrastructure itself.

### How it differs from `validate`

| | `validate` (built) | `assess` (new) |
|---|---|---|
| Input | A GP Studio project: `gpstudio.yaml` + `.gpstudio/lock` | Any repository; no GP Studio files needed |
| Question | Has this generated pipeline drifted from its own settings? | How far is this pipeline from the golden path? |
| Reference | The files GP Studio would generate now | The control catalogue (section 5) |
| Platforms | GitHub Actions | GitHub Actions first; GitLab, Azure DevOps, Jenkins via readers |

They share code: `validate`'s rules that apply to *any* workflow (actions pinned by SHA, top-level `permissions:`, no `pull_request_target`, in `engine/validate.go` `checkWorkflows`) move into the control catalogue, and `validate` runs those catalogue controls instead of its own copies. `validate`'s drift checks (missing, edited, out-of-date files; weakened gates against the generated file) stay in `validate`.

## 2. Inputs

```
gpstudio assess [--dir <repo>] [--platform auto|github-actions|gitlab-ci|azure-pipelines|jenkins]
                [--profile <name|file>] [--exceptions <file>]
                [--format text|json|sarif|html|md] [--out <file>]
                [--fail-under <score>] [--strict] [--no-snippets]
```

- `--dir`: the repository to assess (default: the current folder). Same path rules as elsewhere: `SafeJoin`, no following symlinks out of the folder.
- `--platform`: default `auto`, which runs every reader whose files are present (a repo can have both GitHub Actions and a Jenkinsfile; each is assessed and reported).
- `--profile`: which controls apply and at what weight. `standard` (default) is the golden path as GP Studio generates it. A client profile (a YAML file, like a local policy pack) can raise or lower weights, turn controls off, or require a specific tool. Profiles live outside the binary, so client rules never enter this repo.
- `--exceptions`: accepted gaps, each with a reason, owner and expiry (same shape as `.gpstudio/trivyignore.yaml`). An expired exception counts as a failure again.
- What it reads (per reader, see section 4): pipeline files and the local files they include (composite actions, reusable workflows, templates, shared scripts in the repo), plus a few supporting files: `Dockerfile*`, `.github/dependabot.yml` / `renovate.json`, Kubernetes manifests and Kustomize overlays, `CODEOWNERS`, the build file (`pom.xml`, `package.json`) to detect the language. It reuses `engine.Detect` for language and CI.

Scope of one run is one repository. Assessing many repositories (a client's portfolio) is a later option (question 4).

## 3. Architecture

```
engine/assess/
  reader.go        Reader interface and registry
  observed.go      the observed-pipeline model (CI-neutral)
  github/          GitHub Actions reader         (phase 1)
  gitlab/          GitLab CI reader              (phase 3)
  azure/           Azure Pipelines reader        (phase 3)
  jenkins/         Jenkinsfile reader            (phase 3, best effort)
  tools.go         tool recognition (data in templates/assess/tools.yaml)
  controls.go      control evaluation (data in templates/assess/controls.yaml)
  score.go         scoring and levels
  report.go        text, JSON, SARIF, Markdown, HTML
cli/assess.go      thin front end
server/            POST /api/assess (thin front end)
```

Same rules as the rest of GP Studio: one engine, thin front ends; catalogue and tool signatures are data files under `templates/`, versioned with the template set, so adding a control or a recognised tool needs no Go change in the common case.

Flow:

```
repo files ──Reader──▶ Observed model ──Recognise tools──▶ Observed + step roles
                                                              │
               controls.yaml + profile + exceptions ──────────┤
                                                              ▼
                                                    Findings ─▶ Score ─▶ Report
                                                              │
                                                              └▶ Suggested gpstudio.yaml (for Generate/Modernize)
```

### 3.1 Readers (pluggable per platform)

```go
// Reader turns one CI platform's files into the observed model.
type Reader interface {
    Platform() string                       // "github-actions", "gitlab-ci", ...
    Files(repo fs.FS) []string              // the entry files it owns; empty: not present
    Read(repo fs.FS, files []string) (*Observed, error)
}

func Register(r Reader) // each reader package registers itself; assess runs all with files present
```

Readers receive an `fs.FS` rooted at the repo (read-only by construction; no path escapes). A reader resolves what it can inside the repo (local includes, composite actions, local templates) and records what it cannot (remote includes, actions from other repositories, Jenkins shared libraries, Azure templates from another repo) as `Unresolved` references. Those make the controls that depend on them *unknown*, not *fail*.

Milestone C (another thread) adds GitLab, Azure DevOps and Jenkins **renderers** (model to file). Readers are the reverse direction and separate code, but share each platform's constants (job keywords, context variable names, the way secrets and environments are referenced). Section 10 has the dependency.

### 3.2 The observed model

The generation model (`engine/model.go`, `Pipeline`) describes a plan GP Studio controls completely. An existing pipeline is messier: arbitrary scripts, conditions, matrices, unknown actions. So Assess has its own model, kept close to the generation model's vocabulary so findings can name generation settings and Migrate can map one to the other.

```go
type Observed struct {
    Platform  string
    Files     []string
    Pipelines []ObservedPipeline     // a workflow, a .gitlab-ci.yml, a Jenkinsfile
    Supporting Supporting           // Dockerfiles, dependabot/renovate, k8s manifests, CODEOWNERS
    Unresolved []Ref                // includes/actions/libraries outside the repo
}

type ObservedPipeline struct {
    File        string
    Triggers    []Trigger           // push, pull_request (+ branches), pull_request_target, schedule, manual, merge request...
    Permissions *Permissions        // nil: not set (platform default applies)
    Jobs        []ObservedJob
}

type ObservedJob struct {
    ID, Name     string
    Pos          Pos                // file, line, column: for reports and for Modernize patches
    Needs        []string
    If           string             // raw condition, kept for "runs on PRs?" decisions
    Environment  string             // GitHub environment / GitLab environment / ADO deployment environment
    Permissions  *Permissions
    Image        string             // job container image, if any
    Steps        []ObservedStep
}

type ObservedStep struct {
    Pos       Pos
    Uses      string                // action / task / template reference with its pin
    Image     string                // docker run image, service image
    Run       string                // shell text, as written
    Env, With map[string]string
    ContinueOnError bool
    Roles     []Role                // filled by tool recognition: sast, sca, secrets, iac, image-scan, sbom, sign, verify, attest, push, deploy, cloud-login...
    Tool      string                // recognised tool, e.g. "trivy", "semgrep", "snyk"
    Gates     []GateHint            // e.g. exit-code set, severity threshold, soft-fail
}
```

YAML readers keep node positions (`goccy/go-yaml` exposes them through its AST), so each finding points at a file and line, and Modernize can patch in place.

### 3.3 Tool recognition

`templates/assess/tools.yaml` maps evidence to roles. Evidence kinds: action/task/orb reference (`aquasecurity/trivy-action`, `github/codeql-action/analyze`, GitLab `Security/SAST.gitlab-ci.yml` template, ADO task names), container image (`aquasec/trivy`, `semgrep/semgrep`), and a command pattern in shell text (`\btrivy (image|fs)\b`, `\bsnyk test\b`, `\bcosign sign\b`).

```yaml
tools:
  trivy:
    roles: [image-scan, sca, iac]          # role chosen by sub-command
    evidence:
      - action: aquasecurity/trivy-action
      - image: aquasec/trivy
      - command: '\btrivy\s+(image|fs|config|repo)\b'
    gate: { fails_with: ['--exit-code 1', 'exit-code: 1'], threshold: '--severity' }
  snyk:
    roles: [sca, image-scan]
    golden: false                          # recognised equivalent, not GP Studio's default
    evidence:
      - action: snyk/actions
      - command: '\bsnyk\s+(test|container test)\b'
```

GP Studio's own tools (Gitleaks, Semgrep, Trivy, Checkov, Syft, Cosign, crane) are listed first. Common equivalents (CodeQL, SonarQube, Snyk, Grype, TruffleHog, tfsec, KICS, Prisma/Twistlock, Mend, Black Duck, Notation) are recognised and satisfy a control as **equivalent** (question 3). An unrecognised script that *might* do the job (for example `./scripts/scan.sh`) does not pass a control; the control is *unknown* with a pointer to the script, unless the script is in the repo and its contents match a tool pattern.

## 4. Platforms

| Platform | Entry files | Resolves locally | Unresolved (→ unknown) | Phase |
|---|---|---|---|---|
| GitHub Actions | `.github/workflows/*.y{a,}ml` | local composite actions (`./...`), reusable workflows in the repo | actions and reusable workflows in other repos (their *pin* is still checked) | 1 |
| GitLab CI | `.gitlab-ci.yml` | `include: local`, `extends`, anchors, `!reference` | `include: project/remote/template`, CI/CD components | 3 |
| Azure Pipelines | `azure-pipelines.yml`, `*.azure-pipelines.yml`, `.azure-pipelines/` | templates in the repo | templates from other repos (`resources.repositories`), task groups, classic (UI) pipelines | 3 |
| Jenkins | `Jenkinsfile*` | declarative pipeline structure: stages, steps, `sh`/`bat`, `agent docker` | shared libraries (`@Library`), scripted pipeline logic | 3, best effort |

Jenkins is Groovy, not YAML. The reader parses the declarative skeleton (`pipeline { stages { stage { steps { ... } } } }`) with a small tolerant parser and treats `sh` bodies as shell text for tool recognition. Scripted pipelines and shared libraries mostly yield *unknown*; the report says so rather than guess. Platform-specific rules (for example GitLab `rules:` on merge requests from forks, Jenkins credentials binding) are catalogue controls with a `platforms:` filter.

## 5. Control catalogue

`templates/assess/controls.yaml`, one entry per control:

```yaml
- id: GP-SC-03
  title: Container image is signed
  category: supply-chain
  severity: high                  # critical | high | medium | low -> weight
  level: 2                        # golden path level (section 6)
  applies_if: builds_image        # condition on the observed model; else "n/a"
  check: role_present             # evaluator name + params
  params: { role: sign, on: default-branch }
  evidence: settings              # files | settings: settings-only controls are "unknown" offline
  golden: { setting: security.sign, value: true }   # what closes it in GP Studio
  fix: { kind: add-step, template: sign-image }     # for Modernize (section 8)
  refs: [SLSA, OpenSSF-Scorecard:Signed-Releases]
```

Evaluators are a small fixed set in Go (`role_present`, `role_gates`, `all_pinned`, `permissions_minimal`, `no_trigger`, `no_static_cloud_keys`, `pattern_absent`, `ordering`, ...); controls are data. Initial catalogue (about 35 controls), grouped by category:

**Pipeline integrity (least privilege, injection, pinning)**
- GP-PI-01 Top-level `permissions:` set, read-only by default (critical). *Existing validate rule.*
- GP-PI-02 Write scopes and `id-token: write` granted only to the jobs that need them (high).
- GP-PI-03 No `pull_request_target` / fork-MR jobs that check out untrusted code with secrets (critical). *Existing validate rule, extended to "checks out the PR head".*
- GP-PI-04 Third-party actions/tasks/includes pinned to a commit SHA (high). *Existing validate rule.*
- GP-PI-05 Tool and job images pinned by digest (high).
- GP-PI-06 No untrusted event data (`github.event.*.title/body/head_ref`, `CI_MERGE_REQUEST_TITLE`) expanded directly into `run:` text (critical).
- GP-PI-07 Checkout does not persist the token (`persist-credentials: false`) where later steps run third-party code (medium).
- GP-PI-08 Pull requests build and scan but never deploy or publish (high).

**Credentials**
- GP-CR-01 Cloud access by OIDC federation, no long-lived cloud keys in secrets (`AWS_ACCESS_KEY_ID`, `AZURE_CLIENT_SECRET`, service-account JSON) (critical).
- GP-CR-02 Cloud identity only in jobs on the default branch or a protected environment (high).
- GP-CR-03 Separate deploy identity per environment; CI's identity holds no later-environment access (high, partial: the pipeline shows *which* role each job assumes, not what the role may do).
- GP-CR-04 Secrets not echoed, not passed on the command line of a `docker run` without masking (medium).

**Code security**
- GP-CS-01 Secret scanning on full history (high).
- GP-CS-02 SAST (high).
- GP-CS-03 Dependency scanning (SCA) (high).
- GP-CS-04 IaC / manifest scanning when the repo has Terraform, Kubernetes manifests, Helm charts or Dockerfiles (medium).

**Quality gates**
- GP-QG-01 Each scanner present fails the build at the threshold (exit code set; no `continue-on-error`, `|| true`, `--soft-fail`, `allow_failure: true`) (critical). *Generalises validate's gate markers.*
- GP-QG-02 Threshold at or below the profile's `fail_on` (default HIGH, fixable only) (medium).
- GP-QG-03 Accepted findings in an exceptions file with reason and expiry, not inline ignores without expiry (low).
- GP-QG-04 Scans run before publish/deploy and publish depends on them (high).

**Container**
- GP-CT-01 Built image is scanned before it is pushed to a release location (high).
- GP-CT-02 Dockerfile base images pinned by digest (medium).
- GP-CT-03 Dockerfile runs as a non-root `USER` (medium).
- GP-CT-04 Base images and tools pulled through the client's mirror when the profile requires one (low; profile-driven).

**Supply chain**
- GP-SC-01 SBOM generated for the release artifact (high).
- GP-SC-02 SBOM attached as an attestation, not only uploaded as a build artifact (medium).
- GP-SC-03 Release artifact signed (high).
- GP-SC-04 Signature (and attestation) verified before each deploy (high).
- GP-SC-05 Build once, promote by digest: later environments deploy the same digest, no rebuild per environment (high).
- GP-SC-06 Deploys reference images by digest, not by mutable tag (high).

**Deploy**
- GP-DP-01 Environments deployed in order, each later one depending on the one before (medium).
- GP-DP-02 Later environments behind approval (high; `settings` evidence on GitHub and ADO: the file shows the environment name, approval rules live in settings; GitLab protected environments likewise).
- GP-DP-03 Smoke test / health check after each deploy (medium).
- GP-DP-04 Deploy jobs serialised per environment (concurrency / resource group) (low).
- GP-DP-05 For Kubernetes: GitOps or a deploy that holds no long-lived cluster credentials (high).

**Maintenance**
- GP-MT-01 Dependabot or Renovate covers actions/CI includes, base images and the language's dependencies (medium).
- GP-MT-02 `CODEOWNERS` covers pipeline files (low).

Every control the generated GitHub Actions pipeline meets today is in the catalogue, and the catalogue holds nothing the golden path cannot generate, so a gap always has a GP Studio answer. Controls with `refs` show the matching SLSA requirement or OpenSSF Scorecard check as a reference only; the report does not claim SLSA or Scorecard compliance (question 2).

## 6. Results and scoring

Each control gets one result:

| Result | Meaning | Counts in score |
|---|---|---|
| `pass` | Met with GP Studio's tool or setting | full weight |
| `equivalent` | Met with a recognised other tool (e.g. CodeQL for SAST) | full weight |
| `partial` | Present but weakened or incomplete (scan runs but never fails; signed but not verified) | half weight |
| `fail` | Missing | zero |
| `unknown` | Cannot be told from files (settings-only, unresolved include, opaque script) | excluded; reported as coverage |
| `n/a` | Does not apply (no container image, no deploy) | excluded |
| `accepted` | Failed or partial, but in the exceptions file and not expired | excluded; listed |

Weights: critical 10, high 5, medium 2, low 1 (overridable in a profile).

- **Score** (0–100) = Σ weight × credit / Σ weight over controls that are pass/equivalent/partial/fail. Shown overall and per category.
- **Coverage** = share of applicable controls that are not `unknown`. A score of 90 at 40% coverage is shown as such, so a pipeline hidden behind shared libraries cannot look good by being opaque.
- **Golden path level** (easier to communicate than a number, and stable as the catalogue grows):
  - Level 1 *Baseline*: every level-1 control passes (permissions, pinning, no static cloud keys, no injection, secrets scan, SAST, SCA, gates enforce).
  - Level 2 *Hardened*: plus image scan before push, SBOM, signing, PRs never deploy, OIDC per environment.
  - Level 3 *Golden path*: plus verify before deploy, build once/promote by digest, ordered environments with approvals, smoke tests, Dependabot/Renovate.
  - A level is reached only when all its controls are pass/equivalent/accepted; `unknown` blocks the level and is listed as "confirm manually to reach Level N".

Exit status: 0 by default; 1 with `--fail-under <score>` when below it, or with `--strict` when any critical control fails; 2 on errors. This lets a client run `assess` in their own CI as a ratchet.

A built-in consistency test anchors the scoring: **every golden case GP Studio generates must assess at Level 3 with score 100 and no `fail`** (settings-only controls aside). Generate and Assess then cannot drift apart: a new generated control without a catalogue entry, or a catalogue rule the generator does not meet, breaks the build.

## 7. Report formats

All formats come from one `Report` struct in the engine; front ends only render it.

**CLI (text, default).** Header (repo, platforms, files read, unresolved refs), level, score and coverage, a per-category table, then the gaps ordered by severity with file:line, a one-line why, and the GP Studio fix (`setting security.sign: true` or `module deploy: ecs`). `unknown` items follow as a "confirm manually" checklist.

```
GP Studio assess  repo: orders-api  platform: GitHub Actions (3 workflows)
Level 1 Baseline (Level 2 blocked by 3 gaps)   Score 62/100   Coverage 88%

Category            Score  Pass  Partial  Fail  Unknown
Pipeline integrity    80     5        1     1        0
Credentials           40     1        0     2        1
...
FAIL  critical GP-CR-01  .github/workflows/deploy.yml:41  AWS_SECRET_ACCESS_KEY from secrets
      fix: OIDC role per environment (deploy.environments, cloud: aws)
PARTIAL high  GP-QG-01   .github/workflows/ci.yml:58  trivy runs without --exit-code 1
...
```

**JSON (`--format json`).** Stable, versioned (`"schema": "gpstudio.assess/v1"`): repo, tool and catalogue versions, platforms, unresolved refs, score, coverage, level, per-category scores, findings (control id, result, severity, file, line, job, step, evidence, message, golden setting, fix hint), and the suggested settings (section 8). This is the contract Modernize and the UI consume, and what a client's tooling can ingest. A JSON Schema for it ships in `templates/assess/report.schema.json`.

**SARIF 2.1.0 (`--format sarif`).** Fail and partial findings as results with locations, so a client can upload them to GitHub code scanning or Azure DevOps and see gaps inline on the pipeline files. Optional; cheap once JSON exists.

**Markdown (`--format md`).** For a PR description, a ticket or an engagement report appendix. Mermaid pie/bar is avoided; plain tables render everywhere.

**HTML (`--format html`).** A self-contained page (inline CSS, no scripts from the internet) for workshops and RFP material: level, score, category bars, gaps with fixes, the confirm-manually checklist. This is the first concrete `gpstudio report` from SPEC section 5; the same renderer later covers scan findings.

**UI.** An *Assess* entry on the start page beside *New project*. It assesses the folder the UI was started with (`gpstudio ui --dir <repo>`), because the browser may not choose arbitrary paths (SPEC section 6). API: `POST /api/assess` → the JSON report; the UI renders level, score, categories and a gap list where each gap links to the settings page that closes it, and a button **Start golden path project from this** that opens New project with the suggested settings filled in. Same token, Host/Origin checks and read-only behaviour as the existing API; the endpoint writes nothing. The browser edition (WebAssembly) can assess a folder the user picks with the File System Access API, read-only, if wanted later.

Privacy note shown on every report: it contains file paths and short snippets of the client's pipeline. `--no-snippets` drops snippets; reports default to the git-ignored `output/` folder.

## 8. How findings feed Modernize (and Generate)

Assess produces two things Modernize needs:

1. **Findings with locations and fix hints.** Each `fix` is one of:
   - `pin` – replace a tag with its SHA or digest (Modernize resolves the SHA; Assess only records the reference).
   - `set` – set or change a key (`permissions`, `persist-credentials: false`, remove `continue-on-error`, add `--exit-code 1`).
   - `add-step` – insert a step from a GP Studio step template (secrets scan, SBOM, sign, verify) at a position relative to existing steps (after build, before push).
   - `replace-credential` – swap static keys for an OIDC login step; also emits the `aws-permissions.md` section the owning IaC team needs (never the IaC itself).
   - `adopt-module` – the gap is structural (no promotion, no CD, no environments); the fix is to generate that part with GP Studio.
   - `manual` – no safe automatic fix; text only.
   Modernize turns `pin`, `set` and `add-step` into a reviewable patch on the original file (positions from section 3.2), shown as a diff and never written without confirmation, the same review-before-write rule as Generate.

2. **Suggested settings.** From `Detect` plus the observed model (language, registry and its host, deploy target, environments in order, whether the image is signed, scanners in use, threshold), Assess writes a `gpstudio.yaml` proposal into the report. Two Modernize paths follow from it: *patch in place* (small gaps, keep the team's pipeline) or *adopt the golden path* (generate alongside with these settings and show a side-by-side of old and new jobs). The report recommends one based on the number of `adopt-module` fixes.

Migrate later reuses the readers and the observed model: read platform A, map the observed model to settings (as above) for the parts GP Studio models, generate platform B, and list everything it could not map (custom scripts, plugins, unresolved includes) as manual work. Assess's coverage figure is the honest estimate of how much of a migration is automatic.

## 9. Testing

- **Fixture repos** under `testdata/assess/<case>/repo/` with `expected.json` golden reports: a bare minimum pipeline (mostly fail), a typical good-not-golden pipeline (CodeQL + Snyk + static AWS keys), weakened gates (`|| true`, `continue-on-error`, `--soft-fail`), `pull_request_target` with PR-head checkout, script injection, composite and reusable workflows, unresolved remote actions, a Jenkins declarative pipeline, a GitLab file with includes. All fake names and placeholders (SPEC section 9).
- **Generated pipelines assess clean** (section 6): every golden case under `engine/testdata` is assessed and must reach Level 3 with no `fail`.
- **Catalogue tests**: unique ids, known evaluators and roles, every control has `golden` and `fix`, every tool in `templates/tools.yaml` is recognised by `templates/assess/tools.yaml`, unknown YAML fields rejected (as for the catalog).
- **Reader tests** per platform, including positions (line numbers) for findings.
- **Security tests**: symlinks out of the folder are not followed; large or binary files are skipped; `/api/assess` needs the token and writes nothing.
- `validate` tests keep passing after its generic workflow rules move into the catalogue.

## 10. Build plan

| Phase | Delivers | Depends on |
|---|---|---|
| 1 | Observed model, GitHub Actions reader, tool recognition, catalogue (all controls with GitHub evaluators), scoring and levels, `assess` CLI with text and JSON, fixtures, the generated-assess-clean test; `validate` uses the catalogue for its generic rules | nothing new |
| 2 | HTML and Markdown reports (first `gpstudio report`), SARIF, UI Assess screen and `/api/assess`, suggested settings and "Start golden path project from this" | phase 1 |
| 3 | GitLab CI and Azure Pipelines readers, then Jenkins (best effort); platform-specific controls | phase 1; shares platform constants with milestone C's renderers, so start each reader after that platform's renderer lands |
| 4 | Modernize: patch generation for `pin`, `set`, `add-step`, with diff and confirmation | phase 1 locations and fix hints |

Phase 1 is roughly the size of the `validate`/`upgrade` change; phases 2 and 3 can overlap milestone C.

## 11. Non-goals

- No scanning of the client's code for vulnerabilities (that is what the generated pipeline does), no running of their pipelines, no API calls to their CI or cloud (unless question 1 is answered otherwise).
- No assessment of infrastructure: cloud accounts, IAM policies, clusters, registries, KMS. Only how the pipeline uses them.
- No compliance certification. SLSA/Scorecard/regulatory references are pointers, not attestations.
- No automatic changes. Assess writes only its report.

## 12. Open questions for the owner

1. **Platform settings.** Approvals, branch protection and environment rules live in GitHub/GitLab/ADO settings, not files. Recommended: stay offline and report them as *unknown* with a manual checklist. Alternative: an opt-in `--online` that reads them with the user's existing `gh`/`glab`/`az` login (no credentials stored or asked for by GP Studio). This touches the "nothing leaves the machine" rule, so it is the owner's call.
2. **Scoring.** Recommended: weighted score + coverage + three golden path levels as above. Should levels also be mapped to SLSA build levels or an internal Deloitte maturity model for RFP use?
3. **Equivalent tools.** Recommended: CodeQL, SonarQube, Snyk, Grype, TruffleHog and similar count as `equivalent` (full credit), since clients often have licensed tools. Alternative: half credit, to push toward the standard toolset.
4. **Portfolio mode.** Assess many repositories at once (a folder of clones) with one summary for an engagement? Recommended later, after phase 2.
5. **Command name.** Recommended: a new `assess` command, keeping `validate` for GP Studio projects. Alternative: `validate --dir` on a non-GP-Studio repo switches to assessment automatically.
6. **Client profiles.** Profiles are YAML files kept outside this repo (like local policy packs). Is that the right home for client-specific weights and required tools?
