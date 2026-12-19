package service

import (
	"path/filepath"
	"strings"

	"lcroom/internal/model"
)

// Host-written pieces of a delivered engineer prompt. Builders and
// CompactEngineerMessage share them so the compact view only ever removes
// text LCR itself wrote.
const (
	engineerMessageRetryNote = " (a host-restart retry may repeat this same message id)."

	CollaborationPreamblePrefix = "LCR project collaboration is approved between "
	CollaborationPreambleSuffix = ". Coordinate through engineer.send_prompt using exact session targets. Continue already-authorized work without new approval checkpoints; respect task limits and explicit stops. Do not send acknowledgment-only replies."

	RuntimeContextHeading = "Little Control Room testing context:"

	completionInstructionPrefix = "Just before giving your final report, you may call lcr_runtime's " + model.EngineerCompletionTool + " with message_id "
	completionInstructionSuffix = " and owner_attention set to none only if your final report needs no owner attention. Use required for owner questions, approvals, blockers, errors or urgent risks. Give your full final report as usual."

	engineerReportFinished    = "An engineer you dispatched through Little Control Room finished the turn you requested."
	engineerReportWaiting     = "An engineer you dispatched through Little Control Room is waiting for input on the turn you requested."
	engineerReportFailed      = "An engineer you dispatched through Little Control Room reported a turn failure."
	engineerReportInterrupted = "An engineer you dispatched through Little Control Room stopped before normal turn completion."
	engineerReportFinalLabel  = "Worker's final message:"
	engineerReportTrailer     = "Inspect the worktree's commits and diff before relying on this summary. "
	engineerReportTrailerEnd  = " This notice does not authorize merges, pushes or worktree removal."

	taskResultReady      = "A delegated Little Control Room task you created is ready for review."
	taskResultLabel      = "Worker result:"
	taskResultTrailer    = "Inspect the durable task with work.agent_task_get before relying on this summary. "
	taskResultTrailerEnd = " If more work is needed, use agent_task.continue instead."
)

// EngineerMessageDeliveryPrompt is the prompt an engineer receives for a
// mailbox message: the retry-stable preamble, then the message itself.
func EngineerMessageDeliveryPrompt(messageID, prompt string) string {
	return EngineerMessagePreamble + messageID + engineerMessageRetryNote + "\n\n" + prompt
}

// CollaborationPreamble introduces a message sent under an approved project
// collaboration; the sender's path comes first.
func CollaborationPreamble(senderPath, recipientPath string) string {
	return CollaborationPreamblePrefix + senderPath + " and " + recipientPath + CollaborationPreambleSuffix
}

// EngineerCompletionInstruction invites a dispatched worker to declare a
// routine report for messageID.
func EngineerCompletionInstruction(messageID string) string {
	return completionInstructionPrefix + messageID + completionInstructionSuffix
}

var engineerReportStates = map[string]string{
	engineerReportFinished:    "turn ended",
	engineerReportWaiting:     "waiting for input",
	engineerReportFailed:      "turn failed",
	engineerReportInterrupted: "interrupted",
}

// EngineerMessageView is the compact presentation of a prompt LCR delivered
// to an engineer. The host's scaffolding becomes a one-line Header and Body
// keeps only the sender's or worker's own words. The engineer always receives
// the full prompt; surfaces show this view until the operator expands it.
type EngineerMessageView struct {
	Header string
	Body   string
	// Report is set when the header stands for a worker identity that
	// ParseEngineerReport can resolve, so related chats can open it.
	Report bool
}

// CompactEngineerMessage recognizes a prompt delivered through the engineer
// mailbox. recipientPath is the receiving session's project, used to tell the
// sender apart in a collaboration preamble. Other text is left alone.
func CompactEngineerMessage(text, recipientPath string) (EngineerMessageView, bool) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	first, rest, _ := strings.Cut(text, "\n")
	id, ok := strings.CutPrefix(first, EngineerMessagePreamble)
	if !ok {
		return EngineerMessageView{}, false
	}
	id, ok = strings.CutSuffix(id, engineerMessageRetryNote)
	if !ok || id == "" || strings.ContainsAny(id, " \t") {
		return EngineerMessageView{}, false
	}
	body := strings.TrimSpace(rest)
	if view, ok := compactEngineerReport(body); ok {
		return view, true
	}
	if view, ok := compactTaskResult(body); ok {
		return view, true
	}
	return compactSessionMessage(body, recipientPath), true
}

