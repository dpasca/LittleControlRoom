package server

import (
	"fmt"
	"io"
	"lcroom/internal/config"
	"lcroom/internal/events"
	"lcroom/internal/ownerboard"
	"lcroom/internal/service"
	"net/http"
	"os"
	"path/filepath"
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
	svc := service.New(cfg, st, events.NewBus(), nil)
	running, err := New(svc).StartDesk(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer running.Close()
	id := postReview(t, st, project, ownerboard.Spec{Kind: "decision", Key: "synthetic", Title: "Which introduction should the demo use?", Detail: "Choose the opening for the local demo. The preview stays on this machine.", Questions: []ownerboard.Question{{Text: "Opening scene", Options: []string{"Harbour", "Mountain"}, Recommended: "Harbour"}}})
	postReview(t, st, project, ownerboard.Spec{Kind: "decision", Key: "synthetic-2", Title: "Publish the preview?", Detail: "Synthetic fixture only. No external action will run.", Impact: "post", Blocks: "Example announcement", Questions: []ownerboard.Question{{Text: "Share this version?", Options: []string{"Share", "Keep private"}}}})
	for _, route := range []string{"/api/mobile/dashboard", "/boards", "/owner-boards.js", "/owner-desk-sw.js", "/api/owner-cards?inbox=1"} {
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
