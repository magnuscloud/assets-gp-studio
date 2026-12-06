package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/pmezard/go-difflib/difflib"
)

// Change statuses for a planned file.
const (
	Create    = "create"
	Update    = "update"
	Unchanged = "unchanged"
	KeepSeed  = "keep" // seed file already exists; left as the user has it
	// Edited: a generated file that was changed outside the tool since it
	// was last written (or that the tool did not write), and that the new
	// version would replace. Kept unless the caller asks to overwrite it.
	Edited = "edited"
	// Remove: a file the last run generated that is no longer generated
	// (for example its module was turned off) and is unchanged since. It is
	// deleted on apply.
	Remove = "remove"
	// Stale: no longer generated, but edited since the last run, so it is
	// left in place for the team to delete or keep.
	Stale = "stale"
)

// Change is the effect a generated file would have on the repo.
type Change struct {
	Path   string
	Status string
	Diff   string // unified diff for creates, updates, edited files and removals
}

// Pending reports whether applying writes or deletes this file. Edited
// files count only when they are to be overwritten.
func (c Change) Pending(overwriteEdited bool) bool {
	switch c.Status {
	case Create, Update, Remove:
		return true
	case Edited:
		return overwriteEdited
	}
	return false
}

// Lock is what the lock file of the last run records.
type Lock struct {
	Generator   string            `json:"generator"`
	TemplateSet string            `json:"template_set"`
	Modules     map[string]string `json:"modules"` // section: id@version
	Files       map[string]string `json:"files"`   // generated (non-seed) file: sha256
}

// ReadLock reads the lock file the last run wrote under root. ok is false
// when there is none, for example before the first apply.
func ReadLock(root string) (lock *Lock, ok bool, err error) {
	b, err := readFirst(root, LockPath, legacyLockPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	lock = &Lock{}
	if err := json.Unmarshal(b, lock); err != nil {
		return nil, false, fmt.Errorf("%s: %w", LockPath, err)
	}
	return lock, true, nil
}

// previousLock returns the generated files and hashes the last run recorded.
func previousLock(root string) (files map[string]string, ok bool, err error) {
	lock, ok, err := ReadLock(root)
	if !ok {
		return nil, ok, err
	}
	return lock.Files, true, nil
}

// alwaysWritten are the files the tool owns outright: the settings file
// (also saved from the UI) and the lock file. They are never "edited".
func alwaysWritten(p string) bool { return p == ConfigFileName || p == LockPath }

// Compare compares generated files with what is on disk under root, using
// the lock file of the last run to tell hand edits from older generated
// versions. It returns one change per file, in order, followed by the
// files the last run generated that are no longer generated (Remove or
// Stale), sorted by path.
func Compare(root string, files []File) ([]Change, error) {
	var out []Change
	if _, err := os.Stat(root); os.IsNotExist(err) {
		// Output directory not created yet: every file is new.
		for _, f := range files {
			if err := checkRelPath(f.Path); err != nil {
				return nil, err
			}
			out = append(out, Change{f.Path, Create, unified(f.Path, nil, f.Content)})
		}
		return out, nil
	}
	lock, _, err := previousLock(root)
	if err != nil {
		return nil, err
	}
	generated := map[string]bool{}
	for _, f := range files {
		generated[f.Path] = true
		dst, err := SafeJoin(root, f.Path)
		if err != nil {
			return nil, err
		}
		old, err := os.ReadFile(dst)
		switch {
		case os.IsNotExist(err):
			out = append(out, Change{f.Path, Create, unified(f.Path, nil, f.Content)})
		case err != nil:
			return nil, err
		case f.Seed:
			out = append(out, Change{Path: f.Path, Status: KeepSeed})
		case bytes.Equal(normalize(string(old)), f.Content):
			out = append(out, Change{Path: f.Path, Status: Unchanged})
		case alwaysWritten(f.Path) || lock[f.Path] == sha(normalize(string(old))):
			// As the last run wrote it: a plain update.
			out = append(out, Change{f.Path, Update, unified(f.Path, old, f.Content)})
		default:
			// Changed since the last run, or not written by this tool.
			out = append(out, Change{f.Path, Edited, unified(f.Path, old, f.Content)})
		}
	}

	var gone []string
	for p := range lock {
		if !generated[p] && !alwaysWritten(p) {
			gone = append(gone, p)
		}
	}
	sort.Strings(gone)
	for _, p := range gone {
		dst, err := SafeJoin(root, p)
		if err != nil {
			return nil, fmt.Errorf("%s lists %w", LockPath, err)
		}
		fi, err := os.Lstat(dst)
		if os.IsNotExist(err) {
			continue // already deleted
		}
		if err != nil {
			return nil, err
		}
		if !fi.Mode().IsRegular() {
			continue // not a file the tool wrote; leave it
		}
		old, err := os.ReadFile(dst)
		if err != nil {
			return nil, err
		}
		status := Stale
		if lock[p] == sha(normalize(string(old))) {
			status = Remove
		}
		out = append(out, Change{p, status, unified(p, old, nil)})
	}
	return out, nil
}

func unified(name string, a, b []byte) string {
	from, to := "a/"+name, "b/"+name
	if a == nil {
		from = "/dev/null"
	}
	if b == nil {
		to = "/dev/null"
	}
	var al, bl []string
	if a != nil {
		al = difflib.SplitLines(strings.ReplaceAll(string(a), "\r\n", "\n"))
	}
	if b != nil {
		bl = difflib.SplitLines(string(b))
	}
	d := difflib.UnifiedDiff{A: al, B: bl, FromFile: from, ToFile: to, Context: 3}
	s, _ := difflib.GetUnifiedDiffString(d)
	return s
}
