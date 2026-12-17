package codexapp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"lcroom/internal/codexcli"
	"lcroom/internal/codexstate"
)

const threadAdminScannerBuffer = 4 * 1024 * 1024
const threadAdminStderrLimit = 16 * 1024
const threadDeleteShutdownTimeout = 2 * time.Second
const threadDeleteRequestTimeout = 30 * time.Minute

var newThreadAdminCommand = func() *exec.Cmd {
	return exec.Command("codex", "app-server")
}

// DeleteThreads permanently removes persisted Codex root threads through the
// supported app-server thread/delete API. The returned ids completed before an
// error, which lets callers verify and report partial progress accurately.
func DeleteThreads(ctx context.Context, codexHome string, threadIDs []string) ([]string, error) {
	return deleteThreads(ctx, codexHome, threadIDs, 1, nil, nil)
}

type ThreadDeleteProgress struct {
	ThreadID  string
	Completed bool
	Rejected  bool
}

// DeleteThreadsWithProgress reuses one client so cleanup does not compete with
// itself for Codex's shared SQLite writer. Callbacks run on the calling goroutine.
func DeleteThreadsWithProgress(ctx context.Context, codexHome string, threadIDs []string, progress func(ThreadDeleteProgress)) ([]string, error) {
	return DeleteThreadsWithCheck(ctx, codexHome, threadIDs, nil, progress)
}

// CheckedThreadDelete runs an optional safety check before each native delete attempt.
type CheckedThreadDelete func(ctx context.Context, threadIDs []string, check func(context.Context, string) error, progress func(ThreadDeleteProgress)) ([]string, error)

func DeleteThreadsWithCheck(ctx context.Context, codexHome string, threadIDs []string, check func(context.Context, string) error, progress func(ThreadDeleteProgress)) ([]string, error) {
	return deleteThreads(ctx, codexHome, threadIDs, 1, check, progress)
}

// WithThreadDeleteClients overlaps expensive native rollout scans for independent
// roots in a reviewed folder. Groups remain serial, as do check and progress
// callbacks. Each worker owns one lazily started app-server across groups.
func WithThreadDeleteClients(codexHome string, run func(delete CheckedThreadDelete) error) error {
	const maxWorkers = 4
	var clients [maxWorkers]threadDeleteWorker
	defer func() {
		for _, worker := range clients {
			worker.client.close()
		}
	}()
	return run(func(parent context.Context, ids []string, check func(context.Context, string) error, progress func(ThreadDeleteProgress)) ([]string, error) {
		ids = uniqueNonEmptyStrings(ids)
		if err := parent.Err(); err != nil || len(ids) == 0 {
			return nil, err
		}
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		var mu sync.Mutex
		next := 0
		completed := make([]bool, len(ids))
		var refusals []error
		var fatal error
		checked := func(ctx context.Context, id string) error {
			mu.Lock()
			defer mu.Unlock()
			if err := ctx.Err(); err != nil || check == nil {
				return err
			}
			return check(ctx, id)
		}
		var workers sync.WaitGroup
		for worker := range min(maxWorkers, len(ids)) {
			workers.Go(func() {
				for {
					mu.Lock()
					if ctx.Err() != nil || next == len(ids) {
						mu.Unlock()
						return
					}
					index := next
					next++
					id := ids[index]
					if progress != nil {
						progress(ThreadDeleteProgress{ThreadID: id})
					}
					mu.Unlock()

					w := &clients[worker]
					err := w.delete(ctx, codexHome, id, checked)
					mu.Lock()
					switch {
					case err == nil:
						completed[index] = true
					case ctx.Err() == nil && w.client != nil && individualThreadDeleteRefusal(err):
						refusals = append(refusals, fmt.Errorf("delete Codex thread %s: %w", shortID(id), err))
					default:
						if fatal == nil {
							fatal = fmt.Errorf("delete Codex thread %s: %w", shortID(id), err)
							cancel()
						}
						mu.Unlock()
						// Stop lost requests before the caller verifies partial deletion.
						w.stop()
						return
					}
					if progress != nil {
						progress(ThreadDeleteProgress{ThreadID: id, Completed: err == nil, Rejected: err != nil})
					}
					mu.Unlock()
				}
			})
		}
		workers.Wait()
		deleted := make([]string, 0, len(ids))
		for i, id := range ids {
			if completed[i] {
				deleted = append(deleted, id)
			}
		}
		if fatal != nil || parent.Err() != nil {
			return deleted, errors.Join(fatal, parent.Err(), errors.Join(refusals...))
		}
		if len(refusals) > 0 {
			return deleted, &threadDeleteRefusals{errors.Join(refusals...)}
		}
		return deleted, nil
	})
}

