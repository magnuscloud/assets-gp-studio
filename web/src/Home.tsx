import { useEffect, useState } from "react";
import { api, type AssessReport, type AssessSummary, type AvailableSection, type ChangeSet, type Config, type Repo, type Sample, type SavedProject } from "./api";
import { AddRepo } from "./Repos";
import NewPipeline from "./NewPipeline";
import SampleTable, { facetCols, hasTableQuery, verifyCol, type Col } from "./SampleTable";
import History from "./History";
import { MODULES, type Module } from "./Modules";

type RepoModule = Exclude<Module, "generate">;

interface Props {
  page: "home" | Module; // the start page, or one module's page (#/generate, #/assess, ...)
  onPage: (p: "home" | Module) => void;
  name: string; // product name, from the server (kept in one place)
  samples: Sample[]; // starter samples, from the template catalog
  available: AvailableSection[]; // catalog modules: titles for CI systems, languages, filters
  templateSet: string;
  repos: Repo[]; // repositories with pipelines GP Studio did not generate
  perProject: boolean;
  onFromRepo: (r: Repo) => void; // Generate from a repository's detected settings
  onRepoModule: (m: RepoModule, r: Repo, to?: string) => void; // open Assess, Modernize or Migrate on a repository (Migrate: to that CI system)
  onProjectModule: (m: RepoModule, name: string) => void; // open a saved pipeline on that tab
  onReposChanged?: () => void; // after Add repository or Remove (absent in the browser edition)
  onSample: (s: Sample) => void;
  projects: SavedProject[];
  defaults: Config | null;
  defaultsSummary: string;
  canUseDefaults: boolean;
  where: string;
  folder: string;
  busy: boolean;
  onNew: () => void;
  onOpen: (name: string) => void;
  onCopy: (name: string) => void;
  onDelete?: (name: string) => void; // absent when deleting is not offered
  deleted?: { name: string; movedTo: string };
  onUndo: () => void;
  onClearDefaults: () => void;
  onGuide: () => void;
}

const when = (iso?: string | number) => {
  if (!iso) return "";
  const d = new Date(iso);
  return isNaN(d.getTime()) || d.getFullYear() < 2000 ? "" : d.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
};

/** A row on the Assess, Modernize and Migrate pages: a repository or a saved pipeline. */
interface Row { id: string; name: string; dir: string; ci?: string; kind: "repo" | "project" | "demo"; repo?: Repo; last?: AssessSummary }

/** What a module page shows for one row; kept in this browser tab so "last run" survives moving between pages. */
interface Summary { at: number; error?: string; level?: number; level_title?: string; score?: number; coverage?: number; fixes?: number; files?: number; skipped?: number }
const CACHE = "gpstudio-summaries";
const loadCache = (): Record<string, Summary> => { try { return JSON.parse(sessionStorage.getItem(CACHE) ?? "{}"); } catch { return {}; } };
const saveCache = (c: Record<string, Summary>) => sessionStorage.setItem(CACHE, JSON.stringify(c));
// Keyed by id and folder: ids are per server run, so a restart may give an id to another folder.
const key = (m: RepoModule, r: Row) => `${m === "modernize" ? "modernize" : "assess"}:${r.id}@${r.dir}`;

/**
 * Drops what the module pages remember for one repository or pipeline, so the
 * next visit shows fresh numbers. Call it after anything that may change them:
 * an Assess run (the server then remembers the new numbers) or a write.
 */
export const forgetSummaries = (id: string) => {
  const c = loadCache();
  for (const k of Object.keys(c)) if (k.slice(k.indexOf(":") + 1).startsWith(`${id}@`)) delete c[k];
  saveCache(c);
};

const LEVEL_CLASS = ["r-fail", "r-partial", "r-pass", "r-pass"];

/**
 * Start page and the four module pages. The modules are equally important
 * (owner decision, docs/design/ui-redesign.md section 12): the start page is
 * four equal cards, and each card opens its module's own page, which lists
 * what that module works on with the details it needs, and how to add more.
 */
export default function Home(props: Props) {
  const { page } = props;
  if (page === "home") return <Start {...props} />;
  if (page === "generate") return <GeneratePage {...props} />;
  return <RepoModulePage {...props} module={page} />;
}

