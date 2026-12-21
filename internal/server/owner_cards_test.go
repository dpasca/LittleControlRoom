package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/config"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
	"lcroom/internal/projectbrief"
	"lcroom/internal/service"
	"lcroom/internal/store"
)

func reviewFixture(t *testing.T) (*store.Store, http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.PrivacyMode = true
	cfg.DataDir = dir
	cfg.DBPath = filepath.Join(dir, "test.sqlite")
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	project := filepath.Join(dir, "studio")
	if err = os.MkdirAll(filepath.Join(project, "out/review"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err = st.UpsertProjectState(ctx, model.ProjectState{Path: project, Name: "studio", InScope: true, PresentOnDisk: true, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err = st.BindEngineerSession(ctx, project, model.SessionSourceClaudeCode, "caller", "director"); err != nil {
		t.Fatal(err)
	}
	return st, New(service.New(cfg, st, events.NewBus(), nil)).Handler(ctx), project
}

func postReview(t *testing.T, st *store.Store, project string, spec ownerboard.Spec) string {
	t.Helper()
	res, err := st.ManageOwnerCard(t.Context(), project, model.SessionSourceClaudeCode, "caller", ownerboard.Request{Action: "post", Card: &spec}, true)
	if err != nil {
		t.Fatal(err)
	}
	return res["id"].(string)
}

func TestOwnerCardDesk(t *testing.T) {
	st, h, p := reviewFixture(t)
	ctx := t.Context()
	asset := filepath.Join(p, "out/review/text.md")
	if err := os.WriteFile(asset, []byte("original document"), 0600); err != nil {
		t.Fatal(err)
	}
	spec := ownerboard.Spec{Key: "preview-v1", Title: "Review the edit", Kind: "decision", Detail: "Test only", Questions: []ownerboard.Question{
		{Text: "Ready?", Options: []string{"Yes", "Revise"}}, {Text: "Version?", Options: []string{"A", "B"}, Recommended: "B"},
	}, Attachments: []ownerboard.Attachment{{Path: "out/review/text.md", Caption: "Document"}}}
	id := postReview(t, st, p, spec)
	if repeat := postReview(t, st, p, spec); id != repeat {
		t.Fatal("duplicate")
	}
	const base = "http://127.0.0.1:7777"
	const answer = `{"choices":["Yes","B"],"comment":"Only after device checks"}`
	url := "/api/owner-cards/" + id
	request := func(path, body, origin string, code int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, base+path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:3000"
		req.Header.Set("Origin", origin)
		req.Header.Set("X-LCR-Board", "1")
		req.Header.Set("Content-Type", "application/json")
		if strings.Contains(path, "/media/") {
			req.Header.Set("Range", "bytes=1-4")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%s got %d want %d %s", path, w.Code, code, w.Body.String())
		}
		return w.Body.String()
	}
	for _, bad := range []string{"", "http://localhost:8888", "https://127.0.0.1:7777"} {
		request(url+"/answer", answer, bad, 403)
	}
	for _, body := range []string{`{"choices":["Yes"]}`, `{"choices":["No","B"]}`, `{"choices":["Yes","A"],"project_path":"fake"}`, answer + "{}"} {
		request(url+"/answer", body, base, 400)
	}
	if got := request(url+"/media/0", "", base, 206); got != "rigi" {
		t.Fatalf("range: %q", got)
	}
	request(url+"/media/1", "", base, 404)
	if err := os.WriteFile(asset, []byte("other document"), 0600); err != nil {
		t.Fatal(err)
	}
	request(url+"/media/0", "", base, 409)
	request(url+"/answer", answer, base, 409)
	if err := os.WriteFile(asset, []byte("original document"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		request(url+"/answer", answer, base, 200)
	}
	request(url+"/answer", strings.Replace(answer, "Yes", "Revise", 1), base, 409)
	msgs, err := st.ListQueuedEngineerMessages(ctx, 10)
	if err != nil || len(msgs) != 1 || msgs[0].TargetSessionID != "director" || !strings.Contains(msgs[0].Prompt, id) || strings.Contains(msgs[0].Prompt, "device checks") {
		t.Fatalf("queued %+v %v", msgs, err)
	}
	if got := request("/api/owner-boards", "", base, 200); !strings.Contains(got, id) || strings.Contains(got, "device checks") || strings.Contains(got, "text.md") {
		t.Fatal(got)
	}
	if got := request("/api/owner-cards", "", base, 200); !strings.Contains(got, "device checks") {
		t.Fatal(got)
	}
	cat, err := st.CreateProjectCategory(ctx, "Hidden")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.SetProjectCategoryPrivate(ctx, cat.Name, true); err != nil {
		t.Fatal(err)
	}
	if err = st.SetResourceCategory(ctx, model.CategoryResourceProject, p, cat.ID); err != nil {
		t.Fatal(err)
	}
	if got := request("/api/owner-cards", "", base, 200); strings.Contains(got, id) {
		t.Fatal("leaked hidden card")
	}
	request(url+"/media/0", "", base, 404)
	request(url+"/answer", answer, base, 404)
}

func TestOwnerCardHostGuard(t *testing.T) {
	_, h, _ := reviewFixture(t)
	for _, v := range []struct{ addr, host, site string }{
		{"192.168.0.2:456", "127.0.0.1:7777", "same-origin"},
		{"127.0.0.1:456", "unrelated.test:7777", "same-origin"},
		{"127.0.0.1:456", "127.0.0.1:7777", "cross-site"},
	} {
		r := httptest.NewRequest("GET", "http://"+v.host+"/api/owner-cards", nil)
		r.Header.Set("Sec-Fetch-Site", v.site)
		r.Header.Set("X-LCR-Board", "1")
		r.RemoteAddr = v.addr
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal(v, w.Code)
		}
	}
}

func TestOwnerCardReviewAndUpcoming(t *testing.T) {
	st, _, p := reviewFixture(t)
	id := postReview(t, st, p, ownerboard.Spec{Key: "cut", Title: "First cut", Kind: "review", Detail: "Leave a note"})
	other := t.TempDir()
	if err := st.UpsertProjectState(t.Context(), model.ProjectState{Path: other, Name: "calendar", PresentOnDisk: true, InScope: true, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := st.BindEngineerSession(t.Context(), other, model.SessionSourceClaudeCode, "caller", "manager"); err != nil {
		t.Fatal(err)
	}
	upcoming := postReview(t, st, other, ownerboard.Spec{Key: "post", Title: "Scheduled preview", Kind: "upcoming", Detail: "Awaiting footage", Due: "2027-01-22T09:00:00+09:00", DependsOn: id})
	ctx := t.Context()
	if err := st.AnswerOwnerCard(ctx, upcoming, ownerboard.Answer{Comment: "test"}); err == nil {
		t.Fatal("answered informational card")
	}
	if err := st.AnswerOwnerCard(ctx, id, ownerboard.Answer{}); err == nil {
		t.Fatal("empty comment accepted")
	}
	if err := st.AnswerOwnerCard(ctx, id, ownerboard.Answer{Comment: "Longer outro"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ManageOwnerCard(ctx, other, model.SessionSourceClaudeCode, "caller", ownerboard.Request{Action: "get", ID: id}, true); err == nil {
		t.Fatal("manager could read director response")
	}
	if res, err := st.ManageOwnerCard(ctx, other, model.SessionSourceClaudeCode, "caller", ownerboard.Request{Action: "get", ID: upcoming}, false); err != nil || res["dependency_state"] != nil {
		t.Fatal("dependency revealed outside portfolio scope")
	}
	out, err := st.ManageOwnerCard(ctx, other, model.SessionSourceClaudeCode, "caller", ownerboard.Request{Action: "get", ID: upcoming}, true)
	data, _ := json.Marshal(out)
	if err != nil || out["dependency_state"] != "answered" || strings.Contains(string(data), "Longer outro") {
		t.Fatal(string(data), err)
	}
}

func TestOwnerCardWithdrawAndRetry(t *testing.T) {
	st, _, p := reviewFixture(t)
	id := postReview(t, st, p, ownerboard.Spec{Key: "preview", Kind: "review", Title: "Edit", Detail: "Check this version"})
	ctx := t.Context()
	manage := func(action, outcome string) error {
		_, err := st.ManageOwnerCard(ctx, p, model.SessionSourceClaudeCode, "caller", ownerboard.Request{Action: action, ID: id, Outcome: outcome}, true)
		return err
	}
	if manage("close", "Approved") == nil {
		t.Fatal("closed unanswered review")
	}
	for i := 0; i < 2; i++ {
		if err := manage("withdraw", "Replaced"); err != nil {
			t.Fatal(err)
		}
	}
	if manage("withdraw", "Different") == nil {
		t.Fatal("changed outcome")
	}
	if err := st.AnswerOwnerCard(ctx, id, ownerboard.Answer{Comment: "Too late"}); err == nil {
		t.Fatal("accepted stale reply")
	}
	if msgs, err := st.ListQueuedEngineerMessages(ctx, 1); err != nil || len(msgs) != 0 {
		t.Fatal(msgs, err)
	}
}

func TestOwnerCardFeedbackIsNotAnAnswer(t *testing.T) {
	st, h, p := reviewFixture(t)
	ctx := t.Context()
	id := postReview(t, st, p, ownerboard.Spec{Key: "cut-v2", Title: "Use this clip?", Kind: "decision", Detail: "Watch", Blocks: "Friday post", Impact: "post", Questions: []ownerboard.Question{{Text: "Schedule?", Options: []string{"Accept", "Reject"}}}})
	submit := func(action, body string, want int) {
		t.Helper()
		const origin = "http://127.0.0.1:7777"
		r := httptest.NewRequest("POST", origin+"/api/owner-cards/"+id+"/"+action, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:3124"
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-LCR-Board", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got %d, want %d: %s", w.Code, want, w.Body.String())
		}
	}
	submit("comment", `{"sequence":1,"comment":"Yes","choices":["Accept"]}`, 400)
	for i := 0; i < 2; i++ {
		submit("comment", `{"sequence":1,"comment":"Yes, but fix the ending"}`, 200)
	}
	submit("comment", `{"sequence":1,"comment":"different"}`, 409)
	submit("comment", `{"sequence":3,"comment":"gap"}`, 409)
	submit("answer", `{"choices":["Accept"]}`, 409)
	c, err := st.OwnerCard(ctx, id)
	if err != nil || c.State() != "open" || len(c.Notes) != 1 || c.Notes[0].Delivery != "queued" || c.Answer != nil {
		t.Fatal(c, err)
	}
	out, err := st.ManageOwnerCard(ctx, p, model.SessionSourceClaudeCode, "caller", ownerboard.Request{Action: "get", ID: id}, true)
	if err != nil || out["card"].(ownerboard.Entry).Notes[0].Comment != "Yes, but fix the ending" {
		t.Fatal(out, err)
	}
	submit("answer", `{"notes_seen":1,"choices":["Reject"],"comment":"Wait for new cut"}`, 200)
	submit("comment", `{"sequence":2,"comment":"late"}`, 409)
	msgs, err := st.ListQueuedEngineerMessages(ctx, 6)
	if err != nil || len(msgs) != 2 {
		t.Fatal(msgs, err)
	}
	for _, m := range msgs {
		if m.TargetSessionID != "director" || strings.Contains(m.Prompt, "fix the ending") {
			t.Fatal("bad target or leaked feedback")
		}
	}
}

func TestOwnerCardDeskSignals(t *testing.T) {
	st, h, p := reviewFixture(t)
	ctx := t.Context()
	writer := projectbrief.Writer{Store: st, CheckoutPath: p, Provider: model.SessionSourceClaudeCode, SessionKey: "caller"}
	if _, err := writer.Record(ctx, model.ProjectBriefText{Goal: "Check", Now: "Waiting", Next: "Ask", Needs: &model.ProjectBriefNeeds{Question: "Use blue?", Options: []string{"Yes", "No"}, Recommendation: "No", Default: "Wait"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordHumanBlock(ctx, model.HumanBlock{Project: p, SessionID: "director", Key: "key", Provider: "claude_code", Request: "browser:one", Message: "Confirm identity", Since: time.Now(), PageURL: "https://example.invalid/?secret=1"}); err != nil {
		t.Fatal(err)
	}
	get := func() string {
		r := httptest.NewRequest("GET", "http://localhost:7777/api/owner-cards?desk=1", nil)
		r.RemoteAddr = "127.0.0.1:5432"
		r.Header.Set("X-LCR-Board", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	if s := get(); strings.Count(s, "Use blue?") != 1 || !strings.Contains(s, "Confirm identity") || strings.Contains(s, "secret") {
		t.Fatal(s)
	}
	cat, err := st.CreateProjectCategory(ctx, "Secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.SetProjectCategoryPrivate(ctx, cat.Name, true); err != nil {
		t.Fatal(err)
	}
	if err = st.SetResourceCategory(ctx, model.CategoryResourceProject, p, cat.ID); err != nil {
		t.Fatal(err)
	}
	if s := get(); strings.Contains(s, "Use blue?") || strings.Contains(s, "Confirm identity") {
		t.Fatal(s)
	}
}
