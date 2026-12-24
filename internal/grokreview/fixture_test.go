//go:build darwin || linux

package grokreview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

// This helper implements a small subset of the documented streaming-json
// protocol. It has no network client, shell, tool dispatcher or login path.
func TestFakeCLI(t *testing.T) {
	mode := os.Getenv("FIXTURE_MODE")
	if mode == "" {
		t.Skip("subprocess only")
	}
	if mode == "sleep" {
		time.Sleep(20 * time.Second)
		os.Exit(1)
	}
	want := []string{"--", "--prompt-file", "preview.txt", "--model", modelID,
		"--output-format", "streaming-json", "--max-turns", "1",
		"--no-auto-update", "--no-subagents", "--disable-web-search"}
	if len(os.Args) < 2 || !reflect.DeepEqual(os.Args[2:], want) {
		os.Exit(2)
	}
	for _, value := range os.Environ() {
		name, _, _ := strings.Cut(value, "=")
		if name != "HOME" && name != "TMPDIR" && name != "FIXTURE_MODE" {
			os.Exit(3)
		}
	}
	cwd, _ := os.Getwd()
	home, _ := filepath.EvalSymlinks(os.Getenv("HOME"))
	if cwd != home || !strings.HasPrefix(filepath.Base(cwd), "grok-fixture-") {
		os.Exit(4)
	}
	dir, err := os.Stat(".")
	if err != nil || dir.Mode().Perm() != 0700 {
		os.Exit(5)
	}
	list, err := os.ReadDir(".")
	if err != nil || len(list) != 1 || list[0].Name() != "preview.txt" {
		os.Exit(6)
	}
	info, err := list[0].Info()
	if err != nil || info.Mode().Perm() != 0600 || !info.Mode().IsRegular() {
		os.Exit(7)
	}
	p, _ := prepare(syntheticPatch, included())
	raw, err := os.ReadFile("preview.txt")
	if err != nil || string(raw) != p.prompt {
		os.Exit(8)
	}
	fmt.Fprintln(os.Stderr, "discard-private-stderr")
	fmt.Println(`{"type":"thought","data":"discard-private-thought"}`)
	fmt.Println(`{"type":"usage","usage":{"input_tokens":10,"output_tokens":5}}`)
	fmt.Println(`{"type":"text","data":"fixture/count.go:3 "}`)
	fmt.Println(`{"type":"text","data":"Empty input now returns -1. Add an empty-input test."}`)
	end := `{"type":"end","sessionId":"fake-session","requestId":"fake-request","stopReason":"end_turn","num_turns":1,"modelUsage":{"fixture-grok":{"modelCalls":1}},"usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":3,"cache_creation_input_tokens":2,"reasoning_tokens":2,"total_tokens":20}}`
	switch mode {
	case "ok":
	case "malformed":
		fmt.Println("{")
		os.Exit(0)
	case "expired_auth", "quota":
		fmt.Printf("{\"type\":\"error\",\"code\":%q}\n", mode)
		os.Exit(1)
	case "tool":
		fmt.Println(`{"type":"tool_call","toolName":"read_file","rawInput":"private"}`)
		time.Sleep(20 * time.Second)
	case "oversize":
		fmt.Println(strings.Repeat("x", outputLimit+1))
		os.Exit(0)
	case "paid":
		end = strings.Replace(end, `"end"`, `"end","total_cost_usd":0.1`, 1)
	case "model cost":
		end = strings.Replace(end, `"modelCalls":1`, `"modelCalls":1,"costUSD":0.2`, 1)
	case "duplicate route":
		end = strings.Replace(end, `"modelUsage":`, `"modelUsage":{"paid":{}},"modelUsage":`, 1)
	case "other":
		end = strings.Replace(end, modelID, "fallback", 1)
	case "limit":
		end = strings.Replace(end, "end_turn", "max_tokens", 1)
	case "wrong total":
		end = strings.Replace(end, ":20", ":22", 1)
	case "duplicate end":
		fmt.Println(end)
	case "exit":
		fmt.Println(end)
		os.Exit(1)
	case "hang":
		self, err := os.Executable()
		if err != nil {
			os.Exit(9)
		}
		child := exec.Command(self, "-test.run=^TestFakeCLI$")
		child.Env = []string{"FIXTURE_MODE=sleep"}
		if err := child.Start(); err != nil {
			os.Exit(10)
		}
		if os.WriteFile("pids", []byte(fmt.Sprintf("%d %d", os.Getpid(), child.Process.Pid)), 0600) != nil {
			os.Exit(11)
		}
		time.Sleep(20 * time.Second)
	default:
		os.Exit(12)
	}
	fmt.Println(end)
	os.Exit(0)
}

