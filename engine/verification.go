package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
)

// VerificationFile is the catalogue file that records which pipelines were
// run end to end on real CI systems and clouds.
const VerificationFile = "verification.yaml"

// ModuleGenerate is the module of runs of freshly generated pipelines.
const ModuleGenerate = "generate"

// Verification levels. CD always runs after CI, so there is no CD-only level.
const (
	LevelCI   = "ci"    // CI ran green: build, tests, scans, image or package, signing
	LevelCICD = "ci-cd" // CI and CD ran green: every environment deployed and smoke-tested
)

// Verification is one end-to-end run of a pipeline, as recorded in
// verification.yaml. It covers one CI system and one deploy target (and
// cloud, where the target needs one), whatever the language or registry.
//
// Module says which GP Studio module made the pipeline: "generate" (the
// default), "modernize" or "migrate". Modernize and Migrate runs start from
// a sample existing pipeline (templates/demos), named in Sample; CI is the
// CI system the resulting pipeline ran on (for Migrate, the target), and
// they have no Config: their fingerprint is of what the module writes.
type Verification struct {
	ID          string         `yaml:"id" json:"id"`
	Module      string         `yaml:"module,omitempty" json:"module,omitempty"` // empty: generate
	Sample      string         `yaml:"sample,omitempty" json:"sample,omitempty"` // modernize/migrate: the sample pipeline's id
	CI          string         `yaml:"ci" json:"ci"`
	Cloud       string         `yaml:"cloud,omitempty" json:"cloud,omitempty"`       // empty: any cloud (CI-only pipelines)
	Target      string         `yaml:"target,omitempty" json:"target,omitempty"`     // deploy target; "none" for CI only; empty for sample runs
	Registry    string         `yaml:"registry,omitempty" json:"registry,omitempty"` // CI only: the registry type pushed to
	Level       string         `yaml:"level" json:"level"`
	TemplateSet string         `yaml:"template_set" json:"template_set"`
	Date        string         `yaml:"date" json:"date"`                       // YYYY-MM-DD of the passing run
	Runs        []string       `yaml:"runs,omitempty" json:"runs,omitempty"`   // links to the passing CI and CD runs
	Where       string         `yaml:"where,omitempty" json:"where,omitempty"` // where it ran, when there is no link
	Tested      string         `yaml:"tested" json:"tested"`                   // what the run covered, in a phrase
	Notes       []string       `yaml:"notes,omitempty" json:"notes,omitempty"`
	Gaps        []string       `yaml:"gaps,omitempty" json:"gaps,omitempty"` // parts of the pipeline the run could not cover
	Fingerprint string         `yaml:"fingerprint" json:"-"`                 // OutputFingerprint of what was run, on the tested template set
	Config      map[string]any `yaml:"config,omitempty" json:"-"`            // the run's settings, with fake names (generate only)
}

// VerificationStatus is a run plus whether it still holds for this template set.
type VerificationStatus struct {
	Verification
	Current bool `json:"current"` // false: the generated files changed since the run
}

// Badge is what a starter sample shows. Level is LevelCI, LevelCICD or ""
// (not yet run).
type Badge struct {
	Level   string              `json:"level"`
	Current bool                `json:"current"`
	Run     *VerificationStatus `json:"run,omitempty"`
}

// LoadVerifications reads verification.yaml; a catalogue without it has no runs.
func (c *Catalog) LoadVerifications() ([]Verification, error) {
	var doc struct {
		Pipelines []Verification `yaml:"pipelines"`
	}
	if err := readYAML(c.fsys, VerificationFile, &doc); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	for i := range doc.Pipelines {
		v := &doc.Pipelines[i]
		if v.Config == nil {
			continue
		}
		// Re-read the settings as a settings file is read, so numbers are
		// json.Number as the schema check expects.
		b, err := yaml.Marshal(v.Config)
		if err == nil {
			v.Config, err = ParseConfig(b)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", VerificationFile, v.ID, err)
		}
	}
	return doc.Pipelines, nil
}

// Verifications returns every recorded run, each checked against the
// current templates: a run is current while the files its settings generate
// today match, line for line, the files that were tested.
func (c *Catalog) Verifications() ([]VerificationStatus, error) {
	return c.verifications(true)
}

// verifications checks the recorded runs; withDemos false leaves out the
// Modernize and Migrate runs, which need the Assess readers registered
// (front ends import engine/assess/readers) and run the module per sample.
func (c *Catalog) verifications(withDemos bool) ([]VerificationStatus, error) {
	runs, err := c.LoadVerifications()
	if err != nil {
		return nil, err
	}
	out := make([]VerificationStatus, 0, len(runs))
	for _, v := range runs {
		demo := v.Module == ModuleModernize || v.Module == ModuleMigrate
		if demo && !withDemos {
			continue
		}
		var fp string
		if demo {
			// Run the module on the shipped sample again: the run holds while
			// it would still write the files that were tested.
			fp, err = c.DemoFingerprint(v.Module, v.Sample, v.CI)
		} else {
			fp, err = c.Fingerprint(v.Config)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", VerificationFile, v.ID, err)
		}
		out = append(out, VerificationStatus{Verification: v, Current: fp == v.Fingerprint})
	}
	return out, nil
}

