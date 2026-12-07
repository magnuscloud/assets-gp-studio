package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
	"text/template"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// File is one generated file.
type File struct {
	Path    string // slash-separated, relative to the repo root
	Content []byte
	Seed    bool // user-owned: created if missing, never overwritten
}

// Result is everything the engine produces for one config.
type Result struct {
	Config      map[string]any
	Selection   Selection
	Pipeline    *Pipeline
	Files       []File
	TemplateSet string
}

// Generate validates the config, plans the pipeline and renders all files.
// It never touches the filesystem; writing is a separate, guarded step.
func (c *Catalog) Generate(raw map[string]any) (*Result, error) {
	cfg, sel, err := c.Resolve(raw)
	if err != nil {
		return nil, err
	}
	p, err := c.Plan(cfg, sel)
	if err != nil {
		return nil, err
	}
	r := &Result{Config: cfg, Selection: sel, Pipeline: p, TemplateSet: c.TemplateSet}

	ctx := c.context(cfg, sel, p)
	type spec struct {
		FileSpec
		dir string
	}
	var specs []spec
	for _, m := range sel.all() {
		for _, f := range m.Files {
			specs = append(specs, spec{f, m.Dir})
		}
	}
	for _, f := range c.Files {
		specs = append(specs, spec{f, ""})
	}

	seen := map[string]bool{}
	for _, s := range specs {
		if s.When != "" && !when(s.When, cfg, p) {
			continue
		}
		// A {{env}} path is rendered once per deploy environment.
		envs := []*Environment{nil}
		if strings.Contains(s.Path, "{{env}}") {
			if p.CD == nil {
				return nil, fmt.Errorf("template %s: {{env}} needs a deploy target", s.Template)
			}
			envs = nil
			for i := range p.CD.Environments {
				envs = append(envs, &p.CD.Environments[i])
			}
		}
		for _, env := range envs {
			out := expandPath(s.Path, cfg)
			ectx := ctx
			if env != nil {
				out = strings.ReplaceAll(out, "{{env}}", env.Name)
				ec := *ctx
				ec.Env = env
				ectx = &ec
			}
			if err := checkRelPath(out); err != nil {
				return nil, fmt.Errorf("template %s: %w", s.Template, err)
			}
			if seen[out] {
				return nil, fmt.Errorf("two templates write %s", out)
			}
			seen[out] = true
			body, err := c.renderTemplate(path.Join(s.dir, s.Template), ectx)
			if err != nil {
				return nil, err
			}
			content := normalize(header(s.Comment, sel, c.TemplateSet) + body)
			r.Files = append(r.Files, File{Path: out, Content: content, Seed: s.Seed})
		}
	}

	lock, err := lockFile(r)
	if err != nil {
		return nil, err
	}
	r.Files = append(r.Files, lock)
	sort.Slice(r.Files, func(i, j int) bool { return r.Files[i].Path < r.Files[j].Path })
	return r, nil
}

// when evaluates a file's condition: a boolean config path such as
// security.sign, or a fact about the planned pipeline (pipeline.<name>).
func when(cond string, cfg map[string]any, p *Pipeline) bool {
	switch cond {
	case "pipeline.cloud_identity":
		return len(p.Identities) > 0
	case "pipeline.cd":
		return p.CD != nil
	case "pipeline.dockerfile":
		// Zip-package targets build no image.
		b, _ := lookup(cfg, "container.generate_dockerfile").(bool)
		return b && !p.Zip
	case "pipeline.image":
		return !p.Zip
	}
	b, _ := lookup(cfg, cond).(bool)
	return b
}

// WithSettings returns the generated files plus the settings file, so the
// output folder can be reopened and regenerated later.
func (r *Result) WithSettings() ([]File, error) {
	cf, err := ConfigFile(r.Config)
	if err != nil {
		return nil, err
	}
	return append([]File{cf}, r.Files...), nil
}

// LockPath is where the lock file is written.
var LockPath = brand.Dir + "/lock"

// legacyLockPath is the lock file written under the tool's earlier name.
var legacyLockPath = brand.LegacyDir + "/lock"

