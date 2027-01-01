package control

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type CapabilityName string

const (
	CapabilityIntegrationsManage                 CapabilityName = "integrations.manage"
	CapabilityEngineerSendPrompt                 CapabilityName = "engineer.send_prompt"
	CapabilityEngineerCancelWakeup               CapabilityName = "engineer.cancel_wakeup"
	CapabilityEngineerBoardWatchRegister         CapabilityName = "engineer.board_watch_register"
	CapabilityEngineerBoardWatchUnregister       CapabilityName = "engineer.board_watch_unregister"
	CapabilityAgentTaskSubmitResult              CapabilityName = "agent_task.submit_result"
	CapabilityAgentTaskReviewResult              CapabilityName = "agent_task.review_result"
	CapabilityAgentTaskCreate                    CapabilityName = "agent_task.create"
	CapabilityAgentTaskContinue                  CapabilityName = "agent_task.continue"
	CapabilityAgentTaskClose                     CapabilityName = "agent_task.close"
	CapabilityProjectCreateAndStartEngineer      CapabilityName = "project.create_and_start_engineer"
	CapabilityProjectSetCategory                 CapabilityName = "project.set_category"
	CapabilityProjectArchive                     CapabilityName = "project.set_archive_state"
	CapabilityScratchTaskArchive                 CapabilityName = "scratch_task.archive"
	CapabilityWorktreeRemove                     CapabilityName = "worktree.remove"
	CapabilityTodoAdd                            CapabilityName = "todo.add"
	CapabilityTodoCreateWorktreeAndStartEngineer CapabilityName = "todo.create_worktree_and_start_engineer"
	CapabilityTodoRepairOwner                    CapabilityName = "todo.repair_owner"
	CapabilityTodoComplete                       CapabilityName = "todo.complete"
	CapabilitySettingsUpdate                     CapabilityName = "settings.update"
	CapabilityGitPrepareCommit                   CapabilityName = "git.prepare_commit"
	CapabilityGitSubmoduleAlign                  CapabilityName = "git.submodule_align"
	CapabilityResponsibilityDesignate            CapabilityName = "responsibility.designate"
	CapabilityResponsibilityRevoke               CapabilityName = "responsibility.revoke"
)

func CapabilityNameValues() []CapabilityName {
	return []CapabilityName{
		CapabilityIntegrationsManage,
		CapabilityEngineerSendPrompt,
		CapabilityEngineerCancelWakeup,
		CapabilityManagerSchedule, CapabilityManagerScheduleStop, CapabilityManagerScheduleMove,
		CapabilityEngineerBoardWatchRegister,
		CapabilityEngineerBoardWatchUnregister,
		CapabilityAgentTaskSubmitResult,
		CapabilityAgentTaskReviewResult,
		CapabilityAgentTaskCreate,
		CapabilityAgentTaskContinue,
		CapabilityAgentTaskClose,
		CapabilityProjectCreateAndStartEngineer,
		CapabilityProjectSetCategory,
		CapabilityProjectArchive,
		CapabilityScratchTaskArchive,
		CapabilityWorktreeRemove,
		CapabilityTodoAdd,
		CapabilityTodoCreateWorktreeAndStartEngineer,
		CapabilityTodoRepairOwner,
		CapabilityTodoComplete,
		CapabilitySettingsUpdate,
		CapabilityGitPrepareCommit,
		CapabilityGitSubmoduleAlign,
		CapabilityResponsibilityDesignate,
		CapabilityResponsibilityRevoke,
	}
}

func CapabilityNameStrings(includeEmpty bool) []string {
	return stringValues(includeEmpty, CapabilityNameValues()...)
}

type CapabilityDomain string

const (
	CapabilityDomainIntegrations   CapabilityDomain = "integrations"
	CapabilityDomainEngineer       CapabilityDomain = "engineer"
	CapabilityDomainTask           CapabilityDomain = "agent_task"
	CapabilityDomainProject        CapabilityDomain = "project"
	CapabilityDomainWorktree       CapabilityDomain = "worktree"
	CapabilityDomainTodo           CapabilityDomain = "todo"
	CapabilityDomainSettings       CapabilityDomain = "settings"
	CapabilityDomainGit            CapabilityDomain = "git"
	CapabilityDomainResponsibility CapabilityDomain = "responsibility"
)

