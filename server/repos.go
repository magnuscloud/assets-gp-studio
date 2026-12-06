package server

import (
	"net/http"

	"github.com/magnuscloud/assets-gp-studio/engine"
)

// repos lists repositories with pipelines GP Studio did not generate, for the
// start page: those found in the folder the UI works in ("ws:<name>", or
// "dir" when started on one repository), then the folders named with
// --assess or --add ("repo:N"). Each id is the one /api/assess takes. The
// browser never sends a path. Read-only: it reads what detection reads.
func (s *Server) repos(w http.ResponseWriter, _ *http.Request) {
	found, err := engine.DiscoverRepos(s.dir, s.perProject)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]engine.Repo, 0, len(found)+len(s.assessRepos))
	for _, r := range found {
		r.ID = "dir"
		if s.perProject {
			r.ID = "ws:" + r.Name
		}
		out = append(out, r)
	}
	for _, a := range s.assessRepos {
		r, err := engine.DescribeRepo(a.Path)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		r.ID, r.Added = a.ID, true
		out = append(out, r)
	}
	writeJSON(w, http.StatusOK, out)
}
