package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// Migrate moves a repository's pipeline to another CI system. It reads the
// existing pipeline with the Assess readers, proposes settings from what
// it observed (SuggestSettings) with the new CI system, and generates the
// golden path there: not a line-by-line copy. Each old job is mapped to the
// new jobs that do the same work; what cannot be mapped (custom scripts,
// plugins, templates outside the repository) and the variables to recreate
// are listed in MIGRATION.md. The old pipeline files are kept: removing
// them is the team's own change, once the new pipeline runs green.
//
// A GP Studio project keeps its own settings; only the CI system changes,
// and the old system's generated files are removed as usual.

// MigrateSchema versions the plan's JSON.
const MigrateSchema = "gpstudio.migrate/v1"

// MigrationDoc is where the migration notes are written.
var MigrationDoc = brand.Dir + "/MIGRATION.md"

// MigratePlan is what Migrate proposes.
type MigratePlan struct {
	Schema string   `json:"schema"`
	Repo   string   `json:"repo"`
	From   []string `json:"from"` // CI systems found (ci.system values)
	To     string   `json:"to"`
	// GPStudio: the repository is already a GP Studio project.
	GPStudio bool `json:"gpstudio_project"`
	// Coverage of the old pipeline by Assess: how much of it could be read,
	// and so how much of the migration is automatic.
	Coverage    int            `json:"coverage"`
	ScoreBefore int            `json:"score_before"`
	ScoreAfter  int            `json:"score_after"`
	LevelAfter  int            `json:"level_after"`
	Settings    map[string]any `json:"settings"`
	Jobs        []MigJob       `json:"jobs"`
	Variables   []MigVar       `json:"variables"`
	Added       []MigControl   `json:"added"`
	Manual      []MigItem      `json:"manual"`
	Keep        []string       `json:"keep"`
	Files       []MigFile      `json:"files"`
	Notes       []string       `json:"notes,omitempty"`
	ID          string         `json:"id"` // hash of the files: apply only what was previewed

	files []File
	doc   []byte
}

// MigJob is one job of the old pipeline and what it becomes.
type MigJob struct {
	Job    string   `json:"job"`
	File   string   `json:"file"`
	Line   int      `json:"line"`
	Does   []string `json:"does"` // what it does: build, secrets, sast, push, deploy:prod...
	Status string   `json:"status"`
	To     []string `json:"to"` // jobs in the new pipeline that do it
	Note   string   `json:"note,omitempty"`
}

// Job statuses.
const (
	MigMapped  = "mapped"  // everything it does is in the new pipeline
	MigPartial = "partial" // some of it; the rest is listed as manual
	MigManual  = "manual"  // nothing GP Studio models: carry it over by hand
	MigDropped = "dropped" // only setup the new pipeline does its own way
)

// MigVar is a variable or secret the old pipeline uses, or the new one needs.
type MigVar struct {
	Name   string `json:"name"`
	Where  string `json:"where,omitempty"` // file:line, for old ones
	Status string `json:"status"`          // recreate, replaced, new
	Why    string `json:"why"`
}

// MigControl is a golden-path control the old pipeline lacked.
type MigControl struct {
	Control string `json:"control"`
	Title   string `json:"title"`
	Before  string `json:"before"`
}

// MigItem is work Migrate leaves to the team.
type MigItem struct {
	What string `json:"what"`
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	Why  string `json:"why"`
}

// MigFile is a file apply would write or remove.
type MigFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Diff   string `json:"diff,omitempty"`
}

// CISystems are the ci.system values Migrate can target.
var CISystems = []string{"github-actions", "gitlab-ci", "azure-devops", "jenkins"}

