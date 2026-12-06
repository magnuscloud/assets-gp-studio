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

type migrateOpts struct {
	dir, to, format string
	apply, yes      bool
	force           bool
	diff            bool
}

func newMigrate() *cobra.Command {
	o := &migrateOpts{}
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Move a pipeline to another CI system as the golden path, with a migration checklist",
		Long: "Read the repository's pipeline (as assess does), map each job to the golden-path jobs on\n" +
			"the CI system given with --to, and generate them with the settings read from the old\n" +
			"pipeline. Not a line-by-line copy: what " + brand.Name + " does not model (custom scripts, plugins,\n" +
			"templates outside the repository) and the variables to recreate are listed in\n" +
			brand.Dir + "/MIGRATION.md. The old pipeline files are kept; remove them yourself once the new\n" +
			"pipeline runs green. Writes nothing unless --apply is given and you confirm.",
		Example: "  " + brand.Command + " migrate --dir ../orders-api --to github-actions\n" +
			"  " + brand.Command + " migrate --dir . --to gitlab-ci --apply",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runMigrate(cmd, o) },
	}
	f := cmd.Flags()
	f.StringVarP(&o.dir, "dir", "d", ".", "repository to migrate")
	f.StringVar(&o.to, "to", "", "CI system to move to: "+strings.Join(engine.CISystems, ", "))
	f.BoolVar(&o.diff, "diff", false, "also print the diff of every file")
	f.BoolVar(&o.apply, "apply", false, "write the new pipeline and MIGRATION.md (after you confirm)")
	f.BoolVarP(&o.yes, "yes", "y", false, "with --apply: do not ask for confirmation")
	f.BoolVar(&o.force, "overwrite-edited", false, "also overwrite existing files the new pipeline would replace")
	f.StringVar(&o.format, "format", "text", "text or json (the plan, for tools)")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func runMigrate(cmd *cobra.Command, o *migrateOpts) error {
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
	pl, err := cat.Migrate(o.dir, r, ac, ts, o.to)
	if err != nil {
		return err
	}
	if o.format == "json" {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(pl); err != nil {
			return err
		}
	} else {
		printMigratePlan(out, pl, o.diff, o.force)
	}
	if !o.apply {
		if o.format == "text" {
			fmt.Fprintln(out, "Nothing was written. Re-run with --apply to write the new pipeline and "+engine.MigrationDoc+".")
		}
		return nil
	}
	if !o.yes {
		if !isTerminal(cmd.InOrStdin()) {
			return errors.New("no terminal to confirm on: re-run with --yes")
		}
		if !confirm(out, bufio.NewReader(cmd.InOrStdin()), "Write the new pipeline?") {
			fmt.Fprintln(out, "Stopped. Nothing was written.")
			return nil
		}
	}
	a, err := engine.ApplyMigration(o.dir, pl, o.force)
	if err != nil {
		return err
	}
	msg := "Wrote " + plural(len(a.Written), "file")
	if n := len(a.Kept); n > 0 {
		msg += fmt.Sprintf(", kept %d existing file(s) as they are (--overwrite-edited replaces them)", n)
	}
	fmt.Fprintf(out, "%s. Next: read %s, then %s/NEXT_STEPS.md.\n", msg, engine.MigrationDoc, brand.Dir)
	return nil
}

func printMigratePlan(out interface{ Write([]byte) (int, error) }, pl *engine.MigratePlan, diff, force bool) {
	w := func(format string, a ...any) { fmt.Fprintf(out, format+"\n", a...) }
	w("%s migrate  %s: %s -> %s", brand.Name, pl.Repo, strings.Join(pl.From, ", "), pl.To)
	w("Assess score %d now, %d with the new pipeline (level %d). Assess read %d%% of the old pipeline.", pl.ScoreBefore, pl.ScoreAfter, pl.LevelAfter, pl.Coverage)
	w("")
	w("Jobs:")
	for _, j := range pl.Jobs {
		to := strings.Join(j.To, ", ")
		if to == "" {
			to = "-"
		}
		note := ""
		if j.Note != "" {
			note = " (" + j.Note + ")"
		}
		w("  %-8s %s (%s:%d) -> %s%s", j.Status, j.Job, j.File, j.Line, to, note)
	}
	if len(pl.Manual) > 0 {
		w("")
		w("Manual work:")
		for _, m := range pl.Manual {
			at := ""
			if m.File != "" {
				at = fmt.Sprintf(" (%s:%d)", m.File, m.Line)
			}
			w("  - %s%s: %s", m.What, at, m.Why)
		}
	}
	if len(pl.Variables) > 0 {
		w("")
		w("Variables and secrets:")
		for _, v := range pl.Variables {
			w("  %-9s %s: %s", v.Status, v.Name, v.Why)
		}
	}
	if len(pl.Keep) > 0 {
		w("")
		w("Kept (remove them yourself once the new pipeline runs green): %s", strings.Join(pl.Keep, ", "))
	}
	for _, n := range pl.Notes {
		w("Note: %s", n)
	}
	w("")
	w("Files:")
	marks := map[string]string{engine.Create: "+", engine.Update: "~", engine.Unchanged: "=", engine.KeepSeed: "=", engine.Edited: "!", engine.Remove: "-", engine.Stale: "!"}
	for _, f := range pl.Files {
		status := f.Status
		if f.Status == engine.Edited && !force {
			status = "exists, kept (--overwrite-edited replaces it)"
		}
		w("  %s %-48s %s", marks[f.Status], f.Path, status)
	}
	if diff {
		for _, f := range pl.Files {
			if f.Diff != "" {
				fmt.Fprint(out, f.Diff)
			}
		}
	}
	w("")
}
