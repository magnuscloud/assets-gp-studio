package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/engine/assess"
	"github.com/magnuscloud/assets-gp-studio/internal/brand"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

type reportOpts struct {
	dir, config, out string
	noAssess         bool
}

func newReport() *cobra.Command {
	o := &reportOpts{}
	cmd := &cobra.Command{
		Use:   "report [project]",
		Short: "Write an HTML report of a project's pipeline; changes nothing",
		Long: "Write a self-contained HTML page about a project's pipeline for the people who review it:\n" +
			"what it runs, its quality gates, the cloud identities and what each may do, the environments,\n" +
			"the settings to create, the pinned images and the generated files. It also assesses the\n" +
			"project folder (as `" + brand.Command + " assess` does) and lists any gaps, unless --no-assess.\n" +
			"The page loads nothing from the network.",
		Example: "  " + brand.Command + " report orders-api -o orders-api.html\n" +
			"  " + brand.Command + " report --dir . -o pipeline-report.html",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return runReport(cmd, o, args) },
	}
	f := cmd.Flags()
	f.StringVarP(&o.dir, "dir", "d", "", "project folder (default "+brand.OutputDir+"/<project>, or the current folder if it holds "+engine.ConfigFileName+")")
	f.StringVarP(&o.config, "config", "c", "", "settings file (default <folder>/"+engine.ConfigFileName+")")
	f.StringVarP(&o.out, "out", "o", "", "write the page to this file instead of the terminal")
	f.BoolVar(&o.noAssess, "no-assess", false, "leave the Assess summary of the project folder out")
	return cmd
}

func runReport(cmd *cobra.Command, o *reportOpts, args []string) error {
	dir, err := projectFolder(o.dir, args)
	if err != nil && o.config != "" && o.dir == "" && len(args) == 0 {
		dir, err = ".", nil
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
	r, err := cat.Generate(cfg)
	if err != nil {
		return err
	}
	var a *assess.Report
	if !o.noAssess {
		ac, err := assess.LoadCatalogue(templates.FS)
		if err != nil {
			return err
		}
		ts, err := assess.LoadTools(templates.FS)
		if err != nil {
			return err
		}
		if a, err = assess.Assess(dir, ac, ts, assess.Options{NoSnippets: true}); err != nil {
			return err
		}
	}
	page, err := r.ReportHTML(a)
	if err != nil {
		return err
	}
	if o.out == "" {
		_, err = cmd.OutOrStdout().Write(page)
		return err
	}
	if err := os.WriteFile(o.out, page, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Report on %s written to %s.\n", r.Pipeline.Project, o.out)
	return nil
}