// Migrate plans the move of dir's pipeline to the CI system to. r is the
// Assess report of dir; ac and ts assess the new pipeline before anything
// is written.
func (c *Catalog) Migrate(dir string, r *assess.Report, ac *assess.Catalogue, ts *assess.ToolSet, to string) (*MigratePlan, error) {
	if to == "azure-pipelines" {
		to = "azure-devops"
	}
	known := false
	for _, s := range CISystems {
		known = known || s == to
	}
	if !known {
		return nil, fmt.Errorf("unknown CI system %q: one of %s", to, strings.Join(CISystems, ", "))
	}
	if r == nil || r.Observed == nil {
		return nil, fmt.Errorf("no pipeline found to migrate: use `%s init` to generate one", brand.Command)
	}
	o := r.Observed
	d, err := Detect(dir)
	if err != nil {
		return nil, err
	}
	pl := &MigratePlan{Schema: MigrateSchema, Repo: filepath.Base(dir), To: to, GPStudio: d.Config != nil,
		Coverage: r.Coverage, ScoreBefore: r.Score, Jobs: []MigJob{}, Variables: []MigVar{}, Added: []MigControl{},
		Manual: []MigItem{}, Keep: []string{}, Files: []MigFile{}}
	for _, p := range o.Platforms {
		if sys := platformSystem[p]; sys != "" {
			pl.From = append(pl.From, sys)
		}
	}
	if pl.GPStudio {
		if sys, _ := sub(d.Config, "ci")["system"].(string); sys != "" {
			pl.From = []string{sys}
		}
	}
	if len(pl.From) == 0 {
		return nil, fmt.Errorf("no pipeline found to migrate: use `%s init` to generate one", brand.Command)
	}
	if len(pl.From) == 1 && pl.From[0] == to {
		return nil, fmt.Errorf("the pipeline already runs on %s: use `%s modernize` to fix it in place, or generate the golden path with the suggested settings", to, brand.Command)
	}

	cfg, err := SuggestSettings(dir, r)
	if err != nil {
		return nil, err
	}
	ci := sub(cfg, "ci")
	keep := c.ciKeys(to)
	for k := range ci {
		if k != "system" && k != "default_branch" && !keep[k] {
			delete(ci, k) // the old CI system's own settings
		}
	}
	ci["system"] = to
	if !pl.GPStudio {
		m := &modernizer{dir: dir, o: o, files: map[string]*editFile{}}
		if b := m.detectBranch(); b != "" {
			sub(cfg, "ci")["default_branch"] = b
		}
	}
	res, err := c.Generate(cfg)
	if err != nil {
		return nil, fmt.Errorf("the suggested settings do not generate yet (%v): open them in the Generate form and fill in what is missing", err)
	}
	pl.Settings = res.Config
	files, err := res.WithSettings()
	if err != nil {
		return nil, err
	}

	// Assess the new pipeline in a scratch folder, with the repository's
	// Dockerfiles and build files beside it.
	after, err := assessGenerated(dir, files, o, ac, ts)
	if err != nil {
		return nil, err
	}
	pl.ScoreAfter, pl.LevelAfter = after.Score, after.Level
	pl.mapJobs(o, after.Observed, res)
	pl.variables(o, res, to)
	pl.added(r, after)
	if !pl.GPStudio {
		pl.Keep = append(pl.Keep, pipelineFiles(o)...)
	}
	listed := map[assess.Pos]bool{}
	for _, m := range pl.Manual {
		listed[assess.Pos{File: m.File, Line: m.Line}] = true
	}
	for _, x := range append(append([]assess.Ref(nil), o.Opaque...), o.Unresolved...) {
		if listed[assess.Pos{File: x.Pos.File, Line: x.Pos.Line}] {
			continue
		}
		pl.Manual = append(pl.Manual, MigItem{What: x.Ref, File: x.Pos.File, Line: x.Pos.Line,
			Why: "outside what GP Studio can read (" + x.Why + "): check what it does and whether the new pipeline needs it"})
	}
	if why := DockerfileProblem(dir, o); why != "" && !pl.GPStudio {
		pl.Manual = append(pl.Manual, MigItem{What: "your Dockerfile", File: "Dockerfile", Line: 1,
			Why: "kept as it is, it fails the new pipeline: " + why + ". The new pipeline comes with a hardened Dockerfile (multi-stage, non-root, pinned base images) in its place: overwrite yours with it (--overwrite-edited, or \"Also overwrite\" in the review), then carry over anything your image still needs"})
	}
	for _, iac := range o.Repo.IaC {
		if iac == "kubernetes" && res.Pipeline.CD != nil {
			for _, f := range files {
				if strings.HasPrefix(f.Path, "deploy/k8s/") {
					pl.Notes = append(pl.Notes, "The new pipeline deploys the Kustomize starters in deploy/k8s/; move your own Kubernetes manifests into them (they are created only where missing).")
					break
				}
			}
			break
		}
	}
	if pl.Coverage < 100 {
		pl.Notes = append(pl.Notes, fmt.Sprintf("Assess could read %d%% of the old pipeline; the rest is listed under manual work.", pl.Coverage))
	}

	pl.doc = []byte(pl.markdown())
	pl.files = files
	changes, err := Compare(dir, files)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	for _, ch := range changes {
		pl.Files = append(pl.Files, MigFile{Path: ch.Path, Status: ch.Status, Diff: ch.Diff})
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00", ch.Path, ch.Status, ch.Diff)
	}
	docStatus := Create
	if old, err := readUnder(dir, MigrationDoc); err == nil {
		docStatus = Update
		if string(old) == string(pl.doc) {
			docStatus = Unchanged
		}
		fmt.Fprintf(h, "%x", sha256.Sum256(old))
	}
	pl.Files = append(pl.Files, MigFile{Path: MigrationDoc, Status: docStatus})
	pl.ID = hex.EncodeToString(h.Sum(nil))[:16]
	return pl, nil
}

