import { Fragment, useEffect, useState, type FormEvent } from "react";
import { api, type AvailableSection, type Repo } from "./api";

interface Props {
  repos: Repo[];
  available: AvailableSection[]; // titles for CI systems and languages
  folder: string; // the workspace folder, for the empty-state hint
  perProject: boolean;
  busy: boolean;
  onStart: (r: Repo) => void; // open Generate with this repository's suggested settings
  onModule: (m: "assess" | "modernize" | "migrate", r: Repo) => void; // open that module's screen
  onChanged?: () => void; // reload the list after Add or Remove; absent = no Add form (browser edition)
}

/**
 * Add repository: the person types a folder's full path (a browser cannot
 * hand a real path over), the server checks it and lists it read-only, and
 * keeps it for later runs like `gpstudio ui --add`.
 */
function AddRepo({ onAdded, open: startOpen }: { onAdded: () => void; open: boolean }) {
  const [open, setOpen] = useState(startOpen);
  const [path, setPath] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [note, setNote] = useState<string>();
  // Open while the list is empty; fold away once it fills (on load or after
  // the first add), unless the person is typing.
  useEffect(() => { if (!startOpen && !path && !error) setOpen(false); }, [startOpen]);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(undefined);
    setNote(undefined);
    try {
      const r = await api.addRepo(path);
      setPath("");
      setNote(`Added ${r.name}${r.pipelines.length ? "" : " (no pipeline files found in it yet)"}.`);
      onAdded();
    } catch (e: any) {
      setError(String(e?.message ?? e));
    } finally {
      setBusy(false);
    }
  };
  if (!open) return <p className="repo-add-link"><button className="link" onClick={() => setOpen(true)}>+ Add repository</button>{note && <span className="muted small"> {note}</span>}</p>;
  return (
    <form className="repo-add" onSubmit={submit} aria-label="Add repository">
      <label htmlFor="repo-path"><b>Add repository</b> <span className="muted small">the full path of a folder on this computer</span></label>
      <div className="repo-add-row">
        <input id="repo-path" type="text" value={path} onChange={(e) => setPath(e.target.value)} placeholder="/Users/you/code/orders-api  or  C:\code\orders-api  or  ~/code/orders-api" spellCheck={false} autoComplete="off" />
        <button className="primary" type="submit" disabled={busy || !path.trim()}>{busy ? "Adding…" : "Add"}</button>
        {!startOpen && <button type="button" onClick={() => { setOpen(false); setError(undefined); }}>Cancel</button>}
      </div>
      <p className="muted small">Listed read-only and kept for next time. GP Studio reads its pipeline files to assess it and preview changes; it never writes there from this page.</p>
      {error && <div className="error" role="alert">{error}</div>}
      {note && <div className="ok" role="status">{note}</div>}
    </form>
  );
}

/**
 * Repositories with a pipeline GP Studio did not generate (UI-2). Generate
 * stays primary: the main action starts a golden-path pipeline from the
 * repository's detected settings. Add repository lists another folder,
 * read-only; Remove takes it off the list.
 */
export default function Repos({ repos, available, folder, perProject, busy, onStart, onModule, onChanged }: Props) {
  const [removeError, setRemoveError] = useState<string>();
  const remove = async (r: Repo) => {
    setRemoveError(undefined);
    try {
      await api.removeRepo(r.id);
      onChanged?.();
    } catch (e: any) {
      setRemoveError(String(e?.message ?? e));
    }
  };
  const title = (section: string, id?: string) => (id ? available.find((a) => a.section === section)?.modules.find((m) => m.id === id)?.title ?? id : "");

  // One AddRepo in one place, so its state (open, typed path, error) lives
  // through the list loading or changing.
  const add = onChanged && <AddRepo onAdded={onChanged} open={repos.length === 0} />;
  if (repos.length === 0) {
    return (
      <>
        <p className="muted small repos-empty">
          {perProject ? <>No other repositories in <code>{folder}</code>. </> : null}
          {onChanged ? "Add one below to assess it, fix it in place or move it to another CI system." : <>To list a repository here, run <code>gpstudio ui --add &lt;folder&gt;</code>.</>}
        </p>
        {null /* same slot as the table branch's error, so {add} keeps its state */}
        {add}
      </>
    );
  }
  return (
    <>
    <table className="projects repos">
      <thead><tr><th>Repository</th><th>CI system</th><th>Language</th><th>Pipeline files</th><th className="row-actions">Open in</th></tr></thead>
      <tbody>
        {repos.map((r) => (
          <Fragment key={r.id}>
            <tr>
              <td>
                <b>{r.name}</b>{r.added && <span className="tag info-tag" title="Added on this page or named with gpstudio ui --add or --assess">added</span>}{r.project && <span className="tag" title="Holds GP Studio settings">GP Studio project</span>}
                <div className="muted small repo-dir" title={r.dir}>{r.dir}</div>
              </td>
              <td>{title("ci", r.ci) || <span className="muted">none found</span>}</td>
              <td>{title("language", r.language) || <span className="muted">–</span>}</td>
              <td className="muted small">{r.pipelines.length === 0 ? "none" : r.pipelines.length === 1 ? <code>{r.pipelines[0]}</code> : `${r.pipelines.length} files`}</td>
              <td className="row-actions">
                {r.added && onChanged && <button className="link" onClick={() => remove(r)} title={r.kept ? "Stop listing this folder here (the folder itself is not touched)" : "Hide it for this run (named with --assess)"}>Remove</button>}
                <button onClick={() => onModule("assess", r)} title="Compare this pipeline with the golden path (read only)">Assess</button>
                <button onClick={() => onModule("modernize", r)} title="Preview fixes in place, as one reviewed change set">Modernize</button>
                <button onClick={() => onModule("migrate", r)} title="Move this pipeline to another CI system as the golden path">Migrate</button>
                <button onClick={() => onStart(r)} disabled={busy} title="Open Generate with the settings detected in this repository">Generate</button>
              </td>
            </tr>
          </Fragment>
        ))}
      </tbody>
    </table>
    {removeError && <div className="error" role="alert">{removeError}</div>}
    {add}
    </>
  );
}
