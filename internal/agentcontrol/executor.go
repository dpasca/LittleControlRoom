package agentcontrol

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/store"
	"lcroom/internal/submodulealign"
	"lcroom/internal/todocontrol"
)

// submodulePreflightTimeout bounds the read-only Git inspection that backs a
// submodule alignment proposal.
const submodulePreflightTimeout = 30 * time.Second

type Options struct {
	Store             *store.Store
	OriginProjectPath string
	Scope             control.AuthorityScope
	Source            string
	Provider          string
	SessionKey        string
}

type Executor struct {
	store             *store.Store
	originProjectPath string
	scope             control.AuthorityScope
	source            string
	provider          string
	sessionKey        string
}

func NewExecutor(opts Options) (*Executor, error) {
	if opts.Store == nil {
		return nil, errors.New("control store is required")
	}
	scope := control.NormalizeAuthorityScope(string(opts.Scope))
	if scope == "" {
		return nil, errors.New("control authority scope is required")
	}
	source := strings.TrimSpace(opts.Source)
	if source == "" {
		return nil, errors.New("control source is required")
	}
	sessionKey := strings.TrimSpace(opts.SessionKey)
	return &Executor{
		store:             opts.Store,
		originProjectPath: strings.TrimSpace(opts.OriginProjectPath),
		scope:             scope,
		source:            source,
		provider:          strings.TrimSpace(opts.Provider),
		sessionKey:        sessionKey,
	}, nil
}

func (e *Executor) Scope() control.AuthorityScope {
	if e == nil {
		return ""
	}
	return e.scope
}

func (e *Executor) List(domain string) (map[string]any, error) {
	if e == nil {
		return nil, errors.New("LCR controls are unavailable")
	}
	return control.ListReport(domain, e.scope, e.store != nil)
}

func (e *Executor) Describe(name string) (map[string]any, error) {
	if e == nil {
		return nil, errors.New("LCR controls are unavailable")
	}
	return control.DescribeReport(name, e.scope, "propose_control_operation")
}