// ciKeys are the settings a CI module adds to the ci section.
func (c *Catalog) ciKeys(sys string) map[string]bool {
	out := map[string]bool{}
	dir, ok := c.Modules["ci"][sys]
	if !ok {
		return out
	}
	b, err := fs.ReadFile(c.fsys, path.Join(dir, "schema.json"))
	if err != nil {
		return out
	}
	var sch struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(b, &sch) == nil {
		for k := range sch.Properties {
			out[k] = true
		}
	}
	return out
}

func readUnder(dir, rel string) ([]byte, error) {
	p, err := SafeJoin(dir, rel)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

// ApplyMigration writes the new pipeline and MIGRATION.md. Files changed
// by hand are kept unless overwriteEdited; the old pipeline files are not
// touched (they are not GP Studio's).
func ApplyMigration(dir string, pl *MigratePlan, overwriteEdited bool) (Applied, error) {
	a, err := Apply(dir, pl.files, overwriteEdited)
	if err != nil {
		return a, err
	}
	w, err := WriteFiles(dir, []File{{Path: MigrationDoc, Content: pl.doc}})
	a.Written = append(a.Written, w...)
	return a, err
}

// detectBranch is the default branch when the clone or the pipelines say
// it, without guessing.
func (m *modernizer) detectBranch() string {
	b := m.defaultBranch()
	for _, n := range m.notes {
		if strings.Contains(n, "taken to be main") {
			return ""
		}
	}
	return b
}

// assessGenerated assesses files in a scratch folder.
func assessGenerated(dir string, files []File, o *assess.Observed, ac *assess.Catalogue, ts *assess.ToolSet) (*assess.Report, error) {
	tmp, err := os.MkdirTemp("", brand.Command+"-migrate-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	var all []File
	seen := map[string]bool{}
	for _, f := range files {
		all = append(all, f)
		seen[f.Path] = true
	}
	// Dockerfiles and root build files decide the container and language
	// controls; nothing else of the repository is copied.
	var extra []string
	for _, df := range o.Repo.Dockerfiles {
		extra = append(extra, df.Path)
	}
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			if e.Type().IsRegular() && buildFileRE.MatchString(e.Name()) {
				extra = append(extra, e.Name())
			}
		}
	}
	for _, p := range extra {
		if seen[p] {
			continue
		}
		b, err := readUnder(dir, p)
		if err != nil || len(b) > 1<<20 {
			continue
		}
		seen[p] = true
		all = append(all, File{Path: p, Content: b})
	}
	if _, err := WriteFiles(tmp, all); err != nil {
		return nil, err
	}
	return assess.Assess(tmp, ac, ts, assess.Options{})
}

var buildFileRE = regexp.MustCompile(`^(pom\.xml|build\.gradle(\.kts)?|settings\.gradle(\.kts)?|package\.json|package-lock\.json|pnpm-lock\.yaml|yarn\.lock|go\.mod|go\.sum|requirements\.txt|pyproject\.toml|uv\.lock|poetry\.lock|.*\.csproj|.*\.sln|global\.json)$`)

