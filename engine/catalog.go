package engine

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"

	"github.com/goccy/go-yaml"
)

// Sections that select a module. Order matters: it is the order the wizard
// and UI ask in, and the order modules are listed in headers.
var moduleSections = []string{"ci", "language", "cloud", "registry", "deploy"}

// selectorKey is the property inside each section that picks the module.
var selectorKey = map[string]string{"ci": "system", "language": "id", "cloud": "provider", "registry": "type", "deploy": "target"}

// NoModule is the id of a section's "nothing" choice (deploy: none). It is
// left out of file headers and of what the catalog lists as available.
const NoModule = "none"

// Catalog is the loaded template set.
type Catalog struct {
	fsys        fs.FS
	TemplateSet string                       `yaml:"template_set"`
	Modules     map[string]map[string]string `yaml:"modules"` // section -> id -> dir
	Files       []FileSpec                   `yaml:"files"`
	Features    []FeatureCard                `yaml:"features"`
	Tips        []Tip                        `yaml:"tips"`
	HowItWorks  []Tip                        `yaml:"how_it_works"` // start-page steps; the UI fills {sections} and {output}
	Roadmap     []RoadmapItem                `yaml:"roadmap"`      // start-page "Coming next"
	SampleList  []SampleInfo                 `yaml:"samples"`      // start-page starter samples (samples/<id>.yaml)
	Tools       Tools                        `yaml:"-"`

	demoOut *sync.Map // DemoOutput cache: module|sample|target -> []File
}

// FeatureCard is one start-page card describing what pipelines get.
type FeatureCard struct {
	Title string        `yaml:"title" json:"title"`
	Items []FeatureItem `yaml:"items" json:"items"`
}

// Tip is one "Using it well" tip on the start page: a bold lead and the rest.
type Tip struct {
	Title string `yaml:"title" json:"title"`
	Text  string `yaml:"text" json:"text"`
}

// FeatureItem is one line of a card. Tool names an image in tools.yaml;
// Version is filled in from its pin when the cards are listed.
type FeatureItem struct {
	Card    string `yaml:"card" json:"-"` // module features only: the card to add to
	Text    string `yaml:"text" json:"text"`
	Tool    string `yaml:"tool" json:"tool,omitempty"`
	Version string `yaml:"-" json:"version,omitempty"`
}

// FileSpec declares one generated file.
type FileSpec struct {
	Path     string `yaml:"path"`     // may contain {{dir}}, {{command}}, {{dockerfile}}, {{manifests}}; {{env}} renders it once per deploy environment (template sees .Env)
	Template string `yaml:"template"` // relative to the module dir (or template root for common files)
	Comment  string `yaml:"comment"`  // comment syntax for the header: "#" or "<!--"; empty = no header
	When     string `yaml:"when"`     // dotted config path that must be true
	Seed     bool   `yaml:"seed"`     // create once, never overwrite (user-owned)
}

