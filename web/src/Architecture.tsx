import React, { useMemo, useState } from "react";
import type { Job, Pipeline } from "./api";
import ArchDiagram, { cloudName, normalize, signingKey } from "./ArchDiagram";

const HIDDEN_KINDS = new Set(["checkout", "upload", "download"]);

function JobCard({ job, branch, cloudLabel, cd }: { job: Job; branch: string; cloudLabel: string; cd?: boolean }) {
  const cloud = Boolean(job.Identity);
  return (
    <article className={`job ${cloud ? "job-cloud" : ""}`} aria-label={`Job: ${job.Name}`}>
      <header>
        <h3>{job.Name}</h3>
        <p className="purpose">{job.Purpose}</p>
        <div className="chips">
          {job.PublishOnly ? <span className="chip chip-branch">{branch} pushes only</span> : cd ? <span className="chip">CD pipeline</span> : <span className="chip">every PR and push</span>}
          {job.Environment && <span className="chip chip-branch">environment {job.Environment}</span>}
          {job.Permissions.map((p) => (
            <span key={p} className={`chip ${p.endsWith(":write") ? "chip-write" : ""}`}>{p}</span>
          ))}
          <span className={`chip ${cloud ? "chip-cloud" : "chip-none"}`}>{cloud ? `uses ${cloudLabel} at run time: ${job.Identity}` : `no ${cloudLabel} access`}</span>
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

/** What the selected box stands for, in full. */
function Details({ pipeline: p, selected }: { pipeline: Pipeline; selected: string | null }) {
  if (!selected) return <div className="panel"><p className="muted">Click a box in the diagram to see its details.</p></div>;
  if (selected.startsWith("job:")) {
    const j = p.Jobs.find((x) => "job:" + x.ID === selected);
    return j ? <JobCard job={j} branch={p.DefaultBranch} cloudLabel={cloudName(p)} /> : null;
  }
  const panel = (title: string, body: React.ReactNode) => <div className="panel detail"><h4>{title}</h4>{body}</div>;
  switch (selected) {
    case "source":
      return panel("Source repository", <p>{p.CI.Title} runs the pipeline on pull requests and on pushes to <code>{p.DefaultBranch}</code>. Pull requests run every job up to the image scan; only pushes to <code>{p.DefaultBranch}</code> publish{p.Artifacts.some((x) => x.Name === "Signature") ? " and sign" : ""}.</p>);
    case "registry":
      return panel(p.Registry, <>
        {p.RegistryHost && <p>Host: <code>{p.RegistryHost}</code></p>}
        {!p.RegistryHost && p.RegistryHostVar && <p>Host: read from the CI variable <code>{p.RegistryHostVar}</code></p>}
        {p.Repository && <p>Repository: <code>{p.Repository}</code></p>}
        {!p.Repository && p.RepositoryVar && <p>Repository: read from the CI variable <code>{p.RepositoryVar}</code></p>}
        <p>{p.RegistryLogin === "ecr" ? "The publish job logs in with the short-lived OIDC session; no stored keys." : "The publish job logs in with a robot account token kept in a CI secret."}</p>
        <p className="muted">The image is pushed and referenced by digest{p.Artifacts.some((a) => a.Name === "Signature") ? ", then signed" : ""}{p.Artifacts.some((a) => a.Name === "SBOM") ? " with the SBOM attached as a signed attestation" : ""}.</p>
      </>);
    case "key":
      return panel("Signing key", <p>Cosign signs through KMS with <code>{signingKey(p)}</code>. The private key never leaves KMS; only the CI identity may use it.</p>);
    case "mirror":
      return panel("Image mirror", <>
        <p>Scanner and base images are pulled through the mirror; digests stay the same.</p>
        <ul>{(p.Mirrors ?? []).map((m) => <li key={m.From}><code>{m.From}</code> → <code>{m.To}</code></li>)}</ul>
      </>);
    case "cd":
      if (!p.CD) return panel("CD", <p className="muted">No deploy target chosen. Choose one on the Deploy settings page: CI then deploys each tested image to the first environment, and a CD pipeline verifies the signature by digest before it deploys to each later one.</p>);
      return (<>
        {panel(`CD: ${p.CD.Target.Title}`, <>
          <p>A separate workflow. It starts after a successful CI run on a push to <code>{p.DefaultBranch}</code>, or by hand with a release image (for example to roll back), and never builds anything.</p>
          {p.CD.GitOps && <p>GitOps: each deploy renders <code>{p.CD.ManifestsDir}/overlays/&lt;env&gt;</code> with the image pinned by digest and commits it to the environment's deploy branch; {p.CD.GitOpsTitle} applies it in the cluster{p.CD.SyncStatus ? " and reports back as a commit status, which the deploy job waits for" : ""}. No cluster credentials in CI or CD; cluster setup is in <code>.gpstudio/kubernetes-setup.md</code>.</p>}
          <ul>{p.CD.Environments.map((e) => (
            <li key={e.Name}><b>{e.Title}</b> (GitHub environment <code>{e.Name}</code>): deployed by {e.Pipeline}, {e.Approval ? "after required reviewers approve" : "no approval"}, {e.Identity ? <>role <i>{e.Identity}</i></> : "no cloud role"}{e.Branch && <>, branch <code>{e.Branch}</code></>}.{(e.Variables ?? []).length > 0 && <> Variables: {(e.Variables ?? []).map((v) => <code key={v.Name}>{v.Name} </code>)}</>}</li>
          ))}</ul>
        </>)}
        {p.CD.Jobs.map((j) => <JobCard key={j.ID} job={j} branch={p.DefaultBranch} cloudLabel={cloudName(p)} cd />)}
      </>);
  }
  const id = (p.Identities ?? []).find((x) => "role:" + x.Name === selected);
  if (!id) return null;
  return panel(`${id.Cloud}: ${id.Name}`, <>
    <p>Used by <i>{id.UsedBy}</i>.</p>
    <p className="muted">Trust: {id.Trust}</p>
    <ul>{id.Permissions.map((x) => <li key={x}>{x}</li>)}</ul>
  </>);
}

/** Saves the engine's draw.io file; the browser builds nothing itself. */
function downloadDrawio(xml: string, project: string) {
  const url = URL.createObjectURL(new Blob([xml], { type: "application/xml" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = `${project.replace(/[^A-Za-z0-9._-]+/g, "-")}-architecture.drawio`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export default function Architecture({ pipeline, text, drawio }: { pipeline: Pipeline; text: string; drawio?: string }) {
  const [showText, setShowText] = useState(false);
  const p = useMemo(() => normalize(pipeline), [pipeline]);
  const [selected, setSelected] = useState<string | null>(p.Jobs.find((j) => j.Identity) ? "job:" + p.Jobs.find((j) => j.Identity)!.ID : p.Jobs[0] ? "job:" + p.Jobs[0].ID : null);
  return (
    <section aria-label="Pipeline architecture">
      <div className="arch-head">
        <div>
          <h2>Pipeline architecture: {p.Project}</h2>
          <p className="muted">
            {p.CI.Title} · {p.Language.Title} ({p.Runtime.Name} {p.Runtime.Version}) · {p.Cloud.Title}. Pull requests run every gate;
            only pushes to <code>{p.DefaultBranch}</code> publish{p.Artifacts.some((x) => x.Name === "Signature") ? " and sign" : ""}.
          </p>
          <p className="arch-note">
            GP Studio needs no cloud access: it only writes files into your repository. {(p.Identities ?? []).length > 0
              ? <>This diagram shows what the pipeline will use when it runs in {p.CI.Title}: only {[...p.Jobs, ...(p.CD?.Jobs ?? [])].filter((j) => j.Identity).map((j) => `"${j.Name}"`).join(", ")} use{[...p.Jobs, ...(p.CD?.Jobs ?? [])].filter((j) => j.Identity).length === 1 ? "s" : ""} {cloudName(p)}, through OIDC with no stored keys, and only on pushes to <code>{p.DefaultBranch}</code>{p.CD ? ` (${p.CD.Environments.filter((e) => e.Approval).map((e) => e.Title).join(", ")} only after approval)` : ""}.</>
              : <>The pipeline it generates does not use {cloudName(p)} either.</>}
          </p>
        </div>
        <div className="arch-actions">
          <button className="link" onClick={() => setShowText(!showText)}>{showText ? "Show diagram" : "Show as text (same as CLI)"}</button>
          {drawio && <button className="link" onClick={() => downloadDrawio(drawio, p.Project)} title="For draw.io (diagrams.net) or Confluence; not written to your repository">Download .drawio</button>}
        </div>
      </div>

      {showText ? (
        <pre className="arch-text">{text}</pre>
      ) : (
        <>
          <ArchDiagram pipeline={p} selected={selected} onSelect={(id) => setSelected(id === selected ? null : id)} />

          <div className="arch-details">
            <div aria-live="polite">
              <Details pipeline={p} selected={selected} />
            </div>
            <div className="panel">
              <h4>Quality gates</h4>
              <table className="gates">
                <thead><tr><th>Stage</th><th>Tool</th><th>Fails on</th><th>Mode</th></tr></thead>
                <tbody>
                  {p.Gates.map((g) => (
                    <tr key={g.Stage + g.Tool}>
                      <td>{g.Stage}</td><td className="tool">{g.Tool}</td><td>{g.Rule}</td>
                      <td><span className={`gate ${g.Enforce ? "gate-fail" : "gate-warn"}`}>{g.Enforce ? "FAIL" : "WARN"}</span></td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {p.Gates.length === 0 && <p className="muted">No quality gates.</p>}
            </div>
          </div>

          <div className="grid3">
            <div className="panel">
              <h4>Outputs</h4>
              <ul>{p.Artifacts.map((a) => <li key={a.Name}><b>{a.Name}</b>: {a.Description}</li>)}</ul>
            </div>
            <div className="panel">
              <h4>Cloud identities</h4>
              {(p.Identities ?? []).length === 0 && <p className="muted">None: the pipeline never uses {cloudName(p)}.</p>}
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
                  <p className="muted">You enter the values in the CI system; GP Studio never sees them.</p>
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
