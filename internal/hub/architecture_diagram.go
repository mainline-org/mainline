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
	Path  string
	Label string
}

type architectureActivity struct {
	ID      string
	Title   string
	Targets string
}

const diagramNodeWidth = 184
const diagramNodeHeight = 56

func systemDiagram(graph architectureGraph, source string, limit int) architectureDiagram {
	if limit > 0 && len(graph.Nodes) > limit {
		graph.Nodes = graph.Nodes[:limit]
	}
	diagram := architectureDiagram{Height: 82}
	nextRow := [5]int{}
	positions := make(map[string]diagramNode)
	columns := make(map[int]int)
	if source == "system" {
		for _, node := range graph.Nodes {
			columns[architectureColumn(node.Kind)] = 0
		}
		index := 0
		for kind := range nextRow {
			if _, ok := columns[kind]; ok {
				columns[kind] = index
				index++
			}
		}
	}
	for i, node := range graph.Nodes {
		column := i % 4
		if source == "system" {
			column = columns[architectureColumn(node.Kind)]
		}
		position := diagramNode{
			Anchor: architectureAnchor(source, node.ID),
			Name:   node.Name, Label: diagramLabel(node.Name), Kind: node.Kind,
			X: 12 + column*218, Y: 14 + nextRow[column]*84,
		}
		nextRow[column]++
		if right := position.X + diagramNodeWidth + 12; right > diagram.Width {
			diagram.Width = right
		}
		diagram.Nodes = append(diagram.Nodes, position)
		positions[node.ID] = position
		if bottom := position.Y + diagramNodeHeight + 14; bottom > diagram.Height {
			diagram.Height = bottom
		}
	}
	// The diagram summarizes connectivity. The adjacent relationship list
	// keeps each operation and its exact source evidence separately.
	drawn := make(map[[2]string]bool)
	for _, edge := range graph.Edges {
		from, haveFrom := positions[edge.From]
		to, haveTo := positions[edge.To]
		key := [2]string{edge.From, edge.To}
		if !haveFrom || !haveTo || drawn[key] {
			continue
		}
		drawn[key] = true
		x1, x2 := from.X+diagramNodeWidth, to.X-7
		if from.X > to.X {
			x1, x2 = from.X, to.X+diagramNodeWidth+7
		}
		y1, y2 := from.Y+diagramNodeHeight/2, to.Y+diagramNodeHeight/2
		mid := (x1 + x2) / 2
		if from.X == to.X {
			x1, x2 = from.X+diagramNodeWidth/2, to.X+diagramNodeWidth/2
			y1, y2 = from.Y+diagramNodeHeight, to.Y-7
			if from.Y > to.Y {
				y1, y2 = from.Y, to.Y+diagramNodeHeight+7
			}
			mid = x1
		}
		diagram.Edges = append(diagram.Edges, diagramEdge{
			Path:  fmt.Sprintf("M%d %d C%d %d %d %d %d %d", x1, y1, mid, y1, mid, y2, x2, y2),
			Label: from.Name + " → " + to.Name,
		})
	}
	return diagram
}

func architectureColumn(kind string) int {
	switch kind {
	case "encore-api":
		return 0
	case "temporal-client":
		return 1
	case "external-service":
		return 2
	case "temporal-worker":
		return 3
	default:
		return 4
	}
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
