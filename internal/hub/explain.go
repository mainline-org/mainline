package hub

import (
	"slices"
	"sort"
	"strings"

	"github.com/mainline-org/mainline/internal/domain"
)

type symbolRef struct {
	Name     string `json:"name"`
	Evidence string `json:"evidence"`
}

type decisionRecord struct {
	ID        string        `json:"id"`
	Match     string        `json:"match,omitempty"`
	Status    string        `json:"status"`
	Why       string        `json:"why"`
	Decisions []HubDecision `json:"decisions"`
}

// Explanation keeps current source evidence, authored decisions, and active
// human constraints distinct even when they refer to the very same symbol.
type Explanation struct {
	Query      string              `json:"query"`
	Selected   *flowScenario       `json:"selected_scenario,omitempty"`
	Commit     string              `json:"commit"`
	Components []architectureNode  `json:"components,omitempty"`
	Symbols    []symbolRef         `json:"symbols,omitempty"`
	Flows      []architectureFlow  `json:"flows,omitempty"`
	Rules      []behaviorRule      `json:"rules,omitempty"`
	States     []stateMachine      `json:"state_machines,omitempty"`
	Guards     []domain.Constraint `json:"current_guards,omitempty"`
	Decisions  []decisionRecord    `json:"decisions,omitempty"`
	History    []ChangeEvent       `json:"history,omitempty"`
}

func (e Explanation) Found() bool {
	return len(e.Components)+len(e.Symbols)+len(e.Flows)+len(e.Rules)+len(e.States)+len(e.Guards)+len(e.History) > 0
}

// Brief projects the same evidence as the Hub overview. Preserve the full
// result for JSON clients and the detailed CLI without mutating the snapshot.
func (e Explanation) Brief() Explanation {
	brief := e
	brief.Rules, brief.Flows, brief.Decisions = nil, nil, nil
	terms := []string{strings.ToLower(e.Query)}
	for _, rule := range e.Rules {
		if rule.Check != nil {
			terms = append(terms, strings.ToLower(rule.Check.Calls))
		}
		if rule.Origin == "team" {
			brief.Rules = append(brief.Rules, rule)
		}
	}
	for _, flow := range e.Flows {
		flow.Route = flow.signature()
		if len(flow.Outcomes) == 0 {
			flow.Steps = compactSteps(flow, e.Rules)
		} else {
			flow.Steps = nil
			for _, r := range e.Rules {
				if r.Flow == flow.ID && strings.HasSuffix(strings.ToLower(r.ID), ":"+terms[0]) {
					flow.Outcomes = []architectureFlowStep{{Label: r.Name, When: r.When, Evidence: r.Evidence}}
					flow.Tests = r.Tests
					break
				}
			}
		}
		brief.Flows = append(brief.Flows, flow)
	}
	for _, record := range e.Decisions {
		if d := matchingDecision(record.Decisions, terms); d != nil {
			record.Decisions = []HubDecision{*d}
		}
		if len(record.Decisions) > 0 && len(record.Decisions) <= 3 {
			record.Why = ""
		} else if len(record.Decisions) > 3 && record.Why != "" {
			record.Decisions = nil
		}
		brief.Decisions = append(brief.Decisions, record)
	}
	return brief
}

// Prefer the checked operation over a generic flow name. If it occurs
// in several choices, retain the overall context instead of picking one.
func matchingDecision(decisions []HubDecision, terms []string) *HubDecision {
	for i := len(terms) - 1; i >= 0; i-- {
		if terms[i] == "" {
			continue
		}
		var match *HubDecision
		for j, d := range decisions {
			if strings.Contains(strings.ToLower(d.Point+" "+d.Chose), terms[i]) {
				if match != nil {
					return nil
				}
				match = &decisions[j]
			}
		}
		if match != nil {
			return match
		}
	}
	return nil
}

func (s *systemScan) symbols() []symbolRef {
	var refs []symbolRef
	for _, funcs := range s.flowFacts {
		for _, fn := range funcs {
			if fn.name == "_" || fn.name == "init" {
				continue
			}
			name := fn.name
			if fn.receiverType != "" {
				name = fn.receiverType + "." + name
			}
			refs = append(refs, symbolRef{Name: name, Evidence: fn.source})
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Evidence < refs[j].Evidence })
	return refs
}

