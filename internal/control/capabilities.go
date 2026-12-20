package control

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"
)

const (
	FeatureSendPrompt                         = "send_prompt"
	FeatureTargetSession                      = "target_session"
	FeatureSteer                              = "steer"
	FeatureDurableQueue                       = "durable_queue"
	FeatureResume                             = "resume"
	FeatureForceNew                           = "force_new"
	FeatureCreateTask                         = "create_task"
	FeatureContinueTask                       = "continue_task"
	FeatureCloseTask                          = "close_task"
	FeatureArchiveTask                        = "archive_task"
	FeatureSetProjectCategory                 = "set_project_category"
	FeatureAddTodo                            = "add_todo"
	FeatureCreateTodoWorktreeAndStartEngineer = "create_todo_worktree_and_start_engineer"
	FeatureCompleteTodo                       = "complete_todo"
	FeatureUpdateSettings                     = "update_settings"
	FeaturePrepareCommit                      = "prepare_commit"
	FeatureApprovalResponse                   = "approval_response"
	FeatureReview                             = "review"
	FeatureCompact                            = "compact"
)

const (
	HostEffectMayRevealEngineerSession   = "may_reveal_engineer_session"
	HostEffectMayCreateProjectDirectory  = "may_create_project_directory"
	HostEffectMayInitializeGitRepository = "may_initialize_git_repository"
	HostEffectMayTrackProject            = "may_track_project"
	HostEffectMaySetProjectCategory      = "may_set_project_category"
	HostEffectMayCreateTaskWorkspace     = "may_create_task_workspace"
	HostEffectMaySetProjectArchive       = "may_set_project_archive_state"
	HostEffectMayCreateProjectTodo       = "may_create_project_todo"
	HostEffectMayCreateProjectWorktree   = "may_create_project_worktree"
	HostEffectMayCompleteProjectTodo     = "may_complete_project_todo"
	HostEffectMayUpdateSettings          = "may_update_settings"
	HostEffectMayPrepareGitCommit        = "may_prepare_git_commit_preview"
)

type AgentTaskKind string

const (
	AgentTaskKindAgent    AgentTaskKind = "agent"
	AgentTaskKindSubagent AgentTaskKind = "subagent"
)

func AgentTaskKindValues() []AgentTaskKind {
	return []AgentTaskKind{
		AgentTaskKindAgent,
		AgentTaskKindSubagent,
	}
}

func AgentTaskKindStrings(includeEmpty bool) []string {
	return stringValues(includeEmpty, AgentTaskKindValues()...)
}

func NormalizeAgentTaskKind(value string) AgentTaskKind {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", string(AgentTaskKindAgent):
		return AgentTaskKindAgent
	case string(AgentTaskKindSubagent):
		return AgentTaskKindSubagent
	default:
		return ""
	}
}

func (k AgentTaskKind) Normalized() AgentTaskKind {
	return NormalizeAgentTaskKind(string(k))
}

type AgentTaskCloseStatus string

const (
	AgentTaskCloseCompleted AgentTaskCloseStatus = "completed"
	AgentTaskCloseArchived  AgentTaskCloseStatus = "archived"
	AgentTaskCloseWaiting   AgentTaskCloseStatus = "waiting"
)

func AgentTaskCloseStatusValues() []AgentTaskCloseStatus {
	return []AgentTaskCloseStatus{
		AgentTaskCloseCompleted,
		AgentTaskCloseArchived,
		AgentTaskCloseWaiting,
	}
}

func AgentTaskCloseStatusStrings(includeEmpty bool) []string {
	return stringValues(includeEmpty, AgentTaskCloseStatusValues()...)
}

func NormalizeAgentTaskCloseStatus(value string) AgentTaskCloseStatus {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", string(AgentTaskCloseCompleted):
		return AgentTaskCloseCompleted
	case string(AgentTaskCloseArchived):
		return AgentTaskCloseArchived
	case string(AgentTaskCloseWaiting):
		return AgentTaskCloseWaiting
	default:
		return ""
	}
}

func (s AgentTaskCloseStatus) Normalized() AgentTaskCloseStatus {
	return NormalizeAgentTaskCloseStatus(string(s))
}

type ProjectArchiveAction string

const (
	ProjectArchiveActionArchive   ProjectArchiveAction = "archive"
	ProjectArchiveActionUnarchive ProjectArchiveAction = "unarchive"
)

func ProjectArchiveActionValues() []ProjectArchiveAction {
	return []ProjectArchiveAction{
		ProjectArchiveActionArchive,
		ProjectArchiveActionUnarchive,
	}
}

func ProjectArchiveActionStrings(includeEmpty bool) []string {
	return stringValues(includeEmpty, ProjectArchiveActionValues()...)
}

func NormalizeProjectArchiveAction(value string) ProjectArchiveAction {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case string(ProjectArchiveActionArchive), "archived":
		return ProjectArchiveActionArchive
	case string(ProjectArchiveActionUnarchive), "restore", "active":
		return ProjectArchiveActionUnarchive
	default:
		return ""
	}
}

func (a ProjectArchiveAction) Normalized() ProjectArchiveAction {
	return NormalizeProjectArchiveAction(string(a))
}

type EngineerSendPromptInput struct {
	TodoOwnerPath   string `json:"todo_owner_path,omitempty"`
	DestinationPath string `json:"destination_path,omitempty"`
	EngineerModelSelection
	RequestID            string      `json:"request_id,omitempty"`
	ProjectPath          string      `json:"project_path"`
	ProjectName          string      `json:"project_name"`
	Provider             Provider    `json:"provider"`
	SessionMode          SessionMode `json:"session_mode"`
	TargetSessionID      string      `json:"target_session_id,omitempty"`
	FollowCurrentSession bool        `json:"follow_current_session,omitempty"`
	Prompt               string      `json:"prompt"`
	TodoID               int64       `json:"todo_id,omitempty"`
	TodoLabel            string      `json:"todo_label,omitempty"`
	TodoText             string      `json:"todo_text,omitempty"`
	Reveal               bool        `json:"reveal"`
	// DeliverAt schedules a wakeup: the message stays queued until this RFC 3339
	// time. MissedGraceMinutes is how long after it delivery is still worthwhile.
	DeliverAt          string           `json:"deliver_at,omitempty"`
	MissedGraceMinutes int              `json:"missed_grace_minutes,omitempty"`
	Unattended         *UnattendedGrant `json:"unattended,omitempty"`
}

// Scheduled reports whether the message is a timed wakeup.
func (i EngineerSendPromptInput) Scheduled() bool {
	return strings.TrimSpace(i.DeliverAt) != "" || i.Unattended != nil
}

type EngineerSendPromptResult struct {
	Status   string                 `json:"status"`
	Delivery EngineerMessageReceipt `json:"delivery"`
}

type AgentTaskCreateInput struct {
	AfterTaskStopped  string `json:"after_task_stopped,omitempty"`
	StructuredResults bool   `json:"structured_results,omitempty"`
	RepositoryWrite   bool   `json:"repository_write,omitempty"`
	MaxCorrections    int    `json:"max_corrections,omitempty"`
	EngineerModelSelection
	RequestID    string        `json:"request_id,omitempty"`
	Title        string        `json:"title"`
	Kind         AgentTaskKind `json:"kind"`
	ParentTaskID string        `json:"parent_task_id"`
	Prompt       string        `json:"prompt"`
	Provider     Provider      `json:"provider"`
	Reveal       bool          `json:"reveal"`
	Capabilities []string      `json:"capabilities"`
	Resources    []ResourceRef `json:"resources"`
}

type AgentTaskContinueInput struct {
	EngineerModelSelection
	RequestID   string      `json:"request_id,omitempty"`
	TaskID      string      `json:"task_id"`
	Prompt      string      `json:"prompt"`
	Provider    Provider    `json:"provider"`
	SessionMode SessionMode `json:"session_mode"`
	Reveal      bool        `json:"reveal"`
}

type AgentTaskCloseInput struct {
	StopSession  bool                 `json:"stop_session,omitempty"`
	RequestID    string               `json:"request_id,omitempty"`
	TaskID       string               `json:"task_id"`
	Status       AgentTaskCloseStatus `json:"status"`
	Summary      string               `json:"summary"`
	CloseSession bool                 `json:"close_session"`
}

type ScratchTaskArchiveInput struct {
	RequestID   string `json:"request_id,omitempty"`
	ProjectPath string `json:"project_path"`
	ProjectName string `json:"project_name"`
}

type ProjectArchiveInput struct {
	RequestID   string               `json:"request_id,omitempty"`
	ProjectPath string               `json:"project_path"`
	ProjectName string               `json:"project_name"`
	Action      ProjectArchiveAction `json:"action"`
	Resources   []ResourceRef        `json:"resources,omitempty"`
}

type ProjectCreateAndStartEngineerInput struct {
	EngineerModelSelection
	RequestID    string   `json:"request_id,omitempty"`
	ParentPath   string   `json:"parent_path"`
	ProjectName  string   `json:"project_name"`
	ProjectPath  string   `json:"project_path,omitempty"`
	TodoText     string   `json:"todo_text"`
	Prompt       string   `json:"prompt"`
	Provider     Provider `json:"provider"`
	Reveal       bool     `json:"reveal"`
	TodoID       int64    `json:"todo_id,omitempty"`
	TodoLabel    string   `json:"todo_label,omitempty"`
	WorktreePath string   `json:"worktree_path,omitempty"`
}

// ProjectSetCategoryInput changes only Little Control Room organization. When
// ProjectPath names an existing folder that is not loaded yet, the host may
// register it before assigning the category. It must never create the folder or
// turn the request into project TODO/worktree/engineer work.
type ProjectSetCategoryInput struct {
	RequestID    string `json:"request_id,omitempty"`
	ProjectPath  string `json:"project_path"`
	ProjectName  string `json:"project_name"`
	CategoryName string `json:"category_name"`
}

type ProjectSetCategoryResult struct {
	ProjectPath  string `json:"project_path"`
	CategoryName string `json:"category_name"`
	Registered   bool   `json:"registered"`
	Status       string `json:"status"`
}

type TodoAddInput struct {
	TodoOwnerPath string `json:"todo_owner_path,omitempty"`
	RequestID     string `json:"request_id,omitempty"`
	ProjectPath   string `json:"project_path"`
	ProjectName   string `json:"project_name"`
	Text          string `json:"text"`
}

type TodoCreateWorktreeAndStartEngineerInput struct {
	TodoOwnerPath string `json:"todo_owner_path,omitempty"`
	EngineerModelSelection
	RequestID    string   `json:"request_id,omitempty"`
	ProjectPath  string   `json:"project_path"`
	ProjectName  string   `json:"project_name"`
	TodoText     string   `json:"todo_text"`
	Prompt       string   `json:"prompt"`
	Provider     Provider `json:"provider"`
	Reveal       bool     `json:"reveal"`
	TodoID       int64    `json:"todo_id,omitempty"`
	TodoLabel    string   `json:"todo_label,omitempty"`
	WorktreePath string   `json:"worktree_path,omitempty"`
}