func CapabilityDomainValues() []CapabilityDomain {
	return []CapabilityDomain{
		CapabilityDomainIntegrations,
		CapabilityDomainEngineer,
		CapabilityDomainTask,
		CapabilityDomainProject,
		CapabilityDomainWorktree,
		CapabilityDomainTodo,
		CapabilityDomainSettings,
		CapabilityDomainGit,
		CapabilityDomainResponsibility,
	}
}

func CapabilityDomainStrings(includeEmpty bool) []string {
	return stringValues(includeEmpty, CapabilityDomainValues()...)
}

func NormalizeCapabilityDomain(value string) CapabilityDomain {
	switch CapabilityDomain(strings.ToLower(strings.TrimSpace(value))) {
	case CapabilityDomainIntegrations:
		return CapabilityDomainIntegrations
	case CapabilityDomainEngineer:
		return CapabilityDomainEngineer
	case CapabilityDomainTask:
		return CapabilityDomainTask
	case CapabilityDomainProject:
		return CapabilityDomainProject
	case CapabilityDomainWorktree:
		return CapabilityDomainWorktree
	case CapabilityDomainTodo:
		return CapabilityDomainTodo
	case CapabilityDomainSettings:
		return CapabilityDomainSettings
	case CapabilityDomainGit:
		return CapabilityDomainGit
	case CapabilityDomainResponsibility:
		return CapabilityDomainResponsibility
	default:
		return ""
	}
}

type AuthorityScope string

const (
	AuthorityScopeProject   AuthorityScope = "project"
	AuthorityScopePortfolio AuthorityScope = "portfolio"
	AuthorityScopeHost      AuthorityScope = "host"
)

func AuthorityScopeValues() []AuthorityScope {
	return []AuthorityScope{
		AuthorityScopeProject,
		AuthorityScopePortfolio,
		AuthorityScopeHost,
	}
}

func AuthorityScopeStrings(includeEmpty bool) []string {
	return stringValues(includeEmpty, AuthorityScopeValues()...)
}

func NormalizeAuthorityScope(value string) AuthorityScope {
	switch AuthorityScope(strings.ToLower(strings.TrimSpace(value))) {
	case AuthorityScopeProject:
		return AuthorityScopeProject
	case AuthorityScopePortfolio:
		return AuthorityScopePortfolio
	case AuthorityScopeHost:
		return AuthorityScopeHost
	default:
		return ""
	}
}

func AuthorityAllows(available, required AuthorityScope) bool {
	rank := func(scope AuthorityScope) int {
		switch NormalizeAuthorityScope(string(scope)) {
		case AuthorityScopeProject:
			return 1
		case AuthorityScopePortfolio:
			return 2
		case AuthorityScopeHost:
			return 3
		default:
			return 0
		}
	}
	return rank(available) >= rank(required) && rank(required) > 0
}

type Provider string

const (
	ProviderAuto       Provider = "auto"
	ProviderCodex      Provider = "codex"
	ProviderOpenCode   Provider = "opencode"
	ProviderClaudeCode Provider = "claude_code"
	ProviderLCAgent    Provider = "lcagent"
)

func ProviderValues() []Provider {
	return []Provider{
		ProviderAuto,
		ProviderCodex,
		ProviderOpenCode,
		ProviderClaudeCode,
		ProviderLCAgent,
	}
}

func EngineerProviderValues() []Provider {
	return []Provider{
		ProviderCodex,
		ProviderOpenCode,
		ProviderClaudeCode,
		ProviderLCAgent,
	}
}

func ProviderStrings(includeEmpty bool) []string {
	return stringValues(includeEmpty, ProviderValues()...)
}

func EngineerProviderStrings(includeEmpty bool) []string {
	return stringValues(includeEmpty, EngineerProviderValues()...)
}

func NormalizeProvider(value string) Provider {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", string(ProviderAuto):
		return ProviderAuto
	case string(ProviderCodex):
		return ProviderCodex
	case string(ProviderOpenCode), "open-code", "open_code":
		return ProviderOpenCode
	case string(ProviderClaudeCode), "claude-code", "claude":
		return ProviderClaudeCode
	case string(ProviderLCAgent), "lc-agent", "lc_agent":
		return ProviderLCAgent
	default:
		return ""
	}
}

func (p Provider) Normalized() Provider {
	return NormalizeProvider(string(p))
}

func (p Provider) Valid() bool {
	return p.Normalized() != ""
}

