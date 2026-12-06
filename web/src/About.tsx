import { BROWSER_EDITION, type AvailableSection, type FeatureCard } from "./api";

interface Props {
  name: string;
  available: AvailableSection[]; // from the template catalog, so it never goes stale
  features: FeatureCard[]; // from the template catalog (catalog.yaml features)
  open: boolean;
  onToggle: (open: boolean) => void;
}

/** Shows `backticked` parts of catalog text as code. */
function withCode(text: string) {
  return text.split("`").map((part, i) => (i % 2 ? <code key={i}>{part}</code> : part));
}

/** Start-page guide: what the tool is, what it generates, and how to use it well. */
export default function About({ name, available, features, open, onToggle }: Props) {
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
                        {withCode(it.text)}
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
            <h3>Using it well</h3>
            <ul className="tips">
              <li><b>Set the standard once.</b> Configure one project with the client's CI, cloud, registry, mirror and security choices, then choose <i>Use as starting settings</i> on its Review page. Every new project starts from there.</li>
              <li><b>Keep the defaults unless you have a reason.</b> They are the secure choice, and every change shows on the Review page and in the architecture.</li>
              <li><b>Fix findings; don't lower the gate.</b> If a finding cannot be fixed yet, add a time-boxed exception with a reason in <code>trivyignore.yaml</code> rather than switching the gate to warn.</li>
              <li><b>Use the architecture as the design record.</b> Walk through it with your security or platform lead before applying. <code>.secureflow/architecture.md</code> renders on GitHub for reviewers and auditors.</li>
              <li><b>Commit the whole <code>.secureflow/</code> folder</b> with the pipeline. Policy, exceptions and the lock file belong with the code.</li>
              <li><b>Hand the permissions list to the infrastructure owners.</b> {name} creates no infrastructure. <code>aws-permissions.md</code> tells them exactly which role, trust policy and key to provide.</li>
              <li><b>On restricted networks</b>, set an image mirror so every scanner and base image is pulled through your registry proxy, with digests still pinned.</li>
            </ul>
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
