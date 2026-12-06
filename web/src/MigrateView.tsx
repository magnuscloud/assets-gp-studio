import { useEffect, useState } from "react";
import { api, BROWSER_EDITION, type AvailableSection, type Config, type MigratePlan } from "./api";

interface Props {
  repoId: string; // an id from /api/repos; never a path
  name: string;
  dir?: string; // for the command-line hint on read-only folders
  from?: string; // the CI system detected, if known (its button is left out)
  available: AvailableSection[]; // CI system titles from the catalog
  onAssess?: () => void;
  onSettings?: (settings: Config, name: string) => void; // open the plan's settings in Generate
}

const STATUS_CLASS: Record<string, string> = { mapped: "r-pass", partial: "r-partial", manual: "r-fail", dropped: "r-unknown", replaced: "r-pass", recreate: "r-partial", new: "r-accepted" };
const FILE_MARK: Record<string, string> = { create: "+", update: "~", remove: "-", stale: "-", edited: "!", keep: "=", unchanged: "=" };

function Diff({ text }: { text: string }) {
  return (
    <div className="evidence diff-view">
      {text.split("\n").map((l, i) => (
        <div key={i} className={l.startsWith("@@") ? "d-h" : l.startsWith("+") && !l.startsWith("+++") ? "d-a" : l.startsWith("-") && !l.startsWith("---") ? "d-d" : ""}>{l || " "}</div>
      ))}
    </div>
  );
}

/**
 * Migrate (UI-5): move a pipeline to another CI system as the golden path.
 * Pick the target, see how each job maps, what to recreate and what needs a
 * person, review the files, then apply. Old pipeline files stay in place.
 */
