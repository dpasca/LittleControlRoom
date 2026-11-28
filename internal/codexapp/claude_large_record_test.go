package codexapp

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A Read of a large PDF stores its base64 twice in one record, which exceeded
// the former 16 MiB line limit both on stream-json and in the saved transcript.
func largeClaudeToolResultRecord() string {
	data := strings.Repeat("A", 9<<20)
	return `{"type":"user","uuid":"u-pdf","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_pdf","content":[{"type":"document","source":{"type":"base64","data":"` +
		data + `"}}]}]},"toolUseResult":{"type":"pdf","file":{"base64":"` + data + `"}}}`
}

const largeRecordFollowingReply = `{"type":"assistant","uuid":"a-1","message":{"id":"msg_after","role":"assistant","content":[{"type":"text","text":"reply after the PDF"}]}}`

func TestClaudeStdoutContinuesPastLargeRecord(t *testing.T) {
	session := &claudeCodeSession{
		assistantBlocks: make(map[string]map[string]struct{}),
		toolCalls:       make(map[string]claudeToolCall),
		toolResults:     make(map[string]struct{}),
	}
	stream := strings.NewReader(largeClaudeToolResultRecord() + "\n" + largeRecordFollowingReply + "\n")
	if err := session.readClaudeStdout(stream); err != nil {
		t.Fatal(err)
	}
	if rest, _ := io.ReadAll(stream); len(rest) != 0 {
		t.Fatalf("%d bytes left unread in the provider pipe", len(rest))
	}
	assertClaudeEntryText(t, session.entries, "reply after the PDF")
}

func TestClaudeTranscriptReloadsLargeRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	body := largeClaudeToolResultRecord() + "\n" + largeRecordFollowingReply + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	session := &claudeCodeSession{sessionFile: path, started: true}
	if err := session.loadTranscriptLocked(); err != nil {
		t.Fatal(err)
	}
	assertClaudeEntryText(t, session.entries, "reply after the PDF")
}

func assertClaudeEntryText(t *testing.T, entries []TranscriptEntry, want string) {
	t.Helper()
	for _, entry := range entries {
		if strings.Contains(entry.Text, want) {
			return
		}
	}
	t.Fatalf("no transcript entry contains %q among %d entries", want, len(entries))
}
