package hub

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFlowContractsAndTestsAreSeparateFromInferredSteps(t *testing.T) {
	s := newSystemScan()
	s.scan("orders/orders.go", []byte(`package orders
// Cancel cancels an order.
// A non-empty request returns 400 UNEXPECTED_BODY. An accepted request returns 202.
//encore:api public method=PUT path=/orders/:id/cancel
func Cancel() {
 if invalid { return &APIError{Reason:"UNEXPECTED_BODY"} }
 order.cancel()
}
func (o *order) cancel() { o.CompletedAt = &now }
func orderStatus(completedAt *time.Time) string {
 if completedAt != nil { return "COMPLETE" }
 return "PENDING"
}
`))
	s.scanTests("orders/handler_test.go", []byte(`package orders
func TestRequest(t *testing.T) { check("UNEXPECTED_BODY") }
func TestCancel(t *testing.T) { Cancel() }
func TestOther(t *testing.T) { unrelated() }
`))
	flows := s.flows()
	if len(flows) != 1 || flows[0].Name != "Cancel" {
		t.Fatalf("endpoint without Signal lost: %+v", flows)
	}
	flow := flows[0]
	if len(flow.Outcomes) != 2 || !strings.Contains(flow.Outcomes[0].Label, "UNEXPECTED_BODY") || len(flow.Outcomes[0].Evidence) < 2 {
		t.Fatalf("missing documented branch and implementation link: %+v", flow.Outcomes)
	}
	if flow.Outcomes[0].When != "invalid" || flow.Outcomes[1].When != "" {
		t.Fatalf("only the matching literal has a branch: %+v", flow.Outcomes)
	}
	if len(flow.Tests) != 2 || flow.Tests[0].Name != "TestRequest" || flow.Tests[1].Name != "TestCancel" {
		t.Fatalf("unexpected test associations: %+v", flow.Tests)
	}
	snapshot := architectureSnapshot{Commit: "abc", Flows: flows}
	if err := snapshot.applyDesign(designDocument{}, s, nil); err != nil {
		t.Fatal(err)
	}
	ctx := snapshot.QueryContext("UNEXPECTED_BODY")
	if ctx == nil || len(ctx.Flows) != 1 || ctx.Flows[0].Name != "Cancel" || len(ctx.Rules) != 1 || snapshot.QueryContext("everything") != nil {
		t.Fatalf("unexpected lookup: %+v", ctx)
	}
	states := s.stateMachines()
	if len(states) != 1 || states[0].Transitions[0].From != "PENDING" || states[0].Transitions[0].To != "COMPLETE" {
		t.Fatalf("unexpected states: %+v", states)
	}
}

func TestDocumentedCodesExposeUnambiguousConditionsOnly(t *testing.T) {
	s := newSystemScan()
	s.scan("orders/orders.go", []byte(`package orders
// Update edits an order. Returns 409 ALREADY_BILLED. Returns 400 BAD_BODY.
// Returns 503 TRY_AGAIN.
//encore:api public method=PUT path=/orders/:id
func Update() {
 if _, err := read(r); err != nil { fail("BAD_BODY") }
 switch {
 case errors.Is(err, billed):
   fail("ALREADY_BILLED")
 case errors.Is(err, retry):
   fail("TRY_AGAIN")
 }
 if busy { fail("TRY_AGAIN") }
}
`))
	got := s.flows()[0].Outcomes
	if len(got) != 3 || got[0].When != "errors.Is(err, billed)" ||
		!strings.Contains(got[1].When, "read(r)") || !strings.Contains(got[1].When, "err != nil") ||
		got[2].When != "" {
		t.Fatalf("ambiguous or incorrect condition: %+v", got)
	}
}

func TestReceiptAlternativesRequireMatchingStatusWrites(t *testing.T) {
	s := newSystemScan()
	s.scan("demo/api.go", []byte(`package demo
// Result checks a job in UTC. Send USD values by PUT.
// PENDING means still working. APPLIED means the job succeeded.
// REJECTED includes the failure reason.
//encore:api public method=GET path=/jobs/:id
func Result() { lookup() }
const ( pending = "PENDING"; applied = "APPLIED"; rejected = "REJECTED" )
func lookup() response { return response{Status:pending} }
func wrong() unrelated {return unrelated{Status:applied}}
`))
	flows := s.flows()
	if len(flows) != 1 || len(flows[0].Outcomes) != 3 || len(s.stateMachines(flows...)) != 0 {
		t.Fatalf("unrelated fields or prose were treated as outcomes: %+v", flows)
	}
	s.scan("demo/job.go", []byte(`package demo
func run() response {
 if bad {return response{Status:rejected}}
 return response{Status:applied}
}
`))
	states := s.stateMachines(flows...)
	if len(states) != 1 || len(states[0].Transitions) != 2 || states[0].Transitions[0].From != "PENDING" ||
		states[0].Transitions[0].To != "APPLIED" || states[0].Transitions[1].To != "REJECTED" ||
		states[0].Flow != flows[0].ID || states[0].Origin != "inferred" {
		t.Fatalf("incorrect receipt machine: %+v", states)
	}
}

