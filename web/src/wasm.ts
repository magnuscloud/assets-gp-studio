// Browser edition: the same Go engine compiled to WebAssembly, running in
// this tab. Used where the desktop binary cannot be run (for example, a
// laptop whose application-control policy blocks unsigned programs).
import type { Config } from "./api";

declare global {
  interface Window {
    Go: any;
    secureflow?: Record<"info" | "schema" | "preview" | "zip", (json?: string) => string>;
    claude?: { use: (name: string) => Promise<any> };
  }
}

let ready: Promise<void> | null = null;

function loadScript(src: string): Promise<void> {
  return new Promise((resolve, reject) => {
    const s = document.createElement("script");
    s.src = src;
    s.onload = () => resolve();
    s.onerror = () => reject(new Error(`could not load ${src}`));
    document.head.appendChild(s);
  });
}

/** Downloads and starts the engine, reporting bytes received. */
export function loadEngine(onProgress: (received: number, total: number) => void): Promise<void> {
  ready ??= (async () => {
    await loadScript("./wasm_exec.js");
    const res = await fetch("./secureflow.wasm");
    if (!res.ok || !res.body) throw new Error(`engine download failed (${res.status})`);
    const total = Number(res.headers.get("Content-Length")) || 0;
    const reader = res.body.getReader();
    const chunks: Uint8Array[] = [];
    let received = 0;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      chunks.push(value);
      received += value.length;
      onProgress(received, total);
    }
    const bytes = new Uint8Array(received);
    let off = 0;
    for (const c of chunks) { bytes.set(c, off); off += c.length; }
    const go = new window.Go();
    const started = new Promise<void>((r) => window.addEventListener("secureflow-ready", () => r(), { once: true }));
    const { instance } = await WebAssembly.instantiate(bytes, go.importObject);
    go.run(instance);
    await started;
  })();
  return ready;
}

function call<T>(name: "info" | "schema" | "preview" | "zip", body?: unknown): T {
  const out = JSON.parse(window.secureflow![name](body === undefined ? undefined : JSON.stringify(body)));
  if (out && typeof out === "object" && "error" in out && Object.keys(out).length === 1) throw new Error(out.error);
  return out as T;
}

export const wasmApi = {
  info: async () => call<any>("info"),
  schema: async (config: Config) => call<any>("schema", { config }),
  preview: async (config: Config) => call<any>("preview", { config }),
  zip: async (config: Config) => call<{ ok: boolean; filename: string; base64: string; problems?: any[] }>("zip", { config }),
};

/** Saves the ZIP through the page host's download capability. */
export async function saveZip(filename: string, base64: string): Promise<"saved" | "declined" | "unavailable"> {
  const downloads = window.claude ? await window.claude.use("downloads").catch(() => null) : null;
  if (!downloads) return "unavailable";
  const bin = atob(base64);
  const data = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) data[i] = bin.charCodeAt(i);
  try {
    await downloads.save({ filename, data: new Blob([data]) });
    return "saved";
  } catch (e: any) {
    return e?.code === "declined" ? "declined" : "unavailable";
  }
}
