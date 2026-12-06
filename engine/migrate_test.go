package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/engine/assess"
)

func migJob(pl *engine.MigratePlan, id string) *engine.MigJob {
	for i := range pl.Jobs {
		if pl.Jobs[i].Job == id {
			return &pl.Jobs[i]
		}
	}
	return nil
}

func TestMigrateFixtures(t *testing.T) {
	tl := loadModTools(t)
	type want struct {
		job, status string
		to          string // one of the new jobs
	}
	cases := []struct {
		fixture, to string
		jobs        []want
		manual      []string // substrings of manual items
		vars        map[string]string
	}{
		{"jenkins-team", "gitlab-ci",
			[]want{{"Build", engine.MigMapped, "code-scan"}, {"Image", engine.MigMapped, "push-candidate"}, {"Deploy to production", engine.MigPartial, "deploy-production"}},
			[]string{"jenkins:notifyTeam", "shared-pipeline@v3"},
			map[string]string{"aws-secret-key": "replaced", "staging-kubeconfig": "replaced", "GPSTUDIO_AWS_CI_ROLE_ARN": "new"}},
		{"gitlab-team", "github-actions",
			[]want{{"build", engine.MigMapped, "build"}, {"dependency-scan", engine.MigMapped, "code-scan"}, {"deploy-production", engine.MigMapped, "deploy-production"}},
			[]string{"platform/ci-templates"},
			map[string]string{"PROD_SECRET_KEY": "replaced", "KUBE_CONFIG": "replaced"}},
		{"azure-team", "jenkins",
			[]want{{"DeployDev.dev", engine.MigManual, ""}},
			[]string{"GP Studio does not deploy to this target yet", "steps/notify.yml"},
			nil},
		{"typical-team", "azure-devops",
			[]want{{"deploy", engine.MigMapped, ""}},
			nil,
			map[string]string{"AWS_SECRET_ACCESS_KEY": "replaced", "SNYK_TOKEN": "recreate"}},
	}
	for _, c := range cases {
		dir := copyTree(t, filepath.Join("..", "testdata", "assess", c.fixture, "repo"))
		r, _ := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
		pl, err := tl.cat.Migrate(dir, r, tl.ac, tl.ts, c.to)
		if err != nil {
			t.Fatalf("%s: %v", c.fixture, err)
		}
		if pl.ScoreAfter <= pl.ScoreBefore || len(pl.Added) == 0 || pl.ID == "" {
			t.Errorf("%s: score %d -> %d, added %d", c.fixture, pl.ScoreBefore, pl.ScoreAfter, len(pl.Added))
		}
		for _, w := range c.jobs {
			j := migJob(pl, w.job)
			if j == nil || j.Status != w.status || (w.to != "" && !strings.Contains(strings.Join(j.To, ","), w.to)) {
				t.Errorf("%s: job %s = %+v, want %s -> %s", c.fixture, w.job, j, w.status, w.to)
			}
		}
		var manual []string
		for _, m := range pl.Manual {
			manual = append(manual, m.What+" "+m.Why)
		}
		for _, w := range c.manual {
			if !strings.Contains(strings.Join(manual, "\n"), w) {
				t.Errorf("%s: manual lacks %q: %v", c.fixture, w, manual)
			}
		}
		vars := map[string]string{}
		for _, v := range pl.Variables {
			vars[v.Name] = v.Status
		}
		for k, v := range c.vars {
			if vars[k] != v {
				t.Errorf("%s: variable %s = %q, want %s (%v)", c.fixture, k, vars[k], v, vars)
			}
		}
		// Apply: the new pipeline and MIGRATION.md are written, the old files kept.
		before := map[string][]byte{}
		for _, k := range pl.Keep {
			before[k], _ = os.ReadFile(filepath.Join(dir, k))
		}
		if _, err := engine.ApplyMigration(dir, pl, false); err != nil {
			t.Fatal(err)
		}
		for k, b := range before {
			if now, _ := os.ReadFile(filepath.Join(dir, k)); string(now) != string(b) {
				t.Errorf("%s: old file %s changed", c.fixture, k)
			}
		}
		doc, err := os.ReadFile(filepath.Join(dir, engine.MigrationDoc))
		if err != nil || !strings.Contains(string(doc), "## Jobs") || !strings.Contains(string(doc), "remove the old pipeline files") {
			t.Errorf("%s: MIGRATION.md %v\n%s", c.fixture, err, doc)
		}
		r2, _ := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
		found := false
		for _, p := range r2.Platforms {
			found = found || p.ID == map[string]string{"gitlab-ci": "gitlab-ci", "github-actions": "github-actions", "jenkins": "jenkins", "azure-devops": "azure-pipelines"}[c.to]
		}
		if !found {
			t.Errorf("%s: new platform not found after apply: %+v", c.fixture, r2.Platforms)
		}
	}
}

func TestMigrateRefuses(t *testing.T) {
	tl := loadModTools(t)
	dir := copyTree(t, filepath.Join("..", "testdata", "assess", "gitlab-team", "repo"))
	r, _ := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
	if _, err := tl.cat.Migrate(dir, r, tl.ac, tl.ts, "gitlab-ci"); err == nil || !strings.Contains(err.Error(), "modernize") {
		t.Errorf("same system: %v", err)
	}
	if _, err := tl.cat.Migrate(dir, r, tl.ac, tl.ts, "circleci"); err == nil {
		t.Error("unknown system accepted")
	}
	empty := t.TempDir()
	r, _ = assess.Assess(empty, tl.ac, tl.ts, assess.Options{})
	if _, err := tl.cat.Migrate(empty, r, tl.ac, tl.ts, "jenkins"); err == nil {
		t.Error("no pipeline accepted")
	}
}

// TestMigrateGPStudioProject: a generated project only changes CI system;
// the old system's generated files are removed, nothing else is kept.
func TestMigrateGPStudioProject(t *testing.T) {
	tl := loadModTools(t)
	dir := copyTree(t, filepath.Join("..", "testdata", "assess", "jenkins-team", "repo"))
	r, _ := assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
	pl, err := tl.cat.Migrate(dir, r, tl.ac, tl.ts, "github-actions")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ApplyMigration(dir, pl, false); err != nil {
		t.Fatal(err)
	}
	r, _ = assess.Assess(dir, tl.ac, tl.ts, assess.Options{})
	pl, err = tl.cat.Migrate(dir, r, tl.ac, tl.ts, "gitlab-ci")
	if err != nil {
		t.Fatal(err)
	}
	if !pl.GPStudio || len(pl.Keep) != 0 || pl.From[0] != "github-actions" {
		t.Fatalf("plan %+v", pl)
	}
	removed := 0
	for _, f := range pl.Files {
		if f.Status == engine.Remove && strings.HasPrefix(f.Path, ".github/workflows/") {
			removed++
		}
	}
	if removed == 0 {
		t.Errorf("old GitHub workflows not removed: %+v", pl.Files)
	}
}
