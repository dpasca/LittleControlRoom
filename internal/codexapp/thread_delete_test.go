package codexapp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const threadDeleteHelperEnv = "LCROOM_THREAD_DELETE_HELPER"
const threadDeleteBlockEnv = "LCROOM_THREAD_DELETE_BLOCK"
const threadDeleteFailEnv = "LCROOM_THREAD_DELETE_FAIL"

func TestMain(m *testing.M) {
	// The cleanup client probes its executable before starting app-server.
	// Answer that probe instead of recursively running this test suite.
	if os.Getenv(threadDeleteHelperEnv) == "1" && len(os.Args) > 2 && os.Args[1] == "features" && os.Args[2] == "list" {
		fmt.Println("code_mode_host experimental false")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestDeleteThreadsUsesAppServerThreadDelete(t *testing.T) {
	codexHome := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "requests.log")
	original := newThreadAdminCommand
	newThreadAdminCommand = func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=TestThreadDeleteHelperProcess")
		cmd.Env = append(os.Environ(), threadDeleteHelperEnv+"=1", "LCROOM_THREAD_DELETE_LOG="+logPath)
		return cmd
	}
	t.Cleanup(func() { newThreadAdminCommand = original })

	deleted, err := DeleteThreads(context.Background(), codexHome, []string{"thread-a", "thread-b"})
	if err != nil {
		t.Fatalf("DeleteThreads() error = %v", err)
	}
	if strings.Join(deleted, ",") != "thread-a,thread-b" {
		t.Fatalf("deleted ids = %#v", deleted)
	}
	requests, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read helper requests: %v", err)
	}
	got := strings.Fields(string(requests))
	want := []string{"initialize", "initialized", "thread/delete:thread-a", "thread/delete:thread-b"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("app-server requests = %#v, want %#v", got, want)
	}
}

