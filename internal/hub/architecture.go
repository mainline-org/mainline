package hub

import (
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"path"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/mainline-org/mainline/internal/domain"
	"github.com/mainline-org/mainline/internal/gitops"
)

const designPath = ".mainline/architecture.json"

type architectureNode struct {
	Labels      map[string]string `json:"labels,omitempty"`
	Kind        string            `json:"kind,omitempty"`
	Group       string            `json:"group,omitempty"`
	Evidence    []string          `json:"evidence,omitempty"`
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Paths       []string          `json:"paths,omitempty"`
	Files       []string          `json:"files,omitempty"`
	Intent      string            `json:"intent,omitempty"`
	Direct      bool              `json:"direct,omitempty"`
}

type architectureEdge struct {
	From     string   `json:"from"`
	To       string   `json:"to"`
	Label    string   `json:"label"`
	Evidence []string `json:"evidence,omitempty"`
	Intent   string   `json:"intent,omitempty"`
}

func (e architectureEdge) key() string { return e.From + "\x00" + e.To + "\x00" + e.Label }

type architectureGraph struct {
	Nodes []architectureNode `json:"components"`
	Edges []architectureEdge `json:"relationships"`
}

type architectureSnapshot struct {
	sharedReads    []designRead
	symbols        []symbolRef
	Rules          []behaviorRule `json:"rules,omitempty"`
	tracked        map[string]string
	States         []stateMachine     `json:"state_machines,omitempty"`
	System         architectureGraph  `json:"system"`
	Flows          []architectureFlow `json:"flows,omitempty"`
	Commit         string             `json:"commit"`
	Code           architectureGraph  `json:"code"`
	Design         architectureGraph  `json:"design"`
	HasDesign      bool               `json:"has_design"`
	SkippedGoFiles int                `json:"skipped_go_files,omitempty"`
	ignoredPaths   map[string]bool
}

type architectureImpactContext struct {
	Graph   architectureGraph
	Lang    string
	Intents map[string]HubIntent
	Page    pageCtx
}

type architectureComparison struct {
	Commit        string                           `json:"base_commit"`
	Added         []string                         `json:"added,omitempty"`
	Removed       []string                         `json:"removed,omitempty"`
	Updated       []string                         `json:"updated,omitempty"`
	Relationships []architectureRelationshipChange `json:"relationships,omitempty"`
}

type architectureRelationshipChange struct {
	Status string           `json:"status"`
	Edge   architectureEdge `json:"relationship"`
}

func relationshipChanges(before, after architectureGraph) []architectureRelationshipChange {
	var changes []architectureRelationshipChange
	oldEdges, newEdges := make(map[string]bool), make(map[string]bool)
	for _, edge := range before.Edges {
		oldEdges[edge.key()] = true
	}
	for _, edge := range after.Edges {
		newEdges[edge.key()] = true
		if !oldEdges[edge.key()] {
			changes = append(changes, architectureRelationshipChange{"added", edge})
		}
	}
	for _, edge := range before.Edges {
		if !newEdges[edge.key()] {
			changes = append(changes, architectureRelationshipChange{"removed", edge})
		}
	}
	return changes
}

type changeRange struct {
	Base    string `json:"base"`
	PR      int    `json:"pr,omitempty"`
	Commits int    `json:"commits"`
}

type architectureView struct {
	Ref             string                             `json:"ref,omitempty"`
	Range           *changeRange                       `json:"range,omitempty"`
	Repository      string                             `json:"-"`
	History         []ChangeEvent                      `json:"history,omitempty"`
	BehaviorChanges []behaviorDelta                    `json:"behavior_changes,omitempty"`
	Diff            map[string]*architectureComparison `json:"diff,omitempty"`
	Guards          []domain.Constraint                `json:"current_guards,omitempty"`
	byID            map[string]HubIntent
	Snapshot        architectureSnapshot             `json:"snapshot"`
	Comparison      *architectureComparison          `json:"comparison,omitempty"`
	SystemChanges   []architectureRelationshipChange `json:"system_changes,omitempty"`
	sources         map[string]architectureSource
}

