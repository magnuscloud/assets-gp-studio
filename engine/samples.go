package engine

import (
	"fmt"
	"io/fs"
	"path"
	"strings"
)

// SampleInfo is one starter sample as listed in catalog.yaml.
type SampleInfo struct {
	ID    string `yaml:"id" json:"id"`
	Title string `yaml:"title" json:"title"`
	Text  string `yaml:"text" json:"text"`
}

// Sample is a starter sample with its settings and a one-line setup summary.
type Sample struct {
	SampleInfo
	Summary string         `json:"summary"` // e.g. "GitHub Actions · Java (Maven) · AWS · Amazon ECR"
	Config  map[string]any `json:"config"`
	Badge   Badge          `json:"badge"`  // end-to-end verification of its CI system and deploy target
	Facets  Facets         `json:"facets"` // labels for the sample table's columns and filters
}

// Samples loads every starter sample (samples/<id>.yaml), in catalog order.
func (c *Catalog) Samples() ([]Sample, error) {
	runs, err := c.verifications(false) // starter samples show Generate runs only
	if err != nil {
		return nil, err
	}
	out := make([]Sample, 0, len(c.SampleList))
	for _, s := range c.SampleList {
		cfg, err := c.SampleConfig(s.ID)
		if err != nil {
			return nil, err
		}
		resolved, sel, err := c.Resolve(cfg)
		if err != nil {
			return nil, fmt.Errorf("sample %s: %w", s.ID, err)
		}
		var parts []string
		for _, m := range sel.all() {
			if m != nil && m.ID != NoModule {
				parts = append(parts, m.Title)
			}
		}
		facets, err := c.selFacets(sel)
		if err != nil {
			return nil, fmt.Errorf("sample %s: %w", s.ID, err)
		}
		out = append(out, Sample{SampleInfo: s, Summary: strings.Join(parts, " · "), Config: cfg, Badge: BadgeFor(resolved, runs), Facets: facets})
	}
	return out, nil
}

// SampleConfig returns the settings of one starter sample.
func (c *Catalog) SampleConfig(id string) (map[string]any, error) {
	for _, s := range c.SampleList {
		if s.ID != id {
			continue
		}
		b, err := fs.ReadFile(c.fsys, path.Join("samples", id+".yaml"))
		if err != nil {
			return nil, fmt.Errorf("sample %s: %w", id, err)
		}
		cfg, err := ParseConfig(b)
		if err != nil {
			return nil, fmt.Errorf("sample %s: %w", id, err)
		}
		return cfg, nil
	}
	return nil, fmt.Errorf("no sample %q (available: %s)", id, strings.Join(c.SampleIDs(), ", "))
}

// SampleIDs lists the starter samples' ids, in catalog order.
func (c *Catalog) SampleIDs() []string {
	ids := make([]string, len(c.SampleList))
	for i, s := range c.SampleList {
		ids[i] = s.ID
	}
	return ids
}
