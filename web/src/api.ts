// API client. Every call carries the one-time token from the launch link.
import { saveZip, wasmApi } from "./wasm";
const TOKEN_KEY = "gpstudio-token";
export const TOKEN_HEADER = "X-GPStudio-Token";

let token: string | null = null;

/** Reads the token from the URL fragment once, then removes it from the address bar. */
export function initToken(): string | null {
  if (__WASM__) return "browser-edition";
  const m = window.location.hash.match(/token=([0-9a-f]{64})/);
  if (m) {
    sessionStorage.setItem(TOKEN_KEY, m[1]);
    history.replaceState(null, "", window.location.pathname);
  }
  token = sessionStorage.getItem(TOKEN_KEY);
  return token;
}

/** "up", "down" (server stopped; retrying) or "stale" (a later run does not know this tab). */
export type ServerState = "up" | "down" | "stale";

/**
 * Keeps one request open to /api/live. When the server restarts (a new
 * instance id), the tab reloads; when the new run has a new token, the old one
 * is traded for it at /api/renew first. Retries about once a second while the
 * server is down, and at once when the tab comes back into view. Returns a
 * function that stops watching.
 */
export function watchServer(onState: (s: ServerState) => void): () => void {
  let stopped = false;
  let instance = "";
  let wake: () => void = () => {};
  const ctl = new AbortController();
  const nudge = () => wake();
  const pause = (ms: number) => new Promise<void>((r) => { const t = setTimeout(r, ms); wake = () => { clearTimeout(t); r(); }; });
  const reload = () => { stopped = true; window.location.reload(); };
  document.addEventListener("visibilitychange", nudge);
  window.addEventListener("focus", nudge);
  window.addEventListener("online", nudge);
  (async () => {
    while (!stopped && token) {
      try {
        const res = await fetch(`/api/live?instance=${instance}`, { headers: { [TOKEN_HEADER]: token }, cache: "no-store", signal: ctl.signal });
        if (res.status === 401) {
          const r = await fetch("/api/renew", { method: "POST", headers: { [TOKEN_HEADER]: token, "Content-Type": "application/json" }, body: "{}", signal: ctl.signal });
          const d = await r.json().catch(() => ({}));
          if (r.ok && /^[0-9a-f]{64}$/.test(d.token ?? "")) {
            sessionStorage.setItem(TOKEN_KEY, d.token);
            return reload();
          }
          onState("stale");
          return;
        }
        if (!res.ok) throw new Error(String(res.status));
        const d = await res.json();
        if (instance && d.instance !== instance) return reload();
        instance = d.instance;
        onState("up");
      } catch {
        if (stopped) return;
        onState("down");
        await pause(1000);
      }
    }
  })();
  return () => {
    stopped = true;
    ctl.abort();
    wake();
    document.removeEventListener("visibilitychange", nudge);
    window.removeEventListener("focus", nudge);
    window.removeEventListener("online", nudge);
  };
}

