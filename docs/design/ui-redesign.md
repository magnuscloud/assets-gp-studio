# Design: UI redesign for four modules

Status: **2026-12-06, revised twice the same day: the owner first made Generate the primary module, then ruled that all four modules are equally important** (section 12). UI-0 to UI-5 (section 9) are built. Wireframes are static HTML in [`ui-redesign/wireframes.html`](ui-redesign/wireframes.html) (open it in a browser; no scripts, no network, fake names only) with screenshots beside it. Section 10 lists the questions for the owner.

Related: SPEC.md section 6 (local UI and its security rules), [`assess.md`](assess.md) (Assess design; section 7 "UI" and section 8 "How findings feed Modernize").

## 1. Why change the UI

Today the UI is one tool: a start page with saved projects and a four-step Generate wizard (Settings, Architecture, Files, Apply). The roadmap adds three modules: **Assess** (built in the CLI, phase 1), **Modernize** (Assess phase 4) and **Migrate** (later). Bolting three more wizards onto the start page would give four separate tools that each ask "which repository?" and each render their own diff.

The four modules are one journey over one repository:

```
Assess  ──finds gaps──▶  Modernize  ──fixes them in place
   │                        │
   │                        └─(structural gaps)──▶ Generate (adopt the golden path)
   └──reads the pipeline──▶ Migrate ──▶ Generate on another CI system
```

**All four modules are equally important** (owner, 2026-12-06, replacing an earlier "Generate is primary" ruling the same day): the start page shows four equal module cards side by side, each with its purpose and main action, and an open pipeline has four equal tabs. Generate stays the first tab only because a new pipeline opens there. The modules still feed each other (Assess suggests settings for Generate, Modernize and Migrate start from Assess).

So the redesign keeps today's Generate-first start page, makes the **repository** the object every module works on, and gives each repository four tabs with Generate first.

## 2. Principles

1. **Generate first.** Home leads with "+ New pipeline", starter samples and *My pipelines* (GP Studio projects). The Generate tab is the first tab and the default for every repository. Secondary modules are one click away, never in the way.
2. **One repository, four tabs.** Every module works on the repository you opened; none asks for a path again. Existing pipelines that are not GP Studio projects are listed in a smaller *Already have a pipeline?* area, where Assess is the way in.
3. **One review-and-apply step.** Generate, Modernize and Migrate all end in the same component: file list, diff, hand-edit protection, writes limited to the repository folder, nothing written without confirmation. Built once, tested once.
4. **Every gap links to its fix.** An Assess finding links to its Modernize fix (or the Generate settings page that closes it); a Modernize fix names the control it closes; the repository header shows the level you reach if the selected fixes apply.
5. **Engine stays the brain.** The UI renders `Report`, fix plans and previews from the engine (CLAUDE.md: one engine, thin front ends). No scoring, mapping or patching in TypeScript.
6. **Nothing new leaves the machine, and GP Studio still creates no infrastructure.** Same token, 127.0.0.1, Host/Origin checks. Modernize and Migrate can write the `aws-permissions.md` hand-off, never IaC.
7. **Today's Generate flow keeps working at every phase** (section 9).

## 3. Navigation

```
Top bar:  GP Studio  [Pipelines] [Settings] [Guide]          <workspace path>  🔒 Local only

#/                                   Home: New pipeline (Generate) | Existing pipelines (Assess, Modernize, Migrate); each card opens its page
#/generate                           Generate page: My pipelines (CI, language, cloud, deploy, templates, files edited by hand), + New pipeline
#/assess  #/modernize  #/migrate     Module pages: repositories and saved pipelines with that module's details, + Add repository
#/repo/<id>/generate[/<step>]        Generate tab (first and default): today's wizard (settings|architecture|files|apply)
#/repo/<id>/assess                   Assess tab
#/repo/<id>/modernize                Modernize tab
#/repo/<id>/migrate                  Migrate tab
#/repo/<id>/<module>/apply           Shared review-and-apply step
#/settings/<section>                 catalogue | profiles | risks | starting | workspace | about
#/guide                              Today's "About"/how-it-works content, moved off Home
```

