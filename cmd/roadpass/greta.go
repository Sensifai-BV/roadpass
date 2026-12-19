package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/sensifai/roadpass/internal/analytics"
	"github.com/sensifai/roadpass/internal/config"
	"github.com/sensifai/roadpass/internal/demo"
	"github.com/sensifai/roadpass/internal/greta"
)

// cmdGreta computes an organisation's figures for one project, shows what each
// stored GRETA scenario would receive, and (without -dry-run) asks GRETA to
// assess both scenarios and stores the answers.
func cmdGreta(ctx context.Context, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("greta", flag.ExitOnError)
	org := fs.String("org", demo.OrgID, "organisation id")
	project := fs.String("project", "", `road name ("" = every finished section; -list shows them)`)
	list := fs.Bool("list", false, "list the organisation's projects and exit")
	days := fs.Int("days", 3650, "look back this many days")
	dry := fs.Bool("dry-run", false, "show the figures and overrides; do not call API #2")
	asJSON := fs.Bool("json", false, "print JSON")
	tplFile := fs.String("templates", "", "JSON array of subject templates to use instead of API #1 (offline planning)")
	_ = fs.Parse(args)

	st, ch, err := openAll(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	defer ch.Close()
	svc := &greta.Service{St: st, CH: ch, Client: greta.New(cfg.GretaBaseURL, cfg.GretaToken)}
	if *tplFile != "" {
		b, err := os.ReadFile(*tplFile)
		if err != nil {
			return err
		}
		if svc.Preset, err = greta.LoadTemplates(b); err != nil {
			return fmt.Errorf("%s: %w", *tplFile, err)
		}
	}
	to := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
	rg := analytics.Range{From: to.AddDate(0, 0, -*days), To: to}

	if *list {
		ps, err := svc.Projects(ctx, analytics.Scope{OrgID: *org}, rg)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "PROJECT\tSECTIONS\tASPHALT t")
		for _, p := range ps {
			fmt.Fprintf(tw, "%s\t%d\t%.1f\n", p.Name, p.Sections, p.AsphaltT)
		}
		return tw.Flush()
	}

	if *dry {
		f, err := svc.Figures(ctx, *org, *project, rg)
		if err != nil {
			return err
		}
		var plans []greta.Plan
		if svc.Client.Configured() || svc.Preset != nil {
			plans = svc.Plans(ctx, f)
		}
		if *asJSON {
			return json.NewEncoder(os.Stdout).Encode(map[string]any{"figures": f, "plans": plans})
		}
		printFigures(f)
		for _, p := range plans {
			printPlan(p)
		}
		if plans == nil {
			fmt.Println("\nGRETA_TOKEN is not set: the templates were not read, so no overrides are shown.")
		}
		return nil
	}

	run, err := svc.Assess(ctx, *org, *project, "cli", rg)
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(run)
	}
	printFigures(run.Figures)
	for _, a := range run.Assessments {
		printPlan(a.Plan)
		if a.Error != "" {
			continue
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "  IMPACT\tVALUE\tUNIT")
		for _, r := range a.Results {
			fmt.Fprintf(tw, "  %s\t%g\t%s\n", r.Name, r.Value, r.Unit)
		}
		_ = tw.Flush()
	}
	fmt.Printf("\nstored as run %s\n", run.ID)
	return nil
}

func printFigures(f greta.Figures) {
	fmt.Printf("%s (%s): %d finished sections, %.1f t of mix\n", f.Project, f.Country, f.Sections, f.AsphaltT)
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "  FIGURE\tVALUE\tPROVENANCE\tRECORDS\tBASIS")
	for _, k := range []string{greta.FigBinder, greta.FigDosage, greta.FigRecycled, greta.FigRecycledPer, greta.FigRejectPerT, greta.FigLandfill, greta.FigHeat, greta.FigDeliveryKm} {
		if v, ok := f.Values[k]; ok {
			fmt.Fprintf(tw, "  %s\t%.6g %s\t%s\t%d\t%s\n", k, v.Value, v.Unit, v.Provenance, v.Records, v.Basis)
		}
	}
	_ = tw.Flush()
}

func printPlan(p greta.Plan) {
	fmt.Printf("\n%s (scenario %s)\n", p.Scenario.Name, p.Scenario.ScenarioID)
	if p.Error != "" {
		fmt.Println("  error:", p.Error)
		return
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "  PARAMETER\tTEMPLATE\tSENT\tPROVENANCE")
	for _, o := range p.Overrides {
		v := o.Value
		if o.Label != "" {
			v = o.Label
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", strings.TrimSpace(o.Name+" "+paren(o.Alias)), o.Template, v, o.Provenance)
	}
	_ = tw.Flush()
	if len(p.Kept) > 0 {
		var names []string
		for _, k := range p.Kept {
			names = append(names, k.Name)
		}
		fmt.Println("  kept at the stored value (no figure in the records):", strings.Join(names, ", "))
	}
}

func paren(s string) string {
	if s == "" {
		return ""
	}
	return "(" + s + ")"
}
