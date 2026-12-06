package engine

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// checkRelPath rejects anything that is not a clean, relative, forward-slash
// path inside the repo (absolute paths, "..", drive letters, backslashes).
func checkRelPath(p string) error {
	if p == "" || strings.ContainsAny(p, "\\\x00") || strings.Contains(p, ":") {
		return fmt.Errorf("unsafe path %q", p)
	}
	if path.IsAbs(p) || path.Clean(p) != p || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return fmt.Errorf("unsafe path %q", p)
	}
	return nil
}

// ErrOutsideRoot is returned when a write would leave the repo directory.
var ErrOutsideRoot = errors.New("path escapes the repository directory")

// SafeJoin resolves rel inside root and refuses paths that escape it,
// including through symlinked directories or a symlink at the target.
func SafeJoin(root, rel string) (string, error) {
	if err := checkRelPath(rel); err != nil {
		return "", err
	}
	// Absolute first, then resolve: EvalSymlinks then treats the root exactly
	// as it treats the existing ancestor below (on Windows it also expands
	// 8.3 short names such as RUNNER~1, which must happen to both or neither).
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("repository directory: %w", err)
	}
	target := filepath.Join(realRoot, filepath.FromSlash(rel))

	// Walk up to the deepest existing ancestor and resolve its real location.
	existing := filepath.Dir(target)
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		existing = parent
	}
	realExisting, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", err
	}
	if !within(realRoot, realExisting) {
		return "", ErrOutsideRoot
	}
	if fi, err := os.Lstat(target); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%s: %w (target is a symlink)", rel, ErrOutsideRoot)
	}
	return target, nil
}

var projectDirRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

// ProjectDir returns root/<project name>, the default output folder for one
// project. The name is checked again here (the schema already restricts it)
// because it becomes a path element, and an existing folder must not be a
// symlink, so writes cannot be redirected out of root.
func ProjectDir(root string, r *Result) (string, error) {
	return ProjectDirFor(root, r.Pipeline.Project)
}

// ProjectDirFor is ProjectDir for a bare project name.
func ProjectDirFor(root, name string) (string, error) {
	if !projectDirRE.MatchString(name) {
		return "", fmt.Errorf("project name %q cannot be used as a folder name", name)
	}
	dir := filepath.Join(root, name)
	if fi, err := os.Lstat(dir); err == nil && (fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir()) {
		return "", fmt.Errorf("%s: %w (not a plain folder)", dir, ErrOutsideRoot)
	}
	return dir, nil
}

func within(root, p string) bool {
	r, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return r == "." || (r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)))
}

// WriteFiles writes generated files under root. Seed files that already
// exist are left alone. Each file is written to a temp file and renamed so a
// failure never leaves a half-written pipeline.
func WriteFiles(root string, files []File) ([]string, error) {
	var written []string
	if len(files) > 0 {
		if err := os.MkdirAll(root, 0o755); err != nil {
			return nil, fmt.Errorf("output directory: %w", err)
		}
	}
	for _, f := range files {
		dst, err := SafeJoin(root, f.Path)
		if err != nil {
			return written, err
		}
		if f.Seed {
			if _, err := os.Lstat(dst); err == nil {
				continue
			}
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return written, err
		}
		// Re-check after creating directories (a racing symlink would be caught here).
		if _, err := SafeJoin(root, f.Path); err != nil {
			return written, err
		}
		tmp, err := os.CreateTemp(filepath.Dir(dst), ".sf-*")
		if err != nil {
			return written, err
		}
		if _, err := tmp.Write(f.Content); err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
			return written, err
		}
		if err := tmp.Close(); err != nil {
			os.Remove(tmp.Name())
			return written, err
		}
		if err := os.Chmod(tmp.Name(), 0o644); err != nil {
			os.Remove(tmp.Name())
			return written, err
		}
		if err := os.Rename(tmp.Name(), dst); err != nil {
			os.Remove(tmp.Name())
			return written, err
		}
		written = append(written, f.Path)
	}
	return written, nil
}

// Apply writes only files that are new or changed and returns their paths.
// Unchanged files and existing user-owned (seed) files are not touched.
func Apply(root string, files []File) ([]string, error) {
	changes, err := Compare(root, files)
	if err != nil {
		return nil, err
	}
	var todo []File
	for i, c := range changes {
		if c.Status == Create || c.Status == Update {
			todo = append(todo, files[i])
		}
	}
	return WriteFiles(root, todo)
}
