import { useState } from "react";
import type { FileView } from "./api";
import CodeView, { DiffView } from "./CodeView";

const LABEL: Record<FileView["status"], string> = {
  create: "new", update: "changed", unchanged: "unchanged", keep: "yours, kept",
  edited: "edited by hand", remove: "removed", stale: "no longer generated",
};
const MARK: Record<FileView["status"], string> = { create: "+", update: "~", unchanged: "=", keep: "=", edited: "!", remove: "-", stale: "!" };
const NOTE: Partial<Record<FileView["status"], string>> = {
  edited: "Changed by hand since GP Studio last wrote it, so it is kept. The Apply step can overwrite it.",
  remove: "No longer generated (a setting turned it off) and unchanged since, so applying deletes it.",
  stale: "No longer generated, but changed by hand, so it is kept. Delete it if it is no longer used.",
};

export default function Files({ files }: { files: FileView[] }) {
  const [sel, setSel] = useState(files.find((f) => f.path.startsWith(".github/") || f.path.startsWith(".gitlab/") || f.path.startsWith(".azure-pipelines/") || f.path.startsWith(".jenkins/"))?.path ?? files[0]?.path);
  const [tab, setTab] = useState<"content" | "diff">("content");
  const [copied, setCopied] = useState("");
  const file = files.find((f) => f.path === sel);
  const counts = files.reduce<Record<string, number>>((a, f) => ((a[f.status] = (a[f.status] ?? 0) + 1), a), {});

  return (
    <section aria-label="Files">
      <h2>Files</h2>
      <p className="muted">
        {counts.create ?? 0} new · {counts.update ?? 0} changed · {(counts.unchanged ?? 0) + (counts.keep ?? 0)} unchanged
        {counts.remove ? ` · ${counts.remove} to remove` : ""}
        {counts.edited || counts.stale ? ` · ${(counts.edited ?? 0) + (counts.stale ?? 0)} edited by hand, kept` : ""}.
        Nothing is written until you apply.
      </p>
      <div className="files">
        <ul className="tree" role="listbox" aria-label="Generated files">
          {files.map((f) => (
            <li key={f.path} role="option" aria-selected={f.path === sel} className={f.path === sel ? "sel" : ""} onClick={() => setSel(f.path)}>
              <span className={`mark st-${f.status}`}>{MARK[f.status]}</span>
              <span className="fpath">{f.path}</span>
              <span className={`badge st-${f.status}`}>{LABEL[f.status]}</span>
            </li>
          ))}
        </ul>
        {file && (
          <div className="viewer">
            <div className="tabs" role="tablist">
              <button role="tab" aria-selected={tab === "content"} className={tab === "content" ? "on" : ""} onClick={() => setTab("content")}>Content</button>
              <button role="tab" aria-selected={tab === "diff"} className={tab === "diff" ? "on" : ""} onClick={() => setTab("diff")} disabled={!file.diff}>
                Diff{!file.diff ? " (no changes)" : ""}
              </button>
              <button onClick={() => navigator.clipboard.writeText(file.content).then(() => setCopied(file.path), () => setCopied(""))}>{copied === file.path ? "Copied" : "Copy"}</button>
              {file.seed && <span className="muted small">This file is yours: created once, never overwritten.</span>}
              {NOTE[file.status] && <span className="muted small">{NOTE[file.status]}</span>}
            </div>
            {(tab === "diff" || !file.content) && file.diff ? <DiffView diff={file.diff} /> : <CodeView path={file.path} content={file.content} />}
          </div>
        )}
      </div>
    </section>
  );
}
