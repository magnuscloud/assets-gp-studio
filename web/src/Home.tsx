import { useState } from "react";
import type { AvailableSection, Config, FeatureCard, Sample, SavedProject, Tip } from "./api";
import About from "./About";

interface Props {
  name: string; // product name, from the server (kept in one place)
  available: AvailableSection[]; // modules in the template catalog
  features: FeatureCard[]; // what pipelines get, from the template catalog
  tips: Tip[]; // usage tips, from the template catalog
  steps: Tip[]; // "How it works", from the template catalog
  comingNext: string[]; // roadmap still to come, from the template catalog
  samples: Sample[]; // starter samples, from the template catalog
  onSample: (s: Sample) => void;
  fill: Record<string, string>; // values for {placeholders} in steps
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
}

const when = (iso?: string) => {
  if (!iso) return "";
  const d = new Date(iso);
  return isNaN(d.getTime()) || d.getFullYear() < 2000 ? "" : d.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
};

/** Start page: new project, saved projects, starting settings. */
export default function Home({ name, available, features, tips, steps, fill, comingNext, samples, onSample, projects, defaults, defaultsSummary, canUseDefaults, where, folder, busy, onNew, onOpen, onCopy, onDelete, deleted, onUndo, onClearDefaults }: Props) {
  // The guide starts folded; the user opens it when they want it.
  const [aboutOpen, setAboutOpen] = useState(false);

  return (
    <section className="home" aria-label="Start">
      <div className="home-hero">
        <div>
          <p className="eyebrow">DevSecOps golden-path templates</p>
          <h2>Secure CI/CD pipelines, the same way for every team</h2>
          <p className="muted">
            {name} generates ready-to-review pipeline files with security built in: secret, code, dependency and image scans, quality
            gates, SBOM, image signing and least-privilege cloud access. Answer a few questions, one section at a time; every answer has a
            secure default. Settings are saved in {where}.
          </p>
        </div>
        <button className="primary big" onClick={onNew} disabled={busy}>+ New project</button>
      </div>

      <About name={name} available={available} features={features} tips={tips} steps={steps} fill={fill} comingNext={comingNext} open={aboutOpen} onToggle={setAboutOpen} />

      {canUseDefaults && (defaults || !aboutOpen) && (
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
        <h3>My projects{projects.length > 0 && <span className="muted"> ({projects.length})</span>}</h3>
        <span className="muted small">Click a project to view and edit its settings. Changes are saved as you make them.</span>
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

      {samples.length > 0 && (
        <div className="samples">
          <div className="projects-head">
            <h3>Starter samples</h3>
            <span className="muted small">Ready-made settings with example values. Open one to see every choice and preview the pipeline; nothing is saved until you press Save.</span>
          </div>
          <div className="sample-grid">
            {samples.map((s) => (
              <div key={s.id} className="sample">
                <h4>{s.title}</h4>
                <p className="sample-setup">{s.summary}</p>
                <p>{s.text}</p>
                <button onClick={() => onSample(s)} disabled={busy}>Open sample</button>
              </div>
            ))}
          </div>
        </div>
      )}
    </section>
  );
}