function Start({ name, repos: all, projects, samples, onPage, onGuide, where }: Props) {
  const repos = all.filter((r) => !r.demo);
  const demos = all.length - repos.length;
  const existing = `${repos.length} repositor${repos.length === 1 ? "y" : "ies"} · ${projects.length} pipeline${projects.length === 1 ? "" : "s"}${demos ? ` · ${demos} samples` : ""}`;
  const count: Record<Module, string> = {
    generate: `${projects.length} pipeline${projects.length === 1 ? "" : "s"} · ${samples.length} starter samples`,
    assess: existing,
    modernize: existing,
    migrate: existing,
  };
  const card = (m: (typeof MODULES)[number]) => (
    <button key={m.id} className={`module-card mc-${m.id}`} role="listitem" onClick={() => onPage(m.id)} aria-label={`Open ${m.title}`}>
      <span className="mc-title">{m.title}</span>
      <span className="mc-purpose">{m.purpose}</span>
      <span className="mc-count muted small">{count[m.id]}</span>
      <span className="mc-open">Open {m.title} →</span>
    </button>
  );
  return (
    <section className="home" aria-label="Start">
      <div className="home-intro">
        <h2>{name}: four modules, one golden path</h2>
        <p className="muted">
          Secure CI/CD with security built in: scans, quality gates, SBOM, signing and least-privilege cloud access. Start new pipelines,
          check and fix the ones you have, or move them to another CI system. Nothing leaves this machine.{" "}
          <button className="link" onClick={onGuide}>How it works</button>
        </p>
      </div>
      {/* Two groups: a new pipeline (Generate) and existing pipelines (Assess,
          Modernize, Migrate). One four-column grid, so every card is the same size. */}
      <div className="module-cards grouped">
        <div className="mg-head mg-new"><h3>New pipeline</h3><span className="muted small">Start from the golden path</span></div>
        <div className="mg-head mg-existing"><h3>Existing pipelines</h3><span className="muted small">Check, fix or move a pipeline you already have</span></div>
        <div className="mg-cards mg-new" role="list" aria-label="New pipeline">{MODULES.filter((m) => m.id === "generate").map(card)}</div>
        <div className="mg-cards mg-existing" role="list" aria-label="Existing pipelines">{MODULES.filter((m) => m.id !== "generate").map(card)}</div>
      </div>
      <p className="muted small mc-flow">Assess finds the gaps · Modernize fixes them in place · Migrate moves to another CI system · Generate starts new pipelines on the golden path. Settings are saved in {where}.</p>
    </section>
  );
}

function PageHead({ module, onPage, children }: { module: Module; onPage: Props["onPage"]; children?: React.ReactNode }) {
  const m = MODULES.find((x) => x.id === module)!;
  return (
    <div className="mp-head">
      <div>
        <button className="link back-link" onClick={() => onPage("home")}>← Home</button>
        <h2>{m.title}</h2>
        <p className="muted">{m.purpose} <span className="small">Also in the command line: <code>{m.cli}</code></span></p>
      </div>
      <div className="mp-actions">{children}</div>
    </div>
  );
}

