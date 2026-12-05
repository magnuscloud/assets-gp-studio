# SecureFlow

Generates secure CI/CD pipelines into your repository. Single binary for
Windows, Linux and macOS. Runs locally: no telemetry, no credentials, nothing
leaves your machine.

> Working name; see `SPEC.md` (section 1). Status: milestone A (engine +
> GitHub Actions CI for Java/Maven and Node.js on AWS).

## Try it

```bash
go build -o secureflow ./cmd/secureflow
```
```bash
./secureflow init --config testdata/cases/gha-java-maven-aws/config.yaml --dry-run
```

Generated files go to `output/<project name>/` in the folder you run the tool
from (created if missing, and git-ignored here so client files are never
committed to this repo). Review and adapt them there, then copy them into the
project's repo. Use `--dir` to write somewhere else. To re-generate later from
the saved settings: `secureflow init --dir output/<project name>`.

Or use the local web UI (same engine, same output):

```bash
./secureflow ui
```

It listens on 127.0.0.1 only, opens your browser with a one-time key in the
link, and can write only inside the output folder. Steps: Project (all
settings, built from the template schemas, with **Save**) → Architecture
(confirm) → Files (content and diff) → Apply.

**Save** (or Ctrl+S) stores the settings in `output/<project name>/secureflow.yaml`,
even if some are still missing; the page lists what is still needed before
files can be generated. Reopen any project from **Saved projects**. The page
warns before you leave with unsaved changes. The CLI reads the same file:
`secureflow init --dir output/<project name>`. (The browser edition keeps
saved settings in the browser's local storage.)

### Windows laptops that block unsigned programs

If App Control (or a similar policy) refuses to run `secureflow.exe` or
`go run`, use the Node.js launcher instead. It compiles the same Go code to
WebAssembly and runs it inside `node.exe`, so no new executable is created.
Needs Node.js 18+ and Go (Go is only used to build). In PowerShell, from the
repo folder:

```powershell
node secureflow.cjs ui
```

Same UI, same security checks (127.0.0.1 only, one-time key, writes only
inside `output\`). Options: `--port 8080`, `--no-open`, `--dir <folder>`, and
`--no-build` to reuse the last build in `dist-node\`. Other commands work too,
for example `node secureflow.cjs init --config secureflow.yaml --dry-run`
(`init` needs `--yes` or `--dry-run`, as it cannot prompt). Paths in the UI
appear as `/C:/Users/...`; that is the same folder.

`init` shows the pipeline architecture first, then the file tree and a diff,
and writes only after you confirm (or with `--yes`). `--arch-out arch.md`
saves the architecture as a Mermaid diagram.

## What a generated pipeline does

Build and test → secret scan (Gitleaks) → SAST (Semgrep) → dependency scan
(Trivy) → IaC scan (Checkov) → build image → image scan (Trivy) → SBOM (Syft)
→ on the default branch only: push to the registry by digest, sign with a
cloud KMS key and attest the SBOM (Cosign). Only the publish job can reach the
cloud, through OIDC; no long-lived keys.

## Your own registry and image mirror

Images can be pushed to Amazon ECR (OIDC, no stored credentials), Harbor, or
any other OCI registry such as Artifactory or Nexus (robot account: you create
the CI secret, SecureFlow never sees it). Scanner and base images can be pulled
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
| `cli/` | Thin command-line front end (`init`, `ui`) |
| `cmd/secureflow-node/`, `secureflow.cjs` | Same code as WebAssembly under Node.js, for machines that block unsigned programs |
| `server/` | Local HTTP server for the UI: 127.0.0.1 only, token, same-origin, guarded writes |
| `web/` | React UI source; built output in `web/dist` is embedded in the binary |
| `templates/` | Versioned template set: modules (`ci/`, `lang/`, `cloud/`, `registry/`), schemas, pinned tools |
| `testdata/cases/` | Example configs (fake data) with golden output |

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
