import { useMemo, useState } from "react";
import type { AvailableSection, Sample } from "./api";
import { SELECTORS } from "./settings";
import VerifyBadge from "./VerifyBadge";

interface Props {
  samples: Sample[];
  available: AvailableSection[]; // titles for the filter options, from the template catalog
  busy: boolean;
  onBlank: () => void;
  onSample: (s: Sample) => void;
  onClose: () => void;
}

/** The filters: section of the settings and the key that selects its module. */
const FILTERS = [
  { section: "ci", label: "CI system" },
  { section: "language", label: "Language" },
  { section: "deploy", label: "Deploy target" },
] as const;

/** The module a sample picks in a section; no deploy section means no deployment. */
const pick = (s: Sample, section: string): string => s.config?.[section]?.[SELECTORS[section]] ?? (section === "deploy" ? "none" : "");

/**
 * "+ New pipeline": start blank or from a starter sample. Samples can be
 * filtered by CI system, language and deploy target; the options are the
 * values the samples use, titled from the catalog.
 */
export default function NewPipeline({ samples, available, busy, onBlank, onSample, onClose }: Props) {
  const [filter, setFilter] = useState<Record<string, string>>({});

  const title = (section: string, id: string) =>
    id === "none" && section === "deploy"
      ? "No deployment (CI only)"
      : available.find((a) => a.section === section)?.modules.find((m) => m.id === id)?.title ?? id;

  const options = useMemo(
    () => Object.fromEntries(FILTERS.map((f) => [f.section, [...new Set(samples.map((s) => pick(s, f.section)).filter(Boolean))].sort((a, b) => title(f.section, a).localeCompare(title(f.section, b)))])),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [samples, available],
  );
  const [verified, setVerified] = useState("");
  const verifiedOK = (s: Sample) =>
    !verified || (verified === "none" ? !s.badge?.level : verified === "ci-cd" ? s.badge?.level === "ci-cd" : !!s.badge?.level);
  const shown = samples.filter((s) => FILTERS.every((f) => !filter[f.section] || pick(s, f.section) === filter[f.section]) && verifiedOK(s));
  const filtered = Object.values(filter).some(Boolean) || !!verified;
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
            <span className="muted small"> Example values; nothing is saved until you press Save.</span>
          </div>
          <div className="np-filters">
            <span className="muted">Filter:</span>
            {FILTERS.map((f) => (
              <label key={f.section}>
                {f.label}{" "}
                <select value={filter[f.section] ?? ""} onChange={(e) => setFilter({ ...filter, [f.section]: e.target.value })}>
                  <option value="">All</option>
                  {options[f.section].map((id: string) => <option key={id} value={id}>{title(f.section, id)}</option>)}
                </select>
              </label>
            ))}
            <label>
              Tested end to end{" "}
              <select value={verified} onChange={(e) => setVerified(e.target.value)}>
                <option value="">All</option>
                <option value="any">CI or CI + CD verified</option>
                <option value="ci-cd">CI + CD verified</option>
                <option value="none">Not yet run</option>
              </select>
            </label>
            {filtered && <button className="link" onClick={() => { setFilter({}); setVerified(""); }}>Clear</button>}
          </div>
          <p className="muted small" role="status">Showing {shown.length} of {samples.length} samples · {nVerified} with a pipeline tested end to end on real CI{nVerified ? " (hover a badge for the run)" : ""}</p>
          {shown.length === 0 ? (
            <p className="muted">No sample matches these filters. Start blank, or clear a filter.</p>
          ) : (
            <div className="sample-grid">
              {shown.map((s) => (
                <div key={s.id} className="sample">
                  <h4>{s.title}</h4>
                  <p className="sample-setup">{s.summary}</p>
                  <div><VerifyBadge badge={s.badge} /></div>
                  <p>{s.text}</p>
                  <button onClick={() => onSample(s)} disabled={busy}>Open sample</button>
                </div>
              ))}
            </div>
          )}
        </>
      )}
    </section>
  );
}
