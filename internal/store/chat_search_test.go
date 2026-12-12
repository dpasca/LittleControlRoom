package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"lcroom/internal/model"
)

func chatSearchTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "lcr.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func claudeLine(t *testing.T, role, text string, at time.Time) string {
	t.Helper()
	line, err := json.Marshal(map[string]any{
		"type":      role,
		"message":   map[string]any{"role": role, "content": []map[string]any{{"type": "text", "text": text}}},
		"timestamp": at.UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(line) + "\n"
}

func codexEventLine(t *testing.T, kind, text string, at time.Time) string {
	t.Helper()
	line, err := json.Marshal(map[string]any{
		"timestamp": at.UTC().Format(time.RFC3339Nano),
		"type":      "event_msg",
		"payload":   map[string]any{"type": kind, "message": text},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(line) + "\n"
}

func codexAssistantItemLine(t *testing.T, text string, at time.Time) string {
	t.Helper()
	line, err := json.Marshal(map[string]any{
		"timestamp": at.UTC().Format(time.RFC3339Nano),
		"type":      "response_item",
		"payload":   map[string]any{"type": "message", "role": "assistant", "content": []map[string]any{{"type": "output_text", "text": text}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(line) + "\n"
}

func writeChatSearchFile(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o600); err != nil {
		t.Fatal(err)
	}
}

func appendChatSearchFile(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

type chatSearchFixtureProject struct {
	path, name, root string
	kind             model.ProjectKind
	session          model.SessionEvidence
}

func upsertChatSearchProject(t *testing.T, st *Store, p chatSearchFixtureProject) {
	t.Helper()
	p.session.ProjectPath = p.path
	p.session.DetectedProjectPath = p.path
	if err := st.UpsertProjectState(context.Background(), model.ProjectState{
		Path:             p.path,
		Name:             p.name,
		Kind:             p.kind,
		WorktreeRootPath: p.root,
		Status:           model.StatusIdle,
		PresentOnDisk:    true,
		InScope:          true,
		UpdatedAt:        p.session.LastEventAt,
		Sessions:         []model.SessionEvidence{p.session},
	}); err != nil {
		t.Fatalf("upsert %s: %v", p.path, err)
	}
}

func refreshChatSearch(t *testing.T, st *Store) model.ChatSearchIndexReport {
	t.Helper()
	report, err := st.RefreshChatSearchIndex(context.Background(), ChatSearchRefreshOptions{})
	if err != nil {
		t.Fatalf("refresh index: %v", err)
	}
	return report
}

func searchChats(t *testing.T, st *Store, req model.ChatSearchRequest) model.ChatSearchResponse {
	t.Helper()
	response, err := st.SearchChats(context.Background(), req)
	if err != nil {
		t.Fatalf("search %q: %v", req.Query, err)
	}
	return response
}

func TestChatSearchFindsMessagesAcrossProvidersNewestFirst(t *testing.T) {
	st := chatSearchTestStore(t)
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)

	claudeFile := filepath.Join(dir, "claude.jsonl")
	writeChatSearchFile(t, claudeFile,
		claudeLine(t, "user", "Could you look at my email? I received an offer from MESHY.", now.Add(-3*time.Hour)),
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"x","content":"meshy in tool output"}]}}`+"\n",
		claudeLine(t, "assistant", "Meshy's partnership offer looks comparable to Tripo.", now.Add(-2*time.Hour)),
	)
	codexFile := filepath.Join(dir, "codex.jsonl")
	writeChatSearchFile(t, codexFile,
		codexEventLine(t, "user_message", "Unrelated: fix the build", now.Add(-90*time.Minute)),
		codexAssistantItemLine(t, "Done. Also noted the meshy deal for later.", now.Add(-time.Hour)),
		codexEventLine(t, "agent_message", "Done. Also noted the meshy deal for later.", now.Add(-time.Hour)),
	)
	upsertChatSearchProject(t, st, chatSearchFixtureProject{path: "/repos/mech", name: "mech", session: model.SessionEvidence{
		Source: model.SessionSourceClaudeCode, SessionID: "claude_code:ad4f075d", RawSessionID: "ad4f075d",
		SessionFile: claudeFile, Format: "claude_code", LastEventAt: now.Add(-2 * time.Hour),
	}})
	upsertChatSearchProject(t, st, chatSearchFixtureProject{path: "/repos/other", name: "other", session: model.SessionEvidence{
		Source: model.SessionSourceCodex, SessionID: "thread-1", RawSessionID: "thread-1",
		SessionFile: codexFile, Format: "modern", LastEventAt: now.Add(-time.Hour),
	}})

	report := refreshChatSearch(t, st)
	if report.Indexed != 2 || report.MessagesAdded != 4 {
		t.Fatalf("report = %+v; want 2 sessions and 4 messages (tool output skipped, codex duplicate collapsed)", report)
	}

	response := searchChats(t, st, model.ChatSearchRequest{Query: "meshy"})
	if len(response.Hits) != 3 {
		t.Fatalf("hits = %+v; want 3", response.Hits)
	}
	if response.Hits[0].ProjectPath != "/repos/other" || response.Hits[0].Role != "assistant" || response.Hits[0].Source != model.SessionSourceCodex {
		t.Fatalf("newest hit = %+v; want the codex assistant message", response.Hits[0])
	}
	if response.Hits[1].RawSessionID != "ad4f075d" || response.Hits[1].Role != "assistant" || response.Hits[1].LaterMatches != 0 || response.Hits[1].SessionMatchCount != 2 {
		t.Fatalf("second hit = %+v", response.Hits[1])
	}
	if response.Hits[2].Role != "user" || response.Hits[2].LaterMatches != 1 || !response.Hits[2].At.Equal(now.Add(-3*time.Hour)) {
		t.Fatalf("oldest hit = %+v", response.Hits[2])
	}
	matched := []string{}
	for _, part := range response.Hits[2].SnippetParts {
		if part.Match {
			matched = append(matched, part.Text)
		}
	}
	if strings.Join(matched, ",") != "MESHY" || !strings.Contains(response.Hits[2].Snippet, "offer from MESHY") {
		t.Fatalf("snippet = %q parts = %+v", response.Hits[2].Snippet, response.Hits[2].SnippetParts)
	}

	if got := searchChats(t, st, model.ChatSearchRequest{Query: "mesh"}); len(got.Hits) != 3 {
		t.Fatalf("prefix search hits = %d; want 3", len(got.Hits))
	}
	if got := searchChats(t, st, model.ChatSearchRequest{Query: `"partnership offer"`}); len(got.Hits) != 1 || got.Hits[0].RawSessionID != "ad4f075d" {
		t.Fatalf("phrase search = %+v", got.Hits)
	}
	if got := searchChats(t, st, model.ChatSearchRequest{Query: `"offer partnership"`}); len(got.Hits) != 0 {
		t.Fatalf("reversed phrase matched: %+v", got.Hits)
	}
	if got := searchChats(t, st, model.ChatSearchRequest{Query: "meshy build"}); len(got.Hits) != 0 {
		t.Fatalf("words must appear in the same message: %+v", got.Hits)
	}
	if got := searchChats(t, st, model.ChatSearchRequest{Query: "meshy", PerSessionLimit: 1}); len(got.Hits) != 2 {
		t.Fatalf("per-session limit hits = %d; want 2", len(got.Hits))
	}
	if got := searchChats(t, st, model.ChatSearchRequest{Query: "meshy", Limit: 1}); len(got.Hits) != 1 || !got.Truncated {
		t.Fatalf("limit 1 = %d hits truncated=%t", len(got.Hits), got.Truncated)
	}
	if got := searchChats(t, st, model.ChatSearchRequest{Query: "meshy", ActiveSince: now.Add(-90 * time.Minute)}); len(got.Hits) != 1 || got.Hits[0].ProjectPath != "/repos/other" {
		t.Fatalf("window search = %+v", got.Hits)
	}
	if got := searchChats(t, st, model.ChatSearchRequest{Query: "meshy", ExcludeProject: func(name, _ string) bool { return name == "other" }}); len(got.Hits) != 2 {
		t.Fatalf("excluded project still searched: %+v", got.Hits)
	}
}

func TestChatSearchIndexesOnlyAppendedCompleteLines(t *testing.T) {
	st := chatSearchTestStore(t)
	now := time.Now().Truncate(time.Second)
	file := filepath.Join(t.TempDir(), "claude.jsonl")
	first := claudeLine(t, "user", "first message about invoices", now.Add(-time.Hour))
	writeChatSearchFile(t, file, first)
	session := model.SessionEvidence{Source: model.SessionSourceClaudeCode, SessionID: "claude_code:s1", RawSessionID: "s1", SessionFile: file, Format: "claude_code", LastEventAt: now.Add(-time.Hour)}
	upsertChatSearchProject(t, st, chatSearchFixtureProject{path: "/repos/a", name: "a", session: session})
	if report := refreshChatSearch(t, st); report.BytesRead != int64(len(first)) {
		t.Fatalf("first pass read %d bytes; want %d", report.BytesRead, len(first))
	}
	if report := refreshChatSearch(t, st); report.Indexed != 0 || report.Skipped != 1 {
		t.Fatalf("unchanged pass = %+v; want skip", report)
	}

	second := claudeLine(t, "assistant", "the invoice from Meshy is ready", now)
	appendChatSearchFile(t, file, second[:len(second)/2])
	if report := refreshChatSearch(t, st); report.MessagesAdded != 0 || report.BytesRead != 0 {
		t.Fatalf("partial line pass = %+v; want nothing consumed", report)
	}
	appendChatSearchFile(t, file, second[len(second)/2:])
	report := refreshChatSearch(t, st)
	if report.MessagesAdded != 1 || report.BytesRead != int64(len(second)) || report.Reset != 0 {
		t.Fatalf("append pass = %+v; want only the appended line", report)
	}
	if got := searchChats(t, st, model.ChatSearchRequest{Query: "meshy"}); len(got.Hits) != 1 || got.Hits[0].Ordinal != 1 {
		t.Fatalf("appended message not found: %+v", got.Hits)
	}

	// A rewritten, shorter transcript is re-indexed from the start.
	writeChatSearchFile(t, file, claudeLine(t, "user", "fresh start", now))
	if report := refreshChatSearch(t, st); report.Reset != 1 {
		t.Fatalf("rewrite pass = %+v; want reset", report)
	}
	if got := searchChats(t, st, model.ChatSearchRequest{Query: "meshy"}); len(got.Hits) != 0 {
		t.Fatalf("stale messages survived rewrite: %+v", got.Hits)
	}

	// A deleted transcript drops its messages.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	refreshChatSearch(t, st)
	if got := searchChats(t, st, model.ChatSearchRequest{Query: "fresh"}); len(got.Hits) != 0 {
		t.Fatalf("deleted transcript still searchable: %+v", got.Hits)
	}
	status, err := st.ChatSearchIndexStatus(context.Background(), time.Time{})
	if err != nil || status.PendingSessions != 0 || status.KnownSessions != 1 {
		t.Fatalf("status = %+v, %v", status, err)
	}
}

func TestChatSearchBudgetResumesWhereItStopped(t *testing.T) {
	st := chatSearchTestStore(t)
	now := time.Now().Truncate(time.Second)
	dir := t.TempDir()
	for i, name := range []string{"one", "two", "three"} {
		file := filepath.Join(dir, name+".jsonl")
		writeChatSearchFile(t, file, claudeLine(t, "user", "budget check "+name, now))
		upsertChatSearchProject(t, st, chatSearchFixtureProject{path: "/repos/" + name, name: name, session: model.SessionEvidence{
			Source: model.SessionSourceClaudeCode, SessionID: "claude_code:" + name, RawSessionID: name, SessionFile: file, Format: "claude_code",
			LastEventAt: now.Add(-time.Duration(i) * time.Minute),
		}})
	}
	report, err := st.RefreshChatSearchIndex(context.Background(), ChatSearchRefreshOptions{Budget: time.Nanosecond})
	if err != nil {
		t.Fatal(err)
	}
	if !report.BudgetExhausted || report.Pending == 0 {
		t.Fatalf("report = %+v; want exhausted budget with pending sessions", report)
	}
	status, _ := st.ChatSearchIndexStatus(context.Background(), time.Time{})
	if status.PendingSessions == 0 {
		t.Fatalf("status = %+v; want pending", status)
	}
	refreshChatSearch(t, st)
	status, _ = st.ChatSearchIndexStatus(context.Background(), time.Time{})
	if status.PendingSessions != 0 || status.IndexedSessions != 3 {
		t.Fatalf("status after full pass = %+v", status)
	}
	if got := searchChats(t, st, model.ChatSearchRequest{Query: "budget"}); len(got.Hits) != 3 {
		t.Fatalf("hits = %d; want 3", len(got.Hits))
	}
}

func TestChatSearchHidesPrivateCategoriesWorktreesAndTasks(t *testing.T) {
	st := chatSearchTestStore(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	dir := t.TempDir()
	projects := []chatSearchFixtureProject{
		{path: "/repos/public", name: "public"},
		{path: "/repos/secret", name: "secret"},
		{path: "/repos/secret--wt", name: "secret--wt", root: "/repos/secret"},
		{path: "/tmp/task-ws", name: "task-ws", kind: model.ProjectKindScratchTask},
	}
	for i := range projects {
		file := filepath.Join(dir, projects[i].name+".jsonl")
		writeChatSearchFile(t, file, claudeLine(t, "user", "talk about meshy in "+projects[i].name, now))
		projects[i].session = model.SessionEvidence{
			Source: model.SessionSourceClaudeCode, SessionID: "claude_code:" + projects[i].name, RawSessionID: projects[i].name,
			SessionFile: file, Format: "claude_code", LastEventAt: now,
		}
		upsertChatSearchProject(t, st, projects[i])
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
	if _, err := st.db.ExecContext(ctx, `
		INSERT INTO agent_tasks(id, title, kind, status, workspace_path, origin_project_path, created_at, last_touched_at, updated_at)
		VALUES ('task-1', 'Private task', 'agent', 'active', '/tmp/task-ws', '/repos/secret', 1, 1, 1)
	`); err != nil {
		t.Fatalf("insert agent task: %v", err)
	}
	refreshChatSearch(t, st)

	names := func(response model.ChatSearchResponse) string {
		out := []string{}
		for _, hit := range response.Hits {
			out = append(out, hit.ProjectName)
		}
		return strings.Join(out, ",")
	}
	if got := searchChats(t, st, model.ChatSearchRequest{Query: "meshy"}); len(got.Hits) != 4 {
		t.Fatalf("host search = %s; want all four", names(got))
	}
	if got := searchChats(t, st, model.ChatSearchRequest{Query: "meshy", HidePrivate: true}); names(got) != "public" {
		t.Fatalf("privacy search = %s; want only public", names(got))
	}
	got := searchChats(t, st, model.ChatSearchRequest{Query: "meshy", HidePrivate: true, PrivateExceptionPath: "/repos/secret"})
	if !strings.Contains(names(got), "secret") || strings.Contains(names(got), "secret--wt") || strings.Contains(names(got), "task-ws") {
		t.Fatalf("origin exception search = %s; want public and the exact origin only", names(got))
	}
	for _, hit := range searchChats(t, st, model.ChatSearchRequest{Query: "meshy"}).Hits {
		if hit.ProjectName == "task-ws" && (hit.AgentTaskID != "task-1" || hit.AgentTaskTitle != "Private task") {
			t.Fatalf("task hit = %+v", hit)
		}
		if hit.ProjectName == "secret--wt" && hit.WorktreeRootPath != "/repos/secret" {
			t.Fatalf("worktree hit = %+v", hit)
		}
	}
}

func TestChatSearchSubstringModeForCJK(t *testing.T) {
	st := chatSearchTestStore(t)
	now := time.Now().Truncate(time.Second)
	file := filepath.Join(t.TempDir(), "c.jsonl")
	writeChatSearchFile(t, file, claudeLine(t, "user", "メッシーからの提携の提案を確認して", now))
	upsertChatSearchProject(t, st, chatSearchFixtureProject{path: "/repos/jp", name: "jp", session: model.SessionEvidence{
		Source: model.SessionSourceClaudeCode, SessionID: "claude_code:jp", RawSessionID: "jp", SessionFile: file, Format: "claude_code", LastEventAt: now,
	}})
	refreshChatSearch(t, st)
	got := searchChats(t, st, model.ChatSearchRequest{Query: "提携"})
	if len(got.Hits) != 1 {
		t.Fatalf("CJK hits = %+v", got.Hits)
	}
	if got.Hits[0].MatchTerm != "提携" {
		t.Fatalf("match term = %q", got.Hits[0].MatchTerm)
	}
}

func TestParseChatSearchQuery(t *testing.T) {
	for _, test := range []struct{ raw, match string }{
		{"Meshy", `"meshy"*`},
		{"  meshy   offer ", `"meshy"* AND "offer"*`},
		{`"partnership offer" meshy`, `"partnership offer" AND "meshy"*`},
		{`a AND (b OR "`, `"and"* AND "or"*`},
		{"x-ray NEAR(", `"ray"* AND "near"*`},
	} {
		if got := parseChatSearchQuery(test.raw).match; got != test.match {
			t.Errorf("parse(%q) = %q; want %q", test.raw, got, test.match)
		}
	}
}

func TestChatSearchIndexesOpenCodeSessionsAndReindexesOnChange(t *testing.T) {
	st := chatSearchTestStore(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	dbPath := filepath.Join(t.TempDir(), "opencode.db")
	oc, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer oc.Close()
	for _, stmt := range []string{
		`CREATE TABLE message (id TEXT PRIMARY KEY, session_id TEXT, time_created INTEGER, data TEXT)`,
		`CREATE TABLE part (id TEXT PRIMARY KEY, message_id TEXT, time_created INTEGER, data TEXT)`,
		`INSERT INTO message VALUES ('m1', 'ses_1', ` + strconv.FormatInt(now.Add(-time.Hour).UnixMilli(), 10) + `, '{"role":"user"}')`,
		`INSERT INTO part VALUES ('p1', 'm1', 1, '{"type":"text","text":"Check the Meshy contract"}')`,
		`INSERT INTO part VALUES ('p2', 'm1', 2, '{"type":"tool","text":"meshy tool noise"}')`,
	} {
		if _, err := oc.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	session := model.SessionEvidence{
		Source: model.SessionSourceOpenCode, SessionID: "ses_1", RawSessionID: "ses_1",
		SessionFile: dbPath + "#session:ses_1", Format: "opencode_db", SnapshotHash: "h1", LastEventAt: now.Add(-time.Hour),
	}
	upsertChatSearchProject(t, st, chatSearchFixtureProject{path: "/repos/oc", name: "oc", session: session})
	refreshChatSearch(t, st)
	got := searchChats(t, st, model.ChatSearchRequest{Query: "meshy"})
	if len(got.Hits) != 1 || got.Hits[0].Source != model.SessionSourceOpenCode || got.Hits[0].Role != "user" || !got.Hits[0].At.Equal(now.Add(-time.Hour)) {
		t.Fatalf("opencode hits = %+v", got.Hits)
	}

	if _, err := oc.ExecContext(ctx, `INSERT INTO message VALUES ('m2', 'ses_1', `+strconv.FormatInt(now.UnixMilli(), 10)+`, '{"role":"assistant"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := oc.ExecContext(ctx, `INSERT INTO part VALUES ('p3', 'm2', 3, '{"type":"text","text":"Meshy replied"}')`); err != nil {
		t.Fatal(err)
	}
	session.SnapshotHash = "h2"
	session.LastEventAt = now
	upsertChatSearchProject(t, st, chatSearchFixtureProject{path: "/repos/oc", name: "oc", session: session})
	refreshChatSearch(t, st)
	got = searchChats(t, st, model.ChatSearchRequest{Query: "meshy"})
	if len(got.Hits) != 2 || got.Hits[0].Role != "assistant" || got.Hits[0].SessionMatchCount != 2 {
		t.Fatalf("reindexed opencode hits = %+v", got.Hits)
	}
}
