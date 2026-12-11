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

	"github.com/mainline-org/mainline/internal/gitops"
)

const designPath = ".mainline/architecture.json"

type architectureNode struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Paths       []string `json:"paths,omitempty"`
	Files       []string `json:"files,omitempty"`
	Intent      string   `json:"intent,omitempty"`
	Direct      bool     `json:"direct,omitempty"`
}

type architectureEdge struct {
	From     string   `json:"from"`
	To       string   `json:"to"`
	Label    string   `json:"label"`
	Evidence []string `json:"evidence,omitempty"`
	Intent   string   `json:"intent,omitempty"`
}

type architectureGraph struct {
	Nodes []architectureNode `json:"components"`
	Edges []architectureEdge `json:"relationships"`
}

type architectureSnapshot struct {
	Commit         string            `json:"commit"`
	Code           architectureGraph `json:"code"`
	Design         architectureGraph `json:"design"`
	HasDesign      bool              `json:"has_design"`
	SkippedGoFiles int               `json:"skipped_go_files,omitempty"`
}

type architectureImpactContext struct {
	Graph   architectureGraph
	Lang    string
	Intents map[string]HubIntent
}

type architectureComparison struct {
	Commit  string
	Added   []string
	Removed []string
	Updated []string
}

type architectureView struct {
	Snapshot   architectureSnapshot    `json:"snapshot"`
	Comparison *architectureComparison `json:"comparison,omitempty"`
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
	if blob := files[designPath]; blob != "" {
		data, err := batch.Read(blob)
		if err != nil {
			return snapshot, err
		}
		if err := json.Unmarshal(data, &snapshot.Design); err != nil {
			return snapshot, fmt.Errorf("%s at %s: %w", designPath, snapshot.Commit, err)
		}
		if err := validateArchitecture(snapshot.Design); err != nil {
			return snapshot, fmt.Errorf("%s at %s: %w", designPath, snapshot.Commit, err)
		}
		snapshot.HasDesign = true
	}
	snapshot.Code, snapshot.SkippedGoFiles, err = scanArchitecture(files, batch.Read)
	return snapshot, err
}

func componentForFile(filename string) string {
	dir := path.Dir(filename)
	parts := strings.Split(dir, "/")
	if len(parts) > 1 && (parts[0] == "internal" || parts[0] == "cmd" || parts[0] == "plugins") {
		return strings.Join(parts[:2], "/")
	}
	return parts[0]
}

func scanArchitecture(files map[string]string, read func(string) ([]byte, error)) (architectureGraph, int, error) {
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
		if !strings.HasSuffix(filename, ".go") || strings.HasSuffix(filename, "_test.go") || strings.Contains("/"+filename, "/vendor/") || strings.Contains("/"+filename, "/testdata/") {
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
				packages[path.Join(module, relative)] = componentForFile(filename)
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
	comparison := &architectureComparison{Commit: before.Commit}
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
	oldItems, newItems := index(before.Design), index(after.Design)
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
	codeComponents := make(map[string]bool)
	designComponents := make(map[string]bool)
	for _, filename := range files {
		codeComponents[componentForFile(filename)] = true
		for _, node := range snapshot.Design.Nodes {
			for _, prefix := range node.Paths {
				prefix = strings.TrimSuffix(prefix, "/")
				if prefix == "." || filename == prefix || strings.HasPrefix(filename, prefix+"/") {
					designComponents[node.ID] = true
				}
			}
		}
	}

	return restrictArchitecture(snapshot.Code, codeComponents), restrictArchitecture(snapshot.Design, designComponents)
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