type TodoCompleteInput struct {
	RequestID   string `json:"request_id,omitempty"`
	ProjectPath string `json:"project_path,omitempty"`
	ProjectName string `json:"project_name,omitempty"`
	TodoID      int64  `json:"todo_id"`
	TodoLabel   string `json:"todo_label,omitempty"`
	TodoText    string `json:"todo_text,omitempty"`
	Evidence    string `json:"evidence,omitempty"`
}

type SettingsField string

const (
	SettingsFieldIncludePaths           SettingsField = "include_paths"
	SettingsFieldExcludePaths           SettingsField = "exclude_paths"
	SettingsFieldExcludeProjectPatterns SettingsField = "exclude_project_patterns"
	SettingsFieldPrivacyMode            SettingsField = "privacy_mode"
	SettingsFieldHideReasoningSections  SettingsField = "hide_reasoning_sections"
	SettingsFieldClaudePermissionMode   SettingsField = "claude_permission_mode"
	SettingsFieldCodexLaunchPreset      SettingsField = "codex_launch_preset"
)

func SettingsFieldValues() []SettingsField {
	return []SettingsField{
		SettingsFieldIncludePaths,
		SettingsFieldExcludePaths,
		SettingsFieldExcludeProjectPatterns,
		SettingsFieldPrivacyMode,
		SettingsFieldHideReasoningSections,
		SettingsFieldClaudePermissionMode,
		SettingsFieldCodexLaunchPreset,
	}
}

func SettingsFieldStrings(includeEmpty bool) []string {
	return stringValues(includeEmpty, SettingsFieldValues()...)
}

func NormalizeSettingsField(value string) SettingsField {
	normalized := strings.ToLower(strings.TrimSpace(value))
	normalized = strings.ReplaceAll(normalized, "-", "_")
	switch normalized {
	case string(SettingsFieldIncludePaths):
		return SettingsFieldIncludePaths
	case string(SettingsFieldExcludePaths):
		return SettingsFieldExcludePaths
	case string(SettingsFieldExcludeProjectPatterns):
		return SettingsFieldExcludeProjectPatterns
	case string(SettingsFieldPrivacyMode):
		return SettingsFieldPrivacyMode
	case string(SettingsFieldHideReasoningSections):
		return SettingsFieldHideReasoningSections
	case string(SettingsFieldClaudePermissionMode):
		return SettingsFieldClaudePermissionMode
	case string(SettingsFieldCodexLaunchPreset):
		return SettingsFieldCodexLaunchPreset
	default:
		return ""
	}
}

func (f SettingsField) Normalized() SettingsField {
	return NormalizeSettingsField(string(f))
}

type SettingsUpdateOperation string

const (
	SettingsUpdateSet          SettingsUpdateOperation = "set"
	SettingsUpdateAppendUnique SettingsUpdateOperation = "append_unique"
	SettingsUpdateRemove       SettingsUpdateOperation = "remove"
)

func SettingsUpdateOperationValues() []SettingsUpdateOperation {
	return []SettingsUpdateOperation{
		SettingsUpdateSet,
		SettingsUpdateAppendUnique,
		SettingsUpdateRemove,
	}
}

func SettingsUpdateOperationStrings(includeEmpty bool) []string {
	return stringValues(includeEmpty, SettingsUpdateOperationValues()...)
}

func NormalizeSettingsUpdateOperation(value string) SettingsUpdateOperation {
	normalized := strings.ToLower(strings.TrimSpace(value))
	normalized = strings.ReplaceAll(normalized, "-", "_")
	switch normalized {
	case string(SettingsUpdateSet):
		return SettingsUpdateSet
	case string(SettingsUpdateAppendUnique), "append", "add", "add_unique":
		return SettingsUpdateAppendUnique
	case string(SettingsUpdateRemove), "delete":
		return SettingsUpdateRemove
	default:
		return ""
	}
}

func (o SettingsUpdateOperation) Normalized() SettingsUpdateOperation {
	return NormalizeSettingsUpdateOperation(string(o))
}

type SettingsChange struct {
	Field     SettingsField           `json:"field"`
	Operation SettingsUpdateOperation `json:"operation"`
	Value     string                  `json:"value"`
	Values    []string                `json:"values"`
	BoolValue bool                    `json:"bool_value"`
}

type SettingsUpdateInput struct {
	RequestID string           `json:"request_id,omitempty"`
	Changes   []SettingsChange `json:"changes"`
}

type GitPrepareCommitInput struct {
	RequestID       string `json:"request_id,omitempty"`
	ProjectPath     string `json:"project_path"`
	ProjectName     string `json:"project_name"`
	Message         string `json:"message,omitempty"`
	PushAfterCommit bool   `json:"push_after_commit"`
}

func Capabilities() []Capability {
	out := make([]Capability, 0, len(CapabilityNameValues()))
	for _, name := range CapabilityNameValues() {
		if capability, ok := CapabilityByName(name); ok {
			out = append(out, capability)
		}
	}
	return out
}

func CapabilityByName(name CapabilityName) (Capability, bool) {
	switch CapabilityName(strings.TrimSpace(string(name))) {
	case CapabilityIntegrationsManage:
		return IntegrationsManageCapability(), true
	case CapabilityEngineerSendPrompt:
		return capabilityWithCatalogMetadata(EngineerSendPromptCapability()), true
	case CapabilityManagerSchedule, CapabilityManagerScheduleStop:
		return capabilityWithCatalogMetadata(ManagerScheduleCapability(name == CapabilityManagerScheduleStop)), true
	case CapabilityEngineerCancelWakeup:
		return capabilityWithCatalogMetadata(EngineerCancelWakeupCapability()), true
	case CapabilityEngineerBoardWatchRegister:
		return capabilityWithCatalogMetadata(EngineerBoardWatchRegisterCapability()), true
	case CapabilityEngineerBoardWatchUnregister:
		return capabilityWithCatalogMetadata(EngineerBoardWatchUnregisterCapability()), true
	case CapabilityResponsibilityDesignate:
		return capabilityWithCatalogMetadata(ResponsibilityDesignateCapability()), true
	case CapabilityResponsibilityRevoke:
		return capabilityWithCatalogMetadata(ResponsibilityRevokeCapability()), true
	case CapabilityAgentTaskSubmitResult:
		return AgentTaskResultCapability(false), true
	case CapabilityAgentTaskReviewResult:
		return AgentTaskResultCapability(true), true
	case CapabilityAgentTaskCreate:
		return capabilityWithCatalogMetadata(AgentTaskCreateCapability()), true
	case CapabilityAgentTaskContinue:
		return capabilityWithCatalogMetadata(AgentTaskContinueCapability()), true
	case CapabilityAgentTaskClose:
		return capabilityWithCatalogMetadata(AgentTaskCloseCapability()), true
	case CapabilityProjectCreateAndStartEngineer:
		return capabilityWithCatalogMetadata(ProjectCreateAndStartEngineerCapability()), true
	case CapabilityProjectSetCategory:
		return capabilityWithCatalogMetadata(ProjectSetCategoryCapability()), true
	case CapabilityProjectArchive:
		return capabilityWithCatalogMetadata(ProjectArchiveCapability()), true
	case CapabilityScratchTaskArchive:
		return capabilityWithCatalogMetadata(ScratchTaskArchiveCapability()), true
	case CapabilityWorktreeRemove:
		return WorktreeRemoveCapability(), true
	case CapabilityTodoAdd:
		return capabilityWithCatalogMetadata(TodoAddCapability()), true
	case CapabilityTodoCreateWorktreeAndStartEngineer:
		return capabilityWithCatalogMetadata(TodoCreateWorktreeAndStartEngineerCapability()), true
	case CapabilityTodoRepairOwner:
		return TodoRepairOwnerCapability(), true
	case CapabilityTodoComplete:
		return capabilityWithCatalogMetadata(TodoCompleteCapability()), true
	case CapabilitySettingsUpdate:
		return capabilityWithCatalogMetadata(SettingsUpdateCapability()), true
	case CapabilityGitPrepareCommit:
		return capabilityWithCatalogMetadata(GitPrepareCommitCapability()), true
	case CapabilityGitSubmoduleAlign:
		return capabilityWithCatalogMetadata(GitSubmoduleAlignCapability()), true
	default:
		return Capability{}, false
	}
}

func EngineerSendPromptCapability() Capability {
	return Capability{
		Name:         CapabilityEngineerSendPrompt,
		Description:  "Send a message to an embedded engineer session through a durable queue. For a new assignment that should run even if the project session is closed, use session_mode=start_if_closed with an explicit provider. This requires launch approval or a matching launch grant. For project updates, use follow_current_session=true to resolve the open recipient at delivery time without launching a session. For a reply to a specific caller, use exact target_session_id; a target replaced through /handoff is forwarded to its recorded successor, and other replaced exact targets fail closed. Automatic project collaboration covers exact and follow-current messages without model changes or TODO redirects. Completed worker turns report back to the exact calling session, except when the message replies to the session that dispatched the caller. " + EngineerSendPromptModelGuidance,
		InputSchema:  engineerSendPromptInputSchema(),
		OutputSchema: engineerSendPromptOutputSchema(),
		Risk:         RiskExternal,
		Confirmation: ConfirmationRequired,
		RequiresHost: false,
		HostEffects:  []string{HostEffectMayRevealEngineerSession},
		Providers: []ProviderCapability{
			{
				ID:        ProviderCodex,
				Available: true,
				Features:  []string{FeatureSendPrompt, FeatureTargetSession, FeatureSteer, FeatureDurableQueue, FeatureResume, FeatureForceNew, FeatureApprovalResponse, FeatureReview, FeatureCompact},
			},
			{
				ID:        ProviderOpenCode,
				Available: true,
				Features:  []string{FeatureSendPrompt, FeatureTargetSession, FeatureDurableQueue, FeatureResume, FeatureForceNew, FeatureApprovalResponse},
			},
			{
				ID:        ProviderClaudeCode,
				Available: true,
				Features:  []string{FeatureSendPrompt, FeatureTargetSession, FeatureDurableQueue, FeatureResume, FeatureForceNew},
			},
			{
				ID:        ProviderLCAgent,
				Available: true,
				Reason:    "experimental",
				Features:  []string{FeatureSendPrompt, FeatureTargetSession, FeatureDurableQueue, FeatureResume, FeatureForceNew},
			},
		},
	}
}