func (p Provider) Label() string {
	switch p.Normalized() {
	case ProviderAuto:
		return "auto"
	case ProviderOpenCode:
		return "OpenCode"
	case ProviderClaudeCode:
		return "Claude Code"
	case ProviderLCAgent:
		return "LCAgent"
	case ProviderCodex:
		return "Codex"
	default:
		return ""
	}
}

type SessionMode string

const (
	SessionModeResumeOrNew   SessionMode = "resume_or_new"
	SessionModeNew           SessionMode = "new"
	SessionModeStartIfClosed SessionMode = "start_if_closed"
)

func SessionModeValues() []SessionMode {
	return []SessionMode{
		SessionModeResumeOrNew,
		SessionModeNew,
	}
}

func SessionModeStrings(includeEmpty bool) []string {
	return stringValues(includeEmpty, SessionModeValues()...)
}

func NormalizeSessionMode(value string) SessionMode {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", string(SessionModeResumeOrNew), "resume", "resume-or-new":
		return SessionModeResumeOrNew
	case string(SessionModeNew), "fresh", "force_new", "force-new":
		return SessionModeNew
	case string(SessionModeStartIfClosed):
		return SessionModeStartIfClosed
	default:
		return ""
	}
}

func (m SessionMode) Normalized() SessionMode {
	return NormalizeSessionMode(string(m))
}

type RiskLevel string

const (
	RiskRead        RiskLevel = "read"
	RiskWrite       RiskLevel = "write"
	RiskExternal    RiskLevel = "external"
	RiskDestructive RiskLevel = "destructive"
)

func RiskLevelValues() []RiskLevel {
	return []RiskLevel{
		RiskRead,
		RiskWrite,
		RiskExternal,
		RiskDestructive,
	}
}

func RiskLevelStrings(includeEmpty bool) []string {
	return stringValues(includeEmpty, RiskLevelValues()...)
}

type ConfirmationPolicy string

const (
	ConfirmationNone     ConfirmationPolicy = "none"
	ConfirmationRequired ConfirmationPolicy = "required"
)

type OperationStatus string

const (
	OperationProposed               OperationStatus = "proposed"
	OperationWaitingForConfirmation OperationStatus = "waiting_for_confirmation"
	OperationRunning                OperationStatus = "running"
	OperationCompleted              OperationStatus = "completed"
	OperationFailed                 OperationStatus = "failed"
	OperationCanceled               OperationStatus = "canceled"
)

type ProviderCapability struct {
	ID        Provider `json:"id"`
	Available bool     `json:"available"`
	Reason    string   `json:"reason,omitempty"`
	Features  []string `json:"features,omitempty"`
}

type Capability struct {
	Name         CapabilityName       `json:"name"`
	Domain       CapabilityDomain     `json:"domain"`
	Scope        AuthorityScope       `json:"scope"`
	Description  string               `json:"description"`
	InputSchema  map[string]any       `json:"input_schema,omitempty"`
	OutputSchema map[string]any       `json:"output_schema,omitempty"`
	Risk         RiskLevel            `json:"risk"`
	Confirmation ConfirmationPolicy   `json:"confirmation"`
	RequiresHost bool                 `json:"requires_host"`
	Async        bool                 `json:"async"`
	HostEffects  []string             `json:"host_effects,omitempty"`
	Providers    []ProviderCapability `json:"providers,omitempty"`
}

type Invocation struct {
	RequestID  string          `json:"request_id,omitempty"`
	Capability CapabilityName  `json:"capability"`
	Args       json.RawMessage `json:"args,omitempty"`
}

