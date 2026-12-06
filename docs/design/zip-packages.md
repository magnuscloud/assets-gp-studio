# Design: zip packages, AWS Lambda and Amazon EC2 deploys

Status: **proposed** (2026-12-06). Milestone D, part 3. Section 9 lists the choices for the owner; the build follows the recommendations unless the owner says otherwise.

Settled before this design:

- **Owner, 2026-12-06:** zip packages are kept in **Amazon S3**: candidate and release buckets that the client's IaC owns, reached with the same OIDC roles, so no token is stored anywhere. This replaces "Zip → Artifactory" (decisions log, 2026-12-05). Artifactory can become an option later.
- **SPEC, 2026-12-05:** pipelines only deploy updated packages; the function, the instances, their roles and the buckets already exist. Build once; DEV, INT and PROD run the identical package (same SHA-256); pull requests build and scan but never deploy.

## 1. What changes for the user

`deploy.target` gains `lambda` and `ec2`. Both deploy a **zip package** instead of a container image, so with these targets:

- no Dockerfile, no image build, no registry section (the `registry` settings are ignored and hidden on the Deploy page);
- the security gates stay the same: secrets, SAST, dependency scan, IaC scan, a **package scan** in place of the image scan, SBOM, signature;
- the same environment list, approvals, separate deploy roles per environment, promotion after the first environment, and rollback by hand.

## 2. The pipeline

```
CI (pull request):     build+test -> code scans -> package -> package scan + SBOM
CI (default branch):   ... -> upload candidate -> deploy DEV + smoke -> promote (copy, sign)
CD:                    release -> INT (verify, deploy, smoke) -> PROD (same)
```

| Job | Runs in | What it does |
|---|---|---|
| `package` | the language's build image (GitHub: set-up runtime) | Runs the language's package commands, which put the files to ship in `package/` |
| `package-scan` | Docker (like the image job) | Zips `package/` reproducibly (sorted entries, fixed timestamps), Trivy `rootfs` scan of `package/` (vulnerabilities and secrets: JARs, `node_modules`, Python `dist-info`, Go binaries, .NET `deps.json`), Syft SBOM, `package.zip.sha256` |
| `upload-candidate` | CI role | `s3 cp` to `s3://<candidate bucket>/<project>/<commit>/package.zip` (+ SBOM), output: bucket, key, SHA-256 |
| `deploy-<first>` | first environment's role | Deploys the candidate, smoke test |
| `promote` | CI role | Server-side copy to the release bucket (same bytes, checked by SHA-256), `cosign sign-blob` with the KMS key, `cosign attest-blob` with the SPDX SBOM; uploads `package.zip.sig` and `package.zip.att.json` beside it |
| `release` (CD) | | The release key from CI, or one typed in to roll back |
| `deploy-<env>` (CD) | that environment's role | Downloads the zip, signature and attestation, checks the key is in the release bucket, verifies SHA-256, signature and attestation against the committed `cosign.pub`, then deploys and smoke tests |

All steps use the existing step kinds, so the four CI renderers need no new concepts. The AWS CLI and Cosign run as pinned containers as today.

## 3. What goes in the package (per language)

Each language module gains a `package:` list of commands (run in the build image) and a short note on what the package holds. Defaults:

| Language | Lambda | EC2 |
|---|---|---|
| Java (Maven, Gradle) | the runnable JAR (Lambda accepts a JAR as the code zip; it must include its dependencies, e.g. shaded or Spring Boot) | the runnable JAR |
| Node.js | built app + production `node_modules` (`npm ci`, build, `npm prune --omit=dev`) minus `.git` and tests | same |
| Python (pip, uv) | the app's source + locked dependencies installed with `--target` (Lambda's layout) for the function's runtime (3.13, manylinux x86_64) | same layout, run with `PYTHONPATH` |
| Go | `bootstrap` (static, `GOOS=linux`, `provided.al2023` runtime) | the static binary |
| .NET | `dotnet publish` output (`linux-x64`, framework-dependent) | same |

What to leave out is read from an optional `.gpstudio/package-ignore`-style list later; the first version copies the files the commands produce, nothing else.

## 4. Lambda

