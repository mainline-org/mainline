package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mainline-org/mainline/internal/gitops"
	"github.com/mainline-org/mainline/internal/hub"
	"github.com/spf13/cobra"
)

func newArchitectureCommand() *cobra.Command {
	var ref, base string
	read := func() (*gitops.Git, error) {
		dir, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		return gitops.New(dir)
	}

	cmd := &cobra.Command{
		Use:   "architecture",
		Short: "Inspect system architecture at a Git revision",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			git, err := read()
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
			fmt.Fprintln(cmd.OutOrStdout(), "\nmainline architecture show <component> · mainline architecture --json")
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
			git, err := read()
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
				outputError(fmt.Errorf("unknown architecture component %q", args[0]))
				return
			}
			if jsonOutput {
				outputJSON(map[string]any{"commit": snapshot.Commit, "component": args[0], "graph": graph})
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
		},
	})

	diff := &cobra.Command{
		Use:   "diff",
		Short: "Compare system and team architecture with another Git revision",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			git, err := read()
			if err != nil {
				outputError(err)
				return
			}
			before, err := hub.ReadArchitecture(git, base)
			if err != nil {
				outputError(err)
				return
			}
			after, err := hub.ReadArchitecture(git, ref)
			if err != nil {
				outputError(err)
				return
			}
			diffs := hub.CompareArchitecture(before, after)
			if jsonOutput {
				outputJSON(map[string]any{"commit": after.Commit, "diff": diffs})
				return
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s → %s\n", before.Commit[:12], after.Commit[:12])
			for _, source := range []string{"system", "design", "code"} {
				change := diffs[source]
				fmt.Fprintf(out, "\n%s\n", source)
				if len(change.Added)+len(change.Removed)+len(change.Updated) == 0 {
					fmt.Fprintln(out, "  No architecture changes")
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
		Use:   "flows [id-or-name]",
		Short: "Show inferred business flows with source references",
		Args:  cobra.MaximumNArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			git, err := read()
			if err != nil {
				outputError(err)
				return
			}
			snapshot, err := hub.ReadArchitecture(git, ref)
			if err != nil {
				outputError(err)
				return
			}
			flows := snapshot.Flows[:0]
			for _, flow := range snapshot.Flows {
				if len(args) == 0 || args[0] == flow.ID || args[0] == flow.Name {
					flows = append(flows, flow)
				}
			}
			if len(args) != 0 && len(flows) == 0 {
				outputError(fmt.Errorf("unknown architecture flow %q", args[0]))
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
			}
			for _, flow := range flows {
				fmt.Fprintf(out, "\n%s · %s\n", displayArchitectureText(flow.Name), displayArchitectureText(flow.Route))
				for i, step := range flow.Steps {
					fmt.Fprintf(out, "  %d. %s · %s\n", i+1, displayArchitectureText(step.Label), displayArchitectureText(strings.Join(step.Evidence, ", ")))
				}
			}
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