func TestWithThreadDeleteClientsReuseProvidersAfterIndividualRefusal(t *testing.T) {
	home := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "requests.log")
	original := newThreadAdminCommand
	newThreadAdminCommand = func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=TestThreadDeleteHelperProcess")
		cmd.Env = append(os.Environ(), threadDeleteHelperEnv+"=1", "LCROOM_THREAD_DELETE_LOG="+logPath)
		return cmd
	}
	t.Cleanup(func() { newThreadAdminCommand = original })

	ctx := context.Background()
	err := WithThreadDeleteClients(home, func(delete CheckedThreadDelete) error {
		check := func(_ context.Context, id string) error {
			if id == "reopened" {
				return errors.New("conversation was reopened")
			}
			return nil
		}
		deleted, err := delete(ctx, []string{"first", "reopened", "thread-fail", "sibling"}, check, nil)
		if strings.Join(deleted, ",") != "first,sibling" || !IsThreadDeleteRejected(err) {
			t.Fatalf("first receipt = %v, %v", deleted, err)
		}
		deleted, err = delete(ctx, []string{"last"}, nil, nil)
		if strings.Join(deleted, ",") != "last" || err != nil {
			t.Fatalf("last receipt = %v, %v", deleted, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Fields(string(data))
	slices.Sort(got)
	starts := strings.Count(string(data), "initialize\n")
	if starts < 1 || starts > 4 {
		t.Fatalf("started %d providers", starts)
	}
	var want []string
	for range starts {
		want = append(want, "initialize", "initialized")
	}
	want = append(want, "thread/delete:first", "thread/delete:last", "thread/delete:sibling", "thread/delete:thread-fail")
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("provider requests = %v, want %v", got, want)
	}
}

func TestResolveCodexLaunchDefaultUsesNativeConfigAndCatalog(t *testing.T) {
	project := t.TempDir()
	for _, tt := range []struct {
		name string
		pin  string
		want CodexLaunchDefault
	}{
		{"recommended model", "", CodexLaunchDefault{Model: "catalog-model", ReasoningEffort: "high"}},
		{"configured model", "custom-model", CodexLaunchDefault{Model: "custom-model", ReasoningEffort: "high", ConfiguredModel: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "requests.log")
			original := newThreadAdminCommand
			t.Cleanup(func() { newThreadAdminCommand = original })
			newThreadAdminCommand = func() *exec.Cmd {
				cmd := exec.Command(os.Args[0], "-test.run=TestThreadDeleteHelperProcess")
				cmd.Env = append(os.Environ(), threadDeleteHelperEnv+"=1", "LCROOM_THREAD_DELETE_LOG="+logPath, "LCROOM_TEST_CODEX_MODEL="+tt.pin)
				return cmd
			}

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			got, err := ResolveCodexLaunchDefault(ctx, t.TempDir(), project)
			if err != nil || got != tt.want {
				t.Fatalf("ResolveCodexLaunchDefault() = %+v, %v, want %+v", got, err, tt.want)
			}
			requests, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			want := "initialize\ninitialized\nconfig/read:" + project + "\n"
			if tt.pin == "" {
				want += "model/list\nmodel/list\n"
			}
			if string(requests) != want {
				t.Fatalf("app-server requests = %q, want %q", requests, want)
			}
		})
	}
}

func TestDeleteThreadsCancellationStopsBlockedAppServer(t *testing.T) {
	codexHome := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "requests.log")
	original := newThreadAdminCommand
	newThreadAdminCommand = func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=TestThreadDeleteHelperProcess")
		cmd.Env = append(os.Environ(),
			threadDeleteHelperEnv+"=1",
			threadDeleteBlockEnv+"=1",
			"LCROOM_THREAD_DELETE_LOG="+logPath,
		)
		return cmd
	}
	t.Cleanup(func() { newThreadAdminCommand = original })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type deleteResponse struct {
		deleted []string
		err     error
	}
	done := make(chan deleteResponse, 1)
	go func() {
		deleted, err := DeleteThreads(ctx, codexHome, []string{"thread-blocked"})
		done <- deleteResponse{deleted: deleted, err: err}
	}()

	requestDeadline := time.Now().Add(3 * time.Second)
	for {
		requests, _ := os.ReadFile(logPath)
		if strings.Contains(string(requests), "thread/delete:thread-blocked") {
			break
		}
		if time.Now().After(requestDeadline) {
			cancel()
			t.Fatal("blocked app-server did not receive thread/delete")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()

	select {
	case response := <-done:
		if !errors.Is(response.err, context.Canceled) {
			t.Fatalf("DeleteThreads() cancellation error = %v", response.err)
		}
		if len(response.deleted) != 0 {
			t.Fatalf("deleted ids before canceled response = %#v", response.deleted)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("DeleteThreads() did not stop after cancellation")
	}
}

func TestThreadDeleteClientsCancelInFlightAndSkipQueue(t *testing.T) {
	home := t.TempDir()
	logPath := filepath.Join(home, "requests.log")
	original := newThreadAdminCommand
	newThreadAdminCommand = func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=TestThreadDeleteHelperProcess")
		cmd.Env = append(os.Environ(), threadDeleteHelperEnv+"=1", threadDeleteBlockEnv+"=1", "LCROOM_THREAD_DELETE_LOG="+logPath)
		return cmd
	}
	t.Cleanup(func() { newThreadAdminCommand = original })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	observed := make(chan int, 1)
	go func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				observed <- 0
				return
			case <-ticker.C:
				data, _ := os.ReadFile(logPath)
				if count := strings.Count(string(data), "thread/delete:"); count >= 4 {
					observed <- count
					cancel()
					return
				}
			}
		}
	}()
	var started []string
	err := WithThreadDeleteClients(home, func(delete CheckedThreadDelete) error {
		deleted, err := delete(ctx, []string{"a", "b", "c", "d", "queued"}, nil, func(p ThreadDeleteProgress) {
			started = append(started, p.ThreadID)
		})
		if len(deleted) != 0 {
			t.Fatalf("unexpected completed roots %v", deleted)
		}
		return err
	})
	cancel()
	if count := <-observed; count != 4 || !errors.Is(err, context.Canceled) || strings.Join(started, ",") != "a,b,c,d" {
		t.Fatalf("started %v, saw %d requests, error %v", started, count, err)
	}
}

