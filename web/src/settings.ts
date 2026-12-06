// Settings helpers shared by the wizard, the review page and the start page.
// Everything is derived from the schema the engine returns, so new modules
// and options need no UI changes.
import { getDefaultFormState, type ErrorSchema, type UiSchema } from "@rjsf/utils";
import validator from "./validator";
import type { Config, Problem, Schema } from "./api";

/** One wizard page: one or more top-level config sections. */
export interface Section { id: string; title: string; keys: string[]; intro: string }

const BASE_SECTIONS: Section[] = [
  { id: "project", title: "Project", keys: ["project", "ci"], intro: "Name the project and choose the CI system the pipeline runs on." },
  { id: "build", title: "Build", keys: ["language", "container"], intro: "How the application is built and packaged into a container image." },
  { id: "cloud", title: "Cloud and registry", keys: ["cloud", "registry"], intro: "Where the signed image is pushed, and the cloud account the pipeline signs in to with short-lived OIDC credentials (no stored keys)." },
  { id: "mirror", title: "Image mirror", keys: ["mirror"], intro: "Optional. Leave it empty to pull scanner and base images from public registries." },
  { id: "security", title: "Security gates", keys: ["security"], intro: "What the pipeline checks and what fails the build. The defaults follow the GP Studio standard." },
  { id: "deploy", title: "Deploy", keys: ["deploy"], intro: "Optional. Choose a target to deploy each tested image to the first environment from CI, then to each later one from a separate CD pipeline with approvals (by default DEV, then INT and PROD; add QA, UAT or others under Environments). The target infrastructure must already exist. Amazon ECS: cluster and service names are set on each deploy environment in the CI system, not here. Kubernetes: Argo CD or Flux in each cluster applies what the pipeline commits; the pipeline holds no cluster credentials." },
];

/** The wizard pages for a schema; sections no page claims get an "Other" page. */
export function sectionsFor(schema: Schema): Section[] {
  const claimed = new Set(BASE_SECTIONS.flatMap((s) => s.keys));
  const known = Object.keys(schema.properties ?? {});
  const pages = BASE_SECTIONS.map((s) => ({ ...s, keys: s.keys.filter((k) => known.includes(k)) })).filter((s) => s.keys.length > 0);
  const rest = known.filter((k) => !claimed.has(k));
  if (rest.length) pages.push({ id: "other", title: "Other", keys: rest, intro: "Further options." });
  return pages;
}

/** The field that picks a module in each section. */
export const SELECTORS: Record<string, string> = { ci: "system", language: "id", cloud: "provider", registry: "type", deploy: "target" };

/** Which modules a config selects; a change means the schema must be refetched. */
export const selectionKey = (c: Config) => Object.entries(SELECTORS).map(([s, k]) => c?.[s]?.[k] ?? "").join("|");

/** Values that belong to one project only. They are left out of starting settings and copies. */
export const PROJECT_SPECIFIC: [string, string][] = [["project", "name"], ["ci", "repository"], ["registry", "repository"], ["container", "image_name"]];

export function withoutProjectValues(cfg: Config): Config {
  const out = structuredClone(cfg);
  for (const [sec, key] of PROJECT_SPECIFIC) if (out[sec] && typeof out[sec] === "object") delete out[sec][key];
  return out;
}

/** Field order: module selector, required fields, other choices, switches last. */
export function fieldOrder(sec: string, def: any): string[] {
  const req = new Set<string>(def.required ?? []);
  const rank = (k: string) => (k === SELECTORS[sec] ? 0 : req.has(k) ? 1 : def.properties[k].type === "boolean" ? 3 : 2);
  return Object.keys(def.properties).sort((a, b) => rank(a) - rank(b) || a.localeCompare(b));
}

/** Drops "examples" from a section's fields. They are shown as placeholders
 *  (pageUiSchema); left in, the form adds them as a browser suggestion list,
 *  which makes a text box look like a drop-down. */
function withoutExamples(def: any): any {
  if (!def?.properties) return def;
  const props = Object.fromEntries(Object.entries<any>(def.properties).map(([k, p]) => {
    if (!p || !("examples" in p)) return [k, p];
    const { examples: _drop, ...rest } = p;
    return [k, rest];
  }));
  return { ...def, properties: props };
}

