package model

import "time"

type ProjectBriefText struct {
	NextState string             `json:"next_state,omitempty"`
	RetryAt   string             `json:"retry_at,omitempty"`
	Goal      string             `json:"goal"`
	Now       string             `json:"now"`
	Needs     *ProjectBriefNeeds `json:"needs"`
	Next      string             `json:"next"`
}

// BoardItemRef pins a decision to an explicit version of the author's board.
type BoardItemRef struct {
	BoardID      string `json:"board_id"`
	ItemID       string `json:"item_id"`
	ViewRevision string `json:"view_revision"`
}

type ProjectBriefNeeds struct {
	OwnerCardID    string             `json:"owner_card_id,omitempty"`
	BoardItem      *BoardItemRef      `json:"board_item,omitempty"`
	Question       string             `json:"question"`
	Options        []string           `json:"options"`
	Recommendation string             `json:"recommendation"`
	Default        string             `json:"default"`
	Deadline       string             `json:"deadline"`
	Check          *ProjectBriefCheck `json:"check,omitempty"`
}

type ProjectBriefCheck struct {
	Kind         string `json:"kind"`
	TargetBranch string `json:"target_branch,omitempty"`
	RemoteBranch string `json:"remote_branch,omitempty"`
}

type ProjectBrief struct {
	OwnerCardID     string `json:"owner_card_id,omitempty"`
	AuthorSessionID string `json:"-"`
	ProjectBriefText
	CheckoutPath string        `json:"checkout_path"`
	Provider     SessionSource `json:"provider"`
	RecordedAt   time.Time     `json:"recorded_at"`
	NewerSession bool          `json:"newer_session"`
	GitChanged   *bool         `json:"git_changed"`
	NeedsStatus  string        `json:"needs_status"`
	Answer       string        `json:"answer,omitempty"`
}
