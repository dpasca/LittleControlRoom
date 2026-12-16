package codexapp

import (
	"context"
	"encoding/json"
	"strings"

	"testing"

	"lcroom/internal/model"
)

func TestEngineerActivityBindsTheAcknowledgedInputItem(t *testing.T) {
	s := &appServerSession{notify: func() {}, entryIndex: map[string]int{"callback": 0, "human": 1},
		entries: []transcriptEntry{
			{Kind: TranscriptUser, ItemID: "callback", Text: "Same body"},
			{Kind: TranscriptUser, ItemID: "human", Text: "Same body"},
		},
	}
	s.rpcCallHook = func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method == "turn/start" {
			input := params.(turnStartParams).Input
			if len(input) != 1 || input[0].Text != "Same body" || len(input[0].TextElements) != 0 {
				t.Fatalf("provider input changed: %+v", input)
			}
			return json.RawMessage(`{"turn":{"id":"callback-turn"}}`), nil
		}
		if method != "thread/turns/list" {
			t.Fatalf("unexpected RPC %s", method)
		}
		return json.RawMessage(`{"data":[
			{"id":"other-turn","itemsView":"full","items":[{"id":"human","type":"userMessage"}]},
			{"id":"callback-turn","itemsView":"full","items":[{"id":"callback","type":"userMessage"}]}
		]}`), nil
	}
	input := Submission{Text: "Same body", RecordActivity: func(_ context.Context, threadID, itemID string) (model.EngineerActivity, error) {
		if threadID != "thread" || itemID != "callback" {
			t.Fatalf("wrong provider input binding: %s / %s", threadID, itemID)
		}
		return model.EngineerActivity{Sender: "Worker", Status: model.EngineerActivityReadyForReview}, nil
	}}
	if err := s.startTurnWithInput(t.Context(), "thread", input, "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	got := s.Snapshot()
	if len(got.Entries) != 2 || got.Entries[0].Activity.Label() == "" || got.Entries[1].Activity.Label() != "" || got.Entries[0].Text != got.Entries[1].Text {
		t.Fatalf("lost exact identity or raw text: %+v", got.Entries)
	}
}

func TestEngineerActivityRejectsIncompleteOrAmbiguousTurn(t *testing.T) {
	for _, page := range []string{
		`{"data":[{"id":"turn","itemsView":"summary","items":[{"id":"human","type":"userMessage"}]}]}`,
		`{"data":[{"id":"turn","itemsView":"full","items":[{"id":"callback","type":"userMessage"},{"id":"human","type":"userMessage"}]}]}`,
	} {
		if got := initialActivityItem(json.RawMessage(page), "turn"); got != "" {
			t.Fatalf("unsafe binding: %q", got)
		}
	}
}

func TestEngineerActivityRestoredTranscriptUsesProviderItemID(t *testing.T) {
	var thread resumedThread
	if err := json.Unmarshal([]byte(`{"id":"thread","turns":[{"id":"turn","status":"completed","items":[
		{"id":"callback","type":"userMessage","content":[{"type":"text","text":"Full callback"}]},
		{"id":"human","type":"userMessage","content":[{"type":"text","text":"Full callback"}]}
	]}]}`), &thread); err != nil {
		t.Fatal(err)
	}
	s := &appServerSession{entryIndex: make(map[string]int), engineerActivity: map[string]model.EngineerActivity{
		"callback": {Sender: "Director", Status: model.EngineerActivityTurnEnded},
	}}
	s.mergeResumedThreadItemsLocked(thread)
	got := s.Snapshot()
	if len(got.Entries) != 2 || got.Entries[0].Activity.Label() == "" || got.Entries[1].Activity.Label() != "" {
		t.Fatalf("replayed callback and human text: %+v", got.Entries)
	}
}

func TestConfirmedEngineerCompletionUsesAcknowledgedTurnAndToolReceipt(t *testing.T) {
	const user = `{"id":"input","type":"userMessage"}`
	const none = `{"type":"mcpToolCall","server":"lcr_runtime","tool":"confirm_engineer_completion","status":"completed","arguments":{"message_id":"dispatch","owner_attention":"none"},"result":{"structuredContent":{"message_id":"dispatch","owner_attention":"none"}}}`
	const required = `{"type":"mcpToolCall","server":"lcr_runtime","tool":"confirm_engineer_completion","status":"completed","arguments":{"message_id":"dispatch","owner_attention":"required"},"result":{"structuredContent":{"message_id":"dispatch","owner_attention":"required"}}}`
	for _, tc := range []struct {
		name, turnID, items string
		want                string
	}{
		{name: "exact", turnID: "turn", items: user + "," + none, want: "dispatch"},
		{name: "missing", turnID: "turn", items: user},
		{name: "further work", turnID: "turn", items: user + "," + none + `,{"type":"commandExecution"}`},
		{name: "conflict", turnID: "turn", items: user + "," + none + "," + required},
		{name: "required", turnID: "turn", items: user + "," + required},
		{name: "wrong dispatch", turnID: "turn", items: user + "," + strings.ReplaceAll(none, `"dispatch"`, `"old"`)},
		{name: "different turn", turnID: "old", items: user + "," + none},
		{name: "ambiguous user input", turnID: "turn", items: user + "," + user + "," + none},
		{name: "unstructured receipt", turnID: "turn", items: user + "," + strings.ReplaceAll(none, "structuredContent", "content")},
		{name: "browser attention", turnID: "turn", items: user + "," + none + `,{"type":"mcpToolCall","server":"lcr_runtime","tool":"request_browser_attention","status":"completed"}`},
		{name: "steered", turnID: "turn", items: user + "," + none},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &appServerSession{threadID: "worker", notify: func() {}}
			s.rpcCallHook = func(_ context.Context, method string, params any) (json.RawMessage, error) {
				switch method {
				case "turn/start":
					return json.RawMessage(`{"turn":{"id":"turn"}}`), nil
				case "turn/steer":
					return json.RawMessage(`{"turnId":"turn"}`), nil
				case "thread/turns/list":
					query := params.(threadTurnsListParams)
					if query.ThreadID != "worker" || query.ItemsView != "full" {
						t.Fatalf("unexpected provider lookup: %+v", query)
					}
					return json.RawMessage(`{"data":[{"id":"` + tc.turnID + `","status":"completed","itemsView":"full","items":[` + tc.items + `,{"type":"agentMessage"}]}]}`), nil
				default:
					t.Fatalf("unexpected RPC: %s", method)
					return nil, nil
				}
			}
			input := launchRequestInitialInput(LaunchRequest{Prompt: "Full director request", InitialInput: Submission{EngineerDispatchMessageID: "dispatch"}})
			if err := s.startTurnWithInput(t.Context(), "worker", input, "", "", "", ""); err != nil {
				t.Fatal(err)
			}
			if tc.name == "steered" {
				if _, err := s.steerTurn(t.Context(), "worker", "turn", Submission{Text: "A human follow-up"}); err != nil {
					t.Fatal(err)
				}
			}
			s.handleNotification("turn/completed", json.RawMessage(`{"threadId":"worker","turn":{"id":"turn","status":"completed"}}`))
			snapshot := s.Snapshot()
			if got := s.ConfirmedEngineerCompletion(t.Context(), snapshot); got != tc.want {
				t.Fatalf("confirmation = %q, want %q; snapshot %s", got, tc.want, snapshot.Status)
			}
		})
	}
}
