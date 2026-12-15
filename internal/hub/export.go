package hub

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mainline-org/mainline/internal/domain"
	"github.com/mainline-org/mainline/internal/gitops"
	"github.com/mainline-org/mainline/internal/storage"
)

// ExportOptions are the inputs to a single `mainline hub export` run.
// OutputDir is required; CoverageRows is optional engine-supplied
// per-commit coverage data (see CoverageInputCommit). When nil, Hub
// renders the partial-data wording on coverage cards / page rather
// than fake zero counts.
type ExportOptions struct {
	ArchitectureRef  string
	ArchitectureBase string
	OutputDir        string
	CoverageRows     []CoverageInputCommit
	Source           HubSource
	SiblingDrafts    []HubWorktreeDraft
	// ExternalContributions are explicit imported/inferred records
	// such as merged fork PRs whose contributor did not publish an
	// upstream-visible Mainline actor log. Hub displays them with
	// provenance and trust flags but keeps them out of intent-derived
	// actor/review/coverage indexes.
	ExternalContributions []HubExternalContribution
	// CoverageWindow is the engine's window size (commits scanned).
	// Echoed into HubCoverageDetail.WindowSize so the page can show
	// "last N commits on main" honestly.
	CoverageWindow int
	RecordReview   domain.RecordReview
}

// ExportResult summarises what landed on disk. Returned to the CLI
// for human / JSON output.
type ExportResult struct {
	OutputDir         string `json:"output_dir"`
	IntentCount       int    `json:"intent_count"`
	OpenCount         int    `json:"open_count"`
	SiblingDraftCount int    `json:"sibling_worktree_draft_count"`
	FileCount         int    `json:"file_count"`
	ActorCount        int    `json:"actor_count"`
	RiskCount         int    `json:"risk_count"`
	IndexPath         string `json:"index_path"`
}

// Export builds the HubModel from the local synced view and writes
// the static site under opts.OutputDir.
//
// The Service argument is *storage.Store — not engine.Service —
// because Hub v1 only needs read-only view access. This keeps the
// hub package import-free of engine and lets the engine import hub
// later (e.g. for a future `mainline status --hub-link`) without a
// cycle.
func Export(store *storage.Store, opts ExportOptions) (*ExportResult, error) {
	if opts.OutputDir == "" {
		return nil, fmt.Errorf("hub: output dir required")
	}
	view, err := store.ReadMainlineView()
	if err != nil {
		return nil, fmt.Errorf("hub: read view: %w", err)
	}
	model := buildHubModel(view)
	model.OpenIntents = buildOpenIntents(store, view)
	model.Source = hubSourceWithDefaults(store, opts.Source)
	model.Source.IncludesCurrentWorktreeDrafts = true
	model.Source.IncludesSiblingWorktreeDraftList = model.Source.IncludesSiblingWorktreeDraftList || len(opts.SiblingDrafts) > 0
	model.SiblingDrafts = append([]HubWorktreeDraft(nil), opts.SiblingDrafts...)
	if err := attachExternalContributions(model, opts.ExternalContributions); err != nil {
		return nil, err
	}
	enrichIntentsWithTurns(store, model)
	model.Dashboard = buildDashboard(model)
	if opts.ArchitectureRef != "" {
		repo := gitops.NewFromRoot(model.Source.RepoPath)
		model.Architecture, err = buildReport(repo, opts.ArchitectureRef, opts.ArchitectureBase, view, model.Intents, true)
		if err != nil {
			return nil, fmt.Errorf("hub architecture: %w", err)
		}
		model.Architecture.Repository = filepath.Base(repo.RepoRoot)
		if common, err := repo.CommonDir(); err == nil && filepath.Base(common) == ".git" {
			model.Architecture.Repository = filepath.Base(filepath.Dir(common))
		}
	}
	model.CoverageDetail.RecordReview = opts.RecordReview
	if len(opts.CoverageRows) > 0 {
		model.TeamHealth.Coverage = BuildCoverageSummary(opts.CoverageRows)
		model.CoverageDetail = HubCoverageDetail{
			WindowSize:   opts.CoverageWindow,
			RecordReview: opts.RecordReview,
			Commits:      coverageCommitsFromInput(opts.CoverageRows),
		}
		// Re-run health-level since coverage availability flipped.
		model.TeamHealth.populateHealthLevel()
	}

	if err := os.MkdirAll(opts.OutputDir, 0o755); err != nil {
		return nil, fmt.Errorf("hub: mkdir output: %w", err)
	}
	if err := writeSite(opts.OutputDir, model); err != nil {
		return nil, err
	}

	return &ExportResult{
		OutputDir:         opts.OutputDir,
		IntentCount:       len(model.Intents),
		OpenCount:         len(model.OpenIntents),
		SiblingDraftCount: len(model.SiblingDrafts),
		FileCount:         len(model.FileIndex),
		ActorCount:        len(model.ActorIndex),
		RiskCount:         len(model.RiskIntents),
		IndexPath:         filepath.Join(opts.OutputDir, "index.html"),
	}, nil
}

func hubSourceWithDefaults(store *storage.Store, source HubSource) HubSource {
	if store == nil {
		return source
	}
	if source.CurrentWorktreeDraftsDir == "" && source.RepoPath != "" {
		source.CurrentWorktreeDraftsDir = filepath.Join(source.RepoPath, ".ml-cache", "drafts")
	}
	return source
}