// Module is one composable part (a CI system, a language, a cloud, a registry).
type Module struct {
	Dir     string `yaml:"-"`
	Section string `yaml:"-"`
	ID      string `yaml:"id"`
	Kind    string `yaml:"kind"`
	Version string `yaml:"version"`
	Title   string `yaml:"title"`
	// Short is the label the sample tables use (cloud and deploy: "AWS",
	// "ECS"); ShortByCloud overrides it per cloud ("EKS" on aws).
	Short         string            `yaml:"short"`
	ShortByCloud  map[string]string `yaml:"short_by_cloud"`
	Runtime       string            `yaml:"runtime"`
	Toolchain     *ToolchainSpec    `yaml:"toolchain"` // language: how CI systems set up and cache its toolchain
	Build         []string          `yaml:"build"`
	Manifests     []string          `yaml:"manifests"`
	BaseImages    map[string]string `yaml:"base_images"`    // language: Dockerfile stage -> tools.yaml key
	Login         string            `yaml:"login"`          // registry: "ecr" (cloud OIDC session) or "basic" (robot account)
	RequiresCloud string            `yaml:"requires_cloud"` // registry: only valid with this cloud
	// Deploy targets: the registry they can deploy from, and whether CD needs
	// signed images to verify.
	RequiresRegistry string `yaml:"requires_registry"` // comma-separated registry ids
	// Package is what a deploy target deploys: "" (a container image) or
	// "zip" (a zip package kept in S3, see docs/design/zip-packages.md).
	Package string `yaml:"package_kind"`
	// PackageCmds (language): commands that put the files of a zip package
	// in package/, by deploy target id ("all" for every target). Values may
	// use {{...}} config references (|shq quotes them for the shell).
	PackageCmds  map[string][]string `yaml:"package"`
	RequiresSign bool                `yaml:"requires_sign"`
	OIDC         *OIDCSpec           `yaml:"oidc"`
	OIDCAudience string              `yaml:"oidc_audience"`
	// CI systems: the Checkov framework that checks their pipeline files
	// (default github_actions); images the runner itself starts jobs in
	// (role -> tools.yaml images key, e.g. docker: docker-cli), routed
	// through any mirror; build_image: the build job runs in the language's
	// build image (its Dockerfile build stage) instead of setting up the
	// runtime; the deploy targets it supports (empty: all); and the words
	// its documents use.
	CheckovFramework string `yaml:"checkov_framework"`
	// CloudConnections: the CI system holds each cloud role in a named
	// connection (Azure DevOps service connections), so the pipeline names
	// the connection instead of reading the role ARN from a variable.
	CloudConnections bool `yaml:"cloud_connections"`
	// TempDir is the shell expression for a per-build temporary folder that
	// the docker daemon can mount (tool caches such as Trivy's). Default
	// "${RUNNER_TEMP:-/tmp}" (GitHub Actions: per job).
	TempDir       string            `yaml:"temp_dir"`
	RunnerImages  map[string]string `yaml:"runner_images"`
	BuildImage    bool              `yaml:"build_image"`
	DeployTargets []string          `yaml:"deploy_targets"`
	Terms         Terms             `yaml:"terms"`
	Features      []FeatureItem     `yaml:"features"` // start-page card items (Card names the card)
	Tips          []Tip             `yaml:"tips"`     // start-page usage tips
	Files         []FileSpec        `yaml:"files"`
	Schema        map[string]any
}

// ToolchainSpec describes a language's build toolchain for the CI
// adapters, so no CI template needs to know any language. Values may use
// {{...}} config references.
type ToolchainSpec struct {
	Label   string   `yaml:"label"`   // shown in "Set up <label> <version>"
	Version string   `yaml:"version"` // e.g. "{{language.java_version}}"
	Check   []string `yaml:"check"`   // print the versions in the build image (CI systems with build_image)
	// Notes are what the app repository needs for this build, listed in
	// NEXT_STEPS under "Your build".
	Notes []string `yaml:"notes"`
	// Dependabot is the package ecosystem of the app's dependencies.
	Dependabot string `yaml:"dependabot"`
	// Setup is the GitHub Actions action that installs the toolchain on the
	// hosted runner: a tools.yaml actions key and its inputs, in order.
	Setup *struct {
		Action string    `yaml:"action"`
		With   []NameVal `yaml:"with"`
	} `yaml:"setup"`
	// Cache is the dependency cache of CI systems that run the build in the
	// build image: a folder (Path, relative to the CI system's cache root),
	// the environment variables pointing the tools at it ({dir} is the
	// folder's full path), the files whose content keys it (GitLab: at most
	// two, no globs) and the Azure DevOps cache key (default: Key).
	Cache *struct {
		ID       string    `yaml:"id"`
		Path     string    `yaml:"path"`
		Env      []NameVal `yaml:"env"`
		Key      []string  `yaml:"key"`
		AzureKey string    `yaml:"azure_key"`
	} `yaml:"cache"`
}

// NameVal is an ordered name and value.
type NameVal struct {
	Name  string `yaml:"name"`
	Value string `yaml:"value"`
}

