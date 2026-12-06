import type { Job, Pipeline } from "./api";

// Draws the pipeline as a diagram: jobs with their real dependencies, the
// runner and cloud boundaries, and the flows that matter for security (OIDC,
// signing, push by digest, pulls through the mirror). Everything is read from
// the engine's pipeline model; nothing here decides what the pipeline does.

export type NodeKind = "source" | "job" | "registry" | "role" | "key" | "mirror" | "cd";
export interface DNode { id: string; kind: NodeKind; x: number; y: number; job?: Job }
interface Edge { from: string; to: string; fromSide: Side; toSide: Side; label?: string; dashed?: boolean; future?: boolean }
interface Zone { x: number; y: number; w: number; h: number; label: string; cls: string }
type Side = "l" | "r" | "t" | "b";

const NW = 180; // node width
const NH = 104; // node height
const GX = 100; // gap between columns
const GY = 18; // gap between nodes in a column
const ZP = 14; // zone padding
const ZL = 24; // zone label height
const ROW_GAP = 46; // space between the runner zone and the row below it

const X = (col: number) => col * (NW + GX);

/** Dependency depth of each job, so the diagram reads left to right. */
function depths(jobs: Job[]): Record<string, number> {
  const depth: Record<string, number> = {};
  const d = (j: Job): number => {
    if (depth[j.ID] !== undefined) return depth[j.ID];
    depth[j.ID] = 0; // guards against cycles
    const needs = (j.Needs ?? []).map((n) => jobs.find((x) => x.ID === n)).filter(Boolean) as Job[];
    return (depth[j.ID] = needs.length ? Math.max(...needs.map(d)) + 1 : 0);
  };
  jobs.forEach(d);
  return depth;
}

/** Go sends empty lists as null; turn them into arrays once, here. */
export function normalize(p: Pipeline): Pipeline {
  // CI systems without per-job token scopes (GitLab): a job's own access is its cloud ID token.
  const perms = (j: { Permissions: string[] | null; Identity: string }) =>
    p.Terms?.jobToken ? (j.Identity ? ["id-token:write"] : []) : j.Permissions ?? [];
  return {
    ...p,
    Jobs: (p.Jobs ?? []).map((j) => ({ ...j, Needs: j.Needs ?? [], Permissions: perms(j), Steps: j.Steps ?? [] })),
    Identities: (p.Identities ?? []).map((id) => ({ ...id, Permissions: id.Permissions ?? [] })),
    CD: p.CD ? {
      ...p.CD,
      Environments: (p.CD.Environments ?? []).map((e) => ({ ...e, Variables: e.Variables ?? [] })),
      Jobs: (p.CD.Jobs ?? []).map((j) => ({ ...j, Needs: j.Needs ?? [], Permissions: perms(j), Steps: j.Steps ?? [] })),
    } : null,
    Artifacts: p.Artifacts ?? [], Gates: p.Gates ?? [], Mirrors: p.Mirrors ?? [],
    Variables: p.Variables ?? [], Secrets: p.Secrets ?? [], Warnings: p.Warnings ?? [],
  };
}

/** Short cloud name for labels, e.g. "AWS". */
export function cloudName(p: Pipeline): string {
  return ({ aws: "AWS", azure: "Azure", gcp: "Google Cloud", oci: "OCI" } as Record<string, string>)[p.Cloud.ID] ?? p.Cloud.Title;
}

/** Identities CI jobs assume; CD's are summarised in the CD box. */
export function ciIdentities(p: Pipeline) {
  return (p.Identities ?? []).filter((id) => p.Jobs.some((j) => j.Identity === id.Name));
}

/** What an identity's trust policy allows, for edge labels. */
export function oidcLabel(p: Pipeline, env: string) {
  return env && p.EnvOIDC ? `OIDC, environment ${env} only` : `OIDC, ${p.DefaultBranch} only`;
}

/** The KMS key the signing identity may use, if any ("kms:Sign, ... on alias/x"). */
export function signingKey(p: Pipeline): string | undefined {
  for (const id of p.Identities ?? []) {
    const perm = id.Permissions.find((x) => x.startsWith("kms:"));
    if (perm) return perm.includes(" on ") ? perm.slice(perm.indexOf(" on ") + 4) : "KMS key";
  }
  return undefined;
}

