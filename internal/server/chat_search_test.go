package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lcroom/internal/config"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/service"
	"lcroom/internal/store"
)

func TestMobileChatSearchAppliesPrivacyAndAuth(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().Truncate(time.Second)
	for _, name := range []string{"public", "secret"} {
		file := filepath.Join(dir, name+".jsonl")
		line, _ := json.Marshal(map[string]any{
			"type":      "user",
			"message":   map[string]any{"role": "user", "content": "Is anyone handling the Meshy offer in " + name + "?"},
			"timestamp": now.UTC().Format(time.RFC3339),
		})
		if err := os.WriteFile(file, append(line, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		path := "/repos/" + name
		if err := st.UpsertProjectState(ctx, model.ProjectState{
			Path: path, Name: name, Status: model.StatusIdle, InScope: true, PresentOnDisk: true, UpdatedAt: now,
			Sessions: []model.SessionEvidence{{
				Source: model.SessionSourceClaudeCode, SessionID: "claude_code:" + name, RawSessionID: name + "-session",
				ProjectPath: path, DetectedProjectPath: path, SessionFile: file, Format: "claude_code", LastEventAt: now,
			}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	category, err := st.CreateProjectCategory(ctx, "Private")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProjectCategoryPrivate(ctx, "Private", true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetResourceCategory(ctx, model.CategoryResourceProject, "/repos/secret", category.ID); err != nil {
		t.Fatal(err)
	}

	search := func(cfg config.AppConfig, query string) (int, chatSearchPayload) {
		t.Helper()
		handler := New(service.New(cfg, st, events.NewBus(), nil)).Handler(ctx)
		request := httptest.NewRequest(http.MethodGet, "/api/mobile/search?"+query, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		var payload chatSearchPayload
		if response.Code == http.StatusOK {
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode: %v: %s", err, response.Body.String())
			}
		}
		return response.Code, payload
	}
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.ExcludeProjectPatterns = nil
	cfg.PrivacyMode = false

	code, payload := search(cfg, "q=meshy")
	if code != http.StatusOK || len(payload.Results) != 2 || payload.Days != model.DefaultChatSearchWindowDays || payload.PrivacyFilter != "private_categories_included" {
		t.Fatalf("search = %d %+v", code, payload)
	}
	first := payload.Results[0]
	if first.Provider != model.SessionSourceClaudeCode || first.SessionID == "" || first.Snippet == "" || len(first.SnippetParts) == 0 || first.At.IsZero() || payload.Index.KnownSessions != 2 {
		t.Fatalf("result = %+v index = %+v", first, payload.Index)
	}

	cfg.PrivacyMode = true
	if code, payload = search(cfg, "q=MESHY&days=all"); code != http.StatusOK || len(payload.Results) != 1 || payload.Results[0].ProjectPath != "/repos/public" || payload.PrivacyFilter != "private_categories_hidden" {
		t.Fatalf("privacy search = %d %+v", code, payload)
	}
	cfg.PrivacyMode = false
	cfg.ExcludeProjectPatterns = []string{"pub*"}
	if code, payload = search(cfg, "q=meshy"); code != http.StatusOK || len(payload.Results) != 1 || payload.Results[0].ProjectPath != "/repos/secret" {
		t.Fatalf("excluded project search = %d %+v", code, payload)
	}
	for _, bad := range []string{"", "q=meshy&days=-1", "q=meshy&limit=0", "q=meshy&per_session=99"} {
		if code, _ := search(cfg, bad); code != http.StatusBadRequest {
			t.Fatalf("query %q status = %d; want 400", bad, code)
		}
	}

	handler := New(service.New(cfg, st, events.NewBus(), nil)).Handler(ctx)
	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/api/mobile/search?q=meshy", nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d", post.Code)
	}

	auth, err := newMobileAuth(t.TempDir(), mobileAuthOptions{Random: bytes.NewReader(bytes.Repeat([]byte{1}, 128))})
	if err != nil {
		t.Fatal(err)
	}
	protected := New(service.New(cfg, st, events.NewBus(), nil)).WithMobileAuth(auth).Handler(ctx)
	remote := httptest.NewRequest(http.MethodGet, "http://lcr.test/api/mobile/search?q=meshy", nil)
	remote.RemoteAddr = "192.0.2.10:1234"
	response := httptest.NewRecorder()
	protected.ServeHTTP(response, remote)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unpaired remote search status = %d; want 401", response.Code)
	}
}
