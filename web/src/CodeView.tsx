import { useEffect, useRef } from "react";
import { EditorState, type Extension } from "@codemirror/state";
import { EditorView, lineNumbers } from "@codemirror/view";
import { defaultHighlightStyle, syntaxHighlighting, StreamLanguage } from "@codemirror/language";
import { yaml } from "@codemirror/lang-yaml";
import { json } from "@codemirror/lang-json";
import { markdown } from "@codemirror/lang-markdown";
import { dockerFile } from "@codemirror/legacy-modes/mode/dockerfile";

function languageFor(path: string): Extension[] {
  if (/\.ya?ml$/.test(path)) return [yaml()];
  if (/\.json$|(^|\/)lock$/.test(path)) return [json()];
  if (/\.md$/.test(path)) return [markdown()];
  if (/(^|\/)Dockerfile$/.test(path)) return [StreamLanguage.define(dockerFile)];
  return [];
}

/** Read-only, syntax-highlighted file view. */
export default function CodeView({ path, content }: { path: string; content: string }) {
  const host = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!host.current) return;
    const view = new EditorView({
      parent: host.current,
      state: EditorState.create({
        doc: content,
        extensions: [
          lineNumbers(),
          syntaxHighlighting(defaultHighlightStyle),
          EditorState.readOnly.of(true),
          EditorView.editable.of(false),
          EditorView.lineWrapping,
          ...languageFor(path),
        ],
      }),
    });
    return () => view.destroy();
  }, [path, content]);
  return <div className="code" ref={host} aria-label={`Contents of ${path}`} />;
}

/** Unified diff with added and removed lines coloured. */
export function DiffView({ diff }: { diff: string }) {
  const lines = diff.replace(/\n$/, "").split("\n");
  return (
    <pre className="diff" aria-label="Diff">
      {lines.map((l, i) => {
        const cls = l.startsWith("+++") || l.startsWith("---") ? "meta" : l.startsWith("@@") ? "hunk" : l.startsWith("+") ? "add" : l.startsWith("-") ? "del" : "";
        return (
          <div key={i} className={cls}>
            {l || " "}
          </div>
        );
      })}
    </pre>
  );
}
