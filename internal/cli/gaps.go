package cli

import (
	"fmt"
	"strings"

	"github.com/mainline-org/mainline/internal/domain"
	"github.com/mainline-org/mainline/internal/engine"
	"github.com/spf13/cobra"
)

const githubReviewHelp = "Use gh to check GitHub PR heads and import evidence (read only)"

var gapsGitHub bool

func init() { gapsCmd.Flags().BoolVar(&gapsGitHub, "github", false, githubReviewHelp) }

// Proposal review is read-only. Leave setup, notes and local draft
// diagnostics with their normal doctor handler.
func registerProposalReview(cmd *cobra.Command) {
	var github bool
	cmd.Flags().BoolVar(&github, "github", false, githubReviewHelp+" with --proposals")
	cmd.Long = `Inspect local drafts for stale or missing branches. Use --fix to delete orphan drafts.
Use --setup to inspect repository wiring or --setup --fix to restore missing refspecs.
Use --notes for read-only notes diagnostics after a history rewrite.
Use --proposals to review older proposals and --github to check open PR heads.
Proposal review never changes records.`
	run := cmd.Run
	cmd.Run = func(cmd *cobra.Command, args []string) {
		if !doctorProposals {
			if github {
				outputError(domain.NewError(domain.ErrInvalidInput, "--github requires --proposals"))
				return
			}
			run(cmd, args)
			return
		}
		if doctorSetup || doctorNotes || doctorFix {
			outputError(domain.NewError(domain.ErrInvalidInput, "--proposals cannot be combined with --setup, --notes or --fix"))
			return
		}
		svc, err := getService()
		if err != nil {
			outputError(err)
			return
		}
		review, err := svc.ReviewProposals(doctorStaleProposedAfter, github)
		if err != nil {
			outputError(err)
			return
		}
		if jsonOutput {
			outputJSON(struct {
				Proposals *engine.ProposalReview `json:"proposals"`
			}{review})
			return
		}
		printReviewSource(review.GitHub)
		renderProposalReport(review.DoctorProposalReport)
	}
}

func printReviewSource(source *domain.ReviewSource) {
	if source == nil {
		fmt.Println("Git evidence only · PR state unknown (add --github to check)")
		return
	}
	fmt.Printf("GitHub %s · %s · %s\n", source.Repository, source.Status, source.CheckedAt)
}

var gapsCmd = &cobra.Command{
	Use:   "gaps",
	Short: "Review commits without direct records, grouped by origin",
	Long: `Inspect direct Git-note coverage on main. Group related commits by
merge ancestry and check proposal age separately. Add --github for read-only
PR evidence. No records, commits or proposal states are changed.`,
	Run: func(cmd *cobra.Command, args []string) {
		svc, err := getService()
		if err != nil {
			outputError(err)
			return
		}
		result, err := svc.GapsWithReview(gapsGitHub)
		if err != nil {
			outputError(err)
			return
		}
		if jsonOutput {
			outputJSON(result)
			return
		}
		printReviewSource(result.GitHub)
		n := result.Covered + len(result.Uncovered)
		fmt.Printf("Direct coverage %d/%d · %d skipped · %d uncovered in %d groups\n", result.Covered, n, len(result.Skipped), len(result.Uncovered), len(result.Groups))
		subject := map[string]string{}
		for _, u := range result.Uncovered {
			subject[u.Commit] = u.Subject
		}
		for _, g := range result.Groups {
			fmt.Print("\n")
			if g.PR > 0 {
				fmt.Printf("PR #%d · ", g.PR)
			}
			switch g.Kind {
			case "same_pr":
				fmt.Printf("Check the PR record once · %s\n", displayArchitectureText(strings.Join(g.Related, ", ")))
			case "merge_review":
				fmt.Println("Check the merge resolution for independent changes")
			case "import_failed":
				fmt.Printf("Import failed · check %s before retrying once\n  %s\n", g.Mentioned, g.CommentURL)
			default:
				fmt.Println("Verify the source and existing records before backfilling")
			}
			if g.PRURL != "" {
				fmt.Println("  " + g.PRURL)
			}
			for _, sha := range g.Commits {
				fmt.Printf("  %s  %s\n", shortHash(sha), displayArchitectureText(subject[sha]))
			}
		}
		if len(result.Proposals) > 0 {
			fmt.Printf("\nProposal checks · %d · outside coverage\n", len(result.Proposals))
			for _, p := range result.Proposals {
				fmt.Printf("  %s · %s", displayArchitectureText(p.IntentID), p.State)
				if p.PR > 0 {
					fmt.Printf(" PR #%d · %s", p.PR, p.PRURL)
				}
				fmt.Println()
			}
			fmt.Println("Run mainline doctor --proposals for details.")
		}
	},
}
