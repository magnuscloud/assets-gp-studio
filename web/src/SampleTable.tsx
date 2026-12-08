import { useMemo, useState, type ReactNode } from "react";
import type { Badge, Facets } from "./api";
import VerifyBadge, { badgeLabel } from "./VerifyBadge";

/** One column: its label, the values it filters and sorts on, and how a cell looks. */
export interface Col<T> {
  key: string; // also the filter's name in the address (#/migrate?cloud=AWS)
  label: string;
  values: (r: T) => string[]; // a row may have several (a sample that deploys to two targets)
  render?: (r: T) => ReactNode; // default: the values, joined
  filter?: boolean; // a dropdown above the table
  rank?: (r: T) => number; // sort key instead of the text (higher first)
  stop?: boolean; // clicks inside the cell do not open the row (links, buttons)
}

interface Props<T> {
  label: string; // for screen readers: "Sample pipelines"
  rows: T[];
  rowKey: (r: T) => string;
  title: (r: T) => string;
  about?: (r: T) => string; // muted line under the title; searched too
  cols: Col<T>[];
  defaultSort?: string; // a column key; ranked columns sort highest first
  actions?: (r: T) => ReactNode;
  onOpen: (r: T) => void;
  busy?: boolean;
  noun?: string; // "sample"
}

/** The filters and sort kept in the address after "?", so a filtered view can be shared or reloaded. */
const readQuery = (): URLSearchParams => new URLSearchParams(window.location.hash.split("?")[1] ?? "");
const writeQuery = (q: URLSearchParams) => {
  const base = window.location.hash.split("?")[0] || "#/";
  const s = q.toString();
  history.replaceState(history.state, "", s ? `${base}?${s}` : base);
};
/** Whether the address names filters or a search (a module page opens its samples then). */
export const hasTableQuery = () => readQuery().toString() !== "";

/** Columns every sample table shares. */
export function facetCols<T>(facets: (r: T) => Facets | undefined, ciLabel = "CI system"): Col<T>[] {
  return [
    { key: "ci", label: ciLabel, values: (r) => (facets(r)?.ci ? [facets(r)!.ci] : []), filter: true },
    { key: "stack", label: "App stack", values: (r) => (facets(r)?.stack ? [facets(r)!.stack] : []), filter: true },
    { key: "cloud", label: "Cloud", values: (r) => (facets(r)?.cloud ? [facets(r)!.cloud] : []), filter: true, render: (r) => facets(r)?.cloud || <span className="muted">–</span> },
    { key: "target", label: "Target", values: (r) => facets(r)?.targets ?? [], filter: true, render: (r) => (facets(r)?.targets ?? []).map((t) => <span key={t} className={`chip st-target${/^None/.test(t) ? " st-none" : ""}`}>{t}</span>) },
  ];
}

/** Verified on the current templates first, CI + CD above CI, then older runs, then not run. */
const verifyRank = (b?: Badge) => (!b?.level ? 0 : !b.current ? 1 : b.level === "ci" ? 2 : 3);
const verifyValue = (b?: Badge) => (!b?.level ? "Not yet run" : !b.current ? "Older version" : badgeLabel(b));

/** The Verification column: the badge with its hover details, filtered by its state. */
export function verifyCol<T>(badge: (r: T) => Badge | undefined, sample?: "modernize" | "migrate"): Col<T> {
  return {
    key: "verified", label: "Verification", filter: true, stop: true,
    values: (r) => [verifyValue(badge(r))],
    rank: (r) => verifyRank(badge(r)),
    render: (r) => <VerifyBadge badge={badge(r)} sample={sample} />,
  };
}

/**
 * The sample table every module uses (Generate's starter samples, and the
 * sample existing pipelines on Assess, Modernize and Migrate): a search box
 * and a dropdown per filtered column, sortable headers, and a row click that
 * opens the sample. Filter options are the values the rows have.
 */
