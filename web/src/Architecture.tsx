import { useState } from "react";
import type { Job, Pipeline } from "./api";

const HIDDEN_KINDS = new Set(["checkout", "upload", "download"]);

function JobCard({ job, branch }: { job: Job; branch: string }) {
  const cloud = Boolean(job.Identity);
  return (
    <article className={`job ${cloud ? "job-cloud" : ""}`} aria-label={`Job: ${job.Name}`}>
      <header>
        <h3>{job.Name}</h3>
        <p className="purpose">{job.Purpose}</p>
        <div className="chips">
          {job.PublishOnly ? <span className="chip chip-branch">{branch} pushes only</span> : <span className="chip">every PR and push</span>}
          {job.Permissions.map((p) => (
            <span key={p} className={`chip ${p.endsWith(":write") ? "chip-write" : ""}`}>{p}</span>
          ))}
          <span className={`chip ${cloud ? "chip-cloud" : "chip-none"}`}>{cloud ? `cloud: ${job.Identity}` : "no cloud access"}</span>
        </div>
      </header>
      <ol className="steps">
        {job.Steps.filter((s) => !HIDDEN_KINDS.has(s.Kind)).map((s) => (
          <li key={s.ID}>
            <span className="step-name">{s.Name}</span>
            {s.Tool && <span className="tool">{s.Tool} {s.ToolVersion}</span>}
            {s.Gate && (
              <span className={`gate ${s.Gate.Enforce ? "gate-fail" : "gate-warn"}`} title={`Gate: ${s.Gate.Rule}`}>
                {s.Gate.Enforce ? "FAIL" : "WARN"} on {s.Gate.Rule}
              </span>
            )}
          </li>
        ))}
      </ol>
    </article>
  );
}

/** Groups jobs into columns by dependency depth, so the diagram reads left to right. */
function columns(jobs: Job[]): Job[][] {
  const depth: Record<string, number> = {};
  const d = (j: Job): number => {
    if (depth[j.ID] !== undefined) return depth[j.ID];
    const needs = (j.Needs ?? []).map((n) => jobs.find((x) => x.ID === n)).filter(Boolean) as Job[];
    return (depth[j.ID] = needs.length ? Math.max(...needs.map(d)) + 1 : 0);
  };
  const cols: Job[][] = [];
  jobs.forEach((j) => (cols[d(j)] ??= []).push(j));
  return cols;
}

export default function Architecture({ pipeline, text }: { pipeline: Pipeline; text: string }) {
  const [showText, setShowText] = useState(false);
  const p = pipeline;
  const cols = columns(p.Jobs);
  return (
    <section aria-label="Pipeline architecture">
      <div className="arch-head">
        <div>
          <h2>Pipeline architecture: {p.Project}</h2>
          <p className="muted">
            {p.CI.Title} · {p.Language.Title} ({p.Runtime.Name} {p.Runtime.Version}) · {p.Cloud.Title}. Pull requests run every gate;
            only pushes to <code>{p.DefaultBranch}</code> publish and sign.
          </p>
        </div>
        <button className="link" onClick={() => setShowText(!showText)}>{showText ? "Show diagram" : "Show as text (same as CLI)"}</button>
      </div>

      {showText ? (
        <pre className="arch-text">{text}</pre>
      ) : (
        <>
          <div className="flow">
            {cols.map((col, i) => (
              <div className="flow-col-wrap" key={i}>
                {i > 0 && <div className="arrow" aria-hidden>→</div>}
                <div className="flow-col">{col.map((j) => <JobCard key={j.ID} job={j} branch={p.DefaultBranch} />)}</div>
              </div>
            ))}
            <div className="flow-col-wrap">
              <div className="arrow" aria-hidden>→</div>
              <div className="flow-col">
                <article className="job job-registry" aria-label="Registry">
                  <h3>{p.Registry}</h3>
                  {p.RegistryHost && <p className="muted"><code>{p.RegistryHost}</code></p>}
                  <p className="purpose">Image by digest{p.Artifacts.some((a) => a.Name === "Signature") ? ", signed" : ""}{p.Artifacts.some((a) => a.Name === "SBOM") ? ", SBOM attested" : ""}</p>
                </article>
                <article className="job job-future" aria-label="CD (not generated yet)">
                  <h3>CD</h3>
                  <p className="purpose">Not generated yet (milestone B): verify signature, then deploy.</p>
                </article>
              </div>
            </div>
          </div>

          <div className="grid3">
            <div className="panel">
              <h4>Outputs</h4>
              <ul>{p.Artifacts.map((a) => <li key={a.Name}><b>{a.Name}</b>: {a.Description}</li>)}</ul>
            </div>
            <div className="panel">
              <h4>Cloud identities</h4>
              {(p.Identities ?? []).length === 0 && <p className="muted">None: CI has no cloud access.</p>}
              {(p.Identities ?? []).map((id) => (
                <div key={id.Name}>
                  <p><b>{id.Name}</b> ({id.Cloud}), used by <i>{id.UsedBy}</i></p>
                  <p className="muted">Trust: {id.Trust}</p>
                  <ul>{id.Permissions.map((x) => <li key={x}>{x}</li>)}</ul>
                </div>
              ))}
            </div>
            <div className="panel">
              <h4>CI variables to set</h4>
              {(p.Variables ?? []).map((v) => (
                <p key={v.Name}><code>{v.Name}</code><br /><span className="muted">{v.Description}</span></p>
              ))}
              {(p.Secrets ?? []).length > 0 ? (
                <>
                  <h4>CI secrets to create</h4>
                  {(p.Secrets ?? []).map((v) => (
                    <p key={v.Name}><code>{v.Name}</code><br /><span className="muted">{v.Description}</span></p>
                  ))}
                  <p className="muted">You enter the values in the CI system; SecureFlow never sees them.</p>
                </>
              ) : (
                <p className="muted">No secrets or access keys are needed.</p>
              )}
              {(p.Mirrors ?? []).length > 0 && (
                <>
                  <h4>Image mirrors</h4>
                  <ul>{(p.Mirrors ?? []).map((m) => <li key={m.From}><code>{m.From}</code> → <code>{m.To}</code></li>)}</ul>
                </>
              )}
            </div>
          </div>
        </>
      )}

      {(p.Warnings ?? []).length > 0 && (
        <div className="warnings" role="status">
          {(p.Warnings ?? []).map((w) => <p key={w}>⚠ {w}</p>)}
        </div>
      )}
    </section>
  );
}