func loadArchitecture(git *gitops.Git, ref string) (architectureSnapshot, error) {
	var snapshot architectureSnapshot
	commit, err := git.Run("rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return snapshot, fmt.Errorf("resolve architecture revision %q: %w", ref, err)
	}
	snapshot.Commit = strings.TrimSpace(commit)
	tree, err := git.Run("ls-tree", "-r", "-z", snapshot.Commit)
	if err != nil {
		return snapshot, err
	}
	batch, err := git.OpenCatFileBatch()
	if err != nil {
		return snapshot, err
	}
	defer batch.Close()

	files := make(map[string]string)
	for _, record := range strings.Split(tree, "\x00") {
		header, filename, ok := strings.Cut(record, "\t")
		fields := strings.Fields(header)
		if ok && len(fields) == 3 && strings.HasPrefix(fields[0], "100") && fields[1] == "blob" {
			files[filename] = fields[2]
		}
	}
	snapshot.ignoredPaths = make(map[string]bool)
	if err := excludeIgnoredArchitectureFiles(files, batch.Read, snapshot.ignoredPaths); err != nil {
		return snapshot, err
	}
	snapshot.tracked = files
	var doc designDocument
	if blob := files[designPath]; blob != "" {
		data, err := batch.Read(blob)
		if err != nil {
			return snapshot, err
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			return snapshot, fmt.Errorf("%s at %s: %w", designPath, snapshot.Commit, err)
		}
		snapshot.Design = doc.architectureGraph
		if err := validateArchitecture(snapshot.Design); err != nil {
			return snapshot, fmt.Errorf("%s at %s: %w", designPath, snapshot.Commit, err)
		}
		snapshot.HasDesign = true
	}
	system := newSystemScan()
	snapshot.Code, snapshot.SkippedGoFiles, err = scanArchitecture(files, batch.Read, system)
	if err != nil {
		return snapshot, err
	}
	snapshot.Flows = system.flows()
	system.goSystem(snapshot.Flows)
	snapshot.System = system.graph()
	snapshot.symbols = system.symbols()
	snapshot.States = system.stateMachines(snapshot.Flows...)
	if err := snapshot.applyDesign(doc, system, files); err != nil {
		return snapshot, fmt.Errorf("%s at %s: %w", designPath, snapshot.Commit, err)
	}
	return snapshot, nil
}

func componentForFile(filename string) string {
	dir := path.Dir(filename)
	parts := strings.Split(dir, "/")
	if len(parts) > 1 && (parts[0] == "internal" || parts[0] == "cmd" || parts[0] == "plugins") {
		return strings.Join(parts[:2], "/")
	}
	return parts[0]
}

func scanArchitecture(files map[string]string, read func(string) ([]byte, error), system *systemScan) (architectureGraph, int, error) {
	var graph architectureGraph
	skipped := 0
	components := make(map[string][]string)
	moduleRoots := make(map[string]string)
	for filename, blob := range files {
		id := componentForFile(filename)
		components[id] = append(components[id], filename)
		if path.Base(filename) == "go.mod" {
			body, err := read(blob)
			if err != nil {
				return graph, skipped, err
			}
			for _, line := range strings.Split(string(body), "\n") {
				words := strings.Fields(line)
				if len(words) >= 2 && words[0] == "module" {
					module := words[1]
					if unquoted, err := strconv.Unquote(module); err == nil {
						module = unquoted
					}
					moduleRoots[path.Dir(filename)] = module
					break
				}
			}
		}
	}
	paths := make([]string, 0, len(files))
	for filename := range files {
		paths = append(paths, filename)
	}
	sort.Strings(paths)

	goFiles := make([]string, 0)
	packages := make(map[string]string)
	for _, filename := range paths {
		if !strings.HasSuffix(filename, ".go") || strings.Contains("/"+filename, "/vendor/") || strings.Contains("/"+filename, "/testdata/") {
			continue
		}
		dir := path.Dir(filename)
		for root := dir; ; root = path.Dir(root) {
			if module := moduleRoots[root]; module != "" {
				relative := dir
				if root == dir {
					relative = "."
				} else if root != "." {
					relative = strings.TrimPrefix(dir, root+"/")
				}
				if !strings.HasSuffix(filename, "_test.go") {
					packages[path.Join(module, relative)] = componentForFile(filename)
					system.packageDirs[path.Join(module, relative)] = dir
				}
				goFiles = append(goFiles, filename)
				break
			}
			if root == "." {
				break
			}
		}
	}
	type endpoints struct{ from, to string }
	imports := make(map[endpoints][]string)
	for _, filename := range goFiles {
		body, err := read(files[filename])
		if err != nil {
			return graph, skipped, err
		}
		if strings.HasSuffix(filename, "_test.go") {
			system.scanTests(filename, body)
			continue
		}
		system.scan(filename, body)
		parsed, err := parser.ParseFile(token.NewFileSet(), filename, body, parser.ImportsOnly)
		if err != nil {
			skipped++
			continue
		}
		from := componentForFile(filename)
		seenTargets := make(map[string]bool)
		for _, spec := range parsed.Imports {
			name, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			if to := packages[name]; to != "" && to != from && !seenTargets[to] {
				key := endpoints{from, to}
				imports[key] = append(imports[key], filename)
				seenTargets[to] = true
			}
		}
	}
	for id, filenames := range components {
		sort.Strings(filenames)
		graph.Nodes = append(graph.Nodes, architectureNode{ID: id, Name: id, Files: filenames})
	}
	sort.Slice(graph.Nodes, func(i, j int) bool { return graph.Nodes[i].ID < graph.Nodes[j].ID })
	for endpoints, evidence := range imports {
		graph.Edges = append(graph.Edges, architectureEdge{
			From: endpoints.from, To: endpoints.to, Label: "go-import", Evidence: evidence,
		})
	}
	sort.Slice(graph.Edges, func(i, j int) bool {
		a, b := graph.Edges[i], graph.Edges[j]
		if a.From == b.From {
			return a.To < b.To
		}
		return a.From < b.From
	})
	return graph, skipped, nil
}