func (e *Executor) Propose(ctx context.Context, capabilityName string, arguments json.RawMessage, clientRequestID string, resumeOnSuccess ...bool) (map[string]any, error) {
	if e == nil || e.store == nil {
		return nil, errors.New("LCR control proposals are unavailable")
	}
	capability, ok := control.CapabilityByName(control.CapabilityName(strings.TrimSpace(capabilityName)))
	if !ok {
		return nil, errors.New("unknown control capability; call list_control_capabilities first")
	}
	if !control.AuthorityAllows(e.scope, capability.Scope) {
		return nil, fmt.Errorf("control capability %q requires %s scope; this agent has %s scope", capability.Name, capability.Scope, e.scope)
	}
	if err := e.refuseReplacedSession(ctx); err != nil {
		return nil, err
	}
	operationID, err := control.NewOperationID()
	if err != nil {
		return nil, err
	}
	replaying := false
	var priorOperation *control.Operation
	// Reuse the stable operation identity before checking launch eligibility.
	// CreateControlOperation still verifies exact arguments on replay.
	if strings.TrimSpace(clientRequestID) != "" {
		prior, found, lookupErr := e.store.FindControlOperationByClientRequest(ctx, e.source, e.sessionKey, strings.TrimSpace(clientRequestID))
		if lookupErr != nil {
			return nil, lookupErr
		}
		if found {
			operationID = prior.ID
			replaying = true
			priorOperation = &prior
		}
	}
	invocation, err := control.BuildProposedInvocation(operationID, capability.Name, arguments)
	if err != nil {
		return nil, err
	}
	finishedReplay := priorOperation != nil && (priorOperation.Status.Terminal() && priorOperation.Status != control.OperationFailed || priorOperation.Status == control.OperationRunning)
	if !finishedReplay && capability.Name == control.CapabilityAgentTaskClose {
		var input control.AgentTaskCloseInput
		if err := json.Unmarshal(invocation.Args, &input); err != nil {
			return nil, err
		}
		if input.Status == control.AgentTaskCloseCompleted {
			task, err := e.store.GetAgentTask(ctx, input.TaskID)
			if err != nil {
				return nil, err
			}
			if err := control.ValidateAgentTaskCompletion(task, input.Status); err != nil {
				return nil, err
			}
		}
	}
	if finishedReplay && todocontrol.Applies(invocation.Capability) {
		// Derived expectations may be omitted by the caller on an exact retry.
		// Restore only those fields, then let the store compare the full request.
		var args, priorArgs map[string]json.RawMessage
		_ = json.Unmarshal(invocation.Args, &args)
		_ = json.Unmarshal(priorOperation.Invocation.Args, &priorArgs)
		for _, key := range []string{"todo_owner_path", "destination_path", "todo_label", "expected_revision"} {
			if value, ok := args[key]; !ok || string(value) == "\"\"" {
				if prior, ok := priorArgs[key]; ok {
					args[key] = prior
				}
			}
		}
		invocation.Args, _ = json.Marshal(args)
	}
	if capability.Name == control.CapabilityManagerScheduleMove {
		if err := e.prepareManagerMove(ctx, &invocation, priorOperation); err != nil {
			return nil, err
		}
	}
	if !finishedReplay && (capability.Name == control.CapabilityManagerSchedule || capability.Name == control.CapabilityManagerScheduleStop) {
		if err := e.preflightManagerSchedule(ctx, invocation); err != nil {
			return nil, err
		}
	}
	if capability.Name == control.CapabilityEngineerCancelWakeup {
		if len(resumeOnSuccess) > 0 && resumeOnSuccess[0] {
			return nil, errors.New("wakeup cancellation is immediate and does not support resume_on_success")
		}
		var input control.EngineerCancelWakeupInput
		_ = json.Unmarshal(invocation.Args, &input)
		return e.cancelOwnWakeup(ctx, input.WakeupID)
	}
	if capability.Name == control.CapabilityEngineerBoardWatchUnregister {
		if len(resumeOnSuccess) > 0 && resumeOnSuccess[0] {
			return nil, errors.New("board watch unregistration is immediate and does not support resume_on_success")
		}
		var input control.EngineerBoardWatchUnregisterInput
		_ = json.Unmarshal(invocation.Args, &input)
		return e.unregisterOwnBoardWatch(ctx, input.WatchID)
	}
	if capability.Name == control.CapabilityEngineerBoardWatchRegister {
		if err := e.preflightBoardWatchRegister(ctx, invocation); err != nil {
			return nil, err
		}
	}
	if capability.Name == control.CapabilityResponsibilityDesignate && !finishedReplay {
		if err := e.preflightResponsibilityDesignate(ctx, invocation); err != nil {
			return nil, err
		}
	}
	if capability.Name == control.CapabilityResponsibilityRevoke && !finishedReplay {
		if err := e.preflightResponsibilityRevoke(ctx, invocation); err != nil {
			return nil, err
		}
	}
	if capability.Name == control.CapabilityAgentTaskSubmitResult || capability.Name == control.CapabilityAgentTaskReviewResult {
		if len(resumeOnSuccess) > 0 && resumeOnSuccess[0] {
			return nil, errors.New("immediate task metadata does not support resume_on_success")
		}
		actor := model.AgentTaskActor{ProjectPath: e.originProjectPath, Provider: model.NormalizeSessionSource(model.SessionSource(e.provider)), SessionKey: e.sessionKey}
		var task model.AgentTask
		if capability.Name == control.CapabilityAgentTaskSubmitResult {
			var input control.AgentTaskSubmitResultInput
			json.Unmarshal(invocation.Args, &input)
			task, err = e.store.SubmitAgentTaskResult(ctx, actor, input)
		} else {
			var input control.AgentTaskReviewResultInput
			json.Unmarshal(invocation.Args, &input)
			task, err = e.store.ReviewAgentTaskResult(ctx, actor, input)
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"success": true, "terminal": true, "operator_confirmation": false, "requires_new_user_turn": false, "task_id": task.ID, "workflow": task.Workflow, "message": "Task metadata recorded. End this turn after submitting a worker result; the host waits for the worker to stop before review. No corrective turn or repository action was started."}, nil
	}
	if !finishedReplay && todocontrol.Applies(invocation.Capability) {
		if invocation.Capability == control.CapabilityTodoCreateWorktreeAndStartEngineer {
			var input control.TodoCreateWorktreeAndStartEngineerInput
			_ = json.Unmarshal(invocation.Args, &input)
			if input.WorktreePath != "" {
				return nil, fmt.Errorf("worktree_path is a host result field; omit it from proposals")
			}
		}
		ctx, cancel := context.WithTimeout(ctx, submodulePreflightTimeout)
		defer cancel()
		invocation, _, err = todocontrol.Inspect(ctx, e.store, invocation)
		if err != nil {
			return nil, fmt.Errorf("%s preflight: %w", invocation.Capability, err)
		}
	}
	if !replaying && capability.Name == control.CapabilityEngineerSendPrompt {
		if err := e.preflightEngineerSend(ctx, invocation); err != nil {
			return nil, err
		}
	}
	var preflight *submodulealign.Plan
	if capability.Name == control.CapabilityGitSubmoduleAlign {
		plan, err := e.preflightSubmoduleAlign(ctx, invocation)
		if err != nil {
			return nil, err
		}
		preflight = &plan
	}
	resume := len(resumeOnSuccess) > 0 && resumeOnSuccess[0]
	created, err := e.store.CreateControlOperation(ctx, control.Operation{
		ResumeOnSuccess: resume,
		ID:              operationID,
		ClientRequestID: strings.TrimSpace(clientRequestID),
		Capability:      capability.Name,
		Status:          control.OperationProposed,
		Invocation:      invocation,
		Source:          e.source,
		Provider:        e.provider,
		SessionKey:      e.sessionKey,
		ProjectPath:     e.originProjectPath,
		RequestedBy:     firstNonEmpty(e.provider, "embedded_agent"),
	})
	if err != nil {
		return nil, err
	}
	report, err := e.operationReport(ctx, created, created.ID != operationID || replaying)
	if err != nil || preflight == nil {
		return report, err
	}
	report["preflight"] = preflight
	report["preflight_summary"] = preflight.Preview()
	return report, nil
}

