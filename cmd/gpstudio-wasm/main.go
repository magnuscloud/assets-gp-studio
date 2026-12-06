//go:build js && wasm

// Command gpstudio-wasm runs the GP Studio engine inside a web browser
// (WebAssembly), for machines where the desktop binary cannot be run yet.
// Everything happens in the browser tab: no server, nothing is uploaded.
package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"syscall/js"
	"time"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	"github.com/magnuscloud/assets-gp-studio/internal/brand"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

var cat *engine.Catalog

func main() {
	var err error
	cat, err = engine.LoadCatalog(templates.FS)
	if err != nil {
		panic(err)
	}
	api := js.Global().Get("Object").New()
	api.Set("info", fn(info))
	api.Set("schema", fn(schema))
	api.Set("preview", fn(preview))
	api.Set("zip", fn(zipFiles))
	js.Global().Set("gpstudio", api)
	js.Global().Call("dispatchEvent", js.Global().Get("Event").New("gpstudio-ready"))
	select {}
}

// fn wraps a JSON-in, JSON-out function for JavaScript.
func fn(f func(map[string]any) (any, error)) js.Func {
	return js.FuncOf(func(_ js.Value, args []js.Value) any {
		in := map[string]any{}
		if len(args) > 0 && args[0].Type() == js.TypeString {
			if err := decode(args[0].String(), &in); err != nil {
				return encode(map[string]string{"error": err.Error()})
			}
		}
		out, err := f(in)
		if err != nil {
			return encode(map[string]string{"error": err.Error()})
		}
		return encode(out)
	})
}

func info(map[string]any) (any, error) {
	available, err := cat.Available()
	if err != nil {
		return nil, err
	}
	features, err := cat.FeatureCards()
	if err != nil {
		return nil, err
	}
	tips, err := cat.UsageTips()
	if err != nil {
		return nil, err
	}
	steps, err := cat.Steps()
	if err != nil {
		return nil, err
	}
	next, err := cat.ComingNext()
	if err != nil {
		return nil, err
	}
	samples, err := cat.Samples()
	if err != nil {
		return nil, err
	}
	controls, err := assess.LoadControlsInfo(cat.FS())
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"name": brand.Name, "tagline": brand.Tagline, "version": brand.Version + " (browser)", "template_set": cat.TemplateSet, "available": available, "features": features, "tips": tips, "steps": steps, "coming_next": next, "samples": samples, "controls": controls,
		"privacy": "Runs entirely in this browser tab. Nothing you type is sent anywhere. Use fake or approved data only.",
		"detection": map[string]any{
			"dir": "(browser: no repository folder)", "has_dockerfile": false, "existing_pipelines": []string{},
			"suggested": map[string]any{
				"project":  map[string]any{"name": "demo-app"},
				"ci":       map[string]any{"system": "github-actions", "repository": "example-org/demo-app"},
				"language": map[string]any{"id": "java-maven"},
				"cloud":    map[string]any{"provider": "aws", "region": "ap-south-1"},
			},
		},
	}, nil
}

func schema(req map[string]any) (any, error) {
	cfg, _ := req["config"].(map[string]any)
	if cfg == nil {
		cfg = map[string]any{}
	}
	return cat.SchemaFor(cfg)
}

type fileView struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Seed    bool   `json:"seed"`
	Content string `json:"content"`
}

func generate(req map[string]any) (*engine.Result, []engine.File, []engine.Problem, error) {
	cfg, _ := req["config"].(map[string]any)
	if cfg == nil {
		cfg = map[string]any{}
	}
	res, err := cat.Generate(cfg)
	if err != nil {
		var ce *engine.ConfigError
		if errors.As(err, &ce) {
			return nil, nil, ce.Problems, nil
		}
		return nil, nil, nil, err
	}
	cf, err := engine.ConfigFile(res.Config)
	if err != nil {
		return nil, nil, nil, err
	}
	return res, append([]engine.File{cf}, res.Files...), nil, nil
}

func preview(req map[string]any) (any, error) {
	res, files, problems, err := generate(req)
	if err != nil {
		return nil, err
	}
	if problems != nil {
		return map[string]any{"ok": false, "problems": problems}, nil
	}
	var views []fileView
	for _, f := range files {
		views = append(views, fileView{Path: f.Path, Status: engine.Create, Seed: f.Seed, Content: string(f.Content)})
	}
	return map[string]any{"ok": true, "architecture": res.ArchitectureText(), "drawio": res.Pipeline.ArchitectureDrawio(), "pipeline": res.Pipeline, "files": views}, nil
}

// zipFiles returns the generated files as a base64 ZIP, laid out as they
// would be in the repository root.
func zipFiles(req map[string]any) (any, error) {
	res, files, problems, err := generate(req)
	if err != nil {
		return nil, err
	}
	if problems != nil {
		return map[string]any{"ok": false, "problems": problems}, nil
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.Path, Method: zip.Deflate, Modified: time.Now()})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.Content); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	name := strings.ReplaceAll(res.Pipeline.Project, "/", "-") + "-" + brand.Command + ".zip"
	return map[string]any{"ok": true, "filename": name, "base64": base64.StdEncoding.EncodeToString(buf.Bytes())}, nil
}

func decode(s string, v any) error {
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	return d.Decode(v)
}

func encode(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