// pipelineFiles are the old pipeline's own files (not scripts it calls).
func pipelineFiles(o *assess.Observed) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range o.Pipelines {
		files := []string{p.Pos.File}
		for _, j := range p.Jobs {
			files = append(files, j.Pos.File)
			for _, s := range j.Steps {
				if s.FromAction == "" {
					files = append(files, s.Pos.File)
				}
			}
		}
		for _, f := range files {
			if f != "" && !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	sort.Strings(out)
	return out
}

// ---- job mapping

var (
	buildCmdRE  = regexp.MustCompile(`(^|[\s;&|(])(\./)?(mvn|mvnw|gradle|gradlew|npm|npx|pnpm|yarn|go\s+(build|test|vet)|dotnet\s+(build|test|publish|restore)|pytest|pip\s+install|uv\s+(sync|run)|poetry\s+(install|run)|tox|make)\b`)
	plumbRE     = regexp.MustCompile(`(?i)^(checkout|actions/checkout|github/codeql-action/(init|autobuild)|actions/setup-|actions/cache|actions/upload-artifact|actions/download-artifact|aws-actions/configure-aws-credentials|aws-actions/amazon-ecr-login|docker/setup-|docker/login-action|azure/login|task:(NodeTool|JavaToolInstaller|UseDotNet|UsePythonVersion|GoTool|Cache|PublishBuildArtifacts|PublishPipelineArtifact|DownloadPipelineArtifact|Docker@\d+:login))`)
	wrapperRE   = regexp.MustCompile(`^(withCredentials|withAWS|withKubeConfig|withKubeCredentials|withDockerRegistry|sshagent)\b`)
	plumbLineRE = regexp.MustCompile(`(?i)^(aws\s+configure|docker\s+login|az\s+login|aws\s+ecr\s+get-login|echo|printf|export|mkdir|cd|ls|set\s|cat\s)`)
	mapRoles    = []string{"secrets", "sast", "sca", "iac", "image-build", "package-build", "image-scan", "sbom", "sign", "attest", "push", "promote", "deploy", "smoke"}
)

func stepRoles(s *assess.Step) []string {
	var out []string
	for _, r := range mapRoles {
		if s.HasRole(r) {
			out = append(out, r)
		}
	}
	return out
}

// stepKind: "roles" (a recognised tool), "build", "plumbing" (checkout,
// setup, logins, which the new pipeline does its own way) or "custom".
func stepKind(s *assess.Step) string {
	switch {
	case len(stepRoles(s)) > 0:
		return "roles"
	case s.Uses != "" && plumbRE.MatchString(s.Uses):
		return "plumbing"
	case s.Uses == "" && wrapperRE.MatchString(s.Run):
		return "plumbing"
	case buildCmdRE.MatchString(s.Run):
		return "build"
	case s.Uses == "" && s.Run != "" && onlyPlumbing(s.Run):
		return "plumbing"
	case s.Uses == "" && s.Run == "":
		return "plumbing"
	}
	return "custom"
}

func onlyPlumbing(run string) bool {
	for _, l := range strings.Split(run, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if !plumbLineRE.MatchString(l) {
			return false
		}
	}
	return true
}

func (pl *MigratePlan) mapJobs(o, after *assess.Observed, res *Result) {
	// What each new job does.
	type target struct {
		id    string
		env   string
		roles map[string]bool
		build bool
	}
	var targets []target
	if after != nil {
		for _, p := range after.Pipelines {
			for _, j := range p.Jobs {
				t := target{id: j.ID, env: j.Environment, roles: map[string]bool{}}
				for _, s := range j.AllSteps() {
					for _, r := range stepRoles(s) {
						t.roles[r] = true
					}
					if buildCmdRE.MatchString(s.Run) {
						t.build = true
					}
				}
				targets = append(targets, t)
			}
		}
	}
	find := func(role, env string) []string {
		var out []string
		for _, t := range targets {
			ok := false
			switch role {
			case "build":
				ok = t.build || t.id == "build"
			case "deploy", "smoke":
				ok = t.roles[role] && (env == "" || strings.EqualFold(t.env, env))
			default:
				ok = t.roles[role]
			}
			if ok {
				out = append(out, t.id)
			}
		}
		return out
	}
	envOK := map[string]bool{}
	if res.Pipeline.CD != nil {
		for _, e := range res.Pipeline.CD.Environments {
			envOK[strings.ToLower(e.Name)] = true
		}
	}
	for _, p := range o.Pipelines {
		for _, j := range p.Jobs {
			mj := MigJob{Job: j.ID, File: j.Pos.File, Line: j.Pos.Line, Does: []string{}, To: []string{}}
			does := map[string]bool{}
			to := map[string]bool{}
			missing := 0
			var custom []*assess.Step
			for _, s := range j.AllSteps() {
				kind := stepKind(s)
				var roles []string
				switch kind {
				case "roles":
					roles = stepRoles(s)
				case "build":
					roles = []string{"build"}
				case "custom":
					custom = append(custom, s)
					continue
				default:
					continue
				}
				for _, r := range roles {
					label := r
					env := ""
					if (r == "deploy" || r == "smoke") && j.Environment != "" {
						env = j.Environment
						label = r + ":" + env
					}
					if does[label] {
						continue
					}
					does[label] = true
					mj.Does = append(mj.Does, label)
					ids := find(r, env)
					if len(ids) == 0 && r == "deploy" && env != "" && !envOK[strings.ToLower(env)] {
						ids = find(r, "")
					}
					if len(ids) == 0 {
						missing++
						why := "the new pipeline has no job that does this"
						if r == "deploy" || r == "smoke" {
							why = "GP Studio does not deploy to this target yet (" + shortLine(stepLabel(s)) + "): keep this deploy by hand or choose a supported deploy target"
						}
						pl.Manual = append(pl.Manual, MigItem{What: label + " in job " + j.ID, File: s.Pos.File, Line: s.Pos.Line, Why: why})
					}
					for _, id := range ids {
						to[id] = true
					}
				}
			}
			for id := range to {
				// Azure DevOps job ids are stage.job; GP Studio gives each job
				// its own stage of the same name, so show it once.
				if st, jb, ok := strings.Cut(id, "."); ok && st == jb {
					id = st
				}
				mj.To = append(mj.To, id)
			}
			sort.Strings(mj.To)
			for _, s := range custom {
				pl.Manual = append(pl.Manual, MigItem{What: "custom step in job " + j.ID + ": " + shortLine(stepLabel(s)), File: s.Pos.File, Line: s.Pos.Line,
					Why: "not something GP Studio models: add it to the new pipeline by hand if it is still needed"})
			}
			switch {
			case len(mj.Does) == 0 && len(custom) == 0:
				mj.Status = MigDropped
				mj.Note = "only setup (checkout, tools, logins): the new pipeline does its own, with OIDC"
			case len(mj.Does) == 0 || missing == len(mj.Does):
				mj.Status = MigManual
			case missing > 0 || len(custom) > 0:
				mj.Status = MigPartial
				mj.Note = fmt.Sprintf("%d step(s) to carry over by hand", missing+len(custom))
			default:
				mj.Status = MigMapped
			}
			pl.Jobs = append(pl.Jobs, mj)
		}
	}
}

func stepLabel(s *assess.Step) string {
	switch {
	case s.Run != "":
		return s.Run
	case s.Uses != "":
		return s.Uses
	}
	return s.Name
}

func shortLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i] + " ..."
	}
	if len(s) > 100 {
		s = s[:97] + "..."
	}
	return s
}

