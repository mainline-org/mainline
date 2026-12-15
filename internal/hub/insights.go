package hub

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
)

func flowURL(id string) string {
	sum := sha256.Sum256([]byte(id))
	return fmt.Sprintf("flows/%x.html", sum[:10])
}

func (v *architectureView) flow(id string) *architectureFlow {
	for i := range v.Snapshot.Flows {
		if v.Snapshot.Flows[i].ID == id {
			return &v.Snapshot.Flows[i]
		}
	}
	return nil
}

func (v *architectureView) ComponentFlows(id string) []architectureFlow {
	return v.Snapshot.ComponentFlows(id)
}

func (s architectureSnapshot) ComponentFlows(id string) []architectureFlow {
	var flows []architectureFlow
	for _, flow := range s.Flows {
		if slices.Contains(flow.Components, id) {
			flows = append(flows, flow)
		}
	}
	return flows
}

func (v *architectureView) FlowRules(id string) []behaviorRule {
	var rules []behaviorRule
	for _, r := range v.Snapshot.Rules {
		if r.Flow == id {
			rules = append(rules, r)
		}
	}
	return rules
}

func (v *architectureView) FlowDecision(id string, in HubIntent) *HubDecision {
	var terms []string
	for _, rule := range v.FlowRules(id) {
		if rule.Intent == in.ID && rule.Check != nil {
			terms = append(terms, strings.ToLower(rule.Check.Calls))
		}
	}
	return matchingDecision(in.Decisions, terms)
}

func (v *architectureView) DeltaFlow(d behaviorDelta) *architectureFlow {
	if d.Kind == "flow" {
		return v.flow(d.ID)
	}
	if d.Kind == "rule" {
		for _, r := range v.Snapshot.Rules {
			if r.ID == d.ID {
				return v.flow(r.Flow)
			}
		}
	}
	return nil
}

func (v *architectureView) StructuralChange() bool {
	for _, diff := range v.Diff {
		if len(diff.Added)+len(diff.Removed)+len(diff.Updated) > 0 {
			return true
		}
	}
	return false
}

func (v *architectureView) FlowDelta(id string) *behaviorDelta {
	for i := range v.BehaviorChanges {
		if d := &v.BehaviorChanges[i]; d.Kind == "flow" && d.ID == id {
			return d
		}
	}
	return nil
}

func (v *architectureView) Event(id string) *ChangeEvent {
	for i := range v.History {
		if v.History[i].ID == id {
			return &v.History[i]
		}
	}
	return nil
}

func (f architectureFlow) Signature() string { return f.signature() }

// Order lanes by first occurrence. Partial or very wide sequences stay
// readable as text without inventing missing participants.
func (f architectureFlow) Lanes() []string {
	if f.Branches {
		return nil
	}
	var names []string
	for _, step := range f.Steps {
		if step.From == "" || step.To == "" {
			return nil
		}
		names = addEvidence(names, step.From)
		names = addEvidence(names, step.To)
		if len(names) > 6 {
			return nil
		}
	}
	if len(names) < 2 || len(f.Steps) < 2 {
		return nil
	}
	return names
}

func laneCenter(lanes []string, name string) string {
	return fmt.Sprintf("%.2f%%", (float64(slices.Index(lanes, name))+0.5)*100/float64(len(lanes)))
}

func (s symbolRef) Anchor() string {
	return architectureAnchor("symbol", s.Evidence+" "+s.Name)
}

func (v *architectureView) SymbolsByFile() map[string][]symbolRef {
	byFile := make(map[string][]symbolRef)
	for _, sym := range v.Snapshot.symbols {
		file, _ := architectureReference(sym.Evidence)
		byFile[file] = append(byFile[file], sym)
	}
	return byFile
}

func stepKind(label string) string { return outcomeStatus.FindString(label) }

// For long command handlers, lead with the repeated operation and its
// enclosing guards. The technical view retains every observed call.
func compactSteps(flow architectureFlow, rules []behaviorRule) []architectureFlowStep {
	if len(flow.Outcomes) > 0 {
		return flow.Outcomes
	}
	var checked []architectureFlowStep
	for _, step := range flow.Steps {
		for _, rule := range rules {
			if c := rule.Check; rule.Flow == flow.ID && c != nil && (c.Calls == step.Label || c.After == step.Label) && step.From == step.To {
				checked = append(checked, step)
				break
			}
		}
	}
	if len(checked) > 0 {
		return checked
	}
	if len(flow.Steps) <= 7 {
		return flow.Steps
	}
	repeated := map[string]int{}
	for _, s := range flow.Steps {
		repeated[s.Label]++
	}
	var out []architectureFlowStep
	for i, s := range flow.Steps {
		if i < 2 || repeated[s.Label] == 2 || (s.When != "" && repeated[s.Label] == 1) {
			out = append(out, s)
		}
	}
	return out
}

