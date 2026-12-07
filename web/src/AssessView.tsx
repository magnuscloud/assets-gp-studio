import { Fragment, useEffect, useMemo, useState } from "react";
import { forgetSummaries } from "./Home";
import { api, BROWSER_EDITION, type AssessFinding, type AssessReport, type Config, type LoadedFile } from "./api";

interface Props {
  repoId: string; // an id from /api/repos or /api/assess/repos; never a path
  name: string;
  /** Start a golden-path pipeline from the report's suggested settings (absent for a GP Studio project). */
  onStart?: (settings: Config, name: string) => void;
  /** Open Modernize for this repository. */
  onModernize?: () => void;
  onMigrate?: () => void;
  /** A client profile and an exceptions file, loaded by the person; kept in the page, sent as text. */
  profile?: LoadedFile;
  exceptions?: LoadedFile;
  onProfile: (f?: LoadedFile) => void;
  onExceptions: (f?: LoadedFile) => void;
}

/** Reads a file the person picked (YAML text); nothing is uploaded anywhere but the local server. */
function FilePick({ label, file, onPick }: { label: string; file?: LoadedFile; onPick: (f?: LoadedFile) => void }) {
  return (
    <span className="file-pick">
      <span className="muted small">{label}:</span> {file ? <code title={file.name}>{file.name}</code> : <span className="small">{label === "Profile" ? "standard" : "none"}</span>}{" "}
      <label className="link small">
        {file ? "change" : "load…"}
        <input type="file" accept=".yaml,.yml,text/yaml" hidden onChange={async (e) => { const f = e.target.files?.[0]; if (f) onPick({ name: f.name, text: await f.text() }); e.target.value = ""; }} />
      </label>
      {file && <> <button className="link small" onClick={() => onPick(undefined)}>clear</button></>}
    </span>
  );
}

const RESULT_CLASS: Record<string, string> = { fail: "r-fail", partial: "r-partial", unknown: "r-unknown", accepted: "r-accepted", pass: "r-pass", equivalent: "r-pass", "n/a": "r-na" };
const GAPS = new Set(["fail", "partial", "unknown", "accepted"]);
const ORDER: Record<string, number> = { fail: 0, partial: 1, unknown: 2, accepted: 3, equivalent: 4, pass: 5, "n/a": 6 };
const SEV: Record<string, number> = { critical: 0, high: 1, medium: 2, low: 3 };
const SEV_CLASS: Record<string, string> = { critical: "sev-crit", high: "sev-high", medium: "sev-med", low: "sev-low" };

