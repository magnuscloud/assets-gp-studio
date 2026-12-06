// The four modules, equally important (owner decision 2026-12-06, which
// replaced "Generate is primary"; docs/design/ui-redesign.md section 12).
// The start page shows one card for each, and an open pipeline has one tab
// for each. Generate stays the first tab because a new pipeline opens there.

export type Module = "generate" | "assess" | "modernize" | "migrate";

export interface ModuleInfo { id: Module; title: string; purpose: string; cli: string }

export const MODULES: ModuleInfo[] = [
  { id: "generate", title: "Generate", purpose: "Start a new pipeline on the golden path: answer a few questions, review the files, write them.", cli: "gpstudio init" },
  { id: "assess", title: "Assess", purpose: "See how a pipeline compares with the golden path: level, score and every gap with its file and line.", cli: "gpstudio assess --dir <repository>" },
  { id: "modernize", title: "Modernize", purpose: "Fix the gaps in place, one reviewed change set, keeping the CI system you have.", cli: "gpstudio modernize --dir <repository>" },
  { id: "migrate", title: "Migrate", purpose: "Move a pipeline to another CI system as the golden path, with a list of what needs a person.", cli: "gpstudio migrate --dir <repository> --to <ci-system>" },
];

/** Module tabs for an open pipeline: four equal tabs. */
export function ModuleTabs({ current, onSelect, onHome, disabled }: { current: Module; onSelect: (m: Module) => void; onHome: () => void; disabled: boolean }) {
  return (
    <nav className="modules" aria-label="Modules">
      <button className="stp home-link" onClick={onHome}>← Home</button>
      <div role="tablist" className="mtabs">
        {MODULES.map((m) => (
          <button key={m.id} role="tab" className={`mtab ${m.id === current ? "cur" : ""}`} aria-selected={m.id === current} onClick={() => onSelect(m.id)} disabled={disabled}>
            {m.title}
          </button>
        ))}
      </div>
    </nav>
  );
}