export default function MigrateView({ repoId, name, dir, from, available, onAssess, onSettings }: Props) {
  const ci = available.find((a) => a.section === "ci")?.modules ?? [];
  const title = (id: string) => ci.find((m) => m.id === id)?.title ?? id;
  const [to, setTo] = useState<string>();
  const [plan, setPlan] = useState<MigratePlan>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [file, setFile] = useState(0);
  const [reviewed, setReviewed] = useState(false);
  const [overwrite, setOverwrite] = useState(false);
  const [done, setDone] = useState<MigratePlan>();

  const preview = async (target: string) => {
    setTo(target);
    setPlan(undefined);
    setError(undefined);
    setReviewed(false);
    setOverwrite(false);
    setFile(0);
    setBusy(true);
    try {
      setPlan(await api.migrate(repoId, target));
    } catch (e: any) {
      setError(String(e?.message ?? e));
    } finally {
      setBusy(false);
    }
  };
  useEffect(() => { setPlan(undefined); setTo(undefined); setDone(undefined); }, [repoId]);

  const apply = async () => {
    if (!plan || !to) return;
    setBusy(true);
    setError(undefined);
    try {
      setDone(await api.migrateApply(repoId, to, plan.id, overwrite));
    } catch (e: any) {
      const msg = String(e?.message ?? e);
      if (/stale|changed since/i.test(msg)) {
        await preview(to);
        setError("A file changed since the preview. The preview was refreshed: review it again before applying.");
      } else setError(msg);
    } finally {
      setBusy(false);
    }
  };

  if (BROWSER_EDITION) return <section><h2>Migrate</h2><p>Migrate reads and writes a repository, so it runs in the installed tool: <code>gpstudio migrate --dir &lt;repository&gt; --to &lt;ci-system&gt;</code>.</p></section>;

  if (done) {
    return (
      <section className="modernize" aria-label={`Migrate ${name}`}>
        <h2>Migrated {name} to {title(done.to)}</h2>
        <div className="ok" role="status">✔ Wrote {done.written?.length ?? 0} file{done.written?.length === 1 ? "" : "s"}, including <code>.gpstudio/MIGRATION.md</code>{done.kept?.length ? `; kept ${done.kept.length} edited by hand` : ""}. Nothing was committed or pushed.</div>
        <ul className="plain">{(done.written ?? []).map((w) => <li key={w}><code>{w}</code></li>)}</ul>
        {done.keep.length > 0 && <p>Your old pipeline files are still in place ({done.keep.map((k, i) => <span key={k}>{i ? ", " : ""}<code>{k}</code></span>)}). Remove them in your own pull request once the new pipeline runs.</p>}
        <p><code>.gpstudio/MIGRATION.md</code> lists what to recreate and what needs a person.</p>
      </section>
    );
  }

  const files = (plan?.files ?? []).filter((f) => f.status !== "unchanged");
  const edited = files.filter((f) => f.status === "edited");
  const f = files[file];
  return (
    <section className="modernize migrate" aria-label={`Migrate ${name}`}>
      <div className="assess-head">
        <div>
          <p className="eyebrow">Migrate · secondary module</p>
          <h2>{name}</h2>
          <p className="muted small">Moves this pipeline to another CI system as the golden path: GP Studio's pipeline with the settings read from yours, not a line-by-line copy. Your old files stay in place.</p>
        </div>
        {onAssess && <button onClick={onAssess}>Back to Assess</button>}
      </div>

      <div className="np-filters">
        <b>From</b> {plan?.from?.length ? plan.from.map(title).join(", ") : from ? title(from) : "detected on preview"} <b>→ To</b>
        {ci.filter((m) => m.id !== from).map((m) => (
          <button key={m.id} className={to === m.id ? "primary" : ""} onClick={() => preview(m.id)} disabled={busy}>{m.title}</button>
        ))}
      </div>
      {error && <div className="error" role="alert">{error}</div>}
      {!to && !error && <p className="muted">Choose the CI system to move to. The preview writes nothing.</p>}
      {busy && !plan && <p className="muted">Reading the pipeline and planning the move…</p>}

      {plan && (
        <>
          <div className="assess-stats migrate-stats">
            <div className="stat"><b>{plan.coverage}%</b><span>Coverage</span></div>
            <div className="stat"><b>{plan.score_before} → {plan.score_after}</b><span>Score</span></div>
            <div className="stat"><b>{["Below baseline", "Baseline", "Hardened", "Golden path"][plan.level_after] ?? plan.level_after}</b><span>Level after</span></div>
            {onSettings && <button onClick={() => onSettings(plan.settings, name)} title="Open these settings in Generate to change them first">Edit settings in Generate</button>}
          </div>

          <div className="assess-grid">
            <div className="assess-main">
              <h3>Jobs</h3>
              <table className="controls-table small">
                <thead><tr><th>Today</th><th>Does</th><th>Becomes</th><th /></tr></thead>
                <tbody>
                  {plan.jobs.map((j, i) => (
                    <tr key={i}>
                      <td><b>{j.job}</b><div className="muted"><code>{j.file}{j.line ? `:${j.line}` : ""}</code></div></td>
                      <td className="muted">{j.does.join(", ")}</td>
                      <td>{j.to.length ? j.to.join(", ") : "—"}{j.note && <div className="muted">{j.note}</div>}</td>
                      <td><span className={`res ${STATUS_CLASS[j.status] ?? ""}`}>{j.status}</span></td>
                    </tr>
                  ))}
                </tbody>
              </table>

              {plan.added.length > 0 && (
                <>
                  <h3>Added by the golden path ({plan.added.length})</h3>
                  <ul className="plain small">{plan.added.map((a) => <li key={a.control}><code>{a.control}</code> {a.title} <span className="muted">· was {a.before}</span></li>)}</ul>
                </>
              )}

              <h3>Files</h3>
              {files.length === 0 ? <p className="muted">Nothing to write.</p> : (
                <>
                  <div className="mod-files">
                    {files.map((x, i) => (
                      <button key={x.path} className={i === file ? "cur" : ""} onClick={() => setFile(i)} title={x.status}><span className={`mark st-${x.status === "stale" ? "remove" : x.status}`}>{FILE_MARK[x.status] ?? "~"}</span> <code>{x.path}</code></button>
                    ))}
                  </div>
                  {f && (f.diff ? <Diff text={f.diff} /> : <p className="muted small">{f.status === "keep" ? "Kept as it is: yours." : "No diff."}</p>)}
                </>
              )}
              {(plan.notes?.length ?? 0) > 0 && <div className="warnings">{plan.notes!.map((n, i) => <p key={i}>{n}</p>)}</div>}

              {plan.writable ? (
                <div className="savebar">
                  <div className="status">
                    <label><input type="checkbox" checked={reviewed} onChange={(e) => setReviewed(e.target.checked)} /> I reviewed the plan and every file</label>
                    {edited.length > 0 && <label style={{ marginLeft: 16 }}><input type="checkbox" checked={overwrite} onChange={(e) => setOverwrite(e.target.checked)} /> Also overwrite {edited.length} file{edited.length === 1 ? "" : "s"} edited by hand</label>}
                  </div>
                  <button className="primary" disabled={!reviewed || busy || files.length === 0} onClick={apply}>{busy ? "Working…" : `Write the ${title(plan.to)} pipeline`}</button>
                </div>
              ) : (
                <div className="callout">
                  This folder was named on the command line, so the UI only shows the plan. To apply it, run{" "}
                  <code>gpstudio migrate --dir {dir ?? "<folder>"} --to {plan.to} --apply</code>, or put the repository inside the output folder.
                </div>
              )}
            </div>

            <div className="assess-side">
              {plan.manual.length > 0 && (
                <div className="panel-box">
                  <h4>Needs a person ({plan.manual.length})</h4>
                  <ul className="plain small">{plan.manual.map((m, i) => <li key={i}><b>{m.what}</b>{m.file && <span className="muted"> · <code>{m.file}{m.line ? `:${m.line}` : ""}</code></span>}<div className="muted">{m.why}</div></li>)}</ul>
                </div>
              )}
              {plan.variables.length > 0 && (
                <div className="panel-box">
                  <h4>Variables and secrets ({plan.variables.length})</h4>
                  <ul className="plain small">{plan.variables.map((v) => <li key={v.name}><code>{v.name}</code> <span className={`res ${STATUS_CLASS[v.status] ?? ""}`}>{v.status}</span><div className="muted">{v.why}{v.where ? ` (${v.where})` : ""}</div></li>)}</ul>
                </div>
              )}
              {plan.keep.length > 0 && (
                <div className="panel-box">
                  <h4>Old pipeline files, left in place</h4>
                  <ul className="plain small">{plan.keep.map((k) => <li key={k}><code>{k}</code></li>)}</ul>
                </div>
              )}
            </div>
          </div>
        </>
      )}
    </section>
  );
}
