package engine

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// Detection is what the engine can tell about a repository by reading it.
// It only reads a few well-known files and never leaves the directory.
type Detection struct {
	Dir               string         `json:"dir"`
	Language          string         `json:"language,omitempty"`
	CI                string         `json:"ci,omitempty"`
	Repository        string         `json:"repository,omitempty"` // owner/name from the git remote
	HasDockerfile     bool           `json:"has_dockerfile"`
	ExistingPipelines []string       `json:"existing_pipelines"`
	Config            map[string]any `json:"config,omitempty"` // existing gpstudio.yaml, if any
	ConfigError       string         `json:"config_error,omitempty"`
	Suggested         map[string]any `json:"suggested"` // starting config for the form
}

// ConfigFileName is the config file name in a repo root.
var ConfigFileName = brand.Command + ".yaml"

// legacyConfigFileName is the settings file written under the earlier name.
var legacyConfigFileName = brand.LegacyCommand + ".yaml"

// readFirst reads the first of names (relative to dir) that exists.
func readFirst(dir string, names ...string) ([]byte, error) {
	var err error
	for _, n := range names {
		var p string
		if p, err = SafeJoin(dir, n); err != nil {
			return nil, err
		}
		var b []byte
		if b, err = os.ReadFile(p); err == nil || !errors.Is(err, os.ErrNotExist) {
			return b, err
		}
	}
	return nil, err
}

// Detect inspects dir and suggests a starting config.
func Detect(dir string) (*Detection, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	d := &Detection{Dir: abs, ExistingPipelines: []string{}}
	exists := func(rel string) bool {
		p, err := SafeJoin(abs, rel)
		if err != nil {
			return false
		}
		_, err = os.Stat(p)
		return err == nil
	}
	switch {
	case exists("pom.xml"):
		d.Language = "java-maven"
	case exists("build.gradle") || exists("build.gradle.kts"):
		d.Language = "java-gradle"
	case exists("package.json") && exists("pnpm-lock.yaml"):
		d.Language = "node-pnpm"
	case exists("package.json") && exists("yarn.lock"):
		d.Language = "node-yarn"
	case exists("package.json"):
		d.Language = "node"
	case exists("uv.lock"):
		d.Language = "python-uv"
	case exists("poetry.lock"):
		d.Language = "python-poetry"
	case exists("requirements.txt"):
		d.Language = "python-pip"
	case exists("go.mod"):
		d.Language = "go"
	case hasRootFile(abs, "*.sln", "*.slnx", "*.csproj"):
		d.Language = "dotnet"
	}
	d.HasDockerfile = exists("Dockerfile")

	for _, pat := range []string{".github/workflows/*.yml", ".github/workflows/*.yaml", ".gitlab-ci.yml", "azure-pipelines.yml", ".azure-pipelines/*.yml", "Jenkinsfile", ".jenkins/*.Jenkinsfile"} {
		matches, _ := filepath.Glob(filepath.Join(abs, filepath.FromSlash(pat)))
		for _, m := range matches {
			rel, _ := filepath.Rel(abs, m)
			d.ExistingPipelines = append(d.ExistingPipelines, filepath.ToSlash(rel))
		}
	}
	sort.Strings(d.ExistingPipelines)
	origin := originURL(abs)
	d.Repository = gitHubRemote(origin)
	gitlabURL := ""
	switch {
	case exists(".github") || d.Repository != "":
		d.CI = "github-actions"
	default:
		if host, path := gitLabRemote(origin); path != "" {
			d.CI, d.Repository = "gitlab-ci", path
			if host != "gitlab.com" {
				gitlabURL = "https://" + host
			}
		} else if proj := azureRemote(origin); proj != "" {
			d.CI, d.Repository = "azure-devops", proj
		} else if exists(".gitlab-ci.yml") {
			d.CI = "gitlab-ci"
		} else if exists("azure-pipelines.yml") {
			d.CI = "azure-devops"
		} else if exists("Jenkinsfile") {
			d.CI = "jenkins"
		}
	}

	if b, err := readFirst(abs, ConfigFileName, legacyConfigFileName); err == nil {
		if cfg, err := ParseConfig(b); err == nil {
			d.Config = cfg
		} else {
			d.ConfigError = err.Error()
		}
	}

	if d.Config != nil {
		d.Suggested = deepCopy(d.Config).(map[string]any)
	} else {
		name := sanitizeName(filepath.Base(abs))
		ci := map[string]any{"system": "github-actions"}
		if d.CI != "" {
			ci["system"] = d.CI
		}
		if d.Repository != "" {
			ci["repository"] = d.Repository
		}
		if gitlabURL != "" {
			ci["gitlab_url"] = gitlabURL
		}
		lang := map[string]any{}
		if d.Language != "" {
			lang["id"] = d.Language
		}
		d.Suggested = map[string]any{
			"project":  map[string]any{"name": name},
			"ci":       ci,
			"language": lang,
			"cloud":    map[string]any{"provider": "aws"},
		}
		if d.HasDockerfile {
			d.Suggested["container"] = map[string]any{"generate_dockerfile": false}
		}
	}
	return d, nil
}

