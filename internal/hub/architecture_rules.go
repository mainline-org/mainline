package hub

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// Additional design data is kept separate from observed framework topology.
// A team assertion is not a human-promoted Mainline constraint.
type designDocument struct {
	architectureGraph
	Flows  []architectureFlow `json:"flows,omitempty"`
	States []stateMachine     `json:"state_machines,omitempty"`
	Rules  []behaviorRule     `json:"rules,omitempty"`
}

// Optional team-authored captions are displayed only while the guarded
// call pattern still matches. They never establish a new source claim.
type ruleGuide struct {
	Question      string   `json:"question"`
	Changed       string   `json:"changed"`
	Unchanged     string   `json:"no-change"`
	Disabled      string   `json:"disabled"`
	WithoutRepeat string   `json:"without-repeat"`
	Steps         []string `json:"steps,omitempty"`
}

type behaviorRule struct {
	Guide    map[string]ruleGuide `json:"guide,omitempty"`
	ID       string               `json:"id"`
	Name     string               `json:"name"`
	Why      string               `json:"why,omitempty"`
	When     string               `json:"when,omitempty"`
	Flow     string               `json:"flow,omitempty"`
	Intent   string               `json:"intent,omitempty"`
	Origin   string               `json:"origin"`
	Status   string               `json:"status"`
	Evidence []string             `json:"evidence,omitempty"`
	Tests    []flowTest           `json:"tests,omitempty"`
	Check    *callCheck           `json:"check,omitempty"`
}

// Check a narrow syntax property of a Go method without executing user code.
type callCheck struct {
	File     string `json:"file"`
	Function string `json:"function"`
	Calls    string `json:"calls"`
	MinCalls int    `json:"min_calls"`
	After    string `json:"after,omitempty"`
	When     string `json:"when,omitempty"`
}

func validDesignPath(filename string) bool {
	return filename != "" && filename != "." && filename != ".." && !strings.HasPrefix(filename, "../") &&
		!path.IsAbs(filename) && !strings.ContainsAny(filename, "\x00\\") && path.Clean(filename) == filename
}