function GeneratePage({ samples, available, templateSet, repos, projects, defaults, defaultsSummary, canUseDefaults, folder, busy, onNew, onSample, onOpen, onCopy, onDelete, deleted, onUndo, onClearDefaults, onFromRepo, onPage }: Props) {
  // "+ New pipeline" asks: start blank or from a sample (with filters).
  const [choosing, setChoosing] = useState(sessionStorage.getItem("gpstudio-choose") === "1" || hasTableQuery());
  useEffect(() => sessionStorage.removeItem("gpstudio-choose"), []);
  const status = (p: SavedProject) => {
    if (p.no_settings) return <span className="res r-partial" title="Generated by an older version without a settings file. Opening it recovers the main choices.">settings not saved</span>;
    if (!p.template_set) return <span className="res r-unknown" title="Settings saved, files not written yet">not applied</span>;
    const bits = [];
    if (p.edited?.length) bits.push(<span key="e" className="res r-partial" title={p.edited.join("\n")}>{p.edited.length} edited by hand</span>);
    if (p.missing?.length) bits.push(<span key="m" className="res r-fail" title={p.missing.join("\n")}>{p.missing.length} deleted</span>);
    return bits.length ? <>{bits}</> : <span className="res r-pass">up to date</span>;
  };
  return (
    <section className="home module-page" aria-label="Generate">
      <PageHead module="generate" onPage={onPage}>
        <button className="primary big" onClick={() => setChoosing(true)} disabled={busy || choosing}>+ New pipeline</button>
      </PageHead>
      {choosing && <NewPipeline samples={samples} available={available} busy={busy} onBlank={onNew} onSample={onSample} onClose={() => setChoosing(false)} />}

      {canUseDefaults && (
        <div className="defaults-note">
          {defaults ? (
            <>
              <b>New pipelines start from your starting settings</b>
              {defaultsSummary && <> ({defaultsSummary})</>}. Change them from the Review page of any pipeline.{" "}
              <button className="link" onClick={onClearDefaults} disabled={busy}>Go back to built-in defaults</button>
            </>
          ) : (
            <><b>Tip:</b> after setting up one pipeline, choose <i>Use as starting settings</i> on its Review page. New pipelines then start with the same CI, cloud, registry, mirror and security choices.</>
          )}
        </div>
      )}

      <div className="projects-head">
        <h3>My pipelines{projects.length > 0 && <span className="muted"> ({projects.length})</span>}</h3>
        <span className="muted small">Pipelines GP Studio generated, in <code>{folder}</code>. Open one to edit it; changes are saved as you make them.</span>
      </div>
      {deleted && (
        <div className="deleted-note" role="status">
          Deleted <b>{deleted.name}</b>.{deleted.movedTo && <> Its folder was moved to <code>{deleted.movedTo}</code>.</>}{" "}
          <button className="link" onClick={onUndo} disabled={busy}>Undo</button>
        </div>
      )}
      {projects.length === 0 ? (
        <p className="muted">No pipelines yet. Press <b>+ New pipeline</b> to start one, blank or from a starter sample, or start from a repository below.</p>
      ) : (
        <table className="projects mp-table">
          <thead><tr><th>Pipeline</th><th>CI system</th><th>Language</th><th>Cloud · registry</th><th>Deploy</th><th>Templates</th><th>Files</th><th>Last changed</th><th /></tr></thead>
          <tbody>
            {projects.map((p) => (
              <tr key={p.name} className="clickable" onClick={() => !busy && onOpen(p.name)} title="Open to view and edit">
                <td><button className="link strong" onClick={(e) => { e.stopPropagation(); onOpen(p.name); }}>{p.name || "(unnamed)"}</button></td>
                <td>{p.modules?.ci ?? <span className="muted">–</span>}</td>
                <td>{p.modules?.language ?? <span className="muted">–</span>}</td>
                <td className="small">{[p.modules?.cloud, p.modules?.registry].filter(Boolean).join(" · ") || <span className="muted">–</span>}</td>
                <td>{p.modules?.deploy ?? <span className="muted">none</span>}</td>
                <td className="small">{p.template_set ? <>{p.template_set}{p.outdated && <div><span className="res r-partial" title={`This tool has templates ${templateSet}. Open the pipeline and apply to update, or run gpstudio upgrade.`}>update to {templateSet}</span></div>}</> : <span className="muted">–</span>}</td>
                <td>{status(p)}</td>
                <td className="muted small">{when(p.updated)}</td>
                <td className="row-actions">
                  <button onClick={(e) => { e.stopPropagation(); onOpen(p.name); }} disabled={busy}>Open</button>
                  <button onClick={(e) => { e.stopPropagation(); onCopy(p.name); }} disabled={busy} title="Start a new pipeline with these settings">Copy to new</button>
                  {onDelete && <button className="danger" onClick={(e) => { e.stopPropagation(); onDelete(p.name); }} disabled={busy} title="Remove this pipeline from the list (can be undone)">Delete</button>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      {repos.some((r) => !r.demo) && (
        <>
          <div className="projects-head">
            <h3>Start from a repository</h3>
            <span className="muted small">Opens Generate with the settings detected in the repository's current pipeline.</span>
          </div>
          <table className="projects mp-table">
            <thead><tr><th>Repository</th><th>CI system</th><th>Language</th><th /></tr></thead>
            <tbody>
              {repos.filter((r) => !r.demo).map((r) => (
                <tr key={r.id}>
                  <td><b>{r.name}</b><div className="muted small repo-dir">{r.dir}</div></td>
                  <td>{title(available, "ci", r.ci) || <span className="muted">none found</span>}</td>
                  <td>{title(available, "language", r.language) || <span className="muted">–</span>}</td>
                  <td className="row-actions"><button onClick={() => onFromRepo(r)} disabled={busy}>Start golden path</button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </>
      )}
    </section>
  );
}

const title = (available: AvailableSection[], section: string, id?: string) =>
  id ? available.find((a) => a.section === section)?.modules.find((m) => m.id === id)?.title ?? id : "";

const COPY: Record<RepoModule, { action: string; empty: string; sample: string }> = {
  assess: { action: "Assess", empty: "Add a repository to see its level, score and gaps.", sample: "Assess one to see its level, score and every gap with its file and line." },
  modernize: { action: "Fix", empty: "Add a repository to see what Modernize can fix in place.", sample: "Fix one to preview the patch and apply it." },
  migrate: { action: "Move", empty: "Add a repository to move its pipeline to another CI system.", sample: "Move one to see the job mapping and the new pipeline's files." },
};

function RepoModulePage({ module, available, repos, projects, busy, onRepoModule, onProjectModule, onReposChanged, onPage }: Props & { module: RepoModule }) {
  const ci = available.find((a) => a.section === "ci")?.modules ?? [];
  const rows: Row[] = [
    ...repos.map((r): Row => ({ id: r.id, name: r.name, dir: r.dir, ci: r.ci, kind: r.demo ? "demo" : "repo", repo: r, last: r.last_assess })),
    ...projects.filter((p) => p.name).map((p): Row => ({ id: `project:${p.name}`, name: p.name, dir: p.dir, ci: ci.find((m) => m.title === p.modules?.ci)?.id, kind: "project", last: p.last_assess })),
  ];
  const mine = rows.filter((r) => r.kind !== "demo");
  const samples = rows.filter((r) => r.kind === "demo");
  // Samples are folded by default (owner); opening them is remembered for this browser tab.
  const [showSamples, setShowSamples] = useState(sessionStorage.getItem("gpstudio-show-samples") === "1" || hasTableQuery());
  const toggleSamples = (open: boolean) => { setShowSamples(open); sessionStorage.setItem("gpstudio-show-samples", open ? "1" : "0"); };
  const [sums, setSums] = useState<Record<string, Summary>>(loadCache);
  const [running, setRunning] = useState<Set<string>>(new Set());
  const [adding, setAdding] = useState(false);

  const run = async (r: Row) => {
    setRunning((s) => new Set(s).add(r.id));
    let sum: Summary;
    try {
      if (module === "modernize") {
        const cs: ChangeSet = await api.modernize(r.id);
        sum = { at: Date.now(), score: cs.score, fixes: cs.files.reduce((n, f) => n + f.fixes.length, 0), files: cs.files.length, skipped: cs.skipped.length };
      } else {
        const a: AssessReport = await api.assess(r.id);
        sum = { at: Date.now(), level: a.level, level_title: a.level_title, score: a.score, coverage: a.coverage };
      }
    } catch (e: any) {
      sum = { at: Date.now(), error: String(e?.message ?? e) };
    }
    const next = { ...loadCache(), [key(module, r)]: sum };
    saveCache(next);
    setSums(next);
    setRunning((s) => { const n = new Set(s); n.delete(r.id); return n; });
  };
  // Fill in rows never checked in this browser tab. Assess and Modernize only read.
  const ids = rows.map((r) => r.id).join("|");
  // What the tool remembers from earlier runs (Assess numbers only), used when this tab has not checked a row yet.
  const remembered = (r: Row): Summary | undefined =>
    module !== "modernize" && r.last ? { at: Date.parse(r.last.at), level: r.last.level, level_title: r.last.level_title, score: r.last.score, coverage: r.last.coverage } : undefined;
  // Check rows nothing is known about yet; samples only once they are shown.
  useEffect(() => { rows.filter((r) => (r.kind !== "demo" || (showSamples && module !== "migrate")) && !loadCache()[key(module, r)] && !remembered(r)).forEach(run); }, [module, ids, showSamples]); // eslint-disable-line react-hooks/exhaustive-deps

  const open = (r: Row, to?: string) => (r.kind !== "project" && r.repo ? onRepoModule(module, r.repo, to) : onProjectModule(module, r.name));
  const reset = async (r: Row) => {
    await api.resetDemo(r.id).catch(() => {});
    const c = loadCache();
    delete c[key("assess", r)];
    delete c[key("modernize", r)];
    saveCache(c);
    await run(r);
    onReposChanged?.();
  };
  const cell = (r: Row) => sums[key(module, r)] ?? remembered(r);
  const pending = (r: Row) => running.has(r.id) && !cell(r);
  const err = (s?: Summary) => s?.error && <span className="muted small" title={s.error}>{/no pipeline|nothing to/i.test(s.error) ? "no pipeline found" : "could not read"}</span>;

  const table = (list: Row[]) => (
        <table className="projects mp-table">
          <thead>
            <tr>
              <th>Repository or pipeline</th>
              <th>{module === "migrate" ? "Current CI" : "CI system"}</th>
              {module === "assess" && <><th>Level</th><th>Score</th><th>Coverage</th></>}
              {module === "modernize" && <><th>Score now</th><th>Fixable in place</th><th>Needs Generate or a person</th></>}
              {module === "migrate" && <><th>Readable</th><th>Can move to</th></>}
              <th>Last checked</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {list.map((r) => {
              const s = cell(r);
              const dash = pending(r) ? <span className="muted small">checking…</span> : err(s) || <span className="muted">–</span>;
              const ok = s && !s.error;
              return (
                <tr key={r.id}>
                  <td>
                    <b>{r.kind === "demo" ? r.repo?.title : r.name}</b>
                    {r.kind === "project" ? <span className="tag" title="Generated by GP Studio">GP Studio pipeline</span> : r.kind === "demo" ? <span className="tag sample-tag" title={`A sample shipped with the tool. You work on a copy in ${r.dir}; Reset puts it back.`}>sample</span> : r.repo?.added ? <span className="tag info-tag">added</span> : null}
                    {r.kind === "demo" ? <div className="muted small demo-about">{r.repo?.about}</div> : <div className="muted small repo-dir" title={r.dir}>{r.dir}</div>}
                  </td>
                  <td>{title(available, "ci", r.ci) || <span className="muted">none found</span>}</td>
                  {module === "assess" && (ok ? <>
                    <td><span className={`res ${LEVEL_CLASS[s!.level ?? 0]}`}>{s!.level_title}</span></td>
                    <td><b>{s!.score}</b><span className="muted small"> / 100</span></td>
                    <td>{s!.coverage}%</td>
                  </> : <><td>{dash}</td><td /><td /></>)}
                  {module === "modernize" && (ok ? <>
                    <td><b>{s!.score}</b><span className="muted small"> / 100</span></td>
                    <td>{s!.fixes ? <><b>{s!.fixes}</b> fix{s!.fixes === 1 ? "" : "es"} <span className="muted small">in {s!.files} file{s!.files === 1 ? "" : "s"}</span></> : <span className="muted">none</span>}</td>
                    <td>{s!.skipped ? s!.skipped : <span className="muted">none</span>}</td>
                  </> : <><td>{dash}</td><td /><td /></>)}
                  {module === "migrate" && <>
                    <td>{ok ? `${s!.coverage}%` : dash}</td>
                    <td className="small">{ci.filter((m) => m.id !== r.ci).map((m) => <span key={m.id} className="chip">{m.title}</span>)}</td>
                  </>}
                  <td className="muted small">{s ? when(s.at) : ""}</td>
                  <td className="row-actions">
                    <button className="primary" onClick={() => open(r)} disabled={busy}>{COPY[module].action}</button>
                    {r.kind === "demo" && <button className="link" onClick={() => reset(r)} disabled={running.has(r.id)} title="Put the sample back as shipped, undoing what Modernize or Migrate wrote to it">Reset</button>}
                    {r.kind === "repo" && r.repo?.added && onReposChanged && (
                      <button className="link" onClick={() => api.removeRepo(r.id).then(onReposChanged, () => onReposChanged())} title="Stop listing this folder (the folder itself is not touched)">Remove</button>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
  );
  // Sample pipelines: the shared sample table. Migrate lists each sample once per CI system it can move to.
  interface SRow { r: Row; to?: string }
  const sRows: SRow[] = module === "migrate"
    ? samples.flatMap((r) => ci.filter((m) => m.id !== r.ci).map((m) => ({ r, to: m.id })))
    : samples.map((r) => ({ r }));
  const facets = facetCols<SRow>((x) => x.r.repo?.facets, module === "migrate" ? "Current CI" : "CI system");
  const num = (x: SRow) => { const s = cell(x.r); return s && !s.error ? s : undefined; };
  const extra: Col<SRow>[] = module === "assess" ? [
    { key: "level", label: "Level", filter: true, values: (x) => (num(x)?.level_title ? [num(x)!.level_title!] : []), rank: (x) => num(x)?.level ?? -1,
      render: (x) => (num(x) ? <span className={`res ${LEVEL_CLASS[num(x)!.level ?? 0]}`}>{num(x)!.level_title}</span> : pending(x.r) ? <span className="muted small">checking…</span> : err(cell(x.r)) || <span className="muted">–</span>) },
    { key: "score", label: "Score", values: (x) => (num(x) ? [String(num(x)!.score)] : []), rank: (x) => num(x)?.score ?? -1,
      render: (x) => (num(x) ? <><b>{num(x)!.score}</b><span className="muted small"> / 100</span></> : <span className="muted">–</span>) },
  ] : module === "modernize" ? [
    { key: "fixes", label: "Fixable in place", values: (x) => (num(x) ? [String(num(x)!.fixes ?? 0)] : []), rank: (x) => num(x)?.fixes ?? -1,
      render: (x) => (num(x) ? (num(x)!.fixes ? <><b>{num(x)!.fixes}</b> fix{num(x)!.fixes === 1 ? "" : "es"} <span className="muted small">in {num(x)!.files} file{num(x)!.files === 1 ? "" : "s"}</span></> : <span className="muted">none</span>) : pending(x.r) ? <span className="muted small">checking…</span> : err(cell(x.r)) || <span className="muted">–</span>) },
    verifyCol<SRow>((x) => x.r.repo?.badges?.modernize, "modernize"),
  ] : [verifyCol<SRow>((x) => (x.to ? x.r.repo?.badges?.migrate[x.to] : undefined), "migrate")];
  const sCols: Col<SRow>[] = module === "migrate"
    ? [facets[0], { key: "to", label: "Target CI", filter: true, values: (x) => [title(available, "ci", x.to)], render: (x) => <span className="chip">{title(available, "ci", x.to)}</span> }, ...facets.slice(1), ...extra]
    : [...facets, ...extra];
  const sampleTable = (
    <SampleTable<SRow> label="Sample pipelines" rows={sRows} rowKey={(x) => `${x.r.id}>${x.to ?? ""}`} title={(x) => x.r.repo?.title ?? x.r.name} about={(x) => x.r.repo?.about ?? ""}
      cols={sCols} defaultSort={module === "assess" ? undefined : "verified"} busy={busy} onOpen={(x) => open(x.r, x.to)}
      actions={(x) => <>
        <button className="primary" onClick={() => open(x.r, x.to)} disabled={busy}>{COPY[module].action}</button>
        <button className="link" onClick={() => reset(x.r)} disabled={running.has(x.r.id)} title="Put the sample back as shipped, undoing what Modernize or Migrate wrote to it">Reset</button>
      </>} />
  );
  return (
    <section className="home module-page" aria-label={MODULES.find((m) => m.id === module)!.title}>
      <PageHead module={module} onPage={onPage}>
        {onReposChanged && <button className="primary big" onClick={() => setAdding(true)} disabled={adding}>+ Add repository</button>}
        {rows.length > 0 && <button onClick={() => rows.filter((r) => showSamples || r.kind !== "demo").forEach(run)} disabled={running.size > 0}>{running.size ? "Checking…" : "Check all again"}</button>}
      </PageHead>
      {adding && onReposChanged && (
        <div className="mp-add">
          <AddRepo onAdded={onReposChanged} open />
          <button className="link" onClick={() => setAdding(false)}>Close</button>
        </div>
      )}

      {mine.length === 0 ? (
        <p className="muted">{COPY[module].empty} {onReposChanged ? "Press + Add repository and type the folder's full path." : <>Run <code>gpstudio ui --add &lt;folder&gt;</code>.</>}{samples.length > 0 && " Or open the samples below to try it."}</p>
      ) : table(mine)}
      {samples.length > 0 && (
        <>
          <div className="projects-head">
            <h3>
              <button className="link fold" aria-expanded={showSamples} onClick={() => toggleSamples(!showSamples)}>
                {showSamples ? "▾" : "▸"} Sample pipelines to try <span className="muted">({samples.length})</span>
              </button>
            </h3>
            <span className="muted small">Typical hand-written pipelines on each CI system (fake names), shipped with the tool. {COPY[module].sample} You work on a copy, so nothing of yours changes; Reset puts a sample back.</span>
          </div>
          {showSamples && sampleTable}
        </>
      )}
      <History module={module} available={available} refresh={running.size} canOpen={(id) => rows.some((r) => r.id === id)} onOpen={(id) => { const r = rows.find((x) => x.id === id); if (r) open(r); }} />
      <p className="muted small">Checking only reads files: nothing is run, sent or changed. Assess results and the history are remembered (names, numbers and file paths only, in your user cache folder) so the next start shows them.</p>
    </section>
  );
}