func TestFixtureBoundaries(t *testing.T) {
	p, err := prepare(syntheticPatch, included())
	if err != nil || !strings.Contains(p.prompt, syntheticPatch) {
		t.Fatal(err)
	}
	for _, payload := range []string{"", "a\x00b", strings.Repeat("x", promptLimit), "\xff"} {
		if _, err := prepare(payload, included()); err == nil {
			t.Fatal("unsafe preview")
		}
	}
	var job review
	forbidden := func(string) { t.Fatal("unexpected launch") }
	changed, _ := prepare(syntheticPatch+"changed", included())
	for _, approval := range []string{"", changed.digest} {
		if _, err := job.run(t.Context(), approval, included(), "ok", forbidden); err == nil {
			t.Fatal("stale or absent consent")
		}
	}
	for _, route := range []route{{}, {"api", "included", modelID, false}, {"fixture-oauth", "paid", modelID, false}, {"fixture-oauth", "unknown", modelID, false}, {"fixture-oauth", "included", modelID, true}, {"fixture-oauth", "included", "other", false}} {
		if _, err := job.run(t.Context(), p.digest, route, "ok", forbidden); err == nil {
			t.Fatal("unsafe route")
		}
	}
	t.Setenv("LCR_FIXTURE_PARENT_ONLY", "must not propagate")
	var path string
	got, err := job.run(t.Context(), p.digest, included(), "ok", func(dir string) { path = dir })
	if err != nil {
		t.Fatal(err)
	}
	if got.SessionID != "fake-session" || got.RequestID != "fake-request" || got.Text != "fixture/count.go:3 Empty input now returns -1. Add an empty-input test." ||
		got.CostUSD != nil || got.Usage != (usage{10, 5, 3, 2, 2, 20}) {
		t.Fatalf("invalid receipt %+v", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("scratch retained")
	}
	if _, err := job.run(t.Context(), p.digest, included(), "ok", forbidden); err == nil {
		t.Fatal("approval replayed")
	}
}

func TestFixtureFailures(t *testing.T) {
	for scenario, want := range map[string]string{
		"expired_auth":    "authentication expired",
		"quota":           "allowance exhausted",
		"malformed":       "invalid stream",
		"tool":            "tools forbidden",
		"oversize":        "invalid stream",
		"paid":            "unexpected billing",
		"other":           "unexpected model",
		"limit":           "incomplete review",
		"wrong total":     "invalid usage",
		"duplicate end":   "invalid stream",
		"exit":            "CLI failed",
		"model cost":      "unexpected billing",
		"duplicate route": "invalid stream",
	} {
		t.Run(scenario, func(t *testing.T) {
			p, _ := prepare(syntheticPatch, included())
			var job review
			var path string
			got, err := job.run(t.Context(), p.digest, included(), scenario, func(dir string) { path = dir })
			if err == nil || err.Error() != want || got != (receipt{}) {
				t.Fatal(got, err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("scratch retained")
			}
		})
	}
}

func TestFixtureCancelProcessGroup(t *testing.T) {
	p, _ := prepare(syntheticPatch, included())
	var job review
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		_, err := job.run(ctx, p.digest, included(), "hang", func(dir string) { started <- dir })
		done <- err
	}()
	var path string
	select {
	case path = <-started:
	case err := <-done:
		t.Fatal(err)
	}
	var pid, child int
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		raw, _ := os.ReadFile(filepath.Join(path, "pids"))
		if n, _ := fmt.Sscan(string(raw), &pid, &child); n == 2 && child > 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 1 || child <= 1 {
		t.Fatal("process fixture failed")
	}
	if _, err := job.run(ctx, p.digest, included(), "ok", nil); err == nil || err.Error() != "duplicate launch" {
		t.Fatal("duplicate accepted")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, id := range []int{pid, child} {
		for time.Now().Before(deadline) && syscall.Kill(id, 0) == nil {
			time.Sleep(20 * time.Millisecond)
		}
		if !errors.Is(syscall.Kill(id, 0), syscall.ESRCH) {
			t.Fatalf("fixture process %d remains", id)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("scratch retained")
	}
}
