package model

// EngineerActivity is presentation metadata for a host-delivered callback.
// The callback itself stays in the provider transcript.
type EngineerActivity struct {
	Sender string
	Status string
}

const EngineerActivityReadyForReview = "Ready for engineer review"

func (a EngineerActivity) Label() string {
	if a.Status != EngineerActivityReadyForReview || a.Sender == "" {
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
