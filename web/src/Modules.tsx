import type { ReactNode } from "react";

// The four modules. Generate is the primary module (owner decision,
// docs/design/ui-redesign.md section 12): it is the first and default tab.
// Assess, Modernize and Migrate are secondary; until their UI phases land
// they show what they will do and, where it exists, the CLI that does it now.

export type Module = "generate" | "assess" | "modernize" | "migrate";

interface Secondary { id: Exclude<Module, "generate">; title: string; text: string; status: string; cli?: string }

export const SECONDARY: Secondary[] = [
  {
    id: "assess",
    title: "Assess",
    text: "See how an existing pipeline compares with the golden path: a level, a score, coverage and the gaps, with the file and line of each.",
    status: "Open it from a repository below, or a saved pipeline's Assess tab. Also in the command line.",
    cli: "gpstudio assess --dir <repository>",
  },
  {
    id: "modernize",
    title: "Modernize",
    text: "Fix the gaps Assess finds in place, one reviewed patch at a time, or adopt the golden path by generating it alongside your pipeline.",
    status: "Open it from a repository's Assess screen, or a saved pipeline's Modernize tab. Also in the command line.",
    cli: "gpstudio modernize --dir <repository>",
  },
  {
    id: "migrate",
    title: "Migrate",
    text: "Move a pipeline to another CI system as a golden-path pipeline, with a list of what needs doing by hand.",
    status: "Planned for later.",
  },
];

/** Module tabs for an open project: Generate first, then the secondary modules after a divider. */
export function ModuleTabs({ current, onSelect, onHome, disabled }: { current: Module; onSelect: (m: Module) => void; onHome: () => void; disabled: boolean }) {
  const tab = (id: Module, label: string) => (
    <button key={id} role="tab" className={`mtab ${id === current ? "cur" : ""} ${id === "generate" ? "primary-mod" : ""}`} aria-selected={id === current} onClick={() => onSelect(id)} disabled={disabled}>
      {label}
    </button>
  );
  return (
    <nav className="modules" aria-label="Modules">
      <button className="stp home-link" onClick={onHome}>← All pipelines</button>
      <div role="tablist" className="mtabs">
        {tab("generate", "Generate")}
        <span className="mtab-sep" aria-hidden="true" />
        {SECONDARY.map((m) => tab(m.id, m.title))}
      </div>
    </nav>
  );
}

/** What a secondary module will do, shown in its tab until it is built. */
export function ModulePlaceholder({ module, dir, onGenerate }: { module: Exclude<Module, "generate">; dir: string; onGenerate: () => void }) {
  const m = SECONDARY.find((s) => s.id === module)!;
  return (
    <section aria-label={m.title} className="module-placeholder">
      <p className="eyebrow">Secondary module</p>
      <h2>{m.title}</h2>
      <p>{m.text}</p>
      <p className="muted">{m.status}</p>
      {m.cli && (
        <p>
          Run it from a terminal: <code>{m.cli.replace("<repository>", dir || "<repository>")}</code>. It only reads files: nothing is run, sent or changed.
        </p>
      )}
      <div className="actions" style={{ justifyContent: "flex-start" }}>
        <button className="primary" onClick={onGenerate}>Back to Generate</button>
      </div>
    </section>
  );
}

/** The "Already have a pipeline?" area on the start page. */
export function SecondaryCards({ children }: { children?: ReactNode }) {
  return (
    <div className="secondary">
      <div className="projects-head">
        <h3>Already have a pipeline?</h3>
        <span className="muted small">These modules work on pipelines GP Studio did not generate.</span>
      </div>
      {children}
      <div className="secondary-grid">
        {SECONDARY.map((m) => (
          <div key={m.id} className="secondary-card">
            <h4>{m.title}</h4>
            <p>{m.text}</p>
            {m.cli && <p className="small"><code>{m.cli}</code></p>}
            <p className="muted small">{m.status}</p>
          </div>
        ))}
      </div>
    </div>
  );
}
