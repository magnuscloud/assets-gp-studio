import type { AvailableSection, RoadmapItem } from "./api";

interface Props {
  name: string;
  templateSet: string;
  available: AvailableSection[]; // from the template catalog: what this version can generate
  comingNext: RoadmapItem[]; // from the catalog roadmap: shipped items drop out on their own
}

/** Renders catalog text: `backticks` as code. */
const rich = (text: string) =>
  text.split(/(`[^`]+`)/).map((part, i) => (part.length > 1 && part.startsWith("`") && part.endsWith("`") ? <code key={i}>{part.slice(1, -1)}</code> : part));

/**
 * The Available tab: what this version supports and what comes next, by the
 * same types (CI systems, languages, clouds, registries, deploy targets).
 * Both tables come from the template catalog, so they never go stale.
 */
export default function Supported({ name, templateSet, available, comingNext }: Props) {
  const types = available.map((s) => ({ section: s.section, title: s.title }));
  const next = (section: string) => comingNext.filter((c) => c.section === section);
  const other = comingNext.filter((c) => !types.some((t) => t.section === c.section));

  return (
    <section className="supported" aria-label="Available">
      <h2>Available in this version</h2>
      <p className="muted intro">
        What {name} can generate today (template set {templateSet}). Pick any combination in a project's settings; the form only offers
        what fits together.
      </p>
      <table className="support-table">
        <thead><tr><th>Type</th><th>Available now</th><th className="num">Count</th></tr></thead>
        <tbody>
          {available.map((s) => (
            <tr key={s.section}>
              <th scope="row">{s.title}</th>
              <td>{s.modules.map((m) => <span key={m.id} className="chip ok" title={m.id}>{m.title}</span>)}</td>
              <td className="num">{s.modules.length}</td>
            </tr>
          ))}
        </tbody>
      </table>

      <h2 className="next-head">Coming next</h2>
      <p className="muted intro">Planned, in order. An item leaves this list when it ships and appears in the table above.</p>
      <table className="support-table">
        <thead><tr><th>Type</th><th>Coming next</th></tr></thead>
        <tbody>
          {types.map((t) => (
            <tr key={t.section}>
              <th scope="row">{t.title}</th>
              <td>
                {next(t.section).length > 0
                  ? next(t.section).map((c, i) => <span key={i} className="chip next">{rich(c.text)}</span>)
                  : <span className="muted">Nothing planned yet</span>}
              </td>
            </tr>
          ))}
          {other.length > 0 && (
            <tr>
              <th scope="row">Other</th>
              <td>{other.map((c, i) => <span key={i} className="chip next">{rich(c.text)}</span>)}</td>
            </tr>
          )}
        </tbody>
      </table>
    </section>
  );
}
