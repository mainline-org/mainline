package engine

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mainline-org/mainline/internal/domain"
	"github.com/mainline-org/mainline/internal/gitops"
)

// CoverageReview keeps the individual classifications for Hub and the
// compact gaps response for CLI clients from a single coverage window.
type CoverageReview struct {
	GapsResult
	domain.RecordReview
	Rows []CommitCoverage `json:"-"`
}

func (s *Service) GapsWithReview(github bool) (*CoverageReview, error) {
	if err := s.requireInit(); err != nil {
		return nil, err
	}
	out := &CoverageReview{GapsResult: GapsResult{WindowSize: CoverageWindowSize}}
	view, err := s.Store.ReadMainlineView()
	if err != nil || view == nil {
		return out, err
	}
	cfg, err := s.getTeamConfig()
	if err != nil || cfg == nil {
		return out, err
	}
	out.Rows, err = s.CoverageWindow(CoverageWindowSize, view, cfg)
	if err != nil {
		return nil, err
	}
	out.MainHead = view.MainHead
	out.RecordReview = s.recordReview(out.Rows, view, DefaultStaleProposedAfter, github)
	for _, c := range out.Rows {
		switch c.State {
		case CoverageCovered:
			out.Covered++
		case CoverageSkipped:
			out.Skipped = append(out.Skipped, c)
		case CoverageUncovered:
			out.Uncovered = append(out.Uncovered, GapsEntry{
				Commit: c.Commit, Subject: c.Subject, Author: c.Author, CommittedAt: c.CommittedAt,
				Suggestions: []GapsSuggestion{{Action: "inspect", Applicable: "check the commit and its group before backfilling", Command: "git show --stat " + c.Commit}},
			})
		}
	}
	return out, nil
}

// ProposalReview applies PR evidence to local findings without allowing
// a proposal's age or a missing local branch to imply abandonment.
type ProposalReview struct {
	*DoctorProposalReport
	domain.RecordReview
}

func (s *Service) ReviewProposals(staleAfter time.Duration, github bool) (*ProposalReview, error) {
	if staleAfter <= 0 {
		staleAfter = DefaultStaleProposedAfter
	}
	result, err := s.Doctor(DoctorOptions{Proposals: true, StaleProposedAfter: staleAfter})
	if err != nil {
		return nil, err
	}
	view, err := s.Store.ReadMainlineView()
	if err != nil {
		return nil, err
	}
	out := &ProposalReview{DoctorProposalReport: result.Proposals}
	if view != nil {
		out.RecordReview = s.recordReview(nil, view, staleAfter, github)
	}
	pulls := make(map[string]domain.ProposalReview, len(out.Proposals))
	for _, p := range out.Proposals {
		pulls[p.IntentID] = p
	}
	for i := range out.Findings {
		f := &out.Findings[i]
		if p := pulls[f.IntentID]; p.PR > 0 {
			f.add("open_pull_request", fmt.Sprintf("exact head of %s PR #%d · %s", p.State, p.PR, p.PRURL))
			f.RecommendedAction = "review_open_pr"
		} else if f.RecommendedAction == "pin" {
			continue
		} else {
			f.RecommendedAction = "review_proposal"
			f.Reasons = append(f.Reasons, "PR state unverified. Check with the author before changing the proposal.")
		}
		f.RecommendedCommand = "mainline show " + f.IntentID
	}
	return out, nil
}

// Group only the side of verified two-parent merges introduced to main
// within the coverage window. A second parent can itself merge main, so
// use base..tip rather than subject similarity or adjacent log entries.
func (s *Service) gapGroups(rows []CommitCoverage) []domain.GapGroup {
	byCommit := map[string]CommitCoverage{}
	pending := map[string]bool{}
	for _, row := range rows {
		byCommit[row.Commit] = row
		if row.State == CoverageUncovered {
			pending[row.Commit] = true
		}
	}
	if len(pending) == 0 {
		return nil
	}
	n := "--max-count=" + strconv.Itoa(len(rows))
	merges, _ := s.Git.Run("rev-list", "--parents", "--first-parent", n, rows[0].Commit)
	var out []domain.GapGroup
	for _, line := range strings.Split(merges, "\n") {
		if len(pending) == 0 {
			break
		}
		ids := strings.Fields(line)
		if len(ids) != 3 {
			continue
		}
		merge, base, head := ids[0], ids[1], ids[2]
		pr := gitops.MergePullNumber(byCommit[merge].Subject)
		if pr == 0 {
			continue
		}
		history, err := s.Git.Run("rev-list", "--parents", n, base+".."+head)
		if err != nil {
			continue
		}
		refs := slices.Clone(byCommit[merge].IntentIDs)
		for _, id := range byCommit[head].IntentIDs {
			if !slices.Contains(refs, id) {
				refs = append(refs, id)
			}
		}
		group := domain.GapGroup{Kind: "missing_record", PR: pr, Merge: merge, Head: head, Related: refs}
		if len(refs) > 0 {
			group.Kind = "same_pr"
		}
		for _, row := range strings.Split(history, "\n") {
			parts := strings.Fields(row)
			if len(parts) == 0 || !pending[parts[0]] {
				continue
			}
			sha := parts[0]
			delete(pending, sha)
			if len(parts) > 2 {
				check := group
				check.Kind, check.Commits = "merge_review", []string{sha}
				out = append(out, check)
			} else {
				group.Commits = append(group.Commits, sha)
			}
		}
		if len(group.Commits) > 0 {
			out = append(out, group)
		}
	}
	for _, row := range rows {
		if pending[row.Commit] {
			out = append(out, domain.GapGroup{Kind: "unattributed", Commits: []string{row.Commit}})
		}
	}
	return out
}

// Proposal age is a reason to check, never proof of abandonment.
func (s *Service) recordReview(rows []CommitCoverage, view *domain.MainlineView, staleAfter time.Duration, github bool) domain.RecordReview {
	review := domain.RecordReview{Groups: s.gapGroups(rows)}
	now := time.Now().UTC()
	for _, iv := range view.Intents {
		if iv.Status != domain.StatusProposed {
			continue
		}
		t, err := time.Parse(time.RFC3339, iv.SealedAt)
		if err != nil || now.Sub(t) < staleAfter {
			continue
		}
		review.Proposals = append(review.Proposals, domain.ProposalReview{IntentID: iv.IntentID, CodeCommit: iv.CodeCommit, State: "unknown"})
	}
	if github {
		remote, _ := s.Git.Run("remote", "get-url", "--", s.RemoteName())
		checkGitHub(&review, view, strings.TrimSpace(remote), readGitHub)
	}
	// Surface actionable, specific evidence ahead of generic rechecks.
	slices.SortStableFunc(review.Groups, func(a, b domain.GapGroup) int {
		return priority(a.Kind == "import_failed", b.Kind == "import_failed")
	})
	slices.SortStableFunc(review.Proposals, func(a, b domain.ProposalReview) int {
		return priority(a.PR > 0, b.PR > 0)
	})
	return review
}

func priority(a, b bool) int {
	if a == b {
		return 0
	}
	if a {
		return -1
	}
	return 1
}
