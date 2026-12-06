package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// Selection is the set of modules chosen by a config.
type Selection struct {
	CI       *Module
	Language *Module
	Cloud    *Module
	Registry *Module
	Deploy   *Module
}

func (s Selection) all() []*Module {
	return []*Module{s.CI, s.Language, s.Cloud, s.Registry, s.Deploy}
}

func (s *Selection) set(section string, m *Module) {
	switch section {
	case "ci":
		s.CI = m
	case "language":
		s.Language = m
	case "cloud":
		s.Cloud = m
	case "registry":
		s.Registry = m
	case "deploy":
		s.Deploy = m
	}
}

// ParseConfig turns YAML (or JSON) config bytes into a JSON-compatible map.
// Numbers are kept as json.Number so integers survive unchanged.
func ParseConfig(b []byte) (map[string]any, error) {
	j, err := yaml.YAMLToJSON(b)
	if err != nil {
		return nil, fmt.Errorf("config is not valid YAML: %w", err)
	}
	var m map[string]any
	if err := decodeJSON(j, &m); err != nil {
		return nil, fmt.Errorf("config must be a mapping: %w", err)
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

// BaseSchema returns the schema shared by all pipelines, with the module
// selector enums filled from the catalog. Front ends ask these first.
func (c *Catalog) BaseSchema() (map[string]any, error) {
	s, err := readJSON(c.fsys, "schema/base.schema.json")
	if err != nil {
		return nil, err
	}
	props := s["properties"].(map[string]any)
	for _, sec := range moduleSections {
		p := props[sec].(map[string]any)["properties"].(map[string]any)[selectorKey[sec]].(map[string]any)
		// oneOf with const + title lets forms show "Java (Maven)" while the
		// config stores the id "java-maven".
		var choices []any
		for _, id := range c.ModuleIDs(sec) {
			m, err := c.Module(sec, id)
			if err != nil {
				return nil, err
			}
			choices = append(choices, map[string]any{"const": id, "title": m.Title})
		}
		p["oneOf"] = choices
	}
	return s, nil
}

// Schema returns the full schema for a selection: the base schema with each
// module's fragment merged into its section. Sections become closed
// (additionalProperties: false) so typos in config are reported.
func (c *Catalog) Schema(sel Selection) (map[string]any, error) {
	s, err := c.BaseSchema()
	if err != nil {
		return nil, err
	}
	props := s["properties"].(map[string]any)
	for _, m := range sel.all() {
		sec := props[m.Section].(map[string]any)
		secProps := sec["properties"].(map[string]any)
		if fp, ok := m.Schema["properties"].(map[string]any); ok {
			for k, v := range fp {
				if _, exists := secProps[k]; exists {
					return nil, fmt.Errorf("module %s redefines %s.%s", m.ID, m.Section, k)
				}
				secProps[k] = v
			}
		}
		req, _ := sec["required"].([]any)
		if fr, ok := m.Schema["required"].([]any); ok {
			req = append(req, fr...)
		}
		sec["required"] = req
		sec["additionalProperties"] = false
	}
	return s, nil
}

// retired lists options earlier template sets had. Saved settings may still
// hold them (the UI saves every value), so they are dropped, not rejected.
var retired = []string{
	"cloud.create_oidc_provider", // 0.3.0: no infrastructure code is generated
	"registry.create_repository", // 0.3.0: idem
}

func dropRetired(cfg map[string]any) {
	for _, path := range retired {
		sec, key, _ := strings.Cut(path, ".")
		if m, ok := cfg[sec].(map[string]any); ok {
			delete(m, key)
		}
	}
}

// Resolve validates a raw config, applies schema defaults, and returns the
// final config together with the selected modules.
func (c *Catalog) Resolve(raw map[string]any) (map[string]any, Selection, error) {
	cfg := deepCopy(raw).(map[string]any)
	dropRetired(cfg)
	base, err := c.BaseSchema()
	if err != nil {
		return nil, Selection{}, err
	}
	applyDefaults(base, cfg)

	var sel Selection
	for _, sec := range moduleSections {
		id, _ := lookup(cfg, sec+"."+selectorKey[sec]).(string)
		path := sec + "." + selectorKey[sec]
		if id == "" {
			return nil, sel, &ConfigError{[]Problem{{path, fmt.Sprintf("required, one of %v", c.ModuleIDs(sec))}}}
		}
		if _, ok := c.Modules[sec][id]; !ok {
			return nil, sel, &ConfigError{[]Problem{{path, fmt.Sprintf("unknown %s %q, one of %v", sec, id, c.ModuleIDs(sec))}}}
		}
		m, err := c.Module(sec, id)
		if err != nil {
			return nil, sel, err
		}
		sel.set(sec, m)
	}

	// Zip packages use no registry: its settings are ignored.
	if rc := sel.Registry.RequiresCloud; rc != "" && rc != sel.Cloud.ID && (sel.Deploy == nil || sel.Deploy.Package != "zip") {
		return nil, sel, &ConfigError{[]Problem{{"registry.type", fmt.Sprintf("%s needs cloud provider %s", sel.Registry.Title, rc)}}}
	}

	schema, err := c.Schema(sel)
	if err != nil {
		return nil, sel, err
	}
	applyDefaults(schema, cfg)
	if err := validate(schema, cfg); err != nil {
		return nil, sel, err
	}
	if d := sel.Deploy; d.RequiresRegistry != "" && !slices.Contains(strings.Split(d.RequiresRegistry, ","), sel.Registry.ID) {
		want := strings.ReplaceAll(d.RequiresRegistry, ",", " or ")
		return nil, sel, &ConfigError{[]Problem{{"deploy.target", fmt.Sprintf("%s deploys images from %s only; choose registry type %s", d.Title, want, want)}}}
	}
	if sign, _ := lookup(cfg, "security.sign").(bool); sel.Deploy.RequiresSign && !sign {
		return nil, sel, &ConfigError{[]Problem{{"security.sign", "must be on to deploy: CD verifies the image signature before every deploy after the first environment"}}}
	}
	if ts := sel.CI.DeployTargets; len(ts) > 0 && !slices.Contains(ts, sel.Deploy.ID) {
		return nil, sel, &ConfigError{[]Problem{{"deploy.target", fmt.Sprintf("%s is not available with %s yet; choose one of %s", sel.Deploy.Title, sel.CI.Title, strings.Join(ts, ", "))}}}
	}
	if err := checkEnvironments(cfg); err != nil {
		return nil, sel, err
	}
	if err := c.checkMirrors(cfg); err != nil {
		return nil, sel, err
	}
	return cfg, sel, nil
}

// Problem is one invalid value in a config.
type Problem struct {
	Path    string `json:"path"` // dotted, e.g. "cloud.region"; empty for the root
	Message string `json:"message"`
}

// ConfigError lists every problem found in a config, so front ends can show
// them next to the right fields.
type ConfigError struct{ Problems []Problem }

func (e *ConfigError) Error() string {
	lines := []string{"invalid config:"}
	for _, p := range e.Problems {
		path := p.Path
		if path == "" {
			path = "(root)"
		}
		lines = append(lines, "  "+path+": "+p.Message)
	}
	return strings.Join(lines, "\n")
}

func validate(schema map[string]any, cfg map[string]any) error {
	comp := jsonschema.NewCompiler()
	if err := comp.AddResource("gpstudio.schema.json", schema); err != nil {
		return err
	}
	sch, err := comp.Compile("gpstudio.schema.json")
	if err != nil {
		return fmt.Errorf("internal schema error: %w", err)
	}
	err = sch.Validate(any(cfg))
	if err == nil {
		return nil
	}
	ve, ok := err.(*jsonschema.ValidationError)
	if !ok {
		return fmt.Errorf("invalid config: %w", err)
	}
	printer := message.NewPrinter(language.English)
	ce := &ConfigError{}
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			// Report a missing property on the property itself, so forms can
			// mark that one field rather than its whole section.
			if req, ok := e.ErrorKind.(*kind.Required); ok {
				for _, m := range req.Missing {
					ce.Problems = append(ce.Problems, Problem{strings.Join(append(append([]string{}, e.InstanceLocation...), m), "."), "required"})
				}
				return
			}
			ce.Problems = append(ce.Problems, Problem{strings.Join(e.InstanceLocation, "."), e.ErrorKind.LocalizedString(printer)})
			return
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	return ce
}

// SchemaFor returns the merged schema for whatever modules a (possibly
// partial) config selects. Missing or unknown selections fall back to the
// default, or the first available module, so a form can always be drawn.
func (c *Catalog) SchemaFor(raw map[string]any) (map[string]any, error) {
	cfg := deepCopy(raw).(map[string]any)
	base, err := c.BaseSchema()
	if err != nil {
		return nil, err
	}
	applyDefaults(base, cfg)
	var sel Selection
	for _, sec := range moduleSections {
		id, _ := lookup(cfg, sec+"."+selectorKey[sec]).(string)
		if _, ok := c.Modules[sec][id]; !ok {
			id = c.ModuleIDs(sec)[0]
		}
		m, err := c.Module(sec, id)
		if err != nil {
			return nil, err
		}
		sel.set(sec, m)
	}
	return c.Schema(sel)
}

// applyDefaults fills missing properties from "default" values, recursing
// into objects (including objects created from an object default).
func applyDefaults(schema map[string]any, inst map[string]any) {
	props, _ := schema["properties"].(map[string]any)
	for name, ps := range props {
		p, ok := ps.(map[string]any)
		if !ok {
			continue
		}
		if _, present := inst[name]; !present {
			if d, ok := p["default"]; ok {
				inst[name] = deepCopy(d)
			}
		}
		if child, ok := inst[name].(map[string]any); ok {
			applyDefaults(p, child)
		}
		// Arrays of objects: each item gets its own defaults.
		if items, ok := p["items"].(map[string]any); ok {
			if list, ok := inst[name].([]any); ok {
				for _, it := range list {
					if child, ok := it.(map[string]any); ok {
						applyDefaults(items, child)
					}
				}
			}
		}
	}
}

// lookup reads a dotted path such as "security.sign" from a config map.
func lookup(m map[string]any, dotted string) any {
	var cur any = m
	for _, part := range strings.Split(dotted, ".") {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[part]
	}
	return cur
}

func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = deepCopy(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = deepCopy(x)
		}
		return out
	default:
		return v
	}
}

func readJSON(fsys fs.FS, name string) (map[string]any, error) {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := decodeJSON(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return m, nil
}

func decodeJSON(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return d.Decode(v)
}
