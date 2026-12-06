package engine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestCheckRelPathRejectsUnsafe(t *testing.T) {
	for _, p := range []string{"", "/etc/passwd", "../x", "a/../../x", "a/./b", `a\b`, "C:/x", "c:x", "a//b", ".", "..", "x\x00y"} {
		if checkRelPath(p) == nil {
			t.Errorf("%q accepted", p)
		}
	}
	for _, p := range []string{"Dockerfile", ".github/workflows/ci.yml", ".gpstudio/lock"} {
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
	os.WriteFile(filepath.Join(root, "theirs"), []byte("not ours\n"), 0o644)
	os.WriteFile(filepath.Join(root, "seed"), []byte("mine\n"), 0o644)
	writeLock(t, root, map[string]string{"old": sha([]byte("old\n"))})
	ch, err := Compare(root, []File{
		{Path: "new", Content: []byte("n\n")},
		{Path: "same", Content: []byte("x\n")},
		{Path: "old", Content: []byte("new\n")},
		{Path: "theirs", Content: []byte("tmpl\n")}, // on disk, but not written by the tool
		{Path: "seed", Content: []byte("tmpl\n"), Seed: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{Create, Unchanged, Update, Edited, KeepSeed}
	for i, c := range ch {
		if c.Status != want[i] {
			t.Errorf("%s: %s, want %s", c.Path, c.Status, want[i])
		}
	}
}

func writeLock(t *testing.T, root string, files map[string]string) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"files": files})
	os.MkdirAll(filepath.Join(root, filepath.Dir(LockPath)), 0o755)
	if err := os.WriteFile(filepath.Join(root, LockPath), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// Apply uses the last run's lock: untouched files no longer generated are
// removed (with folders left empty), edited ones are kept, and hand edits to
// generated files survive unless overwriting is asked for.
func TestApplyUsesLock(t *testing.T) {
	root := t.TempDir()
	put := func(p, c string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755)
		os.WriteFile(filepath.Join(root, p), []byte(c), 0o644)
	}
	put("keep.yml", "v1\n")
	put("handedit.yml", "v1 plus a hand edit\n")
	put("gone/deep/old.sh", "old\n")
	put("gone/deep/edited.sh", "old, edited\n")
	put("dropped/only.sh", "x\n")
	writeLock(t, root, map[string]string{
		"keep.yml": sha([]byte("v1\n")), "handedit.yml": sha([]byte("v1\n")),
		"gone/deep/old.sh": sha([]byte("old\n")), "gone/deep/edited.sh": sha([]byte("old\n")),
		"dropped/only.sh": sha([]byte("x\n")), "../escape": "x",
	})
	files := []File{{Path: "keep.yml", Content: []byte("v2\n")}, {Path: "handedit.yml", Content: []byte("v2\n")}}

	if _, err := Apply(root, files, false); err == nil {
		t.Fatal("lock with an unsafe path accepted")
	}
	writeLock(t, root, map[string]string{
		"keep.yml": sha([]byte("v1\n")), "handedit.yml": sha([]byte("v1\n")),
		"gone/deep/old.sh": sha([]byte("old\n")), "gone/deep/edited.sh": sha([]byte("old\n")),
		"dropped/only.sh": sha([]byte("x\n")),
	})
	ch, err := Compare(root, files)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range ch {
		got[c.Path] = c.Status
	}
	want := map[string]string{"keep.yml": Update, "handedit.yml": Edited, "dropped/only.sh": Remove,
		"gone/deep/edited.sh": Stale, "gone/deep/old.sh": Remove}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("statuses %v, want %v", got, want)
	}

	a, err := Apply(root, files, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a.Written, []string{"keep.yml"}) ||
		!reflect.DeepEqual(a.Removed, []string{"dropped/only.sh", "gone/deep/old.sh"}) ||
		!reflect.DeepEqual(a.Kept, []string{"handedit.yml", "gone/deep/edited.sh"}) {
		t.Fatalf("applied %+v", a)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "handedit.yml")); string(b) != "v1 plus a hand edit\n" {
		t.Errorf("hand edit overwritten: %q", b)
	}
	if _, err := os.Stat(filepath.Join(root, "dropped")); !os.IsNotExist(err) {
		t.Errorf("empty folder left behind: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "gone/deep/edited.sh")); err != nil {
		t.Errorf("edited stale file removed: %v", err)
	}

	if a, err = Apply(root, files, true); err != nil || !reflect.DeepEqual(a.Written, []string{"handedit.yml"}) {
		t.Fatalf("overwrite: %+v, %v", a, err)
	}
}

func TestReleaseRefPattern(t *testing.T) {
	re := regexp.MustCompile(releaseRefPattern("eu-central-1", "ledger/api"))
	d := strings.Repeat("a", 64)
	ok := "123456789012.dkr.ecr.eu-central-1.amazonaws.com/ledger/api@sha256:" + d
	if !re.MatchString(ok) {
		t.Errorf("%s refused", ok)
	}
	for _, bad := range []string{
		"evil.example/123456789012.dkr.ecr.eu-central-1.amazonaws.com/ledger/api@sha256:" + d,
		"123456789012.dkr.ecr.eu-central-1.amazonaws.com.evil.example/ledger/api@sha256:" + d,
		"123456789012.dkr.ecr.us-east-1.amazonaws.com/ledger/api@sha256:" + d,
		"123456789012xdkrxecr.eu-central-1.amazonaws.com/ledger/api@sha256:" + d,
		"123456789012.dkr.ecr.eu-central-1.amazonaws.com/ledger/api-candidate@sha256:" + d,
		"123456789012.dkr.ecr.eu-central-1.amazonaws.com/ledger/api:latest",
	} {
		if re.MatchString(bad) {
			t.Errorf("%s accepted", bad)
		}
	}
}
