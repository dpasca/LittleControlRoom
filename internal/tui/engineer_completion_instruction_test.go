package tui

import (
	"encoding/json"
	"testing"

	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/service"
)

type instructionTestEndpoint struct {
	path     string
	provider control.Provider
	key      string
	session  string
}

func queueInstructionTestMessage(t *testing.T, svc *service.Service, opID string, from, to instructionTestEndpoint) control.EngineerMessage {
	t.Helper()
	ctx := t.Context()
	args, err := json.Marshal(map[string]any{"project_path": to.path, "provider": to.provider, "session_mode": "resume_or_new", "target_session_id": to.session, "prompt": "Work."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Store().CreateControlOperation(ctx, control.Operation{
		ID: opID, Provider: string(from.provider), SessionKey: from.key, ProjectPath: from.path, Source: "mcp",
		Invocation: control.Invocation{RequestID: opID, Capability: control.CapabilityEngineerSendPrompt, Args: args},
	}); err != nil {
		t.Fatal(err)
	}
	message, err := svc.Store().CreateEngineerMessage(ctx, control.EngineerMessage{
		OperationID: opID, ProjectPath: to.path, Provider: to.provider,
		SessionMode: control.SessionModeResumeOrNew, TargetSessionID: to.session, Prompt: "Work.",
	})
	if err != nil {
		t.Fatal(err)
	}
	return message
}

// Claude Code workers can declare a routine completion; replies never ask for one.
func TestCompletionInstructionOnlyAccompaniesRequests(t *testing.T) {
	ctx := t.Context()
	svc := newControlTestService(t)
	director := instructionTestEndpoint{"/projects/pa", control.ProviderCodex, "director-key", "director-thread"}
	worker := instructionTestEndpoint{"/projects/game--fx", control.ProviderClaudeCode, "worker-key", "worker-thread"}
	for _, endpoint := range []instructionTestEndpoint{director, worker} {
		source := model.SessionSourceCodex
		if endpoint.provider == control.ProviderClaudeCode {
			source = model.SessionSourceClaudeCode
		}
		if err := svc.Store().BindEngineerSession(ctx, endpoint.path, source, endpoint.key, endpoint.session); err != nil {
			t.Fatal(err)
		}
	}
	m := Model{svc: svc, ctx: ctx}

	request := queueInstructionTestMessage(t, svc, "lcrop_instruction_request", director, worker)
	claimed := m.claimEngineerMessageCmd(request.ID, worker.session)().(engineerMessageClaimedMsg)
	if claimed.err != nil || !claimed.claimed || !claimed.reportableDispatch {
		t.Fatalf("request claim = %+v", claimed)
	}
	if _, err := svc.Store().RecordEngineerMessageState(ctx, request.ID, control.EngineerMessageDelivered, worker.session, "delivered", nil); err != nil {
		t.Fatal(err)
	}

	// A Claude Code caller cannot fold the report, so its worker is not asked.
	claudeCaller := instructionTestEndpoint{"/projects/store", control.ProviderClaudeCode, "store-key", "store-thread"}
	if err := svc.Store().BindEngineerSession(ctx, claudeCaller.path, model.SessionSourceClaudeCode, claudeCaller.key, claudeCaller.session); err != nil {
		t.Fatal(err)
	}
	other := queueInstructionTestMessage(t, svc, "lcrop_instruction_claude_caller", claudeCaller, director)
	claimed = m.claimEngineerMessageCmd(other.ID, director.session)().(engineerMessageClaimedMsg)
	if claimed.err != nil || !claimed.claimed || claimed.reportableDispatch {
		t.Fatalf("a Claude Code caller's request asked for a declaration: %+v", claimed)
	}
	if _, err := svc.Store().RecordEngineerMessageState(ctx, other.ID, control.EngineerMessageDelivered, director.session, "delivered", nil); err != nil {
		t.Fatal(err)
	}

	reply := queueInstructionTestMessage(t, svc, "lcrop_instruction_reply", worker, director)
	claimed = m.claimEngineerMessageCmd(reply.ID, director.session)().(engineerMessageClaimedMsg)
	if claimed.err != nil || !claimed.claimed || claimed.reportableDispatch {
		t.Fatalf("a worker's reply asked its dispatcher to confirm a report: %+v", claimed)
	}
}