func TestReferencedErrorLinksCauseAndTestsWithoutGuessing(t *testing.T) {
	s := newSystemScan()
	s.scan("orders/api.go", []byte(`package orders
import e "errors"
// Submit edits an order. Returns 409 ALREADY_BILLED.
//encore:api public method=POST path=/orders
func Submit() { switch { case e.Is(err, errBilled): fail("ALREADY_BILLED") } }
`))
	s.scan("orders/billing.go", []byte(`package orders
func check() error { if item.ID == id { return errBilled }; return nil }
`))
	s.scanTests("orders/billing_test.go", []byte(`package orders
func TestDuplicate(t *testing.T) { if !errors.Is(check(), errBilled) { t.Fatal() } }
`))
	f := s.flows()[0]
	if f.Outcomes[0].When != "item.ID == id" || len(f.Outcomes[0].Evidence) != 3 ||
		len(f.Tests) != 1 || f.Tests[0].Match != "errBilled" {
		t.Fatalf("missing link to actual branch: %+v", f)
	}
	s.scan("orders/other.go", []byte(`package orders
func other() error { if owner == user { return errBilled }; return nil }
`))
	if got := s.flows()[0].Outcomes[0]; got.When != "e.Is(err, errBilled)" || len(got.Evidence) != 2 {
		t.Fatalf("must not choose one of two possible causes: %+v", got)
	}
}

func TestCobraFlowRetainsConditionalRepeatedCallAndRejectsAmbiguity(t *testing.T) {
	s := newSystemScan()
	s.scan("cmd/root.go", []byte(`package cmd
import c "github.com/spf13/cobra"
var refresh = &c.Command{Use:"refresh [repo]", Short:"Refresh indexes", RunE: func(cmd *c.Command, args []string) error {
 return svc.Refresh()
}}
`))
	s.scan("engine/update.go", []byte(`package engine
func (svc *Service) Refresh() error {
 svc.rebuild()
 if count>0 { svc.rebuild() }
 return nil
}
`))
	flows := s.flows()
	if len(flows) != 1 || flows[0].Name != "refresh" || len(flows[0].Steps) != 4 || flows[0].Steps[3].When != "count > 0" {
		t.Fatalf("lost repeated call or condition: %+v", flows)
	}
	lanes := flows[0].Lanes()
	if strings.Join(lanes, ",") != "Shell,CLI,Service" || flows[0].Steps[3].To != "Service" {
		t.Fatalf("wrong command participants: %+v", lanes)
	}
	s.scan("other/other.go", []byte("package other\nfunc (s Service) Refresh() {}\n"))
	for _, flow := range s.flows() {
		encoded, _ := json.Marshal(flow)
		if strings.Contains(string(encoded), "rebuild") {
			t.Fatalf("ambiguous methods should not be joined: %s", encoded)
		}
	}

	s.scan("cmd/root2.go", []byte(`package cmd
import "github.com/spf13/cobra"
func service() *engine.Service {return nil}
var reload = &cobra.Command{Use:"reload", Run:func(){ svc:=service(); svc.Reload() }}`))
	s.scan("engine/refresh.go", []byte("package engine\nfunc (s *Service) Reload() {s.rebuild()}\nfunc (s Hook) Reload(){s.wrong()}"))
	flows = s.flows()
	if len(flows) != 1 || flows[0].Name != "reload" || flows[0].Steps[2].Label != "rebuild" {
		t.Fatalf("did not resolve constructor return type: %+v", flows)
	}
}