// lockFile records template versions and file hashes so `upgrade` and
// `validate` can tell what was generated and whether it was edited.
func lockFile(r *Result) (File, error) {
	cfgJSON, err := json.Marshal(r.Config) // map keys are sorted by encoding/json
	if err != nil {
		return File{}, err
	}
	files := map[string]string{}
	for _, f := range r.Files {
		if !f.Seed {
			files[f.Path] = sha(f.Content)
		}
	}
	lock := map[string]any{
		"generator":     brand.Name,
		"template_set":  r.TemplateSet,
		"modules":       moduleVersions(r.Selection),
		"config_sha256": sha(cfgJSON),
		"files":         files,
	}
	b, err := json.MarshalIndent(lock, "", "  ")
	if err != nil {
		return File{}, err
	}
	return File{Path: LockPath, Content: append(b, '\n')}, nil
}

func moduleVersions(sel Selection) map[string]string {
	out := map[string]string{}
	for _, m := range sel.all() {
		out[m.Section] = m.ID + "@" + m.Version
	}
	return out
}

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func header(style string, sel Selection, set string) string {
	var mods []string
	for _, m := range sel.all() {
		if m.ID != NoModule {
			mods = append(mods, m.ID+" "+m.Version)
		}
	}
	lines := []string{
		fmt.Sprintf("Generated by %s, template set %s (%s).", brand.Name, set, strings.Join(mods, ", ")),
		fmt.Sprintf("Change %s.yaml and re-run `%s init` instead of editing by hand;", brand.Command, brand.Command),
		fmt.Sprintf("`%s upgrade` shows what changes between template versions.", brand.Command),
	}
	switch style {
	case "#", "//":
		return style + " " + strings.Join(lines, "\n"+style+" ") + "\n"
	case "<!--":
		return "<!--\n" + strings.Join(lines, "\n") + "\n-->\n"
	}
	return ""
}

// normalize forces LF line endings and a single trailing newline on every OS.
func normalize(s string) []byte {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimRight(s, "\n") + "\n"
	return []byte(s)
}

func expandPath(p string, cfg map[string]any) string {
	df, _ := lookup(cfg, "container.dockerfile").(string)
	md, _ := lookup(cfg, "deploy.manifests_dir").(string)
	return strings.NewReplacer("{{dir}}", brand.Dir, "{{command}}", brand.Command, "{{dockerfile}}", df, "{{manifests}}", md).Replace(p)
}

type jobList struct {
	Root *tmplContext
	Jobs []Job
}

type brandInfo struct{ Name, Command, Dir, VarPrefix string }

type tmplContext struct {
	Brand       brandInfo
	TemplateSet string
	Config      map[string]any
	CI          map[string]any
	Lang        map[string]any
	Cloud       map[string]any
	Registry    map[string]any
	Security    map[string]any
	P           *Pipeline
	OIDC        struct{ Issuer, Subject, Audience string }
	// RepoBlank: the CI repository was left blank; the trust subject shows
	// a placeholder.
	RepoBlank  bool
	Repository string
	// RepoPlaceholder is what a blank CI repository shows, e.g. <owner>/<name>.
	RepoPlaceholder string
	// Env is the environment of a per-environment file ({{env}} in its path).
	Env *Environment
}

