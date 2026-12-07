package server

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	_ "github.com/magnuscloud/assets-gp-studio/engine/assess/readers" // platform readers
	"github.com/magnuscloud/assets-gp-studio/internal/brand"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

// --- Assess --------------------------------------------------------------
//
// Assess reads a repository and writes nothing. The browser names what to
// assess by id, never by path: a saved project ("project:<name>", resolved
// inside the output folder like every other project call), the single
// --dir folder ("dir"), or a folder the person passed to `gpstudio ui
// --assess <folder>` ("repo:<n>"). Anything else is refused.

// AssessRepo is a repository the UI may assess.
type AssessRepo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"` // shown to the person; never sent back
	// Kept is the folder as recorded in the workspace file, when it is kept
	// there (ui --add or Add repository); "" for --assess, this run only.
	Kept string `json:"-"`
}

// AllowAssess adds folders the UI may assess (read-only) for this run. Each
// must be an existing folder; links are resolved once here, so later reads
// use the real path.
func (s *Server) AllowAssess(dirs []string) error {
	for _, d := range dirs {
		if _, err := s.allowRepo(d, ""); err != nil {
			return fmt.Errorf("--assess %s: %w", d, err)
		}
	}
	return nil
}

// KeepRepos records the workspace file (where Add repository keeps folders)
// and allows the folders already kept in it.
func (s *Server) KeepRepos(file string, kept []string) error {
	s.workspace = file
	for _, d := range kept {
		if _, err := s.allowRepo(d, d); err != nil {
			return fmt.Errorf("%s: %w", d, err)
		}
	}
	return nil
}

// allowRepo adds one folder and returns its entry. A folder already listed
// (by its real path) is not added twice; it is returned as it is.
func (s *Server) allowRepo(dir, kept string) (AssessRepo, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return AssessRepo{}, err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return AssessRepo{}, fmt.Errorf("not a folder")
	}
	s.reposMu.Lock()
	defer s.reposMu.Unlock()
	for i, r := range s.assessRepos {
		if r.Path == abs {
			if kept != "" && r.Kept == "" {
				s.assessRepos[i].Kept = kept
			}
			return s.assessRepos[i], nil
		}
	}
	s.nextRepo++
	r := AssessRepo{ID: fmt.Sprintf("repo:%d", s.nextRepo), Name: filepath.Base(abs), Path: abs, Kept: kept}
	s.assessRepos = append(s.assessRepos, r)
	return r, nil
}

// listed returns a copy of the allowed folders.
func (s *Server) listed() []AssessRepo {
	s.reposMu.RLock()
	defer s.reposMu.RUnlock()
	return append([]AssessRepo{}, s.assessRepos...)
}

type assessReposResponse struct {
	Repos []AssessRepo `json:"repos"`
}

// assessList lists what the UI may assess: the --assess folders, then the
// single --dir folder or the saved projects.
func (s *Server) assessList(w http.ResponseWriter, _ *http.Request) {
	list := s.listed()
	if !s.perProject {
		list = append(list, AssessRepo{ID: "dir", Name: filepath.Base(s.dir), Path: s.dir})
	} else if projects, err := engine.ListProjects(s.dir); err == nil {
		for _, p := range projects {
			list = append(list, AssessRepo{ID: "project:" + p.Name, Name: p.Name, Path: p.Dir})
		}
	}
	writeJSON(w, http.StatusOK, assessReposResponse{Repos: list})
}

// assessFolder resolves an id from assessList to a folder.
func (s *Server) assessFolder(id string) (string, error) {
	switch {
	case id == "dir" && !s.perProject:
		return s.dir, nil
	case strings.HasPrefix(id, "project:") && s.perProject:
		return engine.ProjectDirFor(s.dir, strings.TrimPrefix(id, "project:"))
	case strings.HasPrefix(id, "ws:") && s.perProject:
		return engine.WorkspaceRepoDir(s.dir, strings.TrimPrefix(id, "ws:"))
	case strings.HasPrefix(id, "demo:") && s.demoBase != "":
		return s.demoCopy(strings.TrimPrefix(id, "demo:"), false)
	}
	for _, r := range s.listed() {
		if r.ID == id {
			return r.Path, nil
		}
	}
	return "", fmt.Errorf("unknown repository %q", id)
}

type assessRequest struct {
	Repo   string `json:"repo"`
	Format string `json:"format"` // json (default), md, html, sarif
	// Profile and Exceptions are the YAML text of a client profile and an
	// exceptions file (the browser sends content, never a path).
	Profile    string `json:"profile,omitempty"`
	Exceptions string `json:"exceptions,omitempty"`
}

// assessOptions parses the request's profile and exceptions.
func assessOptions(profile, exceptions string) (assess.Options, error) {
	var opt assess.Options
	var err error
	if strings.TrimSpace(profile) != "" {
		if opt.Profile, err = assess.ParseProfile([]byte(profile)); err != nil {
			return opt, fmt.Errorf("profile: %w", err)
		}
	}
	if strings.TrimSpace(exceptions) != "" {
		if opt.Exceptions, err = assess.ParseExceptions([]byte(exceptions)); err != nil {
			return opt, fmt.Errorf("exceptions: %w", err)
		}
	}
	return opt, nil
}

// assessExport is a report rendered for download.
type assessExport struct {
	Format   string `json:"format"`
	Filename string `json:"filename"`
	Content  string `json:"content"`
}

var exportExt = map[string]string{"md": ".md", "html": ".html", "sarif": ".sarif", "text": ".txt"}

