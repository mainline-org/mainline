package hub

import (
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mainline-org/mainline/internal/domain"
	"github.com/mainline-org/mainline/internal/gitops"
)

func TestEvolutionRespectsRevisionRangeAndLifecycle(t *testing.T) {
	root := t.TempDir()
	repo := gitops.NewFromRoot(root)
	git := func(args ...string) string {
		t.Helper()
		out, err := repo.Run(args...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	commit := func(text string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "file"), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
		git("add", "file")
		git("commit", "-qm", text)
		return git("rev-parse", "HEAD")
	}
	git("init", "-q")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.com")
	base := commit("original")
	change := commit("behavior")
	head := commit("ci")
	git("checkout", "-qb", "other", base)
	other := commit("unrelated")
	records := []HubIntent{
		{ID: "old", Status: "merged", CodeCommit: base, MergedMainCommit: base},
		{ID: "proposal", Status: "proposed", CodeCommit: change, BehavioralChanges: []string{"Reject INVALID_BODY"}, APIChanges: []domain.APIChange{{Signature: "PUT /orders/:id", Compatibility: "breaking"}}},
		{ID: "ignored", Status: "merged", CodeCommit: change, FilesTouched: []string{"generated.go"}},
		{ID: "unrelated", Status: "proposed", CodeCommit: other},
		{ID: "gone", Status: "abandoned", CodeCommit: head},
	}
	snapshot := architectureSnapshot{Commit: head, ignoredPaths: map[string]bool{"generated.go": true}, Flows: []architectureFlow{
		{ID: "put", Name: "Update", Route: "public raw method=PUT path=/orders/:id"},
		{ID: "post", Name: "Create", Route: "public method=POST path=/orders/:id"},
	}}
	history, err := evolution(repo, snapshot, base, records)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].ID != "proposal" || !history[0].InRange || history[1].InRange || history[0].Status != "proposed" || strings.Join(history[0].FlowIDs, ",") != "put" {
		t.Fatalf("bad range: %+v", history)
	}
	merged := []HubIntent{{ID: "merged", Status: "merged", CodeCommit: change, MergedMainCommit: head}}
	history, err = evolution(repo, snapshot, change, merged)
	if err != nil || len(history) != 1 || history[0].InRange {
		t.Fatalf("merge re-counted code already at the base: %+v %v", history, err)
	}
	snapshot.Commit = base
	history, err = evolution(repo, snapshot, "", records)
	if err != nil || len(history) != 1 || history[0].ID != "old" {
		t.Fatalf("history leaked future or sibling changes: %+v %v", history, err)
	}
}

func TestFlowComparisonIgnoresLineNumberChurn(t *testing.T) {
	flow := func(ref, behavior string) architectureFlow {
		return architectureFlow{ID: "one", Name: "Submit", Steps: []architectureFlowStep{flowStep("enter", ref)}, Outcomes: []architectureFlowStep{flowStep(behavior, ref)}}
	}
	a := architectureSnapshot{Flows: []architectureFlow{flow("a.go:5", "old")}}
	b := architectureSnapshot{Flows: []architectureFlow{flow("a.go:6", "old")}}
	if got := compareBehavior(a, b); len(got) > 0 {
		t.Fatal(got)
	}
	b.Flows = []architectureFlow{flow("a.go:7", "new")}
	got := compareBehavior(a, b)
	if len(got) != 1 || got[0].Status != "updated" || got[0].Before[0].Label != "old" || got[0].After[0].Label != "new" {
		t.Fatalf("missing branch delta %+v", got)
	}
}

func TestExplainUsesExactEvidenceAndKeepsGuardsDistinct(t *testing.T) {
	in := HubIntent{ID: "intent", Title: "Safer closing", Status: "proposed", Why: "A body could be ignored", BehavioralChanges: []string{"400 INVALID_BODY"}, Decisions: []HubDecision{{Point: "Body", Chose: "Reject it"}}}
	v := architectureView{Snapshot: architectureSnapshot{
		Commit: "revision", Flows: []architectureFlow{{ID: "close", Name: "Close", Steps: []architectureFlowStep{flowStep("accept", "api.go:15")}, Outcomes: []architectureFlowStep{flowStep("400 INVALID_BODY", "api.go:6")}}},
		Rules: []behaviorRule{{Flow: "close", ID: "body", Name: "Reject INVALID_BODY", Origin: "documentation"}}},
		byID:    map[string]HubIntent{"intent": in},
		History: []ChangeEvent{{ID: "intent", Status: "proposed", FlowIDs: []string{"close"}}},
		Guards:  []domain.Constraint{{ID: "g", What: "Keep receipt IDs stable", Files: []string{"api.go"}}},
	}
	for _, query := range []string{"Close", "INVALID_BODY", "api.go", "api.go:15"} {
		got := v.Explain(query, 5)
		if len(got.Flows) != 1 || len(got.Rules) != 1 || len(got.Decisions) != 1 || got.Decisions[0].Status != "proposed" || len(got.Guards) != 1 {
			t.Errorf("%s: missing evidence: %+v", query, got)
		}
	}
	if v.Explain("other.go", 5).Found() {
		t.Error("unrelated evidence matched")
	}
	v.History = append(v.History, ChangeEvent{ID: "sibling"})
	v.byID["sibling"] = HubIntent{Title: "Close a different feature"}
	if got := v.Timeline("Close"); len(got) != 1 || got[0].ID != "intent" {
		t.Fatalf("keyword-only event leaked into the exact flow history: %+v", got)
	}
	v.History[1].FlowIDs = []string{"close"}
	if got := v.Explain("INVALID_BODY", 5); len(got.History) != 1 || got.History[0].ID != "intent" {
		t.Fatalf("unrelated changes to the endpoint were treated as evidence of the error: %+v", got)
	}
}