export function layout(p: Pipeline) {
  const depth = depths(p.Jobs);
  const cols: Job[][] = [];
  p.Jobs.forEach((j) => (cols[depth[j.ID]] ??= []).push(j));
  const tallest = Math.max(1, ...cols.map((c) => c.length));
  const mainOnlyFrom = cols.findIndex((_, i) => cols.slice(i).every((cc) => cc.every((j) => j.PublishOnly)));

  // Leave room above a lone node for the "main pushes only" label.
  const innerH = Math.max(tallest * NH + (tallest - 1) * GY, mainOnlyFrom >= 0 ? NH + 2 * 30 : 0);
  const top = ZL + ZP;
  const mid = top + innerH / 2;
  const ecr = p.RegistryLogin === "ecr";
  const identities = ciIdentities(p);
  const key = signingKey(p);
  // Jobs that pull through the mirror: those that log in to it, else those that run pinned tool images.
  const loginJobs = p.Jobs.filter((j) => j.Steps.some((s) => s.ID === "mirror-login"));
  const mirrorJobs = loginJobs.length ? loginJobs : p.Jobs.filter((j) => j.Steps.some((s) => s.Tool));
  const hasMirror = (p.Mirrors ?? []).length > 0;

  const nodes: DNode[] = [];
  const edges: Edge[] = [];
  const zones: Zone[] = [];
  const pos: Record<string, DNode> = {};
  const add = (n: DNode) => { nodes.push(n); pos[n.id] = n; };

  // Column 0: the repository that triggers the run.
  add({ id: "source", kind: "source", x: X(0), y: mid - NH / 2 });

  // Columns 1..n: jobs, each column centred in the runner zone.
  cols.forEach((col, ci) => {
    const h = col.length * NH + (col.length - 1) * GY;
    col.forEach((j, ri) => add({ id: "job:" + j.ID, kind: "job", job: j, x: X(ci + 1), y: mid - h / 2 + ri * (NH + GY) }));
  });
  const lastJobCol = cols.length;
  zones.push({ x: X(1) - ZP, y: 0, w: X(lastJobCol) + NW - X(1) + 2 * ZP, h: top + innerH + ZP, label: `${p.CI.Title} runner`, cls: "z-ci" });
  if (mainOnlyFrom >= 0) {
    const x0 = X(mainOnlyFrom + 1) - 8;
    zones.push({ x: x0, y: top - 6, w: X(lastJobCol) + NW + 8 - x0, h: innerH + 12, label: `${p.DefaultBranch} pushes only`, cls: "z-main" });
  }
  const runnerBottom = top + innerH + ZP;
  const lowTop = runnerBottom + ROW_GAP; // zone top of the lower row
  const lowY = lowTop + ZL + ZP; // node top of the lower row

  // Publish job: the one that holds the cloud identity, else the last job.
  const publish = p.Jobs.find((j) => j.Identity) ?? cols[cols.length - 1]?.[0];
  const pubCol = publish ? depth[publish.ID] + 1 : lastJobCol;
  const regCol = lastJobCol + 1;

  // Registry: inside the cloud account for ECR, else its own box beside the runner.
  // CD shares the registry's column, in the other row, so the diagram stays narrow.
  add({ id: "registry", kind: "registry", x: X(regCol), y: ecr ? lowY : mid - NH / 2 });
  add({ id: "cd", kind: "cd", x: X(regCol), y: ecr ? mid - NH / 2 : lowY });

  // Cloud account row: identity under the job that assumes it, signing key to its left.
  if (identities.length > 0 || ecr) {
    let left = ecr ? regCol : Infinity;
    let right = ecr ? regCol : -Infinity;
    const taken = new Set<number>(ecr ? [regCol] : []);
    identities.forEach((id) => {
      // Under the first job that assumes it, or the next free column (same rule as the .drawio export).
      const users = p.Jobs.filter((j) => j.Identity === id.Name);
      let col = Math.max(1, users.length ? depth[users[0].ID] + 1 : pubCol);
      while (taken.has(col)) col++;
      taken.add(col);
      add({ id: "role:" + id.Name, kind: "role", x: X(col), y: lowY });
      left = Math.min(left, col); right = Math.max(right, col);
      users.forEach((u) => edges.push({ from: "job:" + u.ID, to: "role:" + id.Name, fromSide: "b", toSide: "t", label: oidcLabel(p, id.Environment), dashed: true }));
    });
    if (key && identities.length > 0) {
      let col = Math.max(1, left - 1);
      while (taken.has(col)) col--;
      add({ id: "key", kind: "key", x: X(col), y: lowY });
      left = Math.min(left, col);
      edges.push({ from: "role:" + identities[0].Name, to: "key", fromSide: "l", toSide: "r", label: "kms:Sign", dashed: true });
    }
    zones.push({ x: X(left) - ZP, y: lowTop, w: X(right) + NW - X(left) + 2 * ZP, h: ZL + ZP + NH + ZP, label: `${p.Cloud.Title} account`, cls: "z-cloud" });
  }

  // Image mirror: under the repository, feeding the jobs that pull through it.
  if (hasMirror) {
    add({ id: "mirror", kind: "mirror", x: X(0), y: lowY });
    mirrorJobs.forEach((j, i) =>
      edges.push({ from: "mirror", to: "job:" + j.ID, fromSide: "t", toSide: "b", label: i === 0 ? "pull only" : undefined, dashed: true }));
  }

  // Flow edges.
  cols[0]?.forEach((j) => edges.push({ from: "source", to: "job:" + j.ID, fromSide: "r", toSide: "l" }));
  for (const j of p.Jobs) for (const n of j.Needs ?? []) if (pos["job:" + n]) edges.push({ from: "job:" + n, to: "job:" + j.ID, fromSide: "r", toSide: "l" });
  if (publish) edges.push({ from: "job:" + publish.ID, to: "registry", fromSide: "r", toSide: "l", label: "push by digest" });
  if (p.CD) {
    if (pos["job:promote"]) edges.push({ from: "job:promote", to: "registry", fromSide: "r", toSide: "l", label: "copy digest, sign" });
    edges.push({ from: "registry", to: "cd", fromSide: ecr ? "t" : "b", toSide: ecr ? "b" : "t", label: "release by digest" });
  } else {
    edges.push({ from: "registry", to: "cd", fromSide: ecr ? "t" : "b", toSide: ecr ? "b" : "t", label: "with a deploy target", dashed: true, future: true });
  }

  const width = Math.max(...nodes.map((n) => n.x + NW), ...zones.map((z) => z.x + z.w)) + 2;
  const height = Math.max(...nodes.map((n) => n.y + NH), ...zones.map((z) => z.y + z.h)) + 2;
  return { nodes, edges, zones, pos, width, height };
}

