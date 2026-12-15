package hub

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mainline-org/mainline/internal/domain"
)

func TestScenarioRequiresVerifiedGuard(t *testing.T) {
	const flag = "cfg.Auto"
	const guard = "(cfg.Auto) && (r, err := s.Update(); err == nil && r != nil && r.Count > 0)"
	f := architectureFlow{ID: "sync", Origin: "inferred", Steps: []architectureFlowStep{
		{Label: "Refresh", Evidence: []string{"a.go:1"}},
		{Label: "Update", When: flag, Evidence: []string{"a.go:2"}},
		{Label: "Refresh", When: guard, Evidence: []string{"a.go:3"}},
	}}
	r := behaviorRule{Flow: f.ID, Status: "matched", Check: &callCheck{File: "a.go", MinCalls: 2, Calls: "Refresh", After: "Update", When: guard}}
	options := projection(f, r)
	if len(options) != 4 || options[0].Calls != 2 || options[1].Calls != 1 || options[1].Skips(f.Steps[1]) || !options[2].Skips(f.Steps[1]) || !options[2].Skips(f.Steps[2]) || !options[3].WouldBreak {
		t.Fatalf("incorrect conditional projection %+v", options)
	}
	f.Steps[2].When = strings.Replace(guard, "r.Count", "other.Count", 1)
	r.Check.When = f.Steps[2].When
	if projection(f, r) != nil {
		t.Fatal("count from a different result cannot establish the branch")
	}
}

func TestCommandEvidenceAcrossEntryPoints(t *testing.T) {
	sources := map[string]string{
		"go.mod": "module demo\n",
		"cli/root.go": `package cli
import c "github.com/spf13/cobra"
import ui "demo/viewer"
import "demo/engine"
func newService() *engine.Service { return nil }
var root = &c.Command{Use:"tool"}
var parent = &c.Command{Use:"site"}
var sub = &c.Command{Use:"export [path]", Run:func(){ui.Export()}}
var seal = &c.Command{Use:"seal", Run:func(){
 svc:=newService()
 if ready {svc.SealPrepare(); return}
 if submit {svc.SealSubmitWithOptions()}
}}
func init(){root.AddCommand(seal,parent);parent.AddCommand(sub)}
`,
		"engine/service.go": `package engine
type Service struct{}
func (s *Service) SealPrepare() {}
func (s *Service) SealSubmitWithOptions() {}`,
		"viewer/io.go": "package viewer\nfunc Export() {}\n",
	}
	scan := newSystemScan()
	if _, _, err := scanArchitecture(sources, func(body string) ([]byte, error) { return []byte(body), nil }, scan); err != nil {
		t.Fatal(err)
	}
	flows := scan.flows()
	scan.goSystem(flows)
	graph := scan.graph()
	if len(graph.Nodes) != 3 || len(graph.Edges) != 2 || len(flows[0].Components) != 2 {
		t.Fatalf("missing source roles: %+v", graph)
	}
	data, _ := json.Marshal(flows)
	if len(flows) != 2 || flows[0].Name != "seal" || flows[1].Name != "site export" {
		t.Fatalf("missing commands %s", data)
	}
	if len(flows[0].Steps) != 3 || flows[0].Steps[1].When != "ready" || flows[0].Steps[2].When != "submit" || !flows[0].Branches {
		t.Fatalf("branches presented as sequence %s", data)
	}
	f := flows[1]
	in := HubIntent{ID: "direct", Why: "Team decision", APIChanges: []domain.APIChange{{Surface: "cli", Signature: "tool site export [path] --json"}}}
	if f.linkSource(in) != "command" {
		t.Fatal("exact command signature missed")
	}
	for _, bad := range []string{"tool site export-all", "other site export", "tool site export subcommand", "tool export", "tool site"} {
		if f.linkSource(HubIntent{APIChanges: []domain.APIChange{{Surface: "cli", Signature: bad}}}) != "" {
			t.Errorf("unsafe prefix %q", bad)
		}
	}
	v := architectureView{Snapshot: architectureSnapshot{Commit: "rev", Flows: flows, symbols: scan.symbols()}, byID: map[string]HubIntent{"direct": in, "file": {ID: "file", FilesTouched: []string{"viewer/io.go"}, Why: "Only shares a file"}}, History: []ChangeEvent{{ID: "file"}, {ID: "direct", FlowIDs: []string{f.ID}}}}
	for _, term := range []string{"site export", "tool site export", "viewer.Export", "viewer/io.go", "cli/root.go", "viewer/io.go:2"} {
		got := v.Explain(term, 1)
		if len(got.Decisions) != 1 || got.Decisions[0].ID != "direct" {
			t.Errorf("expected same evidence for %s, got %+v", term, got.Decisions)
		}
	}
	for _, e := range architectureSearch(&v) {
		if e.Type == "flow" && e.Title == f.Name && !strings.Contains(e.Text, "direct") {
			t.Fatal("decision not indexed with its flow")
		}
	}
}
