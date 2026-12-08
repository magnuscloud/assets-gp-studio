package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// Repo is a repository with a pipeline GP Studio did not generate, listed
// beside the user's GP Studio projects (docs/design/ui-redesign.md, UI-2).
// Describing one only reads the few files Detect reads; nothing is written.
type Repo struct {
	ID            string         `json:"id"`   // the id the Assess API takes for it (server-assigned)
	Name          string         `json:"name"` // folder name
	Dir           string         `json:"dir"`
	Added         bool           `json:"added"`                 // named on the command line or added on the start page, not found in the workspace
	Kept          bool           `json:"kept,omitempty"`        // kept for later runs (ui --add or Add repository); removable
	Demo          bool           `json:"demo,omitempty"`        // a sample existing pipeline shipped with the tool (a working copy)
	Title         string         `json:"title,omitempty"`       // the sample's title
	About         string         `json:"about,omitempty"`       // what the sample shows
	Badges        *DemoBadges    `json:"badges,omitempty"`      // a sample's end-to-end runs after Modernize and Migrate
	Facets        *Facets        `json:"facets,omitempty"`      // a sample's CI system, app stack, cloud and targets, for the sample table
	LastAssess    *AssessSummary `json:"last_assess,omitempty"` // the last Assess run in the UI, if remembered
	Project       bool           `json:"project,omitempty"`     // holds GP Studio settings (only for named folders)
	CI            string         `json:"ci,omitempty"`
	Language      string         `json:"language,omitempty"`
	Repository    string         `json:"repository,omitempty"`
	Pipelines     []string       `json:"pipelines"`
	HasDockerfile bool           `json:"has_dockerfile"`
	Suggested     map[string]any `json:"suggested"` // settings for "start a golden-path pipeline from this"
}

// DescribeRepo detects what is in dir: CI system, language, pipeline files,
// and the settings a golden-path pipeline would start from.
func DescribeRepo(dir string) (Repo, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Repo{}, err
	}
	d, err := Detect(abs)
	if err != nil {
		return Repo{}, err
	}
	return Repo{Name: filepath.Base(abs), Dir: abs, Project: HoldsProject(abs), CI: d.CI, Language: d.Language, Repository: d.Repository,
		Pipelines: d.ExistingPipelines, HasDockerfile: d.HasDockerfile, Suggested: d.Suggested}, nil
}

// DiscoverRepos lists the repositories found in the folder the UI works in:
//   - perProject (the UI keeps many projects in root): each direct subfolder
//     that is a git repository or has a pipeline and is not a GP Studio
//     project (projects are listed by ListProjects);
//   - otherwise (the UI was started on one repository): root itself, when it
//     has a pipeline and is not yet a GP Studio project.
//
// Symbolic links are not followed, and hidden folders are skipped.
func DiscoverRepos(root string, perProject bool) ([]Repo, error) {
	if !perProject {
		r, err := DescribeRepo(root)
		if err != nil || r.Project || len(r.Pipelines) == 0 {
			return []Repo{}, err // no pipeline yet: Generate covers it
		}
		return []Repo{r}, nil
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []Repo{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Repo{}
	for _, e := range entries {
		if _, err := WorkspaceRepoDir(root, e.Name()); err != nil {
			continue
		}
		r, err := DescribeRepo(filepath.Join(root, e.Name()))
		if err != nil {
			return nil, err
		}
		if _, gitErr := os.Lstat(filepath.Join(r.Dir, ".git")); gitErr != nil && len(r.Pipelines) == 0 {
			continue // an ordinary folder
		}
		out = append(out, r)
	}
	return out, nil
}

// WorkspaceRepoDir returns root/name when name is a direct subfolder of root
// that DiscoverRepos may list: not hidden, not a link, not a GP Studio
// project. The Assess API uses it to resolve a "ws:<name>" id.
func WorkspaceRepoDir(root, name string) (string, error) {
	if name == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\:`) {
		return "", fmt.Errorf("not a workspace folder: %q", name)
	}
	dir := filepath.Join(root, name)
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		return "", fmt.Errorf("not a workspace folder: %q", name)
	}
	if HoldsProject(dir) {
		return "", fmt.Errorf("%s is a GP Studio project", name)
	}
	return dir, nil
}

// WorkspaceFile is where `ui --add` records repository folders: in the
// user's configuration folder, never in a repository.
func WorkspaceFile() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, brand.Command, "workspace.yaml"), nil
}

type workspace struct {
	Repositories []string `yaml:"repositories"`
}

// LoadWorkspace returns the folders recorded in file (none if it is missing).
func LoadWorkspace(file string) ([]string, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var w workspace
	if err := yaml.UnmarshalWithOptions(b, &w, yaml.DisallowUnknownField()); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return w.Repositories, nil
}

// UpdateWorkspace adds and removes folders (made absolute) in file and
// returns the new list. Adding a folder that does not exist is an error.
func UpdateWorkspace(file string, add, remove []string) ([]string, error) {
	list, err := LoadWorkspace(file)
	if err != nil {
		return nil, err
	}
	has := map[string]bool{}
	for _, d := range list {
		has[d] = true
	}
	for _, d := range remove {
		abs, err := filepath.Abs(d)
		if err != nil {
			return nil, err
		}
		if !has[abs] {
			return nil, fmt.Errorf("%s is not in the workspace (%s)", abs, file)
		}
		delete(has, abs)
	}
	for _, d := range add {
		abs, err := filepath.Abs(d)
		if err != nil {
			return nil, err
		}
		if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
			return nil, fmt.Errorf("%s is not a folder", abs)
		}
		has[abs] = true
	}
	list = list[:0]
	for d := range has {
		list = append(list, d)
	}
	sort.Strings(list)
	b, err := yaml.Marshal(workspace{Repositories: list})
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return nil, err
	}
	header := "# Repository folders listed by `" + brand.Command + " ui` (added with --add, removed with --forget).\n"
	return list, os.WriteFile(file, append([]byte(header), b...), 0o644)
}

// AssessSummary is what the UI remembers of an Assess run: no findings, no
// file contents, only the headline numbers and when.
type AssessSummary struct {
	Level      int       `json:"level"`
	LevelTitle string    `json:"level_title"`
	Score      int       `json:"score"`
	Coverage   int       `json:"coverage"`
	At         time.Time `json:"at"`
}
