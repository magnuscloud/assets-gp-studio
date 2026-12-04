import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Built files are embedded in the Go binary (web/embed.go). No CDN, no
// external fonts: the UI must work offline and load nothing from the internet.
export default defineConfig({
  plugins: [react()],
  build: { outDir: "dist", emptyOutDir: true, sourcemap: false, chunkSizeWarningLimit: 2000 },
  server: { proxy: { "/api": "http://127.0.0.1:7777" } },
});
