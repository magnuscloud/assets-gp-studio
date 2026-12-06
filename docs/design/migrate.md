# Migrate: move a pipeline to another CI system

Status: **built 2026-12-06** (`gpstudio migrate`, `POST /api/migrate`). The owner asked to proceed with the recommendations; the choices below follow `docs/design/ui-redesign.md` (section 5.5 and open question 6) and `docs/design/assess.md` section 8.

## What it does

`gpstudio migrate --dir <repo> --to <ci.system>` (`github-actions`, `gitlab-ci`, `azure-devops`, `jenkins`):

1. **Read** the old pipeline with the Assess readers (any of the four CI systems).
2. **Settings** from what was observed (`engine.SuggestSettings`: language, registry, region, deploy target, environments in order), with `ci.system` set to the target and `ci.default_branch` when the clone or the pipelines name it. A GP Studio project keeps its own settings; the old CI system's own keys (for example `ci.runner`) are dropped.
3. **Generate** the golden path on the target with the normal engine. It is **not a line-by-line copy**: the new pipeline is the one GP Studio would generate, with its scans, signing, OIDC and promotion.
4. **Assess the new pipeline** in a scratch folder (with the repository's Dockerfiles and build files) before anything is written, so the plan shows the score before and after and the controls the move adds.
5. **Map each old job** to the new jobs that do the same work, from the roles Assess recognises (build, secrets, SAST, dependencies, IaC, image build and scan, SBOM, push, sign, deploy per environment, smoke test):
   - *mapped*: everything it does is in the new pipeline;
   - *partial*: some steps are custom (listed as manual work);
   - *manual*: nothing GP Studio models, for example a deploy to a target GP Studio does not support (Azure App Service);
   - *dropped*: only setup (checkout, tool setup, logins) that the new pipeline does its own way.
6. **Variables and secrets** the old pipeline uses: *replaced* (long-lived cloud keys, cluster credentials, registry logins: the new pipeline uses OIDC or GitOps), *recreate* (anything else, only if a step carried over needs it), and the new pipeline's own variables as *new*.
7. **Manual work**: custom steps, unrecognised actions, tasks and plugin steps, and anything outside the repository (shared libraries, remote templates), with file and line.
8. **Write** (only with `--apply` and a confirmation, or the UI's approved apply): the generated files under the usual rules (files that exist and are not GP Studio's are kept unless `--overwrite-edited`), and `.gpstudio/MIGRATION.md` with the checklist, job table, manual work, variables and what the move adds. MIGRATION.md is rewritten on each run.

## Decisions (recommendations adopted)

| Question | Decision |
|---|---|
| Copy or golden path | The golden path on the target, not a translation of every line. Custom steps are listed, not copied: the generated files stay GP Studio's, and the team adds what it still needs. |
| Old pipeline files | Kept. MIGRATION.md lists them; removing them is the team's own change once the new pipeline runs green. (A GP Studio project's old generated files are removed as on any settings change.) |
| Same CI system | Refused with a pointer to `modernize` (fix in place) or Generate with the suggested settings. |
| Unsupported deploy targets | The job is *manual*; the new pipeline is CI only unless a supported target is chosen in the settings. |
| Offline | Yes, like Assess and Modernize: nothing is fetched, nothing is sent. |

## UI API

- `POST /api/migrate {repo, to}`: the plan (`gpstudio.migrate/v1`: from, to, coverage, score_before/after, level_after, settings, jobs, variables, added, manual, keep, files with status and diff, notes, id) and `writable`. Writes nothing.
- `POST /api/migrate/apply {repo, to, id, approved, overwrite_edited}`: writes it. 400 unless approved, 403 for read-only folders (`--assess`, `--add`), 409 when the id no longer matches a fresh plan, 422 when the plan cannot be made (same system, unknown system, no pipeline, settings that do not generate yet).

## Limits

- The settings are a starting point: values only the team knows (account-specific names, the CI repository path) are left for the Generate form, as for Assess's suggested settings. When they do not generate, Migrate says so and points to the form.
- Matrix builds, multiple deployables per repository and pipelines spread over many repositories are listed as manual work, not mapped.
- Real migrations of large pipelines have not been tried yet; the mapping is tested on the Assess fixtures of all four CI systems.
