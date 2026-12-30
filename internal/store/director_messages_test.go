package store

import (
	"errors"
	"path/filepath"
	"testing"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

// One saved delegation, an automatic launch, then a queued exact update.
// Vary which proof or permission disappears while the request is in flight.
func TestDirectorMessages(t *testing.T) {
	for _, mode := range []string{"deliver", "default off", "late opt-in", "expired", "revoke updates", "revoke management", "restart", "manual turn", "retry", "retry failed", "retry pending", "retry model", "retry caller", "retry different task", "retry unconfirmed", "retry new session", "retry missing proof"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "test.db")
			st, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { st.Close() }()
			origin, target := t.TempDir(), t.TempDir()
			claim := func(op control.Operation) {
				t.Helper()
				if got, ok, err := st.ClaimNextControlOperation(ctx); err != nil || !ok || got.ID != op.ID {
					t.Fatal(got.ID, ok, err)
				}
			}
			complete := func(id string, status control.OperationStatus) {
				t.Helper()
				if _, err := st.UpdateControlOperationStatus(ctx, id, status, nil, nil); err != nil {
					t.Fatal(err)
				}
			}
			create := func(id string) control.Operation {
				t.Helper()
				op := permissionOperation(t, st, id, "caller", origin, origin, control.CapabilityAgentTaskCreate, map[string]any{
					"provider": "claude_code", "model": "base", "structured_results": true, "title": "task", "prompt": "work"})
				claim(op)
				return op
			}
			first := create("lcrop_first")
			if _, err := st.ApproveWorkerDelegation(ctx, first.ID); err != nil {
				t.Fatal(err)
			}
			complete(first.ID, control.OperationCompleted)
			grants, err := st.ListControlPermissions(ctx, origin)
			if err != nil || len(grants) != 1 {
				t.Fatal(grants, err)
			}
			manager := grants[0]
			enable := func() {
				t.Helper()
				wrong := manager
				wrong.SessionKey = "other"
				if st.EnableDirectorMessages(ctx, wrong) == nil {
					t.Fatal("wrong session")
				}
				if err := st.EnableDirectorMessages(ctx, manager); err != nil {
					t.Fatal(err)
				}
				if st.EnableDirectorMessages(ctx, manager) == nil {
					t.Fatal("duplicate enabled")
				}
			}
			if mode != "default off" && mode != "late opt-in" {
				enable()
			}
			launch := create("lcrop_auto")
			if _, ok, err := st.ConfirmControlPermission(ctx, launch.ID); err != nil || !ok {
				t.Fatal("automatic launch", err)
			}
			if mode == "late opt-in" {
				enable()
			}
			task, err := st.CreateAgentTask(ctx, model.CreateAgentTaskInput{Title: "task", Kind: model.AgentTaskKindAgent, OriginOperationID: launch.ID,
				OriginWorktreePath: origin, OriginProjectPath: origin, OriginSessionKey: "caller", OriginProvider: model.SessionSourceCodex,
				OriginSessionID: "director", WorkspacePath: target, Provider: model.SessionSourceClaudeCode, SessionID: "worker", Workflow: model.AgentTaskWorkflow{Enabled: true}})
			if err != nil {
				t.Fatal(err)
			}
			startedBy := launch.ID
			if mode == "manual turn" {
				startedBy = ""
			}
			switch mode {
			case "retry", "retry failed", "retry pending", "retry model", "retry caller", "retry different task", "retry unconfirmed", "retry new session", "retry missing proof":
				complete(launch.ID, control.OperationFailed)
				caller, taskID, selected, session := "caller", task.ID, "base", "resume_or_new"
				switch mode {
				case "retry caller":
					caller = "other"
				case "retry model":
					selected = "changed"
				case "retry different task":
					taskID = "other"
				case "retry new session":
					session = "new"
				}
				op := permissionOperation(t, st, "lcrop_retry", caller, origin, origin, control.CapabilityAgentTaskContinue, map[string]any{
					"task_id": taskID, "session_mode": session, "provider": "claude_code", "model": selected, "prompt": "retry"})
				claim(op)
				if mode != "retry unconfirmed" {
					complete(op.ID, control.OperationRunning)
				}
				startedBy = op.ID
				if mode == "retry missing proof" {
					startedBy = ""
				}
			}
			if err := st.BeginStructuredTaskRun(ctx, task, "worker-key", false, startedBy); err != nil {
				t.Fatal(err)
			}
			if err := st.BindEngineerSession(ctx, target, task.Provider, "worker-key", "worker"); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "retry failed":
				complete(startedBy, control.OperationFailed)
			case "retry pending", "retry unconfirmed", "retry missing proof":
			case "manual turn":
				complete(launch.ID, control.OperationCompleted)
			default:
				complete(startedBy, control.OperationCompleted)
			}
			send := permissionOperation(t, st, "lcrop_send", "caller", origin, target, control.CapabilityEngineerSendPrompt, map[string]any{
				"project_path": target, "provider": "claude_code", "target_session_id": "worker", "session_mode": "resume_or_new", "prompt": "update"})
			allowed, err := st.PermissionAllowsOperation(ctx, send)
			switch mode {
			case "deliver", "retry", "expired", "revoke updates", "revoke management", "restart":
				if !allowed || err != nil {
					t.Fatal("should cover active run", err)
				}
			default:
				if allowed || err != nil {
					t.Fatal("unexpected permission", allowed, err)
				}
				return
			}
			claim(send)
			if _, ok, err := st.ConfirmControlPermission(ctx, send.ID); err != nil || !ok {
				t.Fatal("authorization", err)
			}
			message, err := st.CreateEngineerMessage(ctx, control.EngineerMessage{OperationID: send.ID, ProjectPath: target, Provider: control.ProviderClaudeCode, TargetSessionID: "worker", SessionMode: control.SessionModeResumeOrNew, Prompt: "update"})
			if err != nil {
				t.Fatal(err)
			}
			grants, err = st.ListControlPermissions(ctx, origin)
			if err != nil || len(grants) != 3 || grants[1].Scope != control.PermissionScopeDirectorMessages || grants[2].ExpiresAt != grants[1].ExpiresAt {
				t.Fatal(grants, err)
			}
			switch mode {
			case "revoke management":
				if err := st.RevokeControlPermission(ctx, origin, manager.ID); err != nil {
					t.Fatal(err)
				}
				if st.EnableDirectorMessages(ctx, manager) == nil {
					t.Fatal("detached delegation")
				}
			case "revoke updates":
				if err := st.RevokeControlPermission(ctx, origin, grants[1].ID); err != nil {
					t.Fatal(err)
				}
				enable() // A fresh window cannot restore the pending send.
			case "expired":
				if _, err := st.db.Exec("UPDATE control_permissions SET expires_at=1 WHERE id=?", grants[1].ID); err != nil {
					t.Fatal(err)
				}
			}
			m, ok, err := st.ClaimEngineerMessage(ctx, message.ID, "worker")
			if mode == "revoke management" || mode == "revoke updates" || mode == "expired" {
				if ok || !errors.Is(err, ErrExactMessagePermissionEnded) {
					t.Fatal("stale send", ok, err)
				}
				return
			}
			if err != nil || !ok || st.ValidateExactMessageDelivery(ctx, m) != nil {
				t.Fatal("active send", err)
			}
			if mode == "restart" {
				if err := st.Close(); err != nil {
					t.Fatal(err)
				}
				st, err = Open(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := st.RequeueDeliveringEngineerMessages(ctx); err != nil {
					t.Fatal(err)
				}
				if _, ok, err := st.ClaimEngineerMessage(ctx, message.ID, "worker"); ok || !errors.Is(err, ErrExactMessagePermissionEnded) {
					t.Fatal("replayed", err)
				}
			} else {
				if err := st.RevokeControlPermission(ctx, origin, grants[1].ID); err != nil {
					t.Fatal(err)
				}
				if !errors.Is(st.ValidateExactMessageDelivery(ctx, m), ErrExactMessagePermissionEnded) {
					t.Fatal("revocation missed during delivery")
				}
			}
		})
	}
}