func (s *architectureSnapshot) applyDesign(doc designDocument, scan *systemScan, files map[string]string) error {
	s.sharedReads = scan.designReads(s.Design)
	ids := make(map[string]bool)
	for _, f := range s.Flows {
		ids[f.ID] = true
	}
	for _, f := range doc.Flows {
		if strings.TrimSpace(f.ID) == "" || ids[f.ID] || strings.TrimSpace(f.Name) == "" || len(f.Steps) == 0 {
			return fmt.Errorf("invalid or duplicate flow %q", f.ID)
		}
		ids[f.ID] = true
		f.Origin = "team"
		f.Scenarios = nil
		for _, steps := range [][]architectureFlowStep{f.Steps, f.Outcomes} {
			for _, step := range steps {
				if strings.TrimSpace(step.Label) == "" {
					return fmt.Errorf("flow %q needs step labels", f.ID)
				}
			}
		}
		s.Flows = append(s.Flows, f)
	}
	stateNames := make(map[string]bool)
	for _, state := range s.States {
		stateNames[state.Name] = true
	}
	for _, machine := range doc.States {
		if strings.TrimSpace(machine.Name) == "" || stateNames[machine.Name] || len(machine.Transitions) == 0 {
			return fmt.Errorf("invalid state machine %q", machine.Name)
		}
		stateNames[machine.Name] = true
		for _, t := range machine.Transitions {
			if t.From == "" || t.To == "" || t.When == "" {
				return fmt.Errorf("state machine %q needs from, to and when", machine.Name)
			}
		}
		machine.Origin = "team"
		s.States = append(s.States, machine)
	}
	for i := range s.Flows {
		flow := &s.Flows[i]
		for _, step := range flow.Steps {
			for _, ref := range step.Evidence {
				file, _ := architectureReference(ref)
				for _, node := range s.Design.Nodes {
					if componentsMatchingPaths(architectureGraph{Nodes: []architectureNode{node}}, []string{file})[node.ID] {
						flow.Components = addEvidence(flow.Components, node.ID)
						if flow.Intent == "" && node.Intent != "" && strings.EqualFold(node.ID, flow.Name) {
							flow.Intent = node.Intent
						}
					}
				}
			}
		}
	}
	ids = make(map[string]bool)
	for _, rule := range doc.Rules {
		if strings.TrimSpace(rule.ID) == "" || strings.TrimSpace(rule.Name) == "" || ids[rule.ID] {
			return fmt.Errorf("invalid or duplicate rule %q", rule.ID)
		}
		ids[rule.ID] = true
		rule.Origin, rule.Status = "team", "unverified"
		if check := rule.Check; check != nil {
			if !validDesignPath(check.File) || check.Calls == "" || check.Function == "" || check.MinCalls < 1 {
				return fmt.Errorf("invalid method check for rule %q", rule.ID)
			}
			rule.Evidence = nil
			rule.When = check.When
			if !s.ignoredPaths[check.File] {
				rule.Status, rule.Evidence = check.evaluate(scan, files)
			}
		}
		if rule.Flow != "" {
			linked := false
			for i, f := range s.Flows {
				if f.ID == rule.Flow {
					if len(f.Scenarios) == 0 {
						s.Flows[i].Scenarios = projection(f, rule)
					}
					linked = true
					if len(rule.Tests) == 0 && rule.Check != nil {
						// Direct calls to a command can cover many unrelated
						// scenarios. Only highlight tests naming this operation.
						focused := func(t flowTest) bool {
							name := strings.ToLower(t.Name)
							return strings.Contains(name, strings.ToLower(f.Name)) &&
								(strings.Contains(name, strings.ToLower(rule.Check.Calls)) ||
									(rule.Check.After != "" && strings.Contains(name, strings.ToLower(rule.Check.After))))
						}
						sort.SliceStable(f.Tests, func(i, j int) bool { return focused(f.Tests[i]) && !focused(f.Tests[j]) })
						for _, test := range f.Tests {
							if focused(test) {
								rule.Tests = append(rule.Tests, test)
							}
						}
					}
					break
				}
			}
			if !linked {
				rule.Status = "unverified"
			}
		}
		s.Rules = append(s.Rules, rule)
	}
	for _, flow := range s.Flows {
		if flow.Origin == "team" {
			continue
		}
		for _, out := range flow.Outcomes {
			for _, code := range codeWord.FindAllString(out.Label, -1) {
				id := flow.ID + ":" + code
				if ids[id] {
					continue
				}
				ids[id] = true
				rule := behaviorRule{ID: id, Name: out.Label, When: out.When, Origin: "documentation", Flow: flow.ID, Status: "unverified", Evidence: out.Evidence}
				file, _ := architectureReference(out.Evidence[0])
				sites := scan.errorCodes[path.Dir(file)+":"+code]
				if len(sites) > 0 {
					rule.Status = "literal"
				}
				for _, test := range flow.Tests {
					if test.Match == code || (len(sites) == 1 && sites[0].sentinel == test.Match) {
						rule.Tests = append(rule.Tests, test)
					}
				}
				s.Rules = append(s.Rules, rule)
			}
		}
	}
	sort.SliceStable(s.Flows, func(i, j int) bool {
		if (s.Flows[i].Intent != "") != (s.Flows[j].Intent != "") {
			return s.Flows[i].Intent != ""
		}
		return s.Flows[i].ID < s.Flows[j].ID
	})
	return nil
}

func (c callCheck) evaluate(scan *systemScan, files map[string]string) (string, []string) {
	if files[c.File] == "" {
		return "drift", nil
	}
	if !scan.parsed[c.File] {
		return "unverified", nil
	}
	for _, fn := range scan.flowFacts[path.Dir(c.File)] {
		file, _ := architectureReference(fn.source)
		if file != c.File || fn.receiverType+"."+fn.name != c.Function {
			continue
		}
		var refs []string
		matches := false
		seenAfter := c.After == ""
		for _, step := range fn.methodCalls {
			if step.From != step.To {
				continue
			}
			if step.Label == c.Calls {
				refs = append(refs, step.Evidence...)
				matches = matches || (seenAfter && (c.When == "" || step.When == c.When))
			}
			if step.Label == c.After {
				seenAfter = true
			}
		}
		if len(refs) >= c.MinCalls && matches {
			return "matched", refs
		}
		return "drift", refs
	}
	return "drift", nil
}
