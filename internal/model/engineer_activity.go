package model

// EngineerActivity is presentation metadata for a host-delivered callback.
// The callback itself stays in the provider transcript.
type EngineerActivity struct {
	Sender string
	Status string
}

const (
	EngineerActivityReadyForReview = "Ready for engineer review"
	EngineerActivityTurnEnded      = "Turn ended · No owner attention needed"
	// The worker already messaged the caller during the request; its final
	// message repeats or amends that report.
	EngineerActivityReportedDirectly = "Turn ended · Report already sent"

	EngineerCompletionTool    = "confirm_engineer_completion"
	EngineerAttentionNone     = "none"
	EngineerAttentionRequired = "required"
)

type EngineerCompletionConfirmation struct {
	MessageID      string `json:"message_id"`
	OwnerAttention string `json:"owner_attention"`
}

func (c EngineerCompletionConfirmation) Valid() bool {
	return c.MessageID != "" && (c.OwnerAttention == EngineerAttentionNone || c.OwnerAttention == EngineerAttentionRequired)
}

func (a EngineerActivity) Label() string {
	if a.Sender == "" || (a.Status != EngineerActivityReadyForReview && a.Status != EngineerActivityTurnEnded && a.Status != EngineerActivityReportedDirectly) {
		return ""
	}
	return a.Sender + " · " + a.Status
}

// RoutineWorkerResult only recognizes an unblocked, structured handoff.
func RoutineWorkerResult(task AgentTask, revision int64) bool {
	run, result := task.Workflow, task.Workflow.Result
	if !run.Enabled || !run.Handoff || run.Phase != "awaiting_review" ||
		task.Status != AgentTaskStatusWaiting || revision <= 0 || run.RunID != revision ||
		result == nil || result.Revision != revision || result.Outcome != "ready_for_review" ||
		len(result.Questions) != 0 || len(result.Risks) != 0 {
		return false
	}
	for _, check := range result.Checks {
		if check.Outcome != "passed" {
			return false
		}
	}
	for _, criterion := range result.Criteria {
		if criterion.Outcome != "met" {
			return false
		}
	}
	return true
}