func (e *Executor) preflightEngineerSend(ctx context.Context, invocation control.Invocation) error {
	var input control.EngineerSendPromptInput
	if err := json.Unmarshal(invocation.Args, &input); err != nil {
		return err
	}
	if input.Provider == control.ProviderAuto || input.TargetSessionID != "" {
		return nil
	}
	path := input.ProjectPath
	if input.TodoID > 0 {
		path = firstNonEmpty(input.DestinationPath, path)
	}
	if path == "" {
		return nil // The host resolves names against its loaded projects.
	}
	project, err := e.store.GetProjectSummary(ctx, path, true)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // The host can resolve delegated tasks and unloaded targets.
	}
	if err != nil {
		return err
	}
	if project.CategoryPrivate && !sameCheckoutPath(project.Path, e.originProjectPath) {
		return nil // Avoid disclosing private session metadata in the proposal response.
	}
	if chosen := control.ChosenEngineerProvider(project); chosen != "" && !input.FollowCurrentSession {
		return control.EngineerSendPreferenceConflict(input.Provider, chosen)
	}
	return control.EngineerSendProviderConflict(input.Provider, control.RecordedEngineerProvider(project))
}

// preflightSubmoduleAlign runs the read-only inspection at proposal time so an
// agent learns a precise refusal immediately instead of after the operator has
// been asked. A project-scoped caller may align only its own checkout.
func (e *Executor) preflightSubmoduleAlign(ctx context.Context, invocation control.Invocation) (submodulealign.Plan, error) {
	var input control.GitSubmoduleAlignInput
	if err := json.Unmarshal(invocation.Args, &input); err != nil {
		return submodulealign.Plan{}, err
	}
	if e.scope == control.AuthorityScopeProject {
		if e.originProjectPath == "" {
			return submodulealign.Plan{}, fmt.Errorf("%s needs the calling project's path, which is unknown for this session", control.CapabilityGitSubmoduleAlign)
		}
		if !sameCheckoutPath(input.ParentPath, e.originProjectPath) {
			return submodulealign.Plan{}, fmt.Errorf("%s with project scope can align only the calling project's own checkout; pass parent_path %s", control.CapabilityGitSubmoduleAlign, e.originProjectPath)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, submodulePreflightTimeout)
	defer cancel()
	plan, err := submodulealign.Inspect(ctx, input.Request())
	if err != nil {
		var refusal *submodulealign.Refusal
		if errors.As(err, &refusal) {
			return submodulealign.Plan{}, fmt.Errorf("%s refused (%s): %s", control.CapabilityGitSubmoduleAlign, refusal.Code, refusal.Reason)
		}
		return submodulealign.Plan{}, fmt.Errorf("%s preflight failed: %w", control.CapabilityGitSubmoduleAlign, err)
	}
	return plan, nil
}

// StandingPermissionApplies reports whether a saved permission may authorize op
// automatically right now. Permissions match typed arguments only, so a
// capability whose safety depends on live repository state is rechecked here;
// every other capability is unaffected. For a submodule alignment, the state
// must still be a clean fast-forward to the pinned gitlink that needs no fetch.
func StandingPermissionApplies(ctx context.Context, op control.Operation) bool {
	if op.Capability != control.CapabilityGitSubmoduleAlign {
		return true
	}
	invocation, err := control.ValidateInvocation(op.Invocation)
	if err != nil {
		return false
	}
	var input control.GitSubmoduleAlignInput
	if json.Unmarshal(invocation.Args, &input) != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, submodulePreflightTimeout)
	defer cancel()
	plan, err := submodulealign.Inspect(ctx, input.Request())
	return err == nil && plan.StandingEligible
}

