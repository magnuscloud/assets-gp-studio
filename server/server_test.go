package server

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

const goodConfig = `{"config":{"project":{"name":"demo-app"},"ci":{"system":"github-actions","repository":"example-org/demo-app"},"language":{"id":"node"},"cloud":{"provider":"aws","region":"ap-south-1"}}}`

func newTestServer(t *testing.T, dir string) (*Server, http.Handler) {
	t.Helper()
	cat, err := engine.LoadCatalog(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	web := fstest.MapFS{"index.html": {Data: []byte("<html>ui</html>")}}
	s, err := New(cat, dir, web)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := s.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return s, s.Handler()
}

type reqOpt func(*http.Request)

func withToken(tok string) reqOpt { return func(r *http.Request) { r.Header.Set(TokenHeader, tok) } }
func withHost(h string) reqOpt    { return func(r *http.Request) { r.Host = h } }
func withHeader(k, v string) reqOpt {
	return func(r *http.Request) { r.Header.Set(k, v) }
}

func do(h http.Handler, s *Server, method, path, body string, opts ...reqOpt) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "127.0.0.1:" + itoa(s.port)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func TestListensOnLoopbackOnly(t *testing.T) {
	s, _ := newTestServer(t, t.TempDir())
	if !strings.HasPrefix(s.URL(), "http://127.0.0.1:") {
		t.Fatalf("URL %s", s.URL())
	}
	ln, err := s.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if ip := ln.Addr().(*net.TCPAddr).IP; !ip.IsLoopback() {
		t.Fatalf("bound to %s", ip)
	}
}

func TestTokenRequired(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	if w := do(h, s, "GET", "/api/info", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", w.Code)
	}
	if w := do(h, s, "GET", "/api/info", "", withToken("0000")); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", w.Code)
	}
	if w := do(h, s, "GET", "/api/info", "", withToken(s.Token())); w.Code != http.StatusOK {
		t.Fatalf("right token: %d %s", w.Code, w.Body)
	}
	var info infoResponse
	if err := json.Unmarshal(do(h, s, "GET", "/api/info", "", withToken(s.Token())).Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if len(info.Available) == 0 || len(info.Available[0].Modules) == 0 {
		t.Fatalf("info should list the catalog's modules, got %+v", info.Available)
	}
	if len(info.Features) == 0 || len(info.Tips) == 0 || len(info.Steps) == 0 || len(info.ComingNext) == 0 {
		t.Fatal("info should list the catalog's feature cards, tips, steps and roadmap")
	}
	if info.Controls == nil || len(info.Controls.Controls) < 30 || len(info.Controls.Categories) == 0 || info.Controls.Levels[3] == "" {
		t.Fatalf("info should carry the assess control catalogue for Settings, got %+v", info.Controls)
	}
	if len(s.Token()) != 64 {
		t.Fatalf("token should be 32 random bytes, got %d hex chars", len(s.Token()))
	}
}

func TestDNSRebindingBlocked(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	for _, host := range []string{"evil.example:" + itoa(s.port), "127.0.0.1:1", "0.0.0.0:" + itoa(s.port)} {
		if w := do(h, s, "GET", "/", "", withHost(host)); w.Code != http.StatusForbidden {
			t.Errorf("host %s: %d", host, w.Code)
		}
	}
	if w := do(h, s, "GET", "/", "", withHost("localhost:"+itoa(s.port))); w.Code != http.StatusOK {
		t.Errorf("localhost: %d", w.Code)
	}
}

func TestCrossOriginRefused(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	w := do(h, s, "POST", "/api/preview", goodConfig, withToken(s.Token()), withHeader("Origin", "https://evil.example"))
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin: %d", w.Code)
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("CORS header must never be sent")
	}
}

func TestJSONRequired(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	w := do(h, s, "POST", "/api/preview", goodConfig, withToken(s.Token()), withHeader("Content-Type", "text/plain"))
	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain: %d", w.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	w := do(h, s, "GET", "/", "")
	for _, k := range []string{"Content-Security-Policy", "X-Frame-Options", "X-Content-Type-Options", "Referrer-Policy"} {
		if w.Header().Get(k) == "" {
			t.Errorf("missing %s", k)
		}
	}
}

