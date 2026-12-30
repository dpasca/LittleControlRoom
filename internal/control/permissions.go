package control

import (
	"encoding/json"
	"path/filepath"
	"time"
)

const ConfirmationScopedPermission = "scoped_permission"
const PermissionScopeExactMessage = "exact_message"
const ConfirmationExactMessage = "exact_message_permission"
const ExactMessagePermissionDuration = 24 * time.Hour

// PermissionScopeSessionWorkers covers the calling session's delegated task
// lifecycle, rather than one action with fixed arguments.
const PermissionScopeSessionWorkers = "session_workers"

// PermissionScopeWorkerRun is a separate, one-delegation opt-in. It never
// authorizes another launch, a continuation or a session-wide permission.
const PermissionScopeWorkerRun = "worker_run_messages"

// PermissionScopeDirectorMessages is optional and expires independently of
// the saved worker management permission it references.
const PermissionScopeDirectorMessages = "director_messages"

func WorkerRunMessagesEligible(op Operation) bool {
	if op.Capability != CapabilityAgentTaskCreate || op.ID == "" {
		return false
	}
	if _, ok := WorkerDelegationForOperation(op); !ok {
		return false
	}
	var input AgentTaskCreateInput
	return json.Unmarshal(op.Invocation.Args, &input) == nil && input.StructuredResults &&
		input.ParentTaskID == "" && input.Prompt != "" &&
		(input.Provider == ProviderClaudeCode || input.Provider == ProviderCodex)
}

// PermissionScopeSessionWorkerCleanup is separate from worker delegation:
// permanent deletion always needs its own operator approval.
const PermissionScopeSessionWorkerCleanup = "session_worker_cleanup"

// ControlPermission is operator-owned. Matching uses validated typed arguments,
// never prompt text, risk labels, or agent-supplied assertions of permission.
type ControlPermission struct {
	ID          int64          `json:"id"`
	Scope       string         `json:"scope,omitempty"`
	Origin      string         `json:"origin"`
	Provider    string         `json:"provider"`
	SessionKey  string         `json:"session_key,omitempty"`
	Capability  CapabilityName `json:"capability"`
	Target      string         `json:"target"`
	Constraints string         `json:"constraints"`
	Limit       int            `json:"limit"`
	Used        int            `json:"used"`
	ExpiresAt   int64          `json:"expires_at,omitempty"`
}

// WorkerWorktreeCleanupForOperation describes a session-only cleanup grant.
// The store must verify that the exact target belongs to a worker launched by
// this caller before offering, saving, or consuming the permission.
func WorkerWorktreeCleanupForOperation(op Operation) (ControlPermission, bool) {
	if !filepath.IsAbs(op.ProjectPath) || op.SessionKey == "" || op.Provider == "" {
		return ControlPermission{}, false
	}
	inv, err := ValidateInvocation(op.Invocation)
	if err != nil || inv.Capability != CapabilityWorktreeRemove {
		return ControlPermission{}, false
	}
	return ControlPermission{
		Scope: PermissionScopeSessionWorkerCleanup, Origin: op.ProjectPath,
		Provider: op.Provider, SessionKey: op.SessionKey,
		Capability: CapabilityWorktreeRemove, Target: op.ProjectPath, Constraints: "{}",
	}, true
}

// WorkerDelegationForOperation describes an unlimited, exact-caller permission.
// Model choices may vary deliberately. Ownership of existing tasks is checked
// against host-persisted provenance by the store before using this permission.
func WorkerDelegationForOperation(op Operation) (ControlPermission, bool) {
	if !filepath.IsAbs(op.ProjectPath) || op.SessionKey == "" || op.Provider == "" {
		return ControlPermission{}, false
	}
	inv, err := ValidateInvocation(op.Invocation)
	if err != nil {
		return ControlPermission{}, false
	}
	switch inv.Capability {
	case CapabilityAgentTaskCreate:
		var input AgentTaskCreateInput
		_ = json.Unmarshal(inv.Args, &input)
		if input.SelectModel {
			return ControlPermission{}, false
		}
	case CapabilityAgentTaskContinue:
		var input AgentTaskContinueInput
		_ = json.Unmarshal(inv.Args, &input)
		if input.SessionMode != SessionModeResumeOrNew || input.SelectModel {
			return ControlPermission{}, false
		}
	case CapabilityAgentTaskClose:
		var input AgentTaskCloseInput
		_ = json.Unmarshal(inv.Args, &input)
		if input.Status == AgentTaskCloseArchived || input.CloseSession {
			return ControlPermission{}, false
		}
	default:
		return ControlPermission{}, false
	}
	return ControlPermission{
		Scope: PermissionScopeSessionWorkers, Origin: op.ProjectPath,
		Provider: op.Provider, SessionKey: op.SessionKey,
		Target: op.ProjectPath, Constraints: "{}",
	}, true
}