/** Catalogue text: `backticks` as code. */
const rich = (text: string) =>
  text.split(/(`[^`]+`)/).map((part, i) => (part.length > 1 && part.startsWith("`") && part.endsWith("`") ? <code key={i}>{part.slice(1, -1)}</code> : part));

function download(filename: string, content: string, type: string) {
  const url = URL.createObjectURL(new Blob([content], { type }));
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/**
 * The Assess screen (UI-1): level, score and coverage of an existing
 * pipeline, what blocks the next level, scores by category, and every gap
 * with its file and line. Read only. Generate stays primary: the main action
 * starts a golden-path pipeline from the suggested settings.
 */
export default function AssessView({ repoId, name, onStart, onModernize, onMigrate, profile, exceptions, onProfile, onExceptions }: Props) {
  const opt = { profile: profile?.text, exceptions: exceptions?.text };
  const [report, setReport] = useState<AssessReport>();
  const [error, setError] = useState<string>();
  const [loading, setLoading] = useState(false);
  const [show, setShow] = useState<"gaps" | "all">("gaps");
  const [open, setOpen] = useState<string>();
  const [tick, setTick] = useState(0);

  useEffect(() => {
    if (BROWSER_EDITION) return;
    let live = true;
    setLoading(true);
    setError(undefined);
    api.assess(repoId, opt)
      .then((r) => { forgetSummaries(repoId); if (live) setReport(r); })
      .catch((e) => live && setError(String(e?.message ?? e)))
      .finally(() => live && setLoading(false));
    return () => { live = false; };
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [repoId, tick, profile?.text, exceptions?.text]);

  const findings = useMemo(() => {
    const all = [...(report?.findings ?? [])].sort((a, b) => (ORDER[a.result] - ORDER[b.result]) || ((SEV[a.effective_severity] ?? 9) - (SEV[b.effective_severity] ?? 9)) || a.id.localeCompare(b.id));
    return show === "gaps" ? all.filter((f) => GAPS.has(f.result) && !f.settings) : all;
  }, [report, show]);
  const byId = useMemo(() => new Map((report?.findings ?? []).map((f) => [f.id, f])), [report]);

  if (BROWSER_EDITION) {
    return <section className="assess"><h2>Assess</h2><p>Assess reads a repository's files, so it runs in the installed tool: <code>gpstudio assess --dir &lt;repository&gt;</code>, or <code>gpstudio ui --assess &lt;repository&gt;</code> for this screen.</p></section>;
  }
  if (error && /no pipeline files/i.test(error)) {
    return (
      <section className="assess">
        <h2>Assess {name}</h2>
        <p>{onStart ? "No pipeline files Assess can read here: readers for more CI systems are on the way. You can still start a golden-path pipeline with Generate." : "No pipeline files here yet. Write the generated files first (Generate › Apply); then Assess shows how they score."}</p>
        <p className="muted small">{error}</p>
        <button onClick={() => setTick((t) => t + 1)}>Assess again</button>
      </section>
    );
  }
  if (error) {
    return (
      <section className="assess">
        <h2>Assess {name}</h2>
        <div className="error" role="alert">{error}</div>
        <p className="small"><FilePick label="Profile" file={profile} onPick={onProfile} /> <FilePick label="Exceptions" file={exceptions} onPick={onExceptions} /></p>
        <button onClick={() => setTick((t) => t + 1)}>Try again</button>
      </section>
    );
  }
  if (!report) return <section className="assess"><h2>Assess {name}</h2><p className="muted">{loading ? "Reading the pipeline files… nothing is run, sent or changed." : ""}</p></section>;

  const exportAs = async (format: "md" | "html" | "sarif") => {
    try {
      const x = await api.assessExport(repoId, format, opt);
      download(x.filename, x.content, format === "html" ? "text/html" : format === "sarif" ? "application/json" : "text/markdown");
    } catch (e: any) {
      setError(String(e?.message ?? e));
    }
  };
  const nextLevel = report.level < 3 ? report.level + 1 : 0;
  const levelNames = ["Below baseline", "Baseline", "Hardened", "Golden path"];

  return (
    <section className="assess" aria-label={`Assess ${name}`}>
      <div className="assess-head">
        <div>
          <p className="eyebrow">Assess</p>
          <h2>{name}</h2>
          <p className="muted small">
            {report.platforms.map((p) => `${p.title} (${p.files} file${p.files === 1 ? "" : "s"})`).join(", ") || "No pipeline found"} · profile {report.profile || "standard"} · read only, nothing was run or sent
          </p>
        </div>
        <div className="assess-stats">
          <div className="stat"><b><span className="dots">{[1, 2, 3].map((l) => <i key={l} className={l <= report.level ? "on" : ""} />)}</span> {report.level_title}</b><span>Level</span></div>
          <div className="stat"><b>{report.score} / 100</b><span>Score</span></div>
          <div className="stat"><b>{report.coverage}%</b><span>Coverage</span></div>
        </div>
      </div>

      <div className="assess-actions">
        {onStart && report.suggested_settings && (
          <button className="primary" onClick={() => onStart(report.suggested_settings!, name)} title="Open Generate with settings detected from this pipeline; your pipeline is not changed">Start golden path from this</button>
        )}
        {onModernize && <button onClick={onModernize} title="Preview fixes for this pipeline as one reviewed change set">Fix in place (Modernize)</button>}
        {onMigrate && <button onClick={onMigrate} title="Move this pipeline to another CI system as the golden path">Move to another CI (Migrate)</button>}
        <button onClick={() => setTick((t) => t + 1)} disabled={loading}>{loading ? "Assessing…" : "Re-assess"}</button>
        <span className="muted small">Export:</span>
        <button className="link" onClick={() => exportAs("html")}>HTML</button>
        <button className="link" onClick={() => exportAs("md")}>Markdown</button>
        <button className="link" onClick={() => exportAs("sarif")}>SARIF</button>
      </div>

      <div className="assess-files">
        <FilePick label="Profile" file={profile} onPick={onProfile} />
        <FilePick label="Exceptions" file={exceptions} onPick={onExceptions} />
        <span className="muted small">YAML files kept outside the tool; used for this page only, never stored.</span>
      </div>

      {report.recommendation && (
        <div className="callout">
          <b>{report.recommendation === "adopt" ? "Recommended: adopt the golden path." : "Recommended: patch this pipeline in place."}</b> {report.recommendation_why}

        </div>
      )}

      <div className="assess-grid">
        <div className="assess-side">
          {nextLevel > 0 && (report.blocked?.length ?? 0) > 0 && (
            <div className="panel-box">
              <h4>Path to the next level</h4>
              <p><b>Level {nextLevel} {levelNames[nextLevel]}</b> is blocked by {report.blocked!.length} control{report.blocked!.length === 1 ? "" : "s"}:</p>
              <ul className="plain small">
                {report.blocked!.map((id) => {
                  const f = byId.get(id);
                  return <li key={id}><button className="link" onClick={() => { setShow("all"); setOpen(id); document.getElementById(`f-${id}`)?.scrollIntoView({ block: "center" }); }}>{id}</button> {f?.title}</li>;
                })}
              </ul>
            </div>
          )}
          <div className="panel-box">
            <h4>By category</h4>
            <table className="cat-table small"><tbody>
              {report.categories.map((c) => (
                <tr key={c.id}>
                  <td>{c.title}</td>
                  <td>{c.score < 0 ? <span className="muted">n/a</span> : <span className={`bar ${c.score < 40 ? "low" : c.score < 75 ? "mid" : ""}`}><b style={{ width: `${Math.max(c.score, 2)}%` }} /></span>}</td>
                  <td className="num">{c.score < 0 ? "" : c.score}</td>
                </tr>
              ))}
            </tbody></table>
          </div>
          {(report.confirm?.length ?? 0) > 0 && (
            <div className="panel-box">
              <h4>Confirm by hand ({report.confirm!.length})</h4>
              <p className="muted small">These live in the CI system's settings, so files cannot show them. They do not block a level.</p>
              <ul className="plain small">{report.confirm!.map((id) => <li key={id}><code>{id}</code> {byId.get(id)?.title}</li>)}</ul>
            </div>
          )}
          {(report.unresolved.length > 0 || report.opaque.length > 0) && (
            <div className="panel-box">
              <h4>Not looked into ({report.unresolved.length + report.opaque.length})</h4>
              <ul className="plain small">{[...report.unresolved, ...report.opaque].map((r, i) => <li key={i}><code>{r.ref}</code> <span className="muted">{r.pos.file}{r.pos.line ? `:${r.pos.line}` : ""}{r.why ? ` · ${r.why}` : ""}</span></li>)}</ul>
            </div>
          )}
        </div>

        <div className="assess-main">
          <div className="np-filters">
            <b>{show === "gaps" ? "Gaps" : "All controls"}</b>
            <span className="muted small">({findings.length})</span>
            <span className="grow" />
            <label><input type="radio" checked={show === "gaps"} onChange={() => setShow("gaps")} /> Gaps</label>
            <label><input type="radio" checked={show === "all"} onChange={() => setShow("all")} /> All controls</label>
          </div>
          {findings.length === 0 ? (
            <div className="ok">No gaps: this pipeline meets every applicable control{report.coverage < 100 ? ` that could be checked (coverage ${report.coverage}%)` : ""}.</div>
          ) : (
            <table className="controls-table findings">
              <thead><tr><th>Control</th><th>Severity</th><th>Result</th><th>Where</th></tr></thead>
              <tbody>
                {findings.map((f) => <FindingRow key={f.id} f={f} open={open === f.id} onToggle={() => setOpen(open === f.id ? undefined : f.id)} />)}
              </tbody>
            </table>
          )}
        </div>
      </div>
    </section>
  );
}

function FindingRow({ f, open, onToggle }: { f: AssessFinding; open: boolean; onToggle: () => void }) {
  const where = f.evidence?.[0]?.pos;
  return (
    <Fragment>
      <tr id={`f-${f.id}`} className="clickable" onClick={onToggle} aria-expanded={open}>
        <td><code>{f.id}</code> {f.title}<div className="muted small">{f.message}</div></td>
        <td><span className={`sev ${SEV_CLASS[f.effective_severity] ?? ""}`}>{f.effective_severity}</span></td>
        <td><span className={`res ${RESULT_CLASS[f.result] ?? ""}`}>{f.settings ? "confirm by hand" : f.result}</span></td>
        <td className="small">{where && <code>{`${where.file}${where.line ? `:${where.line}` : ""}`}</code>}{(f.evidence?.length ?? 0) > 1 && <span className="muted"> +{f.evidence!.length - 1}</span>}</td>
      </tr>
      {open && (
        <tr className="control-more">
          <td colSpan={4}>
            {(f.evidence?.length ?? 0) > 0 && (
              <div className="evidence">
                {f.evidence!.map((e, i) => (
                  <div key={i}><span className="ev-pos">{e.pos.file}{e.pos.line ? `:${e.pos.line}` : ""}</span>{e.text && <span className="ev-text">{e.text}</span>}</div>
                ))}
              </div>
            )}
            <p><b>Why:</b> {rich(f.why)}</p>
            <p><b>Golden path:</b> {rich(f.golden)}</p>
            <p><b>Fix ({f.fix.kind}):</b> {rich(f.fix.text)}</p>
            {f.exception && <p className="small"><b>{f.exception_expired ? "Exception expired" : "Accepted"}:</b> {f.exception.reason}{f.exception.owner ? ` (${f.exception.owner})` : ""}, until {f.exception.expires}</p>}
          </td>
        </tr>
      )}
    </Fragment>
  );
}
