package store

import (
	"errors"
	"path/filepath"
	"testing"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func TestWorkerRunMessagePermission(t *testing.T) {
	for _, tc := range []string{"deliver", "revoked", "stopped", "result", "next run", "replacement", "handoff", "human block", "replay", "expired", "failed launch"} {
		t.Run(tc, func(t *testing.T) {
			ctx := t.Context()
			st, err := Open(filepath.Join(t.TempDir(), "fixture.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			origin, target := t.TempDir(), t.TempDir()
			launch := permissionOperation(t, st, "lcrop_launch", "caller", origin, origin, control.CapabilityAgentTaskCreate,
				map[string]any{"title": "first task", "provider": "claude_code", "prompt": "run", "structured_results": true})
			if _, found, err := st.ClaimNextControlOperation(ctx); err != nil || !found {
				t.Fatal(err)
			}
			if _, err := st.ApproveWorkerRunMessages(ctx, launch.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := st.ApproveWorkerRunMessages(ctx, launch.ID); err == nil {
				t.Fatal("duplicate approval")
			}
			task, err := st.CreateAgentTask(ctx, model.CreateAgentTaskInput{
				Title: "first task", Kind: model.AgentTaskKindAgent, OriginProjectPath: "/checkout", OriginWorktreePath: origin,
				OriginOperationID: launch.ID, OriginProvider: model.SessionSourceCodex, OriginSessionKey: "caller", OriginSessionID: "director",
				Provider: model.SessionSourceClaudeCode, WorkspacePath: target, SessionID: "worker", Workflow: model.AgentTaskWorkflow{Enabled: true},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.BeginStructuredTaskRun(ctx, task, "worker-key", false); err != nil {
				t.Fatal(err)
			}
			if err := st.BindEngineerSession(ctx, target, task.Provider, "worker-key", "worker"); err != nil {
				t.Fatal(err)
			}
			status := control.OperationCompleted
			if tc == "failed launch" {
				status = control.OperationFailed
			}
			if _, err := st.UpdateControlOperationStatus(ctx, launch.ID, status, nil, nil); err != nil {
				t.Fatal(err)
			}
			send := func(id, key, path, thread, selected string) control.Operation {
				return permissionOperation(t, st, "lcrop_"+id, key, origin, path, control.CapabilityEngineerSendPrompt, map[string]any{
					"project_path": path, "provider": "claude_code", "target_session_id": thread, "model": selected, "session_mode": "resume_or_new", "prompt": id})
			}
			op := send("send", "caller", target, "worker", "")
			if allowed, err := st.PermissionAllowsOperation(ctx, op); err != nil || allowed != (tc != "failed launch") {
				t.Fatal("worker permission", allowed, err)
			}
			if tc == "failed launch" {
				return
			}
			if got, claimed, err := st.ClaimNextControlOperation(ctx); err != nil || !claimed || got.ID != op.ID {
				t.Fatal(got.ID, err)
			}
			if tc == "deliver" {
				for _, wrong := range []control.Operation{
					launch, send("caller", "other", target, "worker", ""), send("workspace", "caller", origin, "worker", ""),
					send("session", "caller", target, "other", ""), send("model", "caller", target, "worker", "other"),
				} {
					if allowed, err := st.PermissionAllowsOperation(ctx, wrong); allowed || err != nil {
						t.Fatal(wrong.ID, allowed, err)
					}
				}
			}
			if _, allowed, err := st.ConfirmControlPermission(ctx, op.ID); err != nil || !allowed {
				t.Fatal(allowed, err)
			}
			m, err := st.CreateEngineerMessage(ctx, control.EngineerMessage{OperationID: op.ID, ProjectPath: target,
				Provider: control.ProviderClaudeCode, TargetSessionID: "worker", SessionMode: control.SessionModeResumeOrNew, Prompt: "send"})
			if err != nil || m.WorkerControlKey != "worker-key" {
				t.Fatal(m, err)
			}
			m, claimed, err := st.ClaimEngineerMessage(ctx, m.ID, "worker")
			if !claimed || err != nil {
				t.Fatal(claimed, err)
			}
			switch tc {
			case "stopped":
				_, err = st.db.Exec("UPDATE agent_tasks SET workflow_json=json_set(workflow_json,'$.caller_stopped',json('true'))")
			case "result":
				_, err = st.db.Exec("UPDATE agent_tasks SET workflow_json=json_set(workflow_json,'$.phase','submitted')")
			case "next run":
				_, err = st.db.Exec("UPDATE agent_tasks SET workflow_json=json_set(workflow_json,'$.run_id',2)")
			case "replacement":
				_, err = st.db.Exec("UPDATE agent_tasks SET session_id='other'")
			case "expired":
				_, err = st.db.Exec("UPDATE control_permissions SET expires_at=1")
			case "revoked":
				grants, _ := st.ListControlPermissions(ctx, origin)
				err = st.RevokeControlPermission(ctx, origin, grants[0].ID)
			case "handoff":
				_, err = st.db.Exec("INSERT INTO engineer_session_successions(project_path,provider,session_id,successor_project_path,successor_provider,created_at) VALUES(?, 'codex','director',?,'codex',unixepoch())", origin, origin)
			case "human block":
				_, err = st.db.Exec("INSERT INTO human_blocks(project,provider,owner,request,session,message,url,since) VALUES(?,'claude_code','worker-key','control','worker','pending','',1)", target)
			case "replay":
				if err := st.RequeueDeliveringEngineerMessages(ctx); err != nil {
					t.Fatal(err)
				}
				if err := st.ValidateExactMessageDelivery(ctx, m); !errors.Is(err, ErrExactMessagePermissionEnded) {
					t.Fatal("stale claim survived restart", err)
				}
				if _, ok, err := st.ClaimEngineerMessage(ctx, m.ID, "worker"); ok || !errors.Is(err, ErrExactMessagePermissionEnded) {
					t.Fatal("replayed after restart", ok, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			err = st.ValidateExactMessageDelivery(ctx, m)
			if tc == "deliver" && err != nil || tc != "deliver" && !errors.Is(err, ErrExactMessagePermissionEnded) {
				t.Fatal(tc, err)
			}
		})
	}
}