func TestPreviewReportsProblems(t *testing.T) {
	s, h := newTestServer(t, t.TempDir())
	bad := strings.Replace(goodConfig, `"region":"ap-south-1"`, `"region":"mars-1"`, 1)
	w := do(h, s, "POST", "/api/preview", bad, withToken(s.Token()))
	var p previewResponse
	json.Unmarshal(w.Body.Bytes(), &p)
	if w.Code != 200 || p.OK || len(p.Problems) == 0 || p.Problems[0].Path != "cloud.region" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestApplyNeedsApprovalAndWritesInsideRepo(t *testing.T) {
	dir := t.TempDir()
	s, h := newTestServer(t, dir)
	if w := do(h, s, "POST", "/api/apply", goodConfig, withToken(s.Token())); w.Code != http.StatusBadRequest {
		t.Fatalf("apply without approval: %d", w.Code)
	}
	body := strings.TrimSuffix(goodConfig, "}") + `,"architecture_approved":true}`
	w := do(h, s, "POST", "/api/apply", body, withToken(s.Token()))
	var r applyResponse
	json.Unmarshal(w.Body.Bytes(), &r)
	if w.Code != 200 || !r.OK || len(r.Written) == 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, p := range append(r.Written, "gpstudio.yaml") {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p))); err != nil {
			t.Errorf("%s not written: %v", p, err)
		}
	}
	// Second apply changes nothing.
	w = do(h, s, "POST", "/api/apply", body, withToken(s.Token()))
	json.Unmarshal(w.Body.Bytes(), &r)
	if len(r.Written) != 0 {
		t.Fatalf("second apply rewrote %v", r.Written)
	}
}

// Per-project mode writes into dir/<project name>, and refuses a project
// folder that is a symlink to somewhere else.
func TestApplyPerProject(t *testing.T) {
	dir := t.TempDir()
	s, h := newTestServer(t, dir)
	s.WritePerProject()
	body := strings.TrimSuffix(goodConfig, "}") + `,"architecture_approved":true}`
	w := do(h, s, "POST", "/api/apply", body, withToken(s.Token()))
	var r applyResponse
	json.Unmarshal(w.Body.Bytes(), &r)
	if w.Code != 200 || !r.OK || r.Dir != filepath.Join(dir, "demo-app") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "demo-app", ".github", "workflows", "gpstudio-ci.yml")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".github")); !os.IsNotExist(err) {
		t.Fatal("files written outside the project folder")
	}

	if runtime.GOOS == "windows" {
		return
	}
	dir2, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir2, "demo-app")); err != nil {
		t.Fatal(err)
	}
	s2, h2 := newTestServer(t, dir2)
	s2.WritePerProject()
	for _, path := range []string{"/api/preview", "/api/apply"} {
		w = do(h2, s2, "POST", path, body, withToken(s2.Token()))
		if strings.Contains(w.Body.String(), `"ok":true`) {
			t.Fatalf("%s: symlinked project folder accepted: %s", path, w.Body)
		}
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatal("file written through a symlinked project folder")
	}
}

func TestApplyRejectsTraversalAndSymlinks(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	s, h := newTestServer(t, dir)
	evil := strings.Replace(goodConfig, `"language":{"id":"node"}`, `"language":{"id":"node"},"container":{"dockerfile":"../../escape"}`, 1)
	evil = strings.TrimSuffix(evil, "}") + `,"architecture_approved":true}`
	w := do(h, s, "POST", "/api/apply", evil, withToken(s.Token()))
	if strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("traversal accepted: %s", w.Body)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(dir)), "escape")); err == nil {
		t.Fatal("file written outside the repo")
	}
	if runtime.GOOS == "windows" {
		return
	}
	if err := os.Symlink(outside, filepath.Join(dir, ".github")); err != nil {
		t.Fatal(err)
	}
	ok := strings.TrimSuffix(goodConfig, "}") + `,"architecture_approved":true}`
	w = do(h, s, "POST", "/api/apply", ok, withToken(s.Token()))
	if w.Code == 200 && strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("symlink escape accepted: %s", w.Body)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatal("file written through symlink outside the repo")
	}
}