type threadDeleteWorker struct {
	client *threadAdminClient
}

func (w *threadDeleteWorker) delete(ctx context.Context, home, id string, check func(context.Context, string) error) error {
	if w.client == nil {
		startCtx, cancel := context.WithTimeout(ctx, threadDeleteRequestTimeout)
		client, err := startThreadAdminClient(startCtx, home)
		cancel()
		if err != nil {
			return err
		}
		w.client = client
	}
	requestCtx, cancel := context.WithTimeout(ctx, threadDeleteRequestTimeout)
	defer cancel()
	return w.client.deleteThread(requestCtx, id, check)
}

func (w *threadDeleteWorker) stop() {
	if w.client == nil {
		return
	}
	w.client.close()
	timer := time.NewTimer(threadDeleteShutdownTimeout)
	defer timer.Stop()
	select {
	case <-w.client.terminated:
	case <-timer.C:
	}
	w.client = nil
}

func individualThreadDeleteRefusal(err error) bool {
	var rpcErr *threadAdminRPCError
	var checkErr *threadDeleteCheckFailed
	return errors.As(err, &checkErr) || (errors.As(err, &rpcErr) && rpcErr.individualRefusal())
}

// IsThreadDeleteRejected reports an individual refusal or safety skip, separate
// from an unavailable app-server or a shared database lock.
func IsThreadDeleteRejected(err error) bool {
	var refused *threadDeleteRefusals
	return errors.As(err, &refused)
}

type threadDeleteRefusals struct{ error }

func (e *threadDeleteRefusals) Unwrap() error { return e.error }

type threadDeleteCheckFailed struct{ error }

func (e *threadDeleteCheckFailed) Unwrap() error { return e.error }

func deleteThreads(ctx context.Context, codexHome string, threadIDs []string, concurrency int, check func(context.Context, string) error, progress func(ThreadDeleteProgress)) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	threadIDs = uniqueNonEmptyStrings(threadIDs)
	if len(threadIDs) == 0 {
		return nil, nil
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan string)
	go func() {
		defer close(jobs)
		for _, id := range threadIDs {
			select {
			case jobs <- id:
			case <-ctx.Done():
				return
			}
		}
	}()
	type event struct {
		progress ThreadDeleteProgress
		err      error
	}
	events := make(chan event, concurrency*2)
	var workers sync.WaitGroup
	for range min(concurrency, len(threadIDs)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			client, err := startThreadAdminClient(ctx, codexHome)
			if err != nil {
				cancel()
				events <- event{err: err}
				return
			}
			defer client.close()
			for id := range jobs {
				if ctx.Err() != nil {
					return
				}
				events <- event{progress: ThreadDeleteProgress{ThreadID: id}}
				if err := client.deleteThread(ctx, id, check); err != nil {
					cancel()
					events <- event{err: fmt.Errorf("delete Codex thread %s: %w", shortID(id), err)}
					return
				}
				events <- event{progress: ThreadDeleteProgress{ThreadID: id, Completed: true}}
			}
		}()
	}
	go func() { workers.Wait(); close(events) }()
	completed := make(map[string]bool, len(threadIDs))
	var deleteErr error
	for event := range events {
		if event.err != nil {
			// Prefer the initiating error over cancellation of sibling workers.
			if deleteErr == nil || errors.Is(deleteErr, context.Canceled) {
				deleteErr = event.err
			}
			continue
		}
		if event.progress.Completed {
			completed[event.progress.ThreadID] = true
		}
		if progress != nil {
			progress(event.progress)
		}
	}
	deleted := make([]string, 0, len(completed))
	for _, id := range threadIDs {
		if completed[id] {
			deleted = append(deleted, id)
		}
	}
	if deleteErr == nil {
		deleteErr = ctx.Err()
	}
	return deleted, deleteErr
}

type threadAdminClient struct {
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	messages   chan rpcEnvelope
	exited     chan error
	done       chan struct{}
	terminated chan struct{}
	stderrDone chan struct{}

	writeMu   sync.Mutex
	closeOnce sync.Once
	nextID    int64

	stderrMu sync.Mutex
	stderr   strings.Builder
}

