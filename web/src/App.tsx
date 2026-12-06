import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Form, { type IChangeEvent } from "@rjsf/core";
import validator from "./validator";
import type { IconButtonProps } from "@rjsf/utils";
import { api, BROWSER_EDITION, initToken, type ApplyResult, type Config, type FileView, type Info, type LoadedFile, type Preview, type Problem, type Repo, type Sample, type SavedProject, type Schema } from "./api";
import Architecture from "./Architecture";
import Files from "./Files";
import CodeView from "./CodeView";
import Home from "./Home";
import About from "./About";
import Supported from "./Supported";
import Settings, { type SettingsSection } from "./Settings";
import AssessView from "./AssessView";
import ModernizeView from "./ModernizeView";
import { ModuleTabs, type Module } from "./Modules";
import MigrateView from "./MigrateView";
import Wordmark from "./Wordmark";
import Review from "./Review";
import { loadEngine } from "./wasm";
import {
  fingerprint, pageSchema, pageUiSchema, problemsIn, prune, sectionsFor, selectionKey, SELECTORS, toErrorSchema, withDefaults, withoutProjectValues,
} from "./settings";

/**
 * "home", "supported", "prefs" (the Settings page, #/settings), "guide" and
 * "assess", "modernize" and "migrate" (one repository's screens, #/assess/<id>,
 * #/modernize/<id>, #/migrate/<id>) are top-level pages; the rest are the Generate steps of an open project, whose
 * first step is also called "settings".
 */
type Page = "home" | "supported" | "prefs" | "guide" | "assess" | "modernize" | "migrate" | ListPage;
/** A module's own page: #/generate, #/assess, #/modernize, #/migrate. */
type ListPage = `list-${Module}`;
const isList = (v: string): v is ListPage => v.startsWith("list-");
type View = Page | "settings" | "architecture" | "files" | "apply";
const STEPS: { view: View; label: string }[] = [
  { view: "settings", label: "Settings" },
  { view: "architecture", label: "Architecture" },
  { view: "files", label: "Files" },
  { view: "apply", label: "Apply" },
];
const NAME_RE = /^[a-z0-9][a-z0-9-]{1,62}$/;

/**
 * Hash routes for the top-level pages, so Back, Forward and reload work:
 * #/ start page, #/supported, #/settings, #/guide, #/p/<name> a saved project (opens on Generate),
 * #/new an unsaved one (reload goes to the start page).
 */
const routeFor = (view: View, current: string, assessId = "") =>
  isList(view) ? `#/${view.slice(5)}` : view === "assess" || view === "modernize" || view === "migrate" ? `#/${view}/${encodeURIComponent(assessId)}` : view === "home" ? "#/" : view === "guide" ? "#/guide" : view === "supported" ? "#/supported" : view === "prefs" ? "#/settings" : current ? `#/p/${encodeURIComponent(current)}` : "#/new";