func TestSaveListLoadSettings(t *testing.T) {
	dir := t.TempDir()
	s, h := newTestServer(t, dir)
	s.WritePerProject()
	tok := withToken(s.Token())

	// Incomplete settings are saved; what is still missing is reported.
	partial := `{"config":{"project":{"name":"orders-api"},"cloud":{"provider":"aws"}}}`
	w := do(h, s, "POST", "/api/save", partial, tok)
	var sr saveResponse
	json.Unmarshal(w.Body.Bytes(), &sr)
	if w.Code != 200 || !sr.OK || len(sr.Problems) == 0 {
		t.Fatalf("save partial: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "orders-api", "gpstudio.yaml")); err != nil {
		t.Fatal(err)
	}

	// A complete config saves with no remaining problems.
	w = do(h, s, "POST", "/api/save", goodConfig, tok)
	json.Unmarshal(w.Body.Bytes(), &sr)
	if !sr.OK || len(sr.Problems) != 0 {
		t.Fatalf("save complete: %s", w.Body)
	}

	w = do(h, s, "GET", "/api/projects", "", tok)
	var pr projectsResponse
	json.Unmarshal(w.Body.Bytes(), &pr)
	if len(pr.Projects) != 2 || pr.Projects[0].Name != "demo-app" || pr.Projects[1].Name != "orders-api" {
		t.Fatalf("projects: %s", w.Body)
	}
	if !strings.Contains(pr.Projects[0].Summary, "GitHub Actions") || pr.Projects[0].Updated.IsZero() {
		t.Fatalf("project summary: %s", w.Body)
	}

	w = do(h, s, "POST", "/api/load", `{"name":"orders-api"}`, tok)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"orders-api"`) {
		t.Fatalf("load: %d %s", w.Code, w.Body)
	}
	if w := do(h, s, "POST", "/api/load", `{"name":"missing-app"}`, tok); w.Code != http.StatusNotFound {
		t.Fatalf("load missing: %d", w.Code)
	}
}

// withOriginal adds "original" (the name a project was opened under) to a
// request body built from a {"config":...} body.
func withOriginal(body, original string) string {
	return strings.TrimSuffix(body, "}") + `,"original":` + strconv.Quote(original) + `}`
}

func TestSaveNewProjectNeverOverwritesExisting(t *testing.T) {
	dir := t.TempDir()
	s, h := newTestServer(t, dir)
	s.WritePerProject()
	tok := withToken(s.Token())
	file := filepath.Join(dir, "demo-app", "gpstudio.yaml")

	// Creating the project (new: no original name) works once.
	if w := do(h, s, "POST", "/api/save", goodConfig, tok); !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("first save: %s", w.Body)
	}
	before, _ := os.ReadFile(file)

	// A second new project with the same name is refused on project.name.
	other := `{"config":{"project":{"name":"demo-app"},"cloud":{"provider":"gcp"}}}`
	for _, body := range []string{other, withOriginal(other, "")} {
		w := do(h, s, "POST", "/api/save", body, tok)
		var sr saveResponse
		json.Unmarshal(w.Body.Bytes(), &sr)
		if w.Code != 200 || sr.OK || len(sr.Problems) != 1 || sr.Problems[0].Path != "project.name" || !strings.Contains(sr.Problems[0].Message, "a project named demo-app already exists") {
			t.Fatalf("duplicate new project: %d %s", w.Code, w.Body)
		}
	}
	// So is renaming another project to that name.
	if w := do(h, s, "POST", "/api/save", withOriginal(other, "orders-api"), tok); strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("rename onto existing project accepted: %s", w.Body)
	}
	// And generating files for it.
	approved := strings.TrimSuffix(other, "}") + `,"architecture_approved":true}`
	if w := do(h, s, "POST", "/api/apply", approved, tok); strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("apply of duplicate new project accepted: %s", w.Body)
	}
	if after, _ := os.ReadFile(file); string(after) != string(before) {
		t.Fatal("existing project's settings were overwritten")
	}

	// The open project still saves and generates under its own name.
	changed := strings.Replace(goodConfig, "ap-south-1", "eu-west-1", 1)
	if w := do(h, s, "POST", "/api/save", withOriginal(changed, "demo-app"), tok); !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("save of open project: %s", w.Body)
	}
	if after, _ := os.ReadFile(file); !strings.Contains(string(after), "eu-west-1") {
		t.Fatalf("open project not saved: %s", after)
	}
	approved = strings.TrimSuffix(withOriginal(changed, "demo-app"), "}") + `,"architecture_approved":true}`
	if w := do(h, s, "POST", "/api/apply", approved, tok); !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("apply of open project: %s", w.Body)
	}

	// A project generated by an older version (lock file only) counts too.
	os.MkdirAll(filepath.Join(dir, "old-app", ".gpstudio"), 0o755)
	os.WriteFile(filepath.Join(dir, "old-app", ".gpstudio", "lock"), []byte(`{"modules":{}}`), 0o644)
	if w := do(h, s, "POST", "/api/save", `{"config":{"project":{"name":"old-app"}}}`, tok); strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("new project saved over an older project: %s", w.Body)
	}
	// A folder that holds no project is not in the way.
	os.MkdirAll(filepath.Join(dir, "empty-app"), 0o755)
	if w := do(h, s, "POST", "/api/save", `{"config":{"project":{"name":"empty-app"}}}`, tok); !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("save into empty folder: %s", w.Body)
	}
}

func TestSaveRejectsUnsafeNames(t *testing.T) {
	dir := t.TempDir()
	s, h := newTestServer(t, dir)
	s.WritePerProject()
	tok := withToken(s.Token())
	for _, name := range []string{"", "../escape", "Upper", "a/b", ".."} {
		body := `{"config":{"project":{"name":` + strconv.Quote(name) + `}}}`
		w := do(h, s, "POST", "/api/save", body, tok)
		if strings.Contains(w.Body.String(), `"ok":true`) {
			t.Errorf("save accepted name %q: %s", name, w.Body)
		}
		if w := do(h, s, "POST", "/api/load", `{"name":`+strconv.Quote(name)+`}`, tok); w.Code == 200 {
			t.Errorf("load accepted name %q", name)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape")); err == nil {
		t.Fatal("wrote outside the output folder")
	}
	if runtime.GOOS == "windows" {
		return
	}
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(dir, "linked-app"))
	w := do(h, s, "POST", "/api/save", `{"config":{"project":{"name":"linked-app"}}}`, tok)
	if strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("save through symlinked folder accepted: %s", w.Body)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatal("wrote through a symlinked project folder")
	}
	w = do(h, s, "GET", "/api/projects", "", tok)
	if strings.Contains(w.Body.String(), "linked-app") {
		t.Fatalf("symlinked folder listed: %s", w.Body)
	}
}

func TestStartingSettings(t *testing.T) {
	dir := t.TempDir()
	s, h := newTestServer(t, dir)
	s.WritePerProject()
	tok := withToken(s.Token())

	if w := do(h, s, "GET", "/api/defaults", "", tok); w.Code != 200 || !strings.Contains(w.Body.String(), `"config":null`) {
		t.Fatalf("no defaults yet: %d %s", w.Code, w.Body)
	}
	w := do(h, s, "POST", "/api/defaults", `{"config":{"cloud":{"provider":"aws","region":"eu-west-1"}}}`, tok)
	if w.Code != 200 {
		t.Fatalf("save defaults: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "gpstudio-defaults.yaml")); err != nil {
		t.Fatal(err)
	}
	if w := do(h, s, "GET", "/api/defaults", "", tok); !strings.Contains(w.Body.String(), "eu-west-1") {
		t.Fatalf("load defaults: %s", w.Body)
	}
	// The defaults file is not a project.
	if w := do(h, s, "GET", "/api/projects", "", tok); strings.Contains(w.Body.String(), "defaults") {
		t.Fatalf("defaults listed as a project: %s", w.Body)
	}
	// An empty config clears them.
	do(h, s, "POST", "/api/defaults", `{"config":{}}`, tok)
	if _, err := os.Stat(filepath.Join(dir, "gpstudio-defaults.yaml")); err == nil {
		t.Fatal("defaults not cleared")
	}
	// Without a per-project output folder they are not offered.
	s2, h2 := newTestServer(t, t.TempDir())
	if w := do(h2, s2, "POST", "/api/defaults", `{"config":{"cloud":{"provider":"aws"}}}`, withToken(s2.Token())); w.Code == 200 {
		t.Fatal("defaults saved into a repo folder")
	}
}

func TestOlderProjectsListedAndRecovered(t *testing.T) {
	dir := t.TempDir()
	s, h := newTestServer(t, dir)
	s.WritePerProject()
	tok := withToken(s.Token())
	// A folder generated without a settings file: only the lock file is there.
	os.MkdirAll(filepath.Join(dir, "old-app", ".gpstudio"), 0o755)
	lock := `{"modules":{"ci":"github-actions@0.1.0","language":"node@0.1.0","cloud":"aws@0.1.0","registry":"ecr@0.1.0"}}`
	os.WriteFile(filepath.Join(dir, "old-app", ".gpstudio", "lock"), []byte(lock), 0o644)

	w := do(h, s, "GET", "/api/projects", "", tok)
	if !strings.Contains(w.Body.String(), `"name":"old-app"`) || !strings.Contains(w.Body.String(), `"no_settings":true`) || !strings.Contains(w.Body.String(), "Node.js") {
		t.Fatalf("older project not listed: %s", w.Body)
	}
	w = do(h, s, "POST", "/api/load", `{"name":"old-app"}`, tok)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"recovered":true`) || !strings.Contains(w.Body.String(), `"id":"node"`) || !strings.Contains(w.Body.String(), `"name":"old-app"`) {
		t.Fatalf("recover: %d %s", w.Code, w.Body)
	}
}