func sameCheckoutPath(a, b string) bool {
	clean := func(p string) string {
		p = filepath.Clean(strings.TrimSpace(p))
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Clean(resolved)
		}
		return p
	}
	return clean(a) == clean(b)
}

func (e *Executor) Get(ctx context.Context, operationID string) (map[string]any, error) {
	if e == nil || e.store == nil {
		return nil, errors.New("LCR control operations are unavailable")
	}
	operation, err := e.store.GetControlOperation(ctx, operationID)
	if err != nil {
		return nil, err
	}
	if operation.Source != e.source || operation.SessionKey != e.sessionKey {
		return nil, errors.New("control operation belongs to a different embedded session")
	}
	return e.operationReport(ctx, operation, false)
}

func (e *Executor) operationReport(ctx context.Context, operation control.Operation, replay bool) (map[string]any, error) {
	report := OperationReport(operation, replay)
	if operation.Status == control.OperationProposed || operation.Status == control.OperationWaitingForConfirmation {
		allowed, err := e.store.CollaborationAllowsOperation(ctx, operation)
		if err != nil {
			return nil, err
		}
		if !allowed {
			allowed, err = e.store.PermissionAllowsOperation(ctx, operation)
			if err != nil {
				return nil, err
			}
			if allowed {
				allowed = StandingPermissionApplies(ctx, operation)
			}
		}
		if allowed {
			report["automatic_delivery"] = true
			report["operator_confirmation"] = false
			report["requires_new_user_turn"] = false
			report["message"] = "A saved LCR permission covers this operation. LCR will execute it automatically through its durable queue. Continue independent authorized work without asking for approval; check get_control_operation for delivery. Queued does not mean delivered. Do not create acknowledgment-only reply loops."
		}
		if !allowed && operation.Capability == control.CapabilityAgentTaskContinue {
			serial, err := e.store.SerialFollowUpAvailable(ctx, operation)
			if err != nil {
				return nil, err
			}
			if serial {
				allowed = true
				report["automatic_delivery"] = true
				report["operator_confirmation"] = false
				report["requires_new_user_turn"] = false
				report["message"] = "The operator's serial follow-up grant covers this exact worker and caller. LCR will recheck the scope and accepted Git boundary before launch."
			}
		}
		if !allowed {
			granted, err := e.store.SupervisionAllowsOperation(ctx, operation)
			if err != nil {
				return nil, err
			}
			if granted {
				report["automatic_delivery"] = true
				report["operator_confirmation"] = false
				report["requires_new_user_turn"] = false
				report["message"] = "This task's correction grant covers this continuation, so LCR will reopen the same worker on the edits you reviewed without asking the operator again. One correction round is consumed. Check get_control_operation for delivery, then wait for the next result revision; do not resend or widen the request."
			}
		}
	}
	if operation.Status != control.OperationCanceled && operation.Status != control.OperationFailed && operation.ResumeOnSuccess && (operation.ContinuationState == "pending" || operation.ContinuationState == "armed" || operation.ContinuationState == "dispatching") {
		report["end_turn"] = true
		report["requires_new_user_turn"] = false
		report["message"] = "End this turn now: you explicitly requested continuation after this operation succeeds. LCR will continue the exact waiting session with the result if it is still eligible. Do not poll or submit more work. Operator confirmation is still required unless automatic_delivery is true. A stop, later input, session replacement, failure, or host restart suppresses automatic continuation."
	}
	if operation.ContinuationState == "suppressed" {
		report["message"] = report["message"].(string) + " Automatic continuation was suppressed: " + operation.ContinuationReason
	}
	return report, nil
}