func validateArchitecture(graph architectureGraph) error {
	nodes := make(map[string]bool)
	for _, node := range graph.Nodes {
		if strings.TrimSpace(node.ID) == "" || strings.TrimSpace(node.Name) == "" || nodes[node.ID] {
			return fmt.Errorf("component IDs must be unique and both ID and name are required: %q", node.ID)
		}
		nodes[node.ID] = true
		for _, prefix := range node.Paths {
			clean := strings.TrimSuffix(prefix, "/")
			if clean == "" || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) || path.Clean(clean) != clean {
				return fmt.Errorf("component %q has an invalid repository path %q", node.ID, prefix)
			}
		}
	}
	edges := make(map[[3]string]bool)
	for _, edge := range graph.Edges {
		key := [3]string{edge.From, edge.To, edge.Label}
		if !nodes[edge.From] || !nodes[edge.To] || strings.TrimSpace(edge.Label) == "" || edges[key] {
			return fmt.Errorf("invalid or duplicate relationship %q → %q (%q)", edge.From, edge.To, edge.Label)
		}
		edges[key] = true
	}
	return nil
}

func compareArchitecture(before, after architectureSnapshot) *architectureComparison {
	return compareArchitectureGraphs(before.Commit, before.Design, after.Design)
}

func compareArchitectureGraphs(base string, before, after architectureGraph) *architectureComparison {
	comparison := &architectureComparison{Commit: base}
	type item struct {
		label string
		value any
	}
	index := func(graph architectureGraph) map[[4]string]item {
		items := make(map[[4]string]item)
		for _, node := range graph.Nodes {
			items[[4]string{"component", node.ID}] = item{node.Name, node}
		}
		for _, edge := range graph.Edges {
			items[[4]string{"relationship", edge.From, edge.To, edge.Label}] =
				item{edge.From + " → " + edge.To + " · " + edge.Label, edge}
		}
		return items
	}
	oldItems, newItems := index(before), index(after)
	for key, old := range oldItems {
		if _, ok := newItems[key]; !ok {
			comparison.Removed = append(comparison.Removed, old.label)
		}
	}
	for key, current := range newItems {
		if old, ok := oldItems[key]; !ok {
			comparison.Added = append(comparison.Added, current.label)
		} else if !reflect.DeepEqual(old.value, current.value) {
			comparison.Updated = append(comparison.Updated, current.label)
		}
	}
	sort.Strings(comparison.Added)
	sort.Strings(comparison.Removed)
	sort.Strings(comparison.Updated)
	return comparison
}

