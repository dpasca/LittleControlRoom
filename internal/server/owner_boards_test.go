package server

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/config"
	"lcroom/internal/control"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/service"
	"lcroom/internal/store"
)

func TestOwnerBoardsTrackLegacyCardsHandoffAndOfflineReceipts(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	projectPath := filepath.Join(dir, "project")
	dbPath := filepath.Join(dir, "boards.sqlite")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	project := model.ProjectState{
		Path: projectPath, Name: "Game", InScope: true, UpdatedAt: time.Now(),
		Sessions: []model.SessionEvidence{{
			SessionID: "new-director", ProjectPath: projectPath, Source: model.SessionSourceCodex,
			StartedAt: time.Now(), LastEventAt: time.Now(),
		}},
	}
	if err := db.UpsertProjectState(ctx, project); err != nil {
		t.Fatal(err)
	}

	acceptance := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("board received %s", r.Method)
		}
		switch r.URL.Path {
		case "/":
			_, _ = io.WriteString(w, `<h2>Ready for you to check</h2>
				<div class=item id=CHECK-1 data-id=CHECK-1><h3><span class=id>CHECK-1</span>Take a test flight</h3></div>
				<h2>Needs you</h2>
				<div class=item id=DEC-1 data-id=DEC-1><h3>Choose a name &lt;unsafe&gt;</h3></div>
				<div class=item id=DEC-2 data-id=DEC-2><h3>Pick media</h3></div>
				<h2>Being worked on</h2>
				<div class=item id=WORK-1 data-id=WORK-1><h3>Pending unrelated work</h3></div>`)
		case "/api/state":
			_, _ = io.WriteString(w, `{"items":{"CHECK-1":{"note":"private draft"},"DEC-2":{"choice":"A","note":"private answer"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(acceptance.Close)

	cfg := config.Default()
	cfg.DataDir = dir
	cfg.OwnerBoards = []config.OwnerBoard{{
		ID: "game", Title: "Game board", ProjectPath: projectPath,
		URL: acceptance.URL + "/", LegacyAcceptance: true,
	}}
	watch, _, err := db.RegisterBoardWatch(ctx, control.BoardWatch{
		BoardID: "game", ProjectPath: projectPath, Provider: control.ProviderClaudeCode,
		TargetSessionID: "old-director", OutboxPath: filepath.Join(projectPath, "reviews.jsonl"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordEngineerSessionSuccession(ctx, store.EngineerSessionSuccession{
		ProjectPath: projectPath, Provider: model.SessionSourceClaudeCode, SessionID: "old-director",
		SuccessorProvider: model.SessionSourceCodex, SuccessorSessionKey: "launch", Reason: "handoff",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CompleteEngineerSessionSuccessions(ctx, projectPath, model.SessionSourceCodex, "launch", "new-director"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := db.IngestBoardWatchBatch(ctx, store.BoardWatchIngest{
		WatchID: watch.ID, NewOffset: 1, Now: now, Events: []control.BoardReviewEvent{{
			Kind: control.BoardReviewRequested, EventID: "click-1", BoardID: "game", ItemID: "DEC-2",
			CreatedAt: now.Add(-25 * time.Hour),
		}},
	}); err != nil {
		t.Fatal(err)
	}

	read := func(handler http.Handler, endpoint string, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, endpoint, nil)
		request.RemoteAddr = "127.0.0.1:40001"
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != wantStatus {
			t.Fatalf("%s returned %d, want %d: %s", endpoint, response.Code, wantStatus, response.Body)
		}
		return response
	}
	inventory := func(handler http.Handler) []service.OwnerBoardStatus {
		t.Helper()
		response := read(handler, "/api/owner-boards", http.StatusOK)
		if strings.Contains(response.Body.String(), "private") {
			t.Fatalf("board endpoint exposed a saved note: %s", response.Body)
		}
		var result ownerBoardInventory
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Boards
	}

	handler := New(service.New(cfg, db, events.NewBus(), nil)).Handler(ctx)
	got := inventory(handler)
	if len(got) != 1 {
		t.Fatalf("expected one board, got %#v", got)
	}
	board := got[0]
	if board.Availability != "online" || len(board.OpenCards) != 2 ||
		board.OpenCards[0].ID != "CHECK-1" || board.OpenCards[1].ID != "DEC-1" {
		t.Fatalf("board's open cards did not match the acceptance page: %#v", board)
	}
	if board.Director.Provider != model.SessionSourceCodex || board.Director.SessionID != "new-director" {
		t.Fatalf("director did not follow the handoff: %#v", board.Director)
	}
	if len(board.Receipts) != 1 || board.Receipts[0].Review != "awaiting_review" || board.Receipts[0].Delivery != "expired" {
		t.Fatalf("an expired wake should still show a pending review: %#v", board.Receipts)
	}
	page := read(handler, "/boards", http.StatusOK).Body.String()
	if !strings.Contains(page, "Choose a name &lt;unsafe&gt;") || !strings.Contains(page, "Notification expired") {
		t.Fatalf("page did not render the same board safely: %s", page)
	}

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/owner-boards", nil))
	if response.Code != http.StatusForbidden {
		t.Fatalf("board endpoint exposed local data to a LAN request: %d", response.Code)
	}
	acceptance.Close()
	reopen, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopen.Close() })
	if _, err := reopen.ExecContext(ctx, "UPDATE owner_board_observations SET last_checked_at = ?", now.Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	restarted := New(service.New(cfg, db, events.NewBus(), nil)).Handler(ctx)
	offline := inventory(restarted)[0]
	if offline.Availability != "unavailable" || !offline.LastSeenAt.Equal(board.LastSeenAt) ||
		len(offline.OpenCards) != len(board.OpenCards) || len(offline.Receipts) != 1 {
		t.Fatalf("offline board did not preserve the last reading and receipts: %#v", offline)
	}
	if _, err := db.IngestBoardWatchBatch(ctx, store.BoardWatchIngest{
		WatchID: watch.ID, ExpectedOffset: 1, NewOffset: 2, Events: []control.BoardReviewEvent{{
			Kind: control.BoardReviewResolved, EventID: "resolution-1", BoardID: "game",
			TargetEventID: "click-1", CreatedAt: time.Now(),
		}},
	}); err != nil {
		t.Fatal(err)
	}
	reviewed := inventory(restarted)[0].Receipts
	if len(reviewed) != 1 || reviewed[0].Review != "reviewed" || reviewed[0].Delivery != "expired" {
		t.Fatalf("a late review should settle the request and preserve the expired notification: %#v", reviewed)
	}

	category, err := db.CreateProjectCategory(ctx, "Private")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetProjectCategoryPrivate(ctx, category.Name, true); err != nil {
		t.Fatal(err)
	}
	if err := db.SetResourceCategory(ctx, model.CategoryResourceProject, projectPath, category.ID); err != nil {
		t.Fatal(err)
	}
	cfg.PrivacyMode = true
	private := New(service.New(cfg, db, events.NewBus(), nil)).Handler(ctx)
	if got := inventory(private); len(got) != 0 {
		t.Fatalf("privacy mode exposed an owner board: %#v", got)
	}
}
