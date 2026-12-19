package tui

import (
	"strings"
	"testing"

	"lcroom/internal/codexapp"
	"lcroom/internal/service"

	"github.com/charmbracelet/x/ansi"
)

func TestDeliveredEngineerMessageRendersCompactUntilExpanded(t *testing.T) {
	const recipient = "/repos/pa_davide"
	prompt := service.CollaborationPreamble("/repos/okmain--ff-fcx-growth-strategy", recipient) +
		"\n\nFF/FCX director: the body-roll comparison is done.\n\n" + service.RuntimeContextHeading +
		"\n- Project pa_davide: local instance command: python ui/server.py --port 8770"
	entry := codexapp.TranscriptEntry{Kind: codexapp.TranscriptUser,
		Text: service.EngineerMessageDeliveryPrompt("lcrmsg_1", prompt) + "\n\n" + service.EngineerCompletionInstruction("lcrmsg_1")}
	scaffolding := []string{"LCR engineer message", "collaboration is approved", "testing context", "local instance command", "Just before giving"}

	for _, mode := range []codexDenseBlockMode{codexDenseBlockNarrative, codexDenseBlockSummary, codexDenseBlockPreview} {
		view := ansi.Strip(renderCodexTranscriptEntryWithOptions(entry, 100, mode, codexTranscriptEntryRenderOptions{projectPath: recipient}))
		if !strings.Contains(view, "Message from okmain--ff-fcx-growth-strategy · alt+l expands") || !strings.Contains(view, "the body-roll comparison is done") {
			t.Fatalf("mode %v compact view:\n%s", mode, view)
		}
		for _, text := range scaffolding {
			if strings.Contains(view, text) {
				t.Fatalf("mode %v shows %q:\n%s", mode, text, view)
			}
		}
	}
	full := ansi.Strip(renderCodexTranscriptEntryWithOptions(entry, 100, codexDenseBlockFull, codexTranscriptEntryRenderOptions{projectPath: recipient}))
	for _, text := range scaffolding {
		if !strings.Contains(strings.Join(strings.Fields(full), " "), text) {
			t.Fatalf("expanded view lost %q:\n%s", text, full)
		}
	}
}

func TestRecentTurnsNameDeliveredMessagesByHeader(t *testing.T) {
	report := service.EngineerMessagePreamble + "lcrmsg_2 (a host-restart retry may repeat this same message id).\n\n" +
		"An engineer you dispatched through Little Control Room finished the turn you requested.\n" +
		"Worktree: /repos/game--fx (branch todo/fx)\nWorker: Codex session fx-thread\n\nWorker's final message:\nDone."
	turns := embeddedSidebarRecentTurns(codexapp.Snapshot{ProjectPath: "/repos/pa", Entries: []codexapp.TranscriptEntry{
		{Kind: codexapp.TranscriptUser, TurnID: "turn-1", Text: report},
		{Kind: codexapp.TranscriptUser, TurnID: "turn-2", Text: "ok nice.. keep going"},
	}}, 5)
	if len(turns) != 2 || turns[1].Label != "Report · game--fx · Codex · turn ended" || turns[0].Label != "ok nice.. keep going" {
		t.Fatalf("recent turns = %+v", turns)
	}
}
