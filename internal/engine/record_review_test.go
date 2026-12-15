package engine

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mainline-org/mainline/internal/domain"
)

func TestRecordReviewRequiresMatchingPRAndBotEvidence(t *testing.T) {
	review := func() domain.RecordReview {
		return domain.RecordReview{
			Groups:    []domain.GapGroup{{Kind: "missing_record", PR: 7, Head: "tip", Merge: "merge", Commits: []string{"tip"}}},
			Proposals: []domain.ProposalReview{{CodeCommit: "abc", State: "unknown"}},
		}
	}
	calls := 0
	username, merge := "github-actions[bot]", "merge"
	reader := func(_ context.Context, path string, out any) error {
		calls++
		var body string
		switch {
		case strings.HasSuffix(path, "/pulls/7"):
			body = `{"number":7,"merged":true,"merge_commit_sha":"` + merge + `","base":{"repo":{"full_name":"org/repo"}},"head":{"sha":"tip","repo":{"full_name":"fork/repo"}},"body":"**Intent:** \u0060int_12345678\u0060"}`
		case strings.Contains(path, "/comments?"):
			body = `[{"id":3,"user":{"type":"Bot","login":"` + username + `"},"body":"<!-- mainline:fork-pr-import:v1 -->\n### Mainline fork PR import\n\nStatus: **Mainline fork PR import failed**"}]`
		default:
			body = `[{"number":4,"state":"open","draft":true,"base":{"repo":{"full_name":"org/repo"}},"head":{"sha":"abc"}}]`
		}
		return json.Unmarshal([]byte(body), out)
	}
	sample := review()
	view := &domain.MainlineView{}
	checkGitHub(&sample, view, "https://other.example/org/repo", reader)
	if calls != 0 {
		t.Fatal("untrusted host used")
	}
	check := func(want string) {
		t.Helper()
		rec := review()
		checkGitHub(&rec, view, "git@github.com:org/repo.git", reader)
		if rec.Groups[0].Kind != want || rec.Proposals[0].State != "draft" {
			t.Fatalf("unexpected provenance: %+v", rec)
		}
	}
	check("import_failed")
	username = "another-bot"
	check("missing_record")
	username, merge = "github-actions[bot]", "wrong"
	check("missing_record")
	merge = "merge"
	view.Intents = []domain.IntentView{{IntentID: "int_12345678"}}
	check("missing_record")
}
