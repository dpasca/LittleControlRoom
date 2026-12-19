package service

import (
	"strings"
	"testing"

	"lcroom/internal/model"
)

func TestCompactEngineerMessageKeepsOnlyTheWorkersReport(t *testing.T) {
	dispatch := model.EngineerDispatch{
		TodoID: 12, TodoText: "Body roll comparison", WorkerProjectPath: "/repos/okmain--ff-fcx-growth-strategy",
		WorkerProvider: model.SessionSourceClaudeCode, DirectReportMessageID: "lcrmsg_direct",
	}
	summary := "Correction to my first report.\n\n- Direction: each car leans outward.\n- Unchanged: the camera stays at 5°."
	prompt := EngineerMessageDeliveryPrompt("lcrmsg_1", engineerDispatchReplyPrompt(dispatch, "e309b032", "spike/ff", EngineerTurnCompletion{Summary: summary}))

	view, ok := CompactEngineerMessage(prompt, "/repos/pa_davide")
	want := "Report · okmain--ff-fcx-growth-strategy · Claude Code · turn ended · TODO #12 · after its direct message"
	if !ok || !view.Report || view.Header != want || view.Body != summary {
		t.Fatalf("view = %#v, ok=%t", view, ok)
	}
	if source, _, ok := ParseEngineerReport(prompt); !ok || source.SessionID != "e309b032" {
		t.Fatalf("compact view broke report parsing: %#v", source)
	}
}

func TestCompactEngineerMessageReportStates(t *testing.T) {
	dispatch := model.EngineerDispatch{WorkerProjectPath: "/repos/game--fx", WorkerProvider: model.SessionSourceCodex}
	for _, tc := range []struct {
		completion EngineerTurnCompletion
		state      string
		body       string
	}{
		{EngineerTurnCompletion{Summary: "Done."}, "turn ended", "Done."},
		{EngineerTurnCompletion{Summary: "Which port?", WaitingForInput: true}, "waiting for input", "Which port?"},
		{EngineerTurnCompletion{Problem: "build failed"}, "turn failed", "The worker ended its turn without a final message LCR could summarize. Last error: build failed"},
		{EngineerTurnCompletion{Summary: "Partial.", Interrupted: true}, "interrupted", "Partial."},
	} {
		prompt := EngineerMessageDeliveryPrompt("lcrmsg_2", engineerDispatchReplyPrompt(dispatch, "thread", "", tc.completion))
		view, ok := CompactEngineerMessage(prompt, "")
		if !ok || view.Header != "Report · game--fx · Codex · "+tc.state || view.Body != tc.body {
			t.Fatalf("%s view = %#v", tc.state, view)
		}
	}
	block := &model.HumanBlock{Project: "/repos/game--fx", Message: "Approve the deploy"}
	prompt := EngineerMessageDeliveryPrompt("lcrmsg_3", engineerDispatchReplyPrompt(dispatch, "thread", "", EngineerTurnCompletion{OwnerBlock: block}))
	if view, ok := CompactEngineerMessage(prompt, ""); !ok || view.Report || !strings.Contains(view.Body, "Relay this block") {
		t.Fatalf("owner block must stay verbatim: %#v", view)
	}
}

func TestCompactEngineerMessageTaskResult(t *testing.T) {
	task := model.AgentTask{ID: "agt_7", Title: "Profile startup", Summary: "Startup is 40% faster."}
	view, ok := CompactEngineerMessage(EngineerMessageDeliveryPrompt("lcrmsg_4", agentTaskResultCallbackPrompt(task)), "")
	if !ok || !view.Report || view.Header != "Task result · Profile startup · ready for review" || view.Body != task.Summary {
		t.Fatalf("task view = %#v", view)
	}
}

func TestCompactEngineerMessageStripsSessionScaffolding(t *testing.T) {
	const (
		sender    = "/repos/okmain--ff-fcx-growth-strategy"
		recipient = "/repos/pa_davide"
		words     = "FF/FCX director: the comparison is done.\n\nClips:\n- roll_off.mp4"
	)
	prompt := CollaborationPreamble(sender, recipient) + "\n\n" + words + "\n\n" + RuntimeContextHeading +
		"\n- Project pa_davide: local instance command: python ui/server.py --port 8770\n- Project pa_davide: local instance status: local listener"
	delivered := EngineerMessageDeliveryPrompt("lcrmsg_5", prompt) + "\n\n" + EngineerCompletionInstruction("lcrmsg_5")
	view, ok := CompactEngineerMessage(delivered, recipient)
	if !ok || view.Report || view.Header != "Message from okmain--ff-fcx-growth-strategy" || view.Body != words {
		t.Fatalf("session view = %#v", view)
	}

	// Without a collaboration preamble the sender is unknown; the words stay.
	view, ok = CompactEngineerMessage(EngineerMessageDeliveryPrompt("lcrmsg_6", "Please rerun the suite."), recipient)
	if !ok || view.Header != "LCR message" || view.Body != "Please rerun the suite." {
		t.Fatalf("plain view = %#v", view)
	}

	// Quoted scaffolding inside the sender's own words is not removed.
	quoted := "Note: " + RuntimeContextHeading + "\n- not a context line\nmore text"
	if view, _ := CompactEngineerMessage(EngineerMessageDeliveryPrompt("lcrmsg_7", quoted), recipient); view.Body != quoted {
		t.Fatalf("sender words were trimmed: %#v", view)
	}
}

func TestCompactEngineerMessageIgnoresOtherText(t *testing.T) {
	for _, text := range []string{
		"Please continue.",
		"LCR engineer message lcrmsg_8 (operation lcrop_1) delivery notice.\nDestination: /repos/x (codex).",
		"LCR engineer message  (a host-restart retry may repeat this same message id).\n\nBody",
	} {
		if view, ok := CompactEngineerMessage(text, ""); ok {
			t.Fatalf("compacted %q as %#v", text, view)
		}
	}
}