func attachExternalContributions(m *HubModel, contributions []HubExternalContribution) error {
	if m == nil || len(contributions) == 0 {
		return nil
	}
	byCommit := map[string][]string{}
	for _, in := range m.Intents {
		if in.MergedMainCommit == "" {
			continue
		}
		byCommit[in.MergedMainCommit] = append(byCommit[in.MergedMainCommit], in.ID)
	}
	out := make([]HubExternalContribution, 0, len(contributions))
	explicitIDs := make(map[int]bool, len(contributions))
	for _, in := range contributions {
		if strings.TrimSpace(in.ID) != "" {
			explicitIDs[len(out)] = true
		}
		c := normalizeExternalContribution(in)
		if c.MergedCommit != "" {
			c.AssociatedIntentIDs = mergeStringList(c.AssociatedIntentIDs, byCommit[c.MergedCommit])
		}
		out = append(out, c)
	}
	if err := ensureExternalContributionIDs(out, explicitIDs); err != nil {
		return err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].MergedAt != out[j].MergedAt {
			return out[i].MergedAt > out[j].MergedAt
		}
		if out[i].ImportedAt != out[j].ImportedAt {
			return out[i].ImportedAt > out[j].ImportedAt
		}
		return out[i].ID < out[j].ID
	})
	m.ExternalContributions = out
	return nil
}

// externalContributionIdentity contains the stable upstream metadata used to
// distinguish records. Display text alone is deliberately insufficient: two
// different contributions may have the same title.
type externalContributionIdentity struct {
	Source       string `json:"source"`
	Repository   string `json:"repository,omitempty"`
	PRNumber     int    `json:"pr_number,omitempty"`
	PRURL        string `json:"pr_url,omitempty"`
	HeadRef      string `json:"head_ref,omitempty"`
	BaseRef      string `json:"base_ref,omitempty"`
	AuthorLogin  string `json:"author_login"`
	MergedCommit string `json:"merged_commit,omitempty"`
	MergedAt     string `json:"merged_at,omitempty"`
	Title        string `json:"title"`
	Description  string `json:"description,omitempty"`
}

func externalContributionIdentityHash(value string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(value)))
	return fmt.Sprintf("%x", sum[:])
}

func externalContributionFingerprint(c HubExternalContribution) string {
	identity := externalContributionIdentity{
		Source: c.Source, Repository: c.Repository, PRNumber: c.PRNumber,
		PRURL: c.PRURL, HeadRef: c.HeadRef, BaseRef: c.BaseRef,
		AuthorLogin: c.AuthorLogin, MergedCommit: c.MergedCommit,
		MergedAt: c.MergedAt, Title: c.Title, Description: c.Description,
	}
	data, _ := json.Marshal(identity)
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum[:])
}

// ensureExternalContributionIDs validates that explicit and generated IDs are
// unique. Generated IDs are identity-based from the start, so adding another
// record later cannot rename an existing record.
func ensureExternalContributionIDs(contributions []HubExternalContribution, explicitIDs map[int]bool) error {
	byID := map[string]struct {
		fingerprint string
		explicit    bool
	}{}
	for i := range contributions {
		c := &contributions[i]
		fingerprint := externalContributionFingerprint(*c)
		if c.ID == "" {
			c.ID = externalContributionID(*c)
		}
		if previous, ok := byID[c.ID]; ok {
			if previous.fingerprint == fingerprint {
				return fmt.Errorf("hub: duplicate external contribution id %q for identical records", c.ID)
			}
			if previous.explicit || explicitIDs[i] {
				return fmt.Errorf("hub: duplicate external contribution id %q", c.ID)
			}
			return fmt.Errorf("hub: external contribution ID collision after normalization: %q", c.ID)
		}
		byID[c.ID] = struct {
			fingerprint string
			explicit    bool
		}{fingerprint: fingerprint, explicit: explicitIDs[i]}
	}
	return nil
}

func externalStableIDWithFingerprint(c HubExternalContribution, fingerprint string) string {
	return "external-" + sanitizeExternalContributionID(c.Title) + "--" + fingerprint[:12]
}

func normalizeExternalContribution(in HubExternalContribution) HubExternalContribution {
	out := in
	out.ID = strings.TrimSpace(out.ID)
	out.Title = strings.TrimSpace(out.Title)
	out.Source = strings.TrimSpace(out.Source)
	out.Repository = strings.TrimSpace(out.Repository)
	out.PRURL = strings.TrimSpace(out.PRURL)
	out.HeadRef = strings.TrimSpace(out.HeadRef)
	out.BaseRef = strings.TrimSpace(out.BaseRef)
	out.AuthorLogin = strings.TrimSpace(out.AuthorLogin)
	out.AuthorName = strings.TrimSpace(out.AuthorName)
	out.MergedCommit = strings.TrimSpace(out.MergedCommit)
	out.MergedAt = strings.TrimSpace(out.MergedAt)
	out.Provenance = strings.TrimSpace(out.Provenance)
	out.BodyIntentNote = strings.TrimSpace(out.BodyIntentNote)
	out.ImportedBy = strings.TrimSpace(out.ImportedBy)
	out.ImportedAt = strings.TrimSpace(out.ImportedAt)

	if out.Source == "" {
		out.Source = "github"
	}
	if out.Provenance == "" {
		out.Provenance = "github_pr_imported"
	}
	if out.ID == "" {
		out.ID = externalContributionID(out)
	}
	out.AuthorSealed = false
	out.NotAuthorSealed = true
	out.Verified = false
	out.AssociatedIntentIDs = mergeStringList(nil, out.AssociatedIntentIDs)
	return out
}

func externalContributionID(c HubExternalContribution) string {
	if c.Source == "github" && c.Repository != "" && c.PRNumber > 0 {
		return "github-pr-" + sanitizeExternalContributionID(c.Repository) + "-" + fmt.Sprintf("%d", c.PRNumber)
	}
	if c.PRURL != "" {
		return "external-pr--" + externalContributionIdentityHash(c.PRURL)[:12]
	}
	if c.MergedCommit != "" {
		return "external-commit--" + sanitizeExternalContributionID(c.MergedCommit)
	}
	return externalStableIDWithFingerprint(c, externalContributionFingerprint(c))
}

