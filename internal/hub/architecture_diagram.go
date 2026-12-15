package hub

import (
	"fmt"
	"sort"
	"strings"
)

type architectureDiagram struct {
	Nodes  []diagramNode
	Edges  []diagramEdge
	Width  int
	Height int
	Groups []diagramGroup
	Hidden int
}

type diagramGroup struct {
	Name                string
	X, Y, Width, Height int
}

type diagramNode struct {
	Outgoing []diagramLink
	Anchor   string
	Name     string
	Label    string
	Kind     string
	X        int
	Y        int
}

type diagramLink struct {
	Name, Caption, Anchor, Targets string
	Changed                        bool
}

type diagramEdge struct {
	Endpoints      string
	Path           string
	Label          string
	Caption        string
	LabelX, LabelY int
	Targets        string
	Anchor         string
	Changed        bool
}

type architectureActivity struct {
	ID      string
	Title   string
	Targets string
}

const diagramNodeWidth = 184
const diagramNodeHeight = 62
const diagramColumnStride = 286
const diagramRowStride = 106

func systemDiagram(graph architectureGraph, source string, limit int, changes ...architectureRelationshipChange) architectureDiagram {
	diagram := architectureDiagram{Height: 82}
	if limit > 0 && len(graph.Nodes) > limit {
		degree := make(map[string]int)
		for _, edge := range graph.Edges {
			degree[edge.From]++
			degree[edge.To]++
		}
		nodes := append([]architectureNode(nil), graph.Nodes...)
		sort.SliceStable(nodes, func(i, j int) bool { return degree[nodes[i].ID] > degree[nodes[j].ID] })
		diagram.Hidden = len(nodes) - limit
		graph.Nodes = nodes[:limit]
	}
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
		name := node.Name
		if node.Kind == "encore-api" {
			name = "HTTP API"
		}
		if node.Kind == "temporal-client" {
			name = "Temporal Client"
		}
		if node.Kind == "temporal-worker" {
			name = "Temporal Worker"
		}
		position := diagramNode{
			Anchor: architectureAnchor(source, node.ID),
			Name:   node.Name, Label: diagramLabel(name), Kind: node.Kind,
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
		rows := [2]int{}
		for _, member := range graph.Nodes {
			if member.Group == node.Group {
				column := 0
				row := rows[0]
				switch member.Kind {
				case "temporal-client", "temporal-worker":
					column, row = 1, rows[1]
				}
				place(member, 36+column*diagramColumnStride, nextY+48+row*diagramRowStride)
				rows[column]++
			}
		}
		width := 48 + diagramColumnStride + diagramNodeWidth
		height := 128 + (max(rows[0], rows[1])-1)*diagramRowStride
		diagram.Groups = append(diagram.Groups, diagramGroup{groups[node.Group], 12, nextY, width, height})
		diagram.Width = max(diagram.Width, 24+width)
		diagram.Height = max(diagram.Height, nextY+height+14)
		nextY += height + 30
	}
	layers := architectureLayers(graph)
	rows := make(map[int]int)
	for _, node := range graph.Nodes {
		if _, placed := positions[node.ID]; placed {
			continue
		}
		column := layers[node.ID]
		x, y := 20+column*diagramColumnStride, nextY+rows[column]*diagramRowStride
		if node.Kind == "external-service" && len(diagram.Groups) > 0 {
			x = 36 + 2*diagramColumnStride + 18
			y = 14 + rows[column]*diagramRowStride + diagram.Groups[0].Height/2 - diagramNodeHeight/2
		}
		place(node, x, y)
		rows[column]++
	}
	var lanes map[[2]string]int
	if len(diagram.Groups) == 0 && source == "system" {
		lanes = diagram.systemLanes(graph, positions)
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
		if edge.Label == "creates worker in service process" {
			// The boundary conveys this initialization relationship.
			continue
		}
		from, haveFrom := positions[edge.From]
		to, haveTo := positions[edge.To]
		key := [2]string{edge.From, edge.To}
		if !haveFrom || !haveTo {
			continue
		}
		anchor := architectureAnchor(diagramEdgeNamespace(source), edge.key())
		if index, exists := drawn[key]; exists {
			diagram.Edges[index].Targets += " " + anchor
			if added[edge.key()] {
				diagram.Edges[index].Changed = true
				diagram.Edges[index].Anchor = anchor
				diagram.Edges[index].Caption = diagramEdgeCaption(edge.Label)
			} else if !diagram.Edges[index].Changed && (edge.Label == "signals workflow" || edge.Label == "polls task queue") {
				diagram.Edges[index].Caption = diagramEdgeCaption(edge.Label)
			}
			continue
		}
		drawn[key] = len(diagram.Edges)
		x1, x2 := from.X+diagramNodeWidth, to.X-7
		if from.X > to.X {
			x1, x2 = from.X, to.X+diagramNodeWidth+7
		}
		y1, y2 := from.Y+diagramNodeHeight/2, to.Y+diagramNodeHeight/2
		if lane, ok := lanes[key]; ok {
			// Route above or below the intervening components. Keep the
			// vertical segments inside the gaps between columns.
			offset := 19
			if lane < from.Y {
				offset = -offset
			}
			a, b := x1+17, x2-17
			diagram.Edges = append(diagram.Edges, diagramEdge{
				Endpoints: from.Anchor + " " + to.Anchor,
				Path:      fmt.Sprintf("M%d %d H%d V%d H%d V%d H%d", x1, y1+offset, a, lane, b, y2+offset, x2),
				Label:     from.Name + " → " + to.Name, Targets: anchor, Anchor: anchor, Changed: added[edge.key()],
				Caption: diagramEdgeCaption(edge.Label), LabelX: (a + b) / 2, LabelY: lane - 6,
			})
			continue
		}
		mid := (x1 + x2) / 2
		obstructed := false
		if from.Y == to.Y && (from.X-to.X > diagramColumnStride || to.X-from.X > diagramColumnStride) {
			for _, other := range positions {
				if other.Y == from.Y && other.X > min(from.X, to.X) && other.X < max(from.X, to.X) {
					obstructed = true
					break
				}
			}
		}
		if obstructed {
			x1, x2 = from.X+diagramNodeWidth/2, to.X+diagramNodeWidth/2
			top := from.Y - 11
			diagram.Edges = append(diagram.Edges, diagramEdge{
				Endpoints: from.Anchor + " " + to.Anchor,
				Path:      fmt.Sprintf("M%d %d V%d H%d V%d", x1, from.Y, top, x2, to.Y-7),
				Label:     from.Name + " → " + to.Name, Targets: anchor, Anchor: anchor, Changed: added[edge.key()],
				Caption: diagramEdgeCaption(edge.Label), LabelX: (x1 + x2) / 2, LabelY: top - 7,
			})
			continue
		}
		if from.X != to.X && y1 != y2 {
			if y1 < y2 {
				y1 += 10
				y2 -= 12
			} else if y1 > y2 {
				y1 -= 10
				y2 += 12
			}
		}
		if from.X == to.X {
			x1, x2 = from.X+diagramNodeWidth/2, to.X+diagramNodeWidth/2
			y1, y2 = from.Y+diagramNodeHeight, to.Y-7
			if from.Y > to.Y {
				y1, y2 = from.Y, to.Y+diagramNodeHeight+7
			}
			mid = x1
		}
		labelX, labelY := (x1+x2)/2, (y1+y2)/2-9
		if from.X == to.X {
			labelX += 54
			labelY += 12
		} else if y1 != y2 {
			labelY = (y1 + y2) / 2
		}
		diagram.Edges = append(diagram.Edges, diagramEdge{
			Endpoints: from.Anchor + " " + to.Anchor,
			Path:      fmt.Sprintf("M%d %d C%d %d %d %d %d %d", x1, y1, mid, y1, mid, y2, x2, y2),
			Label:     from.Name + " → " + to.Name,
			Targets:   anchor,
			Anchor:    anchor,
			Changed:   added[edge.key()],
			Caption:   diagramEdgeCaption(edge.Label),
			LabelX:    labelX,
			LabelY:    labelY,
		})
	}
	// Use the same grouped edges, targets and order in the narrow layout.
	nodes := make(map[string]*diagramNode)
	for i := range diagram.Nodes {
		nodes[diagram.Nodes[i].Anchor] = &diagram.Nodes[i]
	}
	for _, e := range diagram.Edges {
		left, right, _ := strings.Cut(e.Endpoints, " ")
		from, to := nodes[left], nodes[right]
		target := e.Anchor
		if source == "code" {
			target = to.Anchor
		}
		from.Outgoing = append(from.Outgoing, diagramLink{to.Name, e.Caption, target, e.Targets, e.Changed})
	}
	return diagram
}