func AgentTaskCreateCapability() Capability {
	return Capability{
		Name:         CapabilityAgentTaskCreate,
		Description:  "Create a delegated agent task. An isolated worker checkout has a separate managed browser profile. For sign-in-dependent work, first consider the exact authorized session that is already signed in. When replacing a worker, set after_task_stopped to its task ID: creation is refused until its stop has completed. Confirm the stop receipt before requesting replacement work.",
		InputSchema:  agentTaskCreateInputSchema(),
		OutputSchema: agentTaskOutputSchema(),
		Risk:         RiskExternal,
		Confirmation: ConfirmationRequired,
		RequiresHost: true,
		HostEffects:  []string{HostEffectMayCreateTaskWorkspace, HostEffectMayRevealEngineerSession},
		Providers:    EngineerSendPromptCapability().Providers,
	}
}

func AgentTaskContinueCapability() Capability {
	return Capability{
		Name:         CapabilityAgentTaskContinue,
		Description:  "Continue a visible delegated task, including new work after an accepted result when its checkout still matches the accepted handoff. Earlier result/review revisions remain immutable. Omitted model fields retain its saved choice.",
		InputSchema:  agentTaskContinueInputSchema(),
		OutputSchema: agentTaskOutputSchema(),
		Risk:         RiskExternal,
		Confirmation: ConfirmationRequired,
		RequiresHost: true,
		HostEffects:  []string{HostEffectMayRevealEngineerSession},
		Providers:    EngineerSendPromptCapability().Providers,
	}
}

func AgentTaskCloseCapability() Capability {
	return Capability{
		Name:         CapabilityAgentTaskClose,
		Description:  "Mark a task completed or waiting, or move it to Trash. Structured tasks require an accepted current result via agent_task.review_result before status completed; inspect work.agent_task_get first. For worktree deletion use worktree.remove directly, which also moves associated tasks to Trash; do not mark them completed as a cleanup prerequisite. Status archived discards a task record without accepting its result. To stop a running worker, use status waiting with stop_session true: this interrupts/closes its session and stops its managed runtimes before releasing ownership. Wait for the completed receipt before launching a replacement. close_session alone only closes idle sessions.",
		InputSchema:  agentTaskCloseInputSchema(),
		OutputSchema: agentTaskOutputSchema(),
		Risk:         RiskWrite,
		Confirmation: ConfirmationRequired,
		RequiresHost: true,
	}
}

func ProjectCreateAndStartEngineerCapability() Capability {
	return Capability{
		Name:         CapabilityProjectCreateAndStartEngineer,
		Description:  "Create a new or register an existing untracked Git repository, add a tracked TODO, prepare a dedicated worktree, and start an engineer session there.",
		InputSchema:  projectCreateAndStartEngineerInputSchema(),
		OutputSchema: todoCreateWorktreeAndStartEngineerOutputSchema(),
		Risk:         RiskExternal,
		Confirmation: ConfirmationRequired,
		RequiresHost: true,
		HostEffects: []string{
			HostEffectMayCreateProjectDirectory,
			HostEffectMayInitializeGitRepository,
			HostEffectMayTrackProject,
			HostEffectMayCreateProjectTodo,
			HostEffectMayCreateProjectWorktree,
			HostEffectMayRevealEngineerSession,
		},
		Providers: EngineerSendPromptCapability().Providers,
	}
}

func ProjectSetCategoryCapability() Capability {
	return Capability{
		Name:         CapabilityProjectSetCategory,
		Description:  "Place a project in an existing Little Control Room category, registering an existing folder first when needed. This changes only LCR organization and never creates project work.",
		InputSchema:  projectSetCategoryInputSchema(),
		OutputSchema: projectSetCategoryOutputSchema(),
		Risk:         RiskWrite,
		Confirmation: ConfirmationRequired,
		RequiresHost: true,
		HostEffects:  []string{HostEffectMayTrackProject, HostEffectMaySetProjectCategory},
		Providers: []ProviderCapability{{
			ID:        ProviderAuto,
			Available: true,
			Features:  []string{FeatureSetProjectCategory},
		}},
	}
}

func ProjectArchiveCapability() Capability {
	return Capability{
		Name:         CapabilityProjectArchive,
		Description:  "Move an in-scope regular loaded project between the Active and Archived project-list tabs without touching its files or scope. Repository roots move their linked worktrees with them.",
		InputSchema:  projectArchiveInputSchema(),
		OutputSchema: projectArchiveOutputSchema(),
		Risk:         RiskWrite,
		Confirmation: ConfirmationRequired,
		RequiresHost: true,
		HostEffects:  []string{HostEffectMaySetProjectArchive},
		Providers: []ProviderCapability{{
			ID:        ProviderAuto,
			Available: true,
			Features:  []string{FeatureArchiveTask},
		}},
	}
}

func ScratchTaskArchiveCapability() Capability {
	return Capability{
		Name:         CapabilityScratchTaskArchive,
		Description:  "Archive a scratch task project so it leaves the active dashboard but remains recoverable on disk.",
		InputSchema:  scratchTaskArchiveInputSchema(),
		OutputSchema: scratchTaskArchiveOutputSchema(),
		Risk:         RiskWrite,
		Confirmation: ConfirmationRequired,
		RequiresHost: true,
		Providers: []ProviderCapability{{
			ID:        ProviderAuto,
			Available: true,
			Features:  []string{FeatureArchiveTask},
		}},
	}
}

func TodoAddCapability() Capability {
	return Capability{
		Name:         CapabilityTodoAdd,
		Description:  "Add a TODO to the selected or named loaded project's repository backlog. Verified linked checkouts use their repository owner; non-Git projects retain their own backlog. No worktree or engineer is started.",
		InputSchema:  todoAddInputSchema(),
		OutputSchema: todoAddOutputSchema(),
		Risk:         RiskWrite,
		Confirmation: ConfirmationRequired,
		RequiresHost: true,
		HostEffects:  []string{HostEffectMayCreateProjectTodo},
		Providers: []ProviderCapability{{
			ID:        ProviderAuto,
			Available: true,
			Features:  []string{FeatureAddTodo},
		}},
	}
}

func TodoCreateWorktreeAndStartEngineerCapability() Capability {
	return Capability{
		Name:         CapabilityTodoCreateWorktreeAndStartEngineer,
		Description:  "Create a repository-owned TODO (or use an eligible existing todo_id), prepare a dedicated Git worktree, and start an engineer session there. When an embedded session proposes it, that engineer's launch turn and its replies to the same session's later engineer.send_prompt messages are reported back to that exact session.",
		InputSchema:  todoCreateWorktreeAndStartEngineerInputSchema(),
		OutputSchema: todoCreateWorktreeAndStartEngineerOutputSchema(),
		Risk:         RiskExternal,
		Confirmation: ConfirmationRequired,
		RequiresHost: true,
		HostEffects: []string{
			HostEffectMayCreateProjectTodo,
			HostEffectMayCreateProjectWorktree,
			HostEffectMayRevealEngineerSession,
		},
		Providers: EngineerSendPromptCapability().Providers,
	}
}

func TodoCompleteCapability() Capability {
	return Capability{
		Name:         CapabilityTodoComplete,
		Description:  "Mark an existing project TODO item complete after user confirmation.",
		InputSchema:  todoCompleteInputSchema(),
		OutputSchema: todoCompleteOutputSchema(),
		Risk:         RiskWrite,
		Confirmation: ConfirmationRequired,
		RequiresHost: true,
		HostEffects:  []string{HostEffectMayCompleteProjectTodo},
		Providers: []ProviderCapability{{
			ID:        ProviderAuto,
			Available: true,
			Features:  []string{FeatureCompleteTodo},
		}},
	}
}

func SettingsUpdateCapability() Capability {
	return Capability{
		Name:         CapabilitySettingsUpdate,
		Description:  "Apply confirmed Little Control Room settings changes without delegating through a project engineer session.",
		InputSchema:  settingsUpdateInputSchema(),
		OutputSchema: settingsUpdateOutputSchema(),
		Risk:         RiskWrite,
		Confirmation: ConfirmationRequired,
		RequiresHost: true,
		HostEffects:  []string{HostEffectMayUpdateSettings},
		Providers: []ProviderCapability{{
			ID:        ProviderAuto,
			Available: true,
			Features:  []string{FeatureUpdateSettings},
		}},
	}
}

func GitPrepareCommitCapability() Capability {
	return Capability{
		Name:         CapabilityGitPrepareCommit,
		Description:  "Open the existing project commit preview flow for a loaded project. Preparing the preview never commits or pushes; the operator must confirm in the normal TUI commit dialog.",
		InputSchema:  gitPrepareCommitInputSchema(),
		OutputSchema: gitPrepareCommitOutputSchema(),
		Risk:         RiskWrite,
		Confirmation: ConfirmationRequired,
		RequiresHost: true,
		HostEffects:  []string{HostEffectMayPrepareGitCommit},
		Providers: []ProviderCapability{{
			ID:        ProviderAuto,
			Available: true,
			Features:  []string{FeaturePrepareCommit},
		}},
	}
}

func NormalizeEngineerSendPromptInput(input EngineerSendPromptInput) (EngineerSendPromptInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	input.ProjectPath = strings.TrimSpace(input.ProjectPath)
	if input.ProjectPath != "" {
		input.ProjectPath = filepath.Clean(input.ProjectPath)
	}
	input.ProjectName = strings.TrimSpace(input.ProjectName)
	input.Provider = input.Provider.Normalized()
	if input.Provider == "" {
		return EngineerSendPromptInput{}, fmt.Errorf("unsupported engineer provider: %s", input.Provider)
	}
	input.SessionMode = input.SessionMode.Normalized()
	if input.SessionMode == "" {
		return EngineerSendPromptInput{}, fmt.Errorf("unsupported engineer session mode: %s", input.SessionMode)
	}
	input.TargetSessionID = strings.TrimSpace(input.TargetSessionID)
	input.Prompt = strings.TrimSpace(input.Prompt)
	input.TodoLabel = strings.TrimSpace(input.TodoLabel)
	input.TodoText = strings.TrimSpace(input.TodoText)
	if input.TodoID < 0 {
		return EngineerSendPromptInput{}, fmt.Errorf("todo_id cannot be negative")
	}
	if input.ProjectPath == "" && input.ProjectName == "" {
		return EngineerSendPromptInput{}, fmt.Errorf("project_path or project_name is required")
	}
	if input.TargetSessionID != "" && input.SessionMode != SessionModeResumeOrNew {
		return EngineerSendPromptInput{}, fmt.Errorf("target_session_id requires session_mode %s", SessionModeResumeOrNew)
	}
	if input.TargetSessionID != "" && input.Provider == ProviderAuto {
		return EngineerSendPromptInput{}, fmt.Errorf("target_session_id requires an explicit engineer provider")
	}
	if input.FollowCurrentSession {
		if input.TargetSessionID != "" || input.SessionMode != SessionModeResumeOrNew || input.Provider == ProviderAuto {
			return EngineerSendPromptInput{}, fmt.Errorf("follow_current_session requires an explicit provider, session_mode resume_or_new, and no target_session_id")
		}
		if input.TodoID != 0 || input.EngineerModelSelection != (EngineerModelSelection{}) {
			return EngineerSendPromptInput{}, fmt.Errorf("follow_current_session cannot change models or redirect TODO work")
		}
	}
	if input.SessionMode == SessionModeStartIfClosed &&
		(input.Provider == ProviderAuto || input.TodoID != 0 || input.Scheduled() || input.EngineerModelSelection != (EngineerModelSelection{})) {
		return EngineerSendPromptInput{}, fmt.Errorf("start_if_closed requires an explicit provider and cannot schedule delivery, change models, or redirect TODO work")
	}
	if input.Prompt == "" {
		return EngineerSendPromptInput{}, fmt.Errorf("prompt is required")
	}
	if err := input.EngineerModelSelection.Normalize(input.Provider); err != nil {
		return EngineerSendPromptInput{}, err
	}
	if err := normalizeWakeup(&input); err != nil {
		return EngineerSendPromptInput{}, err
	}
	return input, nil
}