func sanitizeExternalContributionID(in string) string {
	in = strings.ToLower(strings.TrimSpace(in))
	if in == "" {
		return "contribution"
	}
	var b strings.Builder
	lastDash := false
	for _, r := range in {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "contribution"
	}
	return out
}

func mergeStringList(existing, additions []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(existing)+len(additions))
	for _, list := range [][]string{existing, additions} {
		for _, v := range list {
			v = strings.TrimSpace(v)
			if v == "" || seen[v] {
				continue
			}
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// buildHubModel is the pure model-derivation step: given a view,
// produce a HubModel. No I/O — kept testable in isolation.
func buildHubModel(view *domain.MainlineView) *HubModel {
	m := &HubModel{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		MainBranch:  view.MainBranch,
		MainHead:    view.MainHead,
	}
	for i := range view.Intents {
		m.Intents = append(m.Intents, hubIntentFromView(&view.Intents[i]))
	}
	annotateOpenRisks(m, view)
	// Inherited-constraint propagation: for each intent, surface
	// human-promoted constraints whose files overlap. Done after the
	// flatten loop so we can reuse the MainlineView's authoritative
	// IntentSummary for acknowledgement matching. O(N²) worst case
	// but each call is bounded by the number of intents that touch
	// overlapping files; small in practice.
	annotateInheritedConstraints(m, view)
	m.InheritedHotspots = buildInheritedHotspots(view)
	sort.SliceStable(m.Intents, func(i, j int) bool {
		return intentSortKey(m.Intents[i]) > intentSortKey(m.Intents[j])
	})
	m.FileIndex = buildFileIndex(m.Intents)
	m.ActorIndex = buildActorIndex(m.Intents)
	m.RiskIntents = buildRiskList(m.Intents)
	m.Relations = buildRelations(m.Intents)
	m.Dashboard = buildDashboard(m)
	// TeamHealth must run AFTER Dashboard / Intents / OpenIntents
	// have been populated — every field reads from them. Pure;
	// shares the same now() reference so age buckets line up
	// between the dashboard and the team-health summary.
	m.TeamHealth = buildTeamHealth(m, time.Now())
	return m
}

func buildOpenIntents(store *storage.Store, view *domain.MainlineView) []HubOpenIntent {
	ids, err := store.ListDrafts()
	if err != nil || len(ids) == 0 {
		return nil
	}
	viewStatus := make(map[string]domain.IntentStatus)
	if view != nil {
		for _, iv := range view.Intents {
			viewStatus[iv.IntentID] = iv.Status
		}
	}

	out := make([]HubOpenIntent, 0)
	for _, id := range ids {
		d, err := store.ReadDraft(id)
		if err != nil || d == nil {
			continue
		}
		if !hubOpenStatus(d.Status) {
			continue
		}
		if vs, ok := viewStatus[id]; ok && hubTerminalStatus(vs) {
			continue
		}
		turns, _ := store.ReadTurns(id)
		updatedAt := d.LastModifiedAt
		if updatedAt == "" {
			updatedAt = d.CreatedAt
		}
		out = append(out, HubOpenIntent{
			ID:             d.IntentID,
			Goal:           d.Goal,
			Status:         string(d.Status),
			Thread:         d.Thread,
			GitBranch:      d.GitBranch,
			CreatedAt:      d.CreatedAt,
			LastModifiedAt: updatedAt,
			TurnCount:      len(turns),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ki := openSortKey(out[i])
		kj := openSortKey(out[j])
		if ki != kj {
			return ki > kj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func annotateOpenRisks(m *HubModel, view *domain.MainlineView) {
	if view == nil {
		return
	}
	bySource := map[string][]domain.Risk{}
	for _, r := range domain.MaterializeRisks(view, "") {
		if r.Status != "open" {
			continue
		}
		bySource[r.SourceIntent] = append(bySource[r.SourceIntent], r)
	}
	for i := range m.Intents {
		if risks := bySource[m.Intents[i].ID]; len(risks) > 0 {
			m.Intents[i].OpenRisks = append([]domain.Risk(nil), risks...)
		}
	}
}

func isEffectiveRiskBearing(in HubIntent) bool {
	return len(in.OpenRisks) > 0 || len(in.InheritedConstraints) > 0
}

// enrichIntentsWithTurns loads turn descriptions from the local store
// and attaches them to the matching HubIntent entries. Only intents
// whose turns were recorded locally will get a non-nil Turns slice;
// remote-only intents stay untouched.
func enrichIntentsWithTurns(store *storage.Store, m *HubModel) {
	for i := range m.Intents {
		turns, _ := store.ReadTurns(m.Intents[i].ID)
		if len(turns) == 0 {
			continue
		}
		ht := make([]HubTurn, 0, len(turns))
		for _, t := range turns {
			ht = append(ht, HubTurn{
				Index:       t.Index,
				Description: t.Description,
				CreatedAt:   t.CreatedAt,
			})
		}
		m.Intents[i].Turns = ht
	}
}

func hubOpenStatus(s domain.IntentStatus) bool {
	return s == domain.StatusDrafting || s == domain.StatusSealedLocal || s == domain.StatusProposed
}

func hubTerminalStatus(s domain.IntentStatus) bool {
	return s == domain.StatusMerged ||
		s == domain.StatusAbandoned ||
		s == domain.StatusSuperseded ||
		s == domain.StatusReverted
}

func openSortKey(i HubOpenIntent) string {
	if i.LastModifiedAt != "" {
		return i.LastModifiedAt
	}
	if i.CreatedAt != "" {
		return i.CreatedAt
	}
	return i.ID
}

// intentSortKey returns the timestamp string we sort intents by
// (newest first across the whole UI). SealedAt is the right anchor:
// it is set the moment the agent finishes the work, regardless of
// whether the PR has merged yet. Falling back to the ID for
// deterministic ordering when timestamps are missing.
func intentSortKey(i HubIntent) string {
	if i.SealedAt != "" {
		return i.SealedAt
	}
	return i.ID
}

func buildFileIndex(intents []HubIntent) []HubFileEntry {
	byPath := map[string][]string{}
	for _, in := range intents {
		for _, p := range in.FilesTouched {
			byPath[p] = append(byPath[p], in.ID)
		}
	}
	out := make([]HubFileEntry, 0, len(byPath))
	for path, ids := range byPath {
		out = append(out, HubFileEntry{Path: path, IntentIDs: ids})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func buildActorIndex(intents []HubIntent) []HubActorEntry {
	byActor := map[string]*HubActorEntry{}
	for _, in := range intents {
		key := in.ActorID
		if key == "" {
			continue
		}
		e, ok := byActor[key]
		if !ok {
			e = &HubActorEntry{ActorID: in.ActorID, ActorName: in.ActorName}
			byActor[key] = e
		}
		if e.ActorName == "" && in.ActorName != "" {
			e.ActorName = in.ActorName
		}
		e.IntentIDs = append(e.IntentIDs, in.ID)
	}
	out := make([]HubActorEntry, 0, len(byActor))
	for _, e := range byActor {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ActorID < out[j].ActorID })
	return out
}

// buildRiskList returns the subset of intent IDs with effective open
// soft risks. Order matches the input order, which is already
// newest-first. Hard constraints have their own lifecycle work; the
// risk page must not grow just because an old intent had an
// anti_pattern.
func buildRiskList(intents []HubIntent) []string {
	out := make([]string, 0)
	for _, in := range intents {
		if len(in.OpenRisks) > 0 {
			out = append(out, in.ID)
		}
	}
	return out
}

func buildDashboard(m *HubModel) HubDashboard {
	d := HubDashboard{
		TotalIntents: len(m.Intents),
		OpenIntents:  len(m.OpenIntents),
		RiskIntents:  len(m.RiskIntents),
		FileCount:    len(m.FileIndex),
		ActorCount:   len(m.ActorIndex),
	}
	counts := map[string]int{}
	for _, in := range m.Intents {
		counts[in.Status]++
		switch in.Status {
		case string(domain.StatusProposed):
			d.ProposedIntents++
		case string(domain.StatusMerged):
			d.MergedIntents++
		}
	}
	for _, status := range []string{
		string(domain.StatusProposed),
		string(domain.StatusMerged),
		string(domain.StatusSuperseded),
		string(domain.StatusAbandoned),
		string(domain.StatusReverted),
	} {
		if n := counts[status]; n > 0 {
			d.StatusCounts = append(d.StatusCounts, HubStatusCount{Status: status, Count: n})
		}
	}

	d.Focus = buildFocusList(m, time.Now())

	files := append([]HubFileEntry(nil), m.FileIndex...)
	sort.SliceStable(files, func(i, j int) bool {
		if len(files[i].IntentIDs) != len(files[j].IntentIDs) {
			return len(files[i].IntentIDs) > len(files[j].IntentIDs)
		}
		return files[i].Path < files[j].Path
	})
	files = filterHotFileNoise(files)
	// Pre-index risk + recent counts per intent so we can populate
	// the decision-hotspots metadata in one pass without an
	// O(intents * files) walk inside the cap loop.
	cutoff := time.Now().AddDate(0, 0, -digestWindowDays)
	intentRisky := map[string]bool{}
	intentRecent := map[string]bool{}
	for _, in := range m.Intents {
		if len(in.OpenRisks) > 0 {
			intentRisky[in.ID] = true
		}
		if t, err := time.Parse(time.RFC3339, in.SealedAt); err == nil && !t.Before(cutoff) {
			intentRecent[in.ID] = true
		}
	}
	for _, f := range files {
		if len(d.HotFiles) >= 8 {
			break
		}
		risk, recent := 0, 0
		for _, id := range f.IntentIDs {
			if intentRisky[id] {
				risk++
			}
			if intentRecent[id] {
				recent++
			}
		}
		d.HotFiles = append(d.HotFiles, HubHotFile{
			Path:            f.Path,
			IntentCount:     len(f.IntentIDs),
			RiskIntentCount: risk,
			RecentCount:     recent,
		})
	}
	return d
}

// hotFileExcludePatterns lists file basenames and glob patterns that are
// almost always noise in the hot-files ranking — manifests, lock files,
// and generated artifacts that accumulate intent touches mechanically
// rather than through meaningful design decisions.
var hotFileExcludePatterns = []string{
	"package.json",
	"package-lock.json",
	"yarn.lock",
	"pnpm-lock.yaml",
	"go.sum",
	"go.mod",
	"Cargo.lock",
	"Gemfile.lock",
	"composer.lock",
	"poetry.lock",
	"Pipfile.lock",
	"requirements.txt",
	"flake.lock",
	"pubspec.lock",
	"packages.lock.json",
	".gitignore",
	"CHANGELOG.md",
	"CHANGES.md",
}

// filterHotFileNoise removes files whose basename matches a known
// noise pattern. These files get touched by many intents mechanically
// (dependency bumps, lockfile regeneration) and crowd out files where
// intent density signals real design contention.
func filterHotFileNoise(files []HubFileEntry) []HubFileEntry {
	out := files[:0]
	for _, f := range files {
		if isHotFileNoise(f.Path) {
			continue
		}
		out = append(out, f)
	}
	return out
}

// isHotFileNoise returns true if a path's basename matches the
// built-in noise exclusion list.
func isHotFileNoise(path string) bool {
	base := filepath.Base(path)
	for _, p := range hotFileExcludePatterns {
		if base == p {
			return true
		}
	}
	return false
}

// buildRelations emits the per-intent edges that the graph view
// renders. Three kinds, in priority order:
//
//  1. supersedes / superseded_by — explicit, recorded by the engine
//     in StatusEvidence. Rendered first because it's the only edge
//     the agent actively wrote.
//  2. conflicts_with — sourced from each intent's LastCheck.
//     AgainstIntents (the phase-2 check judgments). Bidirectional.
//     Skipped if HasConflict is false (a clean check still produces a
//     CheckSummary but should not pollute the graph).
//  3. shares_file — implicit overlap. Emitted when two intents
//     touched ≥1 of the same file. Note carries the count of shared
//     files so the renderer can rank. We cap to the top sharesFileCap
//     overlaps per intent so a fingerprint-heavy repo does not blow
//     up the page; the cap is generous enough for v1 readers and
//     v2 hosted will replace this with a queryable index anyway.
func buildRelations(intents []HubIntent) []HubRelationRow {
	out := make([]HubRelationRow, 0)
	seen := map[string]bool{}
	emit := func(from, kind, to, note string) {
		if from == "" || to == "" || from == to {
			return
		}
		key := from + "|" + kind + "|" + to
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, HubRelationRow{From: from, Kind: kind, To: to, Note: note})
	}

	for _, in := range intents {
		if to := in.SupersededByIntent; to != "" {
			emit(in.ID, "superseded_by", to, "")
			emit(to, "supersedes", in.ID, "")
		}
		if c := in.LastCheck; c != nil && c.HasConflict {
			for _, against := range c.AgainstIntents {
				note := ""
				if c.HighestSeverity != "" {
					note = c.HighestSeverity
				}
				emit(in.ID, "conflicts_with", against, note)
				emit(against, "conflicts_with", in.ID, note)
			}
		}
	}

	for _, row := range buildSharedFileRows(intents) {
		emit(row.From, row.Kind, row.To, row.Note)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return relationKindRank(out[i].Kind) < relationKindRank(out[j].Kind)
		}
		if out[i].From != out[j].From {
			return out[i].From < out[j].From
		}
		return out[i].To < out[j].To
	})
	return out
}

// sharesFileCap bounds the number of shares_file rows emitted from
// any single intent. Picked low enough to keep the graph readable on
// repos where many intents touch a hot file (e.g. internal/cli/root.go);
// raise once the page has client-side sort/filter.
const sharesFileCap = 3

// sharesFileMinOverlap is the minimum number of shared files required
// to emit a shares_file edge. One shared file is too weak a signal —
// every PR touches root.go or AGENTS.md eventually. Two or more is a
// real co-occurrence pattern worth surfacing.
const sharesFileMinOverlap = 2

func relationKindRank(k string) int {
	switch k {
	case "supersedes", "superseded_by":
		return 0
	case "conflicts_with":
		return 1
	case "shares_file":
		return 2
	}
	return 3
}

// sharedPair is the (a,b,count) triple buildSharedFileRows uses to
// rank file overlaps. Package-level so the per-intent sort closure
// can take *sharedPair values without an anonymous-struct type
// mismatch.
type sharedPair struct {
	a, b  string
	count int
}

func (p *sharedPair) other(id string) string {
	if p.a == id {
		return p.b
	}
	return p.a
}

// buildSharedFileRows finds intent pairs that touched at least one
// common file and emits one bidirectional `shares_file` edge per
// pair, with the shared-file count carried in Note. Pairs are sorted
// by descending overlap weight; we keep up to sharesFileCap pairs
// per intent so a hot file does not produce O(n²) noise.
func buildSharedFileRows(intents []HubIntent) []HubRelationRow {
	pairs := map[string]*sharedPair{}
	files := map[string][]string{}
	for _, in := range intents {
		for _, f := range in.FilesTouched {
			files[f] = append(files[f], in.ID)
		}
	}
	for _, ids := range files {
		if len(ids) < 2 {
			continue
		}
		for i := 0; i < len(ids); i++ {
			for j := i + 1; j < len(ids); j++ {
				a, b := ids[i], ids[j]
				if a > b {
					a, b = b, a
				}
				key := a + "|" + b
				p, ok := pairs[key]
				if !ok {
					p = &sharedPair{a: a, b: b}
					pairs[key] = p
				}
				p.count++
			}
		}
	}

	// Drop pairs that don't clear the minimum-overlap threshold.
	// One-shared-file pairs are dominant noise on real repos.
	for k, p := range pairs {
		if p.count < sharesFileMinOverlap {
			delete(pairs, k)
		}
	}

	// Bucket pair lists per intent so we can cap fan-out per node.
	perIntent := map[string][]*sharedPair{}
	for _, p := range pairs {
		perIntent[p.a] = append(perIntent[p.a], p)
		perIntent[p.b] = append(perIntent[p.b], p)
	}
	keep := map[*sharedPair]bool{}
	for id, list := range perIntent {
		sort.Slice(list, func(i, j int) bool {
			if list[i].count != list[j].count {
				return list[i].count > list[j].count
			}
			return list[i].other(id) < list[j].other(id)
		})
		for i, p := range list {
			if i >= sharesFileCap {
				break
			}
			keep[p] = true
		}
	}

	out := make([]HubRelationRow, 0, len(keep)*2)
	for p := range keep {
		note := fmt.Sprintf("%d shared files", p.count)
		if p.count == 1 {
			note = "1 shared file"
		}
		out = append(out, HubRelationRow{From: p.a, Kind: "shares_file", To: p.b, Note: note})
		out = append(out, HubRelationRow{From: p.b, Kind: "shares_file", To: p.a, Note: note})
	}
	return out
}

// writeSite emits the static directory layout. JSON dump goes first
// (cheap, useful for debugging even if HTML rendering fails); then
// CSS, then HTML pages.
//
// Directory layout (i18n):
//
//	<dir>/
//	  assets/style.css
//	  data/intents.json
//	  index.html  intents/X.html  files/X.html  actors/X.html  …  (EN)
//	  zh/
//	    index.html  intents/X.html  files/X.html  actors/X.html …  (ZH)
//
// /assets and /data are shared at root — they don't have UI text so
// duplicating them would just bloat the site.
func writeSite(dir string, m *HubModel) error {
	// Per-language directory trees. EN at root; ZH under /zh/.
	for _, lang := range SupportedLanguages {
		base := dir
		if lang != LangEN {
			base = filepath.Join(dir, lang)
		}
		for _, sub := range []string{"intents", "files", "actors", "flows"} {
			if err := os.MkdirAll(filepath.Join(base, sub), 0o755); err != nil {
				return err
			}
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		return err
	}

	if err := writeJSONDump(dir, m); err != nil {
		return err
	}
	if err := writeSearchIndex(dir, m); err != nil {
		return err
	}
	if err := writeExportExtras(dir, m); err != nil {
		return err
	}
	if err := writeAsset(dir, "assets/workspace.js", embeddedWorkspaceJS); err != nil {
		return err
	}
	if err := writeAsset(dir, "assets/style.css", embeddedCSS+"\n"+embeddedWorkspaceCSS); err != nil {
		return err
	}
	if err := writeAsset(dir, "assets/architecture.js", embeddedArchitectureJS); err != nil {
		return err
	}
	if err := writeAsset(dir, "assets/search.js", embeddedSearchJS); err != nil {
		return err
	}
	if err := writeArchitectureSources(dir, m.Architecture); err != nil {
		return err
	}
	return renderAll(dir, m)
}

func writeJSONDump(dir string, m *HubModel) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("hub: marshal model: %w", err)
	}
	return os.WriteFile(filepath.Join(dir, "data", "intents.json"), data, 0o644)
}

func writeAsset(dir, rel, body string) error {
	return os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644)
}

// searchEntry is one item in the client-side search index.
type searchEntry struct {
	Type    string            `json:"type"`
	Title   string            `json:"title"`
	URL     string            `json:"url"`
	Text    string            `json:"text"`
	Aliases []string          `json:"aliases,omitempty"`
	Targets map[string]string `json:"targets,omitempty"`
}

func pullSearch(pr int, text, url string) searchEntry {
	return searchEntry{Type: "pull", Title: fmt.Sprintf("PR #%d", pr), Aliases: []string{fmt.Sprintf("#%d", pr), fmt.Sprintf("PR %d", pr)}, Text: text, URL: url}
}

func writeSearchIndex(dir string, m *HubModel) error {
	var entries []searchEntry
	if m.Architecture != nil {
		entries = append(entries, architectureSearch(m.Architecture)...)
		if r := m.Architecture.Range; r != nil && r.PR > 0 {
			entries = append(entries, pullSearch(r.PR, r.Base+" "+m.Architecture.Snapshot.Commit, "evolution.html"))
		}
	}
	for i, g := range m.CoverageDetail.Groups {
		if g.PR > 0 {
			entries = append(entries, pullSearch(g.PR, strings.Join(g.Commits, " ")+" "+g.Mentioned+" "+strings.Join(g.Related, " "), fmt.Sprintf("coverage.html#gap-%d", i)))
		}
	}
	for i, p := range m.CoverageDetail.Proposals {
		if p.PR > 0 {
			entries = append(entries, pullSearch(p.PR, p.IntentID+" "+p.CodeCommit, fmt.Sprintf("coverage.html#proposal-%d", i)))
		}
	}
	for _, in := range m.Intents {
		text := in.searchText() + " " + in.Status
		entries = append(entries, searchEntry{
			Type: "intent", Title: in.Title, URL: "intents/" + in.ID + ".html", Text: text, Aliases: []string{in.ID},
		})
	}
	for _, f := range m.FileIndex {
		text := f.Path
		for _, h := range m.InheritedHotspots {
			if h.FilePath == f.Path {
				for _, c := range h.Constraints {
					text += " " + c.What + " " + c.Why
				}
			}
		}
		entries = append(entries, searchEntry{
			Type: "file", Title: f.Path, URL: "files/" + fileSlug(f.Path) + ".html", Text: text,
		})
	}
	for _, c := range m.ExternalContributions {
		text := strings.Join([]string{
			c.Title, c.Description, c.AuthorLogin, c.AuthorName, c.Repository,
			c.Provenance, c.BodyIntentNote, c.MergedCommit, strings.Join(c.AssociatedIntentIDs, " "),
		}, " ")
		entries = append(entries, searchEntry{
			Type: "external", Title: c.Title, URL: "index.html", Text: text,
		})
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return fmt.Errorf("hub: marshal search index: %w", err)
	}
	dataDir := filepath.Join(dir, "data")
	if err := os.WriteFile(filepath.Join(dataDir, "search_index.json"), data, 0o644); err != nil {
		return err
	}
	// Also write a JS-loadable version for file:// protocol (XHR is blocked).
	js := []byte("window.__searchIndex=" + string(data) + ";")
	return os.WriteFile(filepath.Join(dataDir, "search_index.js"), js, 0o644)
}

func writeExportExtras(dir string, m *HubModel) error {
	readme := `# Mainline Hub

This is a static, read-only view of this repo's intent memory.

Use it to answer:

1. What needs attention?
2. Which files have inherited constraints?
3. What important decisions happened recently?
4. If I edit a file, what should I know first?

Start at ` + "`index.html`" + `.
`
	feedback := `# Hub Feedback

1. What was immediately useful?
2. What was confusing?
3. Which page would you open again?
4. Which page would you never use?
5. Did this help you understand why the code is the way it is?
6. Did this reveal anything you would have missed in GitHub / git log?
7. What would need to exist before your team used this regularly?
`
	manifest := fmt.Sprintf(`{
  "generated_at": %q,
  "main_head": %q,
  "intent_count": %d,
  "file_count": %d,
  "actor_count": %d,
  "data_schema_version": 1
}
`, m.GeneratedAt, m.MainHead, len(m.Intents), len(m.FileIndex), len(m.ActorIndex))

	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte(readme), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "feedback.md"), []byte(feedback), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644)
}

// fileSlug encodes a repo file path into a single safe filename.
// `/` becomes `__`, other punctuation that is unsafe on common
// filesystems is replaced by `_`. Long repo paths are capped with a
// deterministic hash suffix so the generated single path component
// stays under common filesystem NAME_MAX limits (255 bytes on macOS).
func fileSlug(path string) string {
	r := strings.NewReplacer("/", "__", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	return boundedSlug(r.Replace(path), path)
}

func actorSlug(id string) string {
	r := strings.NewReplacer("/", "_", "\\", "_", ":", "_")
	return boundedSlug(r.Replace(id), id)
}

const hubSlugMaxBytes = 200

func boundedSlug(slug, original string) string {
	if len([]byte(slug)) <= hubSlugMaxBytes {
		return slug
	}
	sum := sha256.Sum256([]byte(original))
	suffix := fmt.Sprintf("--%x", sum[:6])
	prefixBudget := hubSlugMaxBytes - len(suffix)
	if prefixBudget < 0 {
		prefixBudget = 0
	}
	return truncateUTF8Bytes(slug, prefixBudget) + suffix
}

func truncateUTF8Bytes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len([]byte(s)) <= max {
		return s
	}
	if max > len(s) {
		max = len(s)
	}
	for max > 0 && !utf8.ValidString(s[:max]) {
		max--
	}
	return s[:max]
}

// buildFocusList produces the dashboard "Needs attention" list with
// concrete actionable reasons. Order:
//
//  1. proposed intents touching files with unacknowledged
//     high-severity inherited constraints — the most load-bearing
//     review surface
//  2. proposed waiting > proposal-cleanup threshold (72h)
//  3. proposed waiting > review-aging stale threshold (24h)
//  4. stale open work (open intents with no activity > 24h)
//  5. recently abandoned/superseded items that touched files with
//     concentrated history (decision hotspots)
//
// Each item carries a reason string that names a concrete signal —
// "waiting for review · 26h" beats "waiting for review", and
// "touches file with unacknowledged high-severity constraint" is
// the most useful pointer of all.
//
// Capped at focusCap entries; we'd rather show fewer with reasons
// than many with vague language.
func buildFocusList(m *HubModel, now time.Time) []HubFocusIntent {
	const focusCap = 6
	seen := map[string]bool{}
	out := make([]HubFocusIntent, 0, focusCap)
	add := func(in HubIntent, reason string, hours int) {
		if len(out) >= focusCap || seen[in.ID] {
			return
		}
		seen[in.ID] = true
		out = append(out, HubFocusIntent{
			ID:        in.ID,
			Title:     in.Title,
			Status:    in.Status,
			Reason:    reason,
			AgeHours:  hours,
			RiskCount: len(in.OpenRisks),
			FileCount: len(in.FilesTouched),
			HighRisk:  hasHighSeverityInherited(in) || isEffectiveRiskBearing(in),
		})
	}

	// Index hotfile paths so we can name "decision hotspot" reasons.
	hotPaths := map[string]bool{}
	for _, hf := range m.Dashboard.HotFiles {
		hotPaths[hf.Path] = true
	}

	// 1. Proposed touching unack'd high-severity inherited constraint.
	type proposedRow struct {
		in       HubIntent
		hours    int
		hasUnack bool
	}
	rows := make([]proposedRow, 0)
	for _, in := range m.Intents {
		if in.Status != string(domain.StatusProposed) {
			continue
		}
		hasUnack := false
		for _, ic := range in.InheritedConstraints {
			if !strings.EqualFold(strings.TrimSpace(ic.Severity), "high") {
				continue
			}
			if ic.Acknowledgement == "" {
				hasUnack = true
				break
			}
		}
		rows = append(rows, proposedRow{in: in, hours: ageHours(in.SealedAt, now), hasUnack: hasUnack})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].hasUnack != rows[j].hasUnack {
			return rows[i].hasUnack
		}
		return rows[i].hours > rows[j].hours
	})
	for _, r := range rows {
		if !r.hasUnack {
			continue
		}
		add(r.in, "touches file with unacknowledged high-severity inherited constraint", r.hours)
	}
	// 2. Proposed waiting long enough to deserve proposal-doctor cleanup.
	for _, r := range rows {
		if r.hasUnack {
			continue // already added
		}
		if r.hours < agingProposedCleanupHours {
			continue
		}
		add(r.in, fmt.Sprintf("proposed for %s — run mainline doctor --proposals", ageLabel(r.hours)), r.hours)
	}
	// 3. Proposed waiting longer than the review threshold.
	for _, r := range rows {
		if r.hasUnack || seen[r.in.ID] {
			continue // already added
		}
		if r.hours < agingProposedStaleHours {
			continue
		}
		add(r.in, fmt.Sprintf("proposed for %s, past %dh review threshold", ageLabel(r.hours), agingProposedStaleHours), r.hours)
	}
	// 4. Stale open work (no activity beyond stale threshold).
	for _, op := range m.OpenIntents {
		hours := openIntentAgeHours(op, now)
		if hours < agingOpenStaleHours {
			continue
		}
		add(HubIntent{ID: op.ID, Title: firstNonEmpty(op.Goal, op.ID), Status: op.Status,
			FilesTouched: nil}, fmt.Sprintf("open work no activity for %s", ageLabel(hours)), hours)
	}
	// 5. Recently abandoned / superseded items in decision hotspots.
	cutoff := now.AddDate(0, 0, -digestWindowDays)
	for _, in := range m.Intents {
		if in.Status != string(domain.StatusAbandoned) && in.Status != string(domain.StatusSuperseded) {
			continue
		}
		t, ok := parseTime(in.SealedAt)
		if !ok || t.Before(cutoff) {
			continue
		}
		matchesHotFile := false
		for _, f := range in.FilesTouched {
			if hotPaths[f] {
				matchesHotFile = true
				break
			}
		}
		if !matchesHotFile {
			continue
		}
		reason := "abandoned in a decision-hotspot file — read why before re-attempting"
		if in.Status == string(domain.StatusSuperseded) {
			reason = "superseded recently in a decision-hotspot file — check the replacement"
		}
		add(in, reason, ageHours(in.SealedAt, now))
	}
	// 5. Fallback: proposed under stale threshold (anything left)
	// surfaces with its current age. Only when we still have room
	// after the load-bearing reasons; we prefer "fewer items, real
	// reasons" over a padded list.
	for _, r := range rows {
		if seen[r.in.ID] {
			continue
		}
		add(r.in, fmt.Sprintf("proposed, waiting %s for review", ageLabel(r.hours)), r.hours)
	}
	return out
}

