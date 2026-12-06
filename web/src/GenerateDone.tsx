import { BROWSER_EDITION, type ApplyResult, type FileView } from "./api";
import CodeView from "./CodeView";

/** Generate's last step: what was written, removed or kept, and the next steps. */
export default function GenerateDone(props: { files: FileView[]; result?: ApplyResult; busy: boolean; onBack: () => void; onHome: () => void }) {
  const { files, result, busy, onBack, onHome } = props;
  return (
    <section aria-label="Apply">
      <h2>Apply</h2>
      {!result ? (
        <>
          <p className="muted">{busy ? (BROWSER_EDITION ? "Preparing the ZIP…" : "Writing files…") : "The files were not written."}</p>
          {!busy && <div className="actions"><button onClick={onBack}>Back to review</button></div>}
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
          <CodeView path="NEXT_STEPS.md" content={(files.find((f) => f.path.endsWith("NEXT_STEPS.md"))?.content ?? "").replace(/^<!--[\s\S]*?-->\n/, "")} />
          <div className="actions">
            <button onClick={onHome}>Back to all pipelines</button>
          </div>
        </>
      )}
    </section>
  );
}
