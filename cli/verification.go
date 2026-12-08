package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/internal/brand"
	"github.com/magnuscloud/assets-gp-studio/templates"
)

func newVerification() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "verification",
		Short: "List which pipelines were run end to end on real CI and clouds",
		Long: "List the end-to-end runs recorded in the template set: each CI system and deploy target\n" +
			"that ran green on a real CI system (and, for CI + CD, deployed to every environment).\n" +
			"A run on an older template set still counts while the files it tested are unchanged;\n" +
			"otherwise it shows \"older version\" until it is run again. The starter samples show the same badges.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cat, err := engine.LoadCatalog(templates.FS)
			if err != nil {
				return err
			}
			runs, err := cat.Verifications()
			if err != nil {
				return err
			}
			samples, err := cat.Samples()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(map[string]any{"template_set": cat.TemplateSet, "runs": runs, "samples": samples})
			}
			fmt.Fprintf(out, "End-to-end runs (template set %s)\n\n", cat.TemplateSet)
			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "PIPELINE\tRESULT\tVERIFIED ON\tSTATUS")
			for _, r := range runs {
				fmt.Fprintf(w, "%s\t%s\t%s, %s\t%s\n", pipelineName(cat, r.Verification), engine.BadgeText(r.Level), r.TemplateSet, r.Date, currentText(r.Current))
			}
			w.Flush()
			for _, r := range runs {
				for _, g := range r.Gaps {
					fmt.Fprintf(out, "Not covered by %s: %s\n", r.ID, g)
				}
			}
			fmt.Fprintln(out, "\nStarter samples")
			w = tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			for _, s := range samples {
				status := ""
				if s.Badge.Run != nil {
					status = currentText(s.Badge.Current)
				}
				fmt.Fprintf(w, "%s\t%s\t%s\n", s.ID, engine.BadgeText(s.Badge.Level), status)
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	cmd.AddCommand(newVerificationRecord())
	return cmd
}

func currentText(current bool) string {
	if current {
		return "current"
	}
	return "older version, run again"
}

func pipelineName(cat *engine.Catalog, v engine.Verification) string {
	title := func(section, id string) string {
		if m, err := cat.Module(section, id); err == nil {
			return m.Title
		}
		return id
	}
	if v.Target == engine.NoModule {
		if v.Registry != "" {
			r := title("registry", v.Registry)
			if i := strings.Index(r, " ("); i > 0 {
				r = r[:i]
			}
			return title("ci", v.CI) + " → " + r + " (CI only)"
		}
		return title("ci", v.CI) + " (CI only)"
	}
	return title("ci", v.CI) + " → " + title("deploy", v.Target)
}

type recordOpts struct {
	file, config, id, level, date, where, tested string
	runs, notes, gaps                            []string
}

func newVerificationRecord() *cobra.Command {
	o := &recordOpts{}
	cmd := &cobra.Command{
		Use:   "record",
		Short: "Record a passing end-to-end run in verification.yaml",
		Long: "Record a passing end-to-end run. Run it from a checkout of " + brand.Repository + " at the\n" +
			"template set that was tested, after the CI (and CD) runs went green. --config is the run's\n" +
			engine.ConfigFileName + " with fake names (example-org, example buckets): it is stored in the file\n" +
			"and regenerated later to tell whether the run still holds. A run with the same id is replaced.",
		Example: "  " + brand.Command + " verification record --file templates/verification.yaml --id gha-ecs \\\n" +
			"    --config e2e/ecs.yaml --level ci-cd --tested \"Node.js image to ECS Fargate, DEV, INT and PROD\" \\\n" +
			"    --run https://github.com/example-org/e2e/actions/runs/1 --note \"Signed with keyless cosign, not KMS\"",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runRecord(cmd, o) },
	}
	f := cmd.Flags()
	f.StringVar(&o.file, "file", "templates/"+engine.VerificationFile, "verification file to update")
	f.StringVarP(&o.config, "config", "c", "", "settings the run generated its pipeline from, with fake names (required)")
	f.StringVar(&o.id, "id", "", "id of the run, e.g. github-actions-ecs (required)")
	f.StringVar(&o.level, "level", "", "ci or ci-cd (required)")
	f.StringVar(&o.tested, "tested", "", "what the run covered, in a phrase (required)")
	f.StringVar(&o.date, "date", "", "date of the passing run, YYYY-MM-DD (default today)")
	f.StringArrayVar(&o.runs, "run", nil, "link to a passing CI or CD run (repeatable)")
	f.StringVar(&o.where, "where", "", "where it ran, when there is no link (e.g. local Jenkins in Docker)")
	f.StringArrayVar(&o.notes, "note", nil, "a note shown with the badge (repeatable)")
	f.StringArrayVar(&o.gaps, "gap", nil, "a part the run could not cover, e.g. \"CloudFront\" (repeatable)")
	for _, n := range []string{"config", "id", "level", "tested"} {
		_ = cmd.MarkFlagRequired(n)
	}
	return cmd
}

