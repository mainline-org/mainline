package hub

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mainline-org/mainline/internal/domain"
	"github.com/mainline-org/mainline/internal/gitops"
	"github.com/mainline-org/mainline/internal/storage"
)

// ChangeEvent records a commit association. Status is the current synced
// lifecycle, not a reconstruction of the review state at an earlier date.
type ChangeEvent struct {
	ID                string                   `json:"id"`
	Commit            string                   `json:"commit"`
	Status            string                   `json:"status"`
	Title             string                   `json:"title"`
	SealedAt          string                   `json:"sealed_at,omitempty"`
	FlowIDs           []string                 `json:"flow_ids,omitempty"`
	FlowSources       map[string]string        `json:"flow_sources,omitempty"`
	Match             string                   `json:"match,omitempty"`
	InRange           bool                     `json:"in_range"`
	BehavioralChanges []string                 `json:"behavioral_changes,omitempty"`
	APIChanges        []domain.APIChange       `json:"api_changes,omitempty"`
	DataModelChanges  []domain.DataModelChange `json:"data_model_changes,omitempty"`
	MigrationNotes    []string                 `json:"migration_notes,omitempty"`
}

type behaviorDelta struct {
	ID     string                 `json:"id"`
	Kind   string                 `json:"kind"`
	Name   string                 `json:"name"`
	Status string                 `json:"status"`
	Before []architectureFlowStep `json:"before,omitempty"`
	After  []architectureFlowStep `json:"after,omitempty"`
}

func (d behaviorDelta) Anchor() string {
	return architectureAnchor("delta", d.Kind+":"+d.ID)
}

func (d behaviorDelta) Mark() string {
	switch d.Status {
	case "added":
		return "+"
	case "removed":
		return "−"
	default:
		return "±"
	}
}

func (f architectureFlow) signature() string {
	var method, route string
	for _, part := range strings.Fields(f.Route) {
		if strings.HasPrefix(part, "method=") {
			method = strings.TrimPrefix(part, "method=")
		}
		if strings.HasPrefix(part, "path=") {
			route = strings.TrimPrefix(part, "path=")
		}
	}
	if method != "" && route != "" {
		return method + " " + route
	}
	return f.Route
}

// Match the whole registered command path. A word after the command can be
// another subcommand. Only accept declared placeholders or options there.
func (f architectureFlow) cliSignature(signature string) bool {
	if f.Executable == "" {
		return false
	}
	path := strings.Fields(f.Executable + " " + f.Name)
	fields := strings.Fields(signature)
	if len(fields) < len(path) || !slices.Equal(path, fields[:len(path)]) {
		return false
	}
	return len(fields) == len(path) || strings.ContainsAny(fields[len(path)][:1], "-<[")
}

func (f architectureFlow) linkSource(in HubIntent) string {
	if f.Intent == in.ID && f.Intent != "" {
		return "team"
	}
	for _, api := range in.APIChanges {
		if api.Surface == "cli" && f.cliSignature(api.Signature) {
			return "command"
		}
		if f.Route != "" && strings.EqualFold(strings.TrimSpace(api.Signature), f.signature()) {
			return "api"
		}
		if api.Surface == "function" {
			if strings.Contains(api.Signature, "."+f.Name+"(") {
				return "function"
			}
			for _, step := range f.Steps {
				if step.From == "CLI" && strings.Contains(step.Label, ".") && strings.Contains("."+api.Signature, "."+step.Label+"(") {
					return "function"
				}
			}
		}
	}
	for _, out := range f.Outcomes {
		for _, code := range codeWord.FindAllString(out.Label, -1) {
			for _, change := range in.BehavioralChanges {
				if slices.Contains(codeWord.FindAllString(change, -1), code) {
					return "error_code"
				}
			}
		}
	}
	return ""
}

