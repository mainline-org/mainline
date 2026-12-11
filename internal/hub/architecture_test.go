package hub

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mainline-org/mainline/internal/gitops"
)

func TestArchitectureFromGitRevision(t *testing.T) {
	root := t.TempDir()
	git := gitops.NewFromRoot(root)
	run := func(args ...string) string {
		t.Helper()
		out, err := git.Run(args...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	write := func(name, contents string) {
		t.Helper()
		filename := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}

	run("init", "-q")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.com")
	write("go.mod", "module example.com/architecture\n")
	write("cmd/app/main.go", "package main\nimport _ \"example.com/architecture/internal/notes\"\n")
	write("internal/notes/store.go", "package notes\n")
	write("cmd/app/ignored_test.go", "package main\nimport _ \"example.com/architecture/internal/other\"\n")
	write("internal/other/doc.go", "package other\n")
	write("internal/notes/generated.go", "package notes\n")
	write("internal/notes/keep.go", "package notes\n")
	write("build/out.go", "package build\n")
	run("add", ".")
	run("commit", "-qm", "code")
	beforeCommit := run("rev-parse", "HEAD")
	write(".gitignore", "/build/\n")
	write("internal/notes/.gitignore", "*.go\n!store.go\n!keep.go\n")
	write(designPath, `{
		"components": [
			{"id":"app","name":"CLI","paths":["cmd/app"]},
			{"id":"notes","name":"Notes","paths":["internal/notes"]}
		],
		"relationships": [{"from":"app","to":"notes","label":"records a pin"}]
	}`)
	run("add", ".")
	run("commit", "-qm", "design")

	// The exported design and scan come from Git, including when the
	// corresponding working-tree file is invalid or unsaved.
	write(designPath, "{")
	write(".gitignore", "internal/\n")
	write("cmd/app/main.go", "package main\n")
	before, err := loadArchitecture(git, beforeCommit)
	if err != nil {
		t.Fatal(err)
	}
	after, err := loadArchitecture(git, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if before.HasDesign || !after.HasDesign {
		t.Fatalf("design mistakenly read across revisions: before=%v after=%v", before.HasDesign, after.HasDesign)
	}
	for _, filename := range []string{"build/out.go", "internal/notes/generated.go"} {
		if before.ignoredPaths[filename] || !after.ignoredPaths[filename] {
			t.Fatalf("ignored tracked file should follow the committed revision: %s", filename)
		}
	}
	if after.ignoredPaths["internal/notes/keep.go"] || after.ignoredPaths["internal/other/doc.go"] {
		t.Fatal("the nested exception and unchanged sibling package should remain visible")
	}
	ignoredImpact, _ := architectureImpact(after, []string{"internal/notes/generated.go"})
	if len(ignoredImpact.Nodes) != 0 {
		t.Fatal("ignored files should not highlight an architecture component")
	}
	if len(after.Code.Edges) != 1 || after.Code.Edges[0].To != "internal/notes" ||
		strings.Join(after.Code.Edges[0].Evidence, ",") != "cmd/app/main.go" {
		t.Fatalf("unexpected import evidence: %+v", after.Code.Edges)
	}
	diff := compareArchitecture(before, after)
	if len(diff.Added) != 3 || len(diff.Removed) != 0 || len(diff.Updated) != 0 {
		t.Fatalf("unexpected design diff: %+v", diff)
	}
	code, design := architectureImpact(after, []string{"cmd/app/main.go"})
	if len(code.Nodes) != 2 || len(code.Edges) != 1 || len(design.Nodes) != 2 || len(design.Edges) != 1 {
		t.Fatalf("unexpected impact: code=%+v design=%+v", code, design)
	}
}

func TestArchitectureLinksOnlyToAvailableDecisions(t *testing.T) {
	tpl, err := buildTemplates()
	if err != nil {
		t.Fatal(err)
	}
	ctx := pageCtx{
		Lang: LangEN,
		Architecture: &architectureView{Snapshot: architectureSnapshot{
			HasDesign: true,
			Design: architectureGraph{Nodes: []architectureNode{
				{ID: "blank", Name: "Blank"},
				{ID: "missing", Name: "Missing", Intent: "missing-intent"},
				{ID: "empty", Name: "Empty", Intent: "empty-intent"},
				{ID: "recorded", Name: "Recorded", Intent: "recorded-intent"},
			}},
		}},
		KnownIntents: map[string]HubIntent{
			"empty-intent":    {ID: "empty-intent"},
			"recorded-intent": {ID: "recorded-intent", Decisions: []HubDecision{{Point: "Pin"}}},
		},
		IntentPrefix: "intents/",
	}
	var output strings.Builder
	if err := tpl.ExecuteTemplate(&output, "architecture", ctx); err != nil {
		t.Fatal(err)
	}
	if text := output.String(); strings.Count(text, ".html#decisions") != 1 ||
		!strings.Contains(text, "intents/recorded-intent.html#decisions") {
		t.Fatal("the team design must link only to an existing decision section")
	}
}

func TestSystemArchitectureFromEncoreAndTemporal(t *testing.T) {
	scan := newSystemScan()
	scan.scan("fees/api.go", []byte(`package fees
import (
  temporal "go.temporal.io/sdk/client"
  temporalWorker "go.temporal.io/sdk/worker"
)
//encore:api public method=POST path=/charges
func Submit() {}
func initService() {
  c, _ := temporal.Dial(options)
  w := temporalWorker.New(c, queue, opts)
  w.RegisterWorkflow(billWorkflow)
  w.Start()
  unrelated.RegisterWorkflow(shouldNotAppear)
}
type backend struct { connection temporal.Client }
func (b backend) send() {
  b.connection.SignalWorkflow(ctx, id, runID, name, payload)
}
`))
	scan.scan("fees/workflow.go", []byte(`package fees
import "go.temporal.io/sdk/workflow"
func billWorkflow(ctx workflow.Context) {}
`))
	graph := scan.graph()
	if len(graph.Nodes) != 5 {
		t.Fatalf("need API, client, server, worker and workflow, got %+v", graph.Nodes)
	}
	for _, label := range []string{"initializes service client", "polls task queue", "registers workflow", "signals workflow"} {
		found := false
		for _, edge := range graph.Edges {
			if edge.Label == label && len(edge.Evidence) == 1 && strings.HasPrefix(edge.Evidence[0], "fees/api.go:") {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing evidence for %q: %+v", label, graph.Edges)
		}
	}
	snapshot := architectureSnapshot{Commit: "revision", System: graph}
	impact := snapshot.FileContext([]string{"fees/workflow.go"})
	if impact == nil || len(impact.Components) != 1 || impact.Components[0].Name != "billWorkflow" {
		t.Fatalf("workflow implementation should map to the workflow only: %+v", impact)
	}
	overview := systemDiagram(graph, "system", 0)
	if len(overview.Nodes) != 5 || len(overview.Edges) != 4 || len(overview.Groups) != 1 {
		t.Fatalf("diagram should deduplicate parallel connections: %+v", overview)
	}
}

func TestSystemRelationshipChangesKeepSourceEvidence(t *testing.T) {
	old := architectureEdge{From: "client", To: "temporal", Label: "signals workflow", Evidence: []string{"client.go:1"}}
	moved := old
	moved.Evidence = []string{"client.go:8"}
	added := architectureEdge{From: "client", To: "temporal", Label: "signals workflow via RPC with request ID", Evidence: []string{"client.go:12"}}
	before := architectureGraph{Edges: []architectureEdge{old}}
	after := architectureGraph{Nodes: []architectureNode{{ID: "client"}, {ID: "temporal"}}, Edges: []architectureEdge{moved, added}}
	changes := relationshipChanges(before, after)
	if len(changes) != 1 || changes[0].Status != "added" || changes[0].Edge.Evidence[0] != "client.go:12" {
		t.Fatalf("only the new operation should show as added: %+v", changes)
	}
	diagram := systemDiagram(after, "system", 0, changes...)
	if len(diagram.Edges) != 1 || !diagram.Edges[0].Changed ||
		diagram.Edges[0].Anchor != architectureAnchor("relationship", added.key()) {
		t.Fatalf("diagram should highlight and link to the new operation: %+v", diagram.Edges)
	}
}
