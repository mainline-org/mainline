package hub

import (
	"fmt"
	"strings"
)

type architectureDiagram struct {
	Nodes  []diagramNode
	Edges  []diagramEdge
	Width  int
	Height int
	Groups []diagramGroup
}

type diagramGroup struct {
	Name                string
	X, Y, Width, Height int
}

type diagramNode struct {
	Anchor string
	Name   string
	Label  string
	Kind   string
	X      int
	Y      int
}

type diagramEdge struct {
	Path    string
	Label   string
	Targets string
	Anchor  string
	Changed bool
}

type architectureActivity struct {
	ID      string
	Title   string
	Targets string
}

const diagramNodeWidth = 184
const diagramNodeHeight = 56

func systemDiagram(graph architectureGraph, source string, limit int, changes ...architectureRelationshipChange) architectureDiagram {
	if limit > 0 && len(graph.Nodes) > limit {
		graph.Nodes = graph.Nodes[:limit]
	}
	diagram := architectureDiagram{Height: 82}
	positions := make(map[string]diagramNode)
	groups := make(map[string]string)
	if source == "system" {
		for _, edge := range graph.Edges {
			if edge.Label == "creates worker in service process" {
				dir, _, _ := strings.Cut(edge.From, ":")
				groups[dir] = dir + " · Encore"
			}
		}
	}
	nextY := 14
	place := func(node architectureNode, x, y int) {
		position := diagramNode{
			Anchor: architectureAnchor(source, node.ID),
			Name:   node.Name, Label: diagramLabel(node.Name), Kind: node.Kind,
			X: x, Y: y,
		}
		if right := position.X + diagramNodeWidth + 12; right > diagram.Width {
			diagram.Width = right
		}
		diagram.Nodes = append(diagram.Nodes, position)
		positions[node.ID] = position
		if bottom := position.Y + diagramNodeHeight + 14; bottom > diagram.Height {
			diagram.Height = bottom
		}
	}
	for _, node := range graph.Nodes {
		if groups[node.Group] == "" {
			continue
		}
		if _, placed := positions[node.ID]; placed {
			continue
		}
		columns := 0
		for _, member := range graph.Nodes {
			if member.Group == node.Group {
				place(member, 26+columns*218, nextY+31)
				columns++
			}
		}
		width := 28 + (columns-1)*218 + diagramNodeWidth
		diagram.Groups = append(diagram.Groups, diagramGroup{groups[node.Group], 12, nextY, width, 101})
		diagram.Width = max(diagram.Width, 24+width)
		nextY += 126
	}
	loose := 0
	for _, node := range graph.Nodes {
		if _, placed := positions[node.ID]; placed {
			continue
		}
		x, y := 26+loose%4*218, nextY+loose/4*84
		if node.Kind == "external-service" && len(diagram.Groups) == 1 {
			x += 218
		}
		place(node, x, y)
		loose++
	}
	// The diagram summarizes connectivity. The adjacent relationship list
	// keeps each operation and its exact source evidence separately.
	drawn := make(map[[2]string]int)
	added := make(map[string]bool)
	for _, change := range changes {
		if change.Status == "added" {
			added[change.Edge.key()] = true
		}
	}
	for _, edge := range graph.Edges {
		from, haveFrom := positions[edge.From]
		to, haveTo := positions[edge.To]
		key := [2]string{edge.From, edge.To}
		if !haveFrom || !haveTo {
			continue
		}
		anchor := architectureAnchor("relationship", edge.key())
		if index, exists := drawn[key]; exists {
			diagram.Edges[index].Targets += " " + anchor
			if added[edge.key()] {
				diagram.Edges[index].Changed = true
				diagram.Edges[index].Anchor = anchor
			}
			continue
		}
		drawn[key] = len(diagram.Edges)
		x1, x2 := from.X+diagramNodeWidth, to.X-7
		if from.X > to.X {
			x1, x2 = from.X, to.X+diagramNodeWidth+7
		}
		y1, y2 := from.Y+diagramNodeHeight/2, to.Y+diagramNodeHeight/2
		mid := (x1 + x2) / 2
		if from.Y == to.Y && (from.X-to.X > 218 || to.X-from.X > 218) {
			x1, x2 = from.X+diagramNodeWidth/2, to.X+diagramNodeWidth/2
			top := from.Y - 11
			diagram.Edges = append(diagram.Edges, diagramEdge{
				Path:  fmt.Sprintf("M%d %d V%d H%d V%d", x1, from.Y, top, x2, to.Y-7),
				Label: from.Name + " → " + to.Name, Targets: anchor, Anchor: anchor, Changed: added[edge.key()],
			})
			continue
		}
		if from.Y < to.Y && to.Kind == "external-service" {
			x1, x2 = from.X+diagramNodeWidth/2, to.X+diagramNodeWidth/2
			y1, y2 = from.Y+diagramNodeHeight, to.Y-7
			knee := (y1 + y2) / 2
			diagram.Edges = append(diagram.Edges, diagramEdge{
				Path:  fmt.Sprintf("M%d %d V%d H%d V%d", x1, y1, knee, x2, y2),
				Label: from.Name + " → " + to.Name, Targets: anchor, Anchor: anchor, Changed: added[edge.key()],
			})
			continue
		}
		if from.X == to.X {
			x1, x2 = from.X+diagramNodeWidth/2, to.X+diagramNodeWidth/2
			y1, y2 = from.Y+diagramNodeHeight, to.Y-7
			if from.Y > to.Y {
				y1, y2 = from.Y, to.Y+diagramNodeHeight+7
			}
			mid = x1
		}
		diagram.Edges = append(diagram.Edges, diagramEdge{
			Path:    fmt.Sprintf("M%d %d C%d %d %d %d %d %d", x1, y1, mid, y1, mid, y2, x2, y2),
			Label:   from.Name + " → " + to.Name,
			Targets: anchor,
			Anchor:  anchor,
			Changed: added[edge.key()],
		})
	}
	return diagram
}

