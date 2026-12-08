package engine

import (
	"fmt"
	"os"
	"sort"

	"github.com/magnuscloud/assets-gp-studio/engine/assess"
)

// Modules whose runs start from a sample existing pipeline (templates/demos)
// rather than from settings.
const (
	ModuleModernize = "modernize"
	ModuleMigrate   = "migrate"
)

// DemoBadges is what a sample existing pipeline shows: whether its
// modernized pipeline, and the pipeline it migrates to on each CI system,
// ran green on that CI system.
type DemoBadges struct {
	Modernize Badge            `json:"modernize"`
	Migrate   map[string]Badge `json:"migrate"` // target CI system -> badge; every other CI system is listed
}

// DemoOutput runs Modernize (every automatic fix) or Migrate (to the CI
// system to) on a fresh copy of sample demo, exactly as the UI and CLI do,
// and returns the files the module would write, Markdown guidance included.
// The copy is named after the sample, as a working copy is, because the
// folder name becomes the project name.
func (c *Catalog) DemoOutput(module, demo, to string) ([]File, error) {
	// The shipped samples and templates never change while the tool runs.
	key := module + "|" + demo + "|" + to
	if c.demoOut != nil {
		if v, ok := c.demoOut.Load(key); ok {
			return v.([]File), nil
		}
	}
	base, err := os.MkdirTemp("", "gpstudio-demo-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(base)
	dir, err := c.DemoCopy(base, demo, true)
	if err != nil {
		return nil, err
	}
	ac, err := assess.LoadCatalogue(c.fsys)
	if err != nil {
		return nil, err
	}
	ts, err := assess.LoadTools(c.fsys)
	if err != nil {
		return nil, err
	}
	r, err := assess.Assess(dir, ac, ts, assess.Options{})
	if err != nil {
		return nil, err
	}
	var files []File
	switch module {
	case ModuleModernize:
		cs, err := c.Modernize(dir, r, nil)
		if err != nil {
			return nil, err
		}
		for _, f := range cs.Files {
			files = append(files, File{Path: f.Path, Content: f.after})
		}
	case ModuleMigrate:
		pl, err := c.Migrate(dir, r, ac, ts, to)
		if err != nil {
			return nil, err
		}
		files = append(files, pl.files...)
		files = append(files, File{Path: MigrationDoc, Content: pl.doc})
	default:
		return nil, fmt.Errorf("module %q does not start from a sample pipeline", module)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	if c.demoOut != nil {
		c.demoOut.Store(key, files)
	}
	return files, nil
}

// DemoFingerprint is OutputFingerprint of DemoOutput: it changes when the
// module, the templates or the pins would change what was run.
func (c *Catalog) DemoFingerprint(module, demo, to string) (string, error) {
	files, err := c.DemoOutput(module, demo, to)
	if err != nil {
		return "", err
	}
	return OutputFingerprint(files), nil
}

// demoCI is the CI system a sample's pipeline runs on.
func (c *Catalog) demoCI(id string) (string, error) {
	demos, err := c.Demos()
	if err != nil {
		return "", err
	}
	for _, d := range demos {
		if d.ID == id {
			return d.CI, nil
		}
	}
	return "", fmt.Errorf("no sample pipeline %q", id)
}

// DemoRun describes the module run a verification of a sample is for: the
// CI system the resulting pipeline runs on (the sample's own for Modernize,
// the target for Migrate). It checks that sample and CI system exist.
func (c *Catalog) DemoRun(module, demo, to string) (ci string, err error) {
	own, err := c.demoCI(demo)
	if err != nil {
		return "", err
	}
	switch module {
	case ModuleModernize:
		return own, nil
	case ModuleMigrate:
		for _, s := range CISystems {
			if s == to && s != own {
				return to, nil
			}
		}
		return "", fmt.Errorf("sample %s cannot migrate to %q (it runs on %s)", demo, to, own)
	}
	return "", fmt.Errorf("module must be %s or %s", ModuleModernize, ModuleMigrate)
}

// BadgesForDemos gives every sample existing pipeline its Modernize badge
// and a Migrate badge per CI system it can move to.
func (c *Catalog) BadgesForDemos(runs []VerificationStatus) (map[string]DemoBadges, error) {
	demos, err := c.Demos()
	if err != nil {
		return nil, err
	}
	out := map[string]DemoBadges{}
	for _, d := range demos {
		b := DemoBadges{Modernize: demoBadge(runs, ModuleModernize, d.ID, d.CI), Migrate: map[string]Badge{}}
		for _, ci := range CISystems {
			if ci != d.CI {
				b.Migrate[ci] = demoBadge(runs, ModuleMigrate, d.ID, ci)
			}
		}
		out[d.ID] = b
	}
	return out, nil
}

// DemoBadges is BadgesForDemos over the recorded runs.
func (c *Catalog) DemoBadges() (map[string]DemoBadges, error) {
	runs, err := c.Verifications()
	if err != nil {
		return nil, err
	}
	return c.BadgesForDemos(runs)
}

// demoBadge picks the run of one module on one sample and CI system: a
// current run first, then the latest.
func demoBadge(runs []VerificationStatus, module, demo, ci string) Badge {
	var best *VerificationStatus
	for i := range runs {
		v := &runs[i]
		if v.Module != module || v.Sample != demo || v.CI != ci {
			continue
		}
		if best == nil || (v.Current && !best.Current) || (v.Current == best.Current && v.Level == LevelCICD && best.Level != LevelCICD) ||
			(v.Current == best.Current && v.Level == best.Level && v.Date > best.Date) {
			best = v
		}
	}
	if best == nil {
		return Badge{}
	}
	return Badge{Level: best.Level, Current: best.Current, Run: best}
}
