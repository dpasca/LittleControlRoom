package codexapp

import (
	"context"
	"encoding/json"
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
		"callback": {Sender: "Worker", Status: model.EngineerActivityReadyForReview},
	}}
	s.mergeResumedThreadItemsLocked(thread)
	got := s.Snapshot()
	if len(got.Entries) != 2 || got.Entries[0].Activity.Label() == "" || got.Entries[1].Activity.Label() != "" {
		t.Fatalf("replayed callback and human text: %+v", got.Entries)
	}
}
