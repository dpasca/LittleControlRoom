package model

import "time"

// EngineerDispatchReplyState tracks one request/reply exchange between the
// embedded session that dispatched an engineer and that engineer.
type EngineerDispatchReplyState string

const (
	// EngineerDispatchReplyAwaiting: the dispatcher started a worker turn and
	// has not been told how it ended.
	EngineerDispatchReplyAwaiting EngineerDispatchReplyState = "awaiting"
	// EngineerDispatchReplyReady: a turn report or delivery notice is stored but
	// not yet in the mailbox, usually because the caller's identity is unknown.
	EngineerDispatchReplyReady EngineerDispatchReplyState = "ready"
	// EngineerDispatchReplySent: the reply is in the engineer mailbox.
	EngineerDispatchReplySent EngineerDispatchReplyState = "sent"
)

// EngineerDispatch is the return address of work requested by an embedded
// session through a launch or message. Only requested turns are reported back;
// turns the operator starts in the worker are not.
type EngineerDispatch struct {
	ID                int64
	OriginOperationID string
	TodoID            int64
	TodoText          string
	WorkerProjectPath string
	WorkerProvider    SessionSource
	WorkerSessionID   string // Empty until the worker's provider identity is known.
	CallerProjectPath string
	CallerProvider    SessionSource
	CallerSessionKey  string // Host control identity; never a provider resume ID.
	CallerSessionID   string
	ReplyState        EngineerDispatchReplyState
	ReplySeq          int64
	RequestMessageID  string
	RoutineCompletion bool
	// RoutineAfterDirectReport marks a routine report whose worker already
	// messaged the caller during the request.
	RoutineAfterDirectReport bool
	// DirectReportMessageID is the worker's own message to the caller while
	// the current request was open.
	DirectReportMessageID string
	ReplyPrompt           string
	ReplyMessageID        string
	ReplyError            string
	CreatedAt             time.Time
	UpdatedAt             time.Time
}