// Fingerprint generates the settings and fingerprints the output.
func (c *Catalog) Fingerprint(cfg map[string]any) (string, error) {
	res, err := c.Generate(cfg)
	if err != nil {
		return "", err
	}
	return OutputFingerprint(res.Files), nil
}

// headerVersions matches the template set and module versions in generated
// file headers: they change on every release even when the file does not.
var headerVersions = regexp.MustCompile(`template set [^ \n]+ \([^)\n]*\)`)

// OutputFingerprint hashes what a pipeline does: every generated file except
// the lock file and Markdown guidance, with version numbers left out of the
// headers. Two template sets give the same fingerprint for the same settings
// when they would generate the same pipeline.
func OutputFingerprint(files []File) string {
	sorted := append([]File(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	h := sha256.New()
	for _, f := range sorted {
		if f.Path == LockPath || strings.HasSuffix(f.Path, ".md") {
			continue
		}
		h.Write([]byte(f.Path))
		h.Write([]byte{0})
		h.Write(headerVersions.ReplaceAll(f.Content, []byte("template set")))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// BadgeFor picks the strongest run that covers the settings' CI system,
// deploy target and cloud (for CI-only runs, the registry too: there the
// push is the last step). cfg is resolved settings, defaults filled in. A current run beats one on an older version.
func BadgeFor(cfg map[string]any, runs []VerificationStatus) Badge {
	ci, _ := lookup(cfg, "ci.system").(string)
	target, _ := lookup(cfg, "deploy.target").(string)
	if target == "" {
		target = NoModule
	}
	cloud, _ := lookup(cfg, "cloud.provider").(string)
	registry, _ := lookup(cfg, "registry.type").(string)
	var best *VerificationStatus
	rank := func(v *VerificationStatus) int {
		r := 0
		if v.Level == LevelCICD {
			r += 2
		}
		if v.Current {
			r += 4 // an up-to-date CI run says more than an outdated CI + CD run
		}
		return r
	}
	for i := range runs {
		v := &runs[i]
		if (v.Module != "" && v.Module != ModuleGenerate) || v.CI != ci || v.Target != target || (v.Cloud != "" && v.Cloud != cloud) || (v.Registry != "" && v.Registry != registry) {
			continue
		}
		if best == nil || rank(v) > rank(best) || (rank(v) == rank(best) && v.Date > best.Date) {
			best = v
		}
	}
	if best == nil {
		return Badge{}
	}
	return Badge{Level: best.Level, Current: best.Current, Run: best}
}

// Check validates a run before it is recorded.
func (v *Verification) Check() error {
	switch {
	case v.ID == "":
		return errors.New("id is required")
	case v.Level != LevelCI && v.Level != LevelCICD:
		return fmt.Errorf("%s: level must be %q or %q", v.ID, LevelCI, LevelCICD)
	case v.Level == LevelCICD && v.Target == NoModule:
		return fmt.Errorf("%s: a CI-only pipeline (deploy target none) cannot be CD verified", v.ID)
	case v.TemplateSet == "" || v.Date == "" || v.Tested == "":
		return fmt.Errorf("%s: template_set, date and tested are required", v.ID)
	case len(v.Runs) == 0 && v.Where == "":
		return fmt.Errorf("%s: give a link to the passing run, or say where it ran", v.ID)
	}
	switch v.Module {
	case "", ModuleGenerate:
		if v.Sample != "" {
			return fmt.Errorf("%s: sample is only for %s and %s runs", v.ID, ModuleModernize, ModuleMigrate)
		}
	case ModuleModernize, ModuleMigrate:
		switch {
		case v.Sample == "" || v.CI == "":
			return fmt.Errorf("%s: a %s run names its sample and CI system", v.ID, v.Module)
		case v.Config != nil || v.Target != "":
			return fmt.Errorf("%s: a %s run has no settings or deploy target", v.ID, v.Module)
		case v.Level != LevelCI:
			return fmt.Errorf("%s: sample pipelines deploy to fake places: only level %q can be recorded", v.ID, LevelCI)
		}
	default:
		return fmt.Errorf("%s: module must be %s, %s or %s", v.ID, ModuleGenerate, ModuleModernize, ModuleMigrate)
	}
	return nil
}

// BadgeText is the badge's label for a level.
func BadgeText(level string) string {
	switch level {
	case LevelCICD:
		return "CI + CD verified"
	case LevelCI:
		return "CI verified"
	}
	return "Not yet run"
}
