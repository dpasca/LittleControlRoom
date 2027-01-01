package agentquery

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lcroom/internal/model"
)

type pinnedReader struct{ *fakeReader }

func (r pinnedReader) SessionModelPin(ctx context.Context, path string, source model.SessionSource, id string) (model.AgentTaskModelSelection, error) {
	if id == "held" {
		return model.AgentTaskModelSelection{Provider: source, Model: "worker"}, nil
	}
	return model.AgentTaskModelSelection{}, nil
}

func TestFollowModelQueryDisclosure(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	p := model.ProjectSummary{Path: dir, Name: "test", InScope: true, LatestSessionSource: model.SessionSourceClaudeCode, LatestSessionID: "unheld"}
	r := pinnedReader{newFakeReader([]model.ProjectSummary{p})}
	file := filepath.Join(dir, "session.jsonl")
	if err := os.WriteFile(file, []byte(`{"type":"assistant","message":{"model":"old","content":"private fixture"}}
{"type":"assistant","message":{"model":"<synthetic>"}}
{"type":"user","message":{"model":"fake"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("embedded_claude_model = \"chosen\"\nembedded_follow_models = [\"claude_code=/chosen\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	d := model.ProjectDetail{Summary: p}
	for _, id := range []string{"unheld", "held", "missing"} {
		src := file
		if id == "missing" {
			src = ""
		}
		d.Sessions = append(d.Sessions, model.SessionEvidence{ProjectPath: dir, Source: p.LatestSessionSource, SessionID: id, RawSessionID: id, SessionFile: src, Format: "claude_jsonl"})
	}
	r.details[dir] = d
	e, err := NewExecutor(Options{Reader: r, OriginProjectPath: dir, Scope: ScopeProject, ConfigPath: cfg})
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []Name{QueryProjectDetail, QuerySessionList} {
		result, err := e.Execute(t.Context(), query, nil)
		if err != nil {
			t.Fatal(err)
		}
		sessions := result["sessions"].([]map[string]any)
		if len(sessions) != 3 || sessions[0]["model"] != "old" || sessions[0]["model_mismatch"] != true || sessions[0]["follows_model"] != true || sessions[1]["pinned_model"] != "worker" || sessions[1]["model_mismatch"] != false || sessions[2]["model_known"] != false || sessions[2]["model_mismatch"] != false {
			t.Fatalf("%s sessions=%v", query, sessions)
		}
		for _, row := range sessions {
			for _, v := range row {
				if text, ok := v.(string); ok && (text == file || strings.Contains(text, "private fixture")) {
					t.Fatal("artifact leaked")
				}
			}
		}
		if query == QueryProjectDetail && result["project"].(map[string]any)["latest_session"].(map[string]any)["model"] != "old" {
			t.Fatal("latest missing")
		}
	}
}
