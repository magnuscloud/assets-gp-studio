import { useState, type ReactNode } from "react";
import CodeView, { DiffView } from "./CodeView";

/**
 * The shared review-and-apply step (docs/design/ui-redesign.md section 7),
 * used by Generate, Modernize and Migrate so all three show changes and ask
 * for approval the same way: a file list with a status per file, the diff (or
 * content) of the chosen file, a note per file where there is one, and one
 * bar with "I reviewed …", the overwrite-edited choice when it applies, and
 * the apply button. Folders the UI may not write show the command instead.
 */

export type FileStatus = "create" | "update" | "unchanged" | "keep" | "edited" | "remove" | "stale";

export interface ReviewFile {
  path: string;
  status: FileStatus | string;
  diff?: string;
  content?: string; // shown on the Content tab, when there is one
  seed?: boolean; // created once, never overwritten
  detail?: ReactNode; // shown above the diff, e.g. which fixes touch this file
  count?: string; // short note in the list, e.g. "3 fixes"
}

const LABEL: Record<string, string> = {
  create: "new", update: "changed", unchanged: "unchanged", keep: "yours, kept",
  edited: "edited by hand", remove: "removed", stale: "no longer generated",
};
const MARK: Record<string, string> = { create: "+", update: "~", unchanged: "=", keep: "=", edited: "!", remove: "-", stale: "!" };
const NOTE: Record<string, string> = {
  edited: "Changed by hand since GP Studio last wrote it, so it is kept unless you choose to overwrite edited files below.",
  remove: "No longer generated and unchanged since, so applying deletes it.",
  stale: "No longer generated, but changed by hand, so it is kept. Delete it if it is no longer used.",
  keep: "Yours: kept as it is.",
};

interface Props {
  files: ReviewFile[];
  /** Text over the list: what applying does, and where. */
  intro?: ReactNode;
  /** Files GP Studio writes; false shows readOnly instead of the apply bar. */
  writable: boolean;
  readOnly?: ReactNode;
  /** Overwrite files edited by hand: shown when any file is "edited". */
  overwrite?: { value: boolean; onChange: (v: boolean) => void };
  confirm?: string; // the "I reviewed" label
  applyLabel: string;
  busy: boolean;
  disabled?: boolean; // e.g. nothing to write yet
  onApply: () => void;
  back?: { label: string; onClick: () => void };
  /** Hide files with nothing to do (unchanged), as Modernize and Migrate do. */
  hideUnchanged?: boolean;
  /** Offer "Download patch" (all diffs as one file), for review through the team's own process. */
  patchName?: string;
  /** Which view opens first for a file that has both (Generate prefers content). */
  prefer?: "diff" | "content";
}