// hasHighSeverityInherited reports whether any of the intent's
// inherited constraints are high-severity. Used as the
// HighRisk pin signal on the focus list since v1 prefers
// constraint-driven attention over generic risk presence.
func hasHighSeverityInherited(in HubIntent) bool {
	for _, ic := range in.InheritedConstraints {
		if strings.EqualFold(strings.TrimSpace(ic.Severity), "high") {
			return true
		}
	}
	return false
}

// annotateInheritedConstraints walks every HubIntent and attaches
// human-promoted constraints whose files overlap. Acknowledgement form
// is computed against the source IntentSummary in the view (not the
// flattened HubIntent) so we don't lose any field.
func annotateInheritedConstraints(m *HubModel, view *domain.MainlineView) {
	if view == nil {
		return
	}
	summaryByID := map[string]*domain.IntentSummary{}
	for i := range view.Intents {
		iv := &view.Intents[i]
		summaryByID[iv.IntentID] = iv.Summary
	}
	for i := range m.Intents {
		hi := &m.Intents[i]
		if len(hi.FilesTouched) == 0 && len(hi.Subsystems) == 0 {
			continue
		}
		ics := domain.BuildInheritedConstraints(view, hi.FilesTouched, hi.Subsystems, hi.ID)
		if len(ics) == 0 {
			continue
		}
		out := make([]HubInheritedConstraint, 0, len(ics))
		s := summaryByID[hi.ID]
		for _, ic := range ics {
			h := HubInheritedConstraint{
				SourceIntent: ic.SourceIntent,
				What:         ic.What,
				Why:          ic.Why,
				Severity:     ic.Severity,
				MatchedBy:    append([]string(nil), ic.MatchedBy...),
			}
			if s != nil {
				h.Acknowledgement = string(domain.AcknowledgementOf(ic, s))
			}
			out = append(out, h)
		}
		hi.InheritedConstraints = out
	}
}