func (c *Catalog) context(cfg map[string]any, sel Selection, p *Pipeline) *tmplContext {
	sec := func(k string) map[string]any { m, _ := cfg[k].(map[string]any); return m }
	ctx := &tmplContext{
		Brand:       brandInfo{brand.Name, brand.Command, brand.Dir, brand.VarPrefix},
		TemplateSet: c.TemplateSet,
		Config:      cfg, CI: sec("ci"), Lang: sec("language"), Cloud: sec("cloud"), Registry: sec("registry"), Security: sec("security"),
		P: p,
	}
	ctx.Repository = p.Repository
	ctx.RepoPlaceholder = sel.CI.OIDC.placeholder()
	if sel.CI.OIDC != nil {
		ctx.OIDC.Issuer = expandOrPlaceholder(sel.CI.OIDC.Issuer, cfg)
		sub := deepCopy(cfg).(map[string]any)
		ci, _ := sub["ci"].(map[string]any)
		if ci == nil {
			ci = map[string]any{}
			sub["ci"] = ci
		}
		if p.CIRepositoryBlank {
			ci[sel.CI.OIDC.RepositoryKey] = sel.CI.OIDC.placeholder()
			ctx.RepoBlank = true
		}
		sel.CI.OIDC.subjectRepository(ci)
		ctx.OIDC.Subject = expandConfigRefs(sel.CI.OIDC.Subject, sub)
	}
	ctx.OIDC.Audience = sel.Cloud.OIDCAudience
	if sel.Cloud.ID == "gcp" {
		// The provider's own URL; a blank project number is a CI variable.
		num := "<PROJECT_NUMBER>"
		if sel.CI.ID == "gitlab-ci" {
			num = "${" + ev("GCP_PROJECT_NUMBER") + "}" // GitLab expands it in id_tokens
		}
		ctx.OIDC.Audience = "https://iam.googleapis.com/" + strings.ReplaceAll(gcpProviderPath(cfg), "$PROJECT_NUMBER", num)
	}
	if sel.CI.OIDC != nil && sel.CI.OIDC.Audience != "" {
		ctx.OIDC.Audience = sel.CI.OIDC.Audience
	}
	return ctx
}

// expandOrPlaceholder is expandConfigRefs; kept for the issuer, whose blank
// parts show as placeholders to fill in: {{ci.organization_id}} -> <ORGANIZATION_ID>.
func expandOrPlaceholder(s string, cfg map[string]any) string { return expandConfigRefs(s, cfg) }

// expandConfigRefs replaces {{a.b}} with config values (module.yaml strings).
// A blank value shows as a placeholder: {{ci.jenkins_url}} -> <JENKINS_URL>.
// {{a.b|jobpath}} writes a Jenkins job path: folder/name -> folder/job/name.
var plainYAML = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func expandConfigRefs(s string, cfg map[string]any) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "{{")
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		j := strings.Index(s[i:], "}}")
		if j < 0 {
			b.WriteString(s)
			return b.String()
		}
		key, filter, _ := strings.Cut(strings.TrimSpace(s[i+2:i+j]), "|")
		key = strings.TrimSpace(key)
		v := ""
		if x := lookup(cfg, key); x != nil {
			v = fmt.Sprint(x)
		}
		if v == "" {
			v = "<" + strings.ToUpper(key[strings.LastIndex(key, ".")+1:]) + ">"
		}
		if strings.TrimSpace(filter) == "shq" {
			v = shellQuote(v)
		}
		if strings.TrimSpace(filter) == "jobpath" {
			v = strings.ReplaceAll(strings.Trim(v, "/"), "/", "/job/")
		}
		b.WriteString(s[:i] + v)
		s = s[i+j+2:]
	}
}

// Templates use [[ ]] delimiters so CI syntax such as ${{ }} stays readable.
func (c *Catalog) renderTemplate(name string, ctx *tmplContext) (string, error) {
	src, err := c.readFile(name)
	if err != nil {
		return "", err
	}
	t, err := template.New(path.Base(name)).Delims("[[", "]]").Option("missingkey=error").Funcs(c.funcs(ctx.P)).Parse(string(src))
	if err != nil {
		return "", fmt.Errorf("parse %s: %w", name, err)
	}
	// Partials: *.partial.tmpl files beside the template hold shared [[ define ]]s
	// (for example the job layout both GitHub workflows use).
	partials, err := fs.Glob(c.fsys, path.Join(path.Dir(name), "*.partial.tmpl"))
	if err != nil {
		return "", err
	}
	for _, pn := range partials {
		b, err := c.readFile(pn)
		if err != nil {
			return "", err
		}
		if _, err := t.New(path.Base(pn)).Parse(string(b)); err != nil {
			return "", fmt.Errorf("parse %s: %w", pn, err)
		}
	}
	// include renders a [[ define ]] to a string, so a template can indent it.
	t.Funcs(template.FuncMap{"include": func(name string, data any) (string, error) {
		var b bytes.Buffer
		err := t.ExecuteTemplate(&b, name, data)
		return b.String(), err
	}})
	var buf bytes.Buffer
	if err := t.Execute(&buf, ctx); err != nil {
		return "", fmt.Errorf("render %s: %w", name, err)
	}
	return buf.String(), nil
}

