package domain

// RecordReview adds provenance to the read-only coverage window. Neither
// membership in a PR nor a GitHub comment counts as a direct Git note.
type RecordReview struct {
	Groups    []GapGroup       `json:"groups,omitempty"`
	Proposals []ProposalReview `json:"proposal_reviews,omitempty"`
	GitHub    *ReviewSource    `json:"github,omitempty"`
}

type ReviewSource struct {
	Repository string `json:"repository,omitempty"`
	CheckedAt  string `json:"checked_at"`
	Status     string `json:"status"`
}

type GapGroup struct {
	Kind       string   `json:"kind"`
	Commits    []string `json:"commits"`
	PR         int      `json:"pr,omitempty"`
	Merge      string   `json:"merge,omitempty"`
	Head       string   `json:"head,omitempty"`
	Related    []string `json:"related_intents,omitempty"`
	PRURL      string   `json:"pr_url,omitempty"`
	CommentURL string   `json:"comment_url,omitempty"`
	Mentioned  string   `json:"mentioned_intent,omitempty"`
}

type ProposalReview struct {
	IntentID   string `json:"intent_id"`
	CodeCommit string `json:"code_commit,omitempty"`
	PR         int    `json:"pr,omitempty"`
	State      string `json:"state"`
	PRURL      string `json:"pr_url,omitempty"`
}
