package hub

import (
	"regexp"
	"slices"
	"strings"
)

// These are local projections over a checked pattern, assuming execution
// reaches the first call. They never change the rule's actual check status.
type flowScenario struct {
	ID         string   `json:"id"`
	Rule       string   `json:"rule"`
	Condition  string   `json:"condition"`
	Operation  string   `json:"operation"`
	Calls      int      `json:"calls"`
	Skipped    []string `json:"skipped_locations,omitempty"`
	WouldBreak bool     `json:"would_break_rule,omitempty"`
}

func (p flowScenario) Skips(step architectureFlowStep) bool {
	return len(step.Evidence) > 0 && slices.Contains(p.Skipped, step.Evidence[0])
}

func (e Explanation) Scenario(id string) *flowScenario {
	if len(e.Flows) != 1 {
		return nil
	}
	for _, p := range e.Flows[0].Scenarios {
		if p.ID == id {
			return &p
		}
	}
	return nil
}

// Match the formatted, enclosing Go guards, not an arbitrary fragment in a
// comment. Restrict the zero-result case to a verified result > 0 branch.
var positiveResult = regexp.MustCompile(`^(\w+), (\w+) := \w+\.(\w+)\([^()]*\); (\w+) == nil && (\w+) != nil && (\w+)\.(\w+) > 0$`)
var flagGuard = regexp.MustCompile(`^\w+(\.\w+)*$`)

func projection(f architectureFlow, r behaviorRule) []flowScenario {
	c := r.Check
	if f.Origin != "inferred" || f.Branches || r.Status != "matched" || c == nil || c.MinCalls != 2 || c.After == "" || c.After == c.Calls || c.When == "" {
		return nil
	}
	steps := compactSteps(f, []behaviorRule{r})
	if len(steps) != 3 || steps[0].Label != c.Calls || steps[0].When != "" || steps[1].Label != c.After || steps[2].Label != c.Calls || steps[2].When != c.When {
		return nil
	}
	for _, step := range steps {
		if len(step.Evidence) != 1 {
			return nil
		}
		if file, _ := architectureReference(step.Evidence[0]); file != c.File {
			return nil
		}
	}
	flag := steps[1].When
	inner, ok := strings.CutPrefix(c.When, "("+flag+") && (")
	if !ok || !flagGuard.MatchString(flag) {
		return nil
	}
	m := positiveResult.FindStringSubmatch(strings.TrimSuffix(inner, ")"))
	if len(m) == 0 || m[1] != m[5] || m[1] != m[6] || m[2] != m[4] || m[3] != c.After {
		return nil
	}
	after, last := steps[1].Evidence[0], steps[2].Evidence[0]
	if after == last || steps[0].Evidence[0] == last {
		return nil
	}
	newCase := func(id, condition string, count int, skipped ...string) flowScenario {
		return flowScenario{ID: id, Rule: r.ID, Condition: condition, Operation: c.Calls, Calls: count, Skipped: skipped, WouldBreak: id == "without-repeat"}
	}
	return []flowScenario{
		newCase("changed", flag+" · "+c.After+" ✓ · "+m[7]+" > 0", 2),
		newCase("no-change", flag+" · "+c.After+" ✓ · "+m[7]+" = 0", 1, last),
		newCase("disabled", flag+" = false", 1, after, last),
		newCase("without-repeat", c.After+" ✓ · "+m[7]+" > 0 · − "+last, 1, last),
	}
}
