// Package cli is a thin front end over the engine: it reads flags and
// prompts, calls the engine, and prints results. No generation logic here.
package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/internal/brand"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	if err := newRoot(os.Stdin, os.Stdout).Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

func newRoot(in io.Reader, out io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:           brand.Command,
		Short:         brand.Name + " generates secure CI/CD pipelines into your repository",
		Long:          brand.Name + " generates secure CI/CD pipelines into your repository.\nEverything runs locally: no telemetry, no credentials, nothing leaves this machine.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       brand.Version,
	}
	root.SetIn(in)
	root.SetOut(out)
	root.AddCommand(newInit(), newUpgrade(), newValidate(), newAssess(), newModernize(), newMigrate(), newReport(), newVersion(), newVerification(), newUI())
	return root
}

type initOpts struct {
	config  string
	sample  string
	dir     string
	dryRun  bool
	yes     bool
	archOut string
	force   bool
}

func newInit() *cobra.Command {
	o := &initOpts{}
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Generate a pipeline from a config file",
		Long: "Generate a pipeline from a config file. Shows the pipeline architecture,\n" +
			"then the files and a diff, and writes only after you confirm.",
		Example: "  " + brand.Command + " init --config " + brand.Command + ".yaml --dry-run\n" +
			"  " + brand.Command + " init --config " + brand.Command + ".yaml --yes\n" +
			"  " + brand.Command + " init --sample java-service-aws --dry-run",
		RunE: func(cmd *cobra.Command, _ []string) error { return runInit(cmd, o) },
	}
	f := cmd.Flags()
	f.StringVarP(&o.config, "config", "c", "", "config file (required unless --dir holds a "+brand.Command+".yaml)")
	f.StringVar(&o.sample, "sample", "", "start from a built-in starter sample instead of a config file (e.g. java-service-aws)")
	f.StringVarP(&o.dir, "dir", "d", "", "output directory to write into, created if missing (default "+brand.OutputDir+"/<project name>)")
	f.BoolVar(&o.dryRun, "dry-run", false, "show architecture, file tree and diff; write nothing")
	f.BoolVarP(&o.yes, "yes", "y", false, "do not ask for confirmation (non-interactive)")
	f.BoolVar(&o.force, "overwrite-edited", false, "also overwrite generated files that were changed by hand since the last run")
	f.StringVar(&o.archOut, "arch-out", "", "also write the architecture view to this file (.md = Mermaid, .drawio = draw.io, otherwise text)")
	return cmd
}

func runInit(cmd *cobra.Command, o *initOpts) error {
	out := cmd.OutOrStdout()
	in := bufio.NewReader(cmd.InOrStdin())
	cat, err := engine.LoadCatalog(templates.FS)
	if err != nil {
		return err
	}
	cfg, err := initConfig(o, cat)
	if err != nil {
		return err
	}
	res, err := cat.Generate(cfg)
	if err != nil {
		return err
	}
	if o.dir == "" {
		// Default: one folder per project, so projects never mix.
		if o.dir, err = engine.ProjectDir(brand.OutputDir, res); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "Output folder: %s\n\n", o.dir)

	fmt.Fprintln(out, res.ArchitectureText())
	if o.archOut != "" {
		if err := writeArch(res, o.archOut); err != nil {
			return err
		}
		fmt.Fprintf(out, "Architecture written to %s\n\n", o.archOut)
	}
	interactive := !o.yes && !o.dryRun
	if interactive {
		if !isTerminal(cmd.InOrStdin()) {
			return errors.New("no terminal to confirm on: re-run with --yes or --dry-run")
		}
		if !confirm(out, in, "Confirm architecture?") {
			fmt.Fprintln(out, "Stopped. Nothing was written.")
			return nil
		}
	}

	// The settings file is written too, so the UI lists the project and
	// `init --dir` can regenerate it.
	files, err := res.WithSettings()
	if err != nil {
		return err
	}
	changes, err := engine.Compare(o.dir, files)
	if err != nil {
		return err
	}
	pending := printTree(out, changes, o.force)
	for _, n := range engine.LegacyNotes(o.dir) {
		fmt.Fprintln(out, "Note: "+n)
	}
	if o.dryRun {
		for _, c := range changes {
			if c.Diff != "" {
				fmt.Fprintln(out, c.Diff)
			}
		}
		fmt.Fprintln(out, "Dry run: nothing was written.")
		return nil
	}
	if pending == 0 {
		fmt.Fprintln(out, "Everything is up to date.")
		return nil
	}
	if interactive && !confirm(out, in, "Apply?") {
		fmt.Fprintln(out, "Stopped. Nothing was written.")
		return nil
	}
	return apply(out, o.dir, files, o.force)
}

