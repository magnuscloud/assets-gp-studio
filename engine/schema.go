package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// Selection is the set of modules chosen by a config.
type Selection struct {
	CI       *Module
	Language *Module
	Cloud    *Module
}

func (s Selection) all() []*Module { return []*Module{s.CI, s.Language, s.Cloud} }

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
		ids := c.ModuleIDs(sec)
		enum := make([]any, len(ids))
		for i, id := range ids {
			enum[i] = id
		}
		p["enum"] = enum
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

// Resolve validates a raw config, applies schema defaults, and returns the
// final config together with the selected modules.
func (c *Catalog) Resolve(raw map[string]any) (map[string]any, Selection, error) {
	cfg := deepCopy(raw).(map[string]any)
	base, err := c.BaseSchema()
	if err != nil {
		return nil, Selection{}, err
	}
	applyDefaults(base, cfg)

	var sel Selection
	for _, sec := range moduleSections {
		id, _ := lookup(cfg, sec+"."+selectorKey[sec]).(string)
		if id == "" {
			return nil, sel, fmt.Errorf("%s.%s is required (one of %v)", sec, selectorKey[sec], c.ModuleIDs(sec))
		}
		m, err := c.Module(sec, id)
		if err != nil {
			return nil, sel, err
		}
		switch sec {
		case "ci":
			sel.CI = m
		case "language":
			sel.Language = m
		case "cloud":
			sel.Cloud = m
		}
	}

	schema, err := c.Schema(sel)
	if err != nil {
		return nil, sel, err
	}
	applyDefaults(schema, cfg)
	if err := validate(schema, cfg); err != nil {
		return nil, sel, err
	}
	return cfg, sel, nil
}

func validate(schema map[string]any, cfg map[string]any) error {
	comp := jsonschema.NewCompiler()
	if err := comp.AddResource("secureflow.schema.json", schema); err != nil {
		return err
	}
	sch, err := comp.Compile("secureflow.schema.json")
	if err != nil {
		return fmt.Errorf("internal schema error: %w", err)
	}
	if err := sch.Validate(any(cfg)); err != nil {
		var ve *jsonschema.ValidationError
		if ok := asValidationError(err, &ve); ok {
			return fmt.Errorf("invalid config:\n%s", formatValidation(ve))
		}
		return fmt.Errorf("invalid config: %w", err)
	}
	return nil
}

func asValidationError(err error, target **jsonschema.ValidationError) bool {
	ve, ok := err.(*jsonschema.ValidationError)
	if ok {
		*target = ve
	}
	return ok
}

// formatValidation flattens schema errors into "path: message" lines.
func formatValidation(ve *jsonschema.ValidationError) string {
	printer := message.NewPrinter(language.English)
	var lines []string
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			p := strings.Join(e.InstanceLocation, ".")
			if p == "" {
				p = "(root)"
			}
			lines = append(lines, fmt.Sprintf("  %s: %s", p, e.ErrorKind.LocalizedString(printer)))
			return
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	return strings.Join(lines, "\n")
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
