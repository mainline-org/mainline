package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/mainline-org/mainline/internal/domain"
	"github.com/mainline-org/mainline/internal/hub"
	"github.com/spf13/cobra"
)

func newArchitectureCommand() *cobra.Command {
	var ref, base string
	cmd := &cobra.Command{
		Use:   "architecture",
		Short: "Inspect system architecture at a Git revision",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			git, err := readArchitectureRepo()
			if err != nil {
				outputError(err)
				return
			}
			snapshot, err := hub.ReadArchitecture(git, ref)
			if err != nil {
				outputError(err)
				return
			}
			if jsonOutput {
				outputJSON(snapshot)
				return
			}
			source, graph := snapshot.Overview()
			fmt.Fprintf(cmd.OutOrStdout(), "Architecture at %s (%s)\n", snapshot.Commit[:12], source)
			const previewLimit = 8
			for i, node := range graph.Nodes {
				if i == previewLimit {
					fmt.Fprintf(cmd.OutOrStdout(), "  … %d more components\n", len(graph.Nodes)-i)
					break
				}
				fmt.Fprintf(cmd.OutOrStdout(), "  %-35s %s\n", displayArchitectureText(node.ID), displayArchitectureText(node.Name))
			}
			for i, edge := range graph.Edges {
				if i == previewLimit {
					fmt.Fprintf(cmd.OutOrStdout(), "  … %d more relationships\n", len(graph.Edges)-i)
					break
				}
				fmt.Fprintf(cmd.OutOrStdout(), "  %s → %s · %s\n", displayArchitectureText(edge.From), displayArchitectureText(edge.To), displayArchitectureText(edge.Label))
			}
			fmt.Fprintln(cmd.OutOrStdout(), "\nmainline architecture show <component> · mainline explain <query> · mainline architecture behavior · mainline architecture evolution")
			if len(snapshot.Flows) > 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "mainline architecture flows")
			}
		},
	}
	cmd.PersistentFlags().StringVar(&ref, "ref", "HEAD", "Git branch or commit to inspect")
	cmd.AddCommand(&cobra.Command{
		Use:   "show <component>",
		Short: "Show a component, its neighbors, and source evidence",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			git, err := readArchitectureRepo()
			if err != nil {
				outputError(err)
				return
			}
			snapshot, err := hub.ReadArchitecture(git, ref)
			if err != nil {
				outputError(err)
				return
			}
			graph, found := snapshot.Component(args[0])
			if !found {
				outputError(domain.NewRecoverableError(domain.ErrInvalidInput, fmt.Sprintf("unknown architecture component %q", args[0]), "run mainline architecture --json to list components"))
				return
			}
			flows := snapshot.ComponentFlows(args[0])
			if jsonOutput {
				outputJSON(map[string]any{"commit": snapshot.Commit, "component": args[0], "graph": graph, "flows": flows})
				return
			}
			out := cmd.OutOrStdout()
			for _, node := range graph.Nodes {
				if !node.Direct {
					continue
				}
				fmt.Fprintf(out, "%s (%s) · %s\n", displayArchitectureText(node.Name), displayArchitectureText(node.ID), snapshot.Commit[:12])
				if node.Description != "" {
					fmt.Fprintln(out, displayArchitectureText(node.Description))
				}
				files := append(append([]string(nil), node.Paths...), node.Evidence...)
				if len(files) == 0 {
					files = node.Files
				}
				writeArchitectureLines(out, files)
				if node.Intent != "" {
					fmt.Fprintf(out, "  Decision: mainline show %s\n", displayArchitectureText(node.Intent))
				}
			}
			for _, edge := range graph.Edges {
				fmt.Fprintf(out, "\n%s → %s · %s\n", displayArchitectureText(edge.From), displayArchitectureText(edge.To), displayArchitectureText(edge.Label))
				writeArchitectureLines(out, edge.Evidence)
				if edge.Intent != "" {
					fmt.Fprintf(out, "  Decision: mainline show %s\n", displayArchitectureText(edge.Intent))
				}
			}
			for _, flow := range flows {
				fmt.Fprintf(out, "\nFlow: %s · %s\n", displayArchitectureText(flow.Name), displayArchitectureText(flow.Signature()))
			}
		},
	})

	diff := &cobra.Command{
		Use:   "diff",
		Short: "Compare system and team architecture with another Git revision",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			git, err := readArchitectureRepo()
			if err != nil {
				outputError(err)
				return
			}
			if strings.TrimSpace(base) == "" {
				outputError(domain.NewError(domain.ErrInvalidInput, "--base must not be empty"))
				return
			}
			report, err := hub.ReadReport(git, ref, base)
			if err != nil {
				outputError(err)
				return
			}
			diffs := report.Diff
			if jsonOutput {
				outputJSON(map[string]any{"commit": report.Snapshot.Commit, "diff": diffs, "behavior_changes": report.BehaviorChanges, "recorded_changes": report.Changes(), "range": report.Range})
				return
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s → %s\n", short12(report.Comparison.Commit), short12(report.Snapshot.Commit))
			if r := report.Range; r != nil {
				if r.PR > 0 {
					fmt.Fprintf(out, "PR #%d · ", r.PR)
				}
				fmt.Fprintf(out, "%s · %d non-merge commits\n", displayArchitectureText(r.Base), r.Commits)
			}
			fmt.Fprintln(out, "\nBehavior and interface evidence")
			if len(report.BehaviorChanges) == 0 {
				fmt.Fprintln(out, "  No detected flow, state or rule differences")
			}
			for _, delta := range report.BehaviorChanges {
				fmt.Fprintf(out, "  %s %s · %s\n", delta.Status, delta.Kind, displayArchitectureText(delta.Name))
				for _, step := range delta.Before {
					fmt.Fprintln(out, "    - "+displayArchitectureText(strings.TrimSpace(step.Label+" "+step.When)))
				}
				for _, step := range delta.After {
					fmt.Fprintln(out, "    + "+displayArchitectureText(strings.TrimSpace(step.Label+" "+step.When)))
				}
			}
			fmt.Fprintln(out, "\nRecorded changes in this range")
			changes := report.Changes()
			if len(changes) == 0 {
				fmt.Fprintln(out, "  No matching change records. Behavior may still have changed.")
			}
			writeHistory(out, changes, true)
			for _, source := range []string{"system", "design", "code"} {
				change := diffs[source]
				fmt.Fprintf(out, "\n%s\n", source)
				if len(change.Added)+len(change.Removed)+len(change.Updated) == 0 {
					fmt.Fprintln(out, "  No structural changes detected")
				}
				for _, item := range change.Added {
					fmt.Fprintf(out, "  + %s\n", displayArchitectureText(item))
				}
				for _, item := range change.Removed {
					fmt.Fprintf(out, "  - %s\n", displayArchitectureText(item))
				}
				for _, item := range change.Updated {
					fmt.Fprintf(out, "  ~ %s\n", displayArchitectureText(item))
				}
			}
		},
	}
	diff.Flags().StringVar(&base, "base", "HEAD^", "base Git branch or commit")
	cmd.AddCommand(diff, &cobra.Command{
		Use:   "flows [id-or-name...]",
		Short: "Show inferred and team-authored flows with source references",
		Args:  cobra.ArbitraryArgs,
		Run: func(cmd *cobra.Command, args []string) {
			git, err := readArchitectureRepo()
			if err != nil {
				outputError(err)
				return
			}
			snapshot, err := hub.ReadArchitecture(git, ref)
			if err != nil {
				outputError(err)
				return
			}
			name := strings.Join(args, " ")
			flows := snapshot.Flows[:0]
			for _, flow := range snapshot.Flows {
				if len(args) == 0 || name == flow.ID || strings.EqualFold(name, flow.Name) || flow.Executable != "" && name == flow.Executable+" "+flow.Name {
					flows = append(flows, flow)
				}
			}
			if len(args) != 0 && len(flows) == 0 {
				outputError(domain.NewRecoverableError(domain.ErrInvalidInput, fmt.Sprintf("unknown architecture flow %q", name), "run mainline architecture flows to list flows"))
				return
			}
			if jsonOutput {
				outputJSON(map[string]any{"commit": snapshot.Commit, "flows": flows})
				return
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Business flows at %s\n", snapshot.Commit[:12])
			if len(flows) == 0 {
				fmt.Fprintln(out, "No supported flows detected")
			} else if len(args) == 0 {
				for _, f := range flows {
					fmt.Fprintf(out, "  %s · %s [%s] · %d steps · %d related tests\n", displayArchitectureText(f.Name), displayArchitectureText(f.Signature()), displayArchitectureText(f.Origin), len(f.Steps), len(f.Tests))
				}
				fmt.Fprintln(out, "\nmainline architecture flows <id-or-name> · mainline explain <id-or-name>")
				return
			}
			writeBehavior(out, hub.Explanation{Flows: flows})
		},
	})
	var limit int
	evolution := &cobra.Command{
		Use: "evolution [flow-or-file...]", Short: "Trace changes reachable from the selected revision", Args: cobra.ArbitraryArgs,
		Run: func(cmd *cobra.Command, args []string) {
			git, err := readArchitectureRepo()
			if err != nil {
				outputError(err)
				return
			}
			if limit < 1 {
				outputError(domain.NewError(domain.ErrInvalidInput, "--limit must be positive"))
				return
			}
			report, err := hub.ReadReport(git, ref, "")
			if err != nil {
				outputError(err)
				return
			}
			history := report.History
			if len(args) != 0 {
				history = report.Timeline(strings.Join(args, " "))
			}
			history = history[:min(limit, len(history))]
			if jsonOutput {
				outputJSON(map[string]any{"commit": report.Snapshot.Commit, "history": history})
				return
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Recorded history at %s (current lifecycle labels)\n", short12(report.Snapshot.Commit))
			if len(history) == 0 {
				fmt.Fprintln(out, "No matching change records")
			}
			writeHistory(out, history, true)
		},
	}
	evolution.Flags().IntVar(&limit, "limit", 10, "Maximum records, newest first")
	cmd.AddCommand(evolution, &cobra.Command{
		Use: "behavior", Short: "Inspect state transitions, rule checks and current human guards", Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			git, err := readArchitectureRepo()
			if err != nil {
				outputError(err)
				return
			}
			report, err := hub.ReadReport(git, ref, "")
			if err != nil {
				outputError(err)
				return
			}
			result := hub.Explanation{Commit: report.Snapshot.Commit, States: report.Snapshot.States, Rules: report.Snapshot.Rules, Guards: report.Guards}
			if jsonOutput {
				outputJSON(result)
				return
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Behavior at %s · source checks do not establish runtime behavior\n", short12(result.Commit))
			if !result.Found() {
				fmt.Fprintln(out, "No supported rules or transitions detected")
			}
			writeBehavior(out, result)
		},
	})
	return cmd
}

func writeArchitectureLines(out io.Writer, lines []string) {
	for _, line := range lines {
		fmt.Fprintf(out, "  %s\n", displayArchitectureText(line))
	}
}

func displayArchitectureText(value string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || (r >= 127 && r <= 159) {
			return ' '
		}
		return r
	}, value)
}