// assess runs Assess on one repository. With no format (or json) it answers
// the gpstudio.assess/v1 report itself, with suggested settings; with md,
// html, sarif or text, the rendered report to download.
func (s *Server) assess(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "request too large")
		return
	}
	var req assessRequest
	if err := decodeJSON(body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if req.Format == "" {
		req.Format = "json"
	}
	if req.Format != "json" && exportExt[req.Format] == "" {
		writeErr(w, http.StatusBadRequest, "format must be json, md, html, sarif or text")
		return
	}
	dir, err := s.assessFolder(req.Repo)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cat, err := assess.LoadCatalogue(templates.FS)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	ts, err := assess.LoadTools(templates.FS)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	opt, err := assessOptions(req.Profile, req.Exceptions)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rep, err := assess.Assess(dir, cat, ts, opt)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	rep.Repo = filepath.Base(dir)
	if req.Profile == "" && req.Exceptions == "" {
		s.summaries.remember(dir, rep) // the standard view only, so pages compare like with like
		s.history.add(s.assessEntry(req.Repo, dir, rep))
	}
	if rep.Suggested, err = engine.SuggestSettings(dir, rep); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Format == "json" {
		writeJSON(w, http.StatusOK, rep)
		return
	}
	var buf bytes.Buffer
	if err := rep.Write(&buf, req.Format, brand.Name, brand.Version, false); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, assessExport{Format: req.Format,
		Filename: brand.Command + "-assess-" + rep.Repo + exportExt[req.Format], Content: buf.String()})
}

// catalogue answers the control catalogue, for the UI's Settings screen.
func (s *Server) catalogue(w http.ResponseWriter, _ *http.Request) {
	cat, err := assess.LoadCatalogue(templates.FS)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cat)
}

// --- Modernize -----------------------------------------------------------
//
// POST /api/modernize previews the fixes for one repository as a change set
// (diffs, fixes, skipped findings, an id). POST /api/modernize/apply writes
// it: only when the id still matches (nothing changed since the preview)
// and only into folders the UI may write, inside its output folder. Folders
// added with --assess or --add are read-only here; the change set says so.

type modernizeRequest struct {
	Repo     string   `json:"repo"`
	Controls []string `json:"controls,omitempty"` // only these controls (all fixable when empty)
	ID       string   `json:"id,omitempty"`       // apply: the previewed change set's id
	Approved bool     `json:"approved,omitempty"` // apply: the person confirmed the diff
}

type modernizeResponse struct {
	*engine.ChangeSet
	Writable bool     `json:"writable"`          // the UI may apply it to this folder
	Written  []string `json:"written,omitempty"` // apply: files written
	Score    int      `json:"score"`             // the score before the fixes
}

// writableFolder: folders inside the output folder (the single --dir
// folder, saved projects, workspace repositories). Others are read-only.
func (s *Server) writableFolder(id string) bool {
	return id == "dir" || strings.HasPrefix(id, "project:") || strings.HasPrefix(id, "ws:") ||
		(strings.HasPrefix(id, "demo:") && s.demoBase != "") // a working copy: applying never touches the shipped sample
}

func (s *Server) changeSet(w http.ResponseWriter, r *http.Request) (*modernizeRequest, string, *engine.ChangeSet, *assess.Report, bool) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "request too large")
		return nil, "", nil, nil, false
	}
	var req modernizeRequest
	if err := decodeJSON(body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return nil, "", nil, nil, false
	}
	dir, err := s.assessFolder(req.Repo)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return nil, "", nil, nil, false
	}
	ac, err := assess.LoadCatalogue(templates.FS)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return nil, "", nil, nil, false
	}
	ts, err := assess.LoadTools(templates.FS)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return nil, "", nil, nil, false
	}
	rep, err := assess.Assess(dir, ac, ts, assess.Options{})
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return nil, "", nil, nil, false
	}
	cs, err := s.cat.Modernize(dir, rep, req.Controls)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return nil, "", nil, nil, false
	}
	return &req, dir, cs, rep, true
}

func (s *Server) modernize(w http.ResponseWriter, r *http.Request) {
	req, _, cs, rep, ok := s.changeSet(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, modernizeResponse{ChangeSet: cs, Writable: s.writableFolder(req.Repo), Score: rep.Score})
}

func (s *Server) modernizeApply(w http.ResponseWriter, r *http.Request) {
	req, dir, cs, rep, ok := s.changeSet(w, r)
	if !ok {
		return
	}
	if !s.applyGate(w, applyRequestGate{Module: "modernize", Repo: req.Repo, Approved: req.Approved, ID: req.ID, Current: cs.ID, CLI: "modernize --dir <folder> --apply"}) {
		return
	}
	if len(cs.Files) == 0 {
		writeErr(w, http.StatusBadRequest, "nothing to apply")
		return
	}
	var written []string
	err := s.applying(func() (err error) { written, err = engine.ApplyChangeSet(dir, cs); return err })
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	s.history.add(s.modernizeEntry(req.Repo, dir, rep, cs, written, s.refreshSummary(dir)))
	writeJSON(w, http.StatusOK, modernizeResponse{ChangeSet: cs, Writable: true, Written: written, Score: rep.Score})
}

// reassess runs a standard Assess of dir after a change, for the history;
// nil if it fails.
func reassess(dir string) *assess.Report {
	ac, err := assess.LoadCatalogue(templates.FS)
	if err != nil {
		return nil
	}
	ts, err := assess.LoadTools(templates.FS)
	if err != nil {
		return nil
	}
	rep, err := assess.Assess(dir, ac, ts, assess.Options{})
	if err != nil {
		return nil
	}
	return rep
}
