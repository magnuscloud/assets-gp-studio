import type { Config, SavedProject } from "./api";

interface Props {
  projects: SavedProject[];
  defaults: Config | null;
  defaultsSummary: string;
  canUseDefaults: boolean;
  where: string;
  busy: boolean;
  onNew: () => void;
  onOpen: (name: string) => void;
  onCopy: (name: string) => void;
  onClearDefaults: () => void;
}

const when = (iso?: string) => {
  if (!iso) return "";
  const d = new Date(iso);
  return isNaN(d.getTime()) || d.getFullYear() < 2000 ? "" : d.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
};

/** Start page: new project, saved projects, starting settings. */
export default function Home({ projects, defaults, defaultsSummary, canUseDefaults, where, busy, onNew, onOpen, onCopy, onClearDefaults }: Props) {
  return (
    <section className="home" aria-label="Start">
      <div className="home-hero">
        <div>
          <h2>Secure pipeline templates</h2>
          <p className="muted">
            Answer a few questions, one section at a time. Every answer has a default, so you can accept most of them. Settings are saved in {where}.
          </p>
        </div>
        <button className="primary big" onClick={onNew} disabled={busy}>+ New project</button>
      </div>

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

      <h3>Saved projects</h3>
      {projects.length === 0 ? (
        <p className="muted">None yet. Projects appear here once saved.</p>
      ) : (
        <table className="projects">
          <thead>
            <tr><th>Project</th><th>Setup</th><th>Last saved</th><th /></tr>
          </thead>
          <tbody>
            {projects.map((p) => (
              <tr key={p.name}>
                <td><button className="link strong" onClick={() => onOpen(p.name)}>{p.name || "(unnamed)"}</button></td>
                <td className="muted">{p.summary}</td>
                <td className="muted small">{when(p.updated)}</td>
                <td className="row-actions">
                  <button onClick={() => onOpen(p.name)} disabled={busy}>Open</button>
                  <button onClick={() => onCopy(p.name)} disabled={busy} title="Start a new project with these settings">Copy to new</button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}
