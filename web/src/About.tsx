import { BROWSER_EDITION, type AvailableSection, type FeatureCard, type Tip } from "./api";

interface Props {
  name: string;
  available: AvailableSection[]; // from the template catalog, so it never goes stale
  features: FeatureCard[]; // from the template catalog (catalog.yaml features)
  tips: Tip[]; // from the template catalog (catalog.yaml tips)
  open: boolean;
  onToggle: (open: boolean) => void;
}

/** Renders catalog text: `backticks` as code, *asterisks* as emphasis. */
function rich(text: string) {
  return text.split(/(`[^`]+`|\*[^*]+\*)/).map((part, i) => {
    if (part.length > 1 && part.startsWith("`") && part.endsWith("`")) return <code key={i}>{part.slice(1, -1)}</code>;
    if (part.length > 1 && part.startsWith("*") && part.endsWith("*")) return <i key={i}>{part.slice(1, -1)}</i>;
    return part;
  });
}

/** Start-page guide: what the tool is, what it generates, and how to use it well. */
export default function About({ name, available, features, tips, open, onToggle }: Props) {
  return (
    <details className="about" open={open} onToggle={(e) => onToggle(e.currentTarget.open)}>
      <summary>
        <b>About {name}</b>
        <span className="muted"> · what a golden path is, what you get, and how to use it well</span>
      </summary>

      <div className="about-body">
        <div className="about-intro">
          <h3>What is a golden path?</h3>
          <p>
            A golden path is the paved, supported way to build and ship software. Instead of every team writing its own pipeline and choosing
            its own scanners, thresholds and permissions, {name} gives every team one reviewed standard with secure defaults. Teams change only
            what is different about their project, and every difference is visible in the settings and in the generated files.
          </p>
          <p className="muted">
            For platform and DevOps engineers setting up a service's pipeline, and for security teams who want the same controls across all
            teams.
          </p>
        </div>

        {features.length > 0 && (
          <>
            <h3>What every pipeline gets</h3>
            <div className="feature-grid">
              {features.map((f) => (
                <div key={f.title} className="feature">
                  <h4>{f.title}</h4>
                  <ul>
                    {f.items.map((it, i) => (
                      <li key={i}>
                        {rich(it.text)}
                        {it.version && <span className="ver-chip" title={`Pinned version of ${it.tool}`}>{it.version}</span>}
                      </li>
                    ))}
                  </ul>
                </div>
              ))}
            </div>
          </>
        )}

        <div className="about-cols">
          <div>
            <h3>How it works</h3>
            <ol className="how">
              <li><b>Settings.</b> Answer one section at a time: project, build, cloud and registry, image mirror, security gates. Defaults are filled in.</li>
              <li><b>Review.</b> Check every value on one page, with an Edit link per section.</li>
              <li><b>Architecture.</b> See the stages, tools, gates, identities and permissions, and confirm the design.</li>
              <li><b>Files.</b> Read each generated file and its diff.</li>
              <li>
                <b>Apply.</b>{" "}
                {BROWSER_EDITION ? "Download the files as a ZIP" : <>Files are written to <code>output/&lt;project&gt;/</code></>}. Copy them into the
                service repository, follow <code>.secureflow/NEXT_STEPS.md</code> and open a pull request.
              </li>
            </ol>
          </div>
          <div>
            {tips.length > 0 && (
              <>
                <h3>Using it well</h3>
                <ul className="tips">
                  {tips.map((t, i) => (
                    <li key={i}><b>{rich(t.title)}</b> {rich(t.text)}</li>
                  ))}
                </ul>
              </>
            )}
          </div>
        </div>

        <div className="about-foot">
          {available.length > 0 && (
            <>
              <h4>Available in this version</h4>
              <dl className="available">
                {available.map((s) => (
                  <div key={s.section}>
                    <dt>{s.title}</dt>
                    <dd>{s.modules.map((m) => m.title).join(" · ")}</dd>
                  </div>
                ))}
              </dl>
            </>
          )}
          <p>
            <b>Coming next:</b> deploy pipelines (CD) for AWS ECS and EKS, then GitLab CI, Azure DevOps and Jenkins.
          </p>
          <p className="muted">
            🔒 Runs on this machine. No telemetry and no accounts. It never asks for credentials: you create secrets in your CI system yourself.
          </p>
        </div>
      </div>
    </details>
  );
}