// Two requests arrive before the first approval. One starts automatically
// while the explicitly approved launch fails before run one and needs a retry.
func TestDirectorMessagesQueuedDelegation(t *testing.T) {
	ctx := t.Context()
	st, err := Open(filepath.Join(t.TempDir(), "pair.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	origin := t.TempDir()
	propose := func(id string, capability control.CapabilityName, args map[string]any) control.Operation {
		t.Helper()
		return permissionOperation(t, st, id, "caller", origin, origin, capability, args)
	}
	claim := func(want string) {
		t.Helper()
		got, ok, err := st.ClaimNextControlOperation(ctx)
		if err != nil || ok != (want != "") || got.ID != want {
			t.Fatal(want, got.ID, ok, err)
		}
	}
	automatic := func(op control.Operation) {
		t.Helper()
		claim(op.ID)
		if _, ok, err := st.ConfirmControlPermission(ctx, op.ID); err != nil || !ok {
			t.Fatal("extra confirmation", op.ID, err)
		}
	}
	args := map[string]any{"title": "queued", "provider": "claude_code", "model": "base", "prompt": "work", "structured_results": true}
	first := propose("lcrop_one", control.CapabilityAgentTaskCreate, args)
	claim(first.ID)
	second := propose("lcrop_two", control.CapabilityAgentTaskCreate, args)
	claim("")
	if _, err := st.ApproveWorkerDelegationWithMessages(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	automatic(second)
	for _, launch := range []control.Operation{second, first} {
		path := t.TempDir()
		key, thread := "control-"+launch.ID, "thread-"+launch.ID
		task, err := st.CreateAgentTask(ctx, model.CreateAgentTaskInput{Title: "queued", Kind: model.AgentTaskKindAgent, OriginOperationID: launch.ID,
			OriginProjectPath: origin, OriginWorktreePath: origin, OriginProvider: model.SessionSourceCodex, OriginSessionKey: "caller",
			WorkspacePath: path, Provider: model.SessionSourceClaudeCode, SessionID: thread, Workflow: model.AgentTaskWorkflow{Enabled: true}})
		if err != nil {
			t.Fatal(err)
		}
		start := launch
		if launch.ID == first.ID {
			if _, err := st.UpdateControlOperationStatus(ctx, launch.ID, control.OperationFailed, nil, errors.New("start failed")); err != nil {
				t.Fatal(err)
			}
			start = propose("lcrop_retry", control.CapabilityAgentTaskContinue, map[string]any{
				"task_id": task.ID, "provider": "claude_code", "model": "base", "session_mode": "resume_or_new", "prompt": "retry"})
			automatic(start)
		}
		if err := st.BeginStructuredTaskRun(ctx, task, key, false, start.ID); err != nil {
			t.Fatal(err)
		}
		if err := st.BindEngineerSession(ctx, path, task.Provider, key, thread); err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdateControlOperationStatus(ctx, start.ID, control.OperationCompleted, nil, nil); err != nil {
			t.Fatal(err)
		}
		update := propose(launch.ID+"_send", control.CapabilityEngineerSendPrompt, map[string]any{"project_path": path, "provider": "claude_code", "target_session_id": thread, "session_mode": "resume_or_new", "prompt": "update"})
		automatic(update)
		m, err := st.CreateEngineerMessage(ctx, control.EngineerMessage{OperationID: update.ID, ProjectPath: path, Provider: control.ProviderClaudeCode, TargetSessionID: thread, SessionMode: control.SessionModeResumeOrNew, Prompt: "update"})
		if err != nil {
			t.Fatal(err)
		}
		m, ok, err := st.ClaimEngineerMessage(ctx, m.ID, thread)
		if err != nil || !ok || m.WorkerControlKey != key || st.ValidateExactMessageDelivery(ctx, m) != nil {
			t.Fatal("wrong run", err)
		}
	}
}