func OperationReport(operation control.Operation, idempotentReplay bool) map[string]any {
	message := "The proposal was queued for Little Control Room. Stop this turn and ask the user to confirm it in LCR. On a later user turn, call get_control_operation."
	switch operation.Status {
	case control.OperationWaitingForConfirmation:
		message = "The proposal is waiting for explicit operator confirmation in Little Control Room. Stop this turn and wait for a new user message."
	case control.OperationRunning:
		message = "The operator confirmed the proposal. Little Control Room is executing it or waiting to deliver its durable engineer message."
	case control.OperationCompleted:
		message = "Little Control Room completed the confirmed operation."
	case control.OperationFailed:
		message = "Little Control Room could not complete the operation. Stop this turn and report the failure. Do not retry or continue later write or external-action steps from the same requested workflow through other tools."
	case control.OperationCanceled:
		message = "The operator canceled the proposal. Stop this turn and report the cancellation. Do not retry or continue later write or external-action steps from the same requested workflow through other tools."
	}
	if operation.ConfirmationBy == control.ConfirmationProjectCollaboration && operation.Status == control.OperationRunning {
		message = "Project collaboration authorized this message. Little Control Room is executing it or waiting to deliver it to the exact session."
	}
	if operation.ConfirmationBy == control.ConfirmationReviewedCorrection && operation.Status == control.OperationRunning {
		message = "LCR authorized this continuation for the reviewed worker, saved model and checkout. Wait for the next result revision; do not resend."
	}
	if operation.ConfirmationBy == control.ConfirmationDelegationSupervision && operation.Status == control.OperationRunning {
		message = "This task's correction grant authorized the continuation and consumed one round. Little Control Room is reopening the same worker on the edits you reviewed. Wait for the next result revision; do not resend."
	}
	return map[string]any{
		"success":           true,
		"operation":         operation,
		"idempotent_replay": idempotentReplay,
		"message":           message,
		"requires_new_user_turn": operation.Status == control.OperationProposed ||
			operation.Status == control.OperationWaitingForConfirmation ||
			operation.Status == control.OperationFailed ||
			operation.Status == control.OperationCanceled,
		"operator_confirmation": operation.Status == control.OperationWaitingForConfirmation,
		"terminal":              operation.Status.Terminal(),
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

// cancelOwnWakeup lets the session that scheduled a wakeup withdraw it without
// operator confirmation; cancellation only removes pending authority. Wakeups
// scheduled by anyone else stay with the operator's /wakeups dialog.
func (e *Executor) cancelOwnWakeup(ctx context.Context, wakeupID string) (map[string]any, error) {
	message, err := e.store.GetEngineerMessage(ctx, wakeupID)
	if err != nil {
		return nil, fmt.Errorf("wakeup %s not found: %w", wakeupID, err)
	}
	if !message.Scheduled() {
		return nil, fmt.Errorf("%s is not a scheduled wakeup", wakeupID)
	}
	owned := false
	if message.OperationID != "" && e.sessionKey != "" {
		if op, err := e.store.GetControlOperation(ctx, message.OperationID); err == nil {
			owned = op.Source == e.source && op.Provider == e.provider && op.SessionKey == e.sessionKey &&
				filepath.Clean(op.ProjectPath) == filepath.Clean(e.originProjectPath)
		}
	}
	if !owned {
		return nil, errors.New("only the session that scheduled this wakeup can cancel it; ask the operator to cancel it with /wakeups")
	}
	updated, canceled, err := e.store.CancelScheduledEngineerMessage(ctx, message.ID)
	if err != nil {
		return nil, err
	}
	if !canceled {
		return nil, fmt.Errorf("wakeup %s can no longer be canceled (state %s)", message.ID, updated.State)
	}
	return map[string]any{
		"success": true, "terminal": true, "operator_confirmation": false, "requires_new_user_turn": false,
		"wakeup_id": updated.ID, "state": updated.State, "message": "Wakeup canceled; it will not be delivered.",
	}, nil
}

// refuseReplacedSession keeps a conversation replaced through /handoff from
// acting for LCR. Its reports, tasks and permissions moved to the successor;
// letting it dispatch again would split that work across two sessions.
func (e *Executor) refuseReplacedSession(ctx context.Context) error {
	if e.sessionKey == "" || e.originProjectPath == "" {
		return nil
	}
	succession, replaced, err := e.store.EngineerSessionSupersededByKey(ctx, e.originProjectPath, model.SessionSource(e.provider), e.sessionKey)
	if err != nil {
		return fmt.Errorf("check whether this session was replaced: %w", err)
	}
	if !replaced {
		return nil
	}
	successor := succession.SuccessorSessionID
	if successor == "" {
		successor = "a session that is still starting"
	}
	return fmt.Errorf("this session was replaced through /handoff by %s; LCR actions are disabled here so its reports, tasks and messages stay with the successor. Continue the work in the successor session", successor)
}
