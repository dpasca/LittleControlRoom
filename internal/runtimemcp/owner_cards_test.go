package runtimemcp

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/agentquery"
	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
	"lcroom/internal/projectrun"
	"lcroom/internal/store"
)

func TestOwnerCardMCPHandoff(t *testing.T) {
	ctx := t.Context()
	path := t.TempDir()
	db := filepath.Join(path, "fixture.sqlite")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { st.Close() }()
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: path, Name: "studio", InScope: true, PresentOnDisk: true, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	session := func(provider model.SessionSource, key, id string) *Server {
		t.Helper()
		if err := st.BindEngineerSession(ctx, path, provider, key, id); err != nil {
			t.Fatal(err)
		}
		s, err := New(Options{ProjectPath: path, Provider: string(provider), SessionKey: key, Store: st, Manager: projectrun.NewManager(), QueryScope: agentquery.ScopePortfolio, ControlScope: control.AuthorityScopePortfolio})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.manager.CloseAll() })
		if tools := mustJSON(t, s.tools()); !strings.Contains(tools, "owner_card") || !strings.Contains(tools, `"reply"`) || !strings.Contains(tools, "reply=true") {
			t.Fatal("missing owner_card")
		}
		return s
	}
	orig := session(model.SessionSourceClaudeCode, "key", "old")
	const post = `{"action":"post","card":{"key":"clip-v1","kind":"review","title":"Rough cut","detail":"Please comment"}}`
	result := callRuntimeToolForMap(t, orig, "owner_card", post)
	id := result["id"].(string)
	get := fmt.Sprintf(`{"action":"get","id":%q}`, id)
	if _, err := st.ManageOwnerCard(ctx, path, model.SessionSourceClaudeCode, "unbound", ownerboard.Request{Action: "get", ID: id}, true); err == nil {
		t.Fatal("unbound read")
	}
	for _, key := range []string{"other", "key"} {
		if key == "other" {
			session(model.SessionSourceClaudeCode, key, "another")
		}
		if _, err := st.ManageOwnerCard(ctx, path, model.SessionSourceClaudeCode, key, ownerboard.Request{Action: "post", Card: &ownerboard.Spec{Key: "clip-v1", Kind: "review", Title: "Changed", Detail: "Please comment"}}, true); err == nil {
			t.Fatal("key reuse")
		}
	}
	if _, err = st.RecordEngineerSessionSuccession(ctx, store.EngineerSessionSuccession{ProjectPath: path, Provider: model.SessionSourceClaudeCode, SessionID: "old", SessionKey: "key", SuccessorProvider: model.SessionSourceCodex, SuccessorSessionKey: "next", Reason: "handoff"}); err != nil {
		t.Fatal(err)
	}
	if err := st.AnswerOwnerCard(ctx, id, ownerboard.Answer{Comment: "Hold until verified"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	st = reopened
	if _, err := st.CompleteEngineerSessionSuccessions(ctx, path, model.SessionSourceCodex, "next", "new"); err != nil {
		t.Fatal(err)
	}
	next := session(model.SessionSourceCodex, "next", "new")
	messages, err := st.ListQueuedEngineerMessages(ctx, 3)
	if err != nil || len(messages) != 1 || messages[0].TargetSessionID != "new" || messages[0].Provider != control.ProviderCodex {
		t.Fatalf("%+v %v", messages, err)
	}
	for _, key := range []string{"other", "key"} {
		if _, err := st.ManageOwnerCard(ctx, path, model.SessionSourceClaudeCode, key, ownerboard.Request{Action: "get", ID: id}, true); err == nil {
			t.Fatal("reply disclosed")
		}
	}
	reply := callRuntimeToolForMap(t, next, "owner_card", get)
	if reply["state"] != "answered" || !strings.Contains(mustJSON(t, reply), "Hold until verified") {
		t.Fatal(reply)
	}
	closed := callRuntimeToolForMap(t, next, "owner_card", fmt.Sprintf(`{"action":"close","id":%q,"outcome":"Waiting for verification","reply":true}`, id))
	if closed["state"] != "closed" || closed["reply"] != true {
		t.Fatal(closed)
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	cards, err := st.DeskOwnerCards(ctx, []string{path})
	if err != nil || len(cards) != 1 || !cards[0].UnreadReply || cards[0].ID != id || cards[0].State() != "closed" {
		t.Fatal(cards, err)
	}
	if err := st.MarkOwnerReplySeen(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	cards, err = st.DeskOwnerCards(ctx, []string{path})
	if err != nil || len(cards) != 0 {
		t.Fatal(cards, err)
	}
	saved, err := st.OwnerCard(ctx, id)
	if err != nil || !saved.Reply || saved.UnreadReply || saved.Outcome != "Waiting for verification" || saved.Answer.Comment != "Hold until verified" {
		t.Fatal(saved, err)
	}
}