// OIDCSpec describes how a CI system's identity token looks.
type OIDCSpec struct {
	Issuer  string `yaml:"issuer"`
	Subject string `yaml:"subject"`
	// EnvironmentSubject is the subject of a job in a deploy environment;
	// {{environment}} is the environment's name.
	EnvironmentSubject string `yaml:"environment_subject"`
	// RepositoryKey is the ci option the subject names (e.g. repository).
	// When it is blank the subject shows a placeholder to fill in.
	RepositoryKey string `yaml:"repository_key"`
	// ImmutableIDsKey is the ci option with the owner's and repository's
	// numeric IDs (owner_id/repo_id). Set, subjects name the repository as
	// owner@owner_id/name@repo_id: GitHub's immutable subjects, the default
	// for repositories created since July 2026.
	ImmutableIDsKey string `yaml:"immutable_ids_key"`
	RepositoryHint  string `yaml:"repository_hint"`
	// Audience overrides the cloud module's audience (Azure DevOps tokens
	// carry their own).
	Audience string `yaml:"audience"`
	// RepositoryPlaceholder fills a blank repository (default <owner>/<name>).
	RepositoryPlaceholder string `yaml:"repository_placeholder"`
	// EnvironmentTrust describes a deploy role's trust after the repository,
	// e.g. "GitHub environment {{environment}} only".
	EnvironmentTrust string `yaml:"environment_trust"`
}

// Terms are the words a CI system's documents and views use for its
// features. Empty fields take the GitHub Actions wording (see terms()).
type Terms struct {
	Platform    string `yaml:"platform" json:"platform"`       // GitHub, GitLab
	Environment string `yaml:"environment" json:"environment"` // GitHub environment
	Approval    string `yaml:"approval" json:"approval"`       // required reviewers
	// CDRun says how CD runs and starts ({{branch}} is the default branch).
	CDRun string `yaml:"cd_run" json:"cdRun"`
	// Change is what a proposed change is called: pull request, merge request.
	Change string `yaml:"change" json:"change"`
	// JobToken, when set, says the CI system has no per-job token scopes
	// (the architecture view then shows only the cloud ID token).
	JobToken string `yaml:"job_token" json:"jobToken,omitempty"`
	// CDWarning is added to the pipeline's warnings when it deploys.
	CDWarning string `yaml:"cd_warning" json:"-"`
}

// Pin is a pinned container image or GitHub Action.
type Pin struct {
	Image   string `yaml:"image"`
	Repo    string `yaml:"repo"`
	Tag     string `yaml:"tag"`
	Digest  string `yaml:"digest"`
	SHA     string `yaml:"sha"`
	License string `yaml:"license"`
}

// Tools holds every pinned tool, base image and action.
type Tools struct {
	Images     map[string]Pin `yaml:"images"`
	BaseImages map[string]Pin `yaml:"base_images"`
	Actions    map[string]Pin `yaml:"actions"`
}

// LoadCatalog reads the catalog, tool pins and all module definitions.
func LoadCatalog(fsys fs.FS) (*Catalog, error) {
	c := &Catalog{fsys: fsys, demoOut: &sync.Map{}}
	if err := readYAML(fsys, "catalog.yaml", c); err != nil {
		return nil, err
	}
	if err := readYAML(fsys, "tools.yaml", &c.Tools); err != nil {
		return nil, err
	}
	if c.TemplateSet == "" {
		return nil, fmt.Errorf("catalog.yaml: template_set is required")
	}
	return c, nil
}