function anchor(n: DNode, s: Side): [number, number] {
  switch (s) {
    case "l": return [n.x, n.y + NH / 2];
    case "r": return [n.x + NW, n.y + NH / 2];
    case "t": return [n.x + NW / 2, n.y];
    case "b": return [n.x + NW / 2, n.y + NH];
  }
}

function path(a: DNode, as: Side, b: DNode, bs: Side) {
  const [x1, y1] = anchor(a, as);
  const [x2, y2] = anchor(b, bs);
  const bend = (s: Side, k: number): [number, number] => ({ l: [-k, 0], r: [k, 0], t: [0, -k], b: [0, k] } as Record<Side, [number, number]>)[s];
  const k = Math.max(24, Math.min(80, Math.hypot(x2 - x1, y2 - y1) / 2.5));
  const [c1x, c1y] = bend(as, k);
  const [c2x, c2y] = bend(bs, k);
  return { d: `M${x1},${y1} C${x1 + c1x},${y1 + c1y} ${x2 + c2x},${y2 + c2y} ${x2},${y2}`, mx: (x1 + x2) / 2 + (c1x + c2x) * 0.375, my: (y1 + y2) / 2 + (c1y + c2y) * 0.375 };
}

function gateSummary(j: Job) {
  const gates = j.Steps.filter((s) => s.Gate).map((s) => s.Gate!);
  return { fail: gates.filter((g) => g.Enforce).length, warn: gates.filter((g) => !g.Enforce).length };
}