func TestDeleteAndRestoreProject(t *testing.T) {
	dir := t.TempDir()
	s, h := newTestServer(t, dir)
	s.WritePerProject()
	tok := withToken(s.Token())
	do(h, s, "POST", "/api/save", goodConfig, tok)
	os.WriteFile(filepath.Join(dir, "demo-app", "my-edit.txt"), []byte("kept"), 0o644)

	w := do(h, s, "POST", "/api/delete", `{"name":"demo-app"}`, tok)
	var dr struct{ ID string }
	json.Unmarshal(w.Body.Bytes(), &dr)
	if w.Code != 200 || dr.ID == "" {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "demo-app")); err == nil {
		t.Fatal("project folder still there")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".deleted", dr.ID, "my-edit.txt")); string(b) != "kept" {
		t.Fatal("deleted project's files not kept")
	}
	if w := do(h, s, "GET", "/api/projects", "", tok); strings.Contains(w.Body.String(), "demo-app") {
		t.Fatalf("deleted project still listed: %s", w.Body)
	}
	if w := do(h, s, "POST", "/api/restore", `{"id":"`+dr.ID+`"}`, tok); w.Code != 200 {
		t.Fatalf("restore: %d %s", w.Code, w.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "demo-app", "my-edit.txt")); string(b) != "kept" {
		t.Fatal("restore lost files")
	}
	for _, bad := range []string{`{"name":"../x"}`, `{"name":".deleted"}`, `{"name":"missing-app"}`, `{"name":""}`} {
		if w := do(h, s, "POST", "/api/delete", bad, tok); w.Code == 200 {
			t.Errorf("delete accepted %s", bad)
		}
	}
	for _, bad := range []string{`{"id":"../../etc"}`, `{"id":"demo-app"}`} {
		if w := do(h, s, "POST", "/api/restore", bad, tok); w.Code == 200 {
			t.Errorf("restore accepted %s", bad)
		}
	}
	// A single --dir folder is never deleted.
	s2, h2 := newTestServer(t, t.TempDir())
	if w := do(h2, s2, "POST", "/api/delete", `{"name":"demo-app"}`, withToken(s2.Token())); w.Code == 200 {
		t.Fatal("deleted in single-folder mode")
	}
}

