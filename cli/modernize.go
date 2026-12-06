package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	"github.com/magnuscloud/assets-gp-studio/internal/brand"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

type modernizeOpts struct {
	dir      string
	controls []string
	apply    bool
	yes      bool
	format   string
}

func newModernize() *cobra.Command {
	o := &modernizeOpts{}
	cmd := &cobra.Command{
		Use:   "modernize",
		Short: "Fix an existing pipeline in place: pins, settings and missing scans, shown as a diff first",
		Long: "Assess the repository, then propose edits to its own pipeline files that close the gaps\n" +
			"which can be fixed in place: actions and images pinned to what " + brand.Name + " pins, read-only\n" +
			"token permissions, checkout settings, scanners that fail the build, deploy concurrency,\n" +
			"a job with the code scans that are missing, an OIDC login instead of stored AWS keys, and\n" +
			"a Dependabot or Renovate configuration. Works offline. Prints the change as a diff and\n" +
			"writes nothing unless --apply is given and you confirm.\n\n" +
			"Automatic fixes cover GitHub Actions, GitLab CI, Azure Pipelines, Jenkinsfiles and Dockerfiles;\n" +
			"other findings are listed with their fix hint.",
		Example: "  " + brand.Command + " modernize --dir ../orders-api\n" +
			"  " + brand.Command + " modernize --dir ../orders-api --control GP-PI-04 --control GP-PI-07 --apply",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runModernize(cmd, o) },
	}
	f := cmd.Flags()
	f.StringVarP(&o.dir, "dir", "d", ".", "repository to modernize")
	f.StringArrayVar(&o.controls, "control", nil, "only fix this control, e.g. GP-PI-04 (repeatable)")
	f.BoolVar(&o.apply, "apply", false, "write the changes (after you confirm)")
	f.BoolVarP(&o.yes, "yes", "y", false, "with --apply: do not ask for confirmation")
	f.StringVar(&o.format, "format", "text", "text or json (the change set, for tools)")
	return cmd
}

func runModernize(cmd *cobra.Command, o *modernizeOpts) error {
	out := cmd.OutOrStdout()
	if o.format != "text" && o.format != "json" {
		return errors.New("--format must be text or json")
	}
	ac, err := assess.LoadCatalogue(templates.FS)
	if err != nil {
		return err
	}
	ts, err := assess.LoadTools(templates.FS)
	if err != nil {
		return err
	}
	cat, err := engine.LoadCatalog(templates.FS)
	if err != nil {
		return err
	}
	r, err := assess.Assess(o.dir, ac, ts, assess.Options{})
	if err != nil {
		return err
	}
	cs, err := cat.Modernize(o.dir, r, o.controls)
	if err != nil {
		return err
	}
	if o.format == "json" {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(cs); err != nil {
			return err
		}
	} else {
		printChangeSet(cmd, r, cs)
	}
	if !o.apply || len(cs.Files) == 0 {
		if len(cs.Files) > 0 && o.format == "text" {
			fmt.Fprintf(out, "Nothing was written. Re-run with --apply to write these changes.\n")
		}
		return nil
	}
	if !o.yes {
		if !isTerminal(cmd.InOrStdin()) {
			return errors.New("no terminal to confirm on: re-run with --yes")
		}
		if !confirm(out, bufio.NewReader(cmd.InOrStdin()), fmt.Sprintf("Write %d changes to %d files?", cs.Changes(), len(cs.Files))) {
			fmt.Fprintln(out, "Stopped. Nothing was written.")
			return nil
		}
	}
	written, err := engine.ApplyChangeSet(o.dir, cs)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Wrote %s. Review and commit them on a branch; run `%s assess` to see the new score.\n", strings.Join(written, ", "), brand.Command)
	return nil
}

func printChangeSet(cmd *cobra.Command, r *assess.Report, cs *engine.ChangeSet) {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s modernize  %s\nNow: level %d %s, score %d/100\n\n", brand.Name, cs.Repo, r.Level, r.LevelTitle, r.Score)
	if len(cs.Files) == 0 {
		fmt.Fprintln(out, "No automatic fixes for this repository.")
	} else {
		fmt.Fprintf(out, "%d changes in %d files:\n", cs.Changes(), len(cs.Files))
		for _, f := range cs.Files {
			for _, x := range f.Fixes {
				fmt.Fprintf(out, "  %-9s %s:%d  %s\n", x.Control, f.Path, x.Line, x.Summary)
			}
		}
		fmt.Fprintln(out)
		for _, f := range cs.Files {
			fmt.Fprint(out, f.Diff)
		}
		fmt.Fprintln(out)
	}
	for _, n := range cs.Notes {
		fmt.Fprintf(out, "Note: %s\n", n)
	}
	if len(cs.Skipped) > 0 {
		fmt.Fprintln(out, "\nNot fixed automatically:")
		for _, s := range cs.Skipped {
			fmt.Fprintf(out, "  %-9s %s: %s\n", s.Control, s.Title, s.Why)
		}
	}
	fmt.Fprintln(out)
}