// apply writes the files and prints what changed.
func apply(out io.Writer, dir string, files []engine.File, overwriteEdited bool) error {
	applied, err := engine.Apply(dir, files, overwriteEdited)
	if err != nil {
		return err
	}
	msg := "Wrote " + plural(len(applied.Written), "file")
	if n := len(applied.Removed); n > 0 {
		msg += fmt.Sprintf(", removed %d", n)
	}
	if n := len(applied.Kept); n > 0 {
		msg += fmt.Sprintf(", kept %d edited by hand", n)
	}
	fmt.Fprintf(out, "%s. Next: read %s/NEXT_STEPS.md\n", msg, brand.Dir)
	return nil
}

func writeArch(res *engine.Result, path string) error {
	content := []byte(res.ArchitectureText())
	if strings.EqualFold(filepath.Ext(path), ".drawio") {
		content = []byte(res.Pipeline.ArchitectureDrawio())
	}
	if strings.EqualFold(filepath.Ext(path), ".md") {
		for _, f := range res.Files {
			if f.Path == brand.Dir+"/architecture.md" {
				content = f.Content
			}
		}
	}
	return os.WriteFile(path, content, 0o644)
}

func printTree(out io.Writer, changes []engine.Change, overwriteEdited bool) int {
	marks := map[string]string{engine.Create: "+", engine.Update: "~", engine.Unchanged: "=", engine.KeepSeed: "=",
		engine.Edited: "!", engine.Remove: "-", engine.Stale: "!"}
	notes := map[string]string{engine.Create: "create", engine.Update: "update", engine.Unchanged: "unchanged", engine.KeepSeed: "yours, kept",
		engine.Edited: "edited by hand, kept (--overwrite-edited replaces it)", engine.Remove: "remove (no longer generated)",
		engine.Stale: "no longer generated, but edited by hand: kept, delete it if unused"}
	if overwriteEdited {
		marks[engine.Edited], notes[engine.Edited] = "~", "edited by hand, overwrite"
	}
	pending, edited := 0, 0
	fmt.Fprintln(out, "Files:")
	for _, c := range changes {
		fmt.Fprintf(out, "  %s %-48s %s\n", marks[c.Status], c.Path, notes[c.Status])
		if c.Pending(overwriteEdited) {
			pending++
		}
		if c.Status == engine.Edited && !overwriteEdited {
			edited++
		}
	}
	if edited > 0 {
		what := fmt.Sprintf("%d generated files were changed by hand since the last run and are", edited)
		if edited == 1 {
			what = "1 generated file was changed by hand since the last run and is"
		}
		fmt.Fprintf(out, "\n%s kept as is.\n"+
			"Move the change into %s.yaml if a setting covers it, or re-run with --overwrite-edited.\n", what, brand.Command)
	}
	fmt.Fprintln(out)
	return pending
}

func confirm(out io.Writer, in *bufio.Reader, q string) bool {
	fmt.Fprintf(out, "%s (Y/n) ", q)
	line, _ := in.ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "" || a == "y" || a == "yes"
}

func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return true // tests and pipes that are not files are treated as interactive
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// initConfig reads the settings for init: a built-in sample, a config file,
// or the settings file in --dir.
func initConfig(o *initOpts, cat *engine.Catalog) (map[string]any, error) {
	if o.sample != "" {
		if o.config != "" {
			return nil, fmt.Errorf("pass --sample or --config, not both")
		}
		return cat.SampleConfig(o.sample)
	}
	if o.config == "" {
		if o.dir == "" {
			return nil, fmt.Errorf("pass --config <file>, --sample <id> (%s), or --dir <folder> that contains %s.yaml", strings.Join(cat.SampleIDs(), ", "), brand.Command)
		}
		o.config = filepath.Join(o.dir, brand.Command+".yaml")
		if _, err := os.Stat(o.config); errors.Is(err, os.ErrNotExist) {
			// Settings saved under the tool's earlier name.
			if old := filepath.Join(o.dir, brand.LegacyCommand+".yaml"); fileExists(old) {
				o.config = old
			}
		}
	}
	raw, err := os.ReadFile(o.config)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("config %s not found (to start from an example: --sample %s)", o.config, strings.Join(cat.SampleIDs(), " | "))
	}
	if err != nil {
		return nil, err
	}
	return engine.ParseConfig(raw)
}
