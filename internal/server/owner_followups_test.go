package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
	"lcroom/internal/projectbrief"
)

func TestDeskFollowupVisibility(t *testing.T) {
	st, h, p := reviewFixture(t)
	id := postReview(t, st, p, ownerboard.Spec{Key: "sample", Kind: "review", Title: "Footage", Detail: "Review"})
	writer := projectbrief.Writer{Store: st, CheckoutPath: p, Provider: model.SessionSourceClaudeCode, SessionKey: "caller"}
	brief := model.ProjectBriefText{Goal: "Review", Now: "Ready", Next: "Wait", Needs: &model.ProjectBriefNeeds{Question: "Feedback?", Options: []string{"Yes", "No"}, Recommendation: "Yes", Default: "Wait", OwnerCardID: id}}
	if _, err := writer.Record(t.Context(), brief); err != nil {
		t.Fatal(err)
	}
	brief.Needs.BoardItem = &model.BoardItemRef{BoardID: "demo", ItemID: "item", ViewRevision: "v1"}
	if _, err := writer.Record(t.Context(), brief); err == nil {
		t.Fatal("conflicting destinations")
	}
	var calls atomic.Int32
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.RequestURI() != "/api/owner-followups" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected request")
		}
		writeJSON(w, map[string]any{"version": 1, "complete": true, "as_of": time.Now(), "items": []ownerboard.Followup{
			{ID: "one", Project: p, Title: "Try the drive", URL: "/#today"}, {ID: "two", Project: "/hidden", Title: "Secret", URL: "/#today"},
		}})
	}))
	defer feed.Close()
	get := func() string {
		r := httptest.NewRequest("GET", "http://localhost:7777/api/owner-cards?desk=1", nil)
		r.RemoteAddr = "127.0.0.1:5432"
		r.Header.Set("Cookie", "private=value")
		r.Header.Set("X-LCR-Board", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	if s := get(); strings.Contains(s, "followups") || !strings.Contains(s, `"desk_links"`) || strings.Contains(s, `"director"`) {
		t.Fatal(s)
	}
	path := filepath.Join(filepath.Dir(p), "owner-desk-source.json")
	cfg, _ := json.Marshal(map[string]string{"project_path": p, "url": feed.URL})
	if err := os.WriteFile(path, cfg, 0600); err != nil {
		t.Fatal(err)
	}
	if s := get(); !strings.Contains(s, "Try the drive") || !strings.Contains(s, feed.URL+"/#today") || strings.Contains(s, "Secret") {
		t.Fatal(s)
	}
	if err := st.UpsertProjectState(t.Context(), model.ProjectState{Path: p, Name: "studio", InScope: false, PresentOnDisk: true, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if s := get(); strings.Contains(s, "followups") || strings.Contains(s, id) || calls.Load() != 1 {
		t.Fatal(s, calls.Load())
	}
}

func TestDeskFollowupContract(t *testing.T) {
	for _, name := range []string{"valid", "stale", "future", "incomplete", "redirect", "bad target", "conflict", "missing items"} {
		t.Run(name, func(t *testing.T) {
			feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/owner-followups" {
					t.Error("followed redirect")
				}
				asOf := time.Now()
				items := []ownerboard.Followup{{ID: "a", Title: "Open", Project: "/one", URL: "/#today"}}
				switch name {
				case "redirect":
					http.Redirect(w, r, "/other", 302)
					return
				case "future":
					asOf = asOf.Add(time.Hour)
				case "stale":
					asOf = asOf.Add(-time.Hour)
				case "bad target":
					items[0].URL = "//elsewhere"
				case "conflict":
					items = append(items, items[0])
				case "missing items":
					items = nil
				}
				writeJSON(w, map[string]any{"version": 1, "complete": name != "incomplete", "as_of": asOf, "items": items})
			}))
			defer feed.Close()
			got := ownerboard.ReadFollowups(t.Context(), feed.URL, map[string]bool{"/one": true})
			if (got.State == "current") != (name == "valid") || (len(got.Items) > 0) != (name == "valid" || name == "incomplete") {
				t.Fatal(got)
			}
		})
	}
	for _, origin := range []string{"http://remote:8770", "http://127.0.0.1", "http://user@127.0.0.1:80", "http://127.0.0.1:8770/path"} {
		if got := ownerboard.ReadFollowups(t.Context(), origin, nil); got.State != "invalid" || got.URL != "" {
			t.Fatal(got)
		}
	}
}

func TestDeskFollowupFreshScopeMayTakeLongerThanBoard(t *testing.T) {
	if testing.Short() {
		t.Skip("slow adapter")
	}
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2250 * time.Millisecond)
		writeJSON(w, map[string]any{"version": 1, "complete": true, "as_of": time.Now(), "items": []ownerboard.Followup{}})
	}))
	defer feed.Close()
	if got := ownerboard.ReadFollowups(t.Context(), feed.URL, nil); got.State != "current" {
		t.Fatal(got)
	}
}
