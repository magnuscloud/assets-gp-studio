package assess

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Reader turns one CI platform's files into the observed model. Each
// platform's reader lives in its own package and registers itself; the
// readers package imports them all.
type Reader interface {
	// Platform is the reader's id, e.g. "github-actions".
	Platform() string
	// Title is the platform's display name.
	Title() string
	// Files lists the entry files the reader owns; none means the platform
	// is not used in this repository.
	Files(repo *Repository) []string
	// Read adds the platform's pipelines (and the files, unresolved and
	// opaque references it found) to o.
	Read(repo *Repository, files []string, o *Observed) error
}

var (
	regMu   sync.Mutex
	readers = map[string]Reader{}
)

// Register adds a reader. It panics on a duplicate platform id.
func Register(r Reader) {
	regMu.Lock()
	defer regMu.Unlock()
	if _, dup := readers[r.Platform()]; dup {
		panic("assess: reader registered twice: " + r.Platform())
	}
	readers[r.Platform()] = r
}

// Readers lists the registered readers by platform id.
func Readers() []Reader {
	regMu.Lock()
	defer regMu.Unlock()
	var out []Reader
	for _, r := range readers {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Platform() < out[j].Platform() })
	return out
}

// MaxFileSize is the largest file Assess reads; larger ones are skipped.
const MaxFileSize = 2 << 20

// Repository gives read-only access to a repository folder. Paths are
// slash-separated and relative; symbolic links are never followed, so
// nothing outside the folder is read.
type Repository struct {
	root string
	once sync.Once
	list []string
}

// OpenRepository opens dir for reading.
func OpenRepository(dir string) (*Repository, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(abs)
	if err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", dir)
	}
	return &Repository{root: abs}, nil
}

// Root is the repository's absolute path.
func (r *Repository) Root() string { return r.root }

var errOutside = errors.New("path leaves the repository or passes through a link")

// clean checks rel and returns it cleaned.
func clean(rel string) (string, error) {
	rel = strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(rel, "\\", "/")), "/")
	if rel == "" || rel == "." {
		return "", errOutside
	}
	return rel, nil
}

// ReadFile reads a regular file. Links (anywhere on the path), files over
// MaxFileSize and anything outside the repository are refused.
func (r *Repository) ReadFile(rel string) ([]byte, error) {
	rel, err := clean(rel)
	if err != nil {
		return nil, err
	}
	p := r.root
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		p = filepath.Join(p, part)
		fi, err := os.Lstat(p)
		if err != nil {
			return nil, err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return nil, errOutside
		}
		if i == len(parts)-1 {
			if !fi.Mode().IsRegular() {
				return nil, fmt.Errorf("%s is not a regular file", rel)
			}
			if fi.Size() > MaxFileSize {
				return nil, fmt.Errorf("%s is larger than %d bytes", rel, MaxFileSize)
			}
		}
	}
	return os.ReadFile(p)
}

// Exists reports whether rel is a regular file Assess may read.
func (r *Repository) Exists(rel string) bool {
	_, err := r.ReadFile(rel)
	return err == nil
}

// skipDirs are folders never walked: version control, dependencies, builds,
// and GP Studio's own output folder.
var skipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "target": true, "build": true,
	"dist": true, ".venv": true, "venv": true, "__pycache__": true, ".terraform": true,
	"output": true, ".idea": true, ".gradle": true, "bin": true, "obj": true,
}

// maxFiles bounds the walk of a very large repository.
const maxFiles = 20000

// Files lists the repository's regular files (no links, no skipped folders),
// sorted, at most maxFiles.
func (r *Repository) Files() []string {
	r.once.Do(func() {
		_ = filepath.WalkDir(r.root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if len(r.list) >= maxFiles {
				return fs.SkipAll
			}
			if d.IsDir() {
				if p != r.root && skipDirs[d.Name()] {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			rel, err := filepath.Rel(r.root, p)
			if err == nil {
				r.list = append(r.list, filepath.ToSlash(rel))
			}
			return nil
		})
		sort.Strings(r.list)
	})
	return r.list
}

// Glob lists the repository's files whose path matches pattern (path.Match).
func (r *Repository) Glob(pattern string) []string {
	var out []string
	for _, f := range r.Files() {
		if ok, _ := path.Match(pattern, f); ok {
			out = append(out, f)
		}
	}
	return out
}