var remoteRE = regexp.MustCompile(`github\.com[:/]([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(\.git)?/?$`)

// gitLabRE matches a GitLab remote: a host with "gitlab" in its name, then
// the project path (groups and subgroups allowed).
var gitLabRE = regexp.MustCompile(`^(?:https://|ssh://git@|git@)([A-Za-z0-9.-]*gitlab[A-Za-z0-9.-]*)(?::[0-9]+)?[:/]([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+)/?$`)

// gitHubRemote returns owner/name of a GitHub remote URL.
func gitHubRemote(url string) string {
	if m := remoteRE.FindStringSubmatch(url); m != nil {
		return m[1] + "/" + m[2]
	}
	return ""
}

// gitLabRemote returns the host and project path of a GitLab remote URL.
func gitLabRemote(url string) (string, string) {
	if m := gitLabRE.FindStringSubmatch(url); m != nil {
		return m[1], strings.TrimSuffix(m[2], ".git")
	}
	return "", ""
}

// azureRE matches an Azure Repos remote: dev.azure.com (HTTPS or SSH) or
// the older <org>.visualstudio.com, with the organization and project.
var azureRE = []*regexp.Regexp{
	regexp.MustCompile(`^https://(?:[^@/]+@)?dev\.azure\.com/([^/]+)/([^/]+)/_git/[^/]+/?$`),
	regexp.MustCompile(`^(?:ssh://)?git@ssh\.dev\.azure\.com[:/]v3/([^/]+)/([^/]+)/[^/]+/?$`),
	regexp.MustCompile(`^https://(?:[^@/]+@)?([A-Za-z0-9-]+)\.visualstudio\.com/(?:DefaultCollection/)?([^/]+)/_git/[^/]+/?$`),
}

// azureRemote returns organization/project of an Azure Repos remote URL.
func azureRemote(u string) string {
	for _, re := range azureRE {
		if m := re.FindStringSubmatch(u); m != nil {
			org, err1 := url.PathUnescape(m[1])
			proj, err2 := url.PathUnescape(m[2])
			if err1 != nil || err2 != nil {
				return ""
			}
			return org + "/" + proj
		}
	}
	return ""
}

// originURL reads the origin URL from .git/config without running git.
func originURL(dir string) string {
	f, err := os.Open(filepath.Join(dir, ".git", "config"))
	if err != nil {
		return ""
	}
	defer f.Close()
	inOrigin := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			inOrigin = line == `[remote "origin"]`
			continue
		}
		if k, v, ok := strings.Cut(line, "="); inOrigin && ok && strings.TrimSpace(k) == "url" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func sanitizeName(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) < 2 {
		out = "my-app"
	}
	if len(out) > 63 {
		out = out[:63]
	}
	return out
}

// ConfigFile renders a config as the repo's gpstudio.yaml, sections in the
// order people read them, so the CLI can reproduce what the UI generated.
func ConfigFile(cfg map[string]any) (File, error) {
	order := []string{"project", "ci", "language", "container", "security", "cloud", "registry", "mirror", "deploy"}
	var ms yaml.MapSlice
	written := map[string]bool{}
	for _, k := range order {
		if v, ok := cfg[k]; ok {
			ms = append(ms, yaml.MapItem{Key: k, Value: sortedSection(v)})
			written[k] = true
		}
	}
	// Any other section follows, sorted, so none is ever dropped.
	var rest []string
	for k := range cfg {
		if !written[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		ms = append(ms, yaml.MapItem{Key: k, Value: sortedSection(cfg[k])})
	}
	b, err := yaml.MarshalWithOptions(ms, yaml.Indent(2))
	if err != nil {
		return File{}, err
	}
	head := "# " + brand.Name + " project settings. Edit in the UI (" + brand.Command + " ui) or here; generate with: " + brand.Command + " init --dir <this folder>\n"
	return File{Path: ConfigFileName, Content: normalize(head + string(b))}, nil
}

// sortedSection keeps the selector key first, then the rest alphabetically.
func sortedSection(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		pi, pj := isSelector(keys[i]), isSelector(keys[j])
		if pi != pj {
			return pi
		}
		return keys[i] < keys[j]
	})
	var ms yaml.MapSlice
	for _, k := range keys {
		ms = append(ms, yaml.MapItem{Key: k, Value: plainNumber(m[k])})
	}
	return ms
}

// plainNumber turns json.Number into int64/float64 so YAML writes 21, not "21".
func plainNumber(v any) any {
	if n, ok := v.(json.Number); ok {
		if i, err := n.Int64(); err == nil {
			return i
		}
		if f, err := n.Float64(); err == nil {
			return f
		}
	}
	return v
}

func isSelector(k string) bool {
	return k == "system" || k == "id" || k == "provider" || k == "type" || k == "name" || k == "target"
}

// hasRootFile reports whether dir holds a file matching any of the patterns.
func hasRootFile(dir string, patterns ...string) bool {
	for _, p := range patterns {
		if m, _ := filepath.Glob(filepath.Join(dir, p)); len(m) > 0 {
			return true
		}
	}
	return false
}