func TestThreadDeleteHelperProcess(t *testing.T) {
	if os.Getenv(threadDeleteHelperEnv) != "1" {
		return
	}
	if detail := os.Getenv(threadDeleteFailEnv); detail != "" {
		fmt.Fprintln(os.Stderr, detail)
		os.Exit(1)
	}
	logPath := os.Getenv("LCROOM_THREAD_DELETE_LOG")
	scanner := bufio.NewScanner(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	attempts := 0
	for scanner.Scan() {
		var request struct {
			ID     json.RawMessage        `json:"id"`
			Method string                 `json:"method"`
			Params map[string]interface{} `json:"params"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			continue
		}
		entry := request.Method
		if request.Method == "thread/delete" {
			entry += ":" + fmt.Sprint(request.Params["threadId"])
		}
		if request.Method == "config/read" {
			entry += ":" + fmt.Sprint(request.Params["cwd"])
		}
		file, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = fmt.Fprintln(file, entry)
			_ = file.Close()
		}
		if len(request.ID) == 0 {
			continue
		}
		if request.Method == "thread/delete" {
			attempts++
			lockCount, _ := strconv.Atoi(os.Getenv("LCROOM_THREAD_DELETE_LOCK_COUNT"))
			if attempts <= lockCount {
				_ = encoder.Encode(map[string]any{"id": request.ID, "error": map[string]any{"code": -32000, "message": "failed to delete app-server state: error returned from database: (code: 5) database is locked"}})
				continue
			}
		}
		if request.Method == "thread/delete" && request.Params["threadId"] == "thread-fail" {
			fmt.Fprintln(os.Stderr, "old warning: database is locked")
			_ = encoder.Encode(map[string]any{"id": request.ID, "error": map[string]any{"code": -32000, "message": "delete rejected"}})
			continue
		}
		if request.Method == "thread/delete" && os.Getenv(threadDeleteBlockEnv) == "1" {
			continue
		}

		result := map[string]any{}
		switch request.Method {
		case "config/read":
			result["config"] = map[string]any{"model": os.Getenv("LCROOM_TEST_CODEX_MODEL"), "model_reasoning_effort": "high"}
		case "model/list":
			if request.Params["cursor"] == "next" {
				result["data"] = []modelListEntry{{Model: "catalog-model", IsDefault: true}}
			} else {
				result["data"] = []modelListEntry{{Model: "other-model"}}
				result["nextCursor"] = "next"
			}
		}
		_ = encoder.Encode(map[string]interface{}{
			"id":     json.RawMessage(request.ID),
			"result": result,
		})
	}
}

func TestDeleteThreadsSerialProgressAndClientReuse(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "requests.log")
	original := newThreadAdminCommand
	newThreadAdminCommand = func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=TestThreadDeleteHelperProcess")
		cmd.Env = append(os.Environ(), threadDeleteHelperEnv+"=1", "LCROOM_THREAD_DELETE_LOG="+logPath)
		return cmd
	}
	t.Cleanup(func() { newThreadAdminCommand = original })
	ids := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}
	active, peak, completed := 0, 0, 0
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	deleted, err := DeleteThreadsWithProgress(ctx, t.TempDir(), ids, func(p ThreadDeleteProgress) {
		if p.Completed {
			active--
			completed++
		} else {
			active++
			peak = max(peak, active)
		}
		if active < 0 || active > 1 {
			t.Errorf("active roots = %d", active)
		}
	})
	if err != nil || strings.Join(deleted, ",") != strings.Join(ids, ",") || peak != 1 || completed != len(ids) || active != 0 {
		t.Fatalf("deleted=%v error=%v peak=%d completed=%d active=%d", deleted, err, peak, completed, active)
	}
	data, err := os.ReadFile(logPath)
	if err != nil || strings.Count(string(data), "initialize\n") != 1 {
		t.Fatalf("expected one reused client: %s (%v)", data, err)
	}
}

func TestDeleteThreadsCancellationStopsQueuedRoots(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "requests.log")
	original := newThreadAdminCommand
	newThreadAdminCommand = func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=TestThreadDeleteHelperProcess")
		cmd.Env = append(os.Environ(), threadDeleteHelperEnv+"=1", threadDeleteBlockEnv+"=1", "LCROOM_THREAD_DELETE_LOG="+logPath)
		return cmd
	}
	t.Cleanup(func() { newThreadAdminCommand = original })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := 0
	deleted, err := DeleteThreadsWithProgress(ctx, t.TempDir(), []string{"a", "b", "c", "d", "queued-e", "queued-f"}, func(p ThreadDeleteProgress) {
		started++
		if started == 1 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || len(deleted) != 0 || started != 1 {
		t.Fatalf("deleted=%v error=%v started=%d", deleted, err, started)
	}
	data, _ := os.ReadFile(logPath)
	if strings.Contains(string(data), "queued-") {
		t.Fatalf("queued deletion started after cancellation: %s", data)
	}
}

func TestDeleteThreadsWorkerErrorCancelsSiblings(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "requests.log")
	original := newThreadAdminCommand
	newThreadAdminCommand = func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=TestThreadDeleteHelperProcess")
		cmd.Env = append(os.Environ(), threadDeleteHelperEnv+"=1", threadDeleteBlockEnv+"=1", "LCROOM_THREAD_DELETE_LOG="+logPath)
		return cmd
	}
	t.Cleanup(func() { newThreadAdminCommand = original })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	deleted, err := deleteThreads(ctx, t.TempDir(), []string{"blocked", "thread-fail", "queued"}, 2, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "delete rejected") || errors.Is(err, context.Canceled) || len(deleted) != 0 {
		t.Fatalf("deleted=%v error=%v", deleted, err)
	}
	data, _ := os.ReadFile(logPath)
	if strings.Contains(string(data), "thread/delete:queued") {
		t.Fatalf("queued request started after failure: %s", data)
	}
}

func TestThreadAdminStdoutClosesBeforeStderr(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &threadAdminClient{
			stdin:      &recordingWriteCloser{},
			messages:   make(chan rpcEnvelope),
			stderrDone: make(chan struct{}),
		}
		close(client.messages)
		result := make(chan error, 1)
		go func() {
			_, err := client.call(context.Background(), "initialize", nil)
			result <- err
		}()
		synctest.Wait()
		client.readStderr(strings.NewReader("late diagnostic\n"))
		close(client.stderrDone)
		if err := <-result; err == nil || !strings.Contains(err.Error(), "late diagnostic") {
			t.Fatalf("expected stderr after stdout EOF, got %v", err)
		}
	})
}

func TestDeleteThreadsReportsStderrFromImmediateAppServerExit(t *testing.T) {
	const detail = "codex: no authentication configured"
	original := newThreadAdminCommand
	newThreadAdminCommand = func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=TestThreadDeleteHelperProcess")
		cmd.Env = append(os.Environ(), threadDeleteHelperEnv+"=1", threadDeleteFailEnv+"="+detail)
		return cmd
	}
	t.Cleanup(func() { newThreadAdminCommand = original })

	// The app-server exits before answering initialize, so its stderr is the
	// only explanation available; cmd.Wait must not close the pipe first.
	deleted, err := DeleteThreads(context.Background(), t.TempDir(), []string{"thread-a"})
	if err == nil {
		t.Fatalf("DeleteThreads() error = nil, want failure; deleted=%#v", deleted)
	}
	if len(deleted) != 0 {
		t.Fatalf("deleted ids = %#v, want none", deleted)
	}
	if !strings.Contains(err.Error(), detail) {
		t.Fatalf("error = %v, want it to carry app-server stderr %q", err, detail)
	}
}

func TestDeleteThreadsLockRetries(t *testing.T) {
	for _, tc := range []struct {
		name          string
		locks         int
		cancel        bool
		reopened      bool
		wantAttempts  int
		wantCompleted int
	}{
		{name: "transient", locks: 2, wantAttempts: 3, wantCompleted: 1},
		{name: "exhausted", locks: 10, wantAttempts: 5},
		{name: "cancel backoff", locks: 10, cancel: true, wantAttempts: 1},
		{name: "reopened during backoff", locks: 10, reopened: true, wantAttempts: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "requests.log")
			original := newThreadAdminCommand
			newThreadAdminCommand = func() *exec.Cmd {
				cmd := exec.Command(os.Args[0], "-test.run=TestThreadDeleteHelperProcess")
				cmd.Env = append(os.Environ(), threadDeleteHelperEnv+"=1", "LCROOM_THREAD_DELETE_LOG="+logPath,
					"LCROOM_THREAD_DELETE_LOCK_COUNT="+strconv.Itoa(tc.locks))
				return cmd
			}
			t.Cleanup(func() { newThreadAdminCommand = original })
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if tc.cancel {
				go func() {
					for ctx.Err() == nil {
						data, _ := os.ReadFile(logPath)
						if strings.Contains(string(data), "thread/delete:") {
							cancel()
							return
						}
						time.Sleep(5 * time.Millisecond)
					}
				}()
			}
			starts, completions := 0, 0
			checks := 0
			reopened := errors.New("conversation was reopened")
			check := func(context.Context, string) error {
				checks++
				if tc.reopened && checks > 1 {
					return reopened
				}
				return nil
			}
			deleted, err := DeleteThreadsWithCheck(ctx, t.TempDir(), []string{"root"}, check, func(p ThreadDeleteProgress) {
				if p.Completed {
					completions++
				} else {
					starts++
				}
			})
			if starts != 1 || completions != tc.wantCompleted || len(deleted) != tc.wantCompleted {
				t.Fatalf("starts=%d completions=%d deleted=%v", starts, completions, deleted)
			}
			if tc.cancel {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("error=%v", err)
				}
			} else if tc.reopened {
				if !errors.Is(err, reopened) {
					t.Fatalf("error=%v, want safety refusal", err)
				}
			} else if tc.wantCompleted > 0 {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "after 5 attempts") {
				t.Fatalf("error=%v", err)
			}
			data, _ := os.ReadFile(logPath)
			if got := strings.Count(string(data), "thread/delete:"); got != tc.wantAttempts {
				t.Fatalf("attempts=%d want=%d: %s", got, tc.wantAttempts, data)
			}
		})
	}
}

func TestDeleteThreadsDoesNotRetryRejectionWithLockWarning(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "requests.log")
	original := newThreadAdminCommand
	newThreadAdminCommand = func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=TestThreadDeleteHelperProcess")
		cmd.Env = append(os.Environ(), threadDeleteHelperEnv+"=1", "LCROOM_THREAD_DELETE_LOG="+logPath)
		return cmd
	}
	t.Cleanup(func() { newThreadAdminCommand = original })
	deleted, err := DeleteThreads(context.Background(), t.TempDir(), []string{"first", "thread-fail", "queued"})
	if err == nil || !strings.Contains(err.Error(), "delete rejected") || strings.Join(deleted, ",") != "first" {
		t.Fatalf("deleted=%v error=%v", deleted, err)
	}
	data, _ := os.ReadFile(logPath)
	if strings.Count(string(data), "thread/delete:thread-fail") != 1 || strings.Contains(string(data), "thread/delete:queued") {
		t.Fatalf("unexpected requests: %s", data)
	}
}