// Keep protocol errors separate from process stderr: an unrelated old lock
// warning in stderr must never make a rejected deletion retryable.
type threadAdminRPCError struct {
	code    int
	message string
}

func (e *threadAdminRPCError) Error() string { return e.message }

func (e *threadAdminRPCError) databaseLocked() bool {
	return strings.Contains(e.message, "database is locked") || strings.Contains(e.message, "database table is locked")
}

func (e *threadAdminRPCError) individualRefusal() bool {
	switch e.code {
	case -32700, -32601, -32602: // Parse, unknown method, or invalid parameter shape.
		return false
	}
	// Provider-wide availability failures cannot be resolved by advancing
	// to another session.
	return !e.databaseLocked() &&
		!strings.Contains(e.message, "diagnostic logs are unavailable") &&
		!strings.Contains(e.message, "failed to scan fork history references")
}

func (c *threadAdminClient) deleteThread(ctx context.Context, id string, check func(context.Context, string) error) error {
	const attempts = 5
	for attempt := 0; attempt < attempts; attempt++ {
		if check != nil {
			if err := check(ctx, id); err != nil {
				return &threadDeleteCheckFailed{err}
			}
		}
		_, err := c.call(ctx, "thread/delete", map[string]any{"threadId": id})
		var rpcErr *threadAdminRPCError
		if !errors.As(err, &rpcErr) || !rpcErr.databaseLocked() {
			return err
		}
		if attempt == attempts-1 {
			return fmt.Errorf("Codex database remained locked after %d attempts; cleanup may be partial: %w", attempts, err)
		}
		// thread/delete tolerates missing rollout files, allowing its metadata
		// removal to finish after a previous attempt removed those files.
		timer := time.NewTimer(250 * time.Millisecond * time.Duration(1<<attempt))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}

func startThreadAdminClient(ctx context.Context, codexHome string) (*threadAdminClient, error) {
	return startAppServerClient(ctx, codexHome, "")
}

func startAppServerClient(ctx context.Context, codexHome, cwd string) (*threadAdminClient, error) {
	codexHome = filepath.Clean(strings.TrimSpace(codexstate.ResolveHomeRoot(codexHome)))
	if codexHome == "" || codexHome == "." {
		return nil, fmt.Errorf("Codex home is unavailable")
	}
	if info, err := os.Stat(codexHome); err != nil || !info.IsDir() {
		if err == nil {
			err = fmt.Errorf("not a directory")
		}
		return nil, fmt.Errorf("inspect Codex home %s: %w", codexHome, err)
	}

	cmd := newThreadAdminCommand()
	if cmd == nil {
		return nil, fmt.Errorf("Codex app-server command is unavailable")
	}
	cmd.Dir = firstNonEmpty(cwd, codexHome)
	baseEnv := cmd.Env
	if len(baseEnv) == 0 {
		baseEnv = os.Environ()
	}
	cmd.Env = withEnvOverride(baseEnv, "CODEX_HOME", codexHome)
	configureAppServerCommand(cmd)
	codexcli.ApplyCodeModeHostCompatibility(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open Codex app-server stdin: %w", err)
	}
	client := &threadAdminClient{
		cmd:        cmd,
		stdin:      stdin,
		messages:   make(chan rpcEnvelope, 32),
		exited:     make(chan error, 1),
		done:       make(chan struct{}),
		terminated: make(chan struct{}),
		stderrDone: make(chan struct{}),
	}
	stdout, stderr, err := startWithOwnedOutputPipes(cmd)
	if err != nil {
		return nil, fmt.Errorf("start Codex app-server: %w", err)
	}
	var captured sync.WaitGroup
	captureProcessOutput(&captured, stdout, func(stream *os.File) { client.readMessages(stream) })
	captureProcessOutput(&captured, stderr, func(stream *os.File) {
		defer close(client.stderrDone)
		client.readStderr(stream)
	})
	go func() {
		err := cmd.Wait()
		close(client.terminated)
		// Report the exit only once stderr is drained, so withStderr can still
		// explain why the app-server died instead of returning a bare error.
		waitForOutputDrain(&captured, appServerOutputDrainTimeout)
		client.exited <- err
	}()

	if _, err := client.call(ctx, "initialize", map[string]any{
		"clientInfo": map[string]any{
			"name":    "little_control_room",
			"title":   "Little Control Room",
			"version": "0.1.0",
		},
		"capabilities": map[string]any{
			"experimentalApi": true,
		},
	}); err != nil {
		client.close()
		return nil, fmt.Errorf("initialize Codex app-server client: %w", err)
	}
	if err := client.send(ctx, rpcNotification{Method: "initialized", Params: map[string]any{}}); err != nil {
		client.close()
		return nil, fmt.Errorf("acknowledge Codex app-server initialization: %w", err)
	}
	return client, nil
}

func (c *threadAdminClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c == nil {
		return nil, fmt.Errorf("Codex app-server client is unavailable")
	}
	c.nextID++
	id := c.nextID
	if err := c.send(ctx, rpcRequest{Method: method, ID: id, Params: params}); err != nil {
		return nil, err
	}

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case err := <-c.exited:
			if err == nil {
				err = io.EOF
			}
			return nil, c.withStderr(fmt.Errorf("Codex app-server exited: %w", err))
		case envelope, ok := <-c.messages:
			if !ok {
				return nil, c.withFinalStderr(ctx, io.EOF)
			}
			if len(envelope.ID) == 0 {
				continue
			}
			if envelope.Method != "" {
				_ = c.send(ctx, rpcErrorResponse{
					ID: decodeRequestID(idKey(envelope.ID)),
					Error: rpcError{
						Code:    -32601,
						Message: "Little Control Room app-server client does not support server requests",
					},
				})
				continue
			}
			responseID, err := strconv.ParseInt(strings.TrimSpace(string(envelope.ID)), 10, 64)
			if err != nil || responseID != id {
				continue
			}
			if envelope.Error != nil {
				return nil, c.withStderr(&threadAdminRPCError{code: envelope.Error.Code, message: envelope.Error.Message})
			}
			return envelope.Result, nil
		}
	}
}

