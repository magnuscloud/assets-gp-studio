package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/magnuscloud/secureflow/internal/brand"
)

// Saved project settings: each project keeps its settings in
// <folder>/secureflow.yaml, the same file `init` reads, so the UI and the
// CLI share them.

// SavedProject is a project folder that holds saved settings.
type SavedProject struct {
	Name    string    `json:"name"`
	Dir     string    `json:"dir"`
	Summary string    `json:"summary,omitempty"` // e.g. "GitHub Actions · Node.js · AWS · Harbor"
	Updated time.Time `json:"updated"`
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
			out = append(out, SavedProject{Name: e.Name(), Dir: dir, Updated: fi.ModTime()})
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

// Summary names the modules raw selects, for lists of saved projects.
// Unknown or missing selections are left out.
func (c *Catalog) Summary(raw map[string]any) string {
	var parts []string
	for _, sec := range moduleSections {
		id, _ := lookup(raw, sec+"."+selectorKey[sec]).(string)
		if m, err := c.Module(sec, id); err == nil && id != "" {
			parts = append(parts, m.Title)
		}
	}
	return strings.Join(parts, " · ")
}

// Starting settings: values a team reuses for every new project (region,
// registry, mirror, security gates), kept in <root>/secureflow-defaults.yaml.
// The UI removes project-specific values before saving them.

// DefaultsFileName is the starting-settings file in the output folder.
var DefaultsFileName = strings.TrimSuffix(ConfigFileName, ".yaml") + "-defaults.yaml"

// LoadDefaults reads the starting settings, or returns nil if there are none.
func LoadDefaults(root string) (map[string]any, error) {
	p, err := SafeJoin(root, DefaultsFileName)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ParseConfig(b)
}

// SaveDefaults writes the starting settings. They are not validated: like
// saved projects they may be incomplete, and are checked when a project
// made from them is generated.
func SaveDefaults(root string, raw map[string]any) error {
	f, err := ConfigFile(raw)
	if err != nil {
		return err
	}
	f.Path = DefaultsFileName
	_, body, _ := strings.Cut(string(f.Content), "\n")
	f.Content = []byte("# " + brand.Name + " starting settings: new projects in the UI begin with these values.\n" + body)
	_, err = WriteFiles(root, []File{f})
	return err
}

// ClearDefaults removes the starting settings, if any.
func ClearDefaults(root string) error {
	p, err := SafeJoin(root, DefaultsFileName)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