func (c *Catalog) funcs(p *Pipeline) template.FuncMap {
	return template.FuncMap{
		// action renders a pinned GitHub Action reference.
		"action": func(key string) (string, error) {
			a, ok := c.Tools.Actions[key]
			if !ok {
				return "", fmt.Errorf("tools.yaml: unknown action %s", key)
			}
			if a.SHA != "" {
				return a.Repo + "@" + a.SHA + " # " + a.Tag, nil
			}
			return a.Repo + "@" + a.Tag + " # TODO: pin to commit SHA (tools.yaml)", nil
		},
		"imageTag": func(key string) string { return c.Tools.Images[key].Tag },
		// baseImage renders the Dockerfile base image for a stage, as declared
		// in the language's module.yaml and routed through any mirror.
		"baseImage": func(stage string) (string, error) {
			r, ok := p.baseImages[stage]
			if !ok {
				return "", fmt.Errorf("no base image for stage %q (base_images in the language module.yaml)", stage)
			}
			return r, nil
		},
		"indent": func(n int, s string) string {
			pad := strings.Repeat(" ", n)
			lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
			for i, l := range lines {
				if l != "" {
					lines[i] = pad + l
				}
			}
			return strings.Join(lines, "\n")
		},
		"include": func(string, any) (string, error) { return "", fmt.Errorf("include: set when rendering") },
		// andList quotes each name and joins them as "a", "b" and "c".
		"andList": func(names []string) string {
			q := make([]string, len(names))
			for i, n := range names {
				q[i] = `"` + n + `"`
			}
			if len(q) < 2 {
				return strings.Join(q, "")
			}
			return strings.Join(q[:len(q)-1], ", ") + " and " + q[len(q)-1]
		},
		"join": strings.Join,
		// yamlScalar writes a plain YAML scalar when it cannot be read as
		// anything but a string, and a quoted one otherwise.
		"yamlScalar": func(v string) string {
			if plainYAML.MatchString(v) {
				switch v {
				case "true", "false", "yes", "no", "on", "off", "null", "y", "n":
				default:
					return v
				}
			}
			b, _ := json.Marshal(v)
			return string(b)
		},
		// jsonArgs writes space-separated arguments as a JSON array (exec
		// form of CMD and ENTRYPOINT); the schema limits their characters.
		"jsonArgs": func(v any) string { b, _ := json.Marshal(strings.Fields(fmt.Sprint(v))); return string(b) },
		// groovyGString: a double-quoted Groovy string (module values such as
		// "${env.WORKSPACE_TMP}/.npm" are interpolated by Jenkins).
		"groovyGString": func(v string) string {
			return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
		},
		"trim":     strings.TrimSpace,
		"pathDir":  path.Dir,
		"pathBase": path.Base,
		"fail":     func(msg string) (string, error) { return "", fmt.Errorf("%s", msg) },
		"upper":    strings.ToUpper,
		// quote renders a YAML double-quoted string.
		"quote": func(v any) string { b, _ := json.Marshal(fmt.Sprint(v)); return string(b) },
		"perm":  func(s string) string { k, v, _ := strings.Cut(s, ":"); return k + ": " + v },
		// jobs pairs the template root with a job list, for the shared
		// "jobs" partial.
		"jobs": func(root *tmplContext, js []Job) jobList { return jobList{root, js} },
		// output splits "job.name" (EnvVar.Output).
		"outputRef": func(s string) []string { j, n, _ := strings.Cut(s, "."); return []string{j, n} },
		"shq":       shellQuote,
		// toolRef is the pinned reference of a tool, through the mirror if any.
		"toolRef": func(k string) (string, error) {
			pin, ok := c.Tools.Images[k]
			if !ok {
				return "", fmt.Errorf("tools.yaml: unknown image %s", k)
			}
			return mirrorRef(p.Mirrors, pin.ref()), nil
		},
		// tools lists every pinned tool of the standard, with the reference
		// the pipeline pulls (after mirroring).
		"tools": func() []toolRow {
			// Only the tools this pipeline runs, CI and CD.
			var rows []toolRow
			for _, k := range p.ToolKeys() {
				v := c.Tools.Images[k]
				rows = append(rows, toolRow{k, v.Tag, mirrorRef(p.Mirrors, v.ref()), v.License})
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i].Key < rows[j].Key })
			return rows
		},
		"mermaidID":       func(s string) string { return strings.ReplaceAll(s, "-", "_") },
		"trimSuffix":      func(suffix, s string) string { return strings.TrimSuffix(s, suffix) },
		"trimScheme":      func(s string) string { return strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://") },
		"varName":         func(v Variable) string { return v.Name },
		"capFirst":        capFirst,
		"cloudConnection": func(env string) string { return cloudConnectionFor(p.CloudID, env) },
		"splitPath": func(name string) map[string]string {
			// projects/P/locations/L/keyRings/R/cryptoKeys/K/cryptoKeyVersions/V
			out := map[string]string{}
			keys := map[string]string{"projects": "project", "locations": "location", "keyRings": "keyring", "cryptoKeys": "key", "cryptoKeyVersions": "version"}
			parts := strings.Split(name, "/")
			for i := 0; i+1 < len(parts); i += 2 {
				if k, ok := keys[parts[i]]; ok {
					out[k] = parts[i+1]
				}
			}
			return out
		},
		"cloudFlags":   func() string { return cloudEnvFlags(p.CloudID) },
		"gcpProvider":  func() string { return p.GCPProvider },
		"splitRepo":    func(r string) []string { return strings.SplitN(r, "/", 2) },
		"gcpTokenPath": func() string { return gcpDir + "/token" },
		// GitLab CI: jobs laid out for the pipeline file (see gitlab.go).
		"glJobs":   func(js []Job) ([]glJob, error) { return gitlabJobs(p, js) },
		"glOutVar": glOutVar,
		"azStages": func() ([]azStage, error) { return azureStages(p) },
		"azInput":  azInput,
		// cdInput is the key of CD's run-by-hand input (image, package).
		"cdInput": func() string {
			if p != nil && p.CD != nil && p.CD.Input != "" {
				return p.CD.Input
			}
			return "image"
		},
		// Jenkins: stages laid out for the Jenkinsfile (see jenkins.go).
		"jkStages": func() ([]jkStage, error) { return jenkinsStages(p) },
		"jkStep":   func(root *tmplContext, st jkStage, s jkStep) jkCtx { return jkCtx{root, st, s} },
		"jkEnvVar": jkEnvVar,
		// dict builds a map from key, value pairs, to pass to a [[ define ]].
		"dict": func(kv ...any) (map[string]any, error) {
			if len(kv)%2 != 0 {
				return nil, fmt.Errorf("dict: odd number of arguments")
			}
			m := map[string]any{}
			for i := 0; i < len(kv); i += 2 {
				m[fmt.Sprint(kv[i])] = kv[i+1]
			}
			return m, nil
		},
		"jkCredential": jkCredential,
		"jkInput":      jkInput,
		"groovy":       groovyQuote,
		"groovyShell":  groovyShell,
		// azStep pairs the template root with a stage and a step, for the
		// Azure step partial.
		"azStep":     func(root *tmplContext, st azStage, s azStep) azStepCtx { return azStepCtx{root, st, s} },
		"glInputVar": glInputVar,
		"runnerImage": func(role string) (string, error) {
			r, ok := p.RunnerImages[role]
			if !ok {
				return "", fmt.Errorf("no runner image %q (runner_images in the CI module.yaml)", role)
			}
			return r, nil
		},
	}
}

type toolRow struct{ Key, Tag, Ref, License string }