func matchesRef(q, ref string) bool {
	file, _ := architectureReference(ref)
	return q == ref || file == q
}

func (f architectureFlow) entryMatches(q string) bool {
	return strings.EqualFold(f.ID, q) || strings.EqualFold(f.Name, q) || strings.EqualFold(f.signature(), q) || f.cliSignature(q)
}

func (f architectureFlow) matches(q string) bool {
	if f.entryMatches(q) || strings.Contains(f.Route, "path="+q+" ") || strings.HasSuffix(f.Route, "path="+q) {
		return true
	}
	for _, test := range f.Tests {
		if strings.EqualFold(test.Name, q) || matchesRef(q, test.Evidence) {
			return true
		}
	}
	for _, steps := range [][]architectureFlowStep{f.Steps, f.Outcomes} {
		for _, step := range steps {
			if strings.EqualFold(step.Label, q) || (step.Argument != "" && (q == f.Name+" "+step.Argument || q == f.Executable+" "+f.Name+" "+step.Argument)) {
				return true
			}
			for _, ref := range step.Evidence {
				if matchesRef(q, ref) {
					return true
				}
			}
			for _, code := range codeWord.FindAllString(step.Label, -1) {
				if strings.EqualFold(q, code) {
					return true
				}
			}
		}
	}
	return false
}

func (in HubIntent) searchText() string {
	values := []string{in.ID, in.Title, in.What, in.Why, in.UserGoal, in.Thread, in.CodeCommit, in.MergedMainCommit}
	for _, d := range in.Decisions {
		values = append(values, d.Point, d.Chose, d.Rationale)
		values = append(values, d.Rejected...)
	}
	for _, ap := range in.AntiPatterns {
		values = append(values, ap.What)
	}
	for _, api := range in.APIChanges {
		values = append(values, api.Signature, api.Surface, api.Compatibility)
	}
	for _, model := range in.DataModelChanges {
		values = append(values, model.Name, model.Location, model.MigrationNotes)
	}
	for _, fields := range [][]string{in.Risks, in.Tags, in.Subsystems, in.ArchitecturalClaims, in.BehavioralChanges, in.MigrationNotes} {
		values = append(values, fields...)
	}
	return strings.Join(values, " ")
}

