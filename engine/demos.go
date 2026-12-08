package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/goccy/go-yaml"
)

// Sample existing pipelines (templates/demos) for trying Assess, Modernize
// and Migrate without a repository of one's own. They ship inside the tool;
// the UI works on a copy of each, so applying a change never touches the
// shipped files.

// Demo is one sample existing pipeline.
type Demo struct {
	ID    string `yaml:"id" json:"id"`
	Title string `yaml:"title" json:"title"`
	CI    string `yaml:"ci" json:"ci"`
	About string `yaml:"about" json:"about"`
	// What the sample builds and where it deploys (catalog module ids), for
	// the sample table's columns; a sample may deploy to more than one target.
	Language string   `yaml:"language" json:"language"`
	Cloud    string   `yaml:"cloud" json:"cloud,omitempty"`
	Targets  []string `yaml:"targets" json:"targets,omitempty"`
	Facets   Facets   `yaml:"-" json:"facets"`
}

const demosDir = "demos"

// Demos lists the sample existing pipelines in the template set.
func (c *Catalog) Demos() ([]Demo, error) {
	b, err := fs.ReadFile(c.fsys, path.Join(demosDir, "demos.yaml"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var doc struct {
		Demos []Demo `yaml:"demos"`
	}
	if err := yaml.UnmarshalWithOptions(b, &doc, yaml.DisallowUnknownField()); err != nil {
		return nil, fmt.Errorf("demos/demos.yaml: %w", err)
	}
	for i, d := range doc.Demos {
		f, err := c.Facets(d.CI, d.Language, d.Cloud, d.Targets)
		if err != nil {
			return nil, fmt.Errorf("demos/demos.yaml: %s: %w", d.ID, err)
		}
		doc.Demos[i].Facets = f
		if !projectDirRE.MatchString(d.ID) {
			return nil, fmt.Errorf("demos/demos.yaml: bad id %q", d.ID)
		}
		if fi, err := fs.Stat(c.fsys, path.Join(demosDir, d.ID)); err != nil || !fi.IsDir() {
			return nil, fmt.Errorf("demos/demos.yaml: no folder demos/%s", d.ID)
		}
	}
	return doc.Demos, nil
}

// DemoCopy returns the working copy of demo id under base, writing it from
// the template set first when it is missing or reset is true (which removes
// any earlier copy, with every change made to it).
func (c *Catalog) DemoCopy(base, id string, reset bool) (string, error) {
	demos, err := c.Demos()
	if err != nil {
		return "", err
	}
	known := false
	for _, d := range demos {
		known = known || d.ID == id
	}
	if !known {
		return "", fmt.Errorf("unknown sample %q", id)
	}
	dir := filepath.Join(base, id)
	if _, err := os.Stat(dir); err == nil && !reset {
		return dir, nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	src := path.Join(demosDir, id)
	err = fs.WalkDir(c.fsys, src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(filepath.FromSlash(src), filepath.FromSlash(p))
		dst := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := fs.ReadFile(c.fsys, p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
	if err != nil {
		return "", err
	}
	return dir, nil
}
