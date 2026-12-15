package hub

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// The first screen is a small neighborhood of a flow. Full, unabridged
// relationships and independent source layers remain on Architecture.
func (ws flowWorkspace) Guide(lang string) ruleGuide {
	if ws.Rule == nil || len(ws.Flow.Scenarios) == 0 {
		return ruleGuide{}
	}
	return ws.Rule.Guide[lang]
}

func (ws flowWorkspace) StepLabel(lang string, i int) string {
	guide := ws.Guide(lang)
	if len(guide.Steps) == len(ws.Steps) {
		return guide.Steps[i]
	}
	return systemArchitectureLabel(lang, ws.Steps[i].Label)
}

// A condensed view can omit steps or include just one of their locations.
// Keep native links pointing at the original technical evidence.
func (ws flowWorkspace) StepAnchor(step architectureFlowStep) string {
	for i, s := range ws.Flow.Steps {
		if s.Label == step.Label && len(step.Evidence) > 0 && slices.Contains(s.Evidence, step.Evidence[0]) {
			return fmt.Sprintf("technical-%d", i)
		}
	}
	return "flow-details"
}

func (n architectureNode) LocalName(lang string) string {
	if label := n.Labels[lang]; label != "" {
		return label
	}
	return n.Name
}

type flowWorkspace struct {
	Flow     architectureFlow
	Rule     *behaviorRule
	Record   *HubIntent
	Decision *HubDecision
	Match    string
	Steps    []architectureFlowStep
	Tests    []flowTest
	Map      focusMap
}

func (v *architectureView) workspace(selected *architectureFlow) *flowWorkspace {
	if len(v.Snapshot.Flows) == 0 {
		return nil
	}
	if selected == nil {
		best := -1
		for i, f := range v.Snapshot.Flows {
			// Prefer checked behavior, followed by contracts with explicit
			// conditions and tests. Keep discovery order for equivalent flows.
			score := min(5, len(f.Outcomes)) + min(3, len(f.Tests))
			if len(f.Scenarios) > 0 {
				score += 50
			}
			if f.Intent != "" {
				score += 20
			}
			for _, r := range v.FlowRules(f.ID) {
				if r.Check != nil {
					score += 30
				}
				if r.When != "" && len(r.Tests) > 0 {
					score += 5
				}
			}
			if score > best {
				selected, best = &v.Snapshot.Flows[i], score
			}
		}
	}
	f := *selected
	ws := &flowWorkspace{Flow: f, Tests: f.Tests, Map: v.focusMap(f)}
	for _, rule := range v.FlowRules(f.ID) {
		if rule.Origin == "team" && (ws.Rule == nil || rule.Check != nil) {
			r := rule
			ws.Rule = &r
			if rule.Check != nil {
				break
			}
		}
	}
	ws.Steps = f.Steps
	if len(f.Outcomes) == 0 {
		ws.Steps = compactSteps(f, v.FlowRules(f.ID))
	}
	if ws.Rule != nil && ws.Rule.Check != nil && len(f.Steps) > 1 && f.Steps[1].From == "CLI" {
		first := f.Steps[1]
		if len(first.Evidence) > 1 {
			first.Evidence = []string{first.Evidence[1]}
		}
		ws.Steps = append([]architectureFlowStep{first}, ws.Steps...)
	}
	if ws.Rule != nil && len(ws.Rule.Tests) > 0 {
		ws.Tests = ws.Rule.Tests
	}
	for _, event := range v.ForFlow(f.ID) {
		in, ok := v.byID[event.ID]
		if !ok {
			continue
		}
		if ws.Record != nil && event.FlowSources[f.ID] != "team" {
			continue
		}
		ws.Record, ws.Match = &in, event.FlowSources[f.ID]
		ws.Decision = v.FlowDecision(f.ID, in)
		if ws.Match == "team" {
			break
		}
	}
	return ws
}

type focusMap struct {
	Nodes  []focusNode
	Edges  []focusEdge
	Source string
	Mixed  bool
	More   int
}

type focusNode struct {
	architectureNode
	Slot     int
	Selected bool
}

type focusEdge struct {
	architectureEdge
	Inferred            bool
	FromNode, ToNode    architectureNode
	Caption             string
	Position, Direction string
}

func (e focusEdge) Edge() architectureEdge { return e.architectureEdge }

func (v *architectureView) OutcomeTests(id, label string) []flowTest {
	for _, r := range v.FlowRules(id) {
		if r.Name == label {
			return r.Tests
		}
	}
	return nil
}

