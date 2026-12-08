import type { ReactNode } from "react";
import type { Badge } from "./api";

/** Badge label for a verification level. */
export const badgeLabel = (b?: Badge): string => (b?.level === "ci-cd" ? "CI + CD verified" : b?.level === "ci" ? "CI verified" : "Not yet run");

const fmtDate = (d: string) => {
  const t = new Date(`${d}T00:00:00`);
  return isNaN(t.getTime()) ? d : t.toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" });
};

/**
 * End-to-end verification badge: whether this kind of pipeline ran green on
 * a real CI system (and cloud), on which template set and when. Hover or
 * focus shows what the run covered, its notes, what it could not cover and
 * links to the passing runs. Shared by every module's samples: sample says
 * the badge is a Modernize or Migrate run of a sample existing pipeline.
 */
export default function VerifyBadge({ badge, sample }: { badge?: Badge; sample?: "modernize" | "migrate" }) {
  const run = badge?.run;
  if (!badge?.level || !run) {
    const what = sample === "modernize" ? "This sample's modernized pipeline has not been run on its CI system yet"
      : sample === "migrate" ? "This sample's pipeline on that CI system has not been run yet"
      : "This CI system and target have not been run end to end yet";
    return <span className="vbadge vb-none" title={what}>Not yet run</span>;
  }
  const stale = !badge.current;
  const cls = stale ? "vb-stale" : badge.level === "ci-cd" ? "vb-cicd" : "vb-ci";
  const gap = run.gaps?.length ? ` · ${run.gaps.length === 1 ? "1 part untested" : `${run.gaps.length} parts untested`}` : "";
  return (
    <span className={`vbadge ${cls}`} tabIndex={0} aria-label={`${badgeLabel(badge)}${stale ? ", on an older version" : ""}. Details follow.`}>
      <span aria-hidden="true">{stale ? "◔" : "✓"}</span> {badgeLabel(badge)}
      {stale ? <span className="vb-sub"> · older version</span> : gap && <span className="vb-sub">{gap}</span>}
      <span className="vb-pop" role="tooltip">
        <b>{badgeLabel(badge)}</b> on template set {run.template_set}, {fmtDate(run.date)}
        {stale && <span className="vb-warn">The templates changed this pipeline's files since that run. Run it again to renew the badge.</span>}
        <span>{run.tested}.</span>
        {run.notes?.map((n) => <span key={n} className="muted">{n}.</span>)}
        {run.gaps?.map((g) => <span key={g} className="vb-warn">Not covered: {g}.</span>)}
        {run.where && <span className="muted">Ran on {run.where}.</span>}
        {run.runs?.length ? (
          <span>
            Passing run{run.runs.length > 1 ? "s" : ""}:{" "}
            {run.runs.map((u, i) => <a key={u} href={u} target="_blank" rel="noreferrer noopener">{i === 0 ? "CI" : i === 1 && run.level === "ci-cd" ? "CD" : `run ${i + 1}`}</a>).reduce<ReactNode[]>((acc, el, i) => (i ? [...acc, " · ", el] : [el]), [])}
          </span>
        ) : null}
        <span className="muted small">{sample
          ? `Verified for this sample after ${sample === "modernize" ? "Modernize" : "Migrate"}; your own pipeline may need other changes.`
          : "Verified for this CI system and target; your language and settings may differ from the run's."}</span>
      </span>
    </span>
  );
}
