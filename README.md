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
./secureflow init --config testdata/cases/gha-java-maven-aws/config.yaml --dir /path/to/repo --dry-run
```

`init` shows the pipeline architecture first, then the file tree and a diff,
and writes only after you confirm (or with `--yes`). `--arch-out arch.md`
saves the architecture as a Mermaid diagram.

## What a generated pipeline does

Build and test → secret scan (Gitleaks) → SAST (Semgrep) → dependency scan
(Trivy) → IaC scan (Checkov) → build image → image scan (Trivy) → SBOM (Syft)
→ on the default branch only: push to the registry by digest, sign with a
cloud KMS key and attest the SBOM (Cosign). Only the publish job can reach the
cloud, through OIDC; no long-lived keys.

## Layout

| Path | Purpose |
|---|---|
| `engine/` | Schema validation, pipeline model, rendering, diff, guarded writes |
| `cli/` | Thin command-line front end |
| `templates/` | Versioned template set: modules (`ci/`, `lang/`, `cloud/`), schemas, pinned tools |
| `testdata/cases/` | Example configs (fake data) with golden output |

## Tests

```bash
go test ./...
```

After an intended template change, refresh the golden files and review the diff:

```bash
go test ./engine -run TestGolden -update
```