func architectureImpact(snapshot architectureSnapshot, files []string) (architectureGraph, architectureGraph) {
	files = snapshot.visiblePaths(files)
	codeComponents := make(map[string]bool)

	for _, filename := range files {
		codeComponents[componentForFile(filename)] = true
	}
	return restrictArchitecture(snapshot.Code, codeComponents), restrictArchitecture(snapshot.Design, componentsMatchingPaths(snapshot.Design, files))
}

func restrictArchitecture(graph architectureGraph, direct map[string]bool) architectureGraph {
	var impact architectureGraph
	visible := make(map[string]bool)
	for _, edge := range graph.Edges {
		if direct[edge.From] || direct[edge.To] {
			impact.Edges = append(impact.Edges, edge)
			visible[edge.From], visible[edge.To] = true, true
		}
	}
	for _, node := range graph.Nodes {
		if direct[node.ID] || visible[node.ID] {
			node.Direct = direct[node.ID]
			impact.Nodes = append(impact.Nodes, node)
		}
	}
	return impact
}

// ReadArchitecture reads the same committed snapshot used by the Hub.
func ReadArchitecture(git *gitops.Git, ref string) (architectureSnapshot, error) {
	return loadArchitecture(git, ref)
}

// Overview chooses the most useful architecture available at this revision.
func (s architectureSnapshot) Overview() (string, architectureGraph) {
	if len(s.System.Nodes) != 0 {
		return "system", s.System
	}
	if len(s.Design.Nodes) != 0 {
		return "design", s.Design
	}
	return "code", s.Code
}

// CompareArchitecture exposes independent changes in observed and authored views.
func CompareArchitecture(before, after architectureSnapshot) map[string]*architectureComparison {
	// File and line references are evidence. Moving a declaration alone
	// should not report a change in the framework topology.
	systemTopology := func(graph architectureGraph) architectureGraph {
		result := architectureGraph{
			Nodes: append([]architectureNode(nil), graph.Nodes...),
			Edges: append([]architectureEdge(nil), graph.Edges...),
		}
		for i := range result.Nodes {
			result.Nodes[i].Files = nil
			result.Nodes[i].Paths = nil
			result.Nodes[i].Evidence = nil
		}
		for i := range result.Edges {
			result.Edges[i].Evidence = nil
		}
		return result
	}
	system := compareArchitectureGraphs(before.Commit, systemTopology(before.System), systemTopology(after.System))
	system.Relationships = relationshipChanges(before.System, after.System)
	return map[string]*architectureComparison{
		"system": system,
		"design": compareArchitecture(before, after),
		"code":   compareArchitectureGraphs(before.Commit, systemTopology(before.Code), systemTopology(after.Code)),
	}
}

// Component returns the chosen component and its immediate neighbors.
func (s architectureSnapshot) Component(id string) (architectureGraph, bool) {
	for _, graph := range []architectureGraph{s.System, s.Design, s.Code} {
		for _, node := range graph.Nodes {
			if node.ID == id {
				return restrictArchitecture(graph, map[string]bool{id: true}), true
			}
		}
	}
	return architectureGraph{}, false
}

// SystemImpact shows known framework roles touched by the supplied paths.
func (s architectureSnapshot) SystemImpact(files []string) architectureGraph {
	return restrictArchitecture(s.System, componentsMatchingPaths(s.System, s.visiblePaths(files)))
}

func (s architectureSnapshot) visiblePaths(files []string) []string {
	if len(s.ignoredPaths) == 0 {
		return files
	}
	var visible []string
	for _, filename := range files {
		if !s.ignoredPaths[filename] {
			visible = append(visible, filename)
		}
	}
	return visible
}

func componentsMatchingPaths(graph architectureGraph, files []string) map[string]bool {
	matches := make(map[string]bool)
	for _, filename := range files {
		for _, node := range graph.Nodes {
			for _, prefix := range node.Paths {
				prefix = strings.TrimSuffix(prefix, "/")
				if prefix == "." || filename == prefix || strings.HasPrefix(filename, prefix+"/") {
					matches[node.ID] = true
				}
			}
		}
	}
	return matches
}

// ArchitectureContext is the compact architecture projection for context.
type ArchitectureContext struct {
	Decisions  []decisionLink                 `json:"decisions,omitempty"`
	Flows      []ArchitectureComponentContext `json:"flows,omitempty"`
	Rules      []string                       `json:"related_rule_ids,omitempty"`
	Commit     string                         `json:"commit"`
	Components []ArchitectureComponentContext `json:"components"`
}