// Reachability is determined once per revision, never by timestamps or by
// matching touched files. A later CI-only commit must not hide a prior change.
func evolution(repo *gitops.Git, snapshot architectureSnapshot, base string, intents []HubIntent) ([]ChangeEvent, error) {
	if len(intents) == 0 {
		return nil, nil
	}
	byCommit := make(map[string][]HubIntent)
	for _, in := range intents {
		if in.Status != "merged" && in.Status != "proposed" && in.Status != "sealed_local" {
			continue
		}
		if len(in.FilesTouched) > 0 && len(snapshot.visiblePaths(in.FilesTouched)) == 0 {
			continue
		}
		for _, commit := range []string{in.MergedMainCommit, in.CodeCommit} {
			if commit != "" {
				byCommit[commit] = append(byCommit[commit], in)
			}
		}
	}
	revisions, err := repo.Run("rev-list", "--topo-order", snapshot.Commit)
	if err != nil {
		return nil, err
	}
	inRange := map[string]bool{}
	if base != "" {
		commits, err := repo.Run("rev-list", base+".."+snapshot.Commit)
		if err != nil {
			return nil, err
		}
		for _, sha := range strings.Fields(commits) {
			if len(byCommit[sha]) > 0 {
				inRange[sha] = true
			}
		}
	}
	// A code commit and its later merge can refer to the same change. If
	// either is already reachable from the base, don't count it twice.
	var relevant []string
	alreadyPresent := map[string]bool{}
	for _, sha := range strings.Fields(revisions) {
		if len(byCommit[sha]) == 0 {
			continue
		}
		relevant = append(relevant, sha)
		if base != "" && !inRange[sha] {
			for _, in := range byCommit[sha] {
				alreadyPresent[in.ID] = true
			}
		}
	}
	var result []ChangeEvent
	seen := map[string]bool{}
	linkedRules := make(map[[2]string]bool)
	for _, rule := range snapshot.Rules {
		if rule.Intent != "" && rule.Flow != "" {
			linkedRules[[2]string{rule.Intent, rule.Flow}] = true
		}
	}
	for _, sha := range relevant {
		for _, in := range byCommit[sha] {
			if seen[in.ID] {
				continue
			}
			seen[in.ID] = true
			event := ChangeEvent{
				ID: in.ID, Commit: sha, Title: in.Title, Status: in.Status, SealedAt: in.SealedAt,
				InRange:           inRange[sha] && !alreadyPresent[in.ID],
				BehavioralChanges: in.BehavioralChanges, APIChanges: in.APIChanges,
				DataModelChanges: in.DataModelChanges, MigrationNotes: in.MigrationNotes,
			}
			for _, flow := range snapshot.Flows {
				source := flow.linkSource(in)
				if linkedRules[[2]string{in.ID, flow.ID}] {
					source = "team"
				}
				if source != "" {
					if event.FlowSources == nil {
						event.FlowSources = make(map[string]string)
					}
					event.FlowSources[flow.ID] = source
					event.FlowIDs = append(event.FlowIDs, flow.ID)
				}
			}
			result = append(result, event)
		}
	}
	return result, nil
}

func (v *architectureView) Changes() []ChangeEvent {
	var changes []ChangeEvent
	for _, event := range v.History {
		if event.InRange {
			changes = append(changes, event)
		}
	}
	return changes
}

func (v *architectureView) ForFlow(id string) []ChangeEvent {
	var related []ChangeEvent
	for _, event := range v.History {
		for _, flowID := range event.FlowIDs {
			if flowID == id {
				related = append(related, event)
				break
			}
		}
	}
	return related
}

func compareBehavior(a, b architectureSnapshot) []behaviorDelta {
	type entry struct {
		id, kind, name string
		details        []architectureFlowStep
	}
	index := func(s architectureSnapshot) map[string]entry {
		items := map[string]entry{}
		for _, flow := range s.Flows {
			e := entry{id: flow.ID, kind: "flow", name: flow.Name}
			if flow.Route != "" {
				e.details = append(e.details, architectureFlowStep{Label: flow.Route})
			}
			if flow.Summary != "" {
				e.details = append(e.details, architectureFlowStep{Label: flow.Summary})
			}
			e.details = append(e.details, flow.Steps...)
			e.details = append(e.details, flow.Outcomes...)
			items["flow:"+flow.ID] = e
		}
		for _, r := range s.Rules {
			if r.Origin == "team" {
				item := entry{id: r.ID, kind: "rule", name: r.Name, details: []architectureFlowStep{{Label: r.Name + " · " + r.Status, When: r.When, Evidence: r.Evidence}}}
				if check := r.Check; check != nil {
					label := fmt.Sprintf("%s · %s → %s ≥ %d", check.File, check.Function, check.Calls, check.MinCalls)
					if check.After != "" {
						label += " · after " + check.After
					}
					item.details = append(item.details, architectureFlowStep{Label: label})
				}
				items["rule:"+r.ID] = item
			}
		}
		for _, state := range s.States {
			e := entry{id: state.Name, kind: "state", name: state.Name}
			for _, tr := range state.Transitions {
				e.details = append(e.details, architectureFlowStep{Label: tr.From + " → " + tr.To, When: tr.When, Evidence: tr.Evidence})
			}
			items["state:"+state.Name] = e
		}
		return items
	}
	before, after := index(a), index(b)
	var result []behaviorDelta
	for key, old := range before {
		if _, ok := after[key]; !ok {
			result = append(result, behaviorDelta{ID: old.id, Kind: old.kind, Name: old.name, Status: "removed", Before: old.details})
		}
	}
	for key, next := range after {
		old, ok := before[key]
		if !ok {
			result = append(result, behaviorDelta{ID: next.id, Kind: next.kind, Name: next.name, Status: "added", After: next.details})
			continue
		}
		left, right := changedSteps(old.details, next.details)
		if len(left)+len(right) > 0 {
			result = append(result, behaviorDelta{ID: next.id, Kind: next.kind, Name: next.name, Status: "updated", Before: left, After: right})
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Kind+":"+result[i].ID < result[j].Kind+":"+result[j].ID })
	return result
}