- Hash routes, so the embedded file server and the browser edition need no server routing, and Back/Forward and reload work. The launch link's `#token=` is read and removed before the router starts (as `initToken` does today).
- `<id>` is the folder name relative to the workspace (validated by the server against its own list; the browser never sends a path).
- Tab order is Generate | Assess, Modernize, Migrate, with a divider after Generate. Secondary tabs carry a count badge (gaps, fixes). A tab whose module cannot run yet for this repository stays visible with a short reason (e.g. "Jenkins reader not built yet") rather than disappearing, so users learn the roadmap.
- Repository header (shared by all tabs): name, CI system, profile, level, score, coverage, Re-assess, Export. On Modernize it shows the level and score *if the selected fixes apply*.

## 4. Where repositories come from

The browser may not choose arbitrary paths (SPEC section 6), so the server owns the list. The UI already has two modes:

| Started as | Today | Proposed |
|---|---|---|
| `gpstudio ui --dir <repo>` | one repository | Workspace of one: opens straight on that repository's Generate tab (Home still exists, with one row). |
| `gpstudio ui` (no `--dir`) | default output folder, one GP Studio project per subfolder | Workspace: every subfolder that is a GP Studio project **or** contains a git repository (depth 1), plus any added with `--add`. |
| Browser edition (WebAssembly) | projects in the browser, files as a zip | Unchanged for Generate. Assess/Modernize on a folder the user picks with the File System Access API, read-only, later (assess.md section 7). |

**Add repository** in the UI takes a typed path (owner decision, section 12), checked by the server and kept in the same workspace file as `gpstudio ui --add <path>`. See open question 1.

*My pipelines* rows (GP Studio projects) show: name, CI system, what is built and where it deploys, template status (update available), file status (in sync, edited by hand, not applied yet), golden path level when assessed, and when it was last saved. *Other repositories* (pipelines GP Studio did not generate) show name, CI system and their last assess level and score.

## 5. Screens

### 5.1 Home: four equal modules
![Home as built](ui-redesign/home-built.png)

As built after the owner's equal-modules ruling (and the later "each module has its own page", section 12, which moved the lists onto the module pages): a short intro, then four equal cards (Generate, Assess, Modernize, Migrate), each with a one-line purpose, its main action (**+ New pipeline** for Generate; for the others, choose a repository or saved pipeline and press Assess, Fix in place or Move) and the matching CLI command. Below them: **My pipelines** (GP Studio projects) and **Repositories** (pipelines from elsewhere, each row with Assess, Modernize, Migrate and Generate buttons of equal weight, plus **+ Add repository**).

The earlier wireframe below (Generate first, other modules in an *Already have a pipeline?* area) is superseded:

![Home wireframe, superseded](ui-redesign/home.png)