// ---- variables

var (
	ghVarRE         = regexp.MustCompile(`\$\{\{\s*(secrets|vars)\.(\w+)\s*\}\}`)
	shVarRE         = regexp.MustCompile(`\$\{?([A-Z][A-Z0-9_]{2,})\b`)
	azMacroRE       = regexp.MustCompile(`\$\(([A-Za-z][\w.]*)\)`)
	jkCredRE        = regexp.MustCompile(`credentials(?:Id)?\s*[(:]\s*['"]([^'"]+)['"]`)
	predefinedRE    = regexp.MustCompile(`^(CI|GITLAB|GITHUB|RUNNER|BUILD|SYSTEM|AGENT|PIPELINE|ENVIRONMENT|JENKINS|JOB|NODE|WORKSPACE|BRANCH|CHANGE|GIT|TAG|HOME|PATH|PWD|USER|HOSTNAME|DOCKER_HOST|DOCKER_TLS|DOCKER_CERT|TF_BUILD)(_|$)|^(Build|System|Agent|Pipeline|Environment|Release|Resources|Strategy)\.`)
	staticKeyNameRE = regexp.MustCompile(`(?i)(AWS_ACCESS_KEY|AWS_SECRET|SECRET_KEY|ACCESS_KEY_ID|aws-access|aws-secret|AZURE_CLIENT_SECRET|GOOGLE_CREDENTIALS|GCP_SA_KEY)`)
	kubeNameRE      = regexp.MustCompile(`(?i)kube|k8s|cluster`)
	registryNameRE  = regexp.MustCompile(`(?i)(DOCKER|REGISTRY|HARBOR|ACR|ECR|NEXUS|ARTIFACTORY)_?(USER|USERNAME|PASSWORD|PASS|TOKEN|AUTH)|registry|dockerhub`)
)