// ModuleIDs lists the module ids available for a section, sorted.
func (c *Catalog) ModuleIDs(section string) []string {
	var ids []string
	for id := range c.Modules[section] {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Module loads one module and its schema fragment.
func (c *Catalog) Module(section, id string) (*Module, error) {
	dir, ok := c.Modules[section][id]
	if !ok {
		return nil, fmt.Errorf("unknown %s %q (available: %v)", section, id, c.ModuleIDs(section))
	}
	m := &Module{Dir: dir, Section: section}
	if err := readYAML(c.fsys, path.Join(dir, "module.yaml"), m); err != nil {
		return nil, err
	}
	if m.ID != id {
		return nil, fmt.Errorf("%s/module.yaml: id %q does not match catalog id %q", dir, m.ID, id)
	}
	schema, err := readJSON(c.fsys, path.Join(dir, "schema.json"))
	if err != nil {
		return nil, err
	}
	m.Schema = schema
	if o := m.OIDC; o != nil {
		// {{command}} in a trust subject: names the CI system's connections
		// (Azure DevOps service connections), see CloudConnection.
		for _, f := range []*string{&o.Subject, &o.EnvironmentSubject, &o.EnvironmentTrust} {
			*f = strings.ReplaceAll(*f, "{{command}}", brand.Command)
		}
	}
	return m, nil
}

// FS returns the template files the catalog was loaded from, for readers of
// other catalogue files kept beside it (such as assess/controls.yaml).
func (c *Catalog) FS() fs.FS { return c.fsys }

func (c *Catalog) readFile(name string) ([]byte, error) {
	return fs.ReadFile(c.fsys, name)
}

func readYAML(fsys fs.FS, name string, v any) error {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// AvailableModule is one module a user can choose.
type AvailableModule struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// AvailableSection lists the modules of one catalog section.
type AvailableSection struct {
	Section string            `json:"section"`
	Title   string            `json:"title"`
	Modules []AvailableModule `json:"modules"`
}

// sectionOrder and sectionTitles give the order and plural labels used when
// listing what the catalog offers; sections not named here follow, sorted.
var sectionOrder = []string{"ci", "language", "cloud", "registry", "deploy"}

var sectionTitles = map[string]string{
	"ci": "CI systems", "language": "Languages", "cloud": "Clouds", "registry": "Registries", "deploy": "Deploy targets",
}

// Available lists every module in the catalog with its title, section by
// section, so front ends can say what is supported without hard-coding it.
func (c *Catalog) Available() ([]AvailableSection, error) {
	sections := c.sectionsOrdered()

	out := make([]AvailableSection, 0, len(sections))
	for _, s := range sections {
		as := AvailableSection{Section: s, Title: sectionTitles[s]}
		if as.Title == "" {
			as.Title = s
		}
		for _, id := range c.ModuleIDs(s) {
			if id == NoModule {
				continue // "no deployment" is not something the catalog offers
			}
			m, err := c.Module(s, id)
			if err != nil {
				return nil, err
			}
			title := m.Title
			if title == "" {
				title = id
			}
			as.Modules = append(as.Modules, AvailableModule{ID: id, Title: title})
		}
		out = append(out, as)
	}
	return out, nil
}

// FeatureCards lists the start-page cards: the catalog's own, with items that
// modules add appended to the card they name, and each tool's pinned version
// filled in. Unknown cards or tools are errors, so the page cannot drift
// from the template set.
func (c *Catalog) FeatureCards() ([]FeatureCard, error) {
	cards := make([]FeatureCard, len(c.Features))
	index := map[string]int{}
	for i, f := range c.Features {
		cards[i] = FeatureCard{Title: f.Title, Items: append([]FeatureItem(nil), f.Items...)}
		index[f.Title] = i
	}
	for _, s := range c.sectionsOrdered() {
		for _, id := range c.ModuleIDs(s) {
			m, err := c.Module(s, id)
			if err != nil {
				return nil, err
			}
			for _, it := range m.Features {
				i, ok := index[it.Card]
				if !ok {
					return nil, fmt.Errorf("%s/module.yaml: feature card %q is not in catalog.yaml", m.Dir, it.Card)
				}
				cards[i].Items = append(cards[i].Items, it)
			}
		}
	}
	for ci := range cards {
		for ii := range cards[ci].Items {
			it := &cards[ci].Items[ii]
			it.Card = ""
			if it.Text == "" {
				return nil, fmt.Errorf("feature card %q has an item without text", cards[ci].Title)
			}
			if it.Tool == "" {
				continue
			}
			pin, ok := c.Tools.Images[it.Tool]
			if !ok {
				return nil, fmt.Errorf("feature %q: tool %q is not in tools.yaml images", it.Text, it.Tool)
			}
			it.Version = pin.Tag
		}
	}
	return cards, nil
}

// sectionsOrdered lists the catalog's sections: the known ones in the usual
// order, then any others sorted.
func (c *Catalog) sectionsOrdered() []string {
	var sections []string
	seen := map[string]bool{}
	for _, s := range sectionOrder {
		if _, ok := c.Modules[s]; ok {
			sections = append(sections, s)
			seen[s] = true
		}
	}
	var rest []string
	for s := range c.Modules {
		if !seen[s] {
			rest = append(rest, s)
		}
	}
	sort.Strings(rest)
	return append(sections, rest...)
}

// CheckStrict re-reads catalog.yaml and every module.yaml rejecting unknown
// fields, so a typo or an unquoted comma in inline YAML (which turns the rest
// of a value into a stray key) fails instead of silently losing text.
func (c *Catalog) CheckStrict() error {
	var probe Catalog
	if err := readYAMLStrict(c.fsys, "catalog.yaml", &probe); err != nil {
		return err
	}
	for _, s := range c.sectionsOrdered() {
		for _, id := range c.ModuleIDs(s) {
			var m Module
			if err := readYAMLStrict(c.fsys, path.Join(c.Modules[s][id], "module.yaml"), &m); err != nil {
				return err
			}
		}
	}
	return nil
}

func readYAMLStrict(fsys fs.FS, name string, v any) error {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	if err := yaml.UnmarshalWithOptions(b, v, yaml.DisallowUnknownField()); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// UsageTips lists the start-page usage tips: the catalog's, then each module's in
// section order.
func (c *Catalog) UsageTips() ([]Tip, error) {
	tips := append([]Tip(nil), c.Tips...)
	for _, s := range c.sectionsOrdered() {
		for _, id := range c.ModuleIDs(s) {
			m, err := c.Module(s, id)
			if err != nil {
				return nil, err
			}
			tips = append(tips, m.Tips...)
		}
	}
	for _, t := range tips {
		if t.Title == "" || t.Text == "" {
			return nil, fmt.Errorf("tip %q needs a title and text", t.Title)
		}
	}
	return tips, nil
}

// stepPlaceholders are the only {placeholders} the UI fills in step text.
var stepPlaceholders = map[string]bool{"{sections}": true, "{output}": true}

var placeholderRE = regexp.MustCompile(`\{[a-z_]+\}`)

// Steps lists the start-page "How it works" steps. Placeholders other than
// {sections} and {output} are errors, since the UI would show them as is.
func (c *Catalog) Steps() ([]Tip, error) {
	for _, st := range c.HowItWorks {
		if st.Title == "" || st.Text == "" {
			return nil, fmt.Errorf("how_it_works step %q needs a title and text", st.Title)
		}
		for _, p := range placeholderRE.FindAllString(st.Title+" "+st.Text, -1) {
			if !stepPlaceholders[p] {
				return nil, fmt.Errorf("how_it_works step %q: unknown placeholder %s", st.Title, p)
			}
		}
	}
	return append([]Tip(nil), c.HowItWorks...), nil
}

// RoadmapItem is one "Coming next" entry. Section is the kind of thing it
// adds (ci, language, cloud, registry, deploy), so front ends can list
// "Coming next" by the same types as "Available". ID names the module that
// will deliver it, when there is one; the item is hidden once it ships.
type RoadmapItem struct {
	Text    string `yaml:"text" json:"text"`
	Section string `yaml:"section" json:"section"`
	ID      string `yaml:"id" json:"-"`
}

// ComingNext lists the roadmap items still to come: items whose module is
// already in the catalog are left out.
func (c *Catalog) ComingNext() ([]RoadmapItem, error) {
	var out []RoadmapItem
	for _, it := range c.Roadmap {
		if it.Text == "" {
			return nil, fmt.Errorf("roadmap item needs text")
		}
		if sectionTitles[it.Section] == "" {
			return nil, fmt.Errorf("roadmap item %q: section must be one of %s", it.Text, strings.Join(sectionOrder, ", "))
		}
		if _, shipped := c.Modules[it.Section][it.ID]; it.ID != "" && shipped {
			continue
		}
		out = append(out, it)
	}
	return out, nil
}