func normalizeWakeup(input *EngineerSendPromptInput) error {
	input.DeliverAt = strings.TrimSpace(input.DeliverAt)
	if input.DeliverAt == "" {
		if input.Unattended != nil || input.MissedGraceMinutes != 0 {
			return fmt.Errorf("unattended and missed_grace_minutes require deliver_at")
		}
		return nil
	}
	at, err := ParseWakeupTime(input.DeliverAt)
	if err != nil {
		return err
	}
	input.DeliverAt = at.UTC().Format(time.RFC3339)
	if input.TargetSessionID == "" {
		return fmt.Errorf("a scheduled wakeup requires an exact target_session_id so it resumes the session you inspected")
	}
	if input.TodoID != 0 || input.EngineerModelSelection != (EngineerModelSelection{}) {
		return fmt.Errorf("a scheduled wakeup cannot change models or redirect TODO work")
	}
	if input.MissedGraceMinutes < 0 || input.MissedGraceMinutes > MaxWakeupGraceMinutes {
		return fmt.Errorf("missed_grace_minutes must be between 0 and %d", MaxWakeupGraceMinutes)
	}
	if input.MissedGraceMinutes == 0 {
		input.MissedGraceMinutes = DefaultWakeupGraceMinutes
	}
	grant := UnattendedGrant{}
	if input.Unattended != nil {
		grant = *input.Unattended
	}
	grant, err = NormalizeUnattendedGrant(grant)
	if err != nil {
		return err
	}
	input.Unattended = &grant
	return nil
}

func NormalizeAgentTaskCreateInput(input AgentTaskCreateInput) (AgentTaskCreateInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	input.Title = strings.TrimSpace(input.Title)
	if input.Title == "" {
		return AgentTaskCreateInput{}, fmt.Errorf("agent task title is required")
	}
	input.Kind = input.Kind.Normalized()
	if input.Kind == "" {
		return AgentTaskCreateInput{}, fmt.Errorf("unsupported agent task kind: %s", input.Kind)
	}
	input.ParentTaskID = strings.TrimSpace(input.ParentTaskID)
	input.AfterTaskStopped = strings.TrimSpace(input.AfterTaskStopped)
	if input.Kind == AgentTaskKindSubagent && input.ParentTaskID == "" {
		return AgentTaskCreateInput{}, fmt.Errorf("parent_task_id is required for subagent tasks")
	}
	input.Prompt = strings.TrimSpace(input.Prompt)
	input.Provider = input.Provider.Normalized()
	if input.Provider == "" {
		return AgentTaskCreateInput{}, fmt.Errorf("unsupported engineer provider: %s", input.Provider)
	}
	input.Capabilities = normalizeCapabilityList(input.Capabilities)
	input.Resources = normalizeResourceRefs(input.Resources)
	if err := input.EngineerModelSelection.Normalize(input.Provider); err != nil {
		return AgentTaskCreateInput{}, err
	}
	if input.MaxCorrections < 0 || input.MaxCorrections > MaxSupervisedCorrections {
		return AgentTaskCreateInput{}, fmt.Errorf("max_corrections must be between 0 and %d", MaxSupervisedCorrections)
	}
	if input.MaxCorrections > 0 && !input.StructuredResults {
		return AgentTaskCreateInput{}, fmt.Errorf("max_corrections requires structured_results, which defines the reviewed revision a correction answers")
	}
	return input, nil
}

func NormalizeAgentTaskContinueInput(input AgentTaskContinueInput) (AgentTaskContinueInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	input.TaskID = strings.TrimSpace(input.TaskID)
	if input.TaskID == "" {
		return AgentTaskContinueInput{}, fmt.Errorf("agent task id is required")
	}
	input.Prompt = strings.TrimSpace(input.Prompt)
	if input.Prompt == "" {
		return AgentTaskContinueInput{}, fmt.Errorf("prompt is required")
	}
	input.Provider = input.Provider.Normalized()
	if input.Provider == "" {
		return AgentTaskContinueInput{}, fmt.Errorf("unsupported engineer provider: %s", input.Provider)
	}
	input.SessionMode = input.SessionMode.Normalized()
	if input.SessionMode == "" || input.SessionMode == SessionModeStartIfClosed {
		return AgentTaskContinueInput{}, fmt.Errorf("unsupported engineer session mode: %s", input.SessionMode)
	}
	if err := input.EngineerModelSelection.Normalize(input.Provider); err != nil {
		return AgentTaskContinueInput{}, err
	}
	return input, nil
}

func NormalizeAgentTaskCloseInput(input AgentTaskCloseInput) (AgentTaskCloseInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	input.TaskID = strings.TrimSpace(input.TaskID)
	if input.TaskID == "" {
		return AgentTaskCloseInput{}, fmt.Errorf("agent task id is required")
	}
	input.Status = input.Status.Normalized()
	if input.Status == "" {
		return AgentTaskCloseInput{}, fmt.Errorf("unsupported agent task close status: %s", input.Status)
	}
	input.Summary = strings.TrimSpace(input.Summary)
	if input.StopSession {
		if input.Status != AgentTaskCloseWaiting {
			return AgentTaskCloseInput{}, fmt.Errorf("stop_session requires status waiting")
		}
		input.CloseSession = true
	}
	return input, nil
}

func NormalizeScratchTaskArchiveInput(input ScratchTaskArchiveInput) (ScratchTaskArchiveInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	input.ProjectPath = strings.TrimSpace(input.ProjectPath)
	if input.ProjectPath != "" {
		input.ProjectPath = filepath.Clean(input.ProjectPath)
	}
	input.ProjectName = strings.TrimSpace(input.ProjectName)
	if input.ProjectPath == "" && input.ProjectName == "" {
		return ScratchTaskArchiveInput{}, fmt.Errorf("project_path or project_name is required")
	}
	return input, nil
}

func NormalizeProjectArchiveInput(input ProjectArchiveInput) (ProjectArchiveInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	input.ProjectPath = strings.TrimSpace(input.ProjectPath)
	if input.ProjectPath != "" {
		input.ProjectPath = filepath.Clean(input.ProjectPath)
	}
	input.ProjectName = strings.TrimSpace(input.ProjectName)
	input.Resources = normalizeResourceRefs(input.Resources)
	rawAction := strings.TrimSpace(string(input.Action))
	input.Action = input.Action.Normalized()
	if input.ProjectPath == "" && input.ProjectName == "" && len(input.Resources) == 0 {
		return ProjectArchiveInput{}, fmt.Errorf("project_path, project_name, or project resources are required")
	}
	if input.Action == "" {
		return ProjectArchiveInput{}, fmt.Errorf("unsupported project archive action: %s", rawAction)
	}
	for _, resource := range input.Resources {
		if resource.Kind != ResourceProject {
			return ProjectArchiveInput{}, fmt.Errorf("project archive resources must use kind=%s", ResourceProject)
		}
		if resource.ProjectPath == "" && resource.Path == "" && resource.Label == "" {
			return ProjectArchiveInput{}, fmt.Errorf("project archive resource needs project_path, path, or label")
		}
	}
	return input, nil
}

func NormalizeProjectCreateAndStartEngineerInput(input ProjectCreateAndStartEngineerInput) (ProjectCreateAndStartEngineerInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	input.ParentPath = strings.TrimSpace(input.ParentPath)
	if input.ParentPath == "" {
		return ProjectCreateAndStartEngineerInput{}, fmt.Errorf("parent_path is required")
	}
	input.ParentPath = filepath.Clean(input.ParentPath)
	if !filepath.IsAbs(input.ParentPath) {
		return ProjectCreateAndStartEngineerInput{}, fmt.Errorf("parent_path must be absolute")
	}
	input.ProjectName = strings.TrimSpace(input.ProjectName)
	if input.ProjectName == "" {
		return ProjectCreateAndStartEngineerInput{}, fmt.Errorf("project_name is required")
	}
	if input.ProjectName == "." || input.ProjectName == ".." || filepath.Base(input.ProjectName) != input.ProjectName || strings.ContainsAny(input.ProjectName, `/\\`) {
		return ProjectCreateAndStartEngineerInput{}, fmt.Errorf("project_name must be a single folder name")
	}
	wantProjectPath := filepath.Join(input.ParentPath, input.ProjectName)
	input.ProjectPath = strings.TrimSpace(input.ProjectPath)
	if input.ProjectPath != "" && filepath.Clean(input.ProjectPath) != wantProjectPath {
		return ProjectCreateAndStartEngineerInput{}, fmt.Errorf("project_path must match parent_path and project_name")
	}
	input.ProjectPath = wantProjectPath
	input.TodoText = strings.TrimSpace(input.TodoText)
	input.Prompt = strings.TrimSpace(input.Prompt)
	if input.TodoText == "" {
		input.TodoText = input.Prompt
	}
	if input.Prompt == "" {
		input.Prompt = input.TodoText
	}
	if input.TodoText == "" {
		return ProjectCreateAndStartEngineerInput{}, fmt.Errorf("todo text is required")
	}
	if input.Prompt == "" {
		return ProjectCreateAndStartEngineerInput{}, fmt.Errorf("engineer prompt is required")
	}
	rawProvider := strings.TrimSpace(string(input.Provider))
	input.Provider = input.Provider.Normalized()
	if input.Provider == "" {
		return ProjectCreateAndStartEngineerInput{}, fmt.Errorf("unsupported engineer provider: %s", rawProvider)
	}
	input.TodoLabel = strings.TrimSpace(input.TodoLabel)
	input.WorktreePath = strings.TrimSpace(input.WorktreePath)
	if input.WorktreePath != "" {
		input.WorktreePath = filepath.Clean(input.WorktreePath)
	}
	if input.TodoID < 0 {
		return ProjectCreateAndStartEngineerInput{}, fmt.Errorf("todo_id cannot be negative")
	}
	if err := input.EngineerModelSelection.Normalize(input.Provider); err != nil {
		return ProjectCreateAndStartEngineerInput{}, err
	}
	return input, nil
}

