import { Fragment, useState } from "react";
import type { AvailableSection, Repo } from "./api";

interface Props {
  repos: Repo[];
  available: AvailableSection[]; // titles for CI systems and languages
  folder: string; // the workspace folder, for the empty-state hint
  perProject: boolean;
  busy: boolean;
  onStart: (r: Repo) => void; // open Generate with this repository's suggested settings
  onAssess: (r: Repo) => void; // open the Assess screen
}

/**
 * Repositories with a pipeline GP Studio did not generate (UI-2). Generate
 * stays primary: the main action starts a golden-path pipeline from the
 * repository's detected settings; Assess runs from the command line until
 * its screen lands.
 */
export default function Repos({ repos, available, folder, perProject, busy, onStart, onAssess }: Props) {
  const [open, setOpen] = useState<string>();
  const title = (section: string, id?: string) => (id ? available.find((a) => a.section === section)?.modules.find((m) => m.id === id)?.title ?? id : "");

  if (repos.length === 0) {
    return (
      <p className="muted small repos-empty">
        {perProject ? <>No other repositories in <code>{folder}</code>. </> : null}
        To list a repository here, run <code>gpstudio ui --add &lt;folder&gt;</code> (the browser cannot pick folders).
      </p>
    );
  }
  return (
    <table className="projects repos">
      <thead><tr><th>Repository</th><th>CI system</th><th>Language</th><th>Pipeline files</th><th /></tr></thead>
      <tbody>
        {repos.map((r) => (
          <Fragment key={r.id}>
            <tr>
              <td>
                <b>{r.name}</b>{r.added && <span className="tag info-tag" title="Named with gpstudio ui --add or --assess">added</span>}{r.project && <span className="tag" title="Holds GP Studio settings">GP Studio project</span>}
                <div className="muted small repo-dir" title={r.dir}>{r.dir}</div>
              </td>
              <td>{title("ci", r.ci) || <span className="muted">none found</span>}</td>
              <td>{title("language", r.language) || <span className="muted">–</span>}</td>
              <td className="muted small">{r.pipelines.length === 0 ? "none" : r.pipelines.length === 1 ? <code>{r.pipelines[0]}</code> : `${r.pipelines.length} files`}</td>
              <td className="row-actions">
                <button onClick={() => (r.ci === "github-actions" ? onAssess(r) : setOpen(open === r.id ? undefined : r.id))} aria-expanded={open === r.id} title={r.ci === "github-actions" ? "Compare this pipeline with the golden path (read only)" : undefined}>Assess</button>
                <button className="primary" onClick={() => onStart(r)} disabled={busy} title="Open Generate with the settings detected in this repository">Start golden path</button>
              </td>
            </tr>
            {open === r.id && (
              <tr className="control-more">
                <td colSpan={5}>
                  Assess reads GitHub Actions pipelines today; readers for GitLab CI, Azure DevOps and Jenkins come next.
                  {r.pipelines.length === 0 && " No pipeline files were found in this repository."}
                  {r.pipelines.length > 1 && <div className="small muted">Pipeline files: {r.pipelines.join(", ")}</div>}
                </td>
              </tr>
            )}
          </Fragment>
        ))}
      </tbody>
    </table>
  );
}
