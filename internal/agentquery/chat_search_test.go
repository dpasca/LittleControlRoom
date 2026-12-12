package agentquery

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"lcroom/internal/model"
)

type fakeChatSearchReader struct {
	*fakeReader
	requests []model.ChatSearchRequest
}

func (r *fakeChatSearchReader) SearchChats(_ context.Context, req model.ChatSearchRequest) (model.ChatSearchResponse, error) {
	r.requests = append(r.requests, req)
	return model.ChatSearchResponse{
		Query: req.Query,
		Terms: []string{"meshy"},
		Hits: []model.ChatSearchHit{{
			ProjectPath: "/repos/mech", ProjectName: "mech", Source: model.SessionSourceClaudeCode,
			SessionID: "claude_code:ad4f075d", RawSessionID: "ad4f075d", SessionFormat: "claude_code",
			Role: "user", At: time.Unix(100, 0), Snippet: "offer from Meshy", SessionMatchCount: 3,
		}},
		Index: model.ChatSearchIndexStatus{KnownSessions: 4, IndexedSessions: 4},
	}, nil
}

func TestExecutorChatSearchAppliesDisclosureAndScope(t *testing.T) {
	origin := "/repos/pa"
	reader := &fakeChatSearchReader{fakeReader: newFakeReader([]model.ProjectSummary{{Path: origin, Name: "pa", InScope: true}})}
	now := time.Unix(1_000_000, 0)

	projectScoped, err := NewExecutor(Options{Reader: reader, OriginProjectPath: origin, Scope: ScopeProject, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projectScoped.Execute(context.Background(), QueryPortfolioChatSearch, json.RawMessage(`{"query":"meshy"}`)); err == nil || !strings.Contains(err.Error(), "portfolio scope") {
		t.Fatalf("project-scoped chat search error = %v", err)
	}

	embedded, err := NewExecutor(Options{Reader: reader, OriginProjectPath: origin, Scope: ScopePortfolio, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	result, err := embedded.Execute(context.Background(), QueryPortfolioChatSearch, json.RawMessage(`{"query":"meshy"}`))
	if err != nil {
		t.Fatal(err)
	}
	req := reader.requests[len(reader.requests)-1]
	if !req.HidePrivate || req.PrivateExceptionPath != origin || !req.ActiveSince.Equal(now.AddDate(0, 0, -14)) || req.PerSessionLimit != 3 {
		t.Fatalf("embedded request = %+v", req)
	}
	hits := result["hits"].([]map[string]any)
	if len(hits) != 1 || hits[0]["session_id"] != "ad4f075d" || hits[0]["provider"] != model.SessionSourceClaudeCode || hits[0]["project_path"] != "/repos/mech" || result["privacy_filter"] != "private_categories_hidden_except_origin_project" {
		t.Fatalf("result = %#v", result)
	}

	host, err := NewExecutor(Options{Reader: reader, Scope: ScopePortfolio, Disclosure: DisclosureHost, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := host.Execute(context.Background(), QueryPortfolioChatSearch, json.RawMessage(`{"query":"meshy","days":0,"limit":5}`)); err != nil {
		t.Fatal(err)
	}
	req = reader.requests[len(reader.requests)-1]
	if req.HidePrivate || !req.ActiveSince.IsZero() || req.Limit != 5 {
		t.Fatalf("host request = %+v", req)
	}

	hidden, err := NewExecutor(Options{Reader: reader, Scope: ScopePortfolio, Disclosure: DisclosureHidePrivate})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hidden.Execute(context.Background(), QueryPortfolioChatSearch, json.RawMessage(`{"query":"meshy"}`)); err != nil {
		t.Fatal(err)
	}
	if req = reader.requests[len(reader.requests)-1]; !req.HidePrivate || req.PrivateExceptionPath != "" {
		t.Fatalf("privacy-mode request = %+v", req)
	}
	for _, bad := range []string{`{}`, `{"query":"x","days":-1}`, `{"query":"x","unknown":1}`} {
		if _, err := host.Execute(context.Background(), QueryPortfolioChatSearch, json.RawMessage(bad)); err == nil {
			t.Fatalf("arguments %s accepted", bad)
		}
	}

	plain, err := NewExecutor(Options{Reader: reader.fakeReader, Scope: ScopePortfolio, Disclosure: DisclosureHost})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plain.Execute(context.Background(), QueryPortfolioChatSearch, json.RawMessage(`{"query":"meshy"}`)); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("reader without index error = %v", err)
	}
}
