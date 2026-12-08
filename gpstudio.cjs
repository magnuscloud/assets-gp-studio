#!/usr/bin/env node
// GP Studio launcher for Node.js.
//
// For laptops whose application-control policy blocks unsigned programs
// (a locally built gpstudio.exe, or `go run`) but allows node.exe. The Go
// code is compiled to WebAssembly and run inside Node, so no new executable
// is created.
//
//   node gpstudio.cjs ui                 local web UI (same as `gpstudio ui`)
//   node gpstudio.cjs <command> [flags]  any other CLI command, e.g. `list`
//
// Launcher flags (ui only): --port N (default 8000; 0 = any free port),
// --no-open, --new-tab (open a tab even if the one already open reloads
// itself; by default a rerun reloads the open tab, and stops an older run
// still holding the port). Global: --no-build skips
// rebuilding dist-node/gpstudio.wasm (needs Go only when building).
//
// For `ui`, Node listens on 127.0.0.1 and passes every request to the same
// Go server code the binary uses: the one-time token, Host and Origin checks,
// security headers and the guarded writes into output/ are unchanged.
"use strict";

const fs = require("fs");
const path = require("path");
const http = require("http");
const os = require("os");
const { execFileSync, spawn } = require("child_process");

const ROOT = __dirname;
const OUT = path.join(ROOT, "dist-node");
const WASM = path.join(OUT, "gpstudio.wasm");
const EXEC_JS = path.join(OUT, "wasm_exec.js");
const MAX_BODY = 2 << 20; // the server itself accepts at most 1 MiB

function fail(msg) {
  console.error("Error: " + msg);
  process.exit(1);
}

// Split launcher flags from the arguments passed to GP Studio.
const argv = process.argv.slice(2);
const DEFAULT_PORT = 8000; // same as the binary, so the address stays the same
const opts = { port: DEFAULT_PORT, open: true, newTab: false, build: true };
const args = [];
const isUI = argv.filter((a) => a !== "--no-build")[0] === "ui";
for (let i = 0; i < argv.length; i++) {
  const a = argv[i];
  if (a === "--no-build") opts.build = false;
  else if (isUI && a === "--no-open") opts.open = false;
  else if (isUI && a === "--new-tab") opts.newTab = true;
  else if (isUI && (a === "--port" || a.startsWith("--port="))) {
    const v = a.includes("=") ? a.split("=")[1] : argv[++i];
    opts.port = Number(v);
    if (!Number.isInteger(opts.port) || opts.port < 0 || opts.port > 65535) fail("--port needs a number from 0 to 65535");
  } else args.push(a);
}

function build() {
  const run = (goArgs, env) =>
    execFileSync("go", goArgs, { cwd: ROOT, env: { ...process.env, ...env }, encoding: "utf8", stdio: ["ignore", "pipe", "inherit"] }).trim();
  let goroot;
  try {
    goroot = run(["env", "GOROOT"], {});
  } catch {
    if (fs.existsSync(WASM) && fs.existsSync(EXEC_JS)) return; // use the last build
    fail("Go is needed to build GP Studio for Node.js (https://go.dev/dl/).");
  }
  fs.mkdirSync(OUT, { recursive: true });
  const src = ["lib/wasm", "misc/wasm"].map((d) => path.join(goroot, d, "wasm_exec.js")).find((f) => fs.existsSync(f));
  if (!src) fail("wasm_exec.js not found in " + goroot);
  fs.copyFileSync(src, EXEC_JS);
  try {
    run(["build", "-trimpath", "-o", WASM, "./cmd/gpstudio-node"], { GOOS: "js", GOARCH: "wasm", CGO_ENABLED: "0" });
  } catch {
    fail("building dist-node/gpstudio.wasm failed (see above).");
  }
}