func TestRenameMovesTheProjectFolder(t *testing.T) {
	dir := t.TempDir()
	s, h := newTestServer(t, dir)
	s.WritePerProject()
	tok := withToken(s.Token())
	approved := strings.TrimSuffix(goodConfig, "}") + `,"architecture_approved":true}`
	if w := do(h, s, "POST", "/api/apply", approved, tok); !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("apply: %s", w.Body)
	}
	renamed := strings.Replace(goodConfig, `"demo-app"`, `"demo-renamed"`, 1)
	if renamed == goodConfig {
		t.Fatal("test config has no demo-app name")
	}
	if w := do(h, s, "POST", "/api/save", withOriginal(renamed, "demo-app"), tok); !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("save renamed: %s", w.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "demo-app")); !os.IsNotExist(err) {
		t.Fatalf("old project folder left behind: %v", err)
	}
	// The generated files moved with the settings.
	for _, f := range []string{"gpstudio.yaml", ".gpstudio/lock", ".github/workflows/gpstudio-ci.yml"} {
		if _, err := os.Stat(filepath.Join(dir, "demo-renamed", filepath.FromSlash(f))); err != nil {
			t.Errorf("%s not in the renamed folder: %v", f, err)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "demo-renamed", "gpstudio.yaml"))
	if !strings.Contains(string(b), "demo-renamed") {
		t.Fatalf("settings not saved under the new name: %s", b)
	}
	// Saving again under the new name (auto-save) keeps working.
	if w := do(h, s, "POST", "/api/save", withOriginal(renamed, "demo-renamed"), tok); !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("save after rename: %s", w.Body)
	}
	// A new project whose original is unknown is simply created.
	other := strings.Replace(goodConfig, `"demo-app"`, `"third-app"`, 1)
	if w := do(h, s, "POST", "/api/save", withOriginal(other, "never-saved"), tok); !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("save new: %s", w.Body)
	}
}