// PermissionForOperation describes the smallest reusable permission for a
// request. Only the fields explicitly removed below may vary. New capability
// fields therefore narrow grants by default rather than silently widening them.
func PermissionForOperation(op Operation) (ControlPermission, bool) {
	if !filepath.IsAbs(op.ProjectPath) || op.SessionKey == "" || op.Provider == "" {
		return ControlPermission{}, false
	}
	inv, err := ValidateInvocation(op.Invocation)
	if err != nil {
		return ControlPermission{}, false
	}
	var args map[string]any
	if json.Unmarshal(inv.Args, &args) != nil {
		return ControlPermission{}, false
	}
	permission := ControlPermission{Origin: op.ProjectPath, Provider: op.Provider, Capability: inv.Capability}
	remove := []string{"request_id", "reveal"}
	switch inv.Capability {
	case CapabilityEngineerSendPrompt:
		var input EngineerSendPromptInput
		_ = json.Unmarshal(inv.Args, &input)
		addressedMessage := input.SessionMode == SessionModeResumeOrNew && (input.TargetSessionID != "" || input.FollowCurrentSession)
		if input.Scheduled() || (!addressedMessage && input.SessionMode != SessionModeStartIfClosed) || input.Provider == ProviderAuto || input.TodoID != 0 || input.EngineerModelSelection != (EngineerModelSelection{}) {
			return ControlPermission{}, false
		}
		permission.Target = input.ProjectPath
		remove = append(remove, "prompt", "target_session_id", "todo_text", "todo_label")
	case CapabilityTodoAdd, CapabilityTodoComplete, CapabilityProjectSetCategory:
		permission.Target, _ = args["project_path"].(string)
		remove = append(remove, "text", "todo_id", "todo_text", "todo_label", "evidence")
	case CapabilityTodoCreateWorktreeAndStartEngineer:
		var input TodoCreateWorktreeAndStartEngineerInput
		_ = json.Unmarshal(inv.Args, &input)
		if input.Provider == ProviderAuto || input.Model == "" || input.SelectModel || input.TodoID > 0 {
			return ControlPermission{}, false
		}
		permission.Target = input.ProjectPath
		permission.Limit = 3
		remove = append(remove, "prompt", "todo_id", "todo_text", "todo_label")
	case CapabilityAgentTaskCreate:
		var input AgentTaskCreateInput
		_ = json.Unmarshal(inv.Args, &input)
		if input.Provider == ProviderAuto || input.Model == "" || input.SelectModel {
			return ControlPermission{}, false
		}
		permission.Target = op.ProjectPath
		permission.Limit = 3
		remove = append(remove, "prompt", "title")
	case CapabilityGitSubmoduleAlign:
		// The host additionally requires a clean fast-forward to the pinned
		// gitlink that needs no fetch, both when offering and when using a grant,
		// so the target and fetch choice cannot widen what the grant covers.
		var input GitSubmoduleAlignInput
		_ = json.Unmarshal(inv.Args, &input)
		permission.Target = input.ParentPath
		remove = append(remove, "target_commit", "fetch_if_missing")
	case CapabilityAgentTaskClose:
		var input AgentTaskCloseInput
		_ = json.Unmarshal(inv.Args, &input)
		if input.Status == AgentTaskCloseArchived || input.CloseSession {
			return ControlPermission{}, false
		}
		permission.Target = input.TaskID
		remove = append(remove, "summary")
	default:
		return ControlPermission{}, false
	}
	if permission.Target == "" {
		return ControlPermission{}, false
	}
	if inv.Capability != CapabilityAgentTaskClose && !filepath.IsAbs(permission.Target) {
		return ControlPermission{}, false
	}
	for _, key := range remove {
		delete(args, key)
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return ControlPermission{}, false
	}
	permission.Constraints = string(encoded)
	return permission, true
}

// ExactMessagePermissionForOperation binds both session identities. The
// existing project-pair eligibility rules exclude launches, schedules and
// configuration changes.
func ExactMessagePermissionForOperation(op Operation) (ControlPermission, bool) {
	if _, ok := CollaborationForOperation(op); !ok {
		return ControlPermission{}, false
	}
	p, ok := PermissionForOperation(op)
	if !ok {
		return ControlPermission{}, false
	}
	var input EngineerSendPromptInput
	if json.Unmarshal(op.Invocation.Args, &input) != nil || input.FollowCurrentSession || input.Reveal || input.TargetSessionID == "" {
		return ControlPermission{}, false
	}
	var constraints map[string]any
	if json.Unmarshal([]byte(p.Constraints), &constraints) != nil {
		return ControlPermission{}, false
	}
	constraints["target_session_id"] = input.TargetSessionID
	encoded, err := json.Marshal(constraints)
	if err != nil {
		return ControlPermission{}, false
	}
	p.Scope, p.SessionKey, p.Constraints = PermissionScopeExactMessage, op.SessionKey, string(encoded)
	return p, true
}