func diagramLabel(name string) string {
	runes := []rune(name)
	if len(runes) > 23 {
		return string(runes[:22]) + "…"
	}
	return name
}

func recentArchitectureActivity(snapshot architectureSnapshot, diagram architectureDiagram, intents []HubIntent) []architectureActivity {
	visible := make(map[string]bool, len(diagram.Nodes))
	for _, node := range diagram.Nodes {
		visible[node.Anchor] = true
	}
	for _, edge := range diagram.Edges {
		for _, anchor := range strings.Fields(edge.Targets) {
			visible[anchor] = true
		}
	}
	var activity []architectureActivity
	for _, intent := range intents {
		if intent.Status != "merged" && intent.Status != "proposed" {
			continue
		}
		var targets []string
		for _, node := range snapshot.SystemImpact(intent.FilesTouched).Nodes {
			anchor := architectureAnchor("system", node.ID)
			if node.Direct && visible[anchor] {
				targets = append(targets, anchor)
			}
		}
		for _, edge := range snapshot.System.Edges {
			anchor := architectureAnchor("relationship", edge.key())
			if !visible[anchor] {
				continue
			}
			for _, ref := range edge.Evidence {
				file, _ := architectureReference(ref)
				if containsArchitectureFile(intent.FilesTouched, file) {
					targets = append(targets, anchor)
					break
				}
			}
		}
		if len(targets) == 0 {
			continue
		}
		activity = append(activity, architectureActivity{ID: intent.ID, Title: intent.Title, Targets: strings.Join(targets, " ")})
		if len(activity) == 3 {
			break
		}
	}
	return activity
}

func containsArchitectureFile(files []string, target string) bool {
	for _, file := range files {
		if file == target {
			return true
		}
	}
	return false
}