// Center columns and reserve a separate labeled lane for each non-adjacent
// pair. Count only the visible components, including in a limited preview.
func (d *architectureDiagram) systemLanes(g architectureGraph, positions map[string]diagramNode) map[[2]string]int {
	bottom := make(map[int]int)
	for _, n := range d.Nodes {
		bottom[n.X] = max(bottom[n.X], n.Y+diagramNodeHeight+14)
	}
	lanes := make(map[[2]string]int)
	top := 0
	height := d.Height
	for _, e := range g.Edges {
		a, b := positions[e.From], positions[e.To]
		key := [2]string{e.From, e.To}
		if _, ok := lanes[key]; ok || a.Anchor == "" || b.Anchor == "" || b.X-a.X <= diagramColumnStride {
			continue
		}
		const spacing = 24
		if a.Y+b.Y+diagramNodeHeight <= (bottom[a.X]+bottom[b.X])/2 {
			top += spacing
			lanes[key] = top
		} else {
			lanes[key] = -height - 7
			height += spacing
		}
	}
	for pair, lane := range lanes {
		if lane < 0 {
			lanes[pair] = top - lane
		}
	}
	for i, n := range d.Nodes {
		n.Y += top + (d.Height-bottom[n.X])/2
		d.Nodes[i] = n
		positions[g.Nodes[i].ID] = n
	}
	d.Height = top + height
	return lanes
}