// buildInheritedHotspots reshapes the domain heatmap into Hub's
// JSON DTO and pre-resolves constraint acknowledgement against each
// constraint's source intent's summary so the Hub renderer can show
// "acknowledged via decision" badges without re-walking summaries.
func buildInheritedHotspots(view *domain.MainlineView) []HubInheritedHotspot {
	if view == nil {
		return nil
	}
	cutoff := time.Now().AddDate(0, 0, -hubInheritedRecentDays)
	rolls := domain.BuildInheritedHeatmap(view, cutoff)
	if len(rolls) == 0 {
		return nil
	}
	summaryByID := map[string]*domain.IntentSummary{}
	for i := range view.Intents {
		summaryByID[view.Intents[i].IntentID] = view.Intents[i].Summary
	}
	out := make([]HubInheritedHotspot, 0, len(rolls))
	for _, r := range rolls {
		// Skip files whose entire heatmap row is zeroed — happens
		// when every contributing intent was abandoned. The domain
		// layer already filters those, but a defensive check keeps
		// the dashboard clean.
		if r.ConstraintCount == 0 {
			continue
		}
		hot := HubInheritedHotspot{
			FilePath:                    r.FilePath,
			ConstraintCount:             r.ConstraintCount,
			HighSeverityCount:           r.HighSeverityCount,
			UnacknowledgedRecentTouches: r.UnacknowledgedRecentTouches,
			RecentTouches:               r.RecentTouches,
		}
		for _, c := range r.Constraints {
			hc := HubInheritedConstraint{
				SourceIntent: c.SourceIntent,
				What:         c.What,
				Why:          c.Why,
				Severity:     c.Severity,
				MatchedBy:    append([]string(nil), c.MatchedBy...),
			}
			// Acknowledgement here is computed against the SOURCE
			// intent's own summary — meaningful when an intent's
			// own anti_pattern is also present in its decisions.
			// Mostly empty for inherited constraints; the per-recent
			// "is it acknowledged" question is on the file detail
			// page.
			if s := summaryByID[c.SourceIntent]; s != nil {
				hc.Acknowledgement = string(domain.AcknowledgementOf(c, s))
			}
			hot.Constraints = append(hot.Constraints, hc)
		}
		out = append(out, hot)
	}
	return out
}

// hubInheritedRecentDays defines how far back the heatmap looks for
// "recent touches". Aligns with the dashboard's 7-day digest window
// so reviewers reading both signals see the same time slice.
const hubInheritedRecentDays = 7

// coverageCommitsFromInput shapes engine-supplied rows into the page
// type. Order is preserved (engine returns newest-first already).
func coverageCommitsFromInput(rows []CoverageInputCommit) []HubCoverageCommit {
	out := make([]HubCoverageCommit, 0, len(rows))
	for _, r := range rows {
		out = append(out, HubCoverageCommit{
			Commit:      r.Commit,
			Subject:     r.Subject,
			Author:      r.Author,
			CommittedAt: r.CommittedAt,
			State:       r.State,
			HighRisk:    r.HighRisk,
			SkipReason:  r.SkipReason,
		})
	}
	return out
}
