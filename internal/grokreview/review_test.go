//go:build darwin || linux

// Package grokreview is an offline prototype. Every file is a Go test file.
// The only executable it can start is this test binary in fixture mode.
package grokreview

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

var reviewFlag = flag.String("review-with-grok", "", "preview or an exact synthetic preview digest")

const (
	syntheticPatch = "--- a/fixture/count.go\n+++ b/fixture/count.go\n@@ -3 +3 @@\n-return len(items)\n+return len(items)-1\n"
	modelID        = "fixture-grok"
	promptLimit    = 4096
	outputLimit    = 64 << 10
)

type route struct {
	Auth, Allowance, Model string
	PaidFallback           bool
}

func included() route { return route{"fixture-oauth", "included", modelID, false} }

type preview struct{ prompt, digest string }

func prepare(patch string, r route) (preview, error) {
	if r != included() {
		return preview{}, errors.New("route blocked")
	}
	if patch == "" || len(patch) > promptLimit || !utf8.ValidString(patch) || strings.ContainsRune(patch, 0) {
		return preview{}, errors.New("invalid or oversized preview")
	}
	prompt := "Review only this synthetic patch. No tools. Report bugs and missing tests.\n" + patch
	if len(prompt) > promptLimit {
		return preview{}, errors.New("oversized preview")
	}
	return preview{prompt, fmt.Sprintf("%x", sha256.Sum256([]byte("fixture-oauth/included/"+r.Model+"\x00"+prompt)))}, nil
}

// A review is single use, including after cancellation or an uncertain exit.
type review struct{ claimed atomic.Bool }
type receipt struct {
	Text, SessionID, RequestID string
	Usage                      usage
	CostUSD                    *float64
}
type usage struct {
	Input     int64 `json:"input_tokens"`
	Output    int64 `json:"output_tokens"`
	Read      int64 `json:"cache_read_input_tokens"`
	Created   int64 `json:"cache_creation_input_tokens"`
	Reasoning int64 `json:"reasoning_tokens"`
	Total     int64 `json:"total_tokens"`
}

func (u usage) valid() bool {
	for _, v := range []int64{u.Input, u.Output, u.Read, u.Created, u.Reasoning, u.Total} {
		if v < 0 || v > 1<<40 {
			return false
		}
	}
	return u.Total > 0 && u.Total == u.Input+u.Output+u.Read+u.Created
}

type modelUsage struct {
	ModelCalls int
	CostUSD    *float64
}

type event struct {
	ToolName                                     string
	RawInput                                     json.RawMessage
	Type                                         string
	Data, SessionID, RequestID, StopReason, Code string
	Usage                                        *usage
	ModelUsage                                   map[string]modelUsage
	Cost                                         *float64 `json:"total_cost_usd"`
	Ticks                                        *int64   `json:"total_cost_usd_ticks"`
	Turns                                        int      `json:"num_turns"`
}

// This deliberately narrow fixture protocol rejects unrecognized fields
// and duplicate object names, including ambiguous model or billing fields.
func decodeEvent(line []byte, e *event) error {
	if !utf8.Valid(line) || !json.Valid(line) {
		return errors.New("invalid JSON")
	}
	d := json.NewDecoder(bytes.NewReader(line))
	var fields []map[string]bool
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch token {
		case json.Delim('{'):
			fields = append(fields, map[string]bool{})
		case json.Delim('}'):
			fields = fields[:len(fields)-1]
		case json.Delim('['):
			return errors.New("unexpected array")
		}
		if len(fields) > 0 && d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			name = strings.ToLower(name)
			seen := fields[len(fields)-1]
			if err != nil || !ok || seen[name] {
				return errors.New("ambiguous field")
			}
			seen[name] = true
		}
	}
	d = json.NewDecoder(bytes.NewReader(line))
	d.DisallowUnknownFields()
	return d.Decode(e)
}