func compactEngineerReport(body string) (EngineerMessageView, bool) {
	lines := strings.Split(body, "\n")
	state, ok := engineerReportStates[lines[0]]
	if !ok {
		return EngineerMessageView{}, false // Owner blocks and unknown shapes stay verbatim.
	}
	i := 1
	if i < len(lines) && strings.HasPrefix(lines[i], "Turn state: ") {
		i++
	}
	todo := ""
	if i < len(lines) && strings.HasPrefix(lines[i], "TODO #") {
		todo, _, _ = strings.Cut(lines[i], ":")
		i++
	}
	if i+1 >= len(lines) || !strings.HasPrefix(lines[i], "Worktree: ") || !strings.HasPrefix(lines[i+1], "Worker: ") {
		return EngineerMessageView{}, false
	}
	worktree := strings.TrimPrefix(lines[i], "Worktree: ")
	if branch := strings.LastIndex(worktree, " (branch "); branch > 0 && strings.HasSuffix(worktree, ")") {
		worktree = worktree[:branch]
	}
	provider, _, _ := strings.Cut(strings.TrimPrefix(lines[i+1], "Worker: "), " session ")
	i += 2
	direct := false
	if i < len(lines) && strings.HasPrefix(lines[i], EngineerDirectReportLinePrefix) {
		direct = true
		i++
	}
	if i >= len(lines) || lines[i] != "" {
		return EngineerMessageView{}, false
	}
	summary := strings.Join(lines[i+1:], "\n")
	summary = strings.TrimPrefix(summary, engineerReportFinalLabel+"\n")
	summary = trimTrailingParagraph(summary, engineerReportTrailer, engineerReportTrailerEnd)

	header := []string{"Report", engineerMessageName(worktree), strings.TrimSpace(provider), state}
	if todo != "" {
		header = append(header, todo)
	}
	if direct {
		header = append(header, "after its direct message")
	}
	return EngineerMessageView{Header: joinHeader(header), Body: strings.TrimSpace(summary), Report: true}, true
}

func compactTaskResult(body string) (EngineerMessageView, bool) {
	lines := strings.Split(body, "\n")
	if len(lines) < 3 || lines[0] != taskResultReady || !strings.HasPrefix(lines[1], "Task ID: ") || !strings.HasPrefix(lines[2], "Title: ") {
		return EngineerMessageView{}, false
	}
	summary := strings.TrimSpace(strings.Join(lines[3:], "\n"))
	summary = strings.TrimPrefix(summary, taskResultLabel+"\n")
	summary = trimTrailingParagraph(summary, taskResultTrailer, taskResultTrailerEnd)
	header := joinHeader([]string{"Task result", strings.TrimSpace(strings.TrimPrefix(lines[2], "Title: ")), "ready for review"})
	return EngineerMessageView{Header: header, Body: strings.TrimSpace(summary), Report: true}, true
}

func compactSessionMessage(body, recipientPath string) EngineerMessageView {
	view := EngineerMessageView{Header: "LCR message"}
	if rest, ok := strings.CutPrefix(body, CollaborationPreamblePrefix); ok {
		if pair, after, found := strings.Cut(rest, CollaborationPreambleSuffix); found {
			if sender := collaborationSender(pair, recipientPath); sender != "" {
				view.Header = "Message from " + engineerMessageName(sender)
				body = strings.TrimSpace(after)
			}
		}
	}
	body = trimTrailingParagraph(body, completionInstructionPrefix, completionInstructionSuffix)
	view.Body = strings.TrimSpace(trimRuntimeContext(body))
	return view
}

func collaborationSender(pair, recipientPath string) string {
	recipientPath = strings.TrimSpace(recipientPath)
	if recipientPath != "" {
		if sender, ok := strings.CutSuffix(pair, " and "+recipientPath); ok {
			return strings.TrimSpace(sender)
		}
	}
	sender, _, _ := strings.Cut(pair, " and ")
	return strings.TrimSpace(sender)
}

// trimTrailingParagraph drops the final paragraph when it is the host's
// fixed text: it starts with prefix and ends with suffix.
func trimTrailingParagraph(text, prefix, suffix string) string {
	text = strings.TrimSpace(text)
	start := strings.LastIndex(text, prefix)
	if start < 0 || !strings.HasSuffix(text, suffix) || (start > 0 && !strings.HasSuffix(text[:start], "\n\n")) ||
		strings.Contains(text[start:], "\n") {
		return text
	}
	return strings.TrimSpace(text[:start])
}

// trimRuntimeContext drops a trailing testing-context block: the heading and
// the "- Project ..." lines LCR appends to engineer prompts.
func trimRuntimeContext(text string) string {
	start := strings.LastIndex(text, RuntimeContextHeading)
	if start < 0 || (start > 0 && !strings.HasSuffix(text[:start], "\n\n")) {
		return text
	}
	for _, line := range strings.Split(strings.TrimPrefix(text[start:], RuntimeContextHeading), "\n")[1:] {
		if !strings.HasPrefix(line, "- ") {
			return text
		}
	}
	return strings.TrimSpace(text[:start])
}

func engineerMessageName(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	return filepath.Base(filepath.Clean(path))
}

func joinHeader(parts []string) string {
	kept := parts[:0]
	for _, part := range parts {
		if part = strings.Join(strings.Fields(part), " "); part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, " · ")
}
