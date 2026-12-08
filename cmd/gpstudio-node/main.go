//go:build js && wasm

// Command gpstudio-node is GP Studio compiled to WebAssembly for Node.js,
// started by gpstudio.cjs in the repository root. It exists for laptops
// whose application-control policy blocks unsigned programs such as a
// locally built gpstudio.exe, while allowing the signed node.exe.
//
// `ui` runs the same server code as the binary: Node listens on 127.0.0.1
// and hands each request to the server's http.Handler here, so the token,
// Host/Origin checks, security headers and guarded writes are unchanged.
// Any other command runs the normal CLI.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall/js"

	"github.com/magnuscloud/assets-gp-studio/cli"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "ui" {
		os.Exit(cli.Execute())
	}
	fl := flag.NewFlagSet("ui", flag.ContinueOnError)
	var dir string
	fl.StringVar(&dir, "dir", "", "output directory (default output/<project name>)")
	fl.StringVar(&dir, "d", "", "shorthand for --dir")
	var assessDirs multiFlag
	fl.Var(&assessDirs, "assess", "a repository the UI may assess, read-only (repeatable)")
	var add, forget multiFlag
	fl.Var(&add, "add", "like --assess, and keep listing the folder in later runs (repeatable)")
	fl.Var(&forget, "forget", "stop listing a folder kept with --add (repeatable)")
	if err := fl.Parse(os.Args[2:]); err != nil {
		os.Exit(2)
	}
	srv, abs, err := cli.NewUIServer(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
	if err := cli.SetupRepos(srv, add, forget, assessDirs, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
	handler := srv.Handler()

	ui := js.Global().Get("Object").New()
	// start(port) is called once Node is listening; it returns (a Promise
	// of) the link, and records the token for the next run.
	// Both read the session file: Node's file access is asynchronous, so they
	// return Promises (a synchronous call would deadlock the Go runtime).
	ui.Set("start", js.FuncOf(func(_ js.Value, args []js.Value) any {
		port := args[0].Int()
		return newPromise(func() (string, error) {
			srv.UsePort(port)
			cli.StartSession(srv, port)
			b, err := json.Marshal(map[string]string{"url": srv.URL(), "dir": abs})
			return string(b), err
		})
	}))
	// previousToken(port) is a Promise of the last run's token on port, for
	// asking an older run that still holds the port to stop (POST /api/quit).
	ui.Set("previousToken", js.FuncOf(func(_ js.Value, args []js.Value) any {
		port := args[0].Int()
		return newPromise(func() (string, error) { return cli.PreviousToken(port), nil })
	}))
	// pageConnected() is a Promise of whether a tab from the last run found
	// this one within cli.ReconnectWait (it then reloads itself).
	ui.Set("pageConnected", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		return newPromise(func() (string, error) {
			if srv.PageConnected(cli.ReconnectWait) {
				return "true", nil
			}
			return "false", nil
		})
	}))
	// A newer run asked this one to stop (POST /api/quit).
	srv.OnQuit(func() { js.Global().Call("gpstudioQuit") })
	// handle(method, url, headersJSON, bodyBase64) returns a Promise of the
	// response as JSON. The work runs in a goroutine because file access in
	// Node is asynchronous and must not block the JavaScript event loop.
	ui.Set("handle", js.FuncOf(func(_ js.Value, args []js.Value) any {
		method, url, hdrs, body := args[0].String(), args[1].String(), args[2].String(), args[3].String()
		return newPromise(func() (string, error) { return serve(handler, method, url, hdrs, body) })
	}))
	js.Global().Set("gpstudioUI", ui)
	js.Global().Call("gpstudioReady")
	select {}
}

type response struct {
	Status  int                 `json:"status"`
	Headers map[string][]string `json:"headers"`
	Body    string              `json:"body"` // base64
}

// serve runs one request through the server's handler, exactly as net/http
// would, and encodes the response for Node.
func serve(h http.Handler, method, url, hdrsJSON, bodyB64 string) (string, error) {
	var hdrs map[string][]string
	if err := json.Unmarshal([]byte(hdrsJSON), &hdrs); err != nil {
		return "", err
	}
	body, err := base64.StdEncoding.DecodeString(bodyB64)
	if err != nil {
		return "", err
	}
	req := httptest.NewRequest(method, url, bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:0"
	for k, vs := range hdrs {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.Host = req.Header.Get("Host")
	req.Header.Del("Host")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out, err := io.ReadAll(rec.Result().Body)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(response{Status: rec.Code, Headers: rec.Header(), Body: base64.StdEncoding.EncodeToString(out)})
	return string(b), err
}

// newPromise runs fn in a goroutine and settles a JavaScript Promise with
// its result.
func newPromise(fn func() (string, error)) js.Value {
	var exec js.Func
	exec = js.FuncOf(func(_ js.Value, args []js.Value) any {
		resolve, reject := args[0], args[1]
		go func() {
			defer exec.Release()
			defer func() {
				if r := recover(); r != nil {
					reject.Invoke(js.Global().Get("Error").New(fmt.Sprint(r)))
				}
			}()
			s, err := fn()
			if err != nil {
				reject.Invoke(js.Global().Get("Error").New(err.Error()))
				return
			}
			resolve.Invoke(s)
		}()
		return nil
	})
	return js.Global().Get("Promise").New(exec)
}

// multiFlag is a repeatable string flag.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }
