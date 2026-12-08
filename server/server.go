// Package server is the local web UI's HTTP server: a thin front end over the
// engine. It binds to 127.0.0.1 only, requires a one-time token on every API
// call, and writes only inside the repository it was started for.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// TokenHeader carries the one-time token on API requests. A custom header
// also forces a CORS preflight, which this server never approves, so other
// websites open in the browser cannot call the API.
const TokenHeader = "X-" + brand.ID + "-Token"

const maxBody = 1 << 20 // 1 MiB

// Server serves the embedded UI and the API for one repository.
type Server struct {
	cat        *engine.Catalog
	dir        string
	perProject bool // write into dir/<project name> instead of dir
	token      string
	web        fs.FS
	port       int // set once listening; used to check Host and Origin
	// assessRepos are folders the person allowed the UI to assess (read-only):
	// named on the command line or added on the start page. Guarded by reposMu,
	// since the start page can add and remove them while requests run.
	reposMu     sync.RWMutex
	assessRepos []AssessRepo
	nextRepo    int    // ids are repo:<n> and never reused, so a removed id stays unknown
	workspace   string // the workspace file that keeps added folders ("" = this run only)
	// demoBase holds working copies of the sample existing pipelines ("" = no samples).
	demoBase string
	demoMu   sync.Mutex
	// summaries remembers the last Assess numbers per folder (user cache).
	summaries summaryStore
	// history keeps past Assess, Modernize and Migrate runs (user cache, history.go).
	history historyStore
	// applyMu makes every apply (Generate, Modernize, Migrate) run one at a time (apply.go).
	applyMu sync.Mutex
	// live lets an open tab find a restarted run (live.go).
	live *live
}

// WritePerProject makes the server write each project into its own
// subfolder, dir/<project name>. The name is schema-validated and checked
// again by engine.ProjectDir, so writes still stay inside dir.
func (s *Server) WritePerProject() { s.perProject = true }

// target is the folder a result is written to.
func (s *Server) target(res *engine.Result) (string, error) {
	if !s.perProject {
		return s.dir, nil
	}
	return engine.ProjectDir(s.dir, res)
}

// New creates a server for repo dir. web holds the built frontend.
func New(cat *engine.Catalog, dir string, web fs.FS) (*Server, error) {
	t := make([]byte, 32)
	if _, err := rand.Read(t); err != nil {
		return nil, err
	}
	return &Server{cat: cat, dir: dir, token: hex.EncodeToString(t), web: web, live: newLive()}, nil
}

// Token returns the one-time token for this run.
func (s *Server) Token() string { return s.token }

// Listen binds to 127.0.0.1 only. port 0 picks a free port.
func (s *Server) Listen(port int) (net.Listener, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	s.port = ln.Addr().(*net.TCPAddr).Port
	return ln, nil
}

// UsePort tells the server which 127.0.0.1 port another process listens on
// for it (the Node.js launcher), so Host and Origin checks still apply.
func (s *Server) UsePort(port int) { s.port = port }

// URL is the address to open; the token travels in the fragment, which
// browsers never send to the server or put in Referer headers.
func (s *Server) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/#token=%s", s.port, s.token)
}

// Serve runs until ctx is cancelled.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		s.Stop()
		sh, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		srv.Shutdown(sh)
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Handler returns the full HTTP handler (exported for tests).
func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/info", s.info)
	api.HandleFunc("POST /api/schema", s.schema)
	api.HandleFunc("POST /api/preview", s.preview)
	api.HandleFunc("POST /api/apply", s.apply)
	api.HandleFunc("GET /api/projects", s.projects)
	api.HandleFunc("GET /api/repos", s.repos)
	api.HandleFunc("POST /api/load", s.load)
	api.HandleFunc("POST /api/save", s.save)
	api.HandleFunc("POST /api/delete", s.deleteProject)
	api.HandleFunc("POST /api/restore", s.restoreProject)
	api.HandleFunc("GET /api/defaults", s.getDefaults)
	api.HandleFunc("POST /api/defaults", s.setDefaults)
	api.HandleFunc("POST /api/repos/add", s.addRepo)
	api.HandleFunc("POST /api/repos/remove", s.removeRepo)
	api.HandleFunc("POST /api/demos/reset", s.resetDemo)
	api.HandleFunc("GET /api/assess/repos", s.assessList)
	api.HandleFunc("POST /api/assess", s.assess)
	api.HandleFunc("GET /api/catalogue", s.catalogue)
	api.HandleFunc("POST /api/modernize", s.modernize)
	api.HandleFunc("POST /api/modernize/apply", s.modernizeApply)
	api.HandleFunc("POST /api/migrate", s.migrate)
	api.HandleFunc("POST /api/migrate/apply", s.migrateApply)
	api.HandleFunc("GET /api/history", s.historyList)
	api.HandleFunc("GET /api/live", s.liveWait)
	api.HandleFunc("POST /api/renew", s.renew)
	api.HandleFunc("POST /api/quit", s.quit)

	mux := http.NewServeMux()
	mux.Handle("/api/", s.guardAPI(api))
	mux.Handle("/", s.static())
	return s.headers(s.checkHost(mux))
}

// headers adds security headers to every response.
func (s *Server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// checkHost blocks DNS-rebinding: a malicious site that points its own
// hostname at 127.0.0.1 still sends its hostname in the Host header.
func (s *Server) checkHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowedHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) allowedHost(host string) bool {
	p := strconv.Itoa(s.port)
	return host == "127.0.0.1:"+p || host == "localhost:"+p
}

// guardAPI enforces token, same-origin and JSON on every API call.
func (s *Server) guardAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if o := r.Header.Get("Origin"); o != "" {
			u := strings.TrimPrefix(o, "http://")
			if u == o || !s.allowedHost(u) {
				writeErr(w, http.StatusForbidden, "cross-origin request refused")
				return
			}
		}
		got := r.Header.Get(TokenHeader)
		// The previous run's token is good for one thing: trading it for this one.
		renewing := r.Method == http.MethodPost && r.URL.Path == "/api/renew" && s.prevTokenOK(got)
		if !renewing && subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
			writeErr(w, http.StatusUnauthorized, "missing or wrong token: open the link printed by `"+brand.Command+" ui`")
			return
		}
		if r.Method == http.MethodPost {
			mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if mt != "application/json" {
				writeErr(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		}
		next.ServeHTTP(w, r)
	})
}

// static serves the embedded single-page app.
func (s *Server) static() http.Handler {
	files := http.FileServer(http.FS(s.web))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(s.web, p); err != nil {
			r.URL.Path = "/" // unknown paths fall back to the app
		}
		if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-store")
		}
		files.ServeHTTP(w, r)
	})
}

// --- API -------------------------------------------------------------------

type infoResponse struct {
	Name        string                    `json:"name"`
	Tagline     string                    `json:"tagline"`
	Version     string                    `json:"version"`
	TemplateSet string                    `json:"template_set"`
	Detection   *engine.Detection         `json:"detection"`
	PerProject  bool                      `json:"per_project"` // files go to <detection.dir>/<project name>
	Available   []engine.AvailableSection `json:"available"`   // modules in the catalog, for the start page
	Features    []engine.FeatureCard      `json:"features"`    // what pipelines get, for the start page
	Tips        []engine.Tip              `json:"tips"`        // usage tips, for the start page
	Steps       []engine.Tip              `json:"steps"`       // "How it works", for the start page
	ComingNext  []engine.RoadmapItem      `json:"coming_next"` // roadmap still to come, for the start page
	Samples     []engine.Sample           `json:"samples"`     // starter samples, for the start page
	Controls    *assess.ControlsInfo      `json:"controls"`    // assess control catalogue, for Settings
	Privacy     string                    `json:"privacy"`
}

func (s *Server) info(w http.ResponseWriter, _ *http.Request) {
	d, err := engine.Detect(s.dir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.perProject {
		// dir is the output folder, not a project: its name is no project name.
		d.Suggested["project"] = map[string]any{"name": ""}
	}
	available, err := s.cat.Available()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	features, err := s.cat.FeatureCards()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tips, err := s.cat.UsageTips()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	steps, err := s.cat.Steps()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	next, err := s.cat.ComingNext()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	samples, err := s.cat.Samples()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	controls, err := assess.LoadControlsInfo(s.cat.FS())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, infoResponse{
		Name: brand.Name, Tagline: brand.Tagline, Version: brand.Version, TemplateSet: s.cat.TemplateSet, Detection: d, PerProject: s.perProject, Available: available, Features: features, Tips: tips, Steps: steps, ComingNext: next, Samples: samples, Controls: controls,
		Privacy: "Runs only on this computer. No telemetry; no repository content or credentials leave this machine.",
	})
}

type configRequest struct {
	Config map[string]any `json:"config"`
	// Original is the name the project was opened or last saved under;
	// empty for a new project. Used only by save.
	Original string `json:"original"`
}

func (s *Server) readConfig(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	req, ok := s.readConfigRequest(w, r)
	return req.Config, ok
}

func (s *Server) readConfigRequest(w http.ResponseWriter, r *http.Request) (configRequest, bool) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "request too large")
		return configRequest{}, false
	}
	var req configRequest
	if err := decodeJSON(body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return configRequest{}, false
	}
	if req.Config == nil {
		req.Config = map[string]any{}
	}
	return req, true
}

func (s *Server) schema(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.readConfig(w, r)
	if !ok {
		return
	}
	sch, err := s.cat.SchemaFor(cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sch)
}

type fileView struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Seed    bool   `json:"seed"`
	Content string `json:"content"`
	Diff    string `json:"diff,omitempty"`
}

type previewResponse struct {
	OK           bool             `json:"ok"`
	Problems     []engine.Problem `json:"problems,omitempty"`
	Architecture string           `json:"architecture,omitempty"`
	Drawio       string           `json:"drawio,omitempty"` // the architecture as a draw.io file
	Pipeline     *engine.Pipeline `json:"pipeline,omitempty"`
	Dir          string           `json:"dir,omitempty"` // folder the files would be written to
	Files        []fileView       `json:"files,omitempty"`
	Notes        []string         `json:"notes,omitempty"` // files left from the tool's earlier name
}

// generate runs the engine and adds the config file, so the CLI can
// reproduce exactly what the UI generated.
func (s *Server) generate(cfg map[string]any) (*engine.Result, []engine.File, *previewResponse, error) {
	res, err := s.cat.Generate(cfg)
	if err != nil {
		var ce *engine.ConfigError
		if errors.As(err, &ce) {
			return nil, nil, &previewResponse{OK: false, Problems: ce.Problems}, nil
		}
		return nil, nil, nil, err
	}
	files, err := res.WithSettings()
	if err != nil {
		return nil, nil, nil, err
	}
	return res, files, nil, nil
}

func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.readConfig(w, r)
	if !ok {
		return
	}
	res, files, bad, err := s.generate(cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if bad != nil {
		writeJSON(w, http.StatusOK, bad)
		return
	}
	dir, err := s.target(res)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	changes, err := engine.Compare(dir, files)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := previewResponse{OK: true, Architecture: res.ArchitectureText(), Drawio: res.Pipeline.ArchitectureDrawio(), Pipeline: res.Pipeline, Dir: dir, Notes: engine.LegacyNotes(dir)}
	for i, c := range changes {
		v := fileView{Path: c.Path, Status: c.Status, Diff: c.Diff}
		if i < len(files) { // the rest are files no longer generated
			v.Seed, v.Content = files[i].Seed, string(files[i].Content)
		}
		out.Files = append(out.Files, v)
	}
	writeJSON(w, http.StatusOK, out)
}

type applyRequest struct {
	Config               map[string]any `json:"config"`
	ArchitectureApproved bool           `json:"architecture_approved"`
	Original             string         `json:"original"` // as in configRequest
	// OverwriteEdited also replaces generated files changed by hand since
	// the last run (otherwise they are kept).
	OverwriteEdited bool `json:"overwrite_edited"`
}

