package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mainline-org/mainline/internal/domain"
	"github.com/mainline-org/mainline/internal/gitops"
	"github.com/mainline-org/mainline/internal/hub"
	"github.com/spf13/cobra"
)

func readArchitectureRepo() (*gitops.Git, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return gitops.New(dir)
}

func newExplainCommand() *cobra.Command {
	var ref, scenario string
	var limit int
	var full bool
	cmd := &cobra.Command{
		Use:     "explain <flow|symbol|error-code|file|component>",
		Short:   "Connect source evidence to behavior, decisions, guards, and tests",
		Example: "  mainline explain sync\n  mainline explain internal/engine/sync.go --json",
		Args:    cobra.MinimumNArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			repo, err := readArchitectureRepo()
			if err != nil {
				outputError(err)
				return
			}
			if limit < 1 {
				outputError(domain.NewError(domain.ErrInvalidInput, "--limit must be positive"))
				return
			}
			report, err := hub.ReadReport(repo, ref, "")
			if err != nil {
				outputError(err)
				return
			}
			result := report.Explain(strings.Join(args, " "), limit)
			if !result.Found() {
				outputError(domain.NewRecoverableError(domain.ErrInvalidInput,
					fmt.Sprintf("no source or recorded change matches %q at %s", result.Query, short12(result.Commit)),
					"run mainline architecture flows or specify another revision with --ref"))
				return
			}
			if scenario != "" {
				result.Selected = result.Scenario(scenario)
				if result.Selected == nil {
					outputError(domain.NewError(domain.ErrInvalidInput, "select one flow and a scenario listed by mainline explain <flow> --json"))
					return
				}
			}
			if jsonOutput {
				outputJSON(result)
				return
			}
			if !full {
				result = result.Brief()
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s · %s\n", displayArchitectureText(result.Query), short12(result.Commit))
			for _, n := range result.Components {
				fmt.Fprintf(out, "%s · %s\n", displayArchitectureText(n.Name), displayArchitectureText(n.Description))
			}
			if full || len(result.Flows) == 0 {
				for _, s := range result.Symbols {
					fmt.Fprintf(out, "  %s · %s\n", displayArchitectureText(s.Name), displayArchitectureText(s.Evidence))
				}
			}
			writeBehavior(out, result)
			for _, r := range result.Decisions {
				kind := "Recorded decision"
				if r.Match == "file" || r.Match == "keyword" {
					kind = "Related record"
				}
				fmt.Fprintf(out, "\n%s · %s [%s] · %s\n", kind, displayArchitectureText(r.ID), displayArchitectureText(r.Status), displayArchitectureText(r.Match))
				for _, d := range r.Decisions {
					fmt.Fprintf(out, "  %s → %s\n", displayArchitectureText(d.Point), displayArchitectureText(d.Chose))
					if d.Rationale != "" {
						reason := d.Rationale
						if !full {
							reason = truncate(reason, 240)
						}
						fmt.Fprintf(out, "    %s\n", displayArchitectureText(reason))
					}
				}
				if r.Why != "" {
					why := r.Why
					if !full {
						why = truncate(why, 240)
					}
					fmt.Fprintf(out, "  Why: %s\n", displayArchitectureText(why))
				}
			}
			writeHistory(out, result.History, false)
			if !full && (len(result.Flows) > 0 || len(result.Decisions) > 0) {
				fmt.Fprintln(out, "\nUse --full for the source sequence and all decision details, or --json for structured evidence.")
			}
		},
	}
	cmd.Flags().StringVar(&ref, "ref", "HEAD", "Git snapshot to inspect")
	cmd.Flags().IntVar(&limit, "limit", 3, "Maximum related decisions and source symbols")
	cmd.Flags().BoolVar(&full, "full", false, "Show the full source sequence and decision details")
	cmd.Flags().StringVar(&scenario, "scenario", "", "Project a checked condition (changed, no-change, disabled, without-repeat)")
	return cmd
}

