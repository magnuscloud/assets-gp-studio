package engine

import (
	"bytes"
	"os"
	"strings"

	"github.com/pmezard/go-difflib/difflib"
)

// Change statuses for a planned file.
const (
	Create    = "create"
	Update    = "update"
	Unchanged = "unchanged"
	KeepSeed  = "keep" // seed file already exists; left as the user has it
)

// Change is the effect a generated file would have on the repo.
type Change struct {
	Path   string
	Status string
	Diff   string // unified diff for updates and creates
}

// Compare compares generated files with what is on disk under root.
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
	for _, f := range files {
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
		default:
			out = append(out, Change{f.Path, Update, unified(f.Path, old, f.Content)})
		}
	}
	return out, nil
}

func unified(name string, a, b []byte) string {
	from := "a/" + name
	if a == nil {
		from = "/dev/null"
	}
	var al []string
	if a != nil {
		al = difflib.SplitLines(strings.ReplaceAll(string(a), "\r\n", "\n"))
	}
	d := difflib.UnifiedDiff{
		A: al, B: difflib.SplitLines(string(b)),
		FromFile: from, ToFile: "b/" + name, Context: 3,
	}
	s, _ := difflib.GetUnifiedDiffString(d)
	return s
}