type RepoPage = "assess" | "modernize" | "migrate";
const parseRoute = (hash: string): { to: Exclude<Page, RepoPage> } | { to: "project"; name: string } | { to: RepoPage; id: string } => {
  const a = hash.match(/^#\/(assess|modernize|migrate)\/([^/]+)$/);
  if (a) return { to: a[1] as RepoPage, id: decodeURIComponent(a[2]) };
  const l = hash.match(/^#\/(generate|assess|modernize|migrate)$/);
  if (l) return { to: `list-${l[1] as Module}` };
  const m = hash.match(/^#\/p\/([^/]+)$/);
  if (m) return { to: "project", name: decodeURIComponent(m[1]) };
  return { to: hash === "#/guide" ? "guide" : hash === "#/supported" ? "supported" : hash === "#/settings" ? "prefs" : "home" };
};

/** rjsf's default add/remove buttons use an icon font this page does not load; use text. */
const textButton = (label: string) => (props: IconButtonProps) => (
  <button type="button" className="link" onClick={props.onClick} disabled={props.disabled} title={label}>{label}</button>
);
const FORM_TEMPLATES = {
  ButtonTemplates: {
    AddButton: textButton("+ Add"), RemoveButton: textButton("Remove"),
    MoveUpButton: textButton("↑ Up"), MoveDownButton: textButton("↓ Down"),
  },
};

const errText = (e: any) => String(e?.message ?? e);

export default function App() {
  const [token] = useState(() => initToken());
  const [view, setView] = useState<View>("home");
  const [module, setModule] = useState<Module>("generate");
  const [settingsSection, setSettingsSection] = useState<SettingsSection>("starting");
  const [assessId, setAssessId] = useState(""); // the repository on the Assess or Modernize page
  // A client profile and per-repository exceptions the person loaded: kept in this page only.
  const [profileFile, setProfileFile] = useState<LoadedFile>();
  const [exceptionFiles, setExceptionFiles] = useState<Record<string, LoadedFile>>({});
  const assessFiles = (id: string) => ({
    profile: profileFile,
    exceptions: exceptionFiles[id],
    onProfile: setProfileFile,
    onExceptions: (f?: LoadedFile) => setExceptionFiles((m) => { const n = { ...m }; if (f) n[id] = f; else delete n[id]; return n; }),
  });
  const [routeTick, setRouteTick] = useState(0); // re-syncs the address after a refused navigation
  const [routed, setRouted] = useState(false); // the address is read once at start, then kept in step
  const [page, setPage] = useState(0); // wizard page; pages.length is the Review page
  const [checked, setChecked] = useState<Set<string>>(new Set()); // pages whose errors are shown
  const [info, setInfo] = useState<Info>();
  const [schema, setSchema] = useState<Schema>();
  const [config, setConfig] = useState<Config>({});
  const [problems, setProblems] = useState<Problem[]>([]);
  const [preview, setPreview] = useState<Preview>();
  const [approved, setApproved] = useState(false);
  const [result, setResult] = useState<ApplyResult>();
  const [overwriteEdited, setOverwriteEdited] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const schemaFor = useRef("");
  const [engineLoaded, setEngineLoaded] = useState(!BROWSER_EDITION);
  const [progress, setProgress] = useState("");

  // Saved settings: saved projects, which one is open, and the fingerprint of
  // what was last loaded or saved (to show unsaved changes).
  const [projects, setProjects] = useState<SavedProject[]>([]);
  const [repos, setRepos] = useState<Repo[]>([]);
  const [defaults, setDefaults] = useState<Config | null>(null);
  const [current, setCurrent] = useState("");
  const [deleted, setDeleted] = useState<{ name: string; id: string; movedTo: string }>();
  const [baseline, setBaseline] = useState("");
  const [saved, setSaved] = useState<{ at: string }>();
  const [autoState, setAutoState] = useState<"" | "saving" | "failed">("");
  const [autoError, setAutoError] = useState("");

  const canUseDefaults = BROWSER_EDITION || !!info?.per_project;

  /** Loads the form for cfg. clean=true marks the result as "no unsaved changes". */
  const loadSchema = useCallback(async (cfg: Config, clean = false) => {
    schemaFor.current = selectionKey(cfg);
    const s = await api.schema(cfg);
    delete s["$schema"]; // the engine validates against 2020-12; the form only needs the shape
    const pruned = prune(cfg, s);
    setSchema(s);
    setConfig(pruned);
    if (clean) setBaseline(fingerprint(s, pruned));
  }, []);

  const refreshHome = useCallback(async () => {
    setProjects(await api.projects());
    setDefaults(await api.defaults().catch(() => null));
    setRepos(await api.repos().catch(() => []));
  }, []);

  useEffect(() => {
    if (!token) return;
    const start = BROWSER_EDITION
      ? loadEngine((got, total) => setProgress(total ? `${Math.round((got / total) * 100)}%` : `${(got / 1048576).toFixed(1)} MB`)).then(() => setEngineLoaded(true))
      : Promise.resolve();
    start.then(() => api.info()).then(async (i) => {
      setInfo(i);
      await loadSchema(i.detection.suggested, true);
      await refreshHome();
      const r = parseRoute(window.location.hash);
      // Only a non-start address changes the page: the user may already have moved on.
      if (r.to === "project") await openRoute.current(r.name);
      else if (r.to === "assess" || r.to === "modernize" || r.to === "migrate") { setAssessId(r.id); setView(r.to); }
      else if (r.to !== "home") setView(r.to);
      setRouted(true);
    }).catch((e) => setError(errText(e)));
  }, [token, loadSchema, refreshHome]);

  const pages = useMemo(() => (schema ? sectionsFor(schema) : []), [schema]);
  const reviewPage = pages.length;
  const inProject = view !== "home" && view !== "guide" && view !== "supported" && view !== "prefs" && view !== "assess" && view !== "modernize" && view !== "migrate" && !isList(view);
  const dirty = inProject && !!schema && baseline !== "" && fingerprint(schema, config) !== baseline;

  // Warn before closing the tab with unsaved settings.
  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => { e.preventDefault(); e.returnValue = ""; };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);

  // Every change is saved automatically, shortly after typing stops, once
  // the project has been saved under its name. A new project is first saved
  // by Next or Save (so half-typed names do not create folders), and a
  // renamed project by Save (which moves it to the new name).
  const name = config.project?.name ?? "";
  const autoSave = view === "settings" && dirty && current !== "" && name === current;
  const latest = useRef(config);
  latest.current = config;
  useEffect(() => {
    if (!autoSave) return;
    const t = window.setTimeout(async () => {
      setAutoState("saving");
      try {
        const snapshot = latest.current;
        const r = await writeSettings(snapshot);
        if (!r.ok) throw new Error(r.problems.map((p) => `${p.path}: ${p.message}`).join("; "));
        setProblems(r.problems);
      } catch (e) {
        setAutoState("failed");
        setAutoError(errText(e));
      }
    }, 700);
    return () => window.clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [autoSave, config]);

  const resetDerived = () => {
    setPreview(undefined);
    setApproved(false);
    setResult(undefined);
    setOverwriteEdited(false);
  };

  const confirmDiscard = () => !dirty || window.confirm("You have unsaved changes. Discard them?");

  /** Wraps an async action with the busy flag and error reporting. */
  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError(undefined);
    try {
      await fn();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  /** Opens the wizard on cfg. Existing projects are checked at once so every page shows its status. */
  const startProject = async (cfg: Config, name: string, existing: boolean, note?: string) => {
    setDeleted(undefined);
    resetDerived();
    setSaved(undefined);
    setAutoState("");
    setNotice(note);
    await loadSchema(cfg, true);
    setCurrent(name);
    setPage(0);
    if (existing) {
      // Existing projects open on the overview, with an Edit link per section.
      const p = await api.preview(cfg);
      setProblems(p.problems ?? []);
      const secs = sectionsFor(await api.schema(cfg));
      setChecked(new Set(secs.map((s) => s.id)));
      setPage(secs.length);
    } else {
      setProblems([]);
      setChecked(new Set());
    }
    setView("settings");
    setModule("generate");
    window.scrollTo(0, 0);
  };

  const newProject = () => run(async () => {
    const base = structuredClone(defaults ?? info?.detection.suggested ?? {});
    if (canUseDefaults) base.project = { ...(base.project ?? {}), name: "" };
    await startProject(base, "", false);
  });
  const openProject = (name: string, at?: Module) => run(async () => {
    const r = await api.load(name);
    if (r.recovered) await api.save(r.config, name); // write the settings file now, so the project keeps them
    await startProject(r.config, name, true, r.recovered
      ? "This project was generated before settings were saved, so only its CI system, language, cloud and registry could be recovered. Other values are back to their defaults: check each section; your changes are saved as you go."
      : undefined);
    if (at) setModule(at);
  });
  // A sample opens as a new, unsaved project. If its project name is already
  // taken, it gets the first free "-2", "-3"... so saving never replaces a project.
  const openSample = (sample: Sample) => run(async () => {
    const cfg = structuredClone(sample.config);
    const taken = new Set(projects.map((p) => p.name));
    const base = cfg.project?.name ?? "sample";
    let name = base;
    for (let i = 2; taken.has(name); i++) name = `${base}-${i}`;
    cfg.project = { ...(cfg.project ?? {}), name };
    // Opens on the overview, so every setting and Preview pipeline are one click away.
    await startProject(cfg, "", true, `Started from the sample "${sample.title}" (example values). Change what differs for your service, then press Save to keep it as a project.`);
  });
  // A repository GP Studio did not generate: start a golden-path pipeline from
  // the settings detected in it, on top of the starting settings.
  const openFromRepo = (repo: Repo) => run(async () => {
    const cfg: Config = structuredClone(defaults ?? {});
    for (const [section, value] of Object.entries(repo.suggested ?? {})) {
      cfg[section] = value && typeof value === "object" ? { ...(cfg[section] ?? {}), ...value } : value;
    }
    const taken = new Set(projects.map((p) => p.name));
    const base = cfg.project?.name || "app";
    let name = base;
    for (let i = 2; taken.has(name); i++) name = `${base}-${i}`;
    cfg.project = { ...(cfg.project ?? {}), name };
    await startProject(cfg, "", false, `Started from what was detected in ${repo.dir}. Your existing pipeline is not changed: GP Studio writes the new one into its own folder for you to review.`);
  });
  // Assess's suggested settings (a complete gpstudio.yaml proposal): open Generate on them.
  const openFromSettings = (settings: Config, from: string) => run(async () => {
    const cfg: Config = structuredClone(settings);
    const taken = new Set(projects.map((p) => p.name));
    const base = cfg.project?.name || "app";
    let name = base;
    for (let i = 2; taken.has(name); i++) name = `${base}-${i}`;
    cfg.project = { ...(cfg.project ?? {}), name };
    await startProject(cfg, "", true, `Started from what Assess read in ${from}. Your pipeline is not changed: check each section, then Save to keep this as a project and preview the golden-path pipeline.`);
  });
  const repoOf = (id: string) => repos.find((r) => r.id === id);
  const projectRepoId = info?.per_project ? `project:${current}` : "dir";
  const repoModule = (m: "assess" | "modernize" | "migrate", r: Repo) => { setAssessId(r.id); setView(m); window.scrollTo(0, 0); };
  const copyProject = (name: string) => run(async () => startProject(withoutProjectValues((await api.load(name)).config), "", false));

  /** Leaves the open project for a top-level page. Leaving saves; it never discards without asking. */
  const leaveTo = (to: Page) => run(async () => {
    try {
      if (dirty && NAME_RE.test(name) && (current === "" || name === current)) {
        const r = await writeSettings(config);
        if (!r.ok) throw new Error(`Not saved: ${r.problems.map((p) => p.message).join("; ")}`);
      } else if (!confirmDiscard()) return;
      setView(to);
      window.scrollTo(0, 0);
      if (to === "home") await refreshHome();
    } finally {
      setRouteTick((t) => t + 1);
    }
  });
  const goHome = () => leaveTo("home");
  const goGuide = () => leaveTo("guide");

  // Opening a project from the address (reload, Back/Forward) only opens saved projects.
  const openRoute = useRef<(name: string) => Promise<void>>(async () => {});
  openRoute.current = async (n: string) => {
    const ps = await api.projects().catch(() => []);
    if (ps.some((p) => p.name === n)) await openProject(n);
    else setView("home");
  };

  // Keep the address in step with the page, and follow Back and Forward.
  useEffect(() => {
    if (!routed) return;
    const want = routeFor(view, current, assessId);
    const have = window.location.hash;
    if (have === want) return;
    // The first address, and saving a new project (#/new becomes #/p/<name>),
    // name the page already shown, so they add no history entry.
    const samePage = have === "" || (have === "#/new" && want.startsWith("#/p/"));
    if (samePage) history.replaceState(null, "", want);
    else history.pushState(null, "", want);
  }, [view, current, routeTick, routed, assessId]);
  useEffect(() => {
    const onPop = () => {
      if (!routed) return;
      const r = parseRoute(window.location.hash);
      if (r.to === "project") {
        if (!(inProject && r.name === current)) openRoute.current(r.name);
      } else if (r.to === "assess" || r.to === "modernize" || r.to === "migrate") {
        if (inProject) { leaveTo("home"); return; }
        setAssessId(r.id);
        setView(r.to);
      } else if (r.to !== view) {
        if (inProject) leaveTo(r.to);
        else setView(r.to);
      }
    };
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  });

  const onChange = (e: IChangeEvent) => {
    const next = { ...config, ...(e.formData as Config) };
    setConfig(next);
    resetDerived();
    setSaved(undefined);
    if (selectionKey(next) !== schemaFor.current) loadSchema(next).catch((err) => setError(errText(err)));
  };

  /** Writes cfg with every default filled in, so the saved file lists each value. */
  const writeSettings = async (cfg: Config) => {
    const r = await api.save(schema ? withDefaults(schema, cfg) : cfg, current);
    if (!r.ok) {
      // Nothing was saved (e.g. the name belongs to another project): show why on the first page.
      setProblems(r.problems);
      setChecked((c) => new Set(c).add(pages[0].id));
      setPage(0);
    }
    if (r.ok && schema) {
      setBaseline(fingerprint(schema, cfg));
      setSaved({ at: new Date().toLocaleTimeString() });
      setCurrent(cfg.project?.name ?? "");
      setAutoState("");
    }
    return r;
  };

  /** Saves when there is something to save and a valid name, then returns what still stops generation. */
  const saveAndCheck = async (force = false): Promise<Problem[]> => {
    const name = config.project?.name ?? "";
    if ((dirty || force) && NAME_RE.test(name)) {
      const r = await writeSettings(config);
      if (!r.ok) throw new Error(`Not saved: ${r.problems.map((p) => p.message).join("; ")}`);
      setProblems(r.problems);
      return r.problems;
    }
    const p = await api.preview(config);
    setProblems(p.problems ?? []);
    return p.problems ?? [];
  };

  const runSave = () => run(async () => {
    const name = config.project?.name ?? "";
    if (!NAME_RE.test(name)) {
      setProblems([{ path: "project.name", message: "needed to save: lowercase letters, digits and hyphens, 2-63 characters" }]);
      setChecked((c) => new Set(c).add(pages[0].id));
      setPage(0);
      return;
    }
    await saveAndCheck(true);
  });

  const goPage = (i: number) => run(async () => {
    if (i === reviewPage) {
      await saveAndCheck();
      setChecked(new Set(pages.map((p) => p.id)));
    }
    setPage(i);
    window.scrollTo(0, 0);
  });

  /** Next: save, check this page, and move on only if it has nothing to fix. */
  const next = () => run(async () => {
    const found = await saveAndCheck();
    const pg = pages[page];
    setChecked((c) => new Set(c).add(pg.id));
    if (problemsIn(found, pg, page === 0).length === 0) {
      const to = page + 1;
      if (to === reviewPage) setChecked(new Set(pages.map((p) => p.id)));
      setPage(to);
      window.scrollTo(0, 0);
    }
  });

  // Ctrl+S / Cmd+S saves while editing settings.
  const saveRef = useRef(runSave);
  saveRef.current = runSave;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s" && view === "settings") {
        e.preventDefault();
        saveRef.current();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [view]);

  const firstPageWithProblems = (ps: Problem[]) => Math.max(0, pages.findIndex((pg, i) => problemsIn(ps, pg, i === 0).length > 0));

  const runPreview = () => run(async () => {
    await saveAndCheck();
    const p = await api.preview(config);
    setPreview(p);
    setProblems(p.problems ?? []);
    if (p.ok) setView("architecture");
    else setPage(firstPageWithProblems(p.problems ?? []));
  });

  const useAsDefaults = () => run(async () => {
    if (!schema) return;
    const d = withoutProjectValues(withDefaults(schema, config));
    const where = await api.setDefaults(d);
    setDefaults(d);
    setNotice(`New projects will now start with these settings (saved in ${where}). Project name, repository and image name are left out.`);
  });

  const deleteProject = (name: string) => run(async () => {
    const msg = BROWSER_EDITION
      ? `Delete project "${name}"? Its saved settings are removed from this browser. You can undo this right after.`
      : `Delete project "${name}"?\n\nIts folder (settings and generated files, including any edits you made there) is moved to ${info?.detection.dir}/.deleted. You can undo this right after, or get the folder back from there later.`;
    if (!window.confirm(msg)) return;
    const r = await api.remove(name);
    setDeleted({ name, id: r.id, movedTo: r.moved_to });
    await refreshHome();
  });

  const undoDelete = () => run(async () => {
    if (!deleted) return;
    await api.restore(deleted.id);
    setDeleted(undefined);
    await refreshHome();
  });

  const clearDefaults = () => run(async () => {
    if (!window.confirm("New projects will start from the built-in defaults again. Continue?")) return;
    await api.setDefaults(null);
    setDefaults(null);
  });

  const runApply = () => run(async () => {
    const r = await api.apply(config, current, overwriteEdited);
    if (!r.ok) {
      setProblems(r.problems ?? []);
      setPage(firstPageWithProblems(r.problems ?? []));
      setView("settings");
      return;
    }
    setResult(r);
    if (!BROWSER_EDITION && schema) {
      // Apply also writes the settings file.
      setBaseline(fingerprint(schema, config));
      setCurrent(config.project?.name ?? "");
    }
  });

  const pg = page < reviewPage ? pages[page] : undefined;
  const pgSchema = useMemo(() => (schema && pg ? pageSchema(schema, pg) : undefined), [schema, pg]);
  const pgUi = useMemo(() => (schema && pg ? pageUiSchema(schema, pg) : {}), [schema, pg]);
  const pgData = useMemo(() => (pg ? Object.fromEntries(pg.keys.filter((k) => config[k] !== undefined).map((k) => [k, config[k]])) : {}), [pg, config]);
  const pgErrors = useMemo(() => (pg && checked.has(pg.id) ? toErrorSchema(problemsIn(problems, pg, page === 0)) : {}), [pg, checked, problems, page]);
  const full = useMemo(() => (schema ? withDefaults(schema, config) : {}), [schema, config]);
  const willChange = (f: FileView) => f.status === "create" || f.status === "update" || f.status === "remove" || (f.status === "edited" && overwriteEdited);
  const pending = (preview?.files ?? []).filter(willChange).length;
  const edited = (preview?.files ?? []).filter((f) => f.status === "edited");
  const canGo = (v: View) => v === "settings" || (v === "architecture" && !!preview?.ok) || ((v === "files" || v === "apply") && approved && !!preview?.ok);

  const d = info?.detection;
  const where = BROWSER_EDITION ? "this browser" : info?.per_project ? `${d?.dir}/<project>/gpstudio.yaml` : `${d?.dir}/gpstudio.yaml`;
  const defaultsSummary = useMemo(() => {
    if (!defaults || !schema) return "";
    return Object.entries(SELECTORS)
      .map(([s, k]) => {
        const id = defaults?.[s]?.[k];
        return schema.properties?.[s]?.properties?.[k]?.oneOf?.find((o: any) => o.const === id)?.title ?? id;
      })
      .filter(Boolean)
      .join(" · ");
  }, [defaults, schema]);

  const saveStatus = autoState === "failed"
    ? <span className="bad">✖ Could not save: {autoError}</span>
    : autoState === "saving" || (autoSave && dirty)
    ? <span className="muted">Saving…</span>
    : dirty && current !== "" && name !== current
    ? <span className="unsaved">● Project renamed · press Save to rename it to {name || "…"}</span>
    : dirty
    ? <span className="unsaved">● Not saved yet · press Next or Save to create the project</span>
    : saved
      ? <span className="saved-ok">✔ Saved at {saved.at}</span>
      : current
        ? <span className="muted">Saved</span>
        : <span className="muted">Not saved yet · press Next or Save to create the project</span>;

  if (!token) {
    return (
      <main className="center">
        <h1>GP Studio</h1>
        <p>Open the link printed in the terminal by <code>gpstudio ui</code>. It contains a one-time key that protects this local page.</p>
      </main>
    );
  }

  if (!engineLoaded) {
    return (
      <main className="center">
        <h1>GP Studio</h1>
        {error ? <p className="bad">{error}</p> : <p>Loading the pipeline engine into this tab… {progress}</p>}
        <p className="muted small">It runs entirely in your browser. Nothing you enter is sent anywhere.</p>
      </main>
    );
  }

  const title = current || config.project?.name || "New project";
  return (
    <div className="app">
      <header className="top">
        <button className="brand" onClick={goHome} title="Back to the start page"><Wordmark name={info?.name ?? "GP Studio"} /></button>
        {info?.tagline && <span className="tagline">{info.tagline}</span>}
        <span className="ver">v{info?.version} · templates {info?.template_set}</span>
        <nav className="gnav" aria-label="Main">
          <button disabled={!routed} className={view === "home" || isList(view) || view === "assess" || view === "modernize" || view === "migrate" || inProject ? "cur" : ""} onClick={() => (inProject ? goHome() : setView("home"))} aria-current={view === "home" || isList(view) || view === "assess" || view === "modernize" || view === "migrate" || inProject ? "page" : undefined}>Home</button>
          <button disabled={!routed} className={view === "supported" ? "cur" : ""} onClick={() => (inProject ? leaveTo("supported") : setView("supported"))} aria-current={view === "supported" ? "page" : undefined}>Supported</button>
          <button disabled={!routed} className={view === "prefs" ? "cur" : ""} onClick={() => (inProject ? leaveTo("prefs") : setView("prefs"))} aria-current={view === "prefs" ? "page" : undefined}>Settings</button>
          <button disabled={!routed} className={view === "guide" ? "cur" : ""} onClick={() => (inProject ? goGuide() : setView("guide"))} aria-current={view === "guide" ? "page" : undefined}>Guide</button>
        </nav>
        {inProject && <span className="crumb">› {title}</span>}
        <span className="grow" />
        {BROWSER_EDITION ? <div className="repo">Browser edition: files are downloaded as a ZIP</div> : <div className="repo" title={d?.dir}>Output: <code>{d?.dir}{info?.per_project ? "/<project>" : ""}</code></div>}
        <div className="local" title={info?.privacy}>🔒 {BROWSER_EDITION ? "Runs in this tab" : "Local only"} · no telemetry</div>
      </header>

      {inProject && <ModuleTabs current={module} onSelect={setModule} onHome={goHome} disabled={busy} />}
      {inProject && module === "generate" && (
        <nav className="stepper" aria-label="Steps">
          {STEPS.map((s, i) => (
            <button key={s.view} className={`stp ${s.view === view ? "cur" : ""}`} disabled={!canGo(s.view) || busy} onClick={() => setView(s.view)} aria-current={s.view === view ? "step" : undefined}>
              <span className="num">{i + 1}</span> {s.label}
            </button>
          ))}
        </nav>
      )}

      {error && <div className="error" role="alert">{error}</div>}

      <main className="content">
        {inProject && module === "assess" && (
          current
            ? <AssessView key={current} repoId={projectRepoId} name={current} onModernize={() => setModule("modernize")} onMigrate={() => setModule("migrate")} {...assessFiles(projectRepoId)} />
            : <section><h2>Assess</h2><p>Save this pipeline first (press <b>Save</b> on Generate): Assess reads the files in the project's folder.</p></section>
        )}
        {inProject && module === "modernize" && (
          current
            ? <ModernizeView key={current} repoId={projectRepoId} name={current} onAssess={() => setModule("assess")} />
            : <section><h2>Modernize</h2><p>Save this pipeline first (press <b>Save</b> on Generate).</p></section>
        )}
        {inProject && module === "migrate" && (
          current
            ? <MigrateView key={current} repoId={projectRepoId} name={current} from={config.ci?.system} available={info?.available ?? []} onAssess={() => setModule("assess")} />
            : <section><h2>Migrate</h2><p>Save this pipeline first (press <b>Save</b> on Generate). To move it to another CI system before you save, change the CI system in Generate.</p></section>
        )}

        {view === "supported" && (
          <Supported name={info?.name ?? "GP Studio"} templateSet={info?.template_set ?? ""} available={info?.available ?? []} comingNext={info?.coming_next ?? []} />
        )}

        {view === "assess" && (
          <>
            <button className="link back-link" onClick={() => setView("list-assess")}>← Assess</button>
            <AssessView key={assessId} repoId={assessId} name={repoOf(assessId)?.name ?? assessId} onStart={openFromSettings} onModernize={() => setView("modernize")} onMigrate={() => setView("migrate")} {...assessFiles(assessId)} />
          </>
        )}
        {view === "modernize" && (
          <>
            <button className="link back-link" onClick={() => setView("list-modernize")}>← Modernize</button>
            <ModernizeView key={assessId} repoId={assessId} name={repoOf(assessId)?.name ?? assessId} dir={repoOf(assessId)?.dir} onAssess={() => setView("assess")}
              onAdopt={repoOf(assessId) ? () => openFromRepo(repoOf(assessId)!) : undefined} />
          </>
        )}

        {view === "migrate" && (
          <>
            <button className="link back-link" onClick={() => setView("list-migrate")}>← Migrate</button>
            <MigrateView key={assessId} repoId={assessId} name={repoOf(assessId)?.name ?? assessId} dir={repoOf(assessId)?.dir} from={repoOf(assessId)?.ci}
              available={info?.available ?? []} onAssess={() => setView("assess")} onSettings={openFromSettings} />
          </>
        )}

        {view === "prefs" && (
          <Settings
            info={info}
            section={settingsSection}
            onSection={setSettingsSection}
            canUseDefaults={canUseDefaults}
            hasDefaults={!!defaults}
            defaultsSummary={defaultsSummary}
            defaultsWhere={BROWSER_EDITION ? "this browser" : `${d?.dir ?? ""}/gpstudio-defaults.yaml`}
            busy={busy}
            onClearDefaults={clearDefaults}
            folder={BROWSER_EDITION ? "a ZIP download" : `${d?.dir ?? ""}${info?.per_project ? "/<project>" : ""}`}
          />
        )}

        {view === "guide" && (
          <section className="guide" aria-label="Guide">
            <About
              name={info?.name ?? "GP Studio"}
              features={info?.features ?? []}
              tips={info?.tips ?? []}
              steps={info?.steps ?? []}
              fill={{
                sections: pages.map((p) => p.title.toLowerCase()).join(", "),
                output: BROWSER_EDITION
                  ? "Download the files as a ZIP"
                  : info?.per_project ? "Files are written to `output/<project>/`" : `Files are written to \`${d?.dir ?? ""}\``,
              }}
              open
              onToggle={() => {}}
            />
            <div className="actions"><button className="primary" onClick={() => setView("home")}>Back to pipelines</button></div>
          </section>
        )}

        {(view === "home" || isList(view)) && (
          <>
            {d?.config_error && <div className="error" role="alert">Saved settings could not be read: {d.config_error}</div>}
            {BROWSER_EDITION && (
              <p className="muted small banner">
                Browser edition: the engine runs inside this page. Settings stay in this browser; at the end you download the files as a ZIP.
                Until the tool is approved for client work, use fake or already-approved values only.
              </p>
            )}
            <Home
              page={isList(view) ? (view.slice(5) as Module) : "home"}
              onPage={(p) => { setView(p === "home" ? "home" : `list-${p}`); window.scrollTo(0, 0); }}
              templateSet={info?.template_set ?? ""}
              name={info?.name ?? "GP Studio"}
              samples={info?.samples ?? []}
              available={info?.available ?? []}
              repos={repos}
              perProject={!!info?.per_project}
              onFromRepo={openFromRepo}
              onRepoModule={repoModule}
              onProjectModule={(m, n) => openProject(n, m)}
              onReposChanged={BROWSER_EDITION ? undefined : () => api.repos().then(setRepos).catch(() => {})}
              onSample={openSample}
              projects={projects}
              defaults={defaults}
              defaultsSummary={defaultsSummary}
              canUseDefaults={canUseDefaults}
              where={where}
              folder={BROWSER_EDITION ? "this browser" : d?.dir ?? ""}
              busy={busy}
              onNew={newProject}
              onOpen={openProject}
              onCopy={copyProject}
              onDelete={canUseDefaults ? deleteProject : undefined}
              deleted={deleted}
              onUndo={undoDelete}
              onClearDefaults={clearDefaults}
              onGuide={() => setView("guide")}
            />
          </>
        )}

        {module === "generate" && view === "settings" && schema && (
          <div className="wizard">
            <ol className="sections" aria-label="Sections">
              {[...pages, { id: "review", title: "Review", keys: [], intro: "" }].map((s, i) => {
                const n = i < reviewPage ? problemsIn(problems, s, i === 0).length : 0;
                const state = i === page ? "cur" : i < reviewPage && checked.has(s.id) ? (n ? "bad" : "ok") : "";
                return (
                  <li key={s.id}>
                    <button className={`sec ${state}`} onClick={() => goPage(i)} disabled={busy} aria-current={i === page ? "step" : undefined}>
                      <span className="dot">{state === "ok" ? "✓" : state === "bad" ? "!" : i + 1}</span>
                      <span>{s.title}</span>
                      {state === "bad" && <span className="count">{n}</span>}
                    </button>
                  </li>
                );
              })}
            </ol>

            <section className="page" aria-label={pg?.title ?? "Review"}>
              {pg && pgSchema ? (
                <>
                  <h2>{pg.title}</h2>
                  <p className="muted intro">{pg.intro}</p>
                  {checked.has(pg.id) && problemsIn(problems, pg, page === 0).length > 0 && (
                    <div className="error" role="alert">Please fix the highlighted fields to continue.</div>
                  )}
                  <Form
                    key={pg.id}
                    schema={pgSchema}
                    uiSchema={pgUi}
                    formData={pgData}
                    validator={validator}
                    onChange={onChange}
                    extraErrors={pgErrors}
                    templates={FORM_TEMPLATES}
                    noHtml5Validate
                    showErrorList={false}
                  />
                </>
              ) : (
                <>
                  <div className="review-top">
                    <div>
                      <h2>Review</h2>
                      <p className="muted intro">
                        {problems.length === 0 ? "Everything needed is filled in. Check the values, then preview the pipeline." : `${problems.length} setting${problems.length === 1 ? "" : "s"} still need${problems.length === 1 ? "s" : ""} attention before files can be generated.`}
                      </p>
                    </div>
                    {canUseDefaults && (
                      <button onClick={useAsDefaults} disabled={busy} title="New projects will start with these choices; project name, repository and image name are left out">
                        Use as starting settings
                      </button>
                    )}
                  </div>
                  {notice && <div className="ok small-ok" role="status">{notice}</div>}
                  <Review schema={schema} config={full} pages={pages} problems={problems} onEdit={(i) => goPage(i)} />
                </>
              )}

              <div className="savebar">
                <div className="status" role="status">{saveStatus}</div>
                <button onClick={runSave} disabled={busy} title="Save settings (Ctrl+S)">Save</button>
                {page > 0 && <button onClick={() => goPage(page - 1)} disabled={busy}>Back</button>}
                {page < reviewPage ? (
                  <button className="primary" onClick={next} disabled={busy}>{busy ? "Checking…" : page === reviewPage - 1 ? "Review" : "Next"}</button>
                ) : (
                  <button className="primary" onClick={runPreview} disabled={busy || problems.length > 0}>{busy ? "Checking…" : "Preview pipeline"}</button>
                )}
              </div>
            </section>
          </div>
        )}

        {module === "generate" && view === "architecture" && preview?.pipeline && (
          <>
            <Architecture pipeline={preview.pipeline} text={preview.architecture ?? ""} drawio={preview.drawio} />
            <div className="actions">
              <button onClick={() => setView("settings")}>Back to settings</button>
              <button className="primary" onClick={() => { setApproved(true); setView("files"); }}>Confirm architecture</button>
            </div>
          </>
        )}

        {module === "generate" && view === "files" && preview?.files && (
          <>
            {preview.notes && preview.notes.length > 0 && (
              <div className="warnings" role="note">
                <b>Left over from SecureFlow (this tool's earlier name):</b>
                <ul>{preview.notes.map((n) => <li key={n}>{n}</li>)}</ul>
              </div>
            )}
            <Files files={preview.files} />
            <div className="actions">
              <button onClick={() => setView("architecture")}>Back to architecture</button>
              <button className="primary" disabled={pending === 0 && edited.length === 0} onClick={() => setView("apply")}>{pending ? `Review and apply ${pending} changes` : edited.length ? "Review edited files" : "Nothing to change"}</button>
            </div>
          </>
        )}

        {module === "generate" && view === "apply" && preview?.files && (
          <section aria-label="Apply">
            <h2>Apply</h2>
            {!result ? (
              <>
                {BROWSER_EDITION ? (
                  <p>
                    This downloads a ZIP with <b>{pending}</b> files. Unpack it into the root of your repository and review the changes with
                    <code>git diff</code> before committing. If you already have an exceptions list (<code>.gpstudio/trivyignore.yaml</code>), keep yours.
                  </p>
                ) : (
                  <p>
                    This changes <b>{pending}</b> files in <code>{preview.dir ?? d?.dir}</code>. Existing files you own (such as the exceptions list) are never overwritten.
                    Nothing is committed or pushed.
                  </p>
                )}
                <ul className="plain">
                  {preview.files.filter(willChange).map((f) => (
                    <li key={f.path}>
                      <span className={`mark st-${f.status}`}>{f.status === "create" ? "+" : f.status === "remove" ? "-" : "~"}</span> <code>{f.path}</code>
                      {f.status === "remove" && <span className="muted small"> deleted: no longer generated</span>}
                    </li>
                  ))}
                </ul>
                {!BROWSER_EDITION && edited.length > 0 && (
                  <div className="warnings">
                    <p>
                      {edited.length === 1 ? "One generated file was" : `${edited.length} generated files were`} changed by hand since the last apply
                      and {edited.length === 1 ? "is" : "are"} kept as {edited.length === 1 ? "it is" : "they are"}: {edited.map((f, i) => <span key={f.path}>{i ? ", " : ""}<code>{f.path}</code></span>)}.
                      The Files step shows what would change.
                    </p>
                    <label><input type="checkbox" checked={overwriteEdited} onChange={(e) => setOverwriteEdited(e.target.checked)} /> Overwrite {edited.length === 1 ? "it" : "them"} with the generated version</label>
                  </div>
                )}
                <div className="actions">
                  <button onClick={() => setView("files")}>Back to files</button>
                  <button className="primary" disabled={busy} onClick={runApply}>{busy ? "Preparing…" : BROWSER_EDITION ? "Download ZIP" : "Write files"}</button>
                </div>
              </>
            ) : (
              <>
                <div className="ok" role="status">{BROWSER_EDITION ? <>✔ Saved <code>{result.written[0]}</code> to {result.dir}. Unpack it into your repository root.</> : <>✔ Wrote {result.written.length} files to <code>{result.dir}</code>{result.removed?.length ? <>, removed {result.removed.length}</> : null}{result.kept?.length ? <>, kept {result.kept.length} edited by hand</> : null}.</>}</div>
                <ul className="plain">
                  {result.written.map((w) => <li key={w}><code>{w}</code></li>)}
                  {(result.removed ?? []).map((w) => <li key={w}><span className="mark st-remove">-</span> <code>{w}</code></li>)}
                  {(result.kept ?? []).map((w) => <li key={w}><span className="mark st-edited">!</span> <code>{w}</code> <span className="muted small">kept as you edited it</span></li>)}
                </ul>
                <h3>Next steps</h3>
                <CodeView path="NEXT_STEPS.md" content={(preview.files.find((f) => f.path.endsWith("NEXT_STEPS.md"))?.content ?? "").replace(/^<!--[\s\S]*?-->\n/, "")} />
                <div className="actions">
                  <button onClick={goHome}>Back to all pipelines</button>
                </div>
              </>
            )}
          </section>
        )}
      </main>
    </div>
  );
}