func (v *architectureView) Explain(query string, limit int) Explanation {
	s := v.Snapshot
	q := strings.TrimSpace(query)
	result := Explanation{Query: q, Commit: s.Commit}
	if q == "" || limit < 1 {
		return result
	}
	filename, _ := architectureReference(q)
	if s.ignoredPaths[filename] {
		return result
	}
	files := map[string]bool{}
	symbolRefs := map[string]bool{}
	componentIDs, flowIDs, pinned := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, graph := range []architectureGraph{s.System, s.Design, s.Code} {
		for _, node := range graph.Nodes {
			if strings.EqualFold(node.ID, q) || strings.EqualFold(node.Name, q) {
				componentIDs[node.ID] = true
				if node.Intent != "" {
					pinned[node.Intent] = true
				}
				result.Components = append(result.Components, node)
			}
		}
	}
	for _, symbol := range s.symbols {
		if strings.EqualFold(symbol.Name, q) || strings.HasSuffix(strings.ToLower(symbol.Name), "."+strings.ToLower(q)) || matchesRef(q, symbol.Evidence) {
			file, _ := architectureReference(symbol.Evidence)
			files[file] = true
			symbolRefs[symbol.Evidence] = true
			if len(result.Symbols) < limit {
				result.Symbols = append(result.Symbols, symbol)
			}
		}
	}
	for _, r := range s.Rules {
		if r.Flow != "" && (strings.EqualFold(r.ID, q) || strings.EqualFold(r.Name, q)) {
			flowIDs[r.Flow] = true
		}
	}
	exactFlow := false
	for _, flow := range s.Flows {
		if flow.entryMatches(q) {
			exactFlow = true
			break
		}
	}
	for _, flow := range s.Flows {
		if exactFlow && !flow.entryMatches(q) {
			continue
		}
		match := flow.matches(q) || flowIDs[flow.ID]
		for _, step := range flow.Steps {
			for _, ref := range step.Evidence {
				match = match || symbolRefs[ref]
			}
		}
		for _, id := range flow.Components {
			match = match || componentIDs[id]
		}
		if !match {
			continue
		}
		flowIDs[flow.ID] = true
		if flow.Intent != "" {
			pinned[flow.Intent] = true
		}
		for _, step := range flow.Steps {
			for _, ref := range step.Evidence {
				file, _ := architectureReference(ref)
				files[file] = true
			}
		}
		result.Flows = append(result.Flows, flow)
	}
	for _, r := range s.Rules {
		if flowIDs[r.Flow] || strings.EqualFold(r.ID, q) || strings.Contains(strings.ToLower(r.Name), strings.ToLower(q)) {
			result.Rules = append(result.Rules, r)
			if r.Intent != "" {
				pinned[r.Intent] = true
			}
		}
	}
	for _, state := range s.States {
		match := strings.EqualFold(state.Name, q) || flowIDs[state.Flow]
		for _, tr := range state.Transitions {
			match = match || strings.EqualFold(tr.From, q) || strings.EqualFold(tr.To, q)
			for _, ref := range tr.Evidence {
				match = match || matchesRef(q, ref)
			}
		}
		if match {
			result.States = append(result.States, state)
		}
	}
	files[filename] = true
	for _, guard := range v.Guards {
		match := guard.ID == q
		for _, f := range guard.Files {
			match = match || files[f]
		}
		if match {
			result.Guards = append(result.Guards, guard)
		}
	}
	// A design's explicit intent outranks the latest incidental file edit.
	var direct, related, other []ChangeEvent
	code := strings.ToUpper(q)
	codeQuery := !exactFlow && codeWord.FindString(code) == code && len(flowIDs) > 0
	for _, event := range v.History {
		in := v.byID[event.ID]
		if codeQuery {
			// An older change to this endpoint may predate the error entirely.
			if slices.Contains(codeWord.FindAllString(strings.ToUpper(in.searchText()), -1), code) {
				event.Match = "error_code"
				direct = append(direct, event)
			}
			continue
		}
		if pinned[event.ID] || event.ID == q {
			event.Match = "team"
			if event.ID == q {
				event.Match = "intent"
			}
			direct = append(direct, event)
			continue
		}
		for _, id := range event.FlowIDs {
			if flowIDs[id] {
				event.Match = event.FlowSources[id]
				if event.Match == "" {
					event.Match = "flow"
				}
				break
			}
		}
		if event.Match != "" {
			related = append(related, event)
			continue
		}
		if !exactFlow && (containsArchitectureFile(in.FilesTouched, filename) || strings.Contains(strings.ToLower(in.searchText()), strings.ToLower(q))) {
			event.Match = "keyword"
			if containsArchitectureFile(in.FilesTouched, filename) {
				event.Match = "file"
			}
			other = append(other, event)
		}
	}
	for _, events := range [][]ChangeEvent{direct, related, other} {
		for _, event := range events {
			if len(result.History) >= limit {
				break
			}
			result.History = append(result.History, event)
			in := v.byID[event.ID]
			if in.Why != "" || len(in.Decisions) > 0 {
				result.Decisions = append(result.Decisions, decisionRecord{ID: in.ID, Match: event.Match, Status: in.Status, Why: in.Why, Decisions: in.Decisions})
			}
		}
	}
	return result
}

// Timeline preserves Git order even when Explain ranks direct links first.
func (v *architectureView) Timeline(query string) []ChangeEvent {
	result := v.Explain(query, max(len(v.History), 1))
	selected := map[string]bool{}
	for _, e := range result.History {
		selected[e.ID] = true
	}
	var events []ChangeEvent
	for _, e := range v.History {
		if selected[e.ID] {
			events = append(events, e)
		}
	}
	return events
}
