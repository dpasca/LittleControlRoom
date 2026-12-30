package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"lcroom/internal/config"
	"lcroom/internal/events"
	"lcroom/internal/ownerboard"
	"lcroom/internal/service"
	"lcroom/internal/store"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"
	"time"
)

// The optional local browser fixture cannot access the live store or personal configuration.
func TestDeskLocalProfile(t *testing.T) {
	st, _, project := reviewFixture(t)
	cfg := config.Default()
	cfg.DataDir = filepath.Dir(project)
	cfg.MobileEnabled = false
	cfg.UserName = "Example"
	id := postReview(t, st, project, ownerboard.Spec{Kind: "decision", Key: "synthetic", Title: "Which introduction should the demo use?", Detail: "Choose the opening for the local demo. The preview stays on this machine.", Questions: []ownerboard.Question{{Text: "Opening scene", Options: []string{"Harbour", "Mountain"}, Recommended: "Harbour"}}})
	postReview(t, st, project, ownerboard.Spec{Kind: "decision", Key: "synthetic-2", Title: "Publish the preview?", Detail: "Synthetic fixture only. No external action will run.", Impact: "post", Blocks: "Example announcement", Questions: []ownerboard.Question{{Text: "Share this version?", Options: []string{"Share", "Keep private"}}}})
	if os.Getenv("LCR_DESK_LOAD") == "1" {
		checkDeskLoad(t, st, cfg, project, filepath.Join(cfg.DataDir, "test.sqlite"))
		return
	}
	running, err := New(service.New(cfg, st, events.NewBus(), nil)).StartDesk(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer running.Close()
	for _, route := range []string{"/api/mobile/dashboard", "/boards", "/markdown.js", "/owner-boards.js", "/owner-desk-sw.js", "/api/owner-cards?inbox=1"} {
		var durations []time.Duration
		count := 1
		if route == "/boards" || route == "/api/owner-cards?inbox=1" {
			count = 30
		}
		for i := 0; i < count; i++ {
			start := time.Now()
			req, _ := http.NewRequest("GET", running.URL()+route, nil)
			req.Header.Set("X-LCR-Board", "1")
			req.Close = i < 15
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_, err = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if route == "/api/mobile/dashboard" {
				if resp.StatusCode != 404 {
					t.Fatal("mobile enabled")
				}
			} else if resp.StatusCode != 200 {
				t.Fatal(route, resp.Status)
			}
			durations = append(durations, time.Since(start))
		}
		if count > 1 {
			sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
			t.Log(route, "p95", durations[28], "max", durations[29])
			if durations[28] > time.Second {
				t.Errorf("%s took %s", route, durations[28])
			}
		}
	}
	if os.Getenv("LCR_SYNTHETIC_DESK") == "1" {
		fmt.Println("Synthetic desk", running.URL()+"/boards#"+id)
		for i := 0; i < 480; i++ {
			card, err := st.OwnerCard(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if card.Answer != nil {
				fmt.Println("Fixture received", card.Answer.Choices, card.Answer.Comment)
				time.Sleep(15 * time.Second)
				return
			}
			time.Sleep(time.Second)
		}
		t.Fatal("no browser answer")
	}
}

// Both callers create the database under a new temporary directory. Leave
// configured observations alone and use a separate unreachable loopback source.
func checkDeskLoad(t *testing.T, st *store.Store, cfg config.AppConfig, project, dbPath string) {
	t.Helper()
	ctx := t.Context()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`INSERT INTO board_watches(id,board_id,project_path,provider,target_session_id,outbox_path,state,created_at,updated_at)
		 VALUES('w','offline',?,'claude_code','fixture','outbox','active',1,1)`,
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<7747)
		 INSERT INTO engineer_messages(id,operation_id,project_path,provider,prompt,state,created_at,updated_at)
		 SELECT 'm'||i,'op'||i,?,'claude_code','fixture','delivered',i,i FROM n`,
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<212)
		 INSERT INTO board_watch_events(watch_id,event_id,item_id,event_created_at,ingested_at,state)
		 SELECT 'w','e'||i,'q'||i,i,i,'reviewed' FROM n WHERE ?<>''`,
	} {
		if _, err = db.ExecContext(ctx, q, project); err != nil {
			t.Fatal(err)
		}
	}
	cfg.OwnerBoards = []config.OwnerBoard{{ID: "offline", Title: "Archive", ProjectPath: project, URL: "http://127.0.0.1:1"}}
	running, err := New(service.New(cfg, st, events.NewBus(), nil)).StartDesk(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer running.Close()
	cards, err := st.OwnerCards(ctx, []string{project})
	cards = slices.DeleteFunc(cards, func(c ownerboard.Entry) bool { return c.State() != "open" })
	if err != nil || len(cards) == 0 {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 4 * time.Second}
	get := func(path string, cold bool) (time.Duration, error) {
		start := time.Now()
		req, err := http.NewRequestWithContext(ctx, "GET", running.URL()+path, nil)
		if err != nil {
			return 0, err
		}
		req.Close = cold
		req.Header.Set("X-LCR-Board", "1")
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return 0, fmt.Errorf("%s %s", path, resp.Status)
		}
		switch path {
		case "/api/owner-boards":
			var inv ownerBoardInventory
			if err = json.NewDecoder(resp.Body).Decode(&inv); err == nil && (len(inv.Boards) != 1 || inv.Boards[0].Availability != "unavailable" || len(inv.Boards[0].Receipts) != 20) {
				err = fmt.Errorf("offline source or receipts missing")
			}
		case "/api/owner-cards?inbox=1":
			var result struct{ Cards []ownerboard.Entry }
			if err = json.NewDecoder(resp.Body).Decode(&result); err == nil && !slices.EqualFunc(cards, result.Cards, func(a, b ownerboard.Entry) bool { return a.ID == b.ID }) {
				err = fmt.Errorf("unexpected inbox IDs")
			}
		default:
			_, err = io.Copy(io.Discard, resp.Body)
		}
		return time.Since(start), err
	}
	for _, cold := range []bool{true, false} {
		for _, route := range []string{"/boards", "/api/owner-cards?inbox=1"} {
			var samples []time.Duration
			for range 30 {
				done := make(chan error, 1)
				go func() { _, err := get("/api/owner-boards", false); done <- err }()
				d, err := get(route, cold)
				if invErr := <-done; err != nil || invErr != nil {
					t.Fatal(route, err, invErr)
				}
				samples = append(samples, d)
			}
			t.Log(route, "new connection", cold, samples)
			slices.Sort(samples)
			t.Log(route, "p95", samples[28], "max", samples[29])
			if samples[28] > time.Second {
				t.Error("desk p95 above one second")
			}
		}
	}
	if os.Getenv("LCR_SYNTHETIC_DESK") == "1" {
		fmt.Println("Synthetic load desk", running.URL()+"/boards#"+cards[0].ID)
		for range 360 {
			c, err := st.OwnerCard(ctx, cards[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			if c.Answer != nil {
				t.Log("Synthetic answer received", c.Answer.Choices)
				return
			}
			time.Sleep(time.Second)
		}
		t.Fatal("no browser answer")
	}
}
