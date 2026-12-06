import { useEffect, useState, type FormEvent } from "react";
import { api } from "./api";

/**
 * Add repository: the person types a folder's full path (a browser cannot
 * hand a real path over), the server checks it and lists it read-only, and
 * keeps it for later runs like `gpstudio ui --add`.
 */
export function AddRepo({ onAdded, open: startOpen }: { onAdded: () => void; open: boolean }) {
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
