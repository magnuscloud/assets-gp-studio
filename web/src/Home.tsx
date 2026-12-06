import { useState } from "react";
import type { AvailableSection, Config, Repo, Sample, SavedProject } from "./api";
import Repos from "./Repos";
import NewPipeline from "./NewPipeline";
import { MODULES, type Module } from "./Modules";

interface Props {
  name: string; // product name, from the server (kept in one place)
  samples: Sample[]; // starter samples, from the template catalog
  available: AvailableSection[]; // catalog modules, for the sample filters and repository list
  repos: Repo[]; // repositories with pipelines GP Studio did not generate
  perProject: boolean;
  onFromRepo: (r: Repo) => void;
  onRepoModule: (m: Exclude<Module, "generate">, r: Repo) => void; // open Assess, Modernize or Migrate on a repository
  onProjectModule: (m: Exclude<Module, "generate">, name: string) => void; // open a saved pipeline on that tab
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

const when = (iso?: string) => {
  if (!iso) return "";
  const d = new Date(iso);
  return isNaN(d.getTime()) || d.getFullYear() < 2000 ? "" : d.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
};

const ACTION: Record<Exclude<Module, "generate">, string> = { assess: "Assess", modernize: "Fix in place", migrate: "Move" };

/**
 * Start page. The four modules are equally important (owner decision,
 * docs/design/ui-redesign.md section 12): one card each, side by side, each
 * with its purpose and its main action. Below them, what the modules work on:
 * My pipelines (GP Studio projects) and Repositories (pipelines from
 * elsewhere). The guide is its own page.
 */
export default function Home({ name, samples, available, repos, perProject, onFromRepo, onRepoModule, onProjectModule, onReposChanged, onSample, projects, defaults, defaultsSummary, canUseDefaults, where, folder, busy, onNew, onOpen, onCopy, onDelete, deleted, onUndo, onClearDefaults, onGuide }: Props) {
  // "+ New pipeline" asks: start blank or from a sample (with filters).
  const [choosing, setChoosing] = useState(false);
  const [picked, setPicked] = useState<Record<string, string>>({});
  const named = projects.filter((p) => p.name);
  const go = (m: Exclude<Module, "generate">) => {
    const v = picked[m] ?? "";
    if (v.startsWith("p:")) onProjectModule(m, v.slice(2));
    else {
      const r = repos.find((x) => x.id === v.slice(2));
      if (r) onRepoModule(m, r);
    }
  };
  const toRepos = () => document.getElementById("repositories")?.scrollIntoView({ behavior: "smooth" });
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

      <div className="module-cards" role="list">
        {MODULES.map((m, i) => (
          <div key={m.id} className={`module-card mc-${m.id}`} role="listitem">
            <p className="mc-step">{i + 1}</p>
            <h3>{m.title}</h3>
            <p className="mc-purpose">{m.purpose}{m.id === "generate" && samples.length > 0 && <span className="muted"> Blank, or from {samples.length} starter samples.</span>}</p>
            <div className="mc-action">
              {m.id === "generate" ? (
                <>
                  <button className="primary" onClick={() => setChoosing(true)} disabled={busy || choosing}>+ New pipeline</button>
                </>
              ) : repos.length + named.length === 0 ? (
                <>
                  <button className="primary" onClick={toRepos}>+ Add repository</button>
                </>
              ) : (
                <>
                  <select aria-label={`${m.title}: choose a pipeline`} value={picked[m.id] ?? ""} onChange={(e) => setPicked({ ...picked, [m.id]: e.target.value })}>
                    <option value="">Choose a pipeline…</option>
                    {repos.length > 0 && <optgroup label="Repositories">{repos.map((r) => <option key={r.id} value={`r:${r.id}`}>{r.name}</option>)}</optgroup>}
                    {named.length > 0 && <optgroup label="My pipelines">{named.map((p) => <option key={p.name} value={`p:${p.name}`}>{p.name}</option>)}</optgroup>}
                  </select>
                  <button className="primary" disabled={busy || !picked[m.id]} onClick={() => go(m.id as Exclude<Module, "generate">)}>{ACTION[m.id as Exclude<Module, "generate">]}</button>
                </>
              )}
            </div>
            <p className="mc-cli small" title={`Also in the command line: ${m.cli}`}><code>{m.cli}</code></p>
          </div>
        ))}
      </div>
      <p className="muted small mc-flow">Assess finds the gaps · Modernize fixes them in place · Migrate moves to another CI system · Generate starts new pipelines on the golden path. Settings are saved in {where}.</p>

      {choosing && (
        <NewPipeline samples={samples} available={available} busy={busy} onBlank={onNew} onSample={onSample} onClose={() => setChoosing(false)} />
      )}

      {canUseDefaults && (
        <div className="defaults-note">
          {defaults ? (
            <>
              <b>New projects start from your starting settings</b>
              {defaultsSummary && <> ({defaultsSummary})</>}. Change them from the Review page of any project.{" "}
              <button className="link" onClick={onClearDefaults} disabled={busy}>Go back to built-in defaults</button>
            </>
          ) : (
            <>
              <b>Tip:</b> after setting up one project, choose <i>Use as starting settings</i> on its Review page. New projects then start with
              the same CI, cloud, registry, mirror and security choices, so you only fill in what differs.
            </>
          )}
        </div>
      )}

      <div className="projects-head">
        <h3>My pipelines{projects.length > 0 && <span className="muted"> ({projects.length})</span>}</h3>
        <span className="muted small">Pipelines GP Studio generated. Open one to edit it or to use any module on it.</span>
      </div>
      {deleted && (
        <div className="deleted-note" role="status">
          Deleted <b>{deleted.name}</b>.{deleted.movedTo && <> Its folder was moved to <code>{deleted.movedTo}</code>.</>}{" "}
          <button className="link" onClick={onUndo} disabled={busy}>Undo</button>
        </div>
      )}
      {projects.length === 0 ? (
        <p className="muted">
          No projects yet in <code>{folder}</code>. Projects appear here once saved. If you created projects elsewhere, start the tool from the
          folder that contains their <code>output</code> folder.
        </p>
      ) : (
        <table className="projects">
          <thead>
            <tr><th>Project</th><th>Setup</th><th>Last changed</th><th /></tr>
          </thead>
          <tbody>
            {projects.map((p) => (
              <tr key={p.name} className="clickable" onClick={() => !busy && onOpen(p.name)} title="Open to view and edit">
                <td>
                  <button className="link strong" onClick={(e) => { e.stopPropagation(); onOpen(p.name); }}>{p.name || "(unnamed)"}</button>
                  {p.no_settings && <span className="tag" title="Generated by an older version without a settings file. Opening it recovers the main choices.">settings not saved</span>}
                </td>
                <td className="muted">{p.summary}</td>
                <td className="muted small">{when(p.updated)}</td>
                <td className="row-actions">
                  <button onClick={(e) => { e.stopPropagation(); onOpen(p.name); }} disabled={busy}>Edit</button>
                  <button onClick={(e) => { e.stopPropagation(); onCopy(p.name); }} disabled={busy} title="Start a new project with these settings">Copy to new</button>
                  {onDelete && (
                    <button className="danger" onClick={(e) => { e.stopPropagation(); onDelete(p.name); }} disabled={busy} title="Remove this project from the list (can be undone)">Delete</button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {projects.length > 0 && <p className="muted small">Folder: <code>{folder}</code></p>}

      <div className="projects-head" id="repositories">
        <h3>Repositories{repos.length > 0 && <span className="muted"> ({repos.length})</span>}</h3>
        <span className="muted small">Pipelines GP Studio did not generate. Assess, fix in place, move to another CI system, or start a golden-path pipeline from one.</span>
      </div>
      <Repos repos={repos} available={available} folder={folder} perProject={perProject} busy={busy} onStart={onFromRepo} onModule={onRepoModule} onChanged={onReposChanged} />
    </section>
  );
}