// verificationHeader is kept at the top of the file on every write.
const verificationHeader = `# End-to-end verification of generated pipelines: which CI system and deploy
# target ran green on a real CI system and cloud, on which template set.
# Written by ` + "`gpstudio verification record`" + ` after a passing run; read by the UI
# (badges on the starter samples) and ` + "`gpstudio verification`" + `.
# config is the run's settings with fake names; fingerprint hashes the files
# they generated (versions left out), so a later template change that alters
# those files shows "verified on an older version" until the run is repeated.
# module: generate (default); modernize and migrate runs will name their sample.
`

func runRecord(cmd *cobra.Command, o *recordOpts) error {
	cat, err := engine.LoadCatalog(templates.FS)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(o.config)
	if err != nil {
		return err
	}
	cfg, err := engine.ParseConfig(b)
	if err != nil {
		return err
	}
	// Plain YAML numbers in the file, not the quoted json.Number strings.
	if j, err := json.Marshal(cfg); err != nil {
		return err
	} else if err := yaml.Unmarshal(j, &cfg); err != nil {
		return err
	}
	fp, err := cat.Fingerprint(cfg)
	if err != nil {
		return err
	}
	ci, _ := lookupString(cfg, "ci", "system")
	target, _ := lookupString(cfg, "deploy", "target")
	if target == "" {
		target = engine.NoModule
	}
	cloud, registry := "", ""
	if target != engine.NoModule {
		cloud, _ = lookupString(cfg, "cloud", "provider")
	} else {
		// A CI-only run ends with the push: it speaks for that registry.
		registry, _ = lookupString(cfg, "registry", "type")
	}
	if o.date == "" {
		o.date = time.Now().Format("2006-01-02")
	}
	v := engine.Verification{
		ID: o.id, CI: ci, Cloud: cloud, Target: target, Registry: registry, Level: o.level, TemplateSet: cat.TemplateSet,
		Date: o.date, Runs: o.runs, Where: o.where, Tested: o.tested, Notes: o.notes, Gaps: o.gaps,
		Fingerprint: fp, Config: cfg,
	}
	if err := v.Check(); err != nil {
		return err
	}

	var doc struct {
		Pipelines []engine.Verification `yaml:"pipelines"`
	}
	if old, err := os.ReadFile(o.file); err == nil {
		if err := yaml.Unmarshal(old, &doc); err != nil {
			return fmt.Errorf("%s: %w", o.file, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	replaced := false
	for i := range doc.Pipelines {
		if doc.Pipelines[i].ID == v.ID {
			doc.Pipelines[i], replaced = v, true
		}
	}
	if !replaced {
		doc.Pipelines = append(doc.Pipelines, v)
	}
	body, err := yaml.MarshalWithOptions(doc, yaml.IndentSequence(true))
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	buf.WriteString(verificationHeader)
	buf.Write(body)
	if err := os.WriteFile(o.file, buf.Bytes(), 0o644); err != nil {
		return err
	}
	verb := "Added"
	if replaced {
		verb = "Replaced"
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s %s: %s, %s on template set %s.\n", verb, v.ID, pipelineName(cat, v), engine.BadgeText(v.Level), v.TemplateSet)
	return nil
}

func lookupString(cfg map[string]any, section, key string) (string, bool) {
	m, _ := cfg[section].(map[string]any)
	s, ok := m[key].(string)
	return strings.TrimSpace(s), ok
}
