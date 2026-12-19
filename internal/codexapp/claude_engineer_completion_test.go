package codexapp

import (
	"encoding/json"
	"testing"
)

func claudeCompletionTestTurn(t *testing.T, dispatchID string, lines ...string) string {
	t.Helper()
	s, stdin := managedClaudeTestSession()
	s.sessionID = "claude-worker"
	s.managedBrowserOpen = true // Retains the stream so a settled turn leaves the session idle.
	settle := func(id string) {
		s.handleClaudeStdoutLine(`{"type":"result","subtype":"success"}`)
		s.handleClaudeStdoutLine(`{"type":"command_lifecycle","command_uuid":"` + id + `","state":"completed"}`)
		s.handleClaudeStdoutLine(`{"type":"system","subtype":"session_state_changed","state":"idle"}`)
	}
	settle("first")
	if s.Snapshot().Busy {
		t.Fatal("setup turn did not settle")
	}
	if err := s.SubmitInput(Submission{Text: "LCR engineer message dispatch\n\nRender the clip.", EngineerDispatchMessageID: dispatchID}); err != nil {
		t.Fatal(err)
	}
	var sent struct {
		UUID string `json:"uuid"`
	}
	if err := json.Unmarshal([]byte(stdin.writes[len(stdin.writes)-1]), &sent); err != nil || sent.UUID == "" {
		t.Fatalf("dispatch input not written: %v", err)
	}
	s.handleClaudeStdoutLine(`{"type":"command_lifecycle","command_uuid":"` + sent.UUID + `","state":"started"}`)
	for _, line := range lines {
		s.handleClaudeStdoutLine(line)
	}
	settle(sent.UUID)
	snapshot := s.Snapshot()
	if snapshot.Busy {
		t.Fatal("dispatch turn did not settle")
	}
	return s.ConfirmedEngineerCompletion(t.Context(), snapshot)
}

func claudeCompletionToolUse(id, args string) string {
	return `{"type":"assistant","message":{"id":"msg-` + id + `","content":[{"type":"tool_use","id":"` + id + `","name":"` + claudeRuntimeMCPConfirmCompletionTool + `","input":` + args + `}]}}`
}

func claudeCompletionToolResult(id string, failed bool) string {
	isError := "false"
	if failed {
		isError = "true"
	}
	return `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"` + id + `","is_error":` + isError + `,"content":"{}"}]}}`
}

func TestClaudeEngineerCompletionFollowsTheDispatchTurn(t *testing.T) {
	const dispatch = "lcrmsg_dispatch"
	none := `{"message_id":"` + dispatch + `","owner_attention":"none"}`
	report := `{"type":"assistant","message":{"id":"final","content":[{"type":"text","text":"Clip rendered."}],"stop_reason":"end_turn"}}`
	bash := `{"type":"assistant","message":{"id":"msg-bash","content":[{"type":"tool_use","id":"bash","name":"Bash","input":{"command":"ls"}}]}}`
	for _, tc := range []struct {
		name     string
		dispatch string
		lines    []string
		want     string
	}{
		{"routine", dispatch, []string{claudeCompletionToolUse("c1", none), claudeCompletionToolResult("c1", false), report}, dispatch},
		{"owner attention", dispatch, []string{claudeCompletionToolUse("c1", `{"message_id":"`+dispatch+`","owner_attention":"required"}`), claudeCompletionToolResult("c1", false), report}, ""},
		{"other message", dispatch, []string{claudeCompletionToolUse("c1", `{"message_id":"lcrmsg_old","owner_attention":"none"}`), claudeCompletionToolResult("c1", false), report}, ""},
		{"rejected declaration", dispatch, []string{claudeCompletionToolUse("c1", none), claudeCompletionToolResult("c1", true), report}, ""},
		{"work after declaration", dispatch, []string{claudeCompletionToolUse("c1", none), claudeCompletionToolResult("c1", false), bash, claudeCompletionToolResult("bash", false), report}, ""},
		{"declaration then more work then declaration", dispatch, []string{claudeCompletionToolUse("c1", none), claudeCompletionToolResult("c1", false), bash, claudeCompletionToolResult("bash", false), claudeCompletionToolUse("c2", none), claudeCompletionToolResult("c2", false), report}, dispatch},
		{"no final message", dispatch, []string{claudeCompletionToolUse("c1", none), claudeCompletionToolResult("c1", false)}, ""},
		{"api error", dispatch, []string{claudeCompletionToolUse("c1", none), claudeCompletionToolResult("c1", false), `{"type":"assistant","isApiErrorMessage":true,"message":{"id":"err","content":[{"type":"text","text":"Overloaded"}]}}`}, ""},
		{"ordinary prompt", "", []string{claudeCompletionToolUse("c1", none), claudeCompletionToolResult("c1", false), report}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := claudeCompletionTestTurn(t, tc.dispatch, tc.lines...); got != tc.want {
				t.Fatalf("confirmed completion = %q, want %q", got, tc.want)
			}
		})
	}
}
