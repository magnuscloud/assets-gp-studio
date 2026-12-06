package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/engine/assess"
)

// Assess summaries (docs/design/ui-redesign.md, open question 2): the module
// pages show each repository's last level, score, coverage and time across
// runs. Only those numbers are kept, keyed by folder, in one file in the
// user's cache folder; never anything in a repository, and no findings or
// file contents.

type summaryStore struct {
	mu   sync.Mutex
	file string // "" = keep nothing
}

// UseSummaries turns on remembering Assess summaries in file.
func (s *Server) UseSummaries(file string) { s.summaries.file = file }

func (st *summaryStore) load() map[string]engine.AssessSummary {
	out := map[string]engine.AssessSummary{}
	if st.file == "" {
		return out
	}
	if b, err := os.ReadFile(st.file); err == nil {
		_ = json.Unmarshal(b, &out) // a damaged file starts afresh
	}
	return out
}

// remember records rep's numbers for dir. Errors are ignored: the cache is a
// convenience, and Assess must not fail because of it.
func (st *summaryStore) remember(dir string, rep *assess.Report) {
	if st.file == "" {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	all := st.load()
	all[dir] = engine.AssessSummary{Level: rep.Level, LevelTitle: rep.LevelTitle, Score: rep.Score, Coverage: rep.Coverage, At: time.Now().UTC().Truncate(time.Second)}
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

// lookup returns the summary for dir, if any.
func (st *summaryStore) lookup(all map[string]engine.AssessSummary, dir string) *engine.AssessSummary {
	if v, ok := all[dir]; ok {
		return &v
	}
	return nil
}
