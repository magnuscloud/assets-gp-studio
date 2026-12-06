package server

import (
	"io"
	"net/http"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	"github.com/magnuscloud/assets-gp-studio/internal/brand"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

// POST /api/migrate previews the move of one repository's pipeline to
// another CI system: job mapping, manual work, variables, the files with
// diffs and an id. POST /api/migrate/apply writes it, under the same rules
// as Modernize: approved, a matching id, and a writable folder.

type migrateRequest struct {
	Repo            string `json:"repo"`
	To              string `json:"to"`
	ID              string `json:"id,omitempty"`
	Approved        bool   `json:"approved,omitempty"`
	OverwriteEdited bool   `json:"overwrite_edited,omitempty"`
}

type migrateResponse struct {
	*engine.MigratePlan
	Writable bool     `json:"writable"`
	Written  []string `json:"written,omitempty"`
	Kept     []string `json:"kept,omitempty"`
}

func (s *Server) migratePlan(w http.ResponseWriter, r *http.Request) (*migrateRequest, string, *engine.MigratePlan, bool) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "request too large")
		return nil, "", nil, false
	}
	var req migrateRequest
	if err := decodeJSON(body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return nil, "", nil, false
	}
	dir, err := s.assessFolder(req.Repo)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return nil, "", nil, false
	}
	ac, err := assess.LoadCatalogue(templates.FS)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return nil, "", nil, false
	}
	ts, err := assess.LoadTools(templates.FS)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return nil, "", nil, false
	}
	rep, err := assess.Assess(dir, ac, ts, assess.Options{})
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return nil, "", nil, false
	}
	pl, err := s.cat.Migrate(dir, rep, ac, ts, req.To)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return nil, "", nil, false
	}
	return &req, dir, pl, true
}

func (s *Server) migrate(w http.ResponseWriter, r *http.Request) {
	req, _, pl, ok := s.migratePlan(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, migrateResponse{MigratePlan: pl, Writable: s.writableFolder(req.Repo)})
}

func (s *Server) migrateApply(w http.ResponseWriter, r *http.Request) {
	req, dir, pl, ok := s.migratePlan(w, r)
	if !ok {
		return
	}
	switch {
	case !req.Approved:
		writeErr(w, http.StatusBadRequest, "confirm the changes first (approved: true)")
		return
	case !s.writableFolder(req.Repo):
		writeErr(w, http.StatusForbidden, "this folder was added read-only; run `"+brand.Command+" migrate --dir <folder> --to "+pl.To+" --apply` to change it")
		return
	case req.ID == "" || req.ID != pl.ID:
		writeErr(w, http.StatusConflict, "the files changed since the preview; preview again")
		return
	}
	a, err := engine.ApplyMigration(dir, pl, req.OverwriteEdited)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, migrateResponse{MigratePlan: pl, Writable: true, Written: a.Written, Kept: a.Kept})
}
