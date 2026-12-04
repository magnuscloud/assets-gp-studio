import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Two builds from one source:
// - default: the local UI embedded in the Go binary (web/dist), talking to `secureflow ui`.
// - --mode browser: the browser edition (web/dist-browser), engine as WebAssembly, no server.
// No CDN or external fonts in either: the UI loads nothing from the internet.
export default defineConfig(({ mode }) => ({
  plugins: [react()],
  base: mode === "browser" ? "./" : "/",
  define: { __WASM__: JSON.stringify(mode === "browser") },
  build: { outDir: mode === "browser" ? "dist-browser" : "dist", emptyOutDir: true, sourcemap: false, chunkSizeWarningLimit: 2000 },
  server: { proxy: { "/api": "http://127.0.0.1:7777" } },
}));
