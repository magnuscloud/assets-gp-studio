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
}

// AllowAssess adds folders the UI may assess (read-only). Each must be an
// existing folder; links are resolved once here, so later reads use the
// real path.
func (s *Server) AllowAssess(dirs []string) error {
	for _, d := range dirs {
		abs, err := filepath.Abs(d)
		if err != nil {
			return err
		}
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			abs = real
		}
		if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
			return fmt.Errorf("--assess %s: not a folder", d)
		}
		s.assessRepos = append(s.assessRepos, AssessRepo{
			ID: fmt.Sprintf("repo:%d", len(s.assessRepos)+1), Name: filepath.Base(abs), Path: abs})
	}
	return nil
}

type assessReposResponse struct {
	Repos []AssessRepo `json:"repos"`
}

// assessList lists what the UI may assess: the --assess folders, then the
// single --dir folder or the saved projects.
func (s *Server) assessList(w http.ResponseWriter, _ *http.Request) {
	list := append([]AssessRepo{}, s.assessRepos...)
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
	}
	for _, r := range s.assessRepos {
		if r.ID == id {
			return r.Path, nil
		}
	}
	return "", fmt.Errorf("unknown repository %q", id)
}

type assessRequest struct {
	Repo   string `json:"repo"`
	Format string `json:"format"` // json (default), md, html, sarif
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
	rep, err := assess.Assess(dir, cat, ts, assess.Options{})
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	rep.Repo = filepath.Base(dir)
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
