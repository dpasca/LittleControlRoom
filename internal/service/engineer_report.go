package service

import (
	"strings"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

// EngineerMessagePreamble starts every prompt LCR delivers to an engineer.
const EngineerMessagePreamble = "LCR engineer message "

// A turn report names the worker's own message to the caller, sent while the
// request was open, so the caller can treat the final message as a follow-up.
const (
	EngineerDirectReportLinePrefix = "The worker already messaged you directly during this turn ("
	EngineerDirectReportLineSuffix = "); its final message may repeat or amend that report."
)

// EngineerReportSource names the worker a delivered report came from: either
// an exact provider conversation or a delegated agent task.
type EngineerReportSource struct {
	ProjectPath string
	Provider    model.SessionSource
	SessionID   string // Empty when LCR never learned the worker's identity.
	AgentTaskID string
}

// ParseEngineerReport reads the worker from a report written by
// engineerDispatchReplyPrompt or agentTaskResultCallbackPrompt, and returns
// the line that names it. Only those fixed header lines are recognized; the
// worker's own message and ordinary prose are never interpreted.
func ParseEngineerReport(text string) (EngineerReportSource, string, bool) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, EngineerMessagePreamble) {
		return EngineerReportSource{}, "", false
	}
	worktree := ""
	for _, line := range strings.Split(text, "\n")[1:] {
		line = strings.TrimSpace(line)
		switch {
		case line == "Worker's final message:" || line == "Worker result:":
			return EngineerReportSource{}, "", false
		case strings.HasPrefix(line, "Worktree: "):
			worktree = strings.TrimPrefix(line, "Worktree: ")
			if branch := strings.LastIndex(worktree, " (branch "); branch > 0 && strings.HasSuffix(worktree, ")") {
				worktree = worktree[:branch]
			}
		case strings.HasPrefix(line, "Worker: ") && worktree != "":
			label, sessionID, _ := strings.Cut(strings.TrimPrefix(line, "Worker: "), " session ")
			for _, provider := range []control.Provider{control.ProviderCodex, control.ProviderOpenCode, control.ProviderClaudeCode, control.ProviderLCAgent} {
				if provider.Label() == label {
					return EngineerReportSource{ProjectPath: worktree, Provider: sessionSourceFromControlProvider(provider), SessionID: strings.TrimSpace(sessionID)}, line, true
				}
			}
			return EngineerReportSource{}, "", false
		case strings.HasPrefix(line, "Task ID: "):
			taskID := strings.TrimSpace(strings.TrimPrefix(line, "Task ID: "))
			return EngineerReportSource{AgentTaskID: taskID}, line, taskID != ""
		case strings.HasPrefix(line, "Delegated task "):
			taskID, _, found := strings.Cut(strings.TrimPrefix(line, "Delegated task "), " (")
			return EngineerReportSource{AgentTaskID: taskID}, line, found && taskID != "" && !strings.Contains(taskID, " ")
		}
	}
	return EngineerReportSource{}, "", false
}
