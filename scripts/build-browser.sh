#!/usr/bin/env bash
# Builds the browser edition into web/dist-browser: the UI, the engine as
# WebAssembly, and Go's loader. Everything runs in the visitor's browser tab.
set -euo pipefail
cd "$(dirname "$0")/.."
(cd web && npm ci --no-audit --no-fund && npm run build:browser)
GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w" -o web/dist-browser/secureflow.wasm ./cmd/secureflow-wasm
loader="$(go env GOROOT)/lib/wasm/wasm_exec.js"
[ -f "$loader" ] || loader="$(go env GOROOT)/misc/wasm/wasm_exec.js"
cp "$loader" web/dist-browser/wasm_exec.js
echo "Browser edition ready in web/dist-browser"