func ValidateInvocation(inv Invocation) (Invocation, error) {
	inv.RequestID = strings.TrimSpace(inv.RequestID)
	inv.Capability = CapabilityName(strings.TrimSpace(string(inv.Capability)))
	switch inv.Capability {
	case CapabilityManagerSchedule, CapabilityManagerScheduleStop, CapabilityManagerScheduleMove:
		return validateManagerScheduleInvocation(inv)
	case CapabilityIntegrationsManage:
		return validateIntegrationsManageInvocation(inv)
	case CapabilityEngineerSendPrompt:
		return validateEngineerSendPromptInvocation(inv)
	case CapabilityEngineerCancelWakeup:
		return validateEngineerCancelWakeupInvocation(inv)
	case CapabilityEngineerBoardWatchRegister:
		return validateEngineerBoardWatchRegisterInvocation(inv)
	case CapabilityEngineerBoardWatchUnregister:
		return validateEngineerBoardWatchUnregisterInvocation(inv)
	case CapabilityResponsibilityDesignate:
		return validateResponsibilityDesignateInvocation(inv)
	case CapabilityResponsibilityRevoke:
		return validateResponsibilityRevokeInvocation(inv)
	case CapabilityAgentTaskSubmitResult, CapabilityAgentTaskReviewResult:
		return validateAgentTaskResultInvocation(inv)
	case CapabilityAgentTaskCreate:
		return validateAgentTaskCreateInvocation(inv)
	case CapabilityAgentTaskContinue:
		return validateAgentTaskContinueInvocation(inv)
	case CapabilityAgentTaskClose:
		return validateAgentTaskCloseInvocation(inv)
	case CapabilityProjectCreateAndStartEngineer:
		return validateProjectCreateAndStartEngineerInvocation(inv)
	case CapabilityProjectSetCategory:
		return validateProjectSetCategoryInvocation(inv)
	case CapabilityProjectArchive:
		return validateProjectArchiveInvocation(inv)
	case CapabilityScratchTaskArchive:
		return validateScratchTaskArchiveInvocation(inv)
	case CapabilityWorktreeRemove:
		return validateWorktreeRemoveInvocation(inv)
	case CapabilityTodoAdd:
		return validateTodoAddInvocation(inv)
	case CapabilityTodoCreateWorktreeAndStartEngineer:
		return validateTodoCreateWorktreeAndStartEngineerInvocation(inv)
	case CapabilityTodoRepairOwner:
		return validateTodoRepairOwnerInvocation(inv)
	case CapabilityTodoComplete:
		return validateTodoCompleteInvocation(inv)
	case CapabilitySettingsUpdate:
		return validateSettingsUpdateInvocation(inv)
	case CapabilityGitPrepareCommit:
		return validateGitPrepareCommitInvocation(inv)
	case CapabilityGitSubmoduleAlign:
		return validateGitSubmoduleAlignInvocation(inv)
	case "":
		return Invocation{}, fmt.Errorf("capability is required")
	default:
		return Invocation{}, fmt.Errorf("unsupported control capability: %s", inv.Capability)
	}
}

type ResourceKind string

const (
	ResourceProject         ResourceKind = "project"
	ResourceEngineerSession ResourceKind = "engineer_session"
	ResourceTodo            ResourceKind = "todo"
	ResourceAgentTask       ResourceKind = "agent_task"
	ResourceProcess         ResourceKind = "process"
	ResourcePort            ResourceKind = "port"
	ResourceFile            ResourceKind = "file"
)

func ResourceKindValues() []ResourceKind {
	return []ResourceKind{
		ResourceProject,
		ResourceEngineerSession,
		ResourceTodo,
		ResourceAgentTask,
		ResourceProcess,
		ResourcePort,
		ResourceFile,
	}
}

func ResourceKindStrings(includeEmpty bool) []string {
	return stringValues(includeEmpty, ResourceKindValues()...)
}

type ResourceRef struct {
	Kind        ResourceKind `json:"kind"`
	ID          string       `json:"id,omitempty"`
	Path        string       `json:"path,omitempty"`
	ProjectPath string       `json:"project_path,omitempty"`
	Provider    Provider     `json:"provider,omitempty"`
	SessionID   string       `json:"session_id,omitempty"`
	TodoID      int64        `json:"todo_id,omitempty"`
	PID         int          `json:"pid,omitempty"`
	Port        int          `json:"port,omitempty"`
	Label       string       `json:"label,omitempty"`
}

func stringValues[T ~string](includeEmpty bool, values ...T) []string {
	out := make([]string, 0, len(values)+1)
	if includeEmpty {
		out = append(out, "")
	}
	for _, value := range values {
		out = append(out, string(value))
	}
	return out
}