function tools(j: Job) {
  return [...new Set(j.Steps.filter((s) => s.Tool).map((s) => s.Tool))];
}

function NodeBody({ n, p }: { n: DNode; p: Pipeline }) {
  switch (n.kind) {
    case "source":
      return (<>
        <b>Source repository</b>
        <span className="dn-sub">{p.CI.Title}</span>
        <span className="dn-sub">{p.Terms.change.charAt(0).toUpperCase() + p.Terms.change.slice(1)}s, and pushes to <code>{p.DefaultBranch}</code></span>
      </>);
    case "job": {
      const j = n.job!;
      const g = gateSummary(j);
      const t = tools(j);
      return (<>
        <b title={j.Name}>{j.Name}</b>
        {t.length ? <span className="dn-tools">{t.join(" · ")}</span> : <span className="dn-sub">{j.Purpose}</span>}
        <span className="dn-chips">
          {g.fail > 0 && <span className="gate gate-fail">{g.fail} FAIL gate{g.fail > 1 ? "s" : ""}</span>}
          {g.warn > 0 && <span className="gate gate-warn">{g.warn} WARN</span>}
          {j.Permissions.filter((x) => x.endsWith(":write")).map((x) => <span key={x} className="chip chip-write">{x}</span>)}
        </span>
      </>);
    }
    case "registry":
      return (<>
        <b title={p.Registry}>{p.Registry}</b>
        <span className="dn-line mono" title="Registry host">{p.RegistryHost || (p.RegistryHostVar ? "$" + p.RegistryHostVar : "account registry")}</span>
        <span className="dn-line mono" title="Repository">{p.Repository || (p.RepositoryVar ? "$" + p.RepositoryVar : "")}</span>
        <span className="dn-sub">{p.RegistryLogin === "ecr" ? "Login: OIDC session" : "Login: robot account (CI secret)"}</span>
      </>);
    case "role": {
      const id = (p.Identities ?? []).find((x) => "role:" + x.Name === n.id)!;
      return (<>
        <b>{id.Cloud}: {id.Name}</b>
        <span className="dn-sub">{id.Trust}</span>
        <span className="dn-sub">{id.Permissions.length} permission{id.Permissions.length === 1 ? "" : "s"}, no stored keys</span>
      </>);
    }
    case "key":
      return (<>
        <b>Signing key</b>
        <span className="dn-sub mono">{signingKey(p)}</span>
        <span className="dn-sub">The private key never leaves KMS</span>
      </>);
    case "mirror": {
      const hosts = [...new Set((p.Mirrors ?? []).map((m) => m.To.split("/")[0]))];
      return (<>
        <b>Image mirror</b>
        <span className="dn-sub mono">{hosts.join(", ")}</span>
        <span className="dn-sub">{(p.Mirrors ?? []).length} public registr{(p.Mirrors ?? []).length === 1 ? "y" : "ies"} pulled through, digests unchanged</span>
      </>);
    }
    case "cd": {
      if (!p.CD) return (<>
        <b>CD</b>
        <span className="dn-sub">None: no deploy target chosen.</span>
        <span className="dn-sub">With one, CD verifies the signature by digest, then deploys.</span>
      </>);
      const envs = p.CD.Environments.filter((e) => e.Pipeline === "CD");
      return (<>
        <b>CD: {envs.map((e) => e.Title).join(" → ")}</b>
        {p.CD.GitOps ? <>
          <span className="dn-sub">Verifies the signature, then commits manifests to {p.CD.BranchPrefix}&lt;env&gt;</span>
          <span className="dn-sub">{p.CD.GitOpsTitle} deploys; approval per environment</span>
        </> : <>
          <span className="dn-sub">Verifies the signature, then deploys by digest</span>
          <span className="dn-sub">Approval and own role per environment</span>
        </>}
      </>);
    }
  }
}