- Settings: `deploy.alias` (default `live`), per environment the variable `GPSTUDIO_LAMBDA_FUNCTION` (name or ARN) and optional `GPSTUDIO_BASE_URL` (Function URL or API Gateway) for the smoke test.
- Deploy script `lambda-deploy.sh`: `update-function-code --s3-bucket/--s3-key [--s3-object-version]`, wait for `LastUpdateStatus=Successful`, **check that Lambda's `CodeSha256` equals the package's SHA-256** (Lambda reports the hash of the zip it stored), `publish-version` with the commit in the description, then `update-alias` to that version. The previous version stays; rollback moves the alias back (CD by hand with an earlier release, or `update-alias`).
- Deploy role: `lambda:UpdateFunctionCode`, `PublishVersion`, `GetFunction`, `UpdateAlias`, `GetAlias` on that one function; `s3:GetObject` on the bucket it deploys from (candidate for the first environment, release for the rest). No `iam:PassRole` (code only; configuration is IaC's).
- Later (not in the first version): canary via alias routing weights (SPEC lists it as a setting), container-image Lambdas.

## 5. EC2 (in place, through SSM Run Command)

- Settings: `deploy.service` (systemd unit, default the project name), `deploy.install_dir` (default `/opt/<project>`); per environment the variable `GPSTUDIO_EC2_TARGET_TAG` (`key=value`, e.g. `app=payments-dev`) and `GPSTUDIO_BASE_URL`.
- Deploy script `ec2-deploy.sh`: `ssm send-command` with `AWS-RunShellScript` to instances with that tag, `--max-concurrency 1 --max-errors 0` (one instance at a time; the first failure stops the rollout), waits and fails the job on any failed instance. The command on each instance: download the zip with the instance's role, **check the SHA-256 the pipeline verified**, unpack to `<install_dir>/releases/<sha>`, switch the `current` link, `systemctl restart <service>`, wait for `systemctl is-active`, keep the last three releases. Rollback: deploy an earlier release (it is still on disk, so it is fast).
- Deploy role: `ssm:SendCommand` limited to the `AWS-RunShellScript` document and instances with the environment's tag, `ssm:GetCommandInvocation`, `ssm:ListCommandInvocations`. No S3 read: the instances read the bucket with their own role (listed in `aws-permissions.md`).
- The instances (other IaC) need: SSM agent, an instance profile that can read the bucket, the runtime (JRE, Node.js, Python 3.13, ASP.NET Core) for all but Go, and the systemd unit. `.gpstudio/ec2-setup.md` gives an example unit (non-root user, read-only paths, `NoNewPrivileges`).
- CodeDeploy is not used: SSM needs no extra service or agent and keeps the steps in the repository. AMI bakes (Packer) stay later, as SPEC orders.

## 6. Signing and verification

Same key as images (KMS, private signing config, no transparency log). `cosign sign-blob` and `attest-blob` write a signature and an in-toto attestation beside the zip; CD checks, in order: the key is under the release bucket and project prefix, the SHA-256 file matches, `cosign verify-blob` and `verify-blob-attestation --type spdxjson` pass. Only then does it deploy, passing the SHA-256 on so Lambda (`CodeSha256`) or each instance checks the bytes again.

## 7. Settings, variables and documents

- `deploy.candidate_bucket` and `deploy.release_bucket` (blank: CI variables `GPSTUDIO_CANDIDATE_BUCKET` / `GPSTUDIO_RELEASE_BUCKET`). Keys are `<project>/<commit>/package.zip`.
- `aws-permissions.md` gains the bucket settings to ask of the IaC: versioning and a lifecycle rule on the candidate bucket, versioning and Object Lock (or deny-delete) on the release bucket, bucket policies for cross-account readers, and the JSON policies for every role above.
- Architecture view, Mermaid and draw.io: "Package" in place of "Image", S3 boxes in place of the registry.
- Assess: the package scan and blob signing count as the image scan and signing controls (generated pipelines keep Level 3).

## 8. Order of work

1. Package jobs, S3 candidate and release, blob signing and verification (shared by both targets).
2. Lambda target, on all four CI systems, golden cases and a starter sample.
3. EC2 target, `ec2-setup.md`, golden cases and a sample.

## 9. Choices for the owner (recommendations in bold)

1. Lambda package: **zip in S3 only for now**; container-image Lambdas later.
2. EC2 mechanism: **SSM Run Command** (no CodeDeploy agent or application to manage), one instance at a time.
3. Package contents: **module defaults per language (section 3)**, overridable later.
4. Signing: **Cosign `sign-blob` and `attest-blob` with the existing KMS key**, files beside the zip in S3.