type Operation struct {
	ResumeOnSuccess    bool            `json:"resume_on_success,omitempty"`
	ContinuationState  string          `json:"continuation_state,omitempty"`
	ContinuationReason string          `json:"continuation_reason,omitempty"`
	ID                 string          `json:"id"`
	ClientRequestID    string          `json:"client_request_id,omitempty"`
	Capability         CapabilityName  `json:"capability"`
	Status             OperationStatus `json:"status"`
	Invocation         Invocation      `json:"invocation"`
	Resources          []ResourceRef   `json:"resources,omitempty"`
	Source             string          `json:"source,omitempty"`
	Provider           string          `json:"provider,omitempty"`
	SessionKey         string          `json:"session_key,omitempty"`
	ProjectPath        string          `json:"project_path,omitempty"`
	RequestedBy        string          `json:"requested_by,omitempty"`
	Confirmed          bool            `json:"confirmed"`
	ConfirmationBy     string          `json:"confirmation_by,omitempty"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          time.Time       `json:"updated_at"`
	StartedAt          time.Time       `json:"started_at,omitempty"`
	CompletedAt        time.Time       `json:"completed_at,omitempty"`
	Result             json.RawMessage `json:"result,omitempty"`
	Error              string          `json:"error,omitempty"`
}

type EngineerMessageState string

const (
	EngineerMessageQueued     EngineerMessageState = "queued"
	EngineerMessageDelivering EngineerMessageState = "delivering"
	EngineerMessageDelivered  EngineerMessageState = "delivered"
	EngineerMessageFailed     EngineerMessageState = "failed"
)

func (s EngineerMessageState) Terminal() bool {
	switch s {
	case EngineerMessageDelivered, EngineerMessageFailed:
		return true
	default:
		return false
	}
}

type EngineerMessage struct {
	WorkerControlKey  string `json:"-"` // From a host-approved task run, never from message arguments.
	ManagerRole       string `json:"-"` // Like ManagerAutoResume, derived from the active schedule.
	ManagerAutoResume bool   `json:"-"` // Derived only from the approved schedule, never from a sender.
	CompletionSender  string `json:"-"` // Host-owned presentation metadata for a routine completion callback.
	CompletionStatus  string `json:"-"` // Folded label status; empty means model.EngineerActivityTurnEnded.

	AgentTaskRevision int64 `json:"agent_task_revision,omitempty"`
	EngineerModelSelection
	ID                       string               `json:"id"`
	OperationID              string               `json:"operation_id,omitempty"`
	AgentTaskID              string               `json:"agent_task_id,omitempty"`
	ProjectPath              string               `json:"project_path"`
	Provider                 Provider             `json:"provider"`
	SessionMode              SessionMode          `json:"session_mode"`
	RequestedTargetSessionID string               `json:"requested_target_session_id,omitempty"`
	TargetSessionID          string               `json:"target_session_id,omitempty"`
	FollowCurrentSession     bool                 `json:"follow_current_session,omitempty"`
	SubmissionUncertain      bool                 `json:"submission_uncertain,omitempty"`
	Prompt                   string               `json:"prompt"`
	Reveal                   bool                 `json:"reveal"`
	TodoID                   int64                `json:"todo_id,omitempty"`
	TodoLabel                string               `json:"todo_label,omitempty"`
	TodoText                 string               `json:"todo_text,omitempty"`
	State                    EngineerMessageState `json:"state"`
	AttemptCount             int                  `json:"attempt_count"`
	LastError                string               `json:"last_error,omitempty"`
	CreatedAt                time.Time            `json:"created_at"`
	UpdatedAt                time.Time            `json:"updated_at"`
	DeliveredAt              time.Time            `json:"delivered_at,omitempty"`
	// DeliverAt holds a scheduled wakeup until that time; ExpiresAt is when a
	// late wakeup stops being worth delivering. Ordinary messages also expire,
	// while DeliverAt remains zero for immediate delivery.
	DeliverAt  time.Time        `json:"deliver_at,omitempty"`
	ExpiresAt  time.Time        `json:"expires_at,omitempty"`
	Unattended *UnattendedGrant `json:"unattended,omitempty"`
}

// OwnerAnswer distinguishes the host's immutable card pointer from notes.
func (m EngineerMessage) OwnerAnswer() bool {
	id, ok := strings.CutPrefix(m.OperationID, "owner-card:")
	return ok && strings.HasPrefix(id, "card_") && !strings.Contains(id, ":") && m.ExpiresAt.IsZero()
}

// Scheduled reports whether the message is a timed wakeup.
func (m EngineerMessage) Scheduled() bool { return !m.DeliverAt.IsZero() }

func (m EngineerMessage) DeskFollowUp() bool {
	return m.ID != "" && m.OperationID == "desk-check:"+m.ID
}

type EngineerMessageReceipt struct {
	MessageID       string               `json:"message_id"`
	State           EngineerMessageState `json:"state"`
	Provider        Provider             `json:"provider"`
	ProjectPath     string               `json:"project_path"`
	TargetSessionID string               `json:"target_session_id,omitempty"`
	Status          string               `json:"status"`
	ExpiresAt       time.Time            `json:"expires_at,omitempty"`
}