async function call<T>(method: "GET" | "POST", path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { [TOKEN_HEADER]: token ?? "" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error((data as { error?: string }).error ?? `${res.status} ${res.statusText}`);
  return data as T;
}

export type Config = Record<string, any>;
export type Schema = Record<string, any>;
export interface Problem { path: string; message: string }

export interface Detection {
  dir: string;
  language?: string;
  ci?: string;
  repository?: string;
  has_dockerfile: boolean;
  existing_pipelines: string[];
  config?: Config;
  config_error?: string;
  suggested: Config;
}

export interface AvailableSection { section: string; title: string; modules: { id: string; title: string }[] }
export interface FeatureCard { title: string; items: { text: string; tool?: string; version?: string }[] }
export interface Tip { title: string; text: string }
/** The Assess control catalogue, for Settings > Control catalogue. */
export interface Control { id: string; title: string; category: string; severity: string; level: number; evidence?: string; why: string; golden: string; fix: { kind: string; text: string }; refs?: string[] }
/** POST /api/assess: the gpstudio.assess/v1 report. */
export interface AssessFinding extends Omit<Control, "evidence"> { result: string; message: string; settings?: boolean; evidence?: { pos: { file: string; line?: number }; text?: string }[]; exception?: { control: string; reason: string; owner?: string; expires: string }; exception_expired?: boolean; effective_severity: string }
export interface AssessReport {
  schema: string; repo: string; platforms: { id: string; title: string; files: number }[]; profile: string; files: string[];
  unresolved: { ref: string; pos: { file: string; line?: number }; why?: string }[]; opaque: { ref: string; pos: { file: string; line?: number }; why?: string }[];
  score: number; coverage: number; level: number; level_title: string; blocked?: string[]; confirm?: string[];
  categories: { id: string; title: string; score: number; pass: number; partial: number; fail: number; unknown: number }[];
  findings: AssessFinding[]; recommendation?: string; recommendation_why?: string; suggested_settings?: Config;
}
/** POST /api/modernize: a change set (gpstudio.modernize/v1) for one repository. */
export interface ChangeSet {
  schema: string; repo: string; id: string;
  files: { path: string; before_sha256?: string; create?: boolean; diff: string; fixes: { control: string; line?: number; summary: string }[] }[];
  skipped: { control: string; title: string; kind: string; why: string }[]; notes?: string[];
  writable: boolean; score: number; written?: string[];
}
/** POST /api/migrate: a plan (gpstudio.migrate/v1) to move one repository's pipeline to another CI system. */
export interface MigratePlan {
  schema: string; repo: string; from: string[]; to: string; gpstudio_project: boolean;
  coverage: number; score_before: number; score_after: number; level_after: number; settings: Config;
  jobs: { job: string; file: string; line: number; does: string[]; status: string; to: string[]; note?: string }[];
  variables: { name: string; where?: string; status: string; why: string }[];
  added: { control: string; title: string; before: string }[];
  manual: { what: string; file?: string; line?: number; why: string }[];
  keep: string[]; files: { path: string; status: string; diff?: string }[]; notes?: string[];
  id: string; writable: boolean; written?: string[]; kept?: string[];
}
/** A client profile or exceptions file the person loaded: kept in this page only, sent as text. */
export interface LoadedFile { name: string; text: string }
export interface AssessOptions { profile?: string; exceptions?: string }
export interface ControlsInfo { categories: { id: string; title: string }[]; controls: Control[]; weights: Record<string, number>; levels: Record<number, string> }
/** A "Coming next" item; section is one of the Available sections (ci, language, cloud, registry, deploy). */
export interface RoadmapItem { text: string; section: string }
export interface Info { name: string; tagline?: string; version: string; template_set: string; detection: Detection; per_project?: boolean; privacy: string; available?: AvailableSection[]; features?: FeatureCard[]; tips?: Tip[]; steps?: Tip[]; coming_next?: RoadmapItem[]; samples?: Sample[]; controls?: ControlsInfo }

/** A starter sample from the template catalog (fake data). */
/** A repository with a pipeline GP Studio did not generate (GET /api/repos). */
/** id is what POST /api/assess takes ("ws:<name>", "dir" or "repo:N"); the browser never sends a path. */
/** The last Assess numbers the tool remembers for a folder (user cache; no findings). */
export interface AssessSummary { level: number; level_title: string; score: number; coverage: number; at: string }
export interface Repo { id: string; name: string; dir: string; added: boolean; kept?: boolean; demo?: boolean; title?: string; about?: string; badges?: DemoBadges; facets?: Facets; last_assess?: AssessSummary; project?: boolean; ci?: string; language?: string; repository?: string; pipelines: string[]; has_dockerfile: boolean; suggested: Config }

/** One end-to-end run on a real CI system and cloud, from templates/verification.yaml. */
export interface VerificationRun { id: string; module?: string; sample?: string; ci: string; cloud?: string; target?: string; registry?: string; level: "ci" | "ci-cd"; template_set: string; date: string; runs?: string[]; where?: string; tested: string; notes?: string[]; gaps?: string[]; current: boolean }
/** A sample's badge: level "" is "Not yet run"; current false means verified on an older version whose files have changed. */
export interface Badge { level: "" | "ci" | "ci-cd"; current: boolean; run?: VerificationRun }

/** A sample's labels for the sample table: CI system, app stack, cloud (empty when nothing deploys) and deploy targets. */
export interface Facets { ci: string; stack: string; cloud: string; targets: string[] }

export interface Sample { id: string; title: string; text: string; summary: string; config: Config; badge?: Badge; facets?: Facets }
/** A sample existing pipeline's runs: its modernized pipeline, and the pipeline it migrates to on each other CI system. */
export interface DemoBadges { modernize: Badge; migrate: Record<string, Badge> }

export interface Gate { Stage: string; Tool: string; Rule: string; Enforce: boolean }
export interface Step { ID: string; Name: string; Kind: string; Tool: string; ToolVersion: string; Gate: Gate | null; PublishOnly: boolean }
export interface Job { ID: string; Name: string; Purpose: string; Needs: string[] | null; PublishOnly: boolean; Permissions: string[]; Identity: string; Environment: string; StartsCD: boolean; Steps: Step[] }
export interface Identity { Name: string; Cloud: string; Trust: string; Permissions: string[]; UsedBy: string; Environment: string; Subject: string }
export interface Environment { Name: string; Title: string; Pipeline: string; Approval: boolean; Identity: string; Variables: { Name: string; Description: string }[] | null; Branch: string; StatusContext: string }
/** GitOps targets set GitOps ("argocd" or "flux") and the fields after it; ECS leaves them empty. */
export interface CD { Target: { ID: string; Title: string; Version: string }; Workflow: string; Environments: Environment[]; Jobs: Job[]; GitOps: string; GitOpsTitle: string; ManifestsDir: string; BranchPrefix: string; SyncStatus: boolean }
export interface Pipeline {
  Project: string;
  DefaultBranch: string;
  /** The CI system's words for environments, approvals and how CD runs. */
  /** Deploy roles can trust one environment (GitHub); false on GitLab. */
  EnvOIDC: boolean;
  Terms: { platform: string; environment: string; approval: string; cdRun: string; change: string; jobToken?: string };
  CI: { ID: string; Title: string; Version: string };
  Language: { ID: string; Title: string; Version: string };
  Cloud: { ID: string; Title: string; Version: string };
  Registry: string;
  RegistryLogin: string;
  RegistryHost: string;
  RegistryHostVar: string;
  Repository: string;
  RepositoryVar: string;
  Mirrors: { From: string; To: string }[] | null;
  Runtime: { Name: string; Version: string };
  Variables: { Name: string; Description: string }[] | null;
  Secrets: { Name: string; Description: string }[] | null;
  Jobs: Job[];
  CD: CD | null;
  Identities: Identity[] | null;
  Artifacts: { Name: string; Description: string }[];
  Gates: Gate[];
  Warnings: string[] | null;
}

/** edited: changed by hand since the last apply (kept unless overwritten). remove: no longer generated, deleted on apply.
 * stale: no longer generated but edited by hand, so kept. */
export interface FileView { path: string; status: "create" | "update" | "unchanged" | "keep" | "edited" | "remove" | "stale"; seed: boolean; content: string; diff?: string }
export interface Preview { ok: boolean; problems?: Problem[]; architecture?: string; drawio?: string; pipeline?: Pipeline; dir?: string; files?: FileView[]; notes?: string[] }
/** One past Assess, Modernize or Migrate run, kept in the user cache folder (GET /api/history). */
export interface HistoryEntry {
  module: "assess" | "modernize" | "migrate"; repo: string; name: string; dir: string; at: string;
  repeats?: number; first?: string; ci?: string[]; to?: string;
  score_before?: number; score_after: number; level: number; level_title: string; coverage: number;
  failing?: number; fixes?: string[]; files?: string[]; kept?: string[];
}
export interface ApplyResult { ok: boolean; problems?: Problem[]; written: string[]; removed?: string[]; kept?: string[]; dir: string }
export interface SavedProject {
  name: string; dir: string; summary?: string; updated?: string; no_settings?: boolean;
  modules?: Record<string, string>; template_set?: string; outdated?: boolean; edited?: string[]; missing?: string[]; last_assess?: AssessSummary;
}
/** ok=false: nothing saved, problems say why. ok=true: saved; problems must still be fixed before generating. */
export interface SaveResult { ok: boolean; problems: Problem[]; file?: string }

/** True in the browser edition (engine compiled to WebAssembly, no local server). */
export const BROWSER_EDITION: boolean = __WASM__;

const serverApi = {
  info: () => call<Info>("GET", "/api/info"),
  /** Repositories with pipelines GP Studio did not generate; read only. */
  repos: () => call<Repo[]>("GET", "/api/repos"),
  /** Add repository: the one request that sends a path, typed by the person. Listed read-only and kept for later runs. */
  addRepo: (path: string) => call<Repo>("POST", "/api/repos/add", { path }),
  removeRepo: (id: string) => call<{ removed: string }>("POST", "/api/repos/remove", { id }),
  /** Past runs of one module, newest first. */
  history: (module: "assess" | "modernize" | "migrate") => call<HistoryEntry[]>("GET", `/api/history?module=${module}`),
  /** Puts a sample existing pipeline's working copy back as shipped. */
  resetDemo: (id: string) => call<Repo>("POST", "/api/demos/reset", { id }),
  /** Assess one repository by id (read only). */
  assess: (repo: string, opt: AssessOptions = {}) => call<AssessReport>("POST", "/api/assess", { repo, ...opt }),
  assessExport: (repo: string, format: "md" | "html" | "sarif", opt: AssessOptions = {}) => call<{ format: string; filename: string; content: string }>("POST", "/api/assess", { repo, format, ...opt }),
  /** Preview fixes as a change set; writes nothing. */
  modernize: (repo: string, controls?: string[]) => call<ChangeSet>("POST", "/api/modernize", { repo, controls }),
  /** Write the previewed change set (id) after the person confirmed it. */
  modernizeApply: (repo: string, controls: string[] | undefined, id: string) => call<ChangeSet>("POST", "/api/modernize/apply", { repo, controls, id, approved: true }),
  migrate: (repo: string, to: string) => call<MigratePlan>("POST", "/api/migrate", { repo, to }),
  migrateApply: (repo: string, to: string, id: string, overwrite = false) => call<MigratePlan>("POST", "/api/migrate/apply", { repo, to, id, approved: true, overwrite_edited: overwrite }),
  schema: (config: Config) => call<Schema>("POST", "/api/schema", { config }),
  preview: (config: Config) => call<Preview>("POST", "/api/preview", { config }),
  /** original: the name the project was opened or last saved under; "" for a new project. */
  /** overwriteEdited: also replace generated files that were changed by hand since the last apply. */
  apply: (config: Config, original: string, overwriteEdited = false) =>
    call<ApplyResult>("POST", "/api/apply", { config, original, architecture_approved: true, overwrite_edited: overwriteEdited }),
  projects: () => call<{ projects: SavedProject[] }>("GET", "/api/projects").then((r) => r.projects),
  /** recovered: the project had no settings file; modules were read from its lock file. */
  load: (name: string) => call<{ config: Config; recovered?: boolean }>("POST", "/api/load", { name }),
  /** original: as for apply. A new or renamed project is refused if its name is taken; a renamed one is moved, not copied. */
  save: (config: Config, original: string) => call<SaveResult>("POST", "/api/save", { config, original }),
  /** Moves a project out of the list; returns an id for restore. */
  remove: (name: string) => call<{ id: string; moved_to: string }>("POST", "/api/delete", { name }),
  restore: (id: string) => call<{ name: string }>("POST", "/api/restore", { id }).then((r) => r.name),
  /** Starting settings for new projects, or null if none are saved. */
  defaults: () => call<{ config: Config | null }>("GET", "/api/defaults").then((r) => r.config),
  /** Saves starting settings; null clears them. */
  setDefaults: (config: Config | null) => call<{ ok: boolean; file: string }>("POST", "/api/defaults", { config: config ?? {} }).then((r) => r.file),
};

/** Browser edition: settings are kept in this browser's local storage. */
const STORE_PREFIX = "gpstudio.project.";
const DEFAULTS_KEY = "gpstudio.defaults";
const STAMP_PREFIX = "gpstudio.updated.";
const DELETED_PREFIX = "gpstudio.deleted.";

/** Moves projects saved under the tool's earlier name (SecureFlow) to the current keys, once. */
function migrateLegacyStorage() {
  if (!__WASM__) return;
  const OLD = "secureflow.";
  try {
    for (const k of Object.keys(localStorage)) {
      if (!k.startsWith(OLD)) continue;
      const next = "gpstudio." + k.slice(OLD.length);
      if (localStorage.getItem(next) === null) localStorage.setItem(next, localStorage.getItem(k) ?? "");
      localStorage.removeItem(k);
    }
  } catch {
    // storage unavailable: nothing to move
  }
}
migrateLegacyStorage();
const SELECTORS: [string, string][] = [["ci", "system"], ["language", "id"], ["cloud", "provider"], ["registry", "type"], ["deploy", "target"]];
const NAME_RE = /^[a-z0-9][a-z0-9-]{1,62}$/;

/** The problem for a new or renamed project whose name an existing project has (same text as the server's). */
export const nameTaken = (name: string): Problem => ({ path: "project.name", message: `a project named ${name} already exists: open it, or choose another name` });

/** Browser edition: same calls, answered by the in-tab engine; "apply" offers a ZIP download. */
const browserApi: typeof serverApi = {
  info: () => wasmApi.info(),
  schema: (config) => wasmApi.schema(config),
  preview: (config) => wasmApi.preview(config),
  apply: async (config) => {
    const z = await wasmApi.zip(config);
    if (!z.ok) return { ok: false, problems: z.problems, written: [], dir: "" };
    const outcome = await saveZip(z.filename, z.base64);
    if (outcome !== "saved") throw new Error(outcome === "declined" ? "Download cancelled." : "Downloads are not available in this view. Open the page on claude.ai in a desktop browser, or copy files from the Files step.");
    return { ok: true, written: [z.filename], dir: "your Downloads folder" };
  },
  repos: async () => [] as Repo[], // the browser edition sees no folders
  addRepo: async (): Promise<Repo> => { throw new Error("Adding a repository needs the installed tool"); },
  removeRepo: async (): Promise<{ removed: string }> => { throw new Error("Adding a repository needs the installed tool"); },
  history: async () => [] as HistoryEntry[],
  resetDemo: async (): Promise<Repo> => { throw new Error("Samples need the installed tool"); },
  assess: async (): Promise<AssessReport> => { throw new Error("Assess runs in the installed tool"); },
  assessExport: async (): Promise<{ format: string; filename: string; content: string }> => { throw new Error("Assess runs in the installed tool"); },
  modernize: async (): Promise<ChangeSet> => { throw new Error("Modernize runs in the installed tool"); },
  modernizeApply: async (): Promise<ChangeSet> => { throw new Error("Modernize runs in the installed tool"); },
  migrate: async (): Promise<MigratePlan> => { throw new Error("Migrate runs in the installed tool"); },
  migrateApply: async (): Promise<MigratePlan> => { throw new Error("Migrate runs in the installed tool"); },
  projects: async () =>
    Object.keys(localStorage)
      .filter((k) => k.startsWith(STORE_PREFIX))
      .map((k) => k.slice(STORE_PREFIX.length))
      .filter((n) => NAME_RE.test(n))
      .sort()
      .map((name) => {
        let summary = "";
        try {
          const c = JSON.parse(localStorage.getItem(STORE_PREFIX + name) ?? "{}");
          summary = SELECTORS.map(([s, k]) => c?.[s]?.[k]).filter((v) => v && v !== "none").join(" · ");
        } catch { /* unreadable entry: list it without a summary */ }
        return { name, dir: "this browser", summary, updated: localStorage.getItem(STAMP_PREFIX + name) ?? undefined };
      }),
  load: async (name) => {
    const raw = localStorage.getItem(STORE_PREFIX + name);
    if (!raw) throw new Error(`no saved settings for ${name}`);
    return { config: JSON.parse(raw), recovered: false };
  },
  save: async (config, original) => {
    const name = config?.project?.name ?? "";
    if (!NAME_RE.test(name)) {
      return { ok: false, problems: [{ path: "project.name", message: "needed to save: lowercase letters, digits and hyphens, 2-63 characters" }] };
    }
    if (name !== original && localStorage.getItem(STORE_PREFIX + name) !== null) {
      return { ok: false, problems: [nameTaken(name)] };
    }
    localStorage.setItem(STORE_PREFIX + name, JSON.stringify(config));
    localStorage.setItem(STAMP_PREFIX + name, new Date().toISOString());
    if (original && original !== name) {
      // Renamed: move the project, as the local edition moves its folder.
      localStorage.removeItem(STORE_PREFIX + original);
      localStorage.removeItem(STAMP_PREFIX + original);
    }
    const p = await wasmApi.preview(config);
    return { ok: true, problems: p.ok ? [] : (p.problems ?? []), file: "this browser's local storage" };
  },
  remove: async (name) => {
    const id = `${name}@${Date.now()}`;
    localStorage.setItem(DELETED_PREFIX + id, JSON.stringify({ name, config: localStorage.getItem(STORE_PREFIX + name), at: localStorage.getItem(STAMP_PREFIX + name) }));
    localStorage.removeItem(STORE_PREFIX + name);
    localStorage.removeItem(STAMP_PREFIX + name);
    return { id, moved_to: "" };
  },
  restore: async (id) => {
    const raw = localStorage.getItem(DELETED_PREFIX + id);
    if (!raw) throw new Error("nothing to restore");
    const d = JSON.parse(raw);
    if (localStorage.getItem(STORE_PREFIX + d.name)) throw new Error(`a project named ${d.name} exists again`);
    if (d.config) localStorage.setItem(STORE_PREFIX + d.name, d.config);
    if (d.at) localStorage.setItem(STAMP_PREFIX + d.name, d.at);
    localStorage.removeItem(DELETED_PREFIX + id);
    return d.name;
  },
  defaults: async () => {
    const raw = localStorage.getItem(DEFAULTS_KEY);
    return raw ? JSON.parse(raw) : null;
  },
  setDefaults: async (config) => {
    if (config) localStorage.setItem(DEFAULTS_KEY, JSON.stringify(config));
    else localStorage.removeItem(DEFAULTS_KEY);
    return "this browser's local storage";
  },
};

export const api = BROWSER_EDITION ? browserApi : serverApi;
