import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Form, { type IChangeEvent } from "@rjsf/core";
import validator from "./validator";
import type { ErrorSchema, IconButtonProps, UiSchema } from "@rjsf/utils";
import { api, BROWSER_EDITION, initToken, type ApplyResult, type Config, type Info, type Preview, type Problem, type Schema } from "./api";
import Architecture from "./Architecture";
import Files from "./Files";
import CodeView from "./CodeView";
import { loadEngine } from "./wasm";

const STEPS = ["Project", "Options", "Architecture", "Files", "Apply"] as const;
const SECTION_ORDER = ["project", "ci", "language", "container", "security", "cloud", "registry", "mirror", "*"];
const SELECTORS: Record<string, string> = { ci: "system", language: "id", cloud: "provider", registry: "type" };

/**
 * Field order inside each section: the module selector, then required fields,
 * then other choices, with on/off switches last. Derived from the schema, so
 * new modules need no UI changes.
 */
function buildUiSchema(schema: Schema): UiSchema {
  const ui: UiSchema = { "ui:order": SECTION_ORDER, "ui:submitButtonOptions": { norender: true } };
  for (const [sec, def] of Object.entries<any>(schema.properties ?? {})) {
    if (!def.properties) continue;
    const req = new Set<string>(def.required ?? []);
    const rank = (k: string) => (k === SELECTORS[sec] ? 0 : req.has(k) ? 1 : def.properties[k].type === "boolean" ? 3 : 2);
    ui[sec] = { "ui:order": Object.keys(def.properties).sort((a, b) => rank(a) - rank(b) || a.localeCompare(b)) };
  }
  return ui;
}

/** rjsf's default add/remove buttons use an icon font this page does not load; use text. */
const textButton = (label: string) => (props: IconButtonProps) => (
  <button type="button" className="link" onClick={props.onClick} disabled={props.disabled} title={label}>{label}</button>
);
const FORM_TEMPLATES = { ButtonTemplates: { AddButton: textButton("+ Add"), RemoveButton: textButton("Remove") } };

/** Which modules a config selects; a change means the form's schema must be refetched. */
const selectionKey = (c: Config) => Object.entries(SELECTORS).map(([s, k]) => c?.[s]?.[k] ?? "").join("|");

/** Drops values the current schema does not define (e.g. Java options after switching to Node). */
function prune(data: Config, schema: Schema): Config {
  const out: Config = {};
  for (const [sec, def] of Object.entries<any>(schema.properties ?? {})) {
    if (data[sec] === undefined) continue;
    if (def.type === "object" && def.properties && typeof data[sec] === "object") {
      out[sec] = Object.fromEntries(Object.entries(data[sec]).filter(([k]) => k in def.properties));
    } else out[sec] = data[sec];
  }
  return out;
}

/** Turns server problems ("cloud.region") into rjsf errors shown next to fields. */
function toErrorSchema(problems: Problem[]): ErrorSchema {
  const root: any = {};
  for (const p of problems) {
    let node = root;
    for (const part of p.path ? p.path.split(".") : []) node = node[part] ??= {};
    (node.__errors ??= []).push(p.message);
  }
  return root;
}