func TestInsightPagesAndSearchIncludeSourceOutcomesInBothLanguages(t *testing.T) {
	in := HubIntent{ID: "int_body", Status: "proposed", Title: "Check close", APIChanges: []domain.APIChange{{Signature: "CloseOrder()", Compatibility: "breaking"}}, BehavioralChanges: []string{"Return INVALID_BODY"}, Decisions: []HubDecision{{Point: "Empty body", Chose: "Reject it"}}}
	flow := architectureFlow{ID: "orders:close", Name: "CloseOrder", Summary: "Finish an order", Origin: "inferred", Route: "public method=PUT path=/orders", Steps: []architectureFlowStep{flowStep("accept", "a.go:7")}, Outcomes: []architectureFlowStep{flowStep("400 INVALID_BODY", "a.go:4")}, Tests: []flowTest{{Name: "TestEmpty", Evidence: "a_test.go:8"}}}
	model := &HubModel{Intents: []HubIntent{in}, Architecture: &architectureView{
		Snapshot:        architectureSnapshot{Commit: "deadbeef", Flows: []architectureFlow{flow}, Rules: []behaviorRule{{ID: "reject", Name: "INVALID_BODY", Flow: flow.ID, Origin: "documentation", Status: "literal"}}},
		Comparison:      &architectureComparison{Commit: "aabbccdd"},
		BehaviorChanges: []behaviorDelta{{ID: flow.ID, Name: flow.Name, Kind: "flow", Status: "added"}},
		History:         []ChangeEvent{{ID: in.ID, Title: in.Title, Status: in.Status, Commit: "deadbeef", FlowIDs: []string{flow.ID}, InRange: true, APIChanges: in.APIChanges}},
	}}
	dir := t.TempDir()
	if err := writeSite(dir, model); err != nil {
		t.Fatal(err)
	}
	check := func(file string, values ...string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		text := html.UnescapeString(string(data))
		for _, val := range values {
			if !strings.Contains(text, val) {
				t.Errorf("%s missing %s", file, val)
			}
		}
	}
	check("data/search_index.json", "CloseOrder", "INVALID_BODY", "breaking", "TestEmpty")
	check("index.html", "+ Added")
	check("zh/flows.html", "+ 已新增")
	for _, lang := range []string{"", "zh/"} {
		check(lang+"index.html", "CloseOrder", "flows/", "evolution.html")
		check(lang+"behavior.html", "INVALID_BODY")
		check(lang+"evolution.html", "proposed", "breaking")
		check(lang+"decisions.html", "Empty body")
		check(lang+"intents/int_body.html", "INVALID_BODY", "breaking")
		check(lang+flowURL(flow.ID), "INVALID_BODY", "TestEmpty", "Empty body", "int_body.html")
	}
}

func TestExplanationSummaryKeepsTheGuardAndItsDecision(t *testing.T) {
	steps := []architectureFlowStep{
		flowStep("CLI", "cmd.go:1"), flowStep("Service.Refresh", "sync.go:2"),
		flowStep("log", "sync.go:3"), flowStep("read", "sync.go:4"),
		flowStep("rebuild", "sync.go:5"), flowStep("save", "sync.go:6"),
		{Label: "rebuild", When: "saved", Evidence: []string{"sync.go:7"}}, flowStep("done", "sync.go:8"),
	}
	e := Explanation{Query: "refresh", Flows: []architectureFlow{{ID: "r", Name: "Refresh", Steps: steps}},
		Rules:     []behaviorRule{{ID: "fresh", Origin: "team", Flow: "r", Check: &callCheck{Calls: "rebuild", After: "save"}}},
		Decisions: []decisionRecord{{Decisions: []HubDecision{{Point: "unrelated"}, {Point: "Why rebuild?", Chose: "After save"}}}},
	}
	short := e.Brief()
	if len(short.Flows[0].Steps) != 3 || short.Flows[0].Steps[2].When != "saved" || short.Decisions[0].Decisions[0].Point != "Why rebuild?" || len(e.Flows[0].Steps) != 8 {
		t.Fatalf("summary lost the relevant decision or mutated the source: %+v", short)
	}
}

func TestSummaryKeepsChoicesWhenNoSingleDecisionNamesTheCode(t *testing.T) {
	e := Explanation{Query: "BAD_BODY", Decisions: []decisionRecord{{Decisions: []HubDecision{{Point: "Currencies"}, {Point: "Request validation"}}}}}
	if got := e.Brief(); len(got.Decisions[0].Decisions) != 2 {
		t.Fatalf("ambiguous choice should retain both alternatives: %+v", got)
	}
}
