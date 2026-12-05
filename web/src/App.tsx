import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Form, { type IChangeEvent } from "@rjsf/core";
import validator from "./validator";
import { getDefaultFormState, type ErrorSchema, type IconButtonProps, type UiSchema } from "@rjsf/utils";
import { api, BROWSER_EDITION, initToken, type ApplyResult, type Config, type Info, type Preview, type Problem, type SavedProject, type Schema } from "./api";
import Architecture from "./Architecture";
import Files from "./Files";
import CodeView from "./CodeView";
import { loadEngine } from "./wasm";

const STEPS = ["Project", "Architecture", "Files", "Apply"] as const;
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

/** JSON with sorted keys, so two configs compare equal whatever the key order. */
function stable(v: unknown): string {
  if (Array.isArray(v)) return `[${v.map(stable).join(",")}]`;
  if (v && typeof v === "object") return `{${Object.keys(v).sort().map((k) => `${JSON.stringify(k)}:${stable((v as any)[k])}`).join(",")}}`;
  return JSON.stringify(v ?? null);
}

/** A config with the form's defaults filled in, for "unsaved changes" checks. */
const fingerprint = (schema: Schema, cfg: Config) => stable(getDefaultFormState(validator, schema, cfg, schema));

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

  // Saved settings: the list of saved projects, which one is open, and the
  // fingerprint of what was last loaded or saved (to show unsaved changes).
  const [projects, setProjects] = useState<SavedProject[]>([]);
  const [current, setCurrent] = useState("");
  const [baseline, setBaseline] = useState("");
  const [saved, setSaved] = useState<{ file: string; at: string; remaining: number }>();

  /** Loads the form for cfg. clean=true marks the result as "no unsaved changes". */
  const loadSchema = useCallback(async (cfg: Config, clean = false) => {
    schemaFor.current = selectionKey(cfg);
    const s = await api.schema(cfg);
    delete s["$schema"]; // the server validates against 2020-12; the form only needs the shape
    const pruned = prune(cfg, s);
    setSchema(s);
    setConfig(pruned);
    if (clean) setBaseline(fingerprint(s, pruned));
  }, []);

  const refreshProjects = useCallback(() => api.projects().then(setProjects), []);

  useEffect(() => {
    if (!token) return;
    const start = BROWSER_EDITION
      ? loadEngine((got, total) => setProgress(total ? `${Math.round((got / total) * 100)}%` : `${(got / 1048576).toFixed(1)} MB`)).then(() => setEngineLoaded(true))
      : Promise.resolve();
    start.then(() => api.info()).then(async (i) => {
      setInfo(i);
      if (i.detection.config) setCurrent(i.detection.config?.project?.name ?? "");
      await loadSchema(i.detection.suggested, true);
      await refreshProjects();
    }).catch((e) => setError(String(e.message ?? e)));
  }, [token, loadSchema, refreshProjects]);

  const dirty = !!schema && baseline !== "" && fingerprint(schema, config) !== baseline;

  // Warn before closing the tab with unsaved settings.
  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => { e.preventDefault(); e.returnValue = ""; };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);

  const resetDerived = () => {
    setPreview(undefined);
    setApproved(false);
    setResult(undefined);
  };

  const onChange = (e: IChangeEvent) => {
    const next = e.formData as Config;
    setConfig(next);
    resetDerived();
    if (selectionKey(next) !== schemaFor.current) loadSchema(next).catch((err) => setError(String(err.message ?? err)));
  };

  const confirmDiscard = () => !dirty || window.confirm("You have unsaved changes. Discard them?");

  const openProject = async (name: string) => {
    if (!confirmDiscard()) return;
    setError(undefined);
    setProblems([]);
    setSaved(undefined);
    resetDerived();
    try {
      if (name === "") {
        const fresh = structuredClone(info?.detection.suggested ?? {});
        if (info?.per_project || BROWSER_EDITION) fresh.project = { name: "" };
        await loadSchema(fresh, true);
      } else {
        await loadSchema(await api.load(name), true);
      }
      setCurrent(name);
    } catch (e: any) {
      setError(String(e.message ?? e));
    }
  };

  const runSave = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const r = await api.save(config);
      setProblems(r.problems);
      if (r.ok && schema) {
        setBaseline(fingerprint(schema, config));
        setSaved({ file: r.file ?? "", at: new Date().toLocaleTimeString(), remaining: r.problems.length });
        setCurrent(config.project?.name ?? "");
        await refreshProjects();
      }
    } catch (e: any) {
      setError(String(e.message ?? e));
    } finally {
      setBusy(false);
    }
  };

  // Ctrl+S / Cmd+S saves on the settings page.
  const saveRef = useRef(runSave);
  saveRef.current = runSave;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s" && step === 0) {
        e.preventDefault();
        saveRef.current();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [step]);

  const runPreview = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const p = await api.preview(config);
      setPreview(p);
      setProblems(p.problems ?? []);
      if (p.ok) setStep(1);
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
        setStep(0);
      } else {
        setResult(r);
        if (!BROWSER_EDITION && schema) {
          // Apply also writes the settings file.
          setBaseline(fingerprint(schema, config));
          setCurrent(config.project?.name ?? "");
          await refreshProjects();
        }
      }
    } catch (e: any) {
      setError(String(e.message ?? e));
    } finally {
      setBusy(false);
    }
  };

  const extraErrors = useMemo(() => toErrorSchema(problems), [problems]);
  const uiSchema = useMemo(() => (schema ? buildUiSchema(schema) : {}), [schema]);
  const pending = (preview?.files ?? []).filter((f) => f.status === "create" || f.status === "update").length;
  const canGo = (i: number) => i === 0 || (i === 1 && !!preview?.ok) || (i >= 2 && approved && !!preview?.ok);
  const saveStatus = dirty
    ? <span className="unsaved">● Unsaved changes</span>
    : saved
      ? <span className="saved-ok">✔ Saved at {saved.at}{saved.remaining > 0 ? ` · ${saved.remaining} setting${saved.remaining === 1 ? "" : "s"} still needed before generating` : ""}</span>
      : current
        ? <span className="muted">No unsaved changes</span>
        : <span className="muted">Not saved yet</span>;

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
        {step === 0 && d && schema && (
          <section aria-label="Project settings">
            <div className="home-head">
              <div>
                <h2>Project settings</h2>
                <p className="muted">
                  Every setting for this project. <b>Save</b> keeps them {BROWSER_EDITION
                    ? <>in this browser</>
                    : <>in <code>{info?.per_project ? `${d.dir}/<project name>` : d.dir}/secureflow.yaml</code>, the same file <code>secureflow init</code> reads</>}.
                </p>
              </div>
              <label className="picker">
                <span>Saved projects</span>
                <select value={current} onChange={(e) => openProject(e.target.value)} aria-label="Saved projects">
                  <option value="">New project</option>
                  {projects.map((p) => <option key={p.name} value={p.name}>{p.name}</option>)}
                </select>
              </label>
            </div>
            {BROWSER_EDITION && (
              <p className="muted small">
                Browser edition: the engine runs inside this page and cannot read your repository. Settings stay in this browser; at the end you
                download the generated files as a ZIP. Until the tool is approved for client work, use fake or already-approved values only.
              </p>
            )}
            {!BROWSER_EDITION && !info?.per_project && (d.language || d.repository || d.existing_pipelines.length > 0) && (
              <p className="muted small">
                Detected in <code>{d.dir}</code>: {[d.language && `language ${d.language}`, d.repository && `repository ${d.repository}`, d.existing_pipelines.length > 0 && `${d.existing_pipelines.length} existing pipeline file(s), left as they are`].filter(Boolean).join(" · ")}
              </p>
            )}
            {d.config_error && <div className="error" role="alert">Saved settings could not be read: {d.config_error}</div>}
            {problems.length > 0 && (
              <div className={saved && !dirty ? "warnings" : "error"} role="alert">
                <b>{saved && !dirty ? "Saved. Still needed before files can be generated:" : "Please fix:"}</b>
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
            <div className="savebar">
              <div className="status" role="status">{saveStatus}</div>
              <button onClick={runSave} disabled={busy} title="Save settings (Ctrl+S)">{busy ? "Saving…" : "Save"}</button>
              <button className="primary" disabled={busy} onClick={runPreview}>{busy ? "Checking…" : "Preview architecture"}</button>
            </div>
          </section>
        )}

        {step === 1 && preview?.pipeline && (
          <>
            <Architecture pipeline={preview.pipeline} text={preview.architecture ?? ""} />
            <div className="actions">
              <button onClick={() => setStep(0)}>Back to settings</button>
              <button className="primary" onClick={() => { setApproved(true); setStep(2); }}>Confirm architecture</button>
            </div>
          </>
        )}

        {step === 2 && preview?.files && (
          <>
            <Files files={preview.files} />
            <div className="actions">
              <button onClick={() => setStep(1)}>Back to architecture</button>
              <button className="primary" disabled={pending === 0} onClick={() => setStep(3)}>{pending ? `Review and apply ${pending} changes` : "Nothing to change"}</button>
            </div>
          </>
        )}

        {step === 3 && preview?.files && (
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
                  <button onClick={() => setStep(2)}>Back to files</button>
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