func (c *threadAdminClient) send(ctx context.Context, value any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.stdin == nil {
		return fmt.Errorf("Codex app-server stdin is unavailable")
	}
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err := c.stdin.Write(append(payload, '\n')); err != nil {
		return c.withFinalStderr(ctx, err)
	}
	return nil
}

func (c *threadAdminClient) readMessages(reader io.Reader) {
	defer close(c.messages)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), threadAdminScannerBuffer)
	for scanner.Scan() {
		var envelope rpcEnvelope
		if err := json.Unmarshal(scanner.Bytes(), &envelope); err != nil {
			continue
		}
		select {
		case c.messages <- envelope:
		case <-c.done:
			return
		}
	}
}

func (c *threadAdminClient) readStderr(reader io.Reader) {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		c.stderrMu.Lock()
		remaining := threadAdminStderrLimit - c.stderr.Len()
		if remaining > 0 {
			if c.stderr.Len() > 0 {
				c.stderr.WriteByte('\n')
				remaining--
			}
			if len(line) > remaining {
				line = line[:remaining]
			}
			c.stderr.WriteString(line)
		}
		c.stderrMu.Unlock()
	}
}

// A broken pipe or stdout EOF can arrive before the stderr reader runs.
// Only wait on transport failure, never on a live server's RPC error.
func (c *threadAdminClient) withFinalStderr(ctx context.Context, err error) error {
	select {
	case <-c.stderrDone:
	case <-ctx.Done():
	case <-c.done:
	case <-time.After(appServerOutputDrainTimeout):
	}
	return c.withStderr(err)
}

func (c *threadAdminClient) withStderr(err error) error {
	if err == nil || c == nil {
		return err
	}
	c.stderrMu.Lock()
	detail := strings.TrimSpace(c.stderr.String())
	c.stderrMu.Unlock()
	if detail == "" {
		return err
	}
	return fmt.Errorf("%w (%s)", err, detail)
}

func (c *threadAdminClient) close() {
	if c == nil || c.cmd == nil {
		return
	}
	c.closeOnce.Do(func() {
		close(c.done)
		c.writeMu.Lock()
		stdin := c.stdin
		c.stdin = nil
		c.writeMu.Unlock()
		if stdin != nil {
			_ = stdin.Close()
		}
		_ = terminateAppServerCommand(c.cmd)
	})
}

func uniqueNonEmptyStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}