/** The schema for one wizard page: only its sections. */
export function pageSchema(schema: Schema, page: Section): Schema {
  const props = Object.fromEntries(page.keys.map((k) => [k, withoutExamples(schema.properties[k])]));
  return { type: "object", properties: props, required: (schema.required ?? []).filter((r: string) => page.keys.includes(r)) };
}

/** Field order and example hints (from the schema's "examples") for one page. */
export function pageUiSchema(schema: Schema, page: Section): UiSchema {
  const ui: UiSchema = { "ui:order": page.keys, "ui:submitButtonOptions": { norender: true } };
  for (const sec of page.keys) {
    const def = schema.properties?.[sec];
    if (!def?.properties) continue;
    const s: UiSchema = { "ui:order": fieldOrder(sec, def) };
    for (const [k, p] of Object.entries<any>(def.properties)) {
      if (Array.isArray(p.examples) && p.examples.length) s[k] = { "ui:placeholder": `e.g. ${p.examples[0]}` };
      // Lists of objects (deploy environments): one compact row per item,
      // reorderable; the list's own description explains the fields.
      if (p.type === "array" && p.items?.properties) {
        s[k] = { "ui:options": { orderable: true }, items: { "ui:order": fieldOrder("", p.items) } };
      }
    }
    ui[sec] = s;
  }
  return ui;
}

/** Drops values the current schema does not define (e.g. Java options after switching to Node). */
export function prune(data: Config, schema: Schema): Config {
  const out: Config = {};
  for (const [sec, def] of Object.entries<any>(schema.properties ?? {})) {
    if (data[sec] === undefined) continue;
    if (def.type === "object" && def.properties && typeof data[sec] === "object") {
      out[sec] = Object.fromEntries(Object.entries(data[sec]).filter(([k]) => k in def.properties));
    } else out[sec] = data[sec];
  }
  return out;
}

/** A config with every default filled in. */
export const withDefaults = (schema: Schema, cfg: Config): Config => getDefaultFormState(validator, schema, cfg, schema) as Config;

/** JSON with sorted keys, so two configs compare equal whatever the key order. */
function stable(v: unknown): string {
  if (Array.isArray(v)) return `[${v.map(stable).join(",")}]`;
  if (v && typeof v === "object") return `{${Object.keys(v).sort().map((k) => `${JSON.stringify(k)}:${stable((v as any)[k])}`).join(",")}}`;
  return JSON.stringify(v ?? null);
}

/** Compares configs after defaults, for "unsaved changes". */
export const fingerprint = (schema: Schema, cfg: Config) => stable(withDefaults(schema, cfg));

/** The problems that belong to a page. Root-level problems belong to the first page. */
export const problemsIn = (problems: Problem[], page: Section, first: boolean) =>
  problems.filter((p) => (p.path ? page.keys.includes(p.path.split(".")[0]) : first));

/** Turns engine problems ("cloud.region") into rjsf errors shown next to fields. */
export function toErrorSchema(problems: Problem[]): ErrorSchema {
  const root: any = {};
  for (const p of problems) {
    let node = root;
    for (const part of p.path ? p.path.split(".") : []) node = node[part] ??= {};
    (node.__errors ??= []).push(friendly(p.message));
  }
  return root;
}

/** Engine messages in plain words: a pattern mismatch points at the field's hint. */
export const friendly = (msg: string) =>
  /does not match pattern/.test(msg) ? (/^'' /.test(msg) ? "required" : "not in the expected format (see the hint above)") : msg;

/** A setting's value as text for the review page. */
export function display(def: any, v: unknown): string {
  if (v === undefined || v === null || v === "") return "—";
  if (Array.isArray(def?.oneOf)) {
    const o = def.oneOf.find((c: any) => c.const === v);
    if (o?.title) return o.title;
  }
  if (typeof v === "boolean") return v ? "On" : "Off";
  if (typeof v === "object") {
    const entries = Object.entries(v as object);
    return entries.length ? entries.map(([k, x]) => `${k} → ${x}`).join("\n") : "—";
  }
  return String(v);
}
