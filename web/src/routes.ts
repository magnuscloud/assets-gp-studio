import type { Module } from "./Modules";

/**
 * "home", "supported", "prefs" (the Settings page, #/settings), "guide" and
 * "assess", "modernize" and "migrate" (one repository's screens, #/assess/<id>,
 * #/modernize/<id>, #/migrate/<id>) are top-level pages; the rest are the Generate steps of an open project, whose
 * first step is also called "settings".
 */
export type Page = "home" | "supported" | "prefs" | "guide" | "assess" | "modernize" | "migrate" | ListPage;
/** A module's own page: #/generate, #/assess, #/modernize, #/migrate. */
export type ListPage = `list-${Module}`;
export const isList = (v: string): v is ListPage => v.startsWith("list-");
export type View = Page | "settings" | "architecture" | "files" | "apply";
export const STEPS: { view: View; label: string }[] = [
  { view: "settings", label: "Settings" },
  { view: "architecture", label: "Architecture" },
  { view: "files", label: "Review and apply" },
  { view: "apply", label: "Done" },
];
export const NAME_RE = /^[a-z0-9][a-z0-9-]{1,62}$/;

/**
 * Hash routes for the top-level pages, so Back, Forward and reload work:
 * #/ start page, #/supported, #/settings, #/guide, #/p/<name> a saved project (opens on Generate),
 * #/new an unsaved one (reload goes to the start page).
 */
export const routeFor = (view: View, current: string, assessId = "") =>
  isList(view) ? `#/${view.slice(5)}` : view === "assess" || view === "modernize" || view === "migrate" ? `#/${view}/${encodeURIComponent(assessId)}` : view === "home" ? "#/" : view === "guide" ? "#/guide" : view === "supported" ? "#/supported" : view === "prefs" ? "#/settings" : current ? `#/p/${encodeURIComponent(current)}` : "#/new";
export type RepoPage = "assess" | "modernize" | "migrate";
export const parseRoute = (hash: string): { to: Exclude<Page, RepoPage> } | { to: "project"; name: string } | { to: RepoPage; id: string } => {
  hash = hash.split("?")[0]; // a sample table's filters follow "?"
  const a = hash.match(/^#\/(assess|modernize|migrate)\/([^/]+)$/);
  if (a) return { to: a[1] as RepoPage, id: decodeURIComponent(a[2]) };
  const l = hash.match(/^#\/(generate|assess|modernize|migrate)$/);
  if (l) return { to: `list-${l[1] as Module}` };
  const m = hash.match(/^#\/p\/([^/]+)$/);
  if (m) return { to: "project", name: decodeURIComponent(m[1]) };
  return { to: hash === "#/guide" ? "guide" : hash === "#/supported" ? "supported" : hash === "#/settings" ? "prefs" : "home" };
};
