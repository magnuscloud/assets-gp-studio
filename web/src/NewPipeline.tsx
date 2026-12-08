import type { AvailableSection, Sample } from "./api";
import SampleTable, { facetCols, verifyCol } from "./SampleTable";

interface Props {
  samples: Sample[];
  available: AvailableSection[]; // kept for callers; the table's labels come with each sample
  busy: boolean;
  onBlank: () => void;
  onSample: (s: Sample) => void;
  onClose: () => void;
}

const COLS = [...facetCols<Sample>((s) => s.facets), verifyCol<Sample>((s) => s.badge)];

/**
 * "+ New pipeline": start blank or from a starter sample, picked from the
 * shared sample table (filter by CI system, app stack, cloud, target and
 * end-to-end verification; verified first).
 */
export default function NewPipeline({ samples, busy, onBlank, onSample, onClose }: Props) {
  const nVerified = samples.filter((s) => s.badge?.level).length;
  return (
    <section className="new-pipeline" aria-label="New pipeline">
      <div className="np-head">
        <h2>Start blank or from a sample?</h2>
        <button onClick={onClose} disabled={busy}>Cancel</button>
      </div>

      <div className="np-grid">
        <div className="sample np-blank">
          <h4>Blank pipeline</h4>
          <p className="sample-setup">Your starting settings, or the built-in secure defaults</p>
          <p>Answer each section yourself. Every answer has a secure default.</p>
          <button className="primary" onClick={onBlank} disabled={busy}>Start blank</button>
        </div>
      </div>

      {samples.length > 0 && (
        <>
          <div className="np-samples-head">
            <b>Starter samples</b>
            <span className="muted small"> Example values; nothing is saved until you press Save. {nVerified} of {samples.length} have a pipeline tested end to end on real CI{nVerified ? " (hover a badge for the run)" : ""}.</span>
          </div>
          <SampleTable label="Starter samples" rows={samples} rowKey={(s) => s.id} title={(s) => s.title} about={(s) => s.text}
            cols={COLS} defaultSort="verified" onOpen={onSample} busy={busy}
            actions={(s) => <button onClick={() => onSample(s)} disabled={busy}>Open</button>} />
        </>
      )}
    </section>
  );
}