type decisionLink struct {
	ID     string `json:"id"`
	Match  string `json:"match"`
	Status string `json:"status"`
}

func (c *ArchitectureContext) IntentIDs() []string {
	if c == nil {
		return nil
	}
	var ids []string
	for _, link := range c.Decisions {
		ids = append(ids, link.ID)
	}
	return ids
}

// SourceContext uses the same reachable history and evidence ranking as
// explain. Incidental file edits and keyword hits stay in normal retrieval.
func (v *architectureView) SourceContext(query string, files []string) *ArchitectureContext {
	var context *ArchitectureContext
	if query != "" {
		context = v.Snapshot.QueryContext(query)
	} else {
		context = v.Snapshot.FileContext(files)
	}
	if context == nil {
		return nil
	}
	terms := []string{query}
	if query == "" {
		terms = nil
		for _, f := range context.Flows {
			terms = append(terms, f.ID)
		}
	}
	seen := map[string]bool{}
	for _, term := range terms {
		for _, event := range v.Explain(term, 8).History {
			if event.Match == "file" || event.Match == "keyword" || seen[event.ID] {
				continue
			}
			seen[event.ID] = true
			context.Decisions = append(context.Decisions, decisionLink{ID: event.ID, Match: event.Match, Status: event.Status})
			if len(context.Decisions) == 8 {
				return context
			}
		}
	}
	return context
}

// ArchitectureComponentContext provides one source pointer and a drill-down ID.
type ArchitectureComponentContext struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Evidence string `json:"evidence,omitempty"`
}

// QueryContext looks up an exact entry point, test, source location or
// documented error code. A broad keyword search stays in intent retrieval.
func (s architectureSnapshot) QueryContext(query string) *ArchitectureContext {
	query = strings.TrimSpace(query)
	if query == "" || s.ignoredPaths[query] {
		return nil
	}
	terms := []string{query}
	for _, rule := range s.Rules {
		if rule.Flow != "" && (strings.EqualFold(rule.ID, query) || strings.EqualFold(rule.Name, query)) {
			terms = append(terms, rule.Flow)
		}
	}
	for _, f := range s.Flows {
		if f.entryMatches(query) {
			return s.sourceContext(nil, []string{f.ID})
		}
	}
	for _, sym := range s.symbols {
		if strings.EqualFold(sym.Name, query) || strings.HasSuffix(strings.ToLower(sym.Name), "."+strings.ToLower(query)) {
			terms = append(terms, sym.Evidence)
		}
	}
	return s.sourceContext(nil, terms)
}

func (s architectureSnapshot) FileContext(files []string) *ArchitectureContext {
	files = s.visiblePaths(files)
	return s.sourceContext(files, files)
}

func (s architectureSnapshot) sourceContext(files, terms []string) *ArchitectureContext {
	context := &ArchitectureContext{Commit: s.Commit}
	_, design := architectureImpact(s, files)
	for _, node := range append(s.SystemImpact(files).Nodes, design.Nodes...) {
		if !node.Direct {
			continue
		}
		entry := ArchitectureComponentContext{ID: node.ID, Name: node.Name}
		if len(node.Evidence) > 0 {
			entry.Evidence = node.Evidence[0]
		} else if len(node.Paths) > 0 {
			entry.Evidence = node.Paths[0]
		}
		context.Components = append(context.Components, entry)
		if len(context.Components) == 8 {
			break
		}
	}
	for _, flow := range s.Flows {
		for _, term := range terms {
			if !flow.matches(term) {
				continue
			}
			item := ArchitectureComponentContext{ID: flow.ID, Name: flow.Name}
			if len(flow.Steps) > 0 && len(flow.Steps[0].Evidence) > 0 {
				item.Evidence = flow.Steps[0].Evidence[0]
			}
			context.Flows = append(context.Flows, item)
			for _, rule := range s.Rules {
				if rule.Flow == flow.ID && len(context.Rules) < 8 {
					context.Rules = append(context.Rules, rule.ID)
				}
			}
			break
		}
		if len(context.Flows) == 8 {
			break
		}
	}
	if len(context.Components)+len(context.Flows) == 0 {
		return nil
	}
	return context
}