// ReadReport is shared by all architecture CLI views. An uninitialized
// repository still provides source evidence without requiring an init.
func ReadReport(repo *gitops.Git, ref, base string) (*architectureView, error) {
	view, err := storage.New(repo.RepoRoot, repo).ReadMainlineView()
	if err != nil {
		return nil, err
	}
	intents := make([]HubIntent, 0, len(view.Intents))
	for i := range view.Intents {
		intents = append(intents, hubIntentFromView(&view.Intents[i]))
	}
	return buildReport(repo, ref, base, view, intents, false)
}

func buildReport(repo *gitops.Git, ref, base string, view *domain.MainlineView, intents []HubIntent, export bool) (*architectureView, error) {
	snapshot, err := loadArchitecture(repo, ref)
	if err != nil {
		return nil, err
	}
	report := &architectureView{Ref: ref, Snapshot: snapshot, byID: indexByID(intents)}
	sources := []architectureSnapshot{snapshot}
	explicit := base != ""
	if !explicit && export {
		if view.MainHead != "" && view.MainHead != snapshot.Commit {
			if common, e := repo.MergeBase(snapshot.Commit, view.MainHead); e == nil && common != snapshot.Commit {
				base = common
			}
		}
		if base == "" {
			for _, in := range intents {
				if (in.CodeCommit == snapshot.Commit || in.MergedMainCommit == snapshot.Commit) && in.BaseCommit != "" && in.BaseCommit != snapshot.Commit {
					base = in.BaseCommit
					break
				}
			}
		}
		if base == "" {
			base = snapshot.Commit + "^1"
		}
	}
	var baseSHA string
	if base != "" {
		before, err := loadArchitecture(repo, base)
		if err != nil && explicit {
			return nil, fmt.Errorf("architecture comparison: %w", err)
		}
		if err == nil {
			report.Diff = CompareArchitecture(before, snapshot)
			report.Comparison = report.Diff["design"]
			report.SystemChanges = report.Diff["system"].Relationships
			report.BehaviorChanges = compareBehavior(before, snapshot)
			sources = append(sources, before)
			baseSHA = before.Commit
			report.Range = compareRange(repo, baseSHA, snapshot.Commit)
		}
	}
	report.History, err = evolution(repo, snapshot, baseSHA, intents)
	if err != nil {
		return nil, err
	}
	for _, guard := range view.Constraints {
		if len(guard.Files) > 0 && len(snapshot.visiblePaths(guard.Files)) == 0 {
			continue
		}
		guard.Files = snapshot.visiblePaths(guard.Files)
		report.Guards = append(report.Guards, guard)
	}
	if export {
		populateArchitectureSources(repo, report, sources...)
	}
	return report, nil
}

// Only give the whole range a PR number if it exactly spans the merge.
func compareRange(repo *gitops.Git, base, tip string) *changeRange {
	count, err := repo.Run("rev-list", "--count", "--no-merges", base+".."+tip)
	if err != nil {
		return nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(count))
	if err != nil {
		return nil
	}
	r := &changeRange{Base: base[:min(len(base), 12)], Commits: n}
	if tag, err := repo.Run("describe", "--tags", "--exact-match", base); err == nil {
		r.Base = strings.TrimSpace(tag)
	}
	if meta, err := repo.Run("show", "-s", "--format=%P%n%s", tip); err == nil {
		line, title, _ := strings.Cut(meta, "\n")
		if parents := strings.Fields(line); len(parents) == 2 && parents[0] == base {
			r.PR = gitops.MergePullNumber(title)
		}
	}
	return r
}

// Keep repeated calls and order significant while ignoring moved line
// numbers. Bound the longest-common-subsequence table for generated APIs.
func changedSteps(a, b []architectureFlowStep) ([]architectureFlowStep, []architectureFlowStep) {
	same := func(x, y architectureFlowStep) bool {
		return x.Label == y.Label && x.When == y.When && x.Argument == y.Argument && x.From == y.From && x.To == y.To
	}
	for len(a) > 0 && len(b) > 0 && same(a[0], b[0]) {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && same(a[len(a)-1], b[len(b)-1]) {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	if len(a) == 0 || len(b) == 0 || len(a) > 256 || len(b) > 256 {
		return a, b
	}
	row := len(b) + 1
	common := make([]int, (len(a)+1)*row)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			k := i*row + j
			if same(a[i], b[j]) {
				common[k] = 1 + common[k+row+1]
			} else {
				common[k] = max(common[k+row], common[k+1])
			}
		}
	}
	var removed, added []architectureFlowStep
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		k := i*row + j
		switch {
		case same(a[i], b[j]):
			i++
			j++
		case common[k+row] >= common[k+1]:
			removed = append(removed, a[i])
			i++
		default:
			added = append(added, b[j])
			j++
		}
	}
	return append(removed, a[i:]...), append(added, b[j:]...)
}
