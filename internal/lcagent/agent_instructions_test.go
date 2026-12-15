package lcagent

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"lcroom/internal/agentinstructions"
)

func TestAgentInstructionsPrivateRequestCopy(t *testing.T) {
	isolateSkillHomes(t)
	root := t.TempDir()
	cfg := filepath.Join(t.TempDir(), "host.toml")
	const sentinel = "fake-private-sentinel"
	if err := os.WriteFile(agentinstructions.Path(cfg), []byte(sentinel), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("native-project-text"), 0600); err != nil {
		t.Fatal(err)
	}
	body, err := agentinstructions.Snapshot(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path, err := agentinstructions.Stage(body)
	if err != nil {
		t.Fatal(err)
	}
	defer agentinstructions.Remove(path)
	var calls atomic.Int32
	server := newModelCatalogTestServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil || strings.Count(string(data), sentinel) != 1 || !strings.Contains(string(data), "native-project-text") {
			t.Error("missing, repeated, or displaced guidance")
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"test","model":"deepseek/test-model","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"done from model"}}]}`)
	}))
	defer server.Close()
	t.Setenv("OPENROUTER_API_KEY", "test-key")
	t.Setenv("OPENROUTER_BASE_URL", server.URL)
	for _, readOnly := range []bool{false, true} {
		dataDir := t.TempDir()
		var stream bytes.Buffer
		args := []string{"--cwd", root, "--data-dir", dataDir, "--approval-mode", "ask", "--lcr-guidance-file", path, "--auto", "off", "--output", "stream-json", "--provider", "openrouter", "--model", "deepseek/test-model", "--max-turns", "2", "answer directly"}
		if err := runExecWithOptions(args, &stream, execRunOptions{CommandName: "exec", ReadOnlyTools: readOnly}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(stream.String(), sentinel) {
			t.Fatal("guidance in stream")
		}
		err := filepath.WalkDir(dataDir, func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(file)
			if bytes.Contains(data, []byte(sentinel)) {
				t.Error("guidance in saved state", d.Name())
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("provider requests %d", calls.Load())
	}
}
