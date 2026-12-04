package engine

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCheckRelPathRejectsUnsafe(t *testing.T) {
	for _, p := range []string{"", "/etc/passwd", "../x", "a/../../x", "a/./b", `a\b`, "C:/x", "c:x", "a//b", ".", "..", "x\x00y"} {
		if checkRelPath(p) == nil {
			t.Errorf("%q accepted", p)
		}
	}
	for _, p := range []string{"Dockerfile", ".github/workflows/ci.yml", ".secureflow/lock"} {
		if err := checkRelPath(p); err != nil {
			t.Errorf("%q rejected: %v", p, err)
		}
	}
}

func TestSafeJoinBlocksSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs extra privileges on Windows")
	}
	root, outside := t.TempDir(), t.TempDir()

	// Directory symlink pointing outside the repo.
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := SafeJoin(root, "link/evil.yml"); !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("dir symlink escape: got %v", err)
	}
	// Target file is a symlink to a file outside.
	victim := filepath.Join(outside, "victim")
	os.WriteFile(victim, []byte("keep"), 0o644)
	if err := os.Symlink(victim, filepath.Join(root, "file.yml")); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteFiles(root, []File{{Path: "file.yml", Content: []byte("x")}}); !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("file symlink: got %v", err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatal("file outside the repo was modified")
	}
}

func TestWriteFilesRespectsSeed(t *testing.T) {
	root := t.TempDir()
	files := []File{{Path: "a/managed.yml", Content: []byte("v1\n")}, {Path: "a/seed.yml", Content: []byte("v1\n"), Seed: true}}
	if _, err := WriteFiles(root, files); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "a", "seed.yml"), []byte("user edit\n"), 0o644)
	files[0].Content, files[1].Content = []byte("v2\n"), []byte("v2\n")
	if _, err := WriteFiles(root, files); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a", "managed.yml")); string(b) != "v2\n" {
		t.Errorf("managed file not updated: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a", "seed.yml")); string(b) != "user edit\n" {
		t.Errorf("seed file overwritten: %q", b)
	}
}

func TestCompareStatuses(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "same"), []byte("x\r\n"), 0o644) // CRLF on disk still counts as unchanged
	os.WriteFile(filepath.Join(root, "old"), []byte("old\n"), 0o644)
	os.WriteFile(filepath.Join(root, "seed"), []byte("mine\n"), 0o644)
	ch, err := Compare(root, []File{
		{Path: "new", Content: []byte("n\n")},
		{Path: "same", Content: []byte("x\n")},
		{Path: "old", Content: []byte("new\n")},
		{Path: "seed", Content: []byte("tmpl\n"), Seed: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{Create, Unchanged, Update, KeepSeed}
	for i, c := range ch {
		if c.Status != want[i] {
			t.Errorf("%s: %s, want %s", c.Path, c.Status, want[i])
		}
	}
}