func TestRelatedReadsAreRestrictedToTheResource(t *testing.T) {
	s := newSystemScan()
	s.scan("orders/api.go", []byte(`package orders
//encore:api public method=PUT path=/orders/:id/cancel
func Cancel() {}
//encore:api public method=GET path=/orders/:id
func Get() {}
//encore:api public method=POST path=/orders/:id/requests
func Submit() {}
//encore:api public method=GET path=/orders/:id/requests/:receipt
func Receipt() {}
//encore:api public method=GET path=/orders/:id/requests/:receipt/audit
func Audit() {}
`))
	for _, f := range s.flows() {
		want := map[string]string{"Cancel": "orders:Get", "Submit": "orders:Receipt"}[f.Name]
		if got := strings.Join(f.FollowUps, ","); got != want {
			t.Errorf("%s: got %q, want %q", f.Name, got, want)
		}
	}
}

func TestVersionedRulesCheckTheSelectedCodeWithoutPromotingGuards(t *testing.T) {
	s := newSystemScan()
	s.scan("app/sync.go", []byte(`package app
func (s Service) Refresh() { s.rebuild(); if changed { s.rebuild() } }`))
	doc := designDocument{Rules: []behaviorRule{{ID: "view", Name: "Rebuild after writing", Check: &callCheck{File: "app/sync.go", Function: "Service.Refresh", Calls: "rebuild", MinCalls: 2, When: "changed"}}}}
	snap := architectureSnapshot{}
	if err := snap.applyDesign(doc, s, map[string]string{"app/sync.go": "sha"}); err != nil {
		t.Fatal(err)
	}
	if len(snap.Rules) != 1 || snap.Rules[0].Status != "matched" || len(snap.Rules[0].Evidence) != 2 || snap.Rules[0].Origin != "team" {
		t.Fatalf("invalid evidence: %+v", snap.Rules)
	}
	for _, body := range []string{"s.rebuild(); if !changed {s.rebuild()}", "s.rebuild(); if changed {s.Store.rebuild()}"} {
		next := newSystemScan()
		next.scan("app/sync.go", []byte("package app\nfunc (s Service) Refresh() {"+body+"}\n"))
		if status, _ := doc.Rules[0].Check.evaluate(next, map[string]string{"app/sync.go": "sha"}); status != "drift" {
			t.Fatalf("changed guard or receiver passed: %s", body)
		}
	}
	s = newSystemScan()
	s.scan("app/sync.go", []byte("package app\nfunc (s Service) Refresh() {s.rebuild()}\n"))
	snap = architectureSnapshot{}
	if err := snap.applyDesign(doc, s, map[string]string{"app/sync.go": "sha"}); err != nil {
		t.Fatal(err)
	}
	if snap.Rules[0].Status != "drift" || len(snap.Rules[0].Evidence) != 1 {
		t.Fatalf("missing drift: %+v", snap.Rules)
	}
	snap = architectureSnapshot{ignoredPaths: map[string]bool{"app/sync.go": true}}
	if err := snap.applyDesign(doc, s, nil); err != nil {
		t.Fatal(err)
	}
	if snap.Rules[0].Status != "unverified" || len(snap.Rules[0].Evidence) != 0 {
		t.Fatalf("ignored code counted: %+v", snap.Rules)
	}
	doc.Rules[0].Check.File = "../secrets"
	if err := snap.applyDesign(doc, s, nil); err == nil {
		t.Fatal("unsafe rule path")
	}
}

func TestRuleFocusesTheFlowOnMatchingTestsAndDecisions(t *testing.T) {
	snap := architectureSnapshot{Flows: []architectureFlow{{ID: "cmd", Name: "Refresh", Tests: []flowTest{
		{Name: "TestRefresh", Match: "Refresh"},
		{Name: "TestRefreshAfterSave", Match: "Refresh"},
		{Name: "TestSaveWithoutRebuild", Match: "Refresh"},
	}}}}
	rule := behaviorRule{ID: "refresh-after-save", Name: "Refresh after save", Flow: "cmd", Intent: "int", Check: &callCheck{File: "app.go", Function: "Service.Refresh", Calls: "rebuild", MinCalls: 2, After: "save"}}
	if err := snap.applyDesign(designDocument{Rules: []behaviorRule{rule}}, newSystemScan(), nil); err != nil {
		t.Fatal(err)
	}
	if len(snap.Rules[0].Tests) != 1 || snap.Flows[0].Tests[0].Name != "TestRefreshAfterSave" {
		t.Fatalf("unrelated flow tests attached to rule: %+v", snap.Rules)
	}
	v := &architectureView{Snapshot: snap}
	record := HubIntent{ID: "int", Decisions: []HubDecision{{Point: "Output format"}, {Point: "Save", Chose: "rebuild the index"}}}
	if choice := v.FlowDecision("cmd", record); choice == nil || choice.Point != "Save" {
		t.Fatalf("expected the matching decision, got %+v", choice)
	}
}