// Go's js/wasm port uses POSIX paths. On Windows, present C:\x as /C:/x to
// Go and translate back for Node's fs calls.
function windowsFS(real) {
  const toNode = (p) => {
    if (typeof p !== "string" || !/^\/[A-Za-z]:(\/|$)/.test(p)) return p;
    return p.length === 3 ? p.slice(1) + "/" : p.slice(1); // "/C:" is the drive root "C:/"
  };
  const toGo = (p) => (typeof p === "string" && /^[A-Za-z]:[\\/]/.test(p) ? "/" + p.replace(/\\/g, "/") : p);
  const twoPaths = new Set(["rename", "link", "symlink"]);
  windowsFS.toNode = toNode;
  windowsFS.toGo = toGo;
  // The proxy wraps an empty object: fs.constants is read-only on fs itself,
  // and a proxy over fs may not return a changed copy of it.
  return new Proxy({}, {
    get(_, prop) {
      const target = real;
      // Node on Windows has no O_DIRECTORY, and Go's js/wasm port then
      // refuses to open folders ("O_DIRECTORY is not supported on Windows").
      // Windows opens folders without it, so declare it as a no-op flag.
      if (prop === "constants") return { ...target.constants, O_DIRECTORY: target.constants.O_DIRECTORY ?? 0 };
      const v = target[prop];
      if (typeof v !== "function") return v;
      return (...a) => {
        if (a.length > 0) a[0] = toNode(a[0]);
        if (twoPaths.has(prop) && a.length > 1) a[1] = toNode(a[1]);
        if (prop === "readlink") {
          const cb = a[a.length - 1];
          a[a.length - 1] = (err, link) => cb(err, toGo(link));
        }
        return v.apply(target, a);
      };
    },
  });
}

function setupGlobals() {
  if (process.platform === "win32") {
    globalThis.fs = windowsFS(fs);
    // Go resolves file paths with Node's path module; keep them in Go's form.
    const { toNode, toGo } = windowsFS;
    globalThis.path = { ...path, resolve: (...a) => toGo(path.resolve(...a.map(toNode))) };
    const cwd = process.cwd();
    process.cwd = () => "/" + cwd.replace(/\\/g, "/");
  } else {
    globalThis.fs = fs;
  }
  globalThis.path ??= path;
}

function openBrowser(url) {
  const [cmd, cmdArgs] =
    process.platform === "win32" ? ["rundll32", ["url.dll,FileProtocolHandler", url]]
    : process.platform === "darwin" ? ["open", [url]]
    : ["xdg-open", [url]];
  try {
    const child = spawn(cmd, cmdArgs, { stdio: "ignore", detached: true });
    child.on("error", () => console.log("Could not open a browser; open the link above yourself."));
    child.unref();
  } catch {
    console.log("Could not open a browser; open the link above yourself.");
  }
}

// freePort returns the first port from start that can be bound on
// 127.0.0.1, or 0 (any free port) if none of the next 100 can.
async function freePort(start) {
  for (let p = start; p < start + 100 && p <= 65535; p++) {
    const ok = await new Promise((resolve) => {
      const t = http.createServer();
      t.once("error", () => resolve(false));
      t.listen(p, "127.0.0.1", () => t.close(() => resolve(true)));
    });
    if (ok) return p;
  }
  return 0;
}

