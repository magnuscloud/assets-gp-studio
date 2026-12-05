import type { Config, Problem, Schema } from "./api";
import { display, fieldOrder, friendly, problemsIn, type Section } from "./settings";

interface Props {
  schema: Schema;
  config: Config; // with defaults filled in
  pages: Section[];
  problems: Problem[];
  onEdit: (page: number) => void;
}

/** Every setting on one page, grouped like the wizard, with a way back to each group. */
export default function Review({ schema, config, pages, problems, onEdit }: Props) {
  return (
    <div className="review">
      {pages.map((page, i) => {
        const issues = problemsIn(problems, page, i === 0);
        return (
          <div key={page.id} className={`review-card ${issues.length ? "has-issues" : ""}`}>
            <div className="review-head">
              <h3>{page.title}</h3>
              {issues.length > 0 && <span className="issues">{issues.length} to fix</span>}
              <button className="link" onClick={() => onEdit(i)}>Edit</button>
            </div>
            <table className="kv">
              <tbody>
                {page.keys.flatMap((sec) => {
                  const def = schema.properties?.[sec];
                  if (!def?.properties) return [];
                  return fieldOrder(sec, def).map((k) => {
                    const bad = issues.find((p) => p.path === `${sec}.${k}`);
                    return (
                      <tr key={`${sec}.${k}`} className={bad ? "bad-row" : undefined}>
                        <th>{def.properties[k].title ?? k}</th>
                        <td>
                          <span className="val">{display(def.properties[k], config?.[sec]?.[k])}</span>
                          {bad && <div className="bad small">{friendly(bad.message)}</div>}
                        </td>
                      </tr>
                    );
                  });
                })}
              </tbody>
            </table>
          </div>
        );
      })}
    </div>
  );
}
