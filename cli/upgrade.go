package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/internal/brand"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

// projectFolder resolves the project folder that upgrade and validate work
// on: --dir, a project name under the output folder (or a path to a project
// folder), or the current folder
// when it holds a project.
func projectFolder(dir string, args []string) (string, error) {
	switch {
	case dir != "" && len(args) > 0:
		return "", errors.New("pass a project name or --dir, not both")
	case dir != "":
		return dir, nil
	case len(args) > 0 && strings.ContainsAny(args[0], `/\`) && engine.HoldsProject(args[0]):
		// A path to a project folder, as people often type it: same as --dir.
		return args[0], nil
	case len(args) > 0:
		d, err := engine.ProjectDirFor(brand.OutputDir, args[0])
		if err != nil {
			return "", err
		}
		if !engine.HoldsProject(d) {
			return "", fmt.Errorf("no project %s in %s%s", args[0], brand.OutputDir, projectNames())
		}
		return d, nil
	case engine.HoldsProject("."):
		return ".", nil
	}
	return "", fmt.Errorf("pass a project name or --dir <folder>%s", projectNames())
}

// projectNames lists the saved projects for an error message.
func projectNames() string {
	list, err := engine.ListProjects(brand.OutputDir)
	if err != nil || len(list) == 0 {
		return ""
	}
	var names []string
	for _, p := range list {
		names = append(names, p.Name)
	}
	return " (projects: " + strings.Join(names, ", ") + ")"
}

// loadProjectSettings reads the settings for upgrade and validate.
func loadProjectSettings(dir, config string) (map[string]any, error) {
	if config != "" {
		raw, err := os.ReadFile(config)
		if err != nil {
			return nil, err
		}
		return engine.ParseConfig(raw)
	}
	cfg, err := engine.LoadSettings(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s has no %s: open the project in `%s ui` once (it recovers what it can), or pass --config",
			dir, engine.ConfigFileName, brand.Command)
	}
	return cfg, err
}

type upgradeOpts struct {
	dir    string
	dryRun bool
	yes    bool
	force  bool
}

func newUpgrade() *cobra.Command {
	o := &upgradeOpts{}
	cmd := &cobra.Command{
		Use:   "upgrade [project]",
		Short: "Regenerate a project with the current templates, showing what changes",
		Long: "Regenerate a project's files from its saved settings with the current template set.\n" +
			"Shows the template and module versions the files were generated with and the new ones,\n" +
			"then each change as a diff, and writes only after you confirm. Files changed by hand\n" +
			"since the last run are kept unless --overwrite-edited is given.",
		Example: "  " + brand.Command + " upgrade orders-api --dry-run\n" +
			"  " + brand.Command + " upgrade --dir path/to/repo\n" +
			"  " + brand.Command + " upgrade orders-api --yes",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return runUpgrade(cmd, o, args) },
	}
	f := cmd.Flags()
	f.StringVarP(&o.dir, "dir", "d", "", "project folder (default "+brand.OutputDir+"/<project>, or the current folder if it holds "+engine.ConfigFileName+")")
	f.BoolVar(&o.dryRun, "dry-run", false, "show versions, files and diff; write nothing")
	f.BoolVarP(&o.yes, "yes", "y", false, "do not ask for confirmation (non-interactive)")
	f.BoolVar(&o.force, "overwrite-edited", false, "also overwrite generated files that were changed by hand since the last run")
	return cmd
}

func runUpgrade(cmd *cobra.Command, o *upgradeOpts, args []string) error {
	out := cmd.OutOrStdout()
	dir, err := projectFolder(o.dir, args)
	if err != nil {
		return err
	}
	cat, err := engine.LoadCatalog(templates.FS)
	if err != nil {
		return err
	}
	cfg, err := loadProjectSettings(dir, "")
	if err != nil {
		return err
	}
	res, err := cat.Generate(cfg)
	if err != nil {
		return fmt.Errorf("%w\nFix %s (or open the project in `%s ui`), then run upgrade again", err, engine.ConfigFileName, brand.Command)
	}
	lock, _, err := engine.ReadLock(dir)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Project folder: %s\n", dir)
	from := "unknown (no lock file)"
	if lock != nil {
		from = lock.TemplateSet
	}
	if from == cat.TemplateSet {
		fmt.Fprintf(out, "Template set:   %s (current)\n", from)
	} else {
		fmt.Fprintf(out, "Template set:   %s -> %s\n", from, cat.TemplateSet)
	}
	if mc := res.ModuleChanges(lock); len(mc) > 0 && lock != nil {
		fmt.Fprintln(out, "Modules:")
		for _, m := range mc {
			fmt.Fprintf(out, "  %-9s %s -> %s\n", m.Section, orNone(m.From), orNone(m.To))
		}
	}
	fmt.Fprintln(out)

	files, err := res.WithSettings()
	if err != nil {
		return err
	}
	changes, err := engine.Compare(dir, files)
	if err != nil {
		return err
	}
	pending := printTree(out, changes, o.force)
	for _, n := range engine.LegacyNotes(dir) {
		fmt.Fprintln(out, "Note: "+n)
	}
	if pending == 0 {
		fmt.Fprintln(out, "Everything is up to date.")
		return nil
	}
	if !o.yes {
		for _, c := range changes {
			if c.Diff != "" && c.Pending(o.force) {
				fmt.Fprintln(out, c.Diff)
			}
		}
	}
	if o.dryRun {
		fmt.Fprintln(out, "Dry run: nothing was written.")
		return nil
	}
	if !o.yes {
		if !isTerminal(cmd.InOrStdin()) {
			return errors.New("no terminal to confirm on: re-run with --yes or --dry-run")
		}
		if !confirm(out, bufio.NewReader(cmd.InOrStdin()), "Apply?") {
			fmt.Fprintln(out, "Stopped. Nothing was written.")
			return nil
		}
	}
	return apply(out, dir, files, o.force)
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

type validateOpts struct {
	dir    string
	config string
	strict bool
	json   bool
}

// errValidation makes validate exit non-zero after printing its report.
var errValidation = errors.New("validation failed")

func newValidate() *cobra.Command {
	o := &validateOpts{}
	cmd := &cobra.Command{
		Use:   "validate [project]",
		Short: "Check a pipeline against the standard; writes nothing",
		Long: "Check a project's pipeline against the standard its settings and the current templates define.\n" +
			"Reports invalid settings; generated files that are missing, out of date, changed by hand or no\n" +
			"longer generated; gates made non-blocking or scanners removed in hand-edited workflows; and, in\n" +
			"every workflow, actions not pinned by commit SHA, missing permissions and pull_request_target.\n" +
			"Exits with status 1 when there are errors (or warnings, with --strict), so it can run in CI.",
		Example: "  " + brand.Command + " validate orders-api\n" +
			"  " + brand.Command + " validate --dir . --strict\n" +
			"  " + brand.Command + " validate --dir . --config " + engine.ConfigFileName + " --json",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return runValidate(cmd, o, args) },
	}
	f := cmd.Flags()
	f.StringVarP(&o.dir, "dir", "d", "", "folder to check, e.g. the repository the files were copied into (default "+brand.OutputDir+"/<project>, or the current folder if it holds "+engine.ConfigFileName+")")
	f.StringVarP(&o.config, "config", "c", "", "settings file (default <folder>/"+engine.ConfigFileName+")")
	f.BoolVar(&o.strict, "strict", false, "fail on warnings too")
	f.BoolVar(&o.json, "json", false, "print the result as JSON")
	return cmd
}

func runValidate(cmd *cobra.Command, o *validateOpts, args []string) error {
	out := cmd.OutOrStdout()
	dir, err := projectFolder(o.dir, args)
	if err != nil && o.config != "" && o.dir == "" && len(args) == 0 {
		dir, err = ".", nil // --config given: check the current folder
	}
	if err != nil {
		return err
	}
	cat, err := engine.LoadCatalog(templates.FS)
	if err != nil {
		return err
	}
	cfg, err := loadProjectSettings(dir, o.config)
	if err != nil {
		return err
	}
	v, err := cat.Validate(dir, cfg)
	if err != nil {
		return err
	}
	errs, warns := v.Count(engine.LevelError), v.Count(engine.LevelWarning)
	failed := errs > 0 || (o.strict && warns > 0)
	if o.json {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(v); err != nil {
			return err
		}
	} else {
		name := v.Project
		if name == "" {
			name = dir
		}
		fmt.Fprintf(out, "Validating %s in %s (template set %s)\n\n", name, dir, v.TemplateSet)
		for _, f := range v.Findings {
			where := f.File
			if where != "" {
				where += ": "
			}
			fmt.Fprintf(out, "  %-7s %s%s\n", f.Level, where, f.Message)
		}
		if len(v.Findings) > 0 {
			fmt.Fprintln(out)
		}
		switch {
		case errs == 0 && warns == 0:
			fmt.Fprintf(out, "OK: %d generated files match the standard.\n", v.Checked)
		default:
			fmt.Fprintf(out, "%s, %s.\n", plural(errs, "error"), plural(warns, "warning"))
		}
	}
	if failed {
		return errValidation
	}
	return nil
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
