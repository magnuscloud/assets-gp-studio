import { useEffect, useState } from "react";
import { api, type AvailableSection, type HistoryEntry } from "./api";

type RepoModule = "assess" | "modernize" | "migrate";

const when = (iso?: string) => {
  if (!iso) return "";
  const d = new Date(iso);
  return isNaN(d.getTime()) ? "" : d.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
};

const SHOWN = 10;

const INTRO: Record<RepoModule, string> = {
  assess: "Every check, newest first. Checks that found the same result again are merged into one line.",
  modernize: "Every change set applied from this page: the fixes, the files written, and the score before and after (a fresh check after writing).",
  migrate: "Every migration applied from this page: from and to which CI system, the files written, and the score before and the score the new pipeline is expected to reach.",
};

/**
 * Past runs of one module on this computer (GET /api/history). `refresh`
 * changes whenever a run may have finished, so the list reloads.
 */
export default function History({ module, available, refresh, canOpen, onOpen }: {
  module: RepoModule; available: AvailableSection[]; refresh: unknown;
  canOpen: (id: string) => boolean; onOpen: (id: string) => void;
}) {
  const [list, setList] = useState<HistoryEntry[]>();
  const [all, setAll] = useState(false);
  const [open, setOpen] = useState(() => sessionStorage.getItem(`gpstudio-history-${module}`) !== "0");
  useEffect(() => { api.history(module).then(setList).catch(() => setList([])); }, [module, refresh]);
  const fold = (v: boolean) => { setOpen(v); sessionStorage.setItem(`gpstudio-history-${module}`, v ? "1" : "0"); };
  const ci = (id?: string) => (id ? available.find((a) => a.section === "ci")?.modules.find((m) => m.id === id)?.title ?? id : "");
  if (!list) return null;
  const rows = all ? list : list.slice(0, SHOWN);
  const score = (e: HistoryEntry) =>
    e.score_before === undefined ? <b>{e.score_after} / 100</b> : <>{e.score_before} → <b>{e.score_after}</b>{module === "migrate" && <span className="muted small"> expected</span>}</>;
  const files = (e: HistoryEntry) =>
    e.files?.length ? (
      <details>
        <summary>{e.files.length} file{e.files.length === 1 ? "" : "s"}{e.kept?.length ? `, ${e.kept.length} kept` : ""}</summary>
        <ul className="plain small">
          {e.files.map((f) => <li key={f}><code>{f}</code></li>)}
          {(e.kept ?? []).map((f) => <li key={f}><span className="mark st-edited">!</span> <code>{f}</code> <span className="muted">kept as edited</span></li>)}
        </ul>
      </details>
    ) : <span className="muted">none</span>;
  return (
    <section className="history" aria-label="History">
      <div className="projects-head">
        <h3>
          <button className="link fold" aria-expanded={open} onClick={() => fold(!open)}>
            {open ? "▾" : "▸"} History <span className="muted">({list.length})</span>
          </button>
        </h3>
        <span className="muted small">{INTRO[module]}</span>
      </div>
      {open && (list.length === 0 ? (
        <p className="muted">No runs yet on this computer.</p>
      ) : (
        <>
          <table className="mp-table history-table">
            <thead>
              <tr>
                <th>When</th>
                <th>Repository or pipeline</th>
                <th>{module === "migrate" ? "From → to" : "CI system"}</th>
                <th>Score</th>
                <th>Level{module === "migrate" ? " expected" : module === "modernize" ? " after" : ""}</th>
                {module === "assess" && <th>Coverage</th>}
                {module === "assess" && <th>Failing</th>}
                {module === "modernize" && <th>Fixes</th>}
                {module !== "assess" && <th>Files written</th>}
              </tr>
            </thead>
            <tbody>
              {rows.map((e, i) => (
                <tr key={`${e.at}-${e.dir}-${i}`}>
                  <td className="small">
                    {when(e.at)}
                    {e.repeats ? <div className="muted small" title={`First: ${when(e.first)}`}>checked {e.repeats + 1} times</div> : null}
                  </td>
                  <td>
                    {canOpen(e.repo) ? <button className="link" onClick={() => onOpen(e.repo)}>{e.name}</button> : <b>{e.name}</b>}
                    <div className="muted small"><code>{e.dir}</code></div>
                  </td>
                  <td className="small">{module === "migrate" ? <>{(e.ci ?? []).map(ci).join(", ") || "none"} → <b>{ci(e.to)}</b></> : (e.ci ?? []).map(ci).join(", ")}</td>
                  <td>{score(e)}</td>
                  <td className="small">{e.level_title}</td>
                  {module === "assess" && <td>{e.coverage}%</td>}
                  {module === "assess" && <td>{e.failing ?? 0}</td>}
                  {module === "modernize" && <td className="small">{(e.fixes ?? []).map((f) => <span key={f} className="chip">{f}</span>)}</td>}
                  {module !== "assess" && <td className="small">{files(e)}</td>}
                </tr>
              ))}
            </tbody>
          </table>
          {list.length > SHOWN && <button className="link" onClick={() => setAll(!all)}>{all ? "Show the latest only" : `Show all ${list.length}`}</button>}
        </>
      ))}
    </section>
  );
}
