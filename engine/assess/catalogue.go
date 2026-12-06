package assess

import (
	"fmt"
	"io/fs"
	"regexp"

	"github.com/goccy/go-yaml"
)

// Result values, from best to worst; unknown, n/a and accepted are not scored.
const (
	Pass       = "pass"
	Equivalent = "equivalent" // met with a recognised tool that is not GP Studio's default
	Partial    = "partial"
	Fail       = "fail"
	Unknown    = "unknown"
	NA         = "n/a"
	Accepted   = "accepted" // failed or partial, accepted in the exceptions file
)

// Weights by severity.
var Weights = map[string]int{"critical": 10, "high": 5, "medium": 2, "low": 1}

// Catalogue is templates/assess/controls.yaml.
type Catalogue struct {
	Categories []Category `yaml:"categories"`
	Controls   []*Control `yaml:"controls"`
}

// Category groups controls in the report.
type Category struct {
	ID    string `yaml:"id" json:"id"`
	Title string `yaml:"title" json:"title"`
}

// Control is one requirement of the golden path.
type Control struct {
	ID       string   `yaml:"id" json:"id"`
	Title    string   `yaml:"title" json:"title"`
	Category string   `yaml:"category" json:"category"`
	Severity string   `yaml:"severity" json:"severity"`
	Level    int      `yaml:"level" json:"level"`
	Evidence string   `yaml:"evidence" json:"evidence,omitempty"` // files (default) or settings
	Why      string   `yaml:"why" json:"why"`
	Golden   string   `yaml:"golden" json:"golden"`
	Fix      Fix      `yaml:"fix" json:"fix"`
	Refs     []string `yaml:"refs" json:"refs,omitempty"`
}

// Fix is the hint Modernize acts on.
type Fix struct {
	Kind string `yaml:"kind" json:"kind"` // pin, set, add-step, replace-credential, adopt-module, manual
	Text string `yaml:"text" json:"text"`
}

var (
	idRE     = regexp.MustCompile(`^GP-[A-Z]{2}-\d{2}$`)
	fixKinds = map[string]bool{"pin": true, "set": true, "add-step": true, "replace-credential": true, "adopt-module": true, "manual": true}
)

// LoadCatalogue reads assess/controls.yaml from fsys and checks it against
// the checks this build knows.
func LoadCatalogue(fsys fs.FS) (*Catalogue, error) {
	b, err := fs.ReadFile(fsys, "assess/controls.yaml")
	if err != nil {
		return nil, err
	}
	c := &Catalogue{}
	if err := yaml.UnmarshalWithOptions(b, c, yaml.DisallowUnknownField()); err != nil {
		return nil, fmt.Errorf("assess/controls.yaml: %w", err)
	}
	cats := map[string]bool{}
	for _, cat := range c.Categories {
		cats[cat.ID] = true
	}
	seen := map[string]bool{}
	for _, ctl := range c.Controls {
		switch {
		case !idRE.MatchString(ctl.ID) || seen[ctl.ID]:
			return nil, fmt.Errorf("assess/controls.yaml: bad or duplicate id %q", ctl.ID)
		case !cats[ctl.Category]:
			return nil, fmt.Errorf("assess/controls.yaml: %s: unknown category %q", ctl.ID, ctl.Category)
		case Weights[ctl.Severity] == 0:
			return nil, fmt.Errorf("assess/controls.yaml: %s: unknown severity %q", ctl.ID, ctl.Severity)
		case ctl.Level < 1 || ctl.Level > 3:
			return nil, fmt.Errorf("assess/controls.yaml: %s: level must be 1, 2 or 3", ctl.ID)
		case ctl.Evidence != "" && ctl.Evidence != "files" && ctl.Evidence != "settings":
			return nil, fmt.Errorf("assess/controls.yaml: %s: evidence must be files or settings", ctl.ID)
		case !fixKinds[ctl.Fix.Kind] || ctl.Fix.Text == "":
			return nil, fmt.Errorf("assess/controls.yaml: %s: fix needs a known kind and text", ctl.ID)
		case ctl.Title == "" || ctl.Why == "" || ctl.Golden == "":
			return nil, fmt.Errorf("assess/controls.yaml: %s: title, why and golden are required", ctl.ID)
		case checks[ctl.ID] == nil:
			return nil, fmt.Errorf("assess/controls.yaml: %s has no check in this build", ctl.ID)
		}
		seen[ctl.ID] = true
	}
	for id := range checks {
		if !seen[id] {
			return nil, fmt.Errorf("check %s is not in assess/controls.yaml", id)
		}
	}
	return c, nil
}

// Control returns the control with id, or nil.
func (c *Catalogue) Control(id string) *Control {
	for _, ctl := range c.Controls {
		if ctl.ID == id {
			return ctl
		}
	}
	return nil
}