export default function ReviewApply({ files: all, intro, writable, readOnly, overwrite, confirm = "I reviewed every file's changes", applyLabel, busy, disabled, onApply, back, hideUnchanged, prefer = "diff", patchName }: Props) {
  const files = hideUnchanged ? all.filter((f) => f.status !== "unchanged") : all;
  // Open on a changed CI file first, then any change, then the CI file.
  const changed = (f: ReviewFile) => f.status !== "unchanged" && f.status !== "keep";
  const ci = (f: ReviewFile) => /^\.(github\/workflows|gitlab|azure-pipelines|jenkins)\//.test(f.path) || f.path === ".gitlab-ci.yml" || f.path === "azure-pipelines.yml";
  const first = files.find((f) => changed(f) && ci(f)) ?? files.find(changed) ?? files.find(ci) ?? files[0];
  const [sel, setSel] = useState(first?.path);
  const [tab, setTab] = useState<"diff" | "content">(prefer);
  const [reviewed, setReviewed] = useState(false);
  const file = files.find((f) => f.path === sel) ?? files[0];
  const edited = files.filter((f) => f.status === "edited");
  const counts = files.reduce<Record<string, number>>((a, f) => ((a[f.status] = (a[f.status] ?? 0) + 1), a), {});
  const patch = files.map((f) => f.diff ?? "").filter(Boolean).join("\n");
  const download = () => {
    const a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob([patch.endsWith("\n") ? patch : patch + "\n"], { type: "text/x-patch" }));
    a.download = patchName ?? "changes.patch";
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  };
  const showContent = !!file?.content && (tab === "content" || !file?.diff);

  return (
    <section className="review-apply" aria-label="Review and apply">
      {intro}
      <p className="muted small">
        {counts.create ?? 0} new · {counts.update ?? 0} changed
        {counts.remove ? ` · ${counts.remove} to remove` : ""}
        {counts.edited || counts.stale ? ` · ${(counts.edited ?? 0) + (counts.stale ?? 0)} edited by hand` : ""}
        {(counts.unchanged ?? 0) + (counts.keep ?? 0) ? ` · ${(counts.unchanged ?? 0) + (counts.keep ?? 0)} unchanged or yours` : ""}. Nothing is written until you apply.
        {patchName && patch && <> <button className="link" onClick={download} title="All diffs as one file, to apply with git apply through your own review">Download patch</button></>}
      </p>
      {files.length === 0 ? (
        <p className="muted">Nothing to change.</p>
      ) : (
        <div className="files">
          <ul className="tree" role="listbox" aria-label="Files">
            {files.map((f) => (
              <li key={f.path} role="option" aria-selected={f.path === file?.path} className={f.path === file?.path ? "sel" : ""} onClick={() => setSel(f.path)}>
                <span className={`mark st-${f.status}`}>{MARK[f.status] ?? "~"}</span>
                <span className="fpath">{f.path}</span>
                {f.count && <span className="muted small">{f.count}</span>}
                <span className={`badge st-${f.status}`}>{LABEL[f.status] ?? f.status}</span>
              </li>
            ))}
          </ul>
          {file && (
            <div className="viewer">
              <div className="tabs" role="tablist">
                {file.content !== undefined && <button role="tab" aria-selected={showContent} className={showContent ? "on" : ""} onClick={() => setTab("content")}>Content</button>}
                <button role="tab" aria-selected={!showContent} className={!showContent ? "on" : ""} onClick={() => setTab("diff")} disabled={!file.diff}>Diff{!file.diff ? " (no changes)" : ""}</button>
                {file.seed && <span className="muted small">This file is yours: created once, never overwritten.</span>}
                {NOTE[file.status] && !(file.seed && file.status === "keep") && <span className="muted small">{NOTE[file.status]}</span>}
              </div>
              {file.detail && <div className="ra-detail">{file.detail}</div>}
              {showContent ? <CodeView path={file.path} content={file.content!} /> : file.diff ? <DiffView diff={file.diff} /> : <p className="muted small ra-empty">No changes to show.</p>}
            </div>
          )}
        </div>
      )}

      {writable ? (
        <div className="savebar ra-bar">
          <div className="status">
            <label><input type="checkbox" checked={reviewed} onChange={(e) => setReviewed(e.target.checked)} /> {confirm}</label>
            {overwrite && edited.length > 0 && (
              <label className="ra-overwrite" title={edited.map((f) => f.path).join("\n")}>
                <input type="checkbox" checked={overwrite.value} onChange={(e) => overwrite.onChange(e.target.checked)} /> Also overwrite {edited.length} file{edited.length === 1 ? "" : "s"} edited by hand
              </label>
            )}
          </div>
          {back && <button onClick={back.onClick} disabled={busy}>{back.label}</button>}
          <button className="primary" disabled={!reviewed || busy || disabled || files.length === 0} onClick={onApply}>{busy ? "Working…" : applyLabel}</button>
        </div>
      ) : (
        <>
          {readOnly && <div className="callout">{readOnly}</div>}
          {back && <div className="actions"><button onClick={back.onClick}>{back.label}</button></div>}
        </>
      )}
    </section>
  );
}