export default function App() {
  const [token] = useState(() => initToken());
  const [step, setStep] = useState(0);
  const [info, setInfo] = useState<Info>();
  const [schema, setSchema] = useState<Schema>();
  const [config, setConfig] = useState<Config>({});
  const [problems, setProblems] = useState<Problem[]>([]);
  const [preview, setPreview] = useState<Preview>();
  const [approved, setApproved] = useState(false);
  const [result, setResult] = useState<ApplyResult>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const schemaFor = useRef("");
  const [engineLoaded, setEngineLoaded] = useState(!BROWSER_EDITION);
  const [progress, setProgress] = useState("");

  const loadSchema = useCallback(async (cfg: Config) => {
    schemaFor.current = selectionKey(cfg);
    const s = await api.schema(cfg);
    delete s["$schema"]; // the server validates against 2020-12; the form only needs the shape
    setSchema(s);
    setConfig(prune(cfg, s));
  }, []);

  useEffect(() => {
    if (!token) return;
    const start = BROWSER_EDITION
      ? loadEngine((got, total) => setProgress(total ? `${Math.round((got / total) * 100)}%` : `${(got / 1048576).toFixed(1)} MB`)).then(() => setEngineLoaded(true))
      : Promise.resolve();
    start.then(() => api.info()).then(async (i) => {
      setInfo(i);
      await loadSchema(i.detection.suggested);
    }).catch((e) => setError(String(e.message ?? e)));
  }, [token, loadSchema]);

  const onChange = (e: IChangeEvent) => {
    const next = e.formData as Config;
    setConfig(next);
    setPreview(undefined);
    setApproved(false);
    if (selectionKey(next) !== schemaFor.current) loadSchema(next).catch((err) => setError(String(err.message ?? err)));
  };

  const runPreview = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const p = await api.preview(config);
      setPreview(p);
      setProblems(p.problems ?? []);
      if (p.ok) setStep(2);
    } catch (e: any) {
      setError(String(e.message ?? e));
    } finally {
      setBusy(false);
    }
  };

  const runApply = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const r = await api.apply(config);
      if (!r.ok) {
        setProblems(r.problems ?? []);
        setStep(1);
      } else setResult(r);
    } catch (e: any) {
      setError(String(e.message ?? e));
    } finally {
      setBusy(false);
    }
  };

  const extraErrors = useMemo(() => toErrorSchema(problems), [problems]);
  const uiSchema = useMemo(() => (schema ? buildUiSchema(schema) : {}), [schema]);
  const pending = (preview?.files ?? []).filter((f) => f.status === "create" || f.status === "update").length;
  const canGo = (i: number) => i <= 1 || (i === 2 && !!preview?.ok) || (i >= 3 && approved && !!preview?.ok);

  if (!token) {
    return (
      <main className="center">
        <h1>SecureFlow</h1>
        <p>Open the link printed in the terminal by <code>secureflow ui</code>. It contains a one-time key that protects this local page.</p>
      </main>
    );
  }

  if (!engineLoaded) {
    return (
      <main className="center">
        <h1>SecureFlow</h1>
        {error ? <p className="bad">{error}</p> : <p>Loading the pipeline engine into this tab… {progress}</p>}
        <p className="muted small">It runs entirely in your browser. Nothing you enter is sent anywhere.</p>
      </main>
    );
  }

  const d = info?.detection;
  return (
    <div className="app">
      <header className="top">
        <div className="brand">{info?.name ?? "SecureFlow"} <span className="ver">v{info?.version} · templates {info?.template_set}</span></div>
        {BROWSER_EDITION ? <div className="repo">Browser edition: files are downloaded as a ZIP</div> : <div className="repo" title={d?.dir}>Output: <code>{d?.dir}{info?.per_project ? "/<project>" : ""}</code></div>}
        <div className="local" title={info?.privacy}>🔒 {BROWSER_EDITION ? "Runs in this tab" : "Local only"} · no telemetry</div>
      </header>

      <nav className="stepper" aria-label="Steps">
        {STEPS.map((s, i) => (
          <button key={s} className={`stp ${i === step ? "cur" : ""} ${i < step ? "done" : ""}`} disabled={!canGo(i)} onClick={() => setStep(i)} aria-current={i === step ? "step" : undefined}>
            <span className="num">{i + 1}</span> {s}
          </button>
        ))}
      </nav>

      {error && <div className="error" role="alert">{error}</div>}

      <main className="content">
        {step === 0 && d && BROWSER_EDITION && (
          <section aria-label="Project">
            <h2>Project</h2>
            <p>{info?.privacy}</p>
            <p>
              This is the browser edition of SecureFlow: the same engine and templates as the desktop tool, running inside this page.
              It cannot read your repository, so you fill in the details on the next screen, and at the end you download the
              generated files as a ZIP to unpack into the root of your repository.
            </p>
            <p className="muted">Until the tool is approved for client work, use fake or already-approved values only (for example <code>example-org/demo-app</code>).</p>
            <div className="actions"><button className="primary" onClick={() => setStep(1)}>Continue to options</button></div>
          </section>
        )}

        {step === 0 && d && !BROWSER_EDITION && (
          <section aria-label="Project">
            <h2>Project</h2>
            <p className="muted">{info?.privacy}</p>
            <table className="kv">
              <tbody>
                <tr><th>Output folder</th><td><code>{d.dir}</code> <span className="muted small">({info?.per_project ? "each project goes into its own subfolder named after the project; " : ""}files are written only inside this folder; restart with <code>--dir</code> to change it)</span></td></tr>
                <tr><th>Language</th><td>{d.language ?? <span className="muted">not detected</span>}</td></tr>
                <tr><th>CI system</th><td>{d.ci ?? <span className="muted">not detected</span>}</td></tr>
                <tr><th>GitHub repository</th><td>{d.repository ?? <span className="muted">no GitHub remote found</span>}</td></tr>
                <tr><th>Dockerfile</th><td>{d.has_dockerfile ? "found (kept unless you choose to generate one)" : "none: a hardened one will be generated"}</td></tr>
                <tr><th>Existing pipelines</th><td>{d.existing_pipelines.length ? <>{d.existing_pipelines.map((p) => <div key={p}><code>{p}</code></div>)}<span className="muted small">Left as they are. SecureFlow adds its own workflow next to them; remove old ones when you are ready.</span></> : <span className="muted">none</span>}</td></tr>
                <tr><th>Saved settings</th><td>{d.config ? <>loaded from <code>secureflow.yaml</code></> : d.config_error ? <span className="bad">{d.config_error}</span> : <span className="muted">none, using detected values</span>}</td></tr>
              </tbody>
            </table>
            <div className="actions"><button className="primary" onClick={() => setStep(1)}>Continue to options</button></div>
          </section>
        )}

        {step === 1 && schema && (
          <section aria-label="Options">
            <h2>Options</h2>
            <p className="muted">Fields come from each template's JSON Schema; the CLI asks the same questions.</p>
            {problems.length > 0 && (
              <div className="error" role="alert">
                <b>Please fix:</b>
                <ul>{problems.map((p) => <li key={p.path + p.message}><code>{p.path || "config"}</code>: {p.message}</li>)}</ul>
              </div>
            )}
            <Form
              schema={schema}
              uiSchema={uiSchema}
              formData={config}
              validator={validator}
              onChange={onChange}
              extraErrors={extraErrors}
              templates={FORM_TEMPLATES}
              noHtml5Validate
              showErrorList={false}
            />
            <div className="actions"><button className="primary" disabled={busy} onClick={runPreview}>{busy ? "Checking…" : "Preview architecture"}</button></div>
          </section>
        )}

        {step === 2 && preview?.pipeline && (
          <>
            <Architecture pipeline={preview.pipeline} text={preview.architecture ?? ""} />
            <div className="actions">
              <button onClick={() => setStep(1)}>Back to options</button>
              <button className="primary" onClick={() => { setApproved(true); setStep(3); }}>Confirm architecture</button>
            </div>
          </>
        )}

        {step === 3 && preview?.files && (
          <>
            <Files files={preview.files} />
            <div className="actions">
              <button onClick={() => setStep(2)}>Back to architecture</button>
              <button className="primary" disabled={pending === 0} onClick={() => setStep(4)}>{pending ? `Review and apply ${pending} changes` : "Nothing to change"}</button>
            </div>
          </>
        )}

        {step === 4 && preview?.files && (
          <section aria-label="Apply">
            <h2>Apply</h2>
            {!result ? (
              <>
                {BROWSER_EDITION ? (
                  <p>
                    This downloads a ZIP with <b>{pending}</b> files. Unpack it into the root of your repository and review the changes with
                    <code>git diff</code> before committing. If you already have an exceptions list (<code>.secureflow/trivyignore.yaml</code>), keep yours.
                  </p>
                ) : (
                  <p>
                    This writes <b>{pending}</b> files into <code>{preview.dir ?? d?.dir}</code>. Existing files you own (such as the exceptions list) are never overwritten.
                    Nothing is committed or pushed.
                  </p>
                )}
                <ul className="plain">
                  {preview.files.filter((f) => f.status === "create" || f.status === "update").map((f) => (
                    <li key={f.path}><span className={`mark st-${f.status}`}>{f.status === "create" ? "+" : "~"}</span> <code>{f.path}</code></li>
                  ))}
                </ul>
                <div className="actions">
                  <button onClick={() => setStep(3)}>Back to files</button>
                  <button className="primary" disabled={busy} onClick={runApply}>{busy ? "Preparing…" : BROWSER_EDITION ? "Download ZIP" : "Write files"}</button>
                </div>
              </>
            ) : (
              <>
                <div className="ok" role="status">{BROWSER_EDITION ? <>✔ Saved <code>{result.written[0]}</code> to {result.dir}. Unpack it into your repository root.</> : <>✔ Wrote {result.written.length} files to <code>{result.dir}</code>.</>}</div>
                <ul className="plain">{result.written.map((w) => <li key={w}><code>{w}</code></li>)}</ul>
                <h3>Next steps</h3>
                <CodeView path="NEXT_STEPS.md" content={(preview.files.find((f) => f.path.endsWith("NEXT_STEPS.md"))?.content ?? "").replace(/^<!--[\s\S]*?-->\n/, "")} />
              </>
            )}
          </section>
        )}
      </main>
    </div>
  );
}
