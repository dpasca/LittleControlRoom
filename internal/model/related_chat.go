package model

import "time"

// RelatedChatRole says how a chat is connected to the one being viewed.
type RelatedChatRole string

const (
	// RelatedChatWorker received work or a message from the viewed chat.
	RelatedChatWorker RelatedChatRole = "worker"
	// RelatedChatCaller sent work or a message to the viewed chat.
	RelatedChatCaller RelatedChatRole = "caller"
)

// RelatedChat is one exact provider conversation that exchanged work with
// another through Little Control Room. It comes from recorded return
// addresses, never from names mentioned in a transcript.
type RelatedChat struct {
	ProjectPath string
	Provider    SessionSource
	SessionID   string
	// EarlierSessionIDs are conversations this one replaced through /handoff.
	EarlierSessionIDs []string
	Role              RelatedChatRole
	AgentTaskID       string
	AgentTaskTitle    string
	TodoText          string
	LastContactAt     time.Time
}