func (pl *MigratePlan) variables(o *assess.Observed, res *Result, to string) {
	seen := map[string]bool{}
	add := func(name string, pos assess.Pos) {
		if name == "" || seen[name] || predefinedRE.MatchString(name) {
			return
		}
		seen[name] = true
		v := MigVar{Name: name, Where: fmt.Sprintf("%s:%d", pos.File, pos.Line), Status: "recreate",
			Why: "used by the old pipeline: recreate it in " + ciTitle(to) + " only if a step you carry over still needs it"}
		switch {
		case staticKeyNameRE.MatchString(name):
			v.Status, v.Why = "replaced", "a long-lived cloud key: the new pipeline logs in with OIDC (see "+brand.Dir+"/aws-permissions.md); delete the key once the old pipeline is gone"
		case kubeNameRE.MatchString(name) && res.Pipeline.CD != nil:
			v.Status, v.Why = "replaced", "cluster credentials: the new pipeline deploys without them (GitOps or short-lived access)"
		case registryNameRE.MatchString(name) && res.Pipeline.RegistryLogin == "ecr":
			v.Status, v.Why = "replaced", "a registry login: the new pipeline logs in to Amazon ECR through OIDC"
		}
		pl.Variables = append(pl.Variables, v)
	}
	for _, p := range o.Pipelines {
		local := map[string]bool{}
		for k := range p.Env {
			local[k] = true
		}
		for _, j := range p.Jobs {
			for k := range j.Env {
				local[k] = true
			}
			for _, s := range j.AllSteps() {
				text := s.Run + "\n" + strings.Join(mapValues(s.With), "\n") + "\n" + strings.Join(mapValues(s.Env), "\n")
				for _, m := range ghVarRE.FindAllStringSubmatch(text, -1) {
					add(m[2], s.Pos)
				}
				if p.Platform == "github-actions" {
					continue
				}
				for _, m := range jkCredRE.FindAllStringSubmatch(text, -1) {
					add(m[1], s.Pos)
				}
				for _, m := range azMacroRE.FindAllStringSubmatch(text, -1) {
					add(m[1], s.Pos)
				}
				for _, m := range shVarRE.FindAllStringSubmatch(text, -1) {
					if !local[m[1]] && !assignedIn(text, m[1]) {
						add(m[1], s.Pos)
					}
				}
			}
		}
		for k, v := range p.Env {
			if m := jkCredRE.FindStringSubmatch(v); m != nil {
				add(m[1], p.Pos)
			} else if staticKeyNameRE.MatchString(k) {
				add(k, p.Pos)
			}
		}
	}
	sort.SliceStable(pl.Variables, func(i, j int) bool { return pl.Variables[i].Status > pl.Variables[j].Status })
	for _, v := range res.Pipeline.Variables {
		pl.Variables = append(pl.Variables, MigVar{Name: v.Name, Status: "new", Why: v.Description})
	}
	for _, v := range res.Pipeline.Secrets {
		pl.Variables = append(pl.Variables, MigVar{Name: v.Name, Status: "new", Why: "secret: " + v.Description})
	}
}