func diagramEdgeNamespace(source string) string {
	if source == "design" {
		return "design-relationship"
	}
	return "relationship"
}

func diagramEdgeCaption(label string) string {
	switch label {
	case "calls handler", "calls methods":
		return "calls"
	case "constructs":
		return "creates"
	case "queries workflow":
		return "queries"
	case "starts workflow":
		return "starts"
	case "reads workflow result":
		return "reads"
	case "creates worker in service process":
		return "creates worker"
	case "initializes service client":
		return "initializes"
	case "connects to Temporal":
		return "connects"
	case "signals workflow":
		return "signals"
	case "signals workflow via RPC", "signals workflow via RPC with request ID":
		return "Signal RPC"
	case "polls task queue", "configures a task queue worker":
		return "polls queue"
	case "registers workflow":
		return "registers"
	case "go-import":
		return ""
	case "runs sync or explicit pin":
		return "sync / pin"
	case "rebuilds after auto-pin":
		return "rebuilds view"
	case "writes commit links":
		return "writes links"
	case "reads the synced view":
		return "reads view"
	}
	return diagramLabel(label)
}

// Arrange acyclic dependencies in the direction of their arrows. Cycles
// share the final column so preview generation remains bounded.
func architectureLayers(graph architectureGraph) map[string]int {
	degree := make(map[string]int)
	layers := make(map[string]int)
	adjacent := make(map[string][]string)
	for _, node := range graph.Nodes {
		degree[node.ID] = 0
	}
	for _, edge := range graph.Edges {
		_, from := degree[edge.From]
		_, to := degree[edge.To]
		if from && to && edge.From != edge.To {
			adjacent[edge.From] = append(adjacent[edge.From], edge.To)
			degree[edge.To]++
		}
	}
	var queue []string
	for _, node := range graph.Nodes {
		if degree[node.ID] == 0 {
			queue = append(queue, node.ID)
		}
	}
	tail := 0
	for i := 0; i < len(queue); i++ {
		from := queue[i]
		for _, to := range adjacent[from] {
			layers[to] = max(layers[to], layers[from]+1)
			if degree[to]--; degree[to] == 0 {
				tail = max(tail, layers[to])
				queue = append(queue, to)
			}
		}
	}
	for id, count := range degree {
		if count > 0 {
			layers[id] = tail + 1
		}
	}
	return layers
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
		source, graph := snapshot.Overview()
		code, design := architectureImpact(snapshot, intent.FilesTouched)
		impact := snapshot.SystemImpact(intent.FilesTouched)
		switch source {
		case "design":
			impact = design
		case "code":
			impact = code
		}
		for _, node := range impact.Nodes {
			anchor := architectureAnchor(source, node.ID)
			if node.Direct && visible[anchor] {
				targets = append(targets, anchor)
			}
		}
		for _, edge := range graph.Edges {
			anchor := architectureAnchor(diagramEdgeNamespace(source), edge.key())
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
