import { useEffect, useMemo, useState } from "react";
import { forgetSummaries } from "./Home";
import { api, BROWSER_EDITION, type ChangeSet } from "./api";
import ReviewApply from "./ReviewApply";

interface Props {
  repoId: string; // an id from /api/repos; never a path
  name: string;
  dir?: string; // shown in the command-line hint for read-only folders
  onAssess?: () => void; // back to the Assess screen
  onAdopt?: () => void; // adopt the golden path instead (Generate)
}


/**
 * Modernize (UI-4): fixes for an existing pipeline as one change set. Pick the
 * controls to fix, review every diff, then apply; nothing is written before
 * that, and generated files are never touched. Folders named on the command
 * line are read-only here: the diff shows, and the CLI applies it.
 */
export default function ModernizeView({ repoId, name, dir, onAssess, onAdopt }: Props) {
  const [all, setAll] = useState<ChangeSet>(); // every fixable control, for the choice list
  const [cs, setCs] = useState<ChangeSet>(); // the change set for the chosen controls
  const [chosen, setChosen] = useState<Set<string>>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [done, setDone] = useState<string[]>();

  const load = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const x = await api.modernize(repoId);
      setAll(x);
      setCs(x);
      setChosen(new Set(fixControls(x)));
    } catch (e: any) {
      setError(String(e?.message ?? e));
    } finally {
      setBusy(false);
    }
  };
  useEffect(() => { if (!BROWSER_EDITION) load(); /* eslint-disable-next-line react-hooks/exhaustive-deps */ }, [repoId]);

  const controls = useMemo(() => (all ? fixControls(all) : []), [all]);
  const summaries = useMemo(() => {
    const m = new Map<string, string[]>();
    for (const f of all?.files ?? []) for (const x of f.fixes) m.set(x.control, [...(m.get(x.control) ?? []), `${f.path}${x.line ? `:${x.line}` : ""} ${x.summary}`]);
    return m;
  }, [all]);

  const choose = async (next: Set<string>) => {
    setChosen(next);
    if (next.size === 0) { setCs(undefined); return; }
    setBusy(true);
    setError(undefined);
    try {
      setCs(await api.modernize(repoId, [...next]));
    } catch (e: any) {
      setError(String(e?.message ?? e));
    } finally {
      setBusy(false);
    }
  };

  const apply = async () => {
    if (!cs) return;
    setBusy(true);
    setError(undefined);
    try {
      const r = await api.modernizeApply(repoId, chosen && chosen.size < controls.length ? [...chosen] : undefined, cs.id);
      forgetSummaries(repoId);
      setDone(r.written ?? []);
    } catch (e: any) {
      const msg = String(e?.message ?? e);
      setError(/since the preview/i.test(msg) ? "A file changed since the preview. The preview was refreshed: review it again before applying." : msg);
      if (/since the preview/i.test(msg)) await choose(new Set(chosen));
    } finally {
      setBusy(false);
    }
  };

  if (BROWSER_EDITION) return <section><h2>Modernize</h2><p>Modernize changes files in a repository, so it runs in the installed tool: <code>gpstudio modernize --dir &lt;repository&gt;</code>.</p></section>;

  if (done) {
    return (
      <section className="modernize" aria-label={`Modernize ${name}`}>
        <h2>Modernize {name}</h2>
        <div className="ok" role="status">✔ Wrote {done.length} file{done.length === 1 ? "" : "s"}. Nothing was committed or pushed.</div>
        <ul className="plain">{done.map((w) => <li key={w}><code>{w}</code></li>)}</ul>
        {(all?.notes?.length ?? 0) > 0 && <><h3>Before you merge</h3><ul>{all!.notes!.map((n, i) => <li key={i}>{n}</li>)}</ul></>}
        <p>Review the change with <code>git diff</code>, then open a pull request.</p>
        <div className="actions" style={{ justifyContent: "flex-start" }}>
          {onAssess && <button className="primary" onClick={onAssess}>Assess again</button>}
        </div>
      </section>
    );
  }

  return (
    <section className="modernize" aria-label={`Modernize ${name}`}>
      <div className="assess-head">
        <div>
          <p className="eyebrow">Modernize</p>
          <h2>{name}</h2>
          <p className="muted small">Fixes your pipeline in place, one reviewed change set. Nothing is written until you apply; files GP Studio generated are never touched.</p>
        </div>
        <div className="assess-stats">
          {all && <div className="stat"><b>{all.score} / 100</b><span>Score now</span></div>}
          {onAssess && <button onClick={onAssess}>Back to Assess</button>}
        </div>
      </div>
      {error && <div className="error" role="alert">{error}</div>}
      {!all ? (
        <p className="muted">{busy ? "Working out the fixes… nothing is written." : ""}</p>
      ) : controls.length === 0 ? (
        <>
          <div className="callout">No automatic fixes for this pipeline. {(all.skipped?.length ?? 0) > 0 ? "The gaps below need a GP Studio module or a change by hand." : "Assess found nothing Modernize can patch."}</div>
          <Skipped cs={all} onAdopt={onAdopt} />
        </>
      ) : (
        <div className="assess-grid">
          <div className="assess-side">
            <div className="panel-box">
              <h4>Fixes ({chosen?.size ?? 0} of {controls.length} chosen)</h4>
              <ul className="plain fix-list">
                {controls.map((c) => (
                  <li key={c}>
                    <label title={(summaries.get(c) ?? []).join("\n")}>
                      <input type="checkbox" checked={chosen?.has(c) ?? false} disabled={busy} onChange={(e) => { const n = new Set(chosen); if (e.target.checked) n.add(c); else n.delete(c); choose(n); }} />{" "}
                      <code>{c}</code> <span className="small">{summaries.get(c)?.[0]?.replace(/^\S+\s/, "")}</span>
                      {(summaries.get(c)?.length ?? 0) > 1 && <span className="muted small"> +{summaries.get(c)!.length - 1} more</span>}
                    </label>
                  </li>
                ))}
              </ul>
            </div>
            <Skipped cs={all} onAdopt={onAdopt} />
          </div>
          <div className="assess-main">
            {!cs || cs.files.length === 0 ? (
              <p className="muted">Choose at least one fix to see its changes.</p>
            ) : (
              <>
                <ReviewApply
                  key={cs.id}
                  files={cs.files.map((x) => ({
                    path: x.path, status: x.create ? "create" : "update", diff: x.diff, count: `${x.fixes.length} fix${x.fixes.length === 1 ? "" : "es"}`,
                    detail: <ul className="plain small">{x.fixes.map((fx, i) => <li key={i}><code>{fx.control}</code> {fx.line ? <span className="muted">line {fx.line}:</span> : null} {fx.summary}</li>)}</ul>,
                  }))}
                  intro={(cs.notes?.length ?? 0) > 0 && <div className="warnings">{cs.notes!.map((n, i) => <p key={i}>{n}</p>)}</div>}
                  writable={cs.writable}
                  readOnly={<>This folder was added read-only (with + Add repository or on the command line), so the UI only shows the changes. To apply them, run <code>gpstudio modernize --dir {dir ?? "<folder>"} --apply</code>, or put the repository inside the output folder.</>}
                  applyLabel={`Apply ${cs.files.length} file${cs.files.length === 1 ? "" : "s"}`}
                  busy={busy}
                  onApply={apply}
                  patchName={`${name}-modernize.patch`}
                />
              </>
            )}
          </div>
        </div>
      )}
    </section>
  );
}

function Skipped({ cs, onAdopt }: { cs: ChangeSet; onAdopt?: () => void }) {
  if (!cs.skipped?.length) return null;
  const adopt = cs.skipped.some((s) => s.kind === "adopt-module");
  return (
    <div className="panel-box">
      <h4>Not fixed automatically ({cs.skipped.length})</h4>
      <ul className="plain small">{cs.skipped.map((s) => <li key={s.control}><code>{s.control}</code> {s.title} <span className="muted">· {s.why}</span></li>)}</ul>
      {adopt && onAdopt && <button onClick={onAdopt}>Adopt the golden path in Generate</button>}
    </div>
  );
}

/** Every control a change set fixes, in id order. */
function fixControls(cs: ChangeSet): string[] {
  return [...new Set(cs.files.flatMap((f) => f.fixes.map((x) => x.control)))].sort();
}
