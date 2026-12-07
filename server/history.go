package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/engine/assess"
)

// Run history (docs/design/ui-redesign.md section 12): the Assess, Modernize
// and Migrate pages list past runs. Like the Assess summaries, it lives in
// one file in the user's cache folder, never in a repository, and holds
// names, numbers, control ids and file paths only: no findings text, file
// contents or diffs.

// maxHistory caps the file; the oldest runs are dropped first.
const maxHistory = 500

// HistoryEntry is one run of a module on one folder.
type HistoryEntry struct {
	Module string    `json:"module"` // assess | modernize | migrate
	Repo   string    `json:"repo"`   // the id the run used (ids of added folders are not reused)
	Name   string    `json:"name"`   // folder name, or the sample's title
	Dir    string    `json:"dir"`
	At     time.Time `json:"at"`
	// Repeats counts later Assess runs with the same result, merged into
	// this entry (At is the last of them, First the first).
	Repeats int        `json:"repeats,omitempty"`
	First   *time.Time `json:"first,omitempty"`
	CI      []string   `json:"ci,omitempty"` // CI systems before the run: titles (assess, modernize) or ci.system ids (migrate)
	To      string     `json:"to,omitempty"` // migrate: the new CI system
	// Scores: Assess has only ScoreAfter (the score found). Modernize's
	// ScoreAfter is a fresh Assess after writing; Migrate's is the plan's
	// expected score for the new pipeline.
	ScoreBefore *int     `json:"score_before,omitempty"`
	ScoreAfter  int      `json:"score_after"`
	Level       int      `json:"level"`
	LevelTitle  string   `json:"level_title"`
	Coverage    int      `json:"coverage"`
	Failing     int      `json:"failing,omitempty"` // assess: controls that failed
	Fixes       []string `json:"fixes,omitempty"`   // modernize: control ids fixed
	Files       []string `json:"files,omitempty"`   // files written
	Kept        []string `json:"kept,omitempty"`    // files edited by hand and kept
}

type historyStore struct {
	mu   sync.Mutex
	file string // "" = keep nothing
}

// UseHistory turns on keeping the run history in file.
func (s *Server) UseHistory(file string) { s.history.file = file }

func (st *historyStore) load() []HistoryEntry {
	var out []HistoryEntry
	if st.file == "" {
		return out
	}
	if b, err := os.ReadFile(st.file); err == nil {
		_ = json.Unmarshal(b, &out) // a damaged file starts afresh
	}
	return out
}

// add appends e. Assess runs that repeat the last Assess result for the
// same folder are merged into it, so opening a page does not fill the
// history. Errors are ignored: the history must not make a run fail.
func (st *historyStore) add(e HistoryEntry) {
	if st.file == "" {
		return
	}
	e.At = time.Now().UTC().Truncate(time.Second)
	st.mu.Lock()
	defer st.mu.Unlock()
	all := st.load()
	if e.Module == "assess" {
		for i := len(all) - 1; i >= 0; i-- {
			p := &all[i]
			if p.Dir != e.Dir {
				continue
			}
			if p.Module == "assess" && p.ScoreAfter == e.ScoreAfter && p.Level == e.Level && p.Coverage == e.Coverage && p.Failing == e.Failing {
				if p.First == nil {
					first := p.At
					p.First = &first
				}
				p.At, p.Repeats = e.At, p.Repeats+1
				st.save(all)
				return
			}
			break // a newer run of another module, or a different result
		}
	}
	all = append(all, e)
	if len(all) > maxHistory {
		all = all[len(all)-maxHistory:]
	}
	st.save(all)
}

func (st *historyStore) save(all []HistoryEntry) {
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(st.file), 0o700); err != nil {
		return
	}
	tmp := st.file + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, st.file)
	}
}

// runName is how the history names a folder: a sample's title, else the
// folder's name.
func (s *Server) runName(id, dir string) string {
	if d, ok := strings.CutPrefix(id, "demo:"); ok {
		if demos, err := s.cat.Demos(); err == nil {
			for _, x := range demos {
				if x.ID == d {
					return x.Title
				}
			}
		}
	}
	return filepath.Base(dir)
}

// platformTitles names the CI systems Assess found ("GitHub Actions").
func platformTitles(rep *assess.Report) []string {
	var out []string
	for _, p := range rep.Platforms {
		out = append(out, p.Title)
	}
	return out
}

func failing(rep *assess.Report) int {
	n := 0
	for _, f := range rep.Findings {
		if f.Result == assess.Fail {
			n++
		}
	}
	return n
}

// assessEntry is the history entry for a standard Assess run.
func (s *Server) assessEntry(id, dir string, rep *assess.Report) HistoryEntry {
	return HistoryEntry{Module: "assess", Repo: id, Name: s.runName(id, dir), Dir: dir, CI: platformTitles(rep),
		ScoreAfter: rep.Score, Level: rep.Level, LevelTitle: rep.LevelTitle, Coverage: rep.Coverage, Failing: failing(rep)}
}

// modernizeEntry records an applied change set; after is a fresh Assess of
// the folder (nil if it failed).
func (s *Server) modernizeEntry(id, dir string, before *assess.Report, cs *engine.ChangeSet, written []string, after *assess.Report) HistoryEntry {
	e := HistoryEntry{Module: "modernize", Repo: id, Name: s.runName(id, dir), Dir: dir, CI: platformTitles(before),
		ScoreBefore: &before.Score, ScoreAfter: before.Score, Level: before.Level, LevelTitle: before.LevelTitle, Coverage: before.Coverage, Files: written}
	if after != nil {
		e.ScoreAfter, e.Level, e.LevelTitle, e.Coverage = after.Score, after.Level, after.LevelTitle, after.Coverage
	}
	seen := map[string]bool{}
	for _, f := range cs.Files {
		for _, x := range f.Fixes {
			if !seen[x.Control] {
				seen[x.Control] = true
				e.Fixes = append(e.Fixes, x.Control)
			}
		}
	}
	sort.Strings(e.Fixes)
	return e
}

// migrateEntry records an applied migration plan.
func (s *Server) migrateEntry(id, dir string, pl *engine.MigratePlan, a engine.Applied) HistoryEntry {
	before := pl.ScoreBefore
	title := ""
	if pl.LevelAfter >= 0 && pl.LevelAfter < len(assess.LevelTitles) {
		title = assess.LevelTitles[pl.LevelAfter]
	}
	return HistoryEntry{Module: "migrate", Repo: id, Name: s.runName(id, dir), Dir: dir, CI: pl.From, To: pl.To,
		ScoreBefore: &before, ScoreAfter: pl.ScoreAfter, Level: pl.LevelAfter, LevelTitle: title, Coverage: pl.Coverage,
		Files: a.Written, Kept: a.Kept}
}

// historyList answers GET /api/history?module=assess|modernize|migrate,
// newest first.
func (s *Server) historyList(w http.ResponseWriter, r *http.Request) {
	m := r.URL.Query().Get("module")
	if m != "" && m != "assess" && m != "modernize" && m != "migrate" {
		writeErr(w, http.StatusBadRequest, "unknown module")
		return
	}
	all := s.history.load()
	out := []HistoryEntry{}
	for i := len(all) - 1; i >= 0; i-- {
		if m == "" || all[i].Module == m {
			out = append(out, all[i])
		}
	}
	writeJSON(w, http.StatusOK, out)
}