It kept today's start page shape: the hero with **+ New pipeline** (today's "+ New project", same wizard) and starter samples, then **My pipelines** (today's saved projects, with template and file status added). Below it, a smaller **Already have a pipeline?** area holds the secondary modules (Assess, Modernize, Migrate) and the other repositories in the workspace. Today's feature cards, tips and roadmap move to **Guide**; the starting-settings note stays on Home until UI-3 moves it to Settings.

### 5.2 Generate tab
![Generate](ui-redesign/generate.png)

Today's wizard, moved inside the tab with no behaviour change: schema-generated forms, autosave, Architecture, Files, Apply. Two additions later: it can open pre-filled with suggested settings from Assess, Modernize or Migrate, and the header shows when a template update is available (`gpstudio upgrade`).

### 5.3 Assess tab
![Assess](ui-redesign/assess.png)

Renders the `gpstudio.assess/v1` JSON report (assess.md section 7): level, score, coverage; **path to the next level** (the controls that block it, with one button to fix them in Modernize); per-category bars; settings to confirm by hand; a gap table filterable by result, severity and category. Expanding a gap shows the evidence snippet (file and line), why it matters, the golden-path setting, and two actions: **Fix in Modernize** and **Accept risk…** (writes an entry to the exceptions file after a preview, see 5.6). Export offers JSON, and HTML/Markdown/SARIF once phase 2 adds them.

A repository with no pipeline shows an empty state: "No pipeline found. Start one with Generate".

### 5.4 Modernize tab
![Modernize](ui-redesign/modernize.png)

Two paths, with the report's recommendation highlighted (assess.md section 8):
- **Patch in place**: a list of fixes from the findings (`pin`, `set`, `add-step`, `replace-credential`), each with its control and severity, selected by default when it unblocks the next level. Selecting fixes updates the diff (shared panel, marked **S**) and the projected level and score. `adopt-module` gaps are listed as "needs a GP Studio module" with a link to Generate; `manual` ones are listed as text.
- **Adopt the golden path**: opens Generate with the suggested settings filled in and a side-by-side of old and new jobs.

"Download patch" gives a unified diff for teams that want to apply it through their own review.

### 5.5 Migrate tab
![Migrate](ui-redesign/migrate.png)

From (detected platform) → To (platforms GP Studio can generate). A mapping table shows each source job and what it becomes: mapped, added (golden path extras), manual (custom scripts, plugins), unknown (includes outside the repository), and variables to recreate. Coverage from Assess is shown as "how much is automatic". Suggested settings come from the observed model; **Preview files** opens the shared review step. The result is the golden path on the new platform, not a line-by-line copy, and the old files stay until the user removes them. Manual items go to `.gpstudio/MIGRATION.md`.

### 5.6 Shared review-and-apply step
![Apply](ui-redesign/apply.png)

One component (the **S** panel in Modernize, Files and Apply in Generate, Preview in Migrate). It shows the file list with today's statuses (new, changed, unchanged, edited by hand and kept, to remove), Content/Diff/Copy, the overwrite-edited option, and the next steps after writing. The server side is one apply path that takes a change set, so path checks, symlink refusal and hand-edit protection live in one place. Accepting a risk from Assess uses the same step to write the exceptions file.

### 5.7 Settings
![Settings](ui-redesign/settings.png)

- **Control catalogue**: the 35 controls, read-only, with the active profile's changes marked.
- **Client profiles**: choose the active profile for this session from files the user passed with `--profile` (decision 6: profiles live outside this repository and are never stored in the tool).
- **Accepted risks**: the exceptions of the open repository, with owner and expiry; expired ones highlighted.
- **Starting settings**: today's "use as starting settings" defaults.
- **Workspace** and **About and privacy**.

## 6. API changes (server and WebAssembly)

All under `/api/`, same token and Host/Origin checks. Read-only endpoints write nothing.

| Endpoint | Purpose | Writes |
|---|---|---|
| `GET /api/repos` | Workspace list with detection and cached assess summary | no |
| `POST /api/assess {repo}` | The JSON report (assess phase 2) | no |
| `POST /api/modernize/plan {repo, fixes[]}` | Selected fixes as a change set + projected level | no |
| `POST /api/migrate {repo, to}` (built; apply: `POST /api/migrate/apply`, see `docs/design/migrate.md`) | Mapping, suggested settings, files and diffs | no |
| `POST /api/preview`, `/api/apply` | Extended to take a change set from any module, not only Generate settings | apply only |
| `GET /api/catalogue`, `GET /api/profiles` | Settings screens | no |

Existing endpoints (`/schema`, `/projects`, `/load`, `/save`, `/defaults`, ...) stay as they are, so today's UI keeps working while the new shell is built.

## 7. Front-end structure

- Built so far (2026-12-06): routes in `routes.ts`, the top bar in `TopBar.tsx`, Generate's Done step in `GenerateDone.tsx`, rjsf button templates in `formTemplates.tsx`, the module pages in `Home.tsx`, and `ReviewApply.tsx`; the Generate wizard state still lives in `App.tsx` (about 770 lines). Original plan: `App.tsx` is split: `Shell` (top bar, router), `Home`, `RepoView` (header + tabs), `generate/` (today's wizard state moved as is), `assess/`, `modernize/`, `migrate/`, `settings/`, and `shared/ReviewApply` (from today's `Files.tsx`, `CodeView.tsx`, `Review.tsx` and the apply view).
- A small hash router written in place (no new dependency; SPEC asks to keep the frontend minimal).
- Styles stay in `styles.css`, extended with the tags, bars and level dots used in the wireframes; still no external fonts or CDNs.

## 8. Testing

- Existing server tests unchanged; new ones: `/api/repos` lists only workspace folders and never follows links; `/api/assess`, `/api/modernize/plan`, `/api/migrate/plan` need the token and write nothing; apply of a Modernize change set refuses paths outside the repository and keeps hand edits.
- Engine tests own the content (scores, fixes, mappings); the UI tests only render.
- A Playwright screenshot check per screen, like today's UI checks, on the fixture repositories in `testdata/assess/`.

## 9. Phased plan (Generate keeps working at every step)

| Phase | Delivers | Generate impact | Depends on |
|---|---|---|---|
| **UI-0 Shell** | Hash router, top bar with Pipelines/Settings/Guide, project view with tabs where Generate is first and live and Assess/Modernize/Migrate show what they will do and when, today's wizard moved into the Generate tab unchanged, Home renamed to *My pipelines* with an *Already have a pipeline?* area, Guide page from today's About. `ReviewApply` extraction moves to UI-4, when a second user of it exists | Same wizard, same steps and autosave, new frame | nothing |
| **UI-1 Assess** (= Assess phase 2 UI part) | `/api/assess`, Assess tab, level/score on Home, "Start golden path project from this" into Generate | Gains pre-filled settings | Assess phase 2 |
| **UI-2 Workspace** | `GET /api/repos`, git repositories as well as GP Studio projects on Home, `--add`, cached summaries, next-step hints | none | UI-0 |
| **UI-3 Settings** | Catalogue, profiles, accepted risks (writes exceptions via ReviewApply), starting settings moved | Starting settings move from Review page to Settings (link left on Review) | UI-1 |
| **UI-4 Modernize** | Fix list, projected level, patch preview and apply, download patch, adopt path | Opened from Modernize with suggested settings | Assess phase 4 (patch generation) |
| **UI-5 Migrate** | Target picker, mapping table, MIGRATION.md, preview via ReviewApply | Generates on the target platform | Milestone C renderers + Assess phase 3 readers per platform |

UI-0 is pure front-end restructuring and can start now; it is the step that proves Generate is unchanged (same server tests, same screenshots of the four steps).

## 10. Open questions for the owner

Question 4 was answered by the owner (section 12). For the others the recommendation is the working default: later phases follow it unless the owner says otherwise. Only question 7 touches UI-0.

1. **Adding repositories outside the workspace.** Browsers may not pick paths. *Recommend:* `gpstudio ui --add <path>` (repeatable) records paths in a workspace file in the user's config folder; the UI's "Add repository" shows that command. Alternative: a server-side folder picker limited to the user's home folder (more convenient, but widens what the local server can read).
2. **Where assess summaries are cached for Home. DONE as recommended** (section 12). Assess must not write into the repository. *Recommend:* level, score, coverage and timestamp only (no snippets) in the user's cache folder, keyed by repository path; Home offers Re-assess. Alternative: no cache, assess on open (simple, but Home shows nothing until each repo is opened).
3. **"Assess all" on Home. DONE as recommended:** **Check all again** on the module pages. Decision 4 put portfolio mode after phase 2. *Recommend:* allow "Assess all" for the local workspace only (it is a loop over repositories), and keep portfolio reports (cross-repo export, trends) for later.
4. **Default tab. DECIDED (owner): Generate** opens first for a saved pipeline; the start page's module cards and the repository rows open any module directly. All four modules are equally important (section 12).
5. **Branch and commit on apply.** SPEC section 6 lists "optionally create a branch and commit". *Recommend:* offer it in the shared apply step for Modernize and Migrate (`gpstudio/<module>-<date>`), off by default for Generate as today.
6. **Migrate keeps or removes the old pipeline.** *Recommend:* keep the old files and list them in MIGRATION.md; removing them is the user's own pull request.
7. **Names in the UI.** (Now: the top-level section is **Home**, after the equal-modules ruling.) *Original recommendation:* the top-level section is **Pipelines** (Generate's word for what it makes), saved GP Studio projects are **My pipelines**, and other folders are **repositories**; CLI words (`gpstudio.yaml`, `init`, "project" in settings) unchanged.

## 11. Non-goals

- No server-side or hosted UI, accounts or sharing; still a local tool.
- No editing of pipeline files by hand in the UI (users edit in their editor; hand edits are detected and kept).
- No infrastructure: Modernize's credential fix writes the `aws-permissions.md` hand-off, never IAM, Terraform or cluster changes.
- No new frontend frameworks or component libraries.

## 12. Decisions

- **2026-12-06 (owner, superseded later the same day by "all four modules are equally important"): Generate is the primary module; Assess, Modernize and Migrate are secondary.** The first draft of this document made Assess the front door for repositories with a pipeline. Revised: Home leads with "+ New pipeline", samples and My pipelines; Generate is the first and default tab; the secondary modules sit in an *Already have a pipeline?* area on Home and in tabs after Generate. Wireframes updated.
- **2026-12-06: UI-0 built.** Top bar with Pipelines and Guide; Home leads with + New pipeline, My pipelines and starter samples, then *Already have a pipeline?* (Assess, Modernize, Migrate cards); the guide moved from a fold on Home to its own page; an open project has module tabs Generate | Assess, Modernize, Migrate, where the secondary tabs describe the module (Assess gives its CLI command). Hash routes `#/`, `#/guide`, `#/p/<name>`, `#/new`: Back and Forward move between them (leaving a project saves, as the start-page link always did), and reload reopens a saved project. The wizard, its steps, autosave and apply are unchanged. Differences from section 9's plan: `ReviewApply` extraction waits for UI-4, when it gets a second user; wizard steps are not in the address yet; the top-level label is Pipelines (open question 7's recommendation); Settings appears with UI-3.
- **2026-12-06: owner: proceed with the remaining phases on the recommendations.** Open questions 1-3 and 5-7 follow section 10's recommendations.
- **2026-12-06: UI-3 built (Settings).** Top-bar Settings (`#/settings`) with Starting settings (summary, file, back to built-in defaults), Control catalogue (read only, from `/api/info` `controls`, filters by level and severity, why/golden/fix per control), Client profiles and Accepted risks (how they work and the CLI flags; choosing a profile and accepting a risk from a finding come with UI-1, since both belong to an assessed repository), About and privacy. The browser edition shows the same catalogue.
- **2026-12-06: UI-2 built (repository list).** `GET /api/repos` lists repositories with pipelines GP Studio did not generate: subfolders of the output folder that are git repositories or have a pipeline (`ws:<name>`), or the `--dir` folder itself (`dir`), then folders named with `--assess` (this run, from the Assess thread) or `--add` (kept in the user config folder's `gpstudio/workspace.yaml`; `--forget` removes; missing folders are skipped with a note) as `repo:N`. Ids are the ones `POST /api/assess` takes (it now resolves `ws:<name>` too, refusing hidden folders, links and GP Studio projects). Home shows them under *Already have a pipeline?* with CI system, language and pipeline files; **Start golden path** opens Generate with the detected settings over the starting settings. Differences from the plan: no assess cache or score column yet (UI-1), and "Add repository" stays a command (open question 1).
- **2026-12-06: UI-1 built (Assess screen)** on the Assess phase 2 API. Reached from a repository's **Assess** button on Home (`#/assess/<id>`, reload-safe) or a saved project's Assess tab (`project:<name>` or `dir`). Shows level, score, coverage, platforms and profile; the recommendation (patch or adopt) with its reason; path to the next level (blocking controls link to their rows); per-category bars; settings to confirm by hand; references not looked into; gaps (or all controls) sorted by result and severity, each expanding to evidence (file:line and text), why, golden path, fix and any exception; Re-assess; export HTML, Markdown or SARIF. Generate stays primary: the main button is **Start golden path from this**, which opens Generate on the report's suggested settings. Repositories on other CI systems show that their reader is coming. Not yet: profile choice and accepting a risk from a finding (the API has no profiles or exceptions yet), and an assess cache for Home.
- **2026-12-06: Assess profiles and exceptions, and UI-4 built (Modernize)** on the Assess thread's d08f22b API. The Assess screen loads a client profile and an exceptions file (YAML, read in the browser, sent as text with each request, kept in the page only; exceptions per repository). Modernize (`#/modernize/<id>` from the Assess screen's **Fix in place**, or a saved project's Modernize tab) previews the change set, lets the person choose controls (each change re-previews), shows each file's fixes and coloured diff, skipped findings (with **Adopt the golden path in Generate** when a gap needs a module) and notes, and applies only after "I reviewed every file's changes"; a 409 re-previews. Read-only folders (`repo:N`) show the diff and the `gpstudio modernize --dir <folder> --apply` command. Shared review-and-apply component with Generate is still to do.
- **2026-12-06: UI-5 built (Migrate)** on the Migrate module's 9b7f0f1 API. `#/migrate/<id>` from the Assess screen's **Move to another CI (Migrate)**, or a saved project's Migrate tab. The person picks the target CI system (the detected one is left out); the preview shows coverage, score before and after, level after, a job mapping table (mapped, partial, manual, dropped), controls the golden path adds, variables and secrets (replaced, recreate, new), what needs a person, the old pipeline files left in place, and each file's diff. **Edit settings in Generate** opens the plan's settings as a new project. Apply needs "I reviewed the plan and every file", plus a separate tick to overwrite files edited by hand; a stale preview re-previews. Read-only folders show `gpstudio migrate --dir <folder> --to <ci> --apply`. The secondary-module placeholder is gone, since every module now has a screen. Shared `ReviewApply` with Generate and Modernize is still to do.
- **2026-12-06: owner decision, open question 1: add repositories in the UI.** The owner asked for it ("can it be done through UI?"), replacing the recommendation to show the `--add` command. Built: **+ Add repository** on the start page takes a typed full path (or `~/...`; on Windows `C:\...`), the one request where the browser sends a path. `POST /api/repos/add {path}` refuses relative paths, missing folders, the file system root, the home folder and folders inside the output folder (already listed); it lists the folder read-only as `repo:N` and records it in `<user config>/gpstudio/workspace.yaml`, the same file as `--add`. **Remove** on an added row (`POST /api/repos/remove {id}`) takes it off the list and the file; the folder is not touched. Ids are never reused, so a removed id stays unknown. The Node.js launcher (`gpstudio.cjs ui`) gained `--add`/`--forget` and shares the installed tool's config folder. A server-side folder browser was not built: a typed path reads no more than the person names.
- **2026-12-06 (owner): all four modules are equally important.** Replaces the earlier "Generate is primary; the rest are secondary" ruling. Built: the start page leads with four equal module cards (purpose, main action, CLI command) and a one-line flow (Assess finds gaps, Modernize fixes in place, Migrate moves CI, Generate starts new); then My pipelines and Repositories, whose rows open Assess, Modernize, Migrate or Generate with equal buttons. The *Already have a pipeline?* area, the tab divider, the bold Generate tab and the "secondary module" labels are gone. The top bar's **Pipelines** is now **Home**, and back links read "← Home".
- **2026-12-06 (owner): each module has its own page.** The home page is now only the four cards (purpose, counts, "Open <module> →"); a card opens `#/generate`, `#/assess`, `#/modernize` or `#/migrate`. **Generate** lists saved pipelines with CI system, language, cloud and registry, deploy target, the template set of the last apply (and "update to <set>" when this tool's is newer), and files edited or deleted by hand since (from the lock file; `GET /api/projects` now returns `modules`, `template_set`, `outdated`, `edited`, `missing`), plus **+ New pipeline** and *Start from a repository*. **Assess** lists repositories and saved pipelines with level, score, coverage and when they were last checked; **Modernize** with score, fixes it can make in place (from a Modernize preview) and gaps that need Generate or a person; **Migrate** with the current CI system, how much of the pipeline Assess can read and the CI systems it can move to. Each has **+ Add repository** and **Check all again**; rows are checked on first visit (read-only) and results are kept in the browser tab. Opening a row goes to that repository's screen, or the saved pipeline's tab; its back link returns to the module page. Screenshots: `ui-redesign/page-*.png`.
- **2026-12-06 (owner): two groups on the home page.** **New pipeline** holds Generate; **Existing pipelines** holds Assess, Modernize and Migrate. Only the grouping changed: the four cards stay the same size (one four-column grid with a heading over each group) and each still opens its own page.
- **2026-12-06 (owner): sample existing pipelines.** Four hand-written pipelines ship with the tool in `templates/demos/` (copies of the Assess fixtures `typical-team`, `gitlab-team`, `azure-team`, `jenkins-team`; fake names): Node.js on GitHub Actions, Java on GitLab CI, Java on Azure DevOps Pipelines, Java on Jenkins. The Assess, Modernize and Migrate pages list them under *Sample pipelines to try*, folded by default (owner; opening it is remembered for the browser tab, and samples are checked only once shown) (id `demo:<id>`, `GET /api/repos` marks them `demo` with a title and what they show). The tool works on a copy in `<user cache>/gpstudio/samples/<id>`, so Modernize and Migrate apply for real without touching the shipped files or any of the person's; **Reset** (`POST /api/demos/reset`) puts a copy back. They stay off the Generate page's *Start from a repository*.
- **2026-12-06 (overnight, on the recommendations; owner asleep): shared review-and-apply built.** `web/src/ReviewApply.tsx` is the one review step for Generate, Modernize and Migrate (section 5.6): file list with status badges, Diff and Content tabs, a per-file note (Modernize shows which fixes touch the file), **Download patch** (Modernize and Migrate; all diffs as one file for `git apply` through the team's own review), the overwrite-edited choice when a file was edited by hand, and one bar with "I reviewed …" and the apply button; folders the UI may not write show the CLI command instead. Generate's steps are now Settings, Architecture, **Review and apply**, **Done** (the separate Files and Apply steps merged; writing needs the same "I reviewed the files" tick as the other modules). `Files.tsx` is gone. Server-side, the three modules still have their own apply endpoints (one apply path is not done: it is engine work, see open questions).
- **2026-12-06 (overnight): open question 2 built as recommended.** Assess remembers level, score, coverage and time per folder in `<user cache>/gpstudio/assess-summaries.json` (numbers only; standard view only, not runs with a client profile or exceptions file). `GET /api/repos` and `GET /api/projects` return them as `last_assess`; the Assess and Migrate pages show them on the next start without re-assessing. Open question 3 is covered by **Check all again** on the module pages (local workspace only; no portfolio export).
- **2026-12-06 (overnight, coordinator's call): both refactors done, no visible change.** Server: one apply gate (`server/apply.go`: review approval, read-only folders, stale preview id, one write at a time) used by Generate, Modernize and Migrate (a6fe8ce). Web: `App.tsx` split into `routes.ts`, `TopBar.tsx`, `GenerateDone.tsx` and `formTemplates.tsx`. Checked with go test, go vet and browser runs of Generate, Modernize, Migrate, samples, Back and reload. Still for the owner: open question 5 (git branch and commit on apply).
- **2026-12-07 (owner asked): run history on the Assess, Modernize and Migrate pages.** Each page has a **History** section (open by default, latest 10, "Show all"). Assess: when, folder, CI system, score, level, coverage, failing controls; repeat checks with the same result merge into one line ("checked N times"). Modernize: score before and after (a fresh check after writing), the fixes applied as control ids, the files written. Migrate: from and to CI system, score before and the plan's expected score and level, files written and files kept. Kept in `<user cache>/gpstudio/history.json` (names, numbers, control ids and file paths only; 500 runs at most), served by `GET /api/history?module=`; only runs from the UI are recorded, not CLI runs. Screenshots: `ui-redesign/history-*.png`.
