# Design: Assess

Status: **phase 3 built** (2026-12-06): readers for all four CI systems (section 4). Phase 1: GitHub Actions reader, the full control catalogue, scoring and levels, `gpstudio assess` with text and JSON. Phase 2: Markdown, HTML and SARIF reports, an adopt/patch recommendation, suggested `gpstudio.yaml` settings, `validate` running the catalogue checks, and the local UI API (section 3.4). The owner's decisions are in section 12; section 13 lists where the build differs from the first draft of this design.

GP Studio's roadmap has four modules:

| Module | Purpose | Status |
|---|---|---|
| Generate | Generate standardized CI/CD pipelines | Built (`init`, `ui`, `upgrade`, `validate`) |
| **Assess** | Analyse existing pipelines and identify gaps | Phases 1-3 built (`assess`); this document |
| Modernize | Improve existing pipelines with missing controls | After Assess; uses its findings |
| Migrate | Convert supported pipelines between CI/CD platforms | Later; reuses Assess's readers |

## 1. What Assess does

`gpstudio assess` reads a repository whose pipelines GP Studio did **not** generate (a client's existing GitHub Actions, GitLab CI, Azure Pipelines or Jenkins files) and reports, control by control, how far it is from the golden path: what is in place, what is missing, what is weakened, and what cannot be told from the files. Every gap names the GP Studio setting or module that closes it, so the report doubles as the input for Modernize and for a `gpstudio.yaml` that Generate can use.

It is read-only, offline and static:

- It reads files in the chosen folder only. It never runs the pipeline, the build, or any code from the repository, and it does not call the CI system, the cloud or the network.
- Nothing leaves the machine (same rule as the rest of the tool). Reports are written under `output/` (git-ignored) or a path the user gives.
- It never asks for or reads credentials. Controls that live in platform settings rather than files (branch protection, environment reviewers) are reported as *unknown*, with a manual check (decision 1 in section 12).
- It assesses the **application pipeline only** (build, test, package, deploy). It does not inspect or score cloud accounts, clusters, IAM, VPCs, registries or KMS. Where the pipeline *uses* infrastructure (an assumed role, a registry push) it checks how the pipeline uses it, for example OIDC versus stored keys, never the infrastructure itself.

### How it differs from `validate`

| | `validate` (built) | `assess` (new) |
|---|---|---|
| Input | A GP Studio project: `gpstudio.yaml` + `.gpstudio/lock` | Any repository; no GP Studio files needed |
| Question | Has this generated pipeline drifted from its own settings? | How far is this pipeline from the golden path? |
| Reference | The files GP Studio would generate now | The control catalogue (section 5) |
| Platforms | GitHub Actions | GitHub Actions first; GitLab, Azure DevOps, Jenkins via readers |

They share code: `validate`'s rules that apply to *any* workflow (actions pinned by SHA, top-level `permissions:`, no `pull_request_target`, in `engine/validate.go` `checkWorkflows`) are also catalogue controls (GP-PI-01, GP-PI-03, GP-PI-04); in phase 2 `validate` runs those catalogue checks instead of its own copies. `validate`'s drift checks (missing, edited, out-of-date files; weakened gates against the generated file) stay in `validate`.

## 2. Inputs

```
gpstudio assess [--dir <repo>] [--platform auto|github-actions]
                [--profile <file>] [--exceptions <file>]
                [--format text|json] [--out <file>] [--all]
                [--fail-under <score>] [--strict] [--no-snippets]
```

Built in phase 1 as shown. Later phases add the platforms `gitlab-ci`, `azure-pipelines` and `jenkins` and the formats `sarif`, `html` and `md`.

- `--dir`: the repository to assess (default: the current folder). Files are read through `assess.Repository`, which refuses any path that passes through a symbolic link, files over 2 MiB, and anything outside the folder; the walk skips `.git`, dependency and build folders and stops at 20,000 files.
- `--platform`: default `auto`, which runs every reader whose files are present (a repo can have both GitHub Actions and a Jenkinsfile; each is assessed and reported).
- `--profile`: which controls apply and at what weight. `standard` (default) is the golden path as GP Studio generates it. A client profile is a YAML file kept outside this repository (decision 6), so client rules never enter it:

  ```yaml
  name: client-x
  fail_on: high                 # threshold for GP-QG-02
  controls:
    GP-CS-01: { disabled: true, reason: secret scanning runs centrally }
    GP-MT-01: { severity: low }
  ```
  Requiring a specific tool is not in phase 1.
- `--exceptions`: accepted gaps. An expired exception counts as a failure again (the report says it expired):

  ```yaml
  exceptions:
    - { control: GP-MT-01, reason: Renovate runs from the platform repo, owner: platform-team, expires: "2027-03-31" }
  ```
- What it reads (per reader, see section 4): pipeline files and the local files they include (composite actions, reusable workflows, templates, and the repository scripts a `run:` calls, such as `sh scripts/deploy.sh`), plus a few supporting files: `Dockerfile*`, `.github/dependabot.yml` / `renovate.json`, Kubernetes manifests, Kustomize and Helm files, Terraform, scanner exception files (`.trivyignore*`, `.gitleaksignore`, ...), and build files (`pom.xml`, `package.json`, `go.mod`, ...) to know which Dependabot ecosystems apply.

Scope of one run is one repository. Assessing many repositories (a client's portfolio) comes later, after phase 2 (decision 4).

## 3. Architecture

```
engine/assess/
  reader.go        Reader interface, registry, read-only Repository
  observed.go      the observed-pipeline model (CI-neutral)
  yamltree.go      YAML to a tree with line numbers (for every YAML-based reader)
  github/          GitHub Actions reader                     (phase 1, built)
  gitlab/          GitLab CI reader                          (phase 3)
  azure/           Azure Pipelines reader                    (phase 3)
  jenkins/         Jenkinsfile reader                        (phase 3, best effort)
  readers/         imports every reader package; front ends import this
  tools.go         tool recognition, shell lines, scripts, docker run images (data: templates/assess/tools.yaml)
  catalogue.go     loads and checks templates/assess/controls.yaml
  checks.go        one check per control, keyed by id
  assess.go        Assess(): readers, repository facts, profile, exceptions, scoring, Report
  text.go          terminal report (JSON is the Report struct itself)
cli/assess.go      thin front end
engine/suggest.go  SuggestSettings(): gpstudio.yaml settings from Detect plus the report
formats.go         Markdown, HTML (self-contained, no scripts) and SARIF 2.1.0
server/assess.go   /api/assess, /api/assess/repos, /api/catalogue (phase 2, built)
```

Same rules as the rest of GP Studio: one engine, thin front ends. Tool recognition is data (`templates/assess/tools.yaml`), so recognising a new scanner needs no Go change. Everything a reader of the report sees about a control (title, why, severity, level, golden-path setting, fix hint) is data in `templates/assess/controls.yaml`; each control's check is a Go function keyed by its id, because the checks walk job graphs, triggers and conditions in ways a small rule language would make harder to read and test. Loading fails if a control has no check or a check has no control.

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
    Platform() string                            // "github-actions", "gitlab-ci", ...
    Title() string                               // "GitHub Actions"
    Files(repo *Repository) []string             // the entry files it owns; empty: not present
    Read(repo *Repository, files []string, o *Observed) error // adds its pipelines to o
}

func Register(r Reader) // each reader package registers itself in init(); readers/ imports them all
```

Readers receive a `*Repository` (read-only, no links followed, no path escapes) and add to a shared `Observed`, so a repository with two platforms gives one report. Readers only parse: shell analysis (logical lines, called scripts, `docker run` images) and tool recognition are platform-neutral and run afterwards on every step, so a new reader gets them for free. A reader resolves what it can inside the repo (local includes, composite actions, local templates) and records what it cannot (remote includes, actions from other repositories, Jenkins shared libraries, Azure templates from another repo) as `Unresolved` references. Those make the controls that depend on them *unknown*, not *fail*.

Milestone C (another thread) adds GitLab, Azure DevOps and Jenkins **renderers** (model to file). Readers are the reverse direction and separate code, but share each platform's constants (job keywords, context variable names, the way secrets and environments are referenced). Section 10 has the dependency.

Writing a reader for a new platform: a package under `engine/assess/<platform>/` that registers itself, a blank import in `engine/assess/readers`, and fixtures under `testdata/assess/`. What it must fill: pipelines with triggers (map the platform's merge-request event to `pull_request` semantics through `prEvents` in `checks.go`), permissions where the platform has them, jobs with needs, conditions, environment and concurrency, and steps with `Uses` (task, template or include reference), `Run`, `With`, `Env` and positions. What it cannot see goes into `Unresolved` or `Opaque`. Controls whose wording is GitHub-specific (GP-PI-03, GP-PI-07) return n/a when nothing matches, so they stay correct on other platforms until a platform-specific variant is added.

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

As built (an excerpt):

```yaml
tools:
  - id: trivy
    title: Trivy
    golden: true                               # GP Studio's own choice
    gate:
      mode: flag                               # fails only with --exit-code 1
      fail: ['--exit-code[= ]+[1-9]', 'exit-code: *[''"]?[1-9]']
      threshold: '(?:--severity[= ]+|severity: *[''"]?)([A-Za-z,]+)'
    match:
      - binary: trivy                          # as typed, or as an image .../trivy:tag@digest
        sub: { image: [image-scan], fs: [sca], config: [iac] }
        flags: { '--format[= ]+(spdx|cyclonedx)': [sbom] }
      - action: aquasecurity/trivy-action
        with_roles: { scan-type: { image: [image-scan], fs: [sca], config: [iac], '': [image-scan] } }
  - id: snyk
    title: Snyk                                # recognised equivalent
    gate: { mode: default, threshold: '--severity-threshold[= ]+(\w+)' }
    match:
      - pattern: '\bsnyk\s+test\b'
        roles: [sca]
```

Gate modes: `default` (fails on findings unless a `soft` pattern such as `--soft-fail` matches), `flag` (fails only when a `fail` pattern matches), `settings` (decided in the tool's server or code-scanning settings, e.g. CodeQL, SonarQube without `qualitygate.wait`). `continue-on-error: true` and a trailing `|| true` make any gate "no". A `known_actions` list names actions that need no recognising (checkout, setup, cloud logins); any other unrecognised action is reported as **opaque**.

GP Studio's own tools (Gitleaks, Semgrep, Trivy, Checkov, Syft, Cosign, crane) are listed first. Common equivalents (CodeQL, SonarQube, Snyk, Grype, TruffleHog, tfsec, KICS, Prisma/Twistlock, Mend, Black Duck, Notation) are recognised and satisfy a control as **equivalent**, with full credit (decision 3). Phase 1 recognises about 45 tools. An unrecognised script that *might* do the job (for example `./scripts/scan.sh`) does not pass a control; the control is *unknown* with a pointer to the script, unless the script is in the repo and its contents match a tool pattern.

### 3.4 Local UI API (phase 2, built)

All routes need the UI's one-time token and write nothing.

- `GET /api/assess/repos`: what the UI may assess, as `{id, name, path}`. Ids: `repo:N` for each folder given with `gpstudio ui --assess <folder>` (repeatable), then `dir` (single-folder mode) or `project:<name>` per saved project. The browser sends an id, never a path; anything else is refused.
- `POST /api/assess {repo, format}`: with no format or `json`, the `gpstudio.assess/v1` report with `suggested_settings` and `repo` set to the folder's base name (no absolute path). With `md`, `html`, `sarif` or `text`, `{format, filename, content}` for download.
- `GET /api/catalogue`: the control catalogue, for a Settings or Supported screen.

- `POST /api/assess` also takes `profile` and `exceptions`: the YAML text of a client profile and an exceptions file (the same formats as `--profile` and `--exceptions`). Bad YAML is a 400. The UI keeps these files; the server stores nothing.
- `POST /api/modernize {repo, controls}` (phase 4): the change set Modernize proposes for that folder (section 8.1), plus `writable` (whether the UI may apply it) and `score` (before the fixes). Writes nothing.
- `POST /api/modernize/apply {repo, controls, id, approved}`: writes the change set. Refused unless `approved` is true (400), the folder is writable (403: folders given with `--assess` or `--add` are read-only; the CLI can change them), and `id` matches a fresh preview (409: a file changed since). Writable folders are `dir`, `project:<name>` and `ws:<name>`, all inside the UI's output folder.

## 4. Platforms

All four readers are built (GitHub Actions in phase 1, the other three in phase 3). Every generated golden case of every CI system assesses at Level 3 except for gaps its own settings create, and except GP-MT-01 on GitLab, Azure DevOps and Jenkins: GP Studio writes Dependabot for GitHub only and no Renovate configuration yet (a Generate gap, listed in the clean test).

| Platform | Entry files | Resolves locally | Unresolved (→ unknown) |
|---|---|---|---|
| GitHub Actions | `.github/workflows/*.y{a,}ml` | local composite actions (`./...`), reusable workflows in the repo | actions and reusable workflows in other repos (their *pin* is still checked) |
| GitLab CI (`engine/assess/gitlab`) | `.gitlab-ci.yml` | `include: local` (globs, `spec:` headers), `extends`, `default:`, anchors, `!reference`, child pipelines from local files; GitLab's security templates and CI/CD components are recognised as tools | `include: project/remote`, other templates and components, downstream projects |
| Azure Pipelines (`engine/assess/azure`) | `azure-pipelines.y{a,}ml` at the root and YAML in `.azure-pipelines/`, `.azuredevops/`, `.pipelines/`, `pipelines/` and similar folders whose top level is a pipeline; a file another one includes as a template is not a pipeline | local templates (stages, jobs, steps, `extends`), `${{ if }}`/`${{ each }}` blocks, deployment strategies, inline scripts and script files in task inputs | templates from other repositories, task groups, classic (UI) pipelines |
| Jenkins (`engine/assess/jenkins`) | `Jenkinsfile`, `Jenkinsfile.*`, `*.Jenkinsfile`, `.jenkins/*.groovy` | declarative structure (nested and parallel stages, `when`, `agent docker`, `environment`, `input`, `options`), `sh`/`bat`/`powershell` bodies, wrappers such as `withCredentials`; stages of scripted pipelines | shared libraries (`@Library`, `library`) and steps from plugins or libraries that are not recognised (opaque) |

How each platform maps onto the shared model:

- **Pull requests.** GitLab: `workflow:rules` give the pipeline's sources; a job is kept off merge requests by its `rules:` (`$CI_COMMIT_BRANCH == ...`, `$CI_COMMIT_TAG`, protected refs, web or schedule sources) or `only:`. Azure: `trigger`/`pr` and stage, job and step `condition`s (`Build.SourceBranch`, `Build.Reason`). Jenkins: a multibranch job builds pull requests; `when { branch / buildingTag / expression on BRANCH_NAME }` keeps a stage off them. On GitLab and Azure, pushes to any branch count as unreviewed code too, so a source condition such as `$CI_PIPELINE_SOURCE == "push"` only counts when pushes are limited to protected branches.
- **Job order.** GitLab: `needs`, else every job of the earlier stages. Azure: `dependsOn` (stages default to the previous one). Jenkins: stages run in order; parallel branches share what ran before.
- **Environments and approvals.** GitLab `environment:` (not `action: stop`), Azure deployment jobs' `environment`, Jenkins stages named "Deploy to X". GitLab and Azure approvals are settings (confirm by hand); a Jenkins `input` with a `submitter` is an approval in the file, and its absence before a later environment fails GP-DP-02.
- **Tokens and identities.** GitHub's `permissions:` has no file equivalent elsewhere: GP-PI-01 is a setting to confirm on GitLab (job token permissions) and Azure (job authorization scope), and n/a on Jenkins. GitLab `id_tokens` count as an OIDC scope for GP-PI-02. Azure service connections are logins whose kind (federation or stored keys) is a setting. Stored keys are recognised as CI variables (`$AWS_SECRET_ACCESS_KEY`, `$(...)`) unless the job sets them itself from a federated login, `aws configure set aws_secret_access_key`, and Jenkins AWS and Azure credential bindings.
- **Pins.** GitLab `include: project` and components must name a commit SHA, a remote include an `integrity:` hash, a Jenkins library `@<sha>`. Azure repository resources take a branch or tag, not a commit, so a `refs/tags/` ref counts as pinned there.
- **Concurrency.** GitLab `resource_group`, Jenkins `disableConcurrentBuilds()` or `lock`; on Azure an exclusive lock check on the environment is a setting.
- **Injection.** Azure macros (`$(Build.SourceBranchName)`) and Jenkins Groovy interpolation (`"${env.BRANCH_NAME}"`) pasted into scripts fail GP-PI-06; GitLab passes such values as environment variables.

## 5. Control catalogue

`templates/assess/controls.yaml`, one entry per control (as built):

```yaml
- id: GP-SC-03
  title: "Release artifact signed"
  category: supply-chain
  severity: high                  # critical 10 | high 5 | medium 2 | low 1
  level: 2                        # golden path level (section 6)
  evidence: files                 # or settings: lives in the CI settings, "confirm by hand" offline
  why: "A signature proves the image came from this pipeline and was not swapped in the registry."
  golden: "Cosign with a KMS key (security.sign)"    # what closes it in GP Studio
  fix: { kind: add-step, text: "Sign the released image by digest (Cosign, KMS key)." }   # for Modernize (section 8)
  refs: [SLSA, OpenSSF-Scorecard:Signed-Releases]
```

The check itself is `checks["GP-SC-03"]` in `engine/assess/checks.go`; applicability (n/a when nothing is published) is part of the check. The catalogue as built has 35 controls:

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

Every control the generated GitHub Actions pipeline meets today is in the catalogue, and the catalogue holds nothing the golden path cannot generate, so a gap always has a GP Studio answer. For that reason two draft controls were left out: mirror use (GP-CT-04, belongs in a client profile once profiles can require settings) and `CODEOWNERS` for pipeline files (GP-MT-02, until Generate writes one). Controls with `refs` show the matching SLSA requirement or OpenSSF Scorecard check as a pointer only; the report does not claim SLSA or Scorecard compliance (decision 2).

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
  - A level is reached only when all its controls (and all lower levels') are pass, equivalent, accepted or n/a. An `unknown` caused by the files (an opaque action, an unresolved reusable workflow, a script that cannot be read) blocks the level. An `unknown` that lives in the CI system's settings (required reviewers, code-scanning merge rules) does not block it: it is listed under "Confirm by hand to hold this level", because offline no pipeline could ever pass it (decision 1).

Exit status: 0 by default; 1 with `--fail-under <score>` when below it, or with `--strict` when any critical control fails. Errors also exit with 1, as the other commands do. This lets a client run `assess` in their own CI as a ratchet.

A built-in consistency test anchors the scoring: **every golden case GP Studio generates must assess at Level 3 with score 100 and 100% coverage** (settings-only controls aside), except for gaps that case's own settings create, which the test lists (for example `security.mode: warn` fails GP-QG-01, `sign: false` fails GP-SC-03, a mirror leaves Dependabot without the docker ecosystem). This held for all 12 golden cases when phase 1 was built. Generate and Assess then cannot drift apart: a new generated control without a catalogue entry, or a catalogue rule the generator does not meet, breaks the build.

## 7. Report formats

All formats come from one `Report` struct in the engine; front ends only render it.

**CLI (text, default).** Header (repo, platforms, profile), level, score and coverage, settings to confirm by hand, a per-category table, then the gaps ordered by result and severity with file:line evidence and the golden-path setting that closes each. `--all` lists passing and n/a controls too. References the tool could not look into are listed at the end. Real output on the `typical-team` fixture:

```
GP Studio assess  testdata/assess/typical-team/repo
Platforms: GitHub Actions (1 pipeline)   Profile: standard

Level 0 Below baseline (Level 1 blocked by 5 controls)   Score 41/100   Coverage 96%

  Category             Score  Pass  Partial  Fail  Unknown
  Pipeline integrity      53     3        0     4        0
  Credentials             12     1        0     2        0
  Code security           59     2        0     2        0
  Quality gates           63     1        1     1        0
  Container               56     1        0     2        0
  Supply chain             0     0        0     3        1
  Deploy                   0     0        0     2        0
  Maintenance              0     0        0     1        0

FAIL       critical GP-CR-01  Cloud access by OIDC, no long-lived cloud keys
           long-lived cloud keys stored as CI secrets
           .github/workflows/build.yml:30  aws-actions/configure-aws-credentials: aws-secret-access-key
           .github/workflows/build.yml:43  aws-actions/configure-aws-credentials: aws-secret-access-key
           golden path: OIDC role per job, trust policy in .gpstudio/aws-permissions.md

FAIL       critical GP-PI-01  Token permissions are set and read-only by default
           1 of 1 pipelines leave the token at the repository default or write-all
           .github/workflows/build.yml:1  no top-level permissions
...
```

**JSON (`--format json`).** Stable, versioned (`"schema": "gpstudio.assess/v1"`): repo, platforms, profile, files read, unresolved and opaque references, score, coverage, level, what blocks the next level, settings to confirm, per-category scores, and findings (control id, title, category, severity and effective severity, level, why, golden setting, fix hint, result, message, evidence with file and line, exception). This is the contract Modernize and the UI consume, and what a client's tooling can ingest. Phase 2 adds the suggested settings (section 8) and a JSON Schema in `templates/assess/report.schema.json`.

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

### 8.1 Modernize as built (phase 4, 2026-12-06)

`gpstudio modernize --dir <repo>` previews; `--apply` writes after a confirmation (`--yes` skips it); `--control GP-PI-04` (repeatable) limits the fixes; `--format json` prints the change set (`gpstudio.modernize/v1`: files with their SHA-256 before the edit, a unified diff and the fixes in it, skipped findings with their fix hint, notes, and an id that hashes all of it). `engine.(*Catalog).Modernize` builds it; `engine.ApplyChangeSet` checks every file's hash before writing, so a file edited after the preview is never overwritten.

- **Offline.** Pins come from GP Studio's own pinned versions in `templates/tools.yaml` (actions, images, base images); nothing is fetched. An action GP Studio does not pin is a note with the command to resolve it. An action is only pinned within the same major version.
- **Fixes (GitHub Actions workflows and Dockerfiles):** `permissions: contents: read` at the top, plus `id-token: write` on jobs that log in with OIDC (GP-PI-01); actions pinned by SHA (PI-04); images and base images pinned by digest at the same tag (PI-05, CT-02); `persist-credentials: false` (PI-07) and `fetch-depth: 0` for the secret scan (CS-01); weakened gates restored (QG-01: `continue-on-error`, `|| true`, `--exit-code 0`, Trivy `exit-code: 0`); steps that push or use secrets kept off pull requests with a step-level `if:` (PI-08, CR-02); `concurrency` on deploy jobs (DP-04); a `gpstudio-code-scan` job for missing secrets, SAST, dependency and IaC scans (CS-01 to CS-04), added to the `needs` of jobs that publish (QG-04); untrusted `${{ }}` expressions in `run:` moved to the step's `env:` (PI-06).
- **GitLab CI:** jobs that publish or deploy get `rules: - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH` when they have no rules, `only` or `except` of their own or inherited through `extends` in the same file (a rule without `when` keeps the job's own `when`; PI-08, CR-02); `resource_group: deploy-<env>` on deploy jobs (DP-04); `--exit-code 0`, `|| true` and the job's `allow_failure: true` removed from scanners (QG-01); missing scans as jobs in the `.pre` stage, each in its tool's pinned image with `entrypoint: [""]` (secret scan with `GIT_DEPTH: "0"`), so every later stage waits for them, and publish jobs that use `needs:` list them (CS-01 to CS-03, QG-04).
- **Azure Pipelines:** deploy jobs get `condition: and(succeeded(), eq(variables['Build.SourceBranch'], 'refs/heads/<default>'))` (on the job, so the environment's checks never start for a pull request); push steps in build jobs get it on the step, so the build still runs (PI-08, CR-02; an existing condition is wrapped in `and(...)`, one with `or(` or `${{` is left with a note); `persistCredentials: true` removed (PI-07); `failOnIssues: false` and `continueOnError` removed from scanners (QG-01); `$(Build.SourceBranchName)` and similar macros in bash scripts become `$BUILD_SOURCEBRANCHNAME` (PowerShell `$env:...`), read by the shell instead of pasted in; `script:` steps on a Windows pool are left with a note (PI-06).
- **Jenkins (declarative):** stages that publish or deploy get `when { branch '<default>' }`, or the branch added to their `when` block (PI-08, CR-02); `options { disableConcurrentBuilds() }` (DP-04); `${env.X}` in a double-quoted Groovy string becomes `\${X}`, read by the shell (PI-06); `--failOnCVSS 7` added to `dependencyCheck` and `failOnIssues: false` turned on (QG-01).
- **Stored cloud keys to OIDC (CR-01, 2026-12-06):** GitHub `configure-aws-credentials` steps lose `aws-access-key-id`/`aws-secret-access-key` and take `role-to-assume: ${{ vars.GPSTUDIO_AWS_ROLE_ARN }}`; key secrets in a job's `env:` become a pinned login step; the job gets `id-token: write`. GitLab `aws configure set aws_*` lines and key variables become an `id_tokens:` entry (audience `sts.amazonaws.com`) that the AWS CLI and SDKs exchange themselves (`AWS_ROLE_ARN`, `AWS_WEB_IDENTITY_TOKEN_FILE`). Jenkins key `credentials()` in `environment {}` become `AWS_ROLE_ARN` from the `GPSTUDIO_AWS_ROLE_ARN` environment variable and an OpenID Connect Provider "id token as file" credential (`gpstudio-aws-id-token`; not yet tried on a real Jenkins). Azure Pipelines needs an OIDC service connection, a setting: a note says how. The role ARN is never written into the repository; the notes give the trust policy the team's IaC must create (GP Studio creates none). A job that also runs for pull requests then holds `id-token: write` (GP-PI-02 gets worse): the role must trust only the default branch, and the note says so. Accepted because stored keys are the larger risk.
- **Update bots (MT-01):** no configuration: a new `.github/dependabot.yml` (GitHub Actions; every ecosystem found, Docker per Dockerfile folder) or `renovate.json5` (other CI systems; Azure Pipelines files enabled). Dependabot that misses ecosystems gets them added. GP Studio projects are left alone: `ci.dependabot`/`ci.renovate` decide. Change sets can now create files (`create: true`, no `before_sha256`); apply refuses if the file appeared since the preview.
- **The default branch** for Azure and Jenkins comes from the clone's `origin/HEAD`, else the branch the pipelines already name most, else `main` with a note.
- **Edits are line-based** on the original text, so comments and layout stay. An edited file that no longer parses as YAML is dropped from the change set with a note.
- **Never edited:** files GP Studio generated (listed in `.gpstudio/lock`; `gpstudio upgrade` owns those), files behind symbolic links, and anything outside the repository.
- **Skipped** (listed with their fix hint): `replace-credential`, `adopt-module` and `manual` fixes, settings that live in the CI system, pins of other teams' templates and libraries (a note names them), smoke tests, environment order, non-root containers and and stored keys on Azure Pipelines (a service-connection setting).
- Tests (`engine/modernize_test.go`, `server/modernize_test.go`): on every GitHub fixture, apply then assess again: no control gets worse, the fixed controls improve and a second run changes nothing (typical-team 41 to 65, k8s-kubeconfig 65 to 89, gitlab-team 48 to 55, azure-team 38 to 80, jenkins-team 27 to 62); generated projects are left alone; the API refuses unapproved, stale and read-only applies.

Migrate (built 2026-12-06, `docs/design/migrate.md`) reuses the readers and the observed model: read platform A, map the observed model to settings (as above) for the parts GP Studio models, generate platform B, and list everything it could not map (custom scripts, plugins, unresolved includes) as manual work. Assess's coverage figure is the honest estimate of how much of a migration is automatic.

## 9. Testing

As built in phase 1 (`engine/assess/assess_test.go`, `engine/assess/github/github_test.go`, `cli/assess_test.go`):

- **Fixture repos** under `testdata/assess/<case>/repo/`, each with an `expect.yaml` (level and the results of the controls that case is about): `typical-team` (CodeQL, Snyk, tags, static AWS keys, push on pull requests, `:latest`), `weakened-gates` (`|| true`, `continue-on-error`, Semgrep without `--error`, `pull_request_target` with the head checked out, script injection, an echoed secret, Semgrep inside a local composite action), `opaque-reusable` (a local reusable workflow, a remote one and an unknown action, so some controls are unknown and coverage drops), `k8s-kubeconfig` (Helm with a kubeconfig secret, parallel environments). All fake names and placeholders (SPEC section 9). GitLab and Jenkins fixtures come with their readers.
- **Generated pipelines assess clean** (section 6): every golden case under `testdata/cases` is assessed; anything other than pass, n/a or a setting to confirm must be a gap that case's settings explain, listed in the test.
- **Catalogue tests**: loading rejects unknown YAML fields, bad ids, unknown categories, severities, levels and fix kinds, and any control without a check (or check without a control). GP Studio's own tools are recognised as golden, and every action in `templates/tools.yaml` is known (never reported as opaque).
- **Reader tests**: positions (line numbers), environments, needs, composite actions inlined, local reusable workflows linked and given their callers' triggers, `docker run` images, subfolders of `.github/workflows` ignored.
- **Security tests**: workflows and scripts behind symbolic links are not read.
- **Scoring tests**: exceptions (accepted, expired), profiles (disabled control, changed severity), `--no-snippets`, coverage and levels, CLI text and JSON, `--fail-under` and `--strict`.
- Phase 2 adds: `/api/assess` needs the token and writes nothing; `validate` keeps passing once its generic workflow rules use the catalogue.

## 10. Build plan

| Phase | Delivers | Depends on |
|---|---|---|
| 1 **(built 2026-12-06)** | Observed model, GitHub Actions reader, tool recognition, catalogue (35 controls), scoring and levels, `assess` CLI with text and JSON, profiles and exceptions, fixtures, the generated-assess-clean test | nothing new |
| 2 | HTML and Markdown reports (first `gpstudio report`), SARIF, UI Assess screen and `/api/assess`, suggested settings and "Start golden path project from this"; `validate` uses the catalogue for its generic workflow rules (moved here from phase 1 so `validate`'s messages and tests change in one reviewed step) | phase 1 |
| 3 | GitLab CI and Azure Pipelines readers, then Jenkins (best effort); platform-specific controls | phase 1; shares platform constants with milestone C's renderers, so start each reader after that platform's renderer lands |
| 4 **(built 2026-12-06, all four CI systems)** | Modernize: patch generation for `pin`, `set`, `add-step`, with diff and confirmation | phase 1 locations and fix hints |

Phases 2 and 3 can overlap milestone C.

## 11. Non-goals

- No scanning of the client's code for vulnerabilities (that is what the generated pipeline does), no running of their pipelines, no API calls to their CI or cloud (decision 1).
- No assessment of infrastructure: cloud accounts, IAM policies, clusters, registries, KMS. Only how the pipeline uses them.
- No compliance certification. SLSA/Scorecard/regulatory references are pointers, not attestations.
- No automatic changes. Assess writes only its report.

## 12. Decisions (owner, 2026-12-06: recommendations adopted)

1. **Platform settings: offline.** Approvals, branch protection and environment rules live in the CI system's settings, not in files. Assess stays offline and reports them as settings to confirm by hand; they do not block a level. No `--online` mode.
2. **Scoring: weighted score, coverage and three levels** (Baseline, Hardened, Golden path), as in section 6. The levels are GP Studio's own and are not mapped to SLSA build levels or an internal maturity model; SLSA and OpenSSF Scorecard appear only as `refs` pointers. (No recommendation was stated in the proposal; this is the default taken.)
3. **Equivalent tools get full credit.** CodeQL, SonarQube, Snyk, Grype, TruffleHog and the other recognised tools count as `equivalent`, scored like `pass`, and are shown as equivalent in the report.
4. **Portfolio mode later**, after phase 2.
5. **A new `assess` command.** `validate` stays the drift check for GP Studio projects.
6. **Client profiles are YAML files kept outside this repository**, passed with `--profile`, like local policy packs. (No recommendation was stated; this is the default taken.)

## 13. How the build differs from the first draft

- Checks are Go functions keyed by control id rather than a small set of generic evaluators with parameters; everything a report reader sees stays in `controls.yaml` (section 3).
- The `Reader` interface takes a read-only `*Repository` and adds to a shared `Observed` (section 3.1); shell analysis and tool recognition are platform-neutral and run after every reader.
- Settings-only unknowns do not block a level; file-based unknowns do (section 6).
- GP-CT-04 (mirror) and GP-MT-02 (`CODEOWNERS`) were left out so every control has a GP Studio answer; 35 controls remain (section 5).
- Errors exit with 1, not 2, like the other commands.
- `validate`'s generic workflow rules (GP-PI-01, -03, -04) now run through `assess.Check` (phase 2); an error in a generated file, a warning in other workflows, as before.
- The report's `recommendation` is `adopt` (start a GP Studio project from the suggested settings) or `patch` (fix the existing pipeline), with a one-line reason.