func assignedIn(text, name string) bool {
	return regexp.MustCompile(`(^|[\s;])` + regexp.QuoteMeta(name) + `=`).MatchString(text)
}

func ciTitle(sys string) string {
	switch sys {
	case "github-actions":
		return "GitHub Actions"
	case "gitlab-ci":
		return "GitLab CI"
	case "azure-devops":
		return "Azure DevOps"
	case "jenkins":
		return "Jenkins"
	}
	return sys
}

// added: controls the old pipeline failed that the new one passes.
func (pl *MigratePlan) added(before, after *assess.Report) {
	now := map[string]string{}
	for _, f := range after.Findings {
		now[f.ID] = f.Result
	}
	for _, f := range before.Findings {
		switch f.Result {
		case assess.Fail, assess.Partial, assess.Unknown:
		default:
			continue
		}
		if r := now[f.ID]; r == assess.Pass || r == assess.Equivalent {
			pl.Added = append(pl.Added, MigControl{Control: f.ID, Title: f.Title, Before: f.Result})
		}
	}
}

// ---- MIGRATION.md

func (pl *MigratePlan) markdown() string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	var from []string
	for _, f := range pl.From {
		from = append(from, ciTitle(f))
	}
	w("# Migration to %s", ciTitle(pl.To))
	w("")
	w("Written by `%s migrate`. %s generated the golden path on %s from the settings it read in the old pipeline (%s): not a line-by-line copy. This file lists what it mapped and what is left to you. Edit it freely; the next `migrate` run rewrites it.", brand.Command, brand.Name, ciTitle(pl.To), strings.Join(from, ", "))
	w("")
	w("Assess score: %d before, %d with the new pipeline (level %d). Assess could read %d%% of the old pipeline.", pl.ScoreBefore, pl.ScoreAfter, pl.LevelAfter, pl.Coverage)
	w("")
	w("## Checklist")
	w("")
	w("1. Do the work under *Manual work* below, and recreate the variables marked *recreate* that you still need.")
	w("2. Follow `%s/NEXT_STEPS.md`: the OIDC roles in `%s/aws-permissions.md` (your IaC creates them), the CI variables marked *new*, and protected environments or approvals.", brand.Dir, brand.Dir)
	w("3. Run the new pipeline on a branch, then on the default branch.")
	if len(pl.Keep) > 0 {
		w("4. Once it runs green, remove the old pipeline files in your own change: %s.", "`"+strings.Join(pl.Keep, "`, `")+"`")
	}
	w("")
	w("## Jobs")
	w("")
	w("| Old job | File | Does | Becomes | Status |")
	w("|---|---|---|---|---|")
	for _, j := range pl.Jobs {
		note := j.Status
		if j.Note != "" {
			note += ": " + j.Note
		}
		w("| %s | %s:%d | %s | %s | %s |", mdCell(j.Job), mdCell(j.File), j.Line, mdCell(strings.Join(j.Does, ", ")), mdCell(strings.Join(j.To, ", ")), mdCell(note))
	}
	if len(pl.Manual) > 0 {
		w("")
		w("## Manual work")
		w("")
		for _, m := range pl.Manual {
			at := ""
			if m.File != "" {
				at = fmt.Sprintf(" (%s:%d)", m.File, m.Line)
			}
			w("- **%s**%s: %s", mdCell(m.What), at, m.Why)
		}
	}
	if len(pl.Variables) > 0 {
		w("")
		w("## Variables and secrets")
		w("")
		w("| Name | Status | Where | Why |")
		w("|---|---|---|---|")
		for _, v := range pl.Variables {
			w("| `%s` | %s | %s | %s |", v.Name, v.Status, mdCell(v.Where), mdCell(v.Why))
		}
	}
	if len(pl.Added) > 0 {
		w("")
		w("## What the new pipeline adds")
		w("")
		for _, c := range pl.Added {
			w("- %s %s (was %s)", c.Control, c.Title, c.Before)
		}
	}
	for i, n := range pl.Notes {
		if i == 0 {
			w("")
			w("## Notes")
			w("")
		}
		w("- %s", n)
	}
	return b.String()
}

func mdCell(s string) string {
	return strings.NewReplacer("|", `\|`, "\n", " ").Replace(s)
}