type applyResponse struct {
	OK       bool             `json:"ok"`
	Problems []engine.Problem `json:"problems,omitempty"`
	Written  []string         `json:"written"`
	Removed  []string         `json:"removed"`
	Kept     []string         `json:"kept"`
	Dir      string           `json:"dir"`
}

func (s *Server) apply(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "request too large")
		return
	}
	var req applyRequest
	if err := decodeJSON(body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if !req.ArchitectureApproved {
		writeErr(w, http.StatusBadRequest, "confirm the architecture before applying")
		return
	}
	// Files are always regenerated here from the config; the server never
	// writes file contents or paths sent by the browser.
	res, files, bad, err := s.generate(req.Config)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if bad != nil {
		writeJSON(w, http.StatusOK, applyResponse{OK: false, Problems: bad.Problems})
		return
	}
	dir, err := s.target(res)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if p := s.nameTaken(res.Pipeline.Project, req.Original, dir); p != nil {
		writeJSON(w, http.StatusOK, applyResponse{OK: false, Problems: p})
		return
	}
	var applied engine.Applied
	var renameErr error
	err = s.applying(func() error {
		if renameErr = s.rename(req.Original, res.Pipeline.Project); renameErr != nil {
			return renameErr
		}
		var err error
		applied, err = engine.Apply(dir, files, req.OverwriteEdited)
		return err
	})
	if renameErr != nil {
		writeErr(w, http.StatusConflict, renameErr.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	nonNil := func(l []string) []string {
		if l == nil {
			return []string{}
		}
		return l
	}
	writeJSON(w, http.StatusOK, applyResponse{OK: true, Written: nonNil(applied.Written),
		Removed: nonNil(applied.Removed), Kept: nonNil(applied.Kept), Dir: dir})
}

// --- Saved project settings ----------------------------------------------
//
// Settings are saved as <project folder>/gpstudio.yaml. In per-project
// mode the folder is <dir>/<project name>; otherwise it is <dir> itself.
// The browser only ever sends a project name, which is validated and
// resolved inside dir; it never sends a path.

func (s *Server) projectFolder(name string) (string, error) {
	if !s.perProject {
		return s.dir, nil
	}
	return engine.ProjectDirFor(s.dir, name)
}

type projectsResponse struct {
	Projects []engine.SavedProject `json:"projects"`
}

func (s *Server) projects(w http.ResponseWriter, _ *http.Request) {
	var list []engine.SavedProject
	if s.perProject {
		var err error
		if list, err = engine.ListProjects(s.dir); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		for i := range list {
			load := engine.LoadSettings
			if list[i].NoSettings {
				load = engine.RecoverSettings
			}
			if cfg, err := load(list[i].Dir); err == nil {
				list[i].Summary = s.cat.Summary(cfg)
				list[i].Modules = s.cat.ModuleTitles(cfg)
			}
			s.cat.Status(&list[i])
		}
		sums := s.summaries.load()
		for i := range list {
			list[i].LastAssess = s.summaries.lookup(sums, list[i].Dir)
		}
	} else {
		list = []engine.SavedProject{}
		if cfg, err := engine.LoadSettings(s.dir); err == nil {
			name, _ := engine.ProjectName(cfg)
			p := engine.SavedProject{Name: name, Dir: s.dir, Summary: s.cat.Summary(cfg), Modules: s.cat.ModuleTitles(cfg)}
			s.cat.Status(&p)
			list = append(list, p)
		}
	}
	writeJSON(w, http.StatusOK, projectsResponse{Projects: list})
}

type loadRequest struct {
	Name string `json:"name"`
}

func (s *Server) load(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "request too large")
		return
	}
	var req loadRequest
	if err := decodeJSON(body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	dir, err := s.projectFolder(req.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := engine.LoadSettings(dir)
	recovered := false
	if errors.Is(err, fs.ErrNotExist) {
		// Generated by an older version, without a settings file.
		cfg, err = engine.RecoverSettings(dir)
		recovered = err == nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		writeErr(w, http.StatusNotFound, "no saved settings for "+req.Name)
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "recovered": recovered})
}

type saveResponse struct {
	OK bool `json:"ok"`
	// Problems: when OK is false, why nothing was saved; when OK is true,
	// what must still be fixed before files can be generated.
	Problems []engine.Problem `json:"problems"`
	File     string           `json:"file,omitempty"`
}

// nameTaken refuses to write a new or renamed project (name differs from
// the name it was opened under, original) into dir when dir already holds
// another project, so that project is never silently overwritten. Saving
// an open project under its own name is always allowed. A single --dir
// folder holds one project, which is the user's own, so it is not checked.
func (s *Server) nameTaken(name, original, dir string) []engine.Problem {
	if !s.perProject || name == original || !engine.HoldsProject(dir) {
		return nil
	}
	return []engine.Problem{engine.NameTaken(name)}
}

// rename moves the folder of a project renamed in the UI (opened as
// original, now saved as name) to its new name, so saving does not leave a
// copy under the old name. Only with per-project folders.
func (s *Server) rename(original, name string) error {
	if !s.perProject {
		return nil
	}
	return engine.RenameProject(s.dir, original, name)
}

func (s *Server) save(w http.ResponseWriter, r *http.Request) {
	req, ok := s.readConfigRequest(w, r)
	if !ok {
		return
	}
	cfg := req.Config
	name, err := engine.ProjectName(cfg)
	if err != nil {
		var ce *engine.ConfigError
		errors.As(err, &ce)
		writeJSON(w, http.StatusOK, saveResponse{OK: false, Problems: ce.Problems})
		return
	}
	dir, err := s.projectFolder(name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if p := s.nameTaken(name, req.Original, dir); p != nil {
		writeJSON(w, http.StatusOK, saveResponse{OK: false, Problems: p})
		return
	}
	if err := s.rename(req.Original, name); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	problems, err := s.cat.SaveSettings(dir, cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saveResponse{OK: true, Problems: problems, File: filepath.Join(dir, engine.ConfigFileName)})
}

// Delete moves a project folder to <output>/.deleted, and restore moves it
// back. Only with per-project folders: a single --dir folder is the user's
// own and is never moved.

type nameRequest struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

func (s *Server) readName(w http.ResponseWriter, r *http.Request) (nameRequest, bool) {
	var req nameRequest
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "request too large")
		return req, false
	}
	if err := decodeJSON(body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return req, false
	}
	if !s.perProject {
		writeErr(w, http.StatusBadRequest, "projects can only be deleted from the default output folder")
		return req, false
	}
	return req, true
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	req, ok := s.readName(w, r)
	if !ok {
		return
	}
	id, err := engine.DeleteProject(s.dir, req.Name)
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, fs.ErrNotExist) {
			code = http.StatusNotFound
		}
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "moved_to": filepath.Join(s.dir, engine.DeletedDir, id)})
}

