package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/config"
	"lcroom/internal/control"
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
	if err := st.SetProjectDisplayName(ctx, p, "Preview Studio"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: filepath.Join(filepath.Dir(p), "other"), Name: "Other", InScope: true, PresentOnDisk: true, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"inbox", "desk"} {
		var data struct {
			Names map[string]string `json:"project_names"`
			Cards []ownerboard.Entry
		}
		body := request("/api/owner-cards?"+mode+"=1", "", base, 200)
		if err := json.Unmarshal([]byte(body), &data); err != nil || len(data.Names) != 1 || data.Names[p] != "Preview Studio" ||
			len(data.Cards) != 1 || data.Cards[0].Project != p || len(data.Cards[0].Attachments) != 1 ||
			data.Cards[0].Attachments[0].Path != "out/review/text.md" {
			t.Fatalf("unexpected %s project names or card identity: %s (%v)", mode, body, err)
		}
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
	request(url+"/answer", answer, base, 409)
	repairs, err := st.ListQueuedEngineerMessages(ctx, 10)
	if err != nil || len(repairs) != 1 || repairs[0].OperationID != "review-media:"+id {
		t.Fatal("expected one repair", repairs, err)
	}
	if _, err = st.RecordEngineerMessageState(ctx, repairs[0].ID, control.EngineerMessageDelivered, "director", "notified", nil); err != nil {
		t.Fatal(err)
	}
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
	if got := request("/api/owner-cards?inbox=1", "", base, 200); strings.Contains(got, id) || strings.Contains(got, "device checks") {
		t.Fatal("answer left in inbox")
	}
	if err := st.RequeueDeliveringEngineerMessages(ctx); err != nil {
		t.Fatal(err)
	}
	if expired, err := st.ExpireOverdueEngineerMessages(ctx, time.Now().Add(72*time.Hour)); err != nil || len(expired) != 0 {
		t.Fatalf("expired %v %v", expired, err)
	}
	claimed, ok, err := st.ClaimEngineerMessage(ctx, msgs[0].ID, "director")
	if !ok || err != nil || !claimed.OwnerAnswer() {
		t.Fatalf("claim %v %v", ok, err)
	}
	retried, err := st.RecordEngineerMessageState(ctx, claimed.ID, control.EngineerMessageFailed, "director", "offline", os.ErrNotExist)
	if err != nil || retried.State != control.EngineerMessageQueued || retried.TargetSessionID != "director" {
		t.Fatalf("retry %v %v", retried, err)
	}
	if ready, err := st.ListQueuedEngineerMessages(ctx, 10); err != nil || len(ready) != 0 {
		t.Fatal("retry without backoff", err)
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
	brief := model.ProjectBriefText{Goal: "Check", Now: "Waiting", Next: "Ask", Needs: &model.ProjectBriefNeeds{Question: "Use blue?", Options: []string{"Yes", "No"}, Recommendation: "No", Default: "Wait"}}
	if _, err := writer.Record(ctx, brief); err == nil || !strings.Contains(err.Error(), "owner_card") {
		t.Fatalf("unlinked decision: %v", err)
	}
	id := postReview(t, st, p, ownerboard.Spec{Key: "blue", Kind: "decision", Title: "Colour", Detail: "Check the palette", Questions: []ownerboard.Question{{Text: "Use blue?", Options: []string{"Yes", "No"}}}})
	brief.Needs = &model.ProjectBriefNeeds{OwnerCardID: id}
	if result, err := writer.Record(ctx, brief); err != nil || result["url"] != "/boards#"+id {
		t.Fatalf("link %v %v", result, err)
	}
	if err := st.BindEngineerSession(ctx, p, model.SessionSourceClaudeCode, "other", "different"); err != nil {
		t.Fatal(err)
	}
	other := writer
	other.SessionKey = "other"
	if _, err := other.Record(ctx, brief); err == nil {
		t.Fatal("unrelated session linked card")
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

func TestDeskWorkerConfirmationSurvivesRestart(t *testing.T) {
	st, _, project := reviewFixture(t)
	ctx := t.Context()
	workspace := t.TempDir()
	task, err := st.CreateAgentTask(ctx, model.CreateAgentTaskInput{ID: "agt_worker", Title: "Build", Provider: model.SessionSourceClaudeCode, SessionID: "thread", WorkspacePath: workspace, OriginProjectPath: project, OriginSessionID: "director", OriginProvider: model.SessionSourceClaudeCode, Status: model.AgentTaskStatusActive, Workflow: model.AgentTaskWorkflow{Enabled: true, Phase: "working", WorkerKey: "worker"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = st.RecordAgentTaskActivity(ctx, task.ID, task.SessionID, time.Now(), true); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(control.GitSubmoduleAlignInput{ParentPath: workspace, SubmodulePath: "assets"})
	op, err := st.CreateControlOperation(ctx, control.Operation{ID: "lcrop_worker", ProjectPath: workspace, SessionKey: "worker", Provider: "claude_code", Source: "test", Invocation: control.Invocation{Capability: control.CapabilityGitSubmoduleAlign, Args: args}})
	if err != nil {
		t.Fatal(err)
	}
	claim := func() {
		if claimed, ok, err := st.ClaimNextControlOperation(ctx); err != nil || !ok || claimed.ID != op.ID {
			t.Fatalf("claim %v %v", claimed, err)
		}
	}
	claim()
	block := model.HumanBlock{Project: workspace, Key: "worker", ControlKey: "worker", Provider: "claude_code", SessionID: "thread", Request: "control:" + op.ID, Message: "Review git.submodule_align", Since: time.Now()}
	if err = st.RecordHumanBlock(ctx, block); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.PrivacyMode = true
	cfg.DataDir = filepath.Dir(project)
	cfg.DBPath = filepath.Join(cfg.DataDir, "test.sqlite")
	st.Close()
	st, err = store.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err = st.RequeueWaitingControlOperations(ctx); err != nil {
		t.Fatal(err)
	}
	if err = st.ReconcileControlHumanBlocks(ctx); err != nil {
		t.Fatal(err)
	}
	claim()
	h := New(service.New(cfg, st, events.NewBus(), nil)).Handler(ctx)
	read := func(query string) string {
		r := httptest.NewRequest("GET", "http://localhost:7777/api/owner-cards?"+query, nil)
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("X-LCR-Board", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if body := read("inbox=1"); strings.Count(body, "git.submodule_align") != 1 || strings.Contains(body, op.ID) {
		t.Fatal(body)
	}
	activity, err := st.AgentTaskActivity(ctx, task, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := st.HumanBlocks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := task.DisplayState(activity, blocks); got.Status != model.AgentTaskStatusNeedsOwner || got.Workflow.Phase != "needs_owner" {
		t.Fatal(got)
	}
	if err = st.UpsertProjectState(ctx, model.ProjectState{Path: workspace, Name: "test-worker", InScope: true, PresentOnDisk: true, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	check := func(visible bool) {
		t.Helper()
		for _, query := range []string{"inbox=1", "desk=1"} {
			body := read(query)
			if strings.Contains(body, "git.submodule_align") != visible || !visible && (!strings.Contains(body, "Hidden or retired projects · 1 pending") || strings.Contains(body, workspace)) {
				t.Fatal(query, visible, body)
			}
		}
		r := httptest.NewRequest("POST", fmt.Sprintf("http://localhost:7777/api/owner-controls/%d/open", blocks[0].ID), strings.NewReader("{}"))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("X-LCR-Board", "1")
		r.Header.Set("Origin", "http://localhost:7777")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if visible && w.Code != 200 || !visible && w.Code != 409 {
			t.Fatal(visible, w.Code, w.Body.String())
		}
	}
	check(true)
	for _, set := range []func(bool) error{
		func(v bool) error { return st.SetIgnoredProjectPath(ctx, workspace, v) },
		func(v bool) error { return st.SetIgnoredProjectName(ctx, "test-worker", v) },
		func(v bool) error { return st.SetForgotten(ctx, workspace, v) },
	} {
		if err := set(true); err != nil {
			t.Fatal(err)
		}
		check(false)
		// The production notice service calls this independently of HTTP reads.
		if err := st.QueueHumanBlockNotices(ctx, blocks[0]); err != nil {
			t.Fatal(err)
		}
		messages, err := st.ListQueuedEngineerMessages(ctx, 5)
		if err != nil || len(messages) != 1 || messages[0].ProjectPath != project || messages[0].TargetSessionID != "director" {
			t.Fatal("hidden confirmation lost or duplicated", messages, err)
		}
		if err := set(false); err != nil {
			t.Fatal(err)
		}
		check(true)
	}
	if _, err = st.UpdateControlOperationStatus(ctx, op.ID, control.OperationRunning, nil, nil); err != nil {
		t.Fatal(err)
	}
	if body := read("inbox=1"); strings.Contains(body, "git.submodule_align") {
		t.Fatal(body)
	}
	dashboard := []model.AgentTask{task}
	if err = st.ProjectTaskActivity(ctx, dashboard); err != nil || dashboard[0].Status != model.AgentTaskStatusWaiting {
		t.Fatal(dashboard, err)
	}
	if got := task.DisplayState(activity, nil); got.Status != model.AgentTaskStatusWaiting || got.Workflow.Phase != "exited" {
		t.Fatal(got)
	}
}

func TestDeskUpgradeUnlinkedBrief(t *testing.T) {
	st, _, project := reviewFixture(t)
	ctx := t.Context()
	cfg := config.Default()
	cfg.DataDir = filepath.Dir(project)
	s := New(service.New(cfg, st, events.NewBus(), nil))
	n := model.ProjectBriefNeeds{Question: "Proceed?", Options: []string{"Yes", "No"}, Recommendation: "No", Default: "Wait"}
	brief := model.ProjectBriefText{Goal: "Upgrade", Now: "Prepared", Next: "Verify", Needs: &n}
	raw, _ := json.Marshal(map[string]any{"Text": brief, "Provider": "claude_code", "SessionID": "director", "Family": project})
	ok, err := st.UpsertProjectBrief(ctx, store.ProjectBriefRow{CheckoutPath: project, RecordedAt: time.Now(), Payload: raw})
	if !ok || err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := s.migrateDesk(ctx); err != nil {
			t.Fatal(err)
		}
	}
	cards, err := st.OwnerCards(ctx, []string{project})
	if err != nil || len(cards) != 1 || cards[0].Questions[0].Text != n.Question {
		t.Fatalf("converted %v %v", cards, err)
	}
	if err = st.AnswerOwnerCard(ctx, cards[0].ID, ownerboard.Answer{Choices: []string{"No"}, Comment: "Defer"}); err != nil {
		t.Fatal(err)
	}
	if err = s.migrateDesk(ctx); err != nil {
		t.Fatal(err)
	}
	cards, err = st.OwnerCards(ctx, []string{project})
	if err != nil || len(cards) != 1 || cards[0].Answer.Comment != "Defer" {
		t.Fatal(cards, err)
	}
}

func TestDeskChatReplyBinding(t *testing.T) {
	st, _, p := reviewFixture(t)
	cfg := config.Default()
	cfg.MobileInputEnabled = true
	live := fakeLiveSessionMap{p: codexapp.Snapshot{ProjectPath: p, Provider: codexapp.ProviderClaudeCode, ThreadID: "director", Started: true}}
	s := New(service.New(cfg, st, events.NewBus(), nil)).WithLiveSessions(live)
	r := httptest.NewRequest("GET", "http://localhost/boards", nil)
	r.Header.Set("X-LCR-Reply-Session", model.BuildCanonicalSessionID(model.SessionSourceClaudeCode, "director"))
	c := ownerboard.Entry{Project: p, AuthorProvider: model.SessionSourceClaudeCode, AuthorSessionID: "director", Spec: ownerboard.Spec{Questions: []ownerboard.Question{{Text: "Choose", Options: []string{"A", "B"}}}}}
	if !s.directChat(r, c) {
		t.Fatal("original conversation lost")
	}
	for _, impact := range []string{"release", "store", "post"} {
		c.Impact = impact
		if s.directChat(r, c) {
			t.Fatal("bypassed final review", impact)
		}
	}
	c.Impact = ""
	c.AuthorSessionID = "relay"
	if s.directChat(r, c) {
		t.Fatal("relay became approval")
	}
	c.AuthorSessionID = "director"
	delete(live, p)
	if s.directChat(r, c) {
		t.Fatal("stale conversation accepted")
	}
}

func TestDeskPathsNeverRestoreDeniedWorker(t *testing.T) {
	root := model.ProjectSummary{Path: "/root", Name: "parent", InScope: true}
	task := model.AgentTask{WorkspacePath: "/worker", OriginProjectPath: root.Path}
	visible := []model.ProjectSummary{root}
	paths := func(all []model.ProjectSummary, patterns ...string) bool {
		inventory := map[string]model.ProjectSummary{}
		for _, p := range all {
			inventory[p.Path] = p
		}
		return deskPaths(visible, inventory, []model.AgentTask{task}, true, patterns)[task.WorkspacePath]
	}
	if !paths(visible) {
		t.Fatal("lost internal worker")
	}
	for _, p := range []model.ProjectSummary{
		{Path: "/worker", InScope: true, WorktreePrivate: true},
		{Path: "/worker", InScope: true, Archived: true},
		{Path: "/worker", InScope: true, CategoryPrivate: true},
		{Path: "/worker", InScope: false},
		{Path: "/root", InScope: true, Archived: true},
	} {
		if paths([]model.ProjectSummary{p}) {
			t.Fatalf("restored denied path %v", p)
		}
	}
	if paths(visible, "worker") {
		t.Fatal("worker exclusion ignored")
	}
	task.OriginWorktreePath = "/hidden"
	if paths(visible) {
		t.Fatal("missing origin")
	}
	worker := model.ProjectSummary{Path: "/worker", InScope: true}
	child := model.ProjectSummary{Path: "/child", InScope: true}
	projects := []model.ProjectSummary{root, worker, child}
	inventory := map[string]model.ProjectSummary{root.Path: root, worker.Path: worker, child.Path: child}
	tasks := []model.AgentTask{
		{WorkspacePath: "/leaf", OriginProjectPath: child.Path},
		{WorkspacePath: child.Path, OriginProjectPath: root.Path, OriginWorktreePath: worker.Path},
		{WorkspacePath: worker.Path, OriginProjectPath: root.Path, CategoryPrivate: true},
	}
	if got := deskPaths(projects, inventory, tasks, true, nil); got["/leaf"] || got[child.Path] || got[worker.Path] || !got[root.Path] {
		t.Fatal("exposed descendant", got)
	}
	tasks[2].CategoryPrivate = false
	if !deskPaths(visible, map[string]model.ProjectSummary{root.Path: root}, tasks, true, nil)["/leaf"] {
		t.Fatal("lost nested worker")
	}
	tasks[2].OriginProjectPath = "/leaf"
	if deskPaths(projects, inventory, tasks, true, nil)["/leaf"] {
		t.Fatal("cyclic origin")
	}
}

func TestDeskConcurrentAnswers(t *testing.T) {
	st, h, project := reviewFixture(t)
	id := postReview(t, st, project, ownerboard.Spec{Kind: "decision", Key: "concurrent", Title: "Pick", Detail: "Synthetic example", Questions: []ownerboard.Question{{Text: "Which?", Options: []string{"A", "B"}}}})
	type result struct {
		code   int
		choice string
	}
	start := make(chan struct{})
	done := make(chan result, 2)
	const origin = "http://127.0.0.1:7777"
	for _, choice := range []string{"A", "B"} {
		go func() {
			body, _ := json.Marshal(ownerboard.Answer{Choices: []string{choice}, Comment: "Only " + choice})
			req := httptest.NewRequest("POST", origin+"/api/owner-cards/"+id+"/answer", strings.NewReader(string(body)))
			req.RemoteAddr = "127.0.0.1:1234"
			req.Header.Set("X-LCR-Board", "1")
			req.Header.Set("Origin", origin)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			<-start
			h.ServeHTTP(w, req)
			done <- result{w.Code, choice}
		}()
	}
	close(start)
	a, b := <-done, <-done
	if b.code == 200 {
		a, b = b, a
	}
	if a.code != 200 || b.code != 409 {
		t.Fatal(a, b)
	}
	card, err := st.OwnerCard(t.Context(), id)
	if err != nil || card.Answer == nil || card.Answer.Comment != "Only "+a.choice || card.Answer.Choices[0] != a.choice {
		t.Fatal(card, err)
	}
	q, err := st.ListQueuedEngineerMessages(t.Context(), 5)
	if err != nil || len(q) != 1 || q[0].TargetSessionID != "director" || q[0].OperationID != "owner-card:"+id {
		t.Fatal(q, err)
	}
}

func TestDeskIncludesConfirmationsWithoutBlock(t *testing.T) {
	st, h, path := reviewFixture(t)
	ctx := t.Context()
	read := func() string {
		t.Helper()
		r := httptest.NewRequest("GET", "http://localhost:7777/api/owner-cards?inbox=1", nil)
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("X-LCR-Board", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		return w.Body.String()
	}
	for i, capability := range []control.CapabilityName{control.CapabilityEngineerSendPrompt, control.CapabilityAgentTaskCreate} {
		args := fmt.Sprintf(`{"project_path":%q,"provider":"codex","prompt":"Confidential text","target_session_id":"task-session","reveal":false}`, path)
		if i == 1 {
			args = `{"title":"Confidential title","prompt":"Confidential text","provider":"codex"}`
		}
		_, err := st.CreateControlOperation(ctx, control.Operation{ID: fmt.Sprintf("lcrop_secret%d", i), ProjectPath: path, SessionKey: "worker", Provider: "codex", Source: "test", Invocation: control.Invocation{Capability: capability, Args: json.RawMessage(args)}})
		if err != nil {
			t.Fatal(err)
		}
	}
	op, ok, err := st.ClaimNextControlOperation(ctx)
	if err != nil || !ok {
		t.Fatal(err)
	}
	body := read()
	if strings.Contains(body, "Confidential") || strings.Contains(body, "lcrop_secret") || !strings.Contains(body, "Send a message to an engineer") || !strings.Contains(body, "Start a worker") || !strings.Contains(body, "ctrl+g") || !strings.Contains(body, "since") {
		t.Fatal(body)
	}
	if _, err := st.UpdateControlOperationStatus(ctx, op.ID, control.OperationCanceled, nil, nil); err != nil {
		t.Fatal(err)
	}
	if body = read(); strings.Contains(body, string(op.Capability)) {
		t.Fatal(body)
	}
}

func TestDeskIncludesMissedManagerCheck(t *testing.T) {
	st, h, path := reviewFixture(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(24 * time.Hour)
	role, err := st.DesignateResponsibility(ctx, control.Responsibility{Role: "daily_manager", ProjectPath: path, Scope: "read-only",
		Audience: control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceVisiblePortfolio}, DesignatedAt: now, ExpiresAt: now.Add(7 * 24 * time.Hour)}, control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent})
	if err != nil {
		t.Fatal(err)
	}
	input := control.ManagerScheduleInput{Role: role.Role, Revision: role.Revision, ProjectPath: path, SessionID: "director", Provider: control.ProviderClaudeCode, Duty: "Private scope", Timezone: "UTC", LocalTime: "09:00", Days: 1}
	if err = st.CreateManagerSchedule(ctx, "private-id", input, now); err != nil {
		t.Fatal(err)
	}
	// The final slot also needs a warning after downtime across expiry.
	if err = st.ManagerScheduleTick(ctx, now.Add(25*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		r := httptest.NewRequest("GET", "http://localhost:7777/api/owner-cards?inbox=1", nil)
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("X-LCR-Board", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		return w.Body.String()
	}
	for range 2 {
		body := read()
		if strings.Count(body, "daily_manager") != 1 || !strings.Contains(body, "missed its delivery window") || !strings.Contains(body, "/wakeups") || strings.Contains(body, "Private scope") || strings.Contains(body, "private-id") || strings.Contains(body, "director") {
			t.Fatal(body)
		}
	}
	if err = st.SetForgotten(ctx, path, true); err != nil {
		t.Fatal(err)
	}
	if body := read(); strings.Contains(body, "daily_manager") {
		t.Fatal("hidden", body)
	}
	if err = st.SetForgotten(ctx, path, false); err != nil {
		t.Fatal(err)
	}
	if err = st.StopManagerSchedule(ctx, "private-id", "cancel"); err != nil {
		t.Fatal(err)
	}
	if body := read(); strings.Contains(body, "daily_manager") {
		t.Fatal("canceled", body)
	}
}

func TestOwnerCardUnreadReply(t *testing.T) {
	st, h, p := reviewFixture(t)
	ctx := t.Context()
	const base = "http://127.0.0.1:7777"
	const outcome = "**Yes**, both sizes. No release."
	const comment = "Both sizes? Only after testing."
	request := func(url, body, origin string, want int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, base+url, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:3000"
		req.Header.Set("X-LCR-Board", "1")
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s = %d, want %d: %s", url, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	id := postReview(t, st, p, ownerboard.Spec{Key: "one", Title: "Review both", Detail: "Private detail", Kind: "review"})
	path := "/api/owner-cards/" + id + "/reply-seen"
	manage := func(key, action, text string, reply bool) error {
		_, err := st.ManageOwnerCard(ctx, p, model.SessionSourceClaudeCode, key, ownerboard.Request{Action: action, ID: id, Outcome: text, Reply: reply}, true)
		return err
	}
	if manage("caller", "withdraw", outcome, true) == nil || manage("caller", "close", outcome, true) == nil {
		t.Fatal("reply closed an unanswered card")
	}
	if err := st.AnswerOwnerCard(ctx, id, ownerboard.Answer{Comment: comment}); err != nil {
		t.Fatal(err)
	}
	if err := st.BindEngineerSession(ctx, p, model.SessionSourceClaudeCode, "other", "different"); err != nil {
		t.Fatal(err)
	}
	if manage("other", "close", outcome, true) == nil {
		t.Fatal("unrelated director closed card")
	}
	if err := manage("caller", "close", outcome, false); err != nil {
		t.Fatal(err)
	}
	inbox := func() string { return request("/api/owner-cards?inbox=1", "", base, 200) }
	if strings.Contains(inbox(), id) {
		t.Fatal("plain outcome became a reply")
	}
	request(path, "{}", base, 409)
	if manage("caller", "close", "changed", true) == nil {
		t.Fatal("rewrote outcome")
	}
	for range 2 {
		if err := manage("caller", "close", outcome, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetProjectDisplayName(ctx, p, "Preview Studio"); err != nil {
		t.Fatal(err)
	}
	if open, err := st.OpenOwnerCards(ctx, []string{p}); err != nil || len(open) != 0 {
		t.Fatal(open, err)
	}
	if err := st.SetForgotten(ctx, p, true); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(inbox(), id) {
		t.Fatal("hidden project exposed")
	}
	request(path, "{}", base, 404)
	if err := st.SetForgotten(ctx, p, false); err != nil {
		t.Fatal(err)
	}
	request(path, "{}", "https://elsewhere.invalid", 403)
	request(path, `{"answer":"ok"}`, base, 400)
	request(path, `{} {}`, base, 400)
	for range 2 {
		body := inbox()
		var batch struct {
			Cards   []ownerboard.Entry
			Replies []deskReply
		}
		if err := json.Unmarshal([]byte(body), &batch); err != nil || len(batch.Cards) != 0 || len(batch.Replies) != 1 || batch.Replies[0].ID != id || batch.Replies[0].Outcome != outcome || !strings.Contains(body, "Preview Studio") || strings.Contains(body, comment) || strings.Contains(body, "Private detail") {
			t.Fatal(body, err)
		}
		history := request("/api/owner-cards?desk=1", "", base, 200)
		var record struct {
			Cards  []ownerboard.Entry
			Unread []string `json:"unread_reply_ids"`
		}
		if err := json.Unmarshal([]byte(history), &record); err != nil || len(record.Cards) != 1 || !record.Cards[0].Reply || record.Cards[0].Answer.Comment != comment || len(record.Unread) != 1 || record.Unread[0] != id {
			t.Fatal(history, err)
		}
	}
	for range 2 {
		request(path, "{}", base, 200)
	}
	if err := manage("caller", "close", outcome, true); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(inbox(), id) {
		t.Fatal("retry resurfaced a read reply")
	}
	saved, err := st.OwnerCard(ctx, id)
	if err != nil || saved.State() != "closed" || saved.Outcome != outcome || saved.Answer.Comment != comment || saved.UnreadReply {
		t.Fatal(saved, err)
	}
	if messages, err := st.ListQueuedEngineerMessages(ctx, 10); err != nil || len(messages) != 1 || !strings.Contains(messages[0].Prompt, "reply=true") {
		t.Fatal(messages, err)
	}
}