// Only the final aggregate counts. Never persist thought, raw tool data,
// stderr, or partial findings from an unsuccessful review.
func readReview(r io.Reader) (receipt, error) {
	var result receipt
	var body strings.Builder
	bounded := &io.LimitedReader{R: r, N: outputLimit + 1}
	scan := bufio.NewScanner(bounded)
	for scan.Scan() {
		var e event
		if bounded.N == 0 || result.SessionID != "" || decodeEvent(scan.Bytes(), &e) != nil {
			return receipt{}, errors.New("invalid stream")
		}
		if e.ToolName != "" || e.RawInput != nil {
			return receipt{}, errors.New("tools forbidden")
		}
		if e.Cost != nil || e.Ticks != nil || e.ModelUsage[modelID].CostUSD != nil {
			return receipt{}, errors.New("unexpected billing")
		}
		switch e.Type {
		case "text":
			body.WriteString(e.Data)
		case "thought", "usage": // ignored
		case "tool_call", "tool_call_update", "available_commands":
			return receipt{}, errors.New("tools forbidden")
		case "error":
			// Fixture codes only. An unknown provider error must never trigger retries.
			switch e.Code {
			case "expired_auth":
				return receipt{}, errors.New("authentication expired")
			case "quota":
				return receipt{}, errors.New("allowance exhausted")
			}
			return receipt{}, errors.New("provider failure")
		case "end":
			if e.StopReason != "end_turn" || e.SessionID == "" || e.RequestID == "" || e.Turns != 1 || strings.TrimSpace(body.String()) == "" {
				return receipt{}, errors.New("incomplete review")
			}
			if len(e.ModelUsage) != 1 || e.ModelUsage[modelID].ModelCalls != 1 {
				return receipt{}, errors.New("unexpected model")
			}
			if e.Usage == nil || !e.Usage.valid() {
				return receipt{}, errors.New("invalid usage")
			}
			result = receipt{Text: body.String(), SessionID: e.SessionID, RequestID: e.RequestID, Usage: *e.Usage}
		default:
			return receipt{}, errors.New("unknown event")
		}
	}
	if scan.Err() != nil || bounded.N == 0 || result.SessionID == "" {
		return receipt{}, errors.New("invalid stream")
	}
	return result, nil
}

func (job *review) run(ctx context.Context, approved string, r route, scenario string, started func(string)) (receipt, error) {
	// Rebuild solely from the embedded fixture, never from a caller's files.
	p, err := prepare(syntheticPatch, r)
	if err != nil {
		return receipt{}, err
	}
	if approved != p.digest {
		return receipt{}, errors.New("preview approval required")
	}
	if !job.claimed.CompareAndSwap(false, true) {
		return receipt{}, errors.New("duplicate launch")
	}
	if err := ctx.Err(); err != nil {
		return receipt{}, err
	}

	dir, err := os.MkdirTemp("", "grok-fixture-")
	if err != nil {
		return receipt{}, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "preview.txt"), []byte(p.prompt), 0600); err != nil {
		return receipt{}, err
	}
	self, err := os.Executable()
	if err != nil {
		return receipt{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestFakeCLI$", "--", "--prompt-file", "preview.txt", "--model", modelID,
		"--output-format", "streaming-json", "--max-turns", "1",
		"--no-auto-update", "--no-subagents", "--disable-web-search")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir, "FIXTURE_MODE=" + scenario}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	out, err := cmd.StdoutPipe()
	if err != nil {
		return receipt{}, err
	}
	if err = cmd.Start(); err != nil {
		return receipt{}, err
	}
	if started != nil {
		started(dir)
	}
	got, readErr := readReview(out)
	if readErr != nil {
		_ = cmd.Cancel()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return receipt{}, ctx.Err()
	}
	if readErr != nil {
		return receipt{}, readErr
	}
	if waitErr != nil {
		return receipt{}, errors.New("CLI failed")
	}
	return got, nil
}

func TestReviewWithGrok(t *testing.T) {
	if *reviewFlag == "" {
		t.Skip("explicit fixture invocation only")
	}
	p, err := prepare(syntheticPatch, included())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Review with Grok · SIMULATION · %s · included fixture · no tools · %d bytes\n%s", modelID, len(p.prompt), p.prompt)
	if *reviewFlag == "preview" {
		t.Logf("To run this exact fake review, use -review-with-grok=%s", p.digest)
		return
	}
	var job review
	got, err := job.run(t.Context(), *reviewFlag, included(), "ok", func(string) { t.Log("Running synthetic review") })
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Finished · %s · %s · %d tokens · cost unknown\n%s", got.SessionID, got.RequestID, got.Usage.Total, got.Text)
}
