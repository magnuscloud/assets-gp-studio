import { Fragment, useMemo, useState } from "react";
import type { ControlsInfo, Info } from "./api";

export type SettingsSection = "starting" | "catalogue" | "profiles" | "risks" | "about";

const SECTIONS: { id: SettingsSection; title: string }[] = [
  { id: "starting", title: "Starting settings" },
  { id: "catalogue", title: "Control catalogue" },
  { id: "profiles", title: "Client profiles" },
  { id: "risks", title: "Accepted risks" },
  { id: "about", title: "About and privacy" },
];

interface Props {
  info?: Info;
  section: SettingsSection;
  onSection: (s: SettingsSection) => void;
  canUseDefaults: boolean;
  hasDefaults: boolean;
  defaultsSummary: string;
  defaultsWhere: string;
  busy: boolean;
  onClearDefaults: () => void;
  folder: string;
}

/** Catalogue text: `backticks` as code. */
const rich = (text: string) =>
  text.split(/(`[^`]+`)/).map((part, i) => (part.length > 1 && part.startsWith("`") && part.endsWith("`") ? <code key={i}>{part.slice(1, -1)}</code> : part));

const SEV_CLASS: Record<string, string> = { critical: "sev-crit", high: "sev-high", medium: "sev-med", low: "sev-low" };

/**
 * Settings (docs/design/ui-redesign.md, UI-3). Starting settings for new
 * pipelines, the Assess control catalogue (read-only, from the template
 * set), how client profiles and accepted risks work, and privacy.
 */
export default function Settings({ info, section, onSection, canUseDefaults, hasDefaults, defaultsSummary, defaultsWhere, busy, onClearDefaults, folder }: Props) {
  return (
    <div className="settings-page">
      <nav className="settings-nav" aria-label="Settings sections">
        {SECTIONS.map((s) => (
          <button key={s.id} className={s.id === section ? "cur" : ""} aria-current={s.id === section ? "page" : undefined} onClick={() => onSection(s.id)}>{s.title}</button>
        ))}
      </nav>
      <section className="settings-body" aria-label={SECTIONS.find((s) => s.id === section)?.title}>
        {section === "starting" && <Starting {...{ canUseDefaults, hasDefaults, defaultsSummary, defaultsWhere, busy, onClearDefaults }} />}
        {section === "catalogue" && <Catalogue controls={info?.controls} templateSet={info?.template_set ?? ""} />}
        {section === "profiles" && <Profiles />}
        {section === "risks" && <Risks />}
        {section === "about" && <About info={info} folder={folder} />}
      </section>
    </div>
  );
}

function Starting({ canUseDefaults, hasDefaults, defaultsSummary, defaultsWhere, busy, onClearDefaults }: Pick<Props, "canUseDefaults" | "hasDefaults" | "defaultsSummary" | "defaultsWhere" | "busy" | "onClearDefaults">) {
  return (
    <>
      <h2>Starting settings</h2>
      <p className="muted intro">What a blank new pipeline starts with: CI system, language, cloud, registry, mirror and security choices. Project name, repository and image name are never copied.</p>
      {!canUseDefaults ? (
        <p>Starting settings are available when the tool keeps several projects (run <code>gpstudio ui</code> without <code>--dir</code>).</p>
      ) : hasDefaults ? (
        <>
          <table className="kv"><tbody>
            <tr><th>In use</th><td>{defaultsSummary || "Saved starting settings"}</td></tr>
            <tr><th>Saved in</th><td><code>{defaultsWhere}</code></td></tr>
          </tbody></table>
          <p>To change them, open a pipeline set up the way you want and choose <i>Use as starting settings</i> on its Review page.</p>
          <button onClick={onClearDefaults} disabled={busy}>Go back to built-in defaults</button>
        </>
      ) : (
        <p>New pipelines start from the built-in secure defaults. To start from your own, open a pipeline set up the way you want and choose <i>Use as starting settings</i> on its Review page.</p>
      )}
    </>
  );
}

function Catalogue({ controls, templateSet }: { controls?: ControlsInfo; templateSet: string }) {
  const [level, setLevel] = useState("");
  const [severity, setSeverity] = useState("");
  const [open, setOpen] = useState<string>();
  const rows = useMemo(
    () => (controls?.controls ?? []).filter((c) => (!level || String(c.level) === level) && (!severity || c.severity === severity)),
    [controls, level, severity],
  );
  if (!controls) return <p className="muted">The control catalogue is not available in this edition.</p>;
  const catTitle = (id: string) => controls.categories.find((c) => c.id === id)?.title ?? id;

  return (
    <>
      <h2>Control catalogue <span className="muted small">{controls.controls.length} controls · template set {templateSet}</span></h2>
      <p className="muted intro">
        What <b>Assess</b> checks an existing pipeline against: the golden path as GP Studio generates it. Read only; it ships with the template set.
        A client profile can turn controls off or change their severity (see Client profiles). Weights: {Object.entries(controls.weights).sort((a, b) => b[1] - a[1]).map(([s, w]) => `${s} ${w}`).join(", ")}.
      </p>
      <div className="np-filters">
        <span className="muted">Filter:</span>
        <label>Level <select value={level} onChange={(e) => setLevel(e.target.value)}>
          <option value="">All</option>
          {[1, 2, 3].map((l) => <option key={l} value={l}>{l} {controls.levels[l]}</option>)}
        </select></label>
        <label>Severity <select value={severity} onChange={(e) => setSeverity(e.target.value)}>
          <option value="">All</option>
          {Object.keys(controls.weights).sort((a, b) => controls.weights[b] - controls.weights[a]).map((s) => <option key={s} value={s}>{s}</option>)}
        </select></label>
        <span className="muted small" role="status">Showing {rows.length} of {controls.controls.length}</span>
      </div>
      <table className="controls-table">
        <thead><tr><th>Id</th><th>Control</th><th>Category</th><th>Severity</th><th>Level</th><th>Fix</th></tr></thead>
        <tbody>
          {rows.map((c) => (
            <Fragment key={c.id}>
              <tr className="clickable" onClick={() => setOpen(open === c.id ? undefined : c.id)} aria-expanded={open === c.id}>
                <td><code>{c.id}</code></td>
                <td>{c.title}{c.evidence === "settings" && <span className="tag" title="Lives in the CI system's settings: Assess lists it to confirm by hand">confirm by hand</span>}</td>
                <td className="muted">{catTitle(c.category)}</td>
                <td><span className={`sev ${SEV_CLASS[c.severity] ?? ""}`}>{c.severity}</span></td>
                <td>{c.level} <span className="muted small">{controls.levels[c.level]}</span></td>
                <td className="muted">{c.fix.kind}</td>
              </tr>
              {open === c.id && (
                <tr className="control-more">
                  <td />
                  <td colSpan={5}>
                    <p><b>Why:</b> {rich(c.why)}</p>
                    <p><b>Golden path:</b> {rich(c.golden)}</p>
                    <p><b>Fix ({c.fix.kind}):</b> {rich(c.fix.text)}</p>
                    {c.refs && c.refs.length > 0 && <p className="muted small">See also: {c.refs.join(", ")}</p>}
                  </td>
                </tr>
              )}
            </Fragment>
          ))}
        </tbody>
      </table>
    </>
  );
}

function Profiles() {
  return (
    <>
      <h2>Client profiles</h2>
      <p className="muted intro">A profile adapts the standard to a client: turn off a control that runs centrally, change a severity, or set the gate threshold.</p>
      <p>
        Profiles are YAML files kept <b>outside</b> this tool and outside your repositories, so client rules never enter either. Pass one when you assess:{" "}
        <code>gpstudio assess --dir &lt;repository&gt; --profile client-x.yaml</code>. Choosing a profile here comes with the Assess screen.
      </p>
      <pre className="yaml-example">{`name: client-x
fail_on: high                  # gate threshold the pipeline must meet
controls:
  GP-CS-01: { disabled: true, reason: secret scanning runs centrally }
  GP-MT-01: { severity: low }`}</pre>
    </>
  );
}

function Risks() {
  return (
    <>
      <h2>Accepted risks</h2>
      <p className="muted intro">A gap the team accepts for a while, with a reason, an owner and an expiry date. Assess lists it as accepted instead of failed until it expires.</p>
      <p>
        Accepted risks belong to one repository. Keep them in an exceptions file and pass it when you assess:{" "}
        <code>gpstudio assess --dir &lt;repository&gt; --exceptions exceptions.yaml</code>. Accepting a risk from a finding, with a preview before
        anything is written, comes with the Assess screen.
      </p>
      <pre className="yaml-example">{`exceptions:
  - control: GP-MT-01
    reason: Renovate runs from the platform repository
    owner: platform-team
    expires: "2027-03-31"`}</pre>
    </>
  );
}

function About({ info, folder }: { info?: Info; folder: string }) {
  return (
    <>
      <h2>About and privacy</h2>
      <table className="kv"><tbody>
        <tr><th>Version</th><td>{info?.version}</td></tr>
        <tr><th>Template set</th><td>{info?.template_set}</td></tr>
        <tr><th>Files are written to</th><td><code>{folder}</code></td></tr>
        <tr><th>Privacy</th><td>{info?.privacy}</td></tr>
      </tbody></table>
      <p className="muted">
        🔒 Runs on this machine, bound to 127.0.0.1 with a one-time key. No telemetry and no accounts. It never asks for credentials, and it
        never creates infrastructure: it writes pipeline files and hand-off notes for the teams that own IAM and clusters.
      </p>
    </>
  );
}
