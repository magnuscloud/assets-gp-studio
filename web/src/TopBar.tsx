import { BROWSER_EDITION, type Info } from "./api";
import { isList, type Page, type View } from "./routes";
import Wordmark from "./Wordmark";

/** The bar along the top: brand, main navigation, the open project and the output folder. */
export default function TopBar(props: {
  info?: Info; view: View; routed: boolean; inProject: boolean; title: string; dir?: string;
  goHome: () => void; setView: (v: View) => void; leaveTo: (to: Page) => void; goGuide: () => void;
}) {
  const { info, view, routed, inProject, title, dir, goHome, setView, leaveTo, goGuide } = props;
  return (
    <header className="top">
        <button className="brand" onClick={goHome} title="Back to the start page"><Wordmark name={info?.name ?? "GP Studio"} /></button>
        {info?.tagline && <span className="tagline">{info.tagline}</span>}
        <span className="ver">v{info?.version} · templates {info?.template_set}</span>
        <nav className="gnav" aria-label="Main">
          <button disabled={!routed} className={view === "home" || isList(view) || view === "assess" || view === "modernize" || view === "migrate" || inProject ? "cur" : ""} onClick={() => (inProject ? goHome() : setView("home"))} aria-current={view === "home" || isList(view) || view === "assess" || view === "modernize" || view === "migrate" || inProject ? "page" : undefined}>Home</button>
          <button disabled={!routed} className={view === "supported" ? "cur" : ""} onClick={() => (inProject ? leaveTo("supported") : setView("supported"))} aria-current={view === "supported" ? "page" : undefined}>Supported</button>
          <button disabled={!routed} className={view === "prefs" ? "cur" : ""} onClick={() => (inProject ? leaveTo("prefs") : setView("prefs"))} aria-current={view === "prefs" ? "page" : undefined}>Settings</button>
          <button disabled={!routed} className={view === "guide" ? "cur" : ""} onClick={() => (inProject ? goGuide() : setView("guide"))} aria-current={view === "guide" ? "page" : undefined}>Guide</button>
        </nav>
        {inProject && <span className="crumb">› {title}</span>}
        <span className="grow" />
        {BROWSER_EDITION ? <div className="repo">Browser edition: files are downloaded as a ZIP</div> : <div className="repo" title={dir}>Output: <code>{dir}{info?.per_project ? "/<project>" : ""}</code></div>}
        <div className="local" title={info?.privacy}>🔒 {BROWSER_EDITION ? "Runs in this tab" : "Local only"} · no telemetry</div>
      </header>
  );
}
