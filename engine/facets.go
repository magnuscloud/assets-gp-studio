package engine

import "fmt"

// Facets are what the sample tables show and filter on for a starter
// sample or a sample existing pipeline: its CI system, app stack, cloud and
// deploy targets, as labels from the catalog (title, or short for cloud and
// deploy). Cloud is empty when nothing is deployed.
type Facets struct {
	CI      string   `json:"ci"`
	Stack   string   `json:"stack"`
	Cloud   string   `json:"cloud"`
	Targets []string `json:"targets"`
}

// short is a module's table label: per cloud, then short, then title.
func short(m *Module, cloud string) string {
	if v := m.ShortByCloud[cloud]; v != "" {
		return v
	}
	if m.Short != "" {
		return m.Short
	}
	return m.Title
}

// Facets labels a CI system, language, cloud and deploy targets (module
// ids). No targets, or only "none", means CI only.
func (c *Catalog) Facets(ci, language, cloud string, targets []string) (Facets, error) {
	var f Facets
	get := func(section, id string) (*Module, error) {
		m, err := c.Module(section, id)
		if err != nil {
			return nil, fmt.Errorf("facets: %w", err)
		}
		return m, nil
	}
	if ci != "" {
		m, err := get("ci", ci)
		if err != nil {
			return f, err
		}
		f.CI = m.Title
	}
	if language != "" {
		m, err := get("language", language)
		if err != nil {
			return f, err
		}
		f.Stack = m.Title
	}
	deploys := false
	for _, t := range targets {
		m, err := get("deploy", t)
		if err != nil {
			return f, err
		}
		deploys = deploys || t != NoModule
		f.Targets = append(f.Targets, short(m, cloud))
	}
	if len(targets) == 0 {
		f.Targets = []string{"None (CI only)"}
	}
	if deploys && cloud != "" {
		m, err := get("cloud", cloud)
		if err != nil {
			return f, err
		}
		f.Cloud = short(m, cloud)
	}
	return f, nil
}

// selFacets labels a resolved starter sample's selection.
func (c *Catalog) selFacets(sel Selection) (Facets, error) {
	id := func(m *Module) string {
		if m == nil {
			return ""
		}
		return m.ID
	}
	var targets []string
	if sel.Deploy != nil {
		targets = []string{sel.Deploy.ID}
	}
	return c.Facets(id(sel.CI), id(sel.Language), id(sel.Cloud), targets)
}