func (v *architectureView) focusMap(f architectureFlow) focusMap {
	s := v.Snapshot
	graph, source := s.System, "system"
	// A shared folder alone does not establish a design link. Both
	// endpoints must be touched by this flow before preferring that view.
	for _, e := range s.Design.Edges {
		if slices.Contains(f.Components, e.From) && slices.Contains(f.Components, e.To) {
			graph, source = s.Design, "design"
			break
		}
	}
	extra := map[string]bool{}
	if source == "design" {
		graph.Edges = slices.Clone(graph.Edges)
		for _, read := range s.sharedReads {
			if !flowHasSource(f, read.edge.Evidence) {
				continue
			}
			for _, peer := range s.sharedReads {
				if peer.target != read.target || peer.edge.To != read.edge.To || peer.edge.From == read.edge.From {
					continue
				}
				known := slices.ContainsFunc(graph.Edges, func(e architectureEdge) bool { return e.From == peer.edge.From && e.To == peer.edge.To })
				if !known {
					graph.Edges = append(graph.Edges, peer.edge)
					extra[peer.edge.key()] = true
				}
			}
		}
	}
	var ids []string
	nodes := map[string]architectureNode{}
	for _, node := range graph.Nodes {
		nodes[node.ID] = node
	}
	for _, id := range f.Components {
		if _, ok := nodes[id]; ok {
			ids = addEvidence(ids, id)
		}
	}
	if len(ids) == 0 {
		return focusMap{}
	}
	focus := ids[min(1, len(ids)-1)]
	for _, id := range ids {
		if strings.EqualFold(f.Name, id) {
			focus = id
			break
		}
	}
	for _, e := range graph.Edges {
		if e.From == focus || e.To == focus {
			ids = addEvidence(addEvidence(ids, e.From), e.To)
		}
	}
	for _, e := range graph.Edges {
		if slices.Contains(ids, e.To) && nodes[e.From].Kind != "go-cli" {
			ids = addEvidence(ids, e.From)
		}
	}
	ids = ids[:min(6, len(ids))]
	var pairs []focusEdge
	index := map[[2]string]int{}
	for _, e := range graph.Edges {
		if e.From == e.To || !slices.Contains(ids, e.From) || !slices.Contains(ids, e.To) {
			continue
		}
		key := [2]string{e.From, e.To}
		if n, ok := index[key]; ok {
			// Prefer the action evidenced by this flow over general setup.
			if !flowHasSource(f, e.Evidence) && e.Label != "polls task queue" {
				continue
			}
			pairs[n].architectureEdge = e
			continue
		}
		index[key] = len(pairs)
		pairs = append(pairs, focusEdge{architectureEdge: e, FromNode: nodes[e.From], ToNode: nodes[e.To]})
	}
	if len(pairs) == 0 {
		return focusMap{}
	}
	slots := mapSlots(ids, pairs, focus)
	result := focusMap{Source: source}
	shown := map[string]bool{}
	for _, e := range pairs {
		a, b := slots[e.From], slots[e.To]
		if !neighbors(a, b) {
			result.More++
			continue
		}
		e.Position = fmt.Sprintf("%d-%d", min(a, b), max(a, b))
		e.Direction = map[int]string{1: "right", -1: "left", 3: "down", -3: "up"}[b-a]
		e.Caption = diagramEdgeCaption(e.Label)
		if extra[e.key()] {
			e.Inferred, result.Mixed = true, true
			e.Caption = "reads"
		}
		shown[e.From], shown[e.To] = true, true
		result.Edges = append(result.Edges, e)
	}
	for _, id := range ids {
		if shown[id] {
			result.Nodes = append(result.Nodes, focusNode{nodes[id], slots[id], id == focus})
		}
	}
	sort.Slice(result.Nodes, func(i, j int) bool { return result.Nodes[i].Slot < result.Nodes[j].Slot })
	return result
}

func flowHasSource(f architectureFlow, refs []string) bool {
	for _, step := range f.Steps {
		for _, ref := range step.Evidence {
			if slices.Contains(refs, ref) {
				return true
			}
		}
	}
	return false
}

func neighbors(a, b int) bool {
	if a > b {
		a, b = b, a
	}
	return b-a == 3 || b-a == 1 && a/3 == b/3
}

// At most 720 placements. Only connect adjacent cells: a label can never
// cross a component. Omitted links are counted, never rerouted via a node.
func mapSlots(ids []string, links []focusEdge, focus string) map[string]int {
	best, chosen := -1, map[string]int{}
	slots := map[string]int{}
	var visit func(int, int)
	visit = func(i, used int) {
		if i < len(ids) {
			for pos := 0; pos < 6; pos++ {
				if used&(1<<pos) == 0 {
					slots[ids[i]] = pos
					visit(i+1, used|1<<pos)
				}
			}
			return
		}
		score := 0
		if slots[focus] == 1 {
			score += 16
		}
		if slots[ids[0]] == 0 {
			score += 12
		}
		for _, link := range links {
			a, b := slots[link.From], slots[link.To]
			if !neighbors(a, b) {
				continue
			}
			score += 100
			if link.From == focus || link.To == focus {
				score += 20
			}
			if b > a {
				score += 3
			}
			if b-a == 1 {
				score += 4
			}
		}
		if score > best {
			best = score
			for id, pos := range slots {
				chosen[id] = pos
			}
		}
	}
	visit(0, 0)
	return chosen
}