func NormalizeProjectSetCategoryInput(input ProjectSetCategoryInput) (ProjectSetCategoryInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	input.ProjectPath = strings.TrimSpace(input.ProjectPath)
	if input.ProjectPath != "" {
		input.ProjectPath = filepath.Clean(input.ProjectPath)
		if !filepath.IsAbs(input.ProjectPath) {
			return ProjectSetCategoryInput{}, fmt.Errorf("project_path must be absolute")
		}
	}
	input.ProjectName = strings.TrimSpace(input.ProjectName)
	rawCategoryName := strings.TrimSpace(input.CategoryName)
	if strings.ContainsAny(rawCategoryName, "\r\n") {
		return ProjectSetCategoryInput{}, fmt.Errorf("category_name must be one line")
	}
	input.CategoryName = strings.Join(strings.Fields(rawCategoryName), " ")
	if input.ProjectPath == "" && input.ProjectName == "" {
		return ProjectSetCategoryInput{}, fmt.Errorf("project_path or project_name is required")
	}
	if input.CategoryName == "" {
		return ProjectSetCategoryInput{}, fmt.Errorf("category_name is required")
	}
	return input, nil
}

func NormalizeTodoAddInput(input TodoAddInput) (TodoAddInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	input.ProjectPath = strings.TrimSpace(input.ProjectPath)
	if input.ProjectPath != "" {
		input.ProjectPath = filepath.Clean(input.ProjectPath)
	}
	input.ProjectName = strings.TrimSpace(input.ProjectName)
	input.Text = strings.TrimSpace(input.Text)
	if input.ProjectPath == "" && input.ProjectName == "" {
		return TodoAddInput{}, fmt.Errorf("project_path or project_name is required")
	}
	if input.Text == "" {
		return TodoAddInput{}, fmt.Errorf("todo text is required")
	}
	return input, nil
}

func NormalizeTodoCreateWorktreeAndStartEngineerInput(input TodoCreateWorktreeAndStartEngineerInput) (TodoCreateWorktreeAndStartEngineerInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	input.ProjectPath = strings.TrimSpace(input.ProjectPath)
	if input.ProjectPath != "" {
		input.ProjectPath = filepath.Clean(input.ProjectPath)
	}
	input.ProjectName = strings.TrimSpace(input.ProjectName)
	input.TodoText = strings.TrimSpace(input.TodoText)
	input.Prompt = strings.TrimSpace(input.Prompt)
	input.TodoLabel = strings.TrimSpace(input.TodoLabel)
	input.WorktreePath = strings.TrimSpace(input.WorktreePath)
	if input.WorktreePath != "" {
		input.WorktreePath = filepath.Clean(input.WorktreePath)
	}
	input.Provider = input.Provider.Normalized()
	if input.ProjectPath == "" && input.ProjectName == "" {
		return TodoCreateWorktreeAndStartEngineerInput{}, fmt.Errorf("project_path or project_name is required")
	}
	if input.TodoText == "" {
		input.TodoText = input.Prompt
	}
	if input.Prompt == "" {
		input.Prompt = input.TodoText
	}
	if input.TodoText == "" {
		return TodoCreateWorktreeAndStartEngineerInput{}, fmt.Errorf("todo text is required")
	}
	if input.Prompt == "" {
		return TodoCreateWorktreeAndStartEngineerInput{}, fmt.Errorf("engineer prompt is required")
	}
	if input.Provider == "" {
		return TodoCreateWorktreeAndStartEngineerInput{}, fmt.Errorf("unsupported engineer provider: %s", input.Provider)
	}
	if input.TodoID < 0 {
		return TodoCreateWorktreeAndStartEngineerInput{}, fmt.Errorf("todo_id cannot be negative")
	}
	if err := input.EngineerModelSelection.Normalize(input.Provider); err != nil {
		return TodoCreateWorktreeAndStartEngineerInput{}, err
	}
	return input, nil
}

func NormalizeTodoCompleteInput(input TodoCompleteInput) (TodoCompleteInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	input.ProjectPath = strings.TrimSpace(input.ProjectPath)
	if input.ProjectPath != "" {
		input.ProjectPath = filepath.Clean(input.ProjectPath)
	}
	input.ProjectName = strings.TrimSpace(input.ProjectName)
	input.TodoLabel = strings.TrimSpace(input.TodoLabel)
	input.TodoText = strings.TrimSpace(input.TodoText)
	input.Evidence = strings.TrimSpace(input.Evidence)
	if input.TodoID <= 0 {
		return TodoCompleteInput{}, fmt.Errorf("todo_id is required")
	}
	return input, nil
}

func NormalizeSettingsUpdateInput(input SettingsUpdateInput) (SettingsUpdateInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	out := SettingsUpdateInput{
		RequestID: input.RequestID,
		Changes:   make([]SettingsChange, 0, len(input.Changes)),
	}
	for i, change := range input.Changes {
		normalized, err := NormalizeSettingsChange(change)
		if err != nil {
			return SettingsUpdateInput{}, fmt.Errorf("change %d: %w", i+1, err)
		}
		out.Changes = append(out.Changes, normalized)
	}
	if len(out.Changes) == 0 {
		return SettingsUpdateInput{}, fmt.Errorf("at least one settings change is required")
	}
	return out, nil
}

func NormalizeGitPrepareCommitInput(input GitPrepareCommitInput) (GitPrepareCommitInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	input.ProjectPath = strings.TrimSpace(input.ProjectPath)
	if input.ProjectPath != "" {
		input.ProjectPath = filepath.Clean(input.ProjectPath)
	}
	input.ProjectName = strings.TrimSpace(input.ProjectName)
	input.Message = strings.TrimSpace(input.Message)
	if strings.ContainsAny(input.Message, "\r\n") {
		return GitPrepareCommitInput{}, fmt.Errorf("commit message must be one line")
	}
	input.Message = strings.Join(strings.Fields(input.Message), " ")
	if input.ProjectPath == "" && input.ProjectName == "" {
		return GitPrepareCommitInput{}, fmt.Errorf("project_path or project_name is required")
	}
	return input, nil
}

func NormalizeSettingsChange(change SettingsChange) (SettingsChange, error) {
	rawField := strings.TrimSpace(string(change.Field))
	change.Field = change.Field.Normalized()
	if change.Field == "" {
		return SettingsChange{}, fmt.Errorf("unsupported settings field: %s", rawField)
	}
	rawOperation := strings.TrimSpace(string(change.Operation))
	change.Operation = change.Operation.Normalized()
	if change.Operation == "" {
		return SettingsChange{}, fmt.Errorf("unsupported settings operation: %s", rawOperation)
	}
	change.Value = strings.TrimSpace(change.Value)
	values, err := normalizeSettingsValues(change.Values)
	if err != nil {
		return SettingsChange{}, err
	}
	change.Values = values
	switch change.Operation {
	case SettingsUpdateAppendUnique, SettingsUpdateRemove:
		if len(change.Values) == 0 {
			return SettingsChange{}, fmt.Errorf("%s needs at least one value", change.Operation)
		}
	case SettingsUpdateSet:
		switch change.Field {
		case SettingsFieldIncludePaths, SettingsFieldExcludePaths, SettingsFieldExcludeProjectPatterns:
			values, err := normalizeSettingsValues(firstNonEmptySettingsValues(change.Values, change.Value))
			if err != nil {
				return SettingsChange{}, err
			}
			change.Values = values
		default:
			if change.Value == "" && !settingsFieldUsesBoolValue(change.Field) {
				return SettingsChange{}, fmt.Errorf("set needs a value for %s", change.Field)
			}
		}
	}
	return change, nil
}