export default function SampleTable<T>({ label, rows, rowKey, title, about, cols, defaultSort, actions, onOpen, busy, noun = "sample" }: Props<T>) {
  const [q, setQ] = useState(readQuery);
  const set = (key: string, v: string) => {
    const n = new URLSearchParams(q);
    if (v) n.set(key, v);
    else n.delete(key);
    setQ(n);
    writeQuery(n);
  };
  const clear = () => {
    const n = new URLSearchParams();
    setQ(n);
    writeQuery(n);
  };
  const search = (q.get("q") ?? "").trim().toLowerCase();
  const sortKey = q.get("sort") ?? defaultSort ?? "";
  const desc = q.get("dir") ? q.get("dir") === "desc" : !!cols.find((c) => c.key === sortKey)?.rank;

  const options = useMemo(
    () => Object.fromEntries(cols.filter((c) => c.filter).map((c) => {
      const vals = [...new Set(rows.flatMap(c.values))];
      return [c.key, c.rank ? vals.sort((a, b) => {
        const ra = c.rank!(rows.find((r) => c.values(r).includes(a))!), rb = c.rank!(rows.find((r) => c.values(r).includes(b))!);
        return rb - ra;
      }) : vals.sort((a, b) => a.localeCompare(b))];
    })),
    [rows, cols],
  );

  const text = (r: T) => [title(r), about?.(r) ?? "", ...cols.flatMap((c) => c.values(r))].join(" ").toLowerCase();
  const shown = rows
    .filter((r) => cols.every((c) => !c.filter || !q.get(c.key) || c.values(r).includes(q.get(c.key)!)))
    .filter((r) => !search || search.split(/\s+/).every((w) => text(r).includes(w)));
  const col = cols.find((c) => c.key === sortKey);
  const sorted = col || sortKey === "title"
    ? [...shown].sort((a, b) => {
      const d = col?.rank ? col.rank(a) - col.rank(b) : (col ? col.values(a).join(", ") : title(a)).localeCompare(col ? col.values(b).join(", ") : title(b));
      return (desc ? -d : d) || title(a).localeCompare(title(b));
    })
    : shown;
  const sortBy = (key: string, ranked: boolean) => {
    const n = new URLSearchParams(q);
    const nextDesc = sortKey === key ? !desc : ranked;
    n.set("sort", key);
    n.set("dir", nextDesc ? "desc" : "asc");
    setQ(n);
    writeQuery(n);
  };
  const filtered = cols.some((c) => c.filter && q.get(c.key)) || !!search;
  const head = (key: string, text: string, ranked = false) => (
    <th key={key} aria-sort={sortKey === key ? (desc ? "descending" : "ascending") : undefined}>
      <button className="st-sort" onClick={() => sortBy(key, ranked)} title={`Sort by ${text.toLowerCase()}`}>
        {text}<span className="st-arrow" aria-hidden="true">{sortKey === key ? (desc ? " ▾" : " ▴") : ""}</span>
      </button>
    </th>
  );

  return (
    <div className="sample-table" aria-label={label} role="region">
      <div className="np-filters st-filters">
        <input type="search" className="st-search" placeholder={`Search ${noun}s`} aria-label={`Search ${noun}s`} value={q.get("q") ?? ""} onChange={(e) => set("q", e.target.value)} />
        {cols.filter((c) => c.filter).map((c) => (
          <label key={c.key}>
            {c.label}{" "}
            <select value={q.get(c.key) ?? ""} onChange={(e) => set(c.key, e.target.value)}>
              <option value="">All</option>
              {options[c.key].map((v: string) => <option key={v} value={v}>{v}</option>)}
            </select>
          </label>
        ))}
        {filtered && <button className="link" onClick={clear}>Clear filters</button>}
        <span className="muted small st-count" role="status">{sorted.length === rows.length ? `${rows.length} ${noun}s` : `${sorted.length} of ${rows.length} ${noun}s`}</span>
      </div>
      {sorted.length === 0 ? (
        <p className="muted">No {noun} matches. <button className="link" onClick={clear}>Clear filters</button></p>
      ) : (
        <table className="projects mp-table st-table">
          <thead>
            <tr>
              {head("title", noun[0].toUpperCase() + noun.slice(1))}
              {cols.map((c) => head(c.key, c.label, !!c.rank))}
              {actions && <th />}
            </tr>
          </thead>
          <tbody>
            {sorted.map((r) => (
              <tr key={rowKey(r)} className="clickable" onClick={() => !busy && onOpen(r)} title={`Open ${title(r)}`}>
                <td className="st-title">
                  <b>{title(r)}</b>
                  {about && <div className="muted small demo-about">{about(r)}</div>}
                </td>
                {cols.map((c) => (
                  <td key={c.key} onClick={c.stop ? (e) => e.stopPropagation() : undefined}>{c.render ? c.render(r) : c.values(r).join(", ") || <span className="muted">–</span>}</td>
                ))}
                {actions && <td className="row-actions" onClick={(e) => e.stopPropagation()}>{actions(r)}</td>}
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