func architectureSearch(view *architectureView) []searchEntry {
	var out []searchEntry
	sn := view.Snapshot
	for _, f := range sn.Flows {
		parts := []string{f.ID, f.Summary, f.Route, f.Intent}
		aliases := []string{f.ID, f.signature()}
		targets := map[string]string{}
		for _, r := range view.FlowRules(f.ID) {
			aliases = append(aliases, r.ID)
		}
		for i, out := range f.Outcomes {
			for _, word := range codeWord.FindAllString(out.Label, -1) {
				key := strings.ToLower(word)
				if _, exists := targets[key]; exists {
					// A shared code can describe distinct outcomes.
					targets[key] = ""
				} else {
					targets[key] = fmt.Sprintf("case-%d", i)
				}
			}
		}
		if f.Branches {
			for i, step := range f.Steps {
				if step.Argument == "" {
					continue
				}
				key := f.Name + " " + step.Argument
				aliases = append(aliases, key, f.Executable+" "+key)
				for _, term := range []string{key, f.Executable + " " + key, step.Label} {
					targets[strings.ToLower(term)] = fmt.Sprintf("step-%d", i)
				}
			}
		}
		if f.Executable != "" {
			aliases = append(aliases, f.Executable+" "+f.Name)
		}
		for _, event := range view.ForFlow(f.ID) {
			parts = append(parts, event.ID)
		}
		for _, list := range [][]architectureFlowStep{f.Steps, f.Outcomes} {
			for _, s := range list {
				parts = append(parts, s.When, s.From, s.To)
				aliases = append(aliases, s.Label)
				for _, ref := range s.Evidence {
					file, _ := architectureReference(ref)
					aliases = append(aliases, ref, file)
				}
				aliases = append(aliases, codeWord.FindAllString(s.Label, -1)...)
			}
		}
		for _, t := range f.Tests {
			aliases = append(aliases, t.Name, t.Evidence)
		}
		out = append(out, searchEntry{Type: "flow", Title: f.Name, Text: strings.Join(parts, " "), Aliases: aliases, Targets: targets, URL: flowURL(f.ID)})
	}
	for _, r := range sn.Rules {
		out = append(out, searchEntry{Type: "rule", Title: r.Name, Text: strings.Join([]string{r.ID, r.When, r.Why, r.Intent}, " "), URL: "behavior.html#" + architectureAnchor("rule", r.ID)})
	}
	for _, state := range sn.States {
		var labels []string
		for _, t := range state.Transitions {
			labels = append(labels, t.From, t.To, t.When)
		}
		out = append(out, searchEntry{Type: "state", Title: state.Name, Text: strings.Join(labels, " "), URL: "behavior.html#" + architectureAnchor("state", state.Name)})
	}
	for _, guard := range view.Guards {
		out = append(out, searchEntry{Type: "constraint", Title: guard.What, Text: guard.ID + " " + guard.Why, URL: "behavior.html#" + architectureAnchor("guard", guard.ID)})
	}
	for _, part := range []struct {
		kind  string
		graph architectureGraph
	}{{"system", sn.System}, {"design", sn.Design}, {"code", sn.Code}} {
		for _, n := range part.graph.Nodes {
			out = append(out, searchEntry{Type: "component", Title: n.Name, Text: n.ID + " " + n.Description + " " + strings.Join(n.Paths, " "), URL: "architecture.html#" + architectureAnchor(part.kind, n.ID)})
		}
	}
	for _, component := range sn.Code.Nodes {
		for _, file := range component.Files {
			out = append(out, searchEntry{Type: "source", Title: file, Text: file, URL: "architecture.html#" + architectureAnchor("file", file)})
		}
	}
	for _, symbol := range sn.symbols {
		out = append(out, searchEntry{Type: "symbol", Title: symbol.Name + " · " + symbol.Evidence, Text: symbol.Name, URL: "architecture.html#" + symbol.Anchor()})
	}
	return out
}
