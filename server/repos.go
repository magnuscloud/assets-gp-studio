package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/magnuscloud/assets-gp-studio/engine"
)

// repos lists repositories with pipelines GP Studio did not generate, for the
// start page: those found in the folder the UI works in ("ws:<name>", or
// "dir" when started on one repository), then the folders named with
// --assess or --add, or added on the start page ("repo:N"). Each id is the
// one /api/assess takes. Read-only: it reads what detection reads.
func (s *Server) repos(w http.ResponseWriter, _ *http.Request) {
	found, err := engine.DiscoverRepos(s.dir, s.perProject)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	added := s.listed()
	out := make([]engine.Repo, 0, len(found)+len(added))
	for _, r := range found {
		r.ID = "dir"
		if s.perProject {
			r.ID = "ws:" + r.Name
		}
		out = append(out, r)
	}
	for _, a := range added {
		r, err := engine.DescribeRepo(a.Path)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		r.ID, r.Added, r.Kept = a.ID, true, a.Kept != ""
		out = append(out, r)
	}
	demos, err := s.demoRepos()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out = append(out, demos...)
	sums := s.summaries.load()
	for i := range out {
		out[i].LastAssess = s.summaries.lookup(sums, out[i].Dir)
	}
	writeJSON(w, http.StatusOK, out)
}

// UseDemos turns on the sample existing pipelines. Their working copies
// live under base (in the user's cache folder), never in a repository.
func (s *Server) UseDemos(base string) { s.demoBase = base }

// demoCopy returns the working copy of a sample, writing it first if needed.
func (s *Server) demoCopy(id string, reset bool) (string, error) {
	s.demoMu.Lock()
	defer s.demoMu.Unlock()
	return s.cat.DemoCopy(s.demoBase, id, reset)
}

// demoRepos lists the samples as repositories ("demo:<id>").
func (s *Server) demoRepos() ([]engine.Repo, error) {
	if s.demoBase == "" {
		return nil, nil
	}
	demos, err := s.cat.Demos()
	if err != nil {
		return nil, err
	}
	badges, err := s.cat.DemoBadges()
	if err != nil {
		return nil, err
	}
	var out []engine.Repo
	for _, d := range demos {
		r, err := s.demoRepo(d, false)
		if err != nil {
			return nil, err
		}
		if b, ok := badges[d.ID]; ok {
			r.Badges = &b
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Server) demoRepo(d engine.Demo, reset bool) (engine.Repo, error) {
	dir, err := s.demoCopy(d.ID, reset)
	if err != nil {
		return engine.Repo{}, err
	}
	r, err := engine.DescribeRepo(dir)
	if err != nil {
		return engine.Repo{}, err
	}
	r.ID, r.Name, r.Demo, r.Title, r.About = "demo:"+d.ID, d.ID, true, d.Title, d.About
	r.Facets = &d.Facets
	return r, nil
}

type resetDemoRequest struct {
	ID string `json:"id"`
}

// resetDemo puts a sample's working copy back as it shipped, undoing what
// Modernize or Migrate wrote to it.
func (s *Server) resetDemo(w http.ResponseWriter, r *http.Request) {
	var req resetDemoRequest
	if !readJSON(w, r, &req) {
		return
	}
	demos, err := s.cat.Demos()
	if s.demoBase == "" || err != nil {
		writeErr(w, http.StatusNotFound, "samples are not available")
		return
	}
	for _, d := range demos {
		if "demo:"+d.ID == req.ID {
			repo, err := s.demoRepo(d, true)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if badges, err := s.cat.DemoBadges(); err == nil {
				if b, ok := badges[d.ID]; ok {
					repo.Badges = &b
				}
			}
			s.refreshSummary(repo.Dir)
			repo.LastAssess = s.summaries.lookup(s.summaries.load(), repo.Dir)
			writeJSON(w, http.StatusOK, repo)
			return
		}
	}
	writeErr(w, http.StatusNotFound, "unknown sample "+req.ID)
}

type addRepoRequest struct {
	Path string `json:"path"`
}

// addRepo is the start page's Add repository: the one request where the
// browser sends a path, typed by the person. The folder must exist and be
// absolute (or start with ~/); it is listed read-only like `ui --add`, and
// kept in the workspace file for later runs. Nothing in it is written: Assess
// reads it, Modernize and Migrate only preview it.
func (s *Server) addRepo(w http.ResponseWriter, r *http.Request) {
	var req addRepoRequest
	if !readJSON(w, r, &req) {
		return
	}
	dir, err := typedFolder(req.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if in, _ := filepath.Rel(s.dir, dir); in == "." || (in != "" && !strings.HasPrefix(in, "..") && !filepath.IsAbs(in)) {
		writeErr(w, http.StatusBadRequest, "that folder is inside the output folder, so it is already listed when it holds a pipeline")
		return
	}
	if s.workspace != "" {
		if _, err := engine.UpdateWorkspace(s.workspace, []string{dir}, nil); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	a, err := s.allowRepo(dir, dir)
	if err != nil {
		writeErr(w, http.StatusBadRequest, dir+": "+err.Error())
		return
	}
	repo, err := engine.DescribeRepo(a.Path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	repo.ID, repo.Added, repo.Kept = a.ID, true, true
	writeJSON(w, http.StatusOK, repo)
}

// typedFolder checks a folder path the person typed: ~/ is their home
// folder; anything else must be absolute. It must be an existing folder,
// and not the file system root or the home folder itself.
func typedFolder(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", errors.New("type the folder's full path")
	}
	if runtime.GOOS == "js" && len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		// The Node.js edition on Windows sees C:\x as /C:/x.
		p = "/" + strings.ReplaceAll(p, `\`, "/")
	}
	home, _ := os.UserHomeDir()
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home == "" {
			return "", errors.New("no home folder to expand ~ with")
		}
		p = filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		return "", errors.New("type the full path, such as /Users/you/code/orders-api or ~/code/orders-api")
	}
	p = filepath.Clean(p)
	if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
		return "", errors.New(p + " is not a folder on this computer")
	}
	if p == filepath.Dir(p) || (home != "" && p == filepath.Clean(home)) {
		return "", errors.New("choose a repository folder, not " + p)
	}
	return p, nil
}

type removeRepoRequest struct {
	ID string `json:"id"`
}

// removeRepo takes an added folder off the list (and out of the workspace
// file when it is kept there). The folder itself is not touched.
func (s *Server) removeRepo(w http.ResponseWriter, r *http.Request) {
	var req removeRepoRequest
	if !readJSON(w, r, &req) {
		return
	}
	s.reposMu.Lock()
	i := -1
	for j, a := range s.assessRepos {
		if a.ID == req.ID {
			i = j
		}
	}
	if i < 0 {
		s.reposMu.Unlock()
		writeErr(w, http.StatusNotFound, "unknown repository "+req.ID)
		return
	}
	a := s.assessRepos[i]
	if a.Kept != "" && s.workspace != "" {
		if _, err := engine.UpdateWorkspace(s.workspace, nil, []string{a.Kept}); err != nil {
			s.reposMu.Unlock()
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.assessRepos = append(s.assessRepos[:i:i], s.assessRepos[i+1:]...)
	s.reposMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"removed": a.ID})
}

// readJSON reads a small JSON request body into v, answering 400 on failure.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "request too large")
		return false
	}
	if err := decodeJSON(body, v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}