func (s *Server) restoreProject(w http.ResponseWriter, r *http.Request) {
	req, ok := s.readName(w, r)
	if !ok {
		return
	}
	name, err := engine.RestoreProject(s.dir, req.ID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name})
}

// Starting settings for new projects live in the output folder, so they are
// only offered when each project has its own subfolder.

func (s *Server) getDefaults(w http.ResponseWriter, _ *http.Request) {
	if !s.perProject {
		writeJSON(w, http.StatusOK, map[string]any{"config": nil})
		return
	}
	cfg, err := engine.LoadDefaults(s.dir)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "starting settings could not be read: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg})
}

// setDefaults saves the starting settings; an empty config clears them.
func (s *Server) setDefaults(w http.ResponseWriter, r *http.Request) {
	if !s.perProject {
		writeErr(w, http.StatusBadRequest, "starting settings are only available with the default output folder")
		return
	}
	cfg, ok := s.readConfig(w, r)
	if !ok {
		return
	}
	var err error
	if len(cfg) == 0 {
		err = engine.ClearDefaults(s.dir)
	} else {
		err = engine.SaveDefaults(s.dir, cfg)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "file": filepath.Join(s.dir, engine.DefaultsFileName)})
}

func decodeJSON(b []byte, v any) error {
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	return d.Decode(v)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
