package server

import (
	"net/http"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// The one apply path for every module in the UI. Generate, Modernize and
// Migrate each build their own files, but every write goes through the same
// two steps here: applyGate (the person approved, the folder may be written,
// the preview is still current), then applying, which runs the engine's
// write (engine.WriteFiles underneath: SafeJoin, no symlinks, hand-edit
// protection) one at a time, so two applies never interleave.

// applyRequestGate is what an apply request says about itself.
type applyRequestGate struct {
	Module   string // "modernize", "migrate": for the read-only hint
	Repo     string // the repository id; "" for Generate, whose target is its project folder
	Approved bool
	ID       string // the preview's id the person approved ("" when the module has none)
	Current  string // the id of the plan as it is now
	CLI      string // the command that applies it from a terminal, for read-only folders
}

// applyGate answers 400 when the person has not approved, 403 when the
// folder is read-only in the UI, and 409 when the files changed since the
// preview. It returns false when it answered.
func (s *Server) applyGate(w http.ResponseWriter, g applyRequestGate) bool {
	switch {
	case !g.Approved:
		writeErr(w, http.StatusBadRequest, "confirm the changes first (approved: true)")
		return false
	case g.Repo != "" && !s.writableFolder(g.Repo):
		writeErr(w, http.StatusForbidden, "this folder was added read-only; run `"+brand.Command+" "+g.CLI+"` to change it")
		return false
	case g.Current != "" && (g.ID == "" || g.ID != g.Current):
		writeErr(w, http.StatusConflict, "the files changed since the preview; preview again")
		return false
	}
	return true
}

// applying runs one module's write while no other apply runs.
func (s *Server) applying(write func() error) error {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	return write()
}