func normalizeSettingsValues(values []string) ([]string, error) {
	out := make([]string, 0, len(values))
	seen := map[string]struct{}{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if strings.ContainsAny(value, "\r\n") {
			return nil, fmt.Errorf("settings values must be one line")
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out, nil
}

func firstNonEmptySettingsValues(values []string, value string) []string {
	if len(values) > 0 {
		return values
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return []string{value}
}

func settingsFieldUsesBoolValue(field SettingsField) bool {
	switch field {
	case SettingsFieldPrivacyMode, SettingsFieldHideReasoningSections:
		return true
	default:
		return false
	}
}

func decodeInvocationArgs(data json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("unexpected trailing JSON value")
		}
		return err
	}
	return nil
}

func validateEngineerSendPromptInvocation(inv Invocation) (Invocation, error) {
	if len(inv.Args) == 0 {
		return Invocation{}, fmt.Errorf("%s args are required", CapabilityEngineerSendPrompt)
	}
	var input EngineerSendPromptInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, fmt.Errorf("decode %s args: %w", CapabilityEngineerSendPrompt, err)
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if inv.RequestID != "" && input.RequestID != "" && inv.RequestID != input.RequestID {
		return Invocation{}, fmt.Errorf("request_id mismatch between invocation and %s args", CapabilityEngineerSendPrompt)
	}
	if input.RequestID == "" {
		input.RequestID = inv.RequestID
	}
	normalized, err := NormalizeEngineerSendPromptInput(input)
	if err != nil {
		return Invocation{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode normalized %s args: %w", CapabilityEngineerSendPrompt, err)
	}
	inv.RequestID = normalized.RequestID
	inv.Args = payload
	return inv, nil
}

func validateAgentTaskCreateInvocation(inv Invocation) (Invocation, error) {
	if len(inv.Args) == 0 {
		return Invocation{}, fmt.Errorf("%s args are required", CapabilityAgentTaskCreate)
	}
	var input AgentTaskCreateInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, fmt.Errorf("decode %s args: %w", CapabilityAgentTaskCreate, err)
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if inv.RequestID != "" && input.RequestID != "" && inv.RequestID != input.RequestID {
		return Invocation{}, fmt.Errorf("request_id mismatch between invocation and %s args", CapabilityAgentTaskCreate)
	}
	if input.RequestID == "" {
		input.RequestID = inv.RequestID
	}
	normalized, err := NormalizeAgentTaskCreateInput(input)
	if err != nil {
		return Invocation{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode normalized %s args: %w", CapabilityAgentTaskCreate, err)
	}
	inv.RequestID = normalized.RequestID
	inv.Args = payload
	return inv, nil
}

func validateAgentTaskContinueInvocation(inv Invocation) (Invocation, error) {
	if len(inv.Args) == 0 {
		return Invocation{}, fmt.Errorf("%s args are required", CapabilityAgentTaskContinue)
	}
	var input AgentTaskContinueInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, fmt.Errorf("decode %s args: %w", CapabilityAgentTaskContinue, err)
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if inv.RequestID != "" && input.RequestID != "" && inv.RequestID != input.RequestID {
		return Invocation{}, fmt.Errorf("request_id mismatch between invocation and %s args", CapabilityAgentTaskContinue)
	}
	if input.RequestID == "" {
		input.RequestID = inv.RequestID
	}
	normalized, err := NormalizeAgentTaskContinueInput(input)
	if err != nil {
		return Invocation{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode normalized %s args: %w", CapabilityAgentTaskContinue, err)
	}
	inv.RequestID = normalized.RequestID
	inv.Args = payload
	return inv, nil
}

func validateAgentTaskCloseInvocation(inv Invocation) (Invocation, error) {
	if len(inv.Args) == 0 {
		return Invocation{}, fmt.Errorf("%s args are required", CapabilityAgentTaskClose)
	}
	var input AgentTaskCloseInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, fmt.Errorf("decode %s args: %w", CapabilityAgentTaskClose, err)
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if inv.RequestID != "" && input.RequestID != "" && inv.RequestID != input.RequestID {
		return Invocation{}, fmt.Errorf("request_id mismatch between invocation and %s args", CapabilityAgentTaskClose)
	}
	if input.RequestID == "" {
		input.RequestID = inv.RequestID
	}
	normalized, err := NormalizeAgentTaskCloseInput(input)
	if err != nil {
		return Invocation{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode normalized %s args: %w", CapabilityAgentTaskClose, err)
	}
	inv.RequestID = normalized.RequestID
	inv.Args = payload
	return inv, nil
}

func validateScratchTaskArchiveInvocation(inv Invocation) (Invocation, error) {
	if len(inv.Args) == 0 {
		return Invocation{}, fmt.Errorf("%s args are required", CapabilityScratchTaskArchive)
	}
	var input ScratchTaskArchiveInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, fmt.Errorf("decode %s args: %w", CapabilityScratchTaskArchive, err)
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if inv.RequestID != "" && input.RequestID != "" && inv.RequestID != input.RequestID {
		return Invocation{}, fmt.Errorf("request_id mismatch between invocation and %s args", CapabilityScratchTaskArchive)
	}
	if input.RequestID == "" {
		input.RequestID = inv.RequestID
	}
	normalized, err := NormalizeScratchTaskArchiveInput(input)
	if err != nil {
		return Invocation{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode normalized %s args: %w", CapabilityScratchTaskArchive, err)
	}
	inv.RequestID = normalized.RequestID
	inv.Args = payload
	return inv, nil
}

func validateProjectCreateAndStartEngineerInvocation(inv Invocation) (Invocation, error) {
	if len(inv.Args) == 0 {
		return Invocation{}, fmt.Errorf("%s args are required", CapabilityProjectCreateAndStartEngineer)
	}
	var input ProjectCreateAndStartEngineerInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, fmt.Errorf("decode %s args: %w", CapabilityProjectCreateAndStartEngineer, err)
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if inv.RequestID != "" && input.RequestID != "" && inv.RequestID != input.RequestID {
		return Invocation{}, fmt.Errorf("request_id mismatch between invocation and %s args", CapabilityProjectCreateAndStartEngineer)
	}
	if input.RequestID == "" {
		input.RequestID = inv.RequestID
	}
	normalized, err := NormalizeProjectCreateAndStartEngineerInput(input)
	if err != nil {
		return Invocation{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode normalized %s args: %w", CapabilityProjectCreateAndStartEngineer, err)
	}
	inv.RequestID = normalized.RequestID
	inv.Args = payload
	return inv, nil
}

func validateProjectSetCategoryInvocation(inv Invocation) (Invocation, error) {
	if len(inv.Args) == 0 {
		return Invocation{}, fmt.Errorf("%s args are required", CapabilityProjectSetCategory)
	}
	var input ProjectSetCategoryInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, fmt.Errorf("decode %s args: %w", CapabilityProjectSetCategory, err)
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if inv.RequestID != "" && input.RequestID != "" && inv.RequestID != input.RequestID {
		return Invocation{}, fmt.Errorf("request_id mismatch between invocation and %s args", CapabilityProjectSetCategory)
	}
	if input.RequestID == "" {
		input.RequestID = inv.RequestID
	}
	normalized, err := NormalizeProjectSetCategoryInput(input)
	if err != nil {
		return Invocation{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode normalized %s args: %w", CapabilityProjectSetCategory, err)
	}
	inv.RequestID = normalized.RequestID
	inv.Args = payload
	return inv, nil
}

func validateProjectArchiveInvocation(inv Invocation) (Invocation, error) {
	if len(inv.Args) == 0 {
		return Invocation{}, fmt.Errorf("%s args are required", CapabilityProjectArchive)
	}
	var input ProjectArchiveInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, fmt.Errorf("decode %s args: %w", CapabilityProjectArchive, err)
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if inv.RequestID != "" && input.RequestID != "" && inv.RequestID != input.RequestID {
		return Invocation{}, fmt.Errorf("request_id mismatch between invocation and %s args", CapabilityProjectArchive)
	}
	if input.RequestID == "" {
		input.RequestID = inv.RequestID
	}
	normalized, err := NormalizeProjectArchiveInput(input)
	if err != nil {
		return Invocation{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode normalized %s args: %w", CapabilityProjectArchive, err)
	}
	inv.RequestID = normalized.RequestID
	inv.Args = payload
	return inv, nil
}

func validateTodoAddInvocation(inv Invocation) (Invocation, error) {
	if len(inv.Args) == 0 {
		return Invocation{}, fmt.Errorf("%s args are required", CapabilityTodoAdd)
	}
	var input TodoAddInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, fmt.Errorf("decode %s args: %w", CapabilityTodoAdd, err)
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if inv.RequestID != "" && input.RequestID != "" && inv.RequestID != input.RequestID {
		return Invocation{}, fmt.Errorf("request_id mismatch between invocation and %s args", CapabilityTodoAdd)
	}
	if input.RequestID == "" {
		input.RequestID = inv.RequestID
	}
	normalized, err := NormalizeTodoAddInput(input)
	if err != nil {
		return Invocation{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode normalized %s args: %w", CapabilityTodoAdd, err)
	}
	inv.RequestID = normalized.RequestID
	inv.Args = payload
	return inv, nil
}

func validateTodoCreateWorktreeAndStartEngineerInvocation(inv Invocation) (Invocation, error) {
	if len(inv.Args) == 0 {
		return Invocation{}, fmt.Errorf("%s args are required", CapabilityTodoCreateWorktreeAndStartEngineer)
	}
	var input TodoCreateWorktreeAndStartEngineerInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, fmt.Errorf("decode %s args: %w", CapabilityTodoCreateWorktreeAndStartEngineer, err)
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if inv.RequestID != "" && input.RequestID != "" && inv.RequestID != input.RequestID {
		return Invocation{}, fmt.Errorf("request_id mismatch between invocation and %s args", CapabilityTodoCreateWorktreeAndStartEngineer)
	}
	if input.RequestID == "" {
		input.RequestID = inv.RequestID
	}
	normalized, err := NormalizeTodoCreateWorktreeAndStartEngineerInput(input)
	if err != nil {
		return Invocation{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode normalized %s args: %w", CapabilityTodoCreateWorktreeAndStartEngineer, err)
	}
	inv.RequestID = normalized.RequestID
	inv.Args = payload
	return inv, nil
}

func validateTodoCompleteInvocation(inv Invocation) (Invocation, error) {
	if len(inv.Args) == 0 {
		return Invocation{}, fmt.Errorf("%s args are required", CapabilityTodoComplete)
	}
	var input TodoCompleteInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, fmt.Errorf("decode %s args: %w", CapabilityTodoComplete, err)
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if inv.RequestID != "" && input.RequestID != "" && inv.RequestID != input.RequestID {
		return Invocation{}, fmt.Errorf("request_id mismatch between invocation and %s args", CapabilityTodoComplete)
	}
	if input.RequestID == "" {
		input.RequestID = inv.RequestID
	}
	normalized, err := NormalizeTodoCompleteInput(input)
	if err != nil {
		return Invocation{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode normalized %s args: %w", CapabilityTodoComplete, err)
	}
	inv.RequestID = normalized.RequestID
	inv.Args = payload
	return inv, nil
}

func validateSettingsUpdateInvocation(inv Invocation) (Invocation, error) {
	if len(inv.Args) == 0 {
		return Invocation{}, fmt.Errorf("%s args are required", CapabilitySettingsUpdate)
	}
	var input SettingsUpdateInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, fmt.Errorf("decode %s args: %w", CapabilitySettingsUpdate, err)
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if inv.RequestID != "" && input.RequestID != "" && inv.RequestID != input.RequestID {
		return Invocation{}, fmt.Errorf("request_id mismatch between invocation and %s args", CapabilitySettingsUpdate)
	}
	if input.RequestID == "" {
		input.RequestID = inv.RequestID
	}
	normalized, err := NormalizeSettingsUpdateInput(input)
	if err != nil {
		return Invocation{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode normalized %s args: %w", CapabilitySettingsUpdate, err)
	}
	inv.RequestID = normalized.RequestID
	inv.Args = payload
	return inv, nil
}

func validateGitPrepareCommitInvocation(inv Invocation) (Invocation, error) {
	if len(inv.Args) == 0 {
		return Invocation{}, fmt.Errorf("%s args are required", CapabilityGitPrepareCommit)
	}
	var input GitPrepareCommitInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, fmt.Errorf("decode %s args: %w", CapabilityGitPrepareCommit, err)
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if inv.RequestID != "" && input.RequestID != "" && inv.RequestID != input.RequestID {
		return Invocation{}, fmt.Errorf("request_id mismatch between invocation and %s args", CapabilityGitPrepareCommit)
	}
	if input.RequestID == "" {
		input.RequestID = inv.RequestID
	}
	normalized, err := NormalizeGitPrepareCommitInput(input)
	if err != nil {
		return Invocation{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode normalized %s args: %w", CapabilityGitPrepareCommit, err)
	}
	inv.RequestID = normalized.RequestID
	inv.Args = payload
	return inv, nil
}

func normalizeCapabilityList(capabilities []string) []string {
	out := make([]string, 0, len(capabilities))
	seen := map[string]struct{}{}
	for _, capability := range capabilities {
		capability = strings.TrimSpace(capability)
		if capability == "" {
			continue
		}
		if _, ok := seen[capability]; ok {
			continue
		}
		seen[capability] = struct{}{}
		out = append(out, capability)
	}
	return out
}

func normalizeResourceRefs(resources []ResourceRef) []ResourceRef {
	out := make([]ResourceRef, 0, len(resources))
	for _, resource := range resources {
		resource.Kind = ResourceKind(strings.TrimSpace(string(resource.Kind)))
		resource.ID = strings.TrimSpace(resource.ID)
		resource.Path = strings.TrimSpace(resource.Path)
		if resource.Path != "" {
			resource.Path = filepath.Clean(resource.Path)
		}
		resource.ProjectPath = strings.TrimSpace(resource.ProjectPath)
		if resource.ProjectPath != "" {
			resource.ProjectPath = filepath.Clean(resource.ProjectPath)
		}
		resource.Provider = resource.Provider.Normalized()
		resource.SessionID = strings.TrimSpace(resource.SessionID)
		resource.Label = strings.TrimSpace(resource.Label)
		if resource.Kind == "" {
			continue
		}
		out = append(out, resource)
	}
	return out
}

func resourceRefInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"kind":         map[string]any{"type": "string", "enum": ResourceKindStrings(false)},
			"id":           map[string]any{"type": "string"},
			"path":         map[string]any{"type": "string"},
			"project_path": map[string]any{"type": "string"},
			"provider":     map[string]any{"type": "string", "enum": ProviderStrings(true)},
			"session_id":   map[string]any{"type": "string"},
			"todo_id":      map[string]any{"type": "integer"},
			"pid":          map[string]any{"type": "integer"},
			"port":         map[string]any{"type": "integer"},
			"label":        map[string]any{"type": "string"},
		},
		"required": []string{"kind", "id", "path", "project_path", "provider", "session_id", "todo_id", "pid", "port", "label"},
	}
}

func engineerSendPromptInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"todo_owner_path":  map[string]any{"type": "string", "description": "Expected resolved path. The host fills it when omitted and refuses if live resolution changes before execution."},
			"destination_path": map[string]any{"type": "string", "description": "Expected resolved path. The host fills it when omitted and refuses if live resolution changes before execution."},
			"model":            engineerModelProperty(),
			"model_provider":   engineerModelProviderProperty(),
			"reasoning_effort": engineerEffortProperty(),
			"select_model":     engineerSelectModelProperty(),
			"request_id": map[string]any{
				"type":        "string",
				"description": "Optional stable idempotency key for this request.",
			},
			"project_path": map[string]any{
				"type":        "string",
				"description": "Exact project path, or empty when project_name is supplied for later resolution.",
			},
			"project_name": map[string]any{
				"type":        "string",
				"description": "Project name when path is unavailable, or empty.",
			},
			"provider": map[string]any{
				"type": "string",
				"enum": ProviderStrings(false),
			},
			"session_mode": map[string]any{
				"type":        "string",
				"enum":        append(SessionModeStrings(false), string(SessionModeStartIfClosed)),
				"description": "For a new assignment, start_if_closed uses the open session for the explicit provider, or starts a fresh session when none is open. It needs launch approval or a matching launch grant. Do not combine it with an exact target, follow_current_session, a model change, scheduling or a TODO redirect. Use new to explicitly request a fresh conversation.",
			},
			"target_session_id": map[string]any{
				"type":        "string",
				"description": "Exact inspected recipient session id. LCR keeps the message bound to this recipient while queued and fails rather than silently retargeting it. Requires an explicit provider and session_mode=resume_or_new.",
			},
			"follow_current_session": map[string]any{
				"type":        "boolean",
				"description": "For project updates: deliver to the currently open session of the explicit provider, resolving it when delivery becomes possible. Waits if none is open; never launches a session. Mutually exclusive with target_session_id, model changes, and TODO redirects; requires resume_or_new. Use exact target_session_id for replies to a specific caller. Once submission may have occurred, restart retries stay bound to that recipient.",
			},
			"prompt": map[string]any{
				"type":        "string",
				"description": "Message or executable handoff to send to the engineer session.",
			},
			"todo_id": map[string]any{
				"type":        "integer",
				"description": "Open repository-owned TODO ID, or 0 to omit tracking. project_path may name its repository root or a verified linked checkout; TODO work routing retains the worker checkout and exact session. A different repository is refused before confirmation. To message a session without a TODO redirect, omit todo_id; otherwise use the repository root path.",
			},
			"todo_text": map[string]any{
				"type":        "string",
				"description": "Text of the tracked TODO for display and engineer context, or empty.",
			},
			"todo_label": map[string]any{
				"type":        "string",
				"description": "Short display label for the tracked TODO, or empty.",
			},
			"reveal": map[string]any{
				"type":        "boolean",
				"description": "Whether the host should reveal the engineer session after sending.",
			},
			"deliver_at": map[string]any{
				"type":        "string",
				"description": "Schedules a wakeup: hold the message until this RFC 3339 time with offset, then resume the exact target_session_id. Requires target_session_id; never auto-approved, so the operator confirms the time and the unattended grant. Persists across LCR restarts but only fires while LCR is running; a wakeup later than missed_grace_minutes past its time is reported as missed instead of delivered. List pending wakeups with the engineer.wakeup_list query; the session that scheduled one can withdraw it with engineer.cancel_wakeup.",
			},
			"missed_grace_minutes": map[string]any{
				"type":        "integer",
				"description": "Minutes after deliver_at during which a late wakeup is still delivered. Default 60, maximum 1440. Requires deliver_at.",
			},
			"unattended": unattendedGrantSchema(),
		},
		"required": []string{"project_path", "project_name", "provider", "session_mode", "prompt", "reveal"},
	}
}

func engineerSendPromptOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"status": map[string]any{"type": "string"},
			"delivery": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"message_id": map[string]any{"type": "string"},
					"state": map[string]any{
						"type": "string",
						"enum": []string{string(EngineerMessageQueued), string(EngineerMessageDelivering), string(EngineerMessageDelivered), string(EngineerMessageFailed)},
					},
					"provider": map[string]any{
						"type": "string",
						"enum": EngineerProviderStrings(false),
					},
					"project_path":      map[string]any{"type": "string"},
					"target_session_id": map[string]any{"type": "string"},
					"expires_at":        map[string]any{"type": "string", "format": "date-time"},
					"status":            map[string]any{"type": "string"},
				},
				"required": []string{"message_id", "state", "provider", "project_path", "status"},
			},
		},
		"required": []string{"status", "delivery"},
	}
}

func agentTaskCreateInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"structured_results": map[string]any{"type": "boolean", "description": "Require a worker-bound structured result and exact-caller revision review. Authorizes only these task metadata submissions."},
			"max_corrections":    map[string]any{"type": "integer", "minimum": 0, "maximum": MaxSupervisedCorrections, "description": "Correction rounds this one confirmation also covers, so a rejected revision can be reopened without asking the operator again. Requires structured_results. Omit or use 0 to confirm every correction. The grant covers only the same caller reopening this task in its existing session with its saved model; it is revoked by an explicit stop."},
			"repository_write":   map[string]any{"type": "boolean", "description": "Acquire exclusive managed write ownership. Session-created repository tasks use a dedicated worktree of the caller's committed HEAD by default, including nested tasks. The worker's checkout needs a clean initial baseline and idle managed writers. No automatic stash or commit."},
			"model":              engineerModelProperty(),
			"model_provider":     engineerModelProviderProperty(),
			"reasoning_effort":   engineerEffortProperty(),
			"select_model":       engineerSelectModelProperty(),
			"request_id":         map[string]any{"type": "string"},
			"title":              map[string]any{"type": "string"},
			"kind":               map[string]any{"type": "string", "enum": AgentTaskKindStrings(false)},
			"parent_task_id":     map[string]any{"type": "string"},
			"after_task_stopped": map[string]any{"type": "string", "description": "For a worker replacement, the exact predecessor task whose stop must be complete before creation."},
			"prompt":             map[string]any{"type": "string"},
			"provider": map[string]any{
				"type": "string",
				"enum": ProviderStrings(false),
			},
			"reveal":       map[string]any{"type": "boolean"},
			"capabilities": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"resources":    resourceRefsSchema(),
		},
		"required": []string{"title", "kind", "parent_task_id", "prompt", "provider", "reveal", "capabilities", "resources"},
	}
}

func agentTaskContinueInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"model":            engineerModelProperty(),
			"model_provider":   engineerModelProviderProperty(),
			"reasoning_effort": engineerEffortProperty(),
			"select_model":     engineerSelectModelProperty(),
			"request_id":       map[string]any{"type": "string"},
			"task_id":          map[string]any{"type": "string"},
			"prompt":           map[string]any{"type": "string"},
			"provider": map[string]any{
				"type": "string",
				"enum": ProviderStrings(false),
			},
			"session_mode": map[string]any{
				"type": "string",
				"enum": SessionModeStrings(false),
			},
			"reveal": map[string]any{"type": "boolean"},
		},
		"required": []string{"task_id", "prompt", "provider", "session_mode", "reveal"},
	}
}

func agentTaskCloseInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"request_id":    map[string]any{"type": "string"},
			"task_id":       map[string]any{"type": "string"},
			"status":        map[string]any{"type": "string", "enum": AgentTaskCloseStatusStrings(false), "description": "completed requires prior acceptance of the current structured result via agent_task.review_result. archived moves the record to Trash without accepting work. For worktree deletion use worktree.remove directly."},
			"summary":       map[string]any{"type": "string"},
			"close_session": map[string]any{"type": "boolean"},
			"stop_session":  map[string]any{"type": "boolean", "description": "With status waiting, explicitly interrupt and close the current worker and stop its managed runtimes. Preserves all checkout files."},
		},
		"required": []string{"task_id", "status", "summary", "close_session"},
	}
}

func scratchTaskArchiveInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"request_id":   map[string]any{"type": "string"},
			"project_path": map[string]any{"type": "string"},
			"project_name": map[string]any{"type": "string"},
		},
		"required": []string{"project_path", "project_name"},
	}
}

func scratchTaskArchiveOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"project_path":  map[string]any{"type": "string"},
			"archived_path": map[string]any{"type": "string"},
			"status":        map[string]any{"type": "string"},
		},
		"required": []string{"project_path", "archived_path", "status"},
	}
}

func projectCreateAndStartEngineerInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"model":            engineerModelProperty(),
			"model_provider":   engineerModelProviderProperty(),
			"reasoning_effort": engineerEffortProperty(),
			"select_model":     engineerSelectModelProperty(),
			"request_id":       map[string]any{"type": "string"},
			"parent_path":      map[string]any{"type": "string", "description": "Absolute existing parent directory containing the target repository path."},
			"project_name":     map[string]any{"type": "string", "description": "Single-folder name for the new or existing untracked repository."},
			"project_path":     map[string]any{"type": "string", "description": "Derived target path. Leave empty in proposals; the host fills it from parent_path and project_name."},
			"todo_text":        map[string]any{"type": "string"},
			"prompt":           map[string]any{"type": "string"},
			"provider":         map[string]any{"type": "string", "enum": ProviderStrings(false)},
			"reveal":           map[string]any{"type": "boolean"},
			"todo_id":          map[string]any{"type": "integer"},
			"todo_label":       map[string]any{"type": "string"},
			"worktree_path":    map[string]any{"type": "string"},
		},
		"required": []string{"parent_path", "project_name", "todo_text", "prompt", "provider", "reveal"},
	}
}

func projectSetCategoryInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"request_id":    map[string]any{"type": "string"},
			"project_path":  map[string]any{"type": "string", "description": "Absolute existing project folder path, or empty only when project_name identifies an already loaded project."},
			"project_name":  map[string]any{"type": "string", "description": "Exact loaded project name when path is unavailable, or an optional display name when project_path is supplied."},
			"category_name": map[string]any{"type": "string", "description": "Exact name of an existing Little Control Room project category."},
		},
		"required": []string{"project_path", "project_name", "category_name"},
	}
}

func projectSetCategoryOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"project_path":  map[string]any{"type": "string"},
			"category_name": map[string]any{"type": "string"},
			"registered":    map[string]any{"type": "boolean"},
			"status":        map[string]any{"type": "string"},
		},
		"required": []string{"project_path", "category_name", "registered", "status"},
	}
}

func projectArchiveInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"request_id":   map[string]any{"type": "string"},
			"project_path": map[string]any{"type": "string"},
			"project_name": map[string]any{"type": "string"},
			"action": map[string]any{
				"type": "string",
				"enum": ProjectArchiveActionStrings(false),
			},
			"resources": map[string]any{
				"type":        "array",
				"items":       resourceRefInputSchema(),
				"description": "Optional batch targets. Each resource must have kind=project and project_path, path, or label.",
			},
		},
		"required": []string{"project_path", "project_name", "action", "resources"},
	}
}

func projectArchiveOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"project_path": map[string]any{"type": "string"},
			"action":       map[string]any{"type": "string", "enum": ProjectArchiveActionStrings(false)},
			"archived":     map[string]any{"type": "boolean"},
			"status":       map[string]any{"type": "string"},
		},
		"required": []string{"project_path", "action", "archived", "status"},
	}
}

func todoAddInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"todo_owner_path": map[string]any{"type": "string", "description": "Expected resolved TODO owner. The host binds it before confirmation and refuses changed ownership at execution; project_path remains the requested checkout and permission scope."},
			"request_id":      map[string]any{"type": "string"},
			"project_path":    map[string]any{"type": "string", "description": "Loaded project or linked checkout. TODOs from trusted linked Git checkouts belong to the canonical repository."},
			"project_name":    map[string]any{"type": "string"},
			"text": map[string]any{
				"type":        "string",
				"description": "The exact TODO text to add to the project backlog.",
			},
		},
		"required": []string{"project_path", "project_name", "text"},
	}
}

func todoAddOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"project_path": map[string]any{"type": "string"},
			"todo_id":      map[string]any{"type": "integer"},
			"text":         map[string]any{"type": "string"},
			"status":       map[string]any{"type": "string"},
		},
		"required": []string{"project_path", "todo_id", "text", "status"},
	}
}

func todoCreateWorktreeAndStartEngineerInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"todo_owner_path":  map[string]any{"type": "string", "description": "Expected resolved path. The host fills it when omitted and refuses if live resolution changes before execution."},
			"model":            engineerModelProperty(),
			"model_provider":   engineerModelProviderProperty(),
			"reasoning_effort": engineerEffortProperty(),
			"select_model":     engineerSelectModelProperty(),
			"request_id":       map[string]any{"type": "string"},
			"project_path":     map[string]any{"type": "string"},
			"project_name":     map[string]any{"type": "string"},
			"todo_text":        map[string]any{"type": "string"},
			"prompt":           map[string]any{"type": "string"},
			"provider":         map[string]any{"type": "string", "enum": ProviderStrings(false)},
			"reveal":           map[string]any{"type": "boolean"},
			"todo_id":          map[string]any{"type": "integer", "minimum": 0, "description": "Existing open repository TODO to launch without creating another TODO. Must have no other launch, checkout or session assignment. Exact retries reuse the journal. Omit or 0 creates a new root-owned TODO; supplied IDs are never silently ignored."},
			"todo_label":       map[string]any{"type": "string"},
			"worktree_path":    map[string]any{"type": "string", "description": "Host result/recovery field. A new proposal cannot choose a destination; leave empty."},
		},
		"required": []string{"project_path", "project_name", "todo_text", "prompt", "provider", "reveal"},
	}
}

func todoCreateWorktreeAndStartEngineerOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"project_path":  map[string]any{"type": "string"},
			"todo_id":       map[string]any{"type": "integer"},
			"worktree_path": map[string]any{"type": "string"},
			"provider":      map[string]any{"type": "string", "enum": ProviderStrings(false)},
			"session_id":    map[string]any{"type": "string"},
			"status":        map[string]any{"type": "string"},
		},
		"required": []string{"project_path", "todo_id", "worktree_path", "provider", "session_id", "status"},
	}
}

func todoCompleteInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"request_id":   map[string]any{"type": "string"},
			"project_path": map[string]any{"type": "string"},
			"project_name": map[string]any{"type": "string"},
			"todo_id": map[string]any{
				"type":        "integer",
				"description": "The existing project TODO id to mark complete.",
			},
			"todo_text": map[string]any{
				"type":        "string",
				"description": "Known TODO text for confirmation display, or empty if unknown.",
			},
			"todo_label": map[string]any{
				"type":        "string",
				"description": "Short display label for the TODO, or empty if unknown.",
			},
			"evidence": map[string]any{
				"type":        "string",
				"description": "Brief evidence that the TODO is satisfied, used only for the confirmation preview.",
			},
		},
		"required": []string{"todo_id"},
	}
}

func todoCompleteOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"project_path": map[string]any{"type": "string"},
			"todo_id":      map[string]any{"type": "integer"},
			"completed":    map[string]any{"type": "boolean"},
			"status":       map[string]any{"type": "string"},
		},
		"required": []string{"project_path", "todo_id", "completed", "status"},
	}
}

func settingsUpdateInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"request_id": map[string]any{"type": "string"},
			"changes": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"properties": map[string]any{
						"field": map[string]any{
							"type":        "string",
							"enum":        SettingsFieldStrings(false),
							"description": "User-facing setting to update.",
						},
						"operation": map[string]any{
							"type":        "string",
							"enum":        SettingsUpdateOperationStrings(false),
							"description": "set replaces a value; append_unique adds missing list values; remove removes list values.",
						},
						"value": map[string]any{
							"type":        "string",
							"description": "Scalar value for set operations; empty for list operations.",
						},
						"values": map[string]any{
							"type":        "array",
							"items":       map[string]any{"type": "string"},
							"description": "List values for list settings.",
						},
						"bool_value": map[string]any{
							"type":        "boolean",
							"description": "Boolean value for boolean set operations.",
						},
					},
					"required": []string{"field", "operation", "value", "values", "bool_value"},
				},
				"description": "One or more settings changes to apply together after confirmation.",
			},
		},
		"required": []string{"changes"},
	}
}

func settingsUpdateOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"changed":     map[string]any{"type": "boolean"},
			"config_path": map[string]any{"type": "string"},
			"status":      map[string]any{"type": "string"},
		},
		"required": []string{"changed", "config_path", "status"},
	}
}

func gitPrepareCommitInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"request_id":   map[string]any{"type": "string"},
			"project_path": map[string]any{"type": "string"},
			"project_name": map[string]any{"type": "string"},
			"message": map[string]any{
				"type":        "string",
				"description": "Optional one-line commit message seed for the normal commit preview dialog; empty lets LCR generate one.",
			},
			"push_after_commit": map[string]any{
				"type":        "boolean",
				"description": "True when the user asked to commit and push. This prepares the finish/commit-and-push preview only; applying it still requires the normal TUI confirmation.",
			},
		},
		"required": []string{"project_path", "project_name", "message", "push_after_commit"},
	}
}

func gitPrepareCommitOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"project_path":      map[string]any{"type": "string"},
			"push_after_commit": map[string]any{"type": "boolean"},
			"preview_opened":    map[string]any{"type": "boolean"},
			"operator_confirms": map[string]any{"type": "boolean"},
			"status":            map[string]any{"type": "string"},
		},
		"required": []string{"project_path", "push_after_commit", "preview_opened", "operator_confirms", "status"},
	}
}

func agentTaskOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"task_id":        map[string]any{"type": "string"},
			"status":         map[string]any{"type": "string"},
			"workspace_path": map[string]any{"type": "string"},
			"provider":       map[string]any{"type": "string"},
			"session_id":     map[string]any{"type": "string"},
			"prompt_sent":    map[string]any{"type": "boolean"},
		},
		"required": []string{"task_id", "status", "workspace_path", "provider", "session_id", "prompt_sent"},
	}
}

func resourceRefsSchema() map[string]any {
	return map[string]any{
		"type": "array",
		"items": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"kind":         map[string]any{"type": "string", "enum": ResourceKindStrings(false)},
				"id":           map[string]any{"type": "string"},
				"path":         map[string]any{"type": "string"},
				"project_path": map[string]any{"type": "string"},
				"provider":     map[string]any{"type": "string", "enum": ProviderStrings(true)},
				"session_id":   map[string]any{"type": "string"},
				"todo_id":      map[string]any{"type": "integer"},
				"pid":          map[string]any{"type": "integer"},
				"port":         map[string]any{"type": "integer"},
				"label":        map[string]any{"type": "string"},
			},
			"required": []string{"kind", "id", "path", "project_path", "provider", "session_id", "todo_id", "pid", "port", "label"},
		},
	}
}

func unattendedGrantSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"description":          "What the woken session may do while the operator is away. Only approval requests it raises are answered, and only when covered; everything else stays pending for the operator. Omit or leave empty to pre-approve nothing. A session that is not approval-gated (for example YOLO mode) is not blocked by the host, so notes is also sent to the engineer as an instruction to stop at those limits.",
		"additionalProperties": false,
		"properties": map[string]any{
			"commands":         map[string]any{"type": "boolean", "description": "Accept any command approval."},
			"command_prefixes": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Accept commands that start with one of these words, such as \"go test\". Chained commands never match. Ignored when commands is true."},
			"file_changes":     map[string]any{"type": "boolean", "description": "Accept file-change approvals."},
			"tools":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Accept use of these tool names; a trailing * matches a prefix, such as mcp__playwright__*."},
			"notes":            map[string]any{"type": "string", "description": "Limits approvals cannot express, such as \"publish the already-approved queue, nothing new\". Irreversible actions (publishing, pushing, deleting, spending) must be named here to be allowed."},
			"valid_minutes":    map[string]any{"type": "integer", "description": "Minutes after delivery that the grant answers approvals. Default 120, maximum 1440."},
		},
	}
}