export function nodeLabel(n: DNode, p: Pipeline): string {
  switch (n.kind) {
    case "source": return "Source repository";
    case "job": return `Job: ${n.job!.Name}`;
    case "registry": return `Registry: ${p.Registry}`;
    case "role": return `Cloud identity: ${n.id.slice(5)}`;
    case "key": return "Signing key";
    case "mirror": return "Image mirror";
    case "cd": return p.CD ? "CD pipeline" : "CD (no deploy target chosen)";
  }
}

export default function ArchDiagram({ pipeline: p, selected, onSelect }: { pipeline: Pipeline; selected: string | null; onSelect: (id: string) => void }) {
  const { nodes, edges, zones, pos, width, height } = layout(p);
  const near = (e: Edge) => selected !== null && (e.from === selected || e.to === selected);
  return (
    <div className="diagram-wrap">
      <svg className="diagram" viewBox={`-1 -1 ${width + 2} ${height + 2}`} style={{ maxWidth: width + 2, minWidth: 900 }} role="group" aria-label="Pipeline diagram">
        <defs>
          <marker id="arr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M0,0 L10,5 L0,10 z" className="arr-head" />
          </marker>
          <marker id="arr-on" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M0,0 L10,5 L0,10 z" className="arr-head on" />
          </marker>
        </defs>
        {zones.map((z) => (
          <g key={z.label} className={`zone ${z.cls}`}>
            <rect x={z.x} y={z.y} width={z.w} height={z.h} rx={10} />
          </g>
        ))}
        {edges.map((e, i) => {
          const pth = path(pos[e.from], e.fromSide, pos[e.to], e.toSide);
          const on = near(e);
          return (
            <g key={i} className={`edge ${e.dashed ? "dashed" : ""} ${e.future ? "future" : ""} ${on ? "on" : ""}`}>
              <path d={pth.d} markerEnd={`url(#${on ? "arr-on" : "arr"})`} />
            </g>
          );
        })}
        {nodes.map((n) => {
          const cls = `dn dn-${n.kind}${(n.kind === "job" && n.job!.Identity) || (n.kind === "cd" && p.CD) ? " dn-cloud" : ""}${selected === n.id ? " sel" : ""}`;
          return (
            <g key={n.id} className="dn-g" tabIndex={0} role="button" aria-pressed={selected === n.id} aria-label={nodeLabel(n, p)}
              onClick={() => onSelect(n.id)} onKeyDown={(ev) => { if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); onSelect(n.id); } }}>
              <foreignObject x={n.x} y={n.y} width={NW} height={NH}>
                <div className={cls}><NodeBody n={n} p={p} /></div>
              </foreignObject>
            </g>
          );
        })}
        {zones.map((z) => (
          <g key={z.label} className={`zone-label ${z.cls}`}>
            <rect x={z.x + 6} y={z.y + 3} width={z.label.length * 8 + 12} height={20} rx={4} />
            <text x={z.x + 12} y={z.y + 17}>{z.label}</text>
          </g>
        ))}
        {edges.map((e, i) => {
          if (!e.label) return null;
          const pth = path(pos[e.from], e.fromSide, pos[e.to], e.toSide);
          return (
            <g key={i} className={`edge ${near(e) ? "on" : ""}`} aria-hidden>
              {e.label && (
                <g className="edge-label">
                  <rect x={pth.mx - e.label.length * 3.2 - 6} y={pth.my - 9} width={e.label.length * 6.4 + 12} height={18} rx={9} />
                  <text x={pth.mx} y={pth.my + 4} textAnchor="middle">{e.label}</text>
                </g>
              )}
            </g>
          );
        })}
      </svg>
      <div className="legend" aria-label="Legend">
        <span><svg width="34" height="10"><line x1="0" y1="5" x2="34" y2="5" className="lg-solid" /></svg> runs after / hands over</span>
        <span><svg width="34" height="10"><line x1="0" y1="5" x2="34" y2="5" className="lg-dashed" /></svg> credentials and trust</span>
        <span><i className="sw sw-main" /> {p.DefaultBranch} pushes only</span>
        {(p.Identities ?? []).length > 0 && <span><i className="sw sw-cloud" /> uses {cloudName(p)} at run time (OIDC, no stored keys)</span>}
        <span className="muted">Click a box for details.</span>
      </div>
    </div>
  );
}