func writeBehavior(out io.Writer, result hub.Explanation) {
	safe := displayArchitectureText
	for _, flow := range result.Flows {
		fmt.Fprintf(out, "\n%s · %s [%s]\n", safe(flow.Name), safe(flow.Route), safe(flow.Origin))
		if flow.Summary != "" {
			fmt.Fprintln(out, safe(flow.Summary))
		}
		for _, outcome := range flow.Outcomes {
			fmt.Fprintf(out, "  · %s · %s\n", safe(outcome.Label), safe(strings.Join(outcome.Evidence, ", ")))
			if outcome.When != "" {
				fmt.Fprintln(out, "    if "+safe(outcome.When))
			}
		}
		if flow.Branches {
			fmt.Fprintln(out, "  Handler call sites · alternatives, not a sequence")
		} else if flow.Partial {
			fmt.Fprintln(out, "  Entry and handler only · subsequent behavior unresolved")
		}
		if p := result.Selected; p != nil {
			fmt.Fprintf(out, "  Static projection · %s · %s × %d\n", safe(p.Condition), safe(p.Operation), p.Calls)
			if p.WouldBreak {
				fmt.Fprintf(out, "  Removing this call would violate %s · the selected code is unchanged\n", safe(p.Rule))
			}
		} else if len(flow.Scenarios) > 0 {
			var ids []string
			for _, p := range flow.Scenarios {
				ids = append(ids, p.ID)
			}
			fmt.Fprintf(out, "  Static projection · --scenario %s\n", strings.Join(ids, " | "))
		}
		for i, step := range flow.Steps {
			when := ""
			if step.When != "" {
				when = "  if " + safe(step.When)
			}
			prefix := fmt.Sprintf("%d.", i+1)
			if flow.Branches {
				prefix = "·"
			}
			if step.Argument != "" {
				prefix = safe(step.Argument) + " →"
			}
			if p := result.Selected; p != nil && p.Skips(step) {
				prefix += " [skip]"
			}
			fmt.Fprintf(out, "  %s %s%s · %s\n", prefix, safe(step.Label), when, safe(strings.Join(step.Evidence, ", ")))
		}
		if len(flow.Tests) > 0 {
			fmt.Fprintln(out, "  Related tests (not execution results)")
			for _, test := range flow.Tests[:min(len(flow.Tests), 5)] {
				fmt.Fprintf(out, "    %s · %s\n", safe(test.Name), safe(test.Evidence))
			}
			if len(flow.Tests) > 5 {
				fmt.Fprintf(out, "    … %d more in --json\n", len(flow.Tests)-5)
			}
		}
	}
	for _, state := range result.States {
		fmt.Fprintf(out, "\n%s [%s]\n", safe(state.Name), safe(state.Origin))
		for _, tr := range state.Transitions {
			fmt.Fprintf(out, "  %s → %s · %s · %s\n", safe(tr.From), safe(tr.To), safe(tr.When), safe(strings.Join(tr.Evidence, ", ")))
		}
	}
	for _, rule := range result.Rules {
		fmt.Fprintf(out, "\n[%s · %s] %s\n", safe(rule.Origin), safe(rule.Status), safe(rule.Name))
		if rule.Why != "" {
			fmt.Fprintln(out, "  "+safe(rule.Why))
		}
		if rule.When != "" {
			fmt.Fprintln(out, "  if "+safe(rule.When))
		}
		if check := rule.Check; check != nil {
			fmt.Fprintf(out, "  %s · %s × ≥%d", safe(check.Function), safe(check.Calls), check.MinCalls)
			if check.After != "" {
				fmt.Fprint(out, " · after "+safe(check.After))
			}
			fmt.Fprintln(out)
		}
		writeArchitectureLines(out, rule.Evidence)
		if rule.Intent != "" {
			fmt.Fprintln(out, "  Decision: mainline show "+safe(rule.Intent))
		}
	}
	for _, guard := range result.Guards {
		fmt.Fprintf(out, "\nCurrent human guard %s · %s · %s\n", safe(guard.ID), safe(guard.What), safe(guard.Why))
	}
}

func writeHistory(out io.Writer, events []hub.ChangeEvent, full bool) {
	safe := displayArchitectureText
	for _, e := range events {
		fmt.Fprintf(out, "\n%s · %s [%s] %s\n", short12(e.Commit), safe(e.ID), safe(e.Status), safe(e.Title))
		if !full {
			continue
		}
		for _, api := range e.APIChanges {
			fmt.Fprintf(out, "  %s %s [%s] %s\n", safe(api.Kind), safe(api.Surface), safe(api.Compatibility), safe(api.Signature))
		}
		for _, model := range e.DataModelChanges {
			fmt.Fprintf(out, "  %s model [%s] %s · %s\n", safe(model.Kind), safe(model.Compatibility), safe(model.Name), safe(model.MigrationNotes))
		}
		writeArchitectureLines(out, e.BehavioralChanges)
		for _, note := range e.MigrationNotes {
			fmt.Fprintln(out, "  Migration: "+safe(note))
		}
	}
}