// askQuit asks an older GP Studio UI on port to stop, with its token from
// the session file, and reports whether it agreed.
function askQuit(port, token) {
  if (!token) return Promise.resolve(false);
  return new Promise((resolve) => {
    const req = http.request({
      host: "127.0.0.1", port, path: "/api/quit", method: "POST", timeout: 3000,
      headers: { "Content-Type": "application/json", "X-GPStudio-Token": token, Host: `127.0.0.1:${port}` },
    }, (res) => { res.resume(); resolve(res.statusCode === 200); });
    req.on("error", () => resolve(false));
    req.on("timeout", () => { req.destroy(); resolve(false); });
    req.end("{}");
  });
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function askPort(suggested) {
  const rl = require("readline").createInterface({ input: process.stdin, output: process.stdout });
  return new Promise((resolve) => {
    const ask = () =>
      rl.question(`Port to use [${suggested}]: `, (a) => {
        a = a.trim();
        if (a === "") { rl.close(); return resolve(suggested); }
        const n = Number(a);
        if (Number.isInteger(n) && n >= 1 && n <= 65535) { rl.close(); return resolve(n); }
        console.log("Enter a number from 1 to 65535, or press Enter for the suggested port.");
        ask();
      });
    ask();
  });
}

function serveUI() {
  const ui = globalThis.gpstudioUI;
  const server = http.createServer((req, res) => {
    const chunks = [];
    let size = 0;
    let tooBig = false;
    req.on("data", (c) => {
      size += c.length;
      if (size > MAX_BODY) tooBig = true;
      else chunks.push(c);
    });
    req.on("end", async () => {
      if (tooBig) {
        res.writeHead(413, { "Content-Type": "application/json" });
        res.end('{"error":"request too large"}');
        return;
      }
      const headers = {};
      for (const [k, v] of Object.entries(req.headers)) headers[k] = Array.isArray(v) ? v : [String(v)];
      try {
        const out = JSON.parse(await ui.handle(req.method, req.url, JSON.stringify(headers), Buffer.concat(chunks).toString("base64")));
        res.writeHead(out.status, out.headers || {});
        res.end(Buffer.from(out.body, "base64"));
      } catch (e) {
        res.writeHead(500, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: "internal error" }));
        console.error(e);
      }
    });
  });
  server.on("listening", async () => {
    const info = JSON.parse(await ui.start(server.address().port));
    console.log(`GP Studio UI for ${info.dir}\n\n  ${info.url}\n`);
    console.log("Listening on 127.0.0.1 only. Keep this link private; press Ctrl+C to stop.");
    if (!opts.open && !opts.newTab) return;
    // A tab from the last run reloads itself; open one only if none comes back.
    (opts.newTab ? Promise.resolve("false") : ui.pageConnected()).then((found) => {
      if (found === "true") console.log("Reloaded the GP Studio tab that was already open (--new-tab opens another).");
      else openBrowser(info.url);
    });
  });
  // A newer run took over this port (POST /api/quit).
  globalThis.gpstudioQuit = () => {
    console.log("A new GP Studio UI run took over this port; stopping.");
    process.exit(0);
  };
  let replaced = false;
  // Port busy (or not allowed): offer the next free port, or let the user type one.
  server.on("error", async (e) => {
    if (!["EADDRINUSE", "EACCES"].includes(e.code)) fail(e.message);
    const port = opts.port;
    // An older GP Studio UI on this port: ask it to stop, then take its place.
    if (!replaced && e.code === "EADDRINUSE" && port !== 0) {
      replaced = true;
      if (await askQuit(port, await ui.previousToken(port))) {
        for (let i = 0; i < 50; i++) {
          await sleep(100);
          if (await freePort(port) === port) {
            console.log(`Stopped the GP Studio UI that was already running on port ${port}.`);
            server.listen(port, "127.0.0.1");
            return;
          }
        }
      }
    }
    const free = await freePort(port + 1);
    if (!process.stdin.isTTY) fail(`cannot use port ${port} (${e.code}); run again with --port ${free}, or --port 0 for any free port`);
    console.log(`Port ${port} is not available (it may be in use by another program).`);
    opts.port = await askPort(free);
    server.listen(opts.port, "127.0.0.1");
  });
  server.listen(opts.port, "127.0.0.1");
  process.on("SIGINT", () => process.exit(0));
}

if (opts.build) build();
else if (!fs.existsSync(WASM) || !fs.existsSync(EXEC_JS)) fail("dist-node/gpstudio.wasm is missing; run without --no-build.");

setupGlobals();
require(EXEC_JS);

globalThis.gpstudioReady = serveUI;
const go = new Go();
// Windows absolute paths in arguments (C:\x or C:/x, alone or after --flag=)
// in Go's form, /C:/x, as Go under js/wasm sees only paths that start with /.
const winAbs = /^([A-Za-z]:[\\/].*)$/;
const goArg = (a) => {
  if (process.platform !== "win32") return a;
  const eq = a.startsWith("--") ? a.indexOf("=") : -1;
  const [head, val] = eq > 0 ? [a.slice(0, eq + 1), a.slice(eq + 1)] : ["", a];
  return winAbs.test(val) ? head + "/" + val.replace(/\\/g, "/") : a;
};
go.argv = ["gpstudio", ...args.map(goArg)];
const tmp = os.tmpdir();
// Go's js/wasm runtime caps argv plus environment at a few KB, so pass only
// what GP Studio reads.
go.env = { TMPDIR: process.platform === "win32" ? "/" + tmp.replace(/\\/g, "/") : tmp };
for (const k of ["HOME", "NO_COLOR", "TERM"]) if (process.env[k]) go.env[k] = process.env[k];
// The folder where the installed tool keeps its settings (ui --add's list of
// repositories), so both editions share one list.
const toGo = (p) => (process.platform === "win32" ? "/" + p.replace(/\\/g, "/") : p);
const configDir = process.platform === "win32" ? process.env.APPDATA
  : process.platform === "darwin" ? path.join(os.homedir(), "Library", "Application Support")
  : process.env.XDG_CONFIG_HOME || path.join(os.homedir(), ".config");
if (configDir) go.env.XDG_CONFIG_HOME = toGo(configDir);
if (!go.env.HOME) go.env.HOME = toGo(os.homedir());
go.exit = (code) => process.exit(code);
WebAssembly.instantiate(fs.readFileSync(WASM), go.importObject)
  .then((r) => go.run(r.instance))
  .catch((e) => fail(String(e)));
