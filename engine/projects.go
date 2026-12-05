package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// Saved project settings: each project keeps its settings in
// <folder>/secureflow.yaml, the same file `init` reads, so the UI and the
// CLI share them.

// SavedProject is a project folder that holds saved settings.
type SavedProject struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
}

// ListProjects returns the project folders under root that hold a settings
// file. Symlinked folders and names that are not valid project names are
// skipped.
func ListProjects(root string) ([]SavedProject, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []SavedProject{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []SavedProject{}
	for _, e := range entries {
		if !e.IsDir() || !projectDirRE.MatchString(e.Name()) {
			continue // e.IsDir is false for symlinks, so they are skipped too
		}
		dir := filepath.Join(root, e.Name())
		if fi, err := os.Lstat(filepath.Join(dir, ConfigFileName)); err == nil && fi.Mode().IsRegular() {
			out = append(out, SavedProject{Name: e.Name(), Dir: dir})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// LoadSettings reads <dir>/secureflow.yaml.
func LoadSettings(dir string) (map[string]any, error) {
	p, err := SafeJoin(dir, ConfigFileName)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	return ParseConfig(b)
}

// SaveSettings writes raw (possibly incomplete) settings to
// <dir>/secureflow.yaml. Only the project name must be valid, because it
// names the folder; everything else is checked when files are generated.
// It returns the problems that would still stop generation.
func (c *Catalog) SaveSettings(dir string, raw map[string]any) ([]Problem, error) {
	f, err := ConfigFile(raw)
	if err != nil {
		return nil, err
	}
	if _, err := WriteFiles(dir, []File{f}); err != nil {
		return nil, err
	}
	return c.Check(raw)
}

// Check returns the problems that would stop generation, or none.
func (c *Catalog) Check(raw map[string]any) ([]Problem, error) {
	_, err := c.Generate(raw)
	var ce *ConfigError
	switch {
	case err == nil:
		return []Problem{}, nil
	case errors.As(err, &ce):
		return ce.Problems, nil
	default:
		return nil, err
	}
}

// ProjectName returns project.name from raw settings, or an error that
// points at the field.
func ProjectName(raw map[string]any) (string, error) {
	name, _ := lookup(raw, "project.name").(string)
	if !projectDirRE.MatchString(name) {
		return "", &ConfigError{[]Problem{{"project.name", fmt.Sprintf("needed to save: lowercase letters, digits and hyphens, 2-63 characters (got %q)", name)}}}
	}
	return name, nil
}
