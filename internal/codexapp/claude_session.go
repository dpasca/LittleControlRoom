package codexapp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"lcroom/internal/agentinstructions"
	"lcroom/internal/browserctl"
	"lcroom/internal/claudeapproval"
	"lcroom/internal/claudeartifact"
	"lcroom/internal/claudecli"
	"lcroom/internal/claudestyle"
	"lcroom/internal/codexcli"
	"lcroom/internal/linescan"
)

const (
	claudeThinkingStatus                  = "Claude Code is thinking..."
	claudeFinishingStatus                 = "Claude Code is finalizing the current turn..."
	claudeBackgroundTaskUnresolved        = "Claude Code exited before its background work reported completion"
	claudeReadyStatus                     = "Claude Code session ready"
	claudeOpenElsewhereStatus             = "Claude Code session open in another terminal"
	claudeFreshReadyStatus                = "Fresh embedded Claude Code session ready. Send a prompt to start it."
	claudeSupportStatus                   = "Embedded Claude Code session ready"
	claudeInterruptNotice                 = "Interrupted embedded Claude Code turn at your request; canceled tool calls were not individually denied."
	claudeInterruptedCommandResult        = "[interrupted by the explicit Little Control Room stop; this command was not individually denied]"
	claudeCompactingStatus                = "Claude Code is compacting conversation history..."
	claudeRequestWithdrawnNotice          = "Claude Code stopped waiting for its pending question or approval (it timed out or its helper exited), so Little Control Room withdrew it."
	claudeElicitationUnsupported          = "Embedded Claude Code elicitation responses are not supported yet"
	claudeAutoModeNotice                  = "Embedded Claude Code is using Auto mode: Claude's classifier reviews risky actions in the background, while explicit permission prompts route to Little Control Room."
	claudeAutoApprovalUnavailableNotice   = "Embedded Claude Code is using Auto mode, but Little Control Room approval routing is unavailable; classifier-denied and explicitly gated actions cannot be approved interactively."
	claudeBypassPermissionsNotice         = "Embedded Claude Code is using bypassPermissions mode. Claude's permission checks are disabled; Little Control Room's destructive-command hook remains active."
	claudeAcceptEditsModeNotice           = "Embedded Claude Code accepts file edits and routes remaining unmatched tool requests to Little Control Room for approval."
	claudeAcceptEditsUnavailableNotice    = "Embedded Claude Code accepts file edits, but Little Control Room approval routing is unavailable; remaining unmatched tool requests will be denied."
	claudeManualModeNotice                = "Embedded Claude Code is using Manual mode and routes unmatched tool requests to Little Control Room for approval."
	claudeManualApprovalUnavailableNotice = "Embedded Claude Code requested Manual mode, but approval routing is unavailable; Little Control Room is using Don't Ask mode so unmatched tool requests are denied."
	claudeDontAskModeNotice               = "Embedded Claude Code is using Don't Ask mode: pre-approved actions may run and remaining permission requests are denied."
	claudePlanModeNotice                  = "Embedded Claude Code is using Plan mode; permission prompts needed to advance the plan route to Little Control Room."
	claudePlanApprovalUnavailableNotice   = "Embedded Claude Code is using Plan mode, but Little Control Room approval routing is unavailable; gated actions cannot be approved interactively."
	claudeDefaultModelAlias               = "sonnet"
	claudeFableModelAlias                 = "fable"
	claudeOpusModelAlias                  = "opus"
	claudeHaikuModelAlias                 = "haiku"
	claudeDefaultReasoningEffort          = "medium"
	claudeSyntheticModelPlaceholder       = "<synthetic>"
	claudeRuntimeMCPListControlsTool      = "mcp__lcr_runtime__list_control_capabilities"
	claudeRuntimeMCPDescribeControlTool   = "mcp__lcr_runtime__describe_control_capability"
	claudeRuntimeMCPProposeControlTool    = "mcp__lcr_runtime__propose_control_operation"
	claudeRuntimeMCPGetControlTool        = "mcp__lcr_runtime__get_control_operation"
	claudeRuntimeMCPListQueriesTool       = "mcp__lcr_runtime__list_lcr_queries"
	claudeRuntimeMCPDescribeQueryTool     = "mcp__lcr_runtime__describe_lcr_query"
	claudeRuntimeMCPRunQueryTool          = "mcp__lcr_runtime__run_lcr_query"
	claudeRuntimeMCPListTODOsTool         = "mcp__lcr_runtime__list_project_todos"
	claudeRuntimeMCPAddTODOTool           = "mcp__lcr_runtime__add_project_todo"
	claudeRuntimeMCPBrowserAttentionTool  = "mcp__lcr_runtime__request_browser_attention"
	claudeRuntimeMCPRestartBrowserTool    = "mcp__lcr_runtime__restart_browser"
	claudeRuntimeMCPListProcessesTool     = "mcp__lcr_runtime__list_processes"
	claudeRuntimeMCPReadProcessOutputTool = "mcp__lcr_runtime__read_process_output"
	claudePlaywrightMCPAllowedTools       = "mcp__playwright__*"
	claudeRestartCompletedNotice          = "The captured Claude Code turn completed before restart recovery; no continuation prompt was sent."
	claudePIDStatusBusy                   = "busy"
	claudePIDStatusIdle                   = "idle"
	claudePIDStatusShell                  = "shell"
	claudeDisableBackgroundTasksEnv       = "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS"
)

type claudeCodeSession struct {
	*sessionModelBinding
	controlInput             ControlInputState
	engineerCompletion       claudeEngineerCompletion
	turnAdmission            func() (func(), error)
	projectPath              string
	preset                   codexcli.Preset
	requestedPermissionMode  claudecli.PermissionMode
	notify                   func()
	checkAuthentication      func(context.Context) error
	playwrightPolicy         browserctl.Policy
	controlSessionKey        string
	managedBrowserSessionKey string
	dataDir                  string
	browserActivity          browserctl.SessionActivity
	managedBrowserOpen       bool // The stdio MCP browser shares the Claude process lifetime.
	browserHandoffPending    bool
	browserHandoffAt         time.Time
	browserAttentionMessage  string
	currentBrowserPageURL    string
	mcpOptions               claudeMCPOptions
	safetySettings           string
	approvalServer           *claudeapproval.Server

	mu                   sync.Mutex
	submitMu             sync.Mutex // Serialize submissions and initialization, without blocking snapshots.
	managedStream        bool
	checkpointPending    bool
	streamState          string
	streamInitResult     chan error
	permissionModeChange *claudePermissionModeChange
	legacyTurnSettled    bool // A terminal assistant/transcript may precede its result envelope.
	messageDeliveries    []MessageDeliverySnapshot
	savedInputs          []claudeSavedInput
	lastParentActivityAt time.Time
	claudeHome           string
	sessionFile          string
	sessionID            string
	readOnlySubagent     bool
	started              bool
	closed               bool
	busy                 bool
	busyExternal         bool
	externalTurnActive   bool
	compacting           bool
	compactCommand       *claudeCompactCommand
	busySince            time.Time
	latestSubmittedAt    time.Time
	latestTurnStartedAt  time.Time
	latestTurnStateAt    time.Time
	latestTurnStateKnown bool
	latestTurnCompleted  bool
	latestTurnVerified   bool
	pendingSubmissions   int
	interruptPending     bool
	pendingApproval      *ApprovalRequest
	pendingToolInput     *ToolInputRequest
	pendingClaudeInput   *claudeapproval.Request
	pendingClaudeQueue   []claudePendingInteraction
	interruptedTools     map[string]struct{}
	lastActivityAt       time.Time
	model                string
	reasoningEffort      string
	permissionMode       claudecli.PermissionMode
	tokenUsage           *TokenUsageSnapshot
	tokenUsageTracker    claudeTokenUsageTracker
	modelContextWindow   int64
	planUsageReader      claudePlanUsageReader
	usageWindows         []UsageWindowSnapshot
	streamUsageWindows   []UsageWindowSnapshot
	usageRefreshAt       time.Time
	usageRefreshActive   bool
	usageRefreshQueued   bool
	pendingModel         string
	pendingReasoning     string
	modelControl         *claudeModelControl
	modelCatalog         func(context.Context, string) ([]ModelOption, error) // nil keeps the curated aliases
	outputStyle          string
	pendingOutputStyle   string
	availableStyles      []claudestyle.Option
	safetyExecutable     string
	status               string
	lastError            string
	lastSystemNotice     string
	entries              []TranscriptEntry
	lastFileSize         int64
	lastFileModTime      time.Time
	runningPID           int
	cmd                  *exec.Cmd
	stdin                io.WriteCloser
	cancel               context.CancelFunc
	closedCh             chan struct{}
	closedOnce           sync.Once
	modeNoticeShown      bool
	modeFallbackShown    bool

	// modelChoice is the --model value turns launch with ("" is Claude Code's
	// default). model is only what Claude reports: it omits aliases and [1m].
	modelChoice    string
	modelChoiceSet bool

	assistantBlocks     map[string]map[string]struct{}
	toolCalls           map[string]claudeToolCall
	toolResults         map[string]struct{}
	mcpUsage            map[string]*mcpUsageStats
	mcpUsageItemIDs     map[string]struct{}
	backgroundTasks     map[string]BackgroundTaskSnapshot
	backgroundTaskOrder []string
	finishedTaskIDs     map[string]time.Time
	transcriptRevision  uint64
	transcriptCache     transcriptExportCache

	subagentProgress             []claudeartifact.SubagentProgress
	subagentProgressError        string
	subagentProgressReader       claudeSubagentProgressReader
	subagentProgressRefreshAt    time.Time
	subagentProgressSince        time.Time
	subagentProgressRefreshing   bool
	subagentProgressPollInterval time.Duration // Zero uses claudeSubagentProgressPollInterval.
}

type claudePendingInteraction struct {
	request   claudeapproval.Request
	approval  *ApprovalRequest
	toolInput *ToolInputRequest
}

type claudeToolCall struct {
	Name    string
	Summary string
	Command string
	Input   json.RawMessage

	Description string
}

type claudeSubmissionMode int

const (
	claudeSubmissionNormal claudeSubmissionMode = iota
	claudeSubmissionCompact
	claudeSubmissionCheckpoint
)

type claudeTokenUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
}

type claudeModelUsage struct {
	InputTokens              int64 `json:"inputTokens"`
	CacheCreationInputTokens int64 `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int64 `json:"cacheReadInputTokens"`
	OutputTokens             int64 `json:"outputTokens"`
	ContextWindow            int64 `json:"contextWindow"`
}

type claudeCompactMetadata struct {
	PreTokens int64  `json:"pre_tokens"`
	Trigger   string `json:"trigger"`
}

func (m *claudeCompactMetadata) UnmarshalJSON(data []byte) error {
	var raw struct {
		PreTokens      int64  `json:"pre_tokens"`
		PreTokensCamel int64  `json:"preTokens"`
		Trigger        string `json:"trigger"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	m.PreTokens = raw.PreTokens
	if m.PreTokens == 0 {
		m.PreTokens = raw.PreTokensCamel
	}
	m.Trigger = raw.Trigger
	return nil
}

type claudeCompactCommand struct {
	done         chan claudeCompactCompletion
	boundarySeen bool
	metadata     claudeCompactMetadata
	resultText   string
	resultError  bool
}

type claudeCompactCompletion struct {
	result CompactionResult
	err    error
}

type claudeStreamEnvelope struct {
	Type              string                      `json:"type"`
	Subtype           string                      `json:"subtype"`
	SessionID         string                      `json:"session_id"`
	UUID              string                      `json:"uuid"`
	CommandUUID       string                      `json:"command_uuid"`
	State             string                      `json:"state"`
	ParentToolUseID   string                      `json:"parent_tool_use_id"`
	IsReplay          bool                        `json:"isReplay"`
	Response          json.RawMessage             `json:"response"`
	Model             string                      `json:"model"`
	PermissionMode    string                      `json:"permissionMode"`
	Effort            string                      `json:"effort"`
	OutputStyle       string                      `json:"output_style"`
	Message           json.RawMessage             `json:"message"`
	Result            string                      `json:"result"`
	IsError           bool                        `json:"is_error"`
	IsAPIErrorMessage bool                        `json:"isApiErrorMessage"`
	APIError          json.RawMessage             `json:"error"`
	Errors            []string                    `json:"errors"`
	StopReason        string                      `json:"stop_reason"`
	LastMessage       string                      `json:"last_message"`
	ModelUsage        map[string]claudeModelUsage `json:"modelUsage"`
	RateLimitInfo     claudeRateLimitInfo         `json:"rate_limit_info"`
	CompactMetadata   claudeCompactMetadata       `json:"compact_metadata"`
	CompactMetadataV2 claudeCompactMetadata       `json:"compactMetadata"`
}

type claudeStreamMessage struct {
	ID         string `json:"id"`
	Model      string `json:"model"`
	Role       string `json:"role"`
	StopReason string `json:"stop_reason"`
	Content    []struct {
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		Thinking  string          `json:"thinking"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Input     json.RawMessage `json:"input"`
		ToolUseID string          `json:"tool_use_id"`
		Content   any             `json:"content"`
		IsError   bool            `json:"is_error"`
	} `json:"content"`
	Usage claudeTokenUsage `json:"usage"`
}

type claudeActivePIDSession struct {
	PID             int    `json:"pid"`
	SessionID       string `json:"sessionId"`
	StartedAt       int64  `json:"startedAt"`
	Status          string `json:"status"`
	StatusUpdatedAt int64  `json:"statusUpdatedAt"`
}

func newClaudeCodeSession(req LaunchRequest, notify func()) (Session, error) {
	if _, _, ok := claudeartifact.ParseSubagentSessionID(req.ResumeID); ok && !req.ForceNew {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("resolve home directory: %w", err)
		}
		return newClaudeSubagentSession(req, filepath.Join(home, ".claude"), notify)
	}
	if _, err := exec.LookPath("claude"); err != nil {
		return nil, fmt.Errorf("claude executable not found: %w", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve home directory: %w", err)
	}
	claudeHome := filepath.Join(home, ".claude")
	preset := req.Preset
	if preset == "" {
		preset = codexcli.DefaultPreset()
	}
	requestedPermissionMode, err := claudecli.ParsePermissionMode(string(req.ClaudePermissionMode))
	if err != nil {
		return nil, fmt.Errorf("Claude Code permission mode: %w", err)
	}
	ensureManagedPlaywrightSessionKey(&req)
	ensureTodoCaptureSessionKey(&req)
	policy := req.PlaywrightPolicy.Normalize()
	// Keep the callback available when a session switches out of a
	// non-interactive permission mode later.
	approvalServer, err := claudeapproval.NewServer()
	if err != nil {
		return nil, err
	}
	req.ClaudeApprovalSocket = approvalServer.SocketPath()
	mcpOptions, err := buildClaudeMCPOptions(req)
	if err != nil {
		_ = approvalServer.Close()
		return nil, fmt.Errorf("configure Claude Code MCP servers: %w", err)
	}
	if strings.TrimSpace(mcpOptions.PermissionPromptTool) == "" {
		_ = approvalServer.Close()
		approvalServer = nil
	}
	permissionMode, _ := claudePermissionMode(requestedPermissionMode, strings.TrimSpace(mcpOptions.PermissionPromptTool) != "")
	safetyExecutable, err := claudeSafetyHookExecutable(req)
	if err != nil {
		_ = approvalServer.Close()
		return nil, fmt.Errorf("configure Claude Code destructive-command guard: %w", err)
	}
	availableStyles := claudestyle.Discover(claudeHome, req.ProjectPath)
	outputStyle := ""
	if requested := strings.TrimSpace(req.ClaudeOutputStyle); requested != "" {
		if option, ok := claudestyle.Find(availableStyles, requested); ok {
			outputStyle = option.Name
		}
	}
	safetySettings, err := claudeSafetyHookSettings(safetyExecutable, outputStyle)
	if err != nil {
		_ = approvalServer.Close()
		return nil, fmt.Errorf("configure Claude Code destructive-command guard: %w", err)
	}

	s := &claudeCodeSession{
		sessionModelBinding:      req.binding,
		managedStream:            claudecli.SupportsManagedStream(context.Background()),
		turnAdmission:            turnAdmissionForLaunch(req),
		projectPath:              req.ProjectPath,
		preset:                   preset,
		requestedPermissionMode:  requestedPermissionMode,
		notify:                   notify,
		checkAuthentication:      CheckClaudeCodeAuthentication,
		playwrightPolicy:         policy,
		controlSessionKey:        strings.TrimSpace(req.TodoCaptureSessionKey),
		managedBrowserSessionKey: strings.TrimSpace(req.ManagedBrowserSessionKey),
		dataDir:                  browserctl.EffectiveDataDir(req.AppDataDir),
		browserActivity:          browserctl.DefaultSessionActivity(policy),
		mcpOptions:               mcpOptions,
		safetySettings:           safetySettings,
		safetyExecutable:         safetyExecutable,
		availableStyles:          availableStyles,
		outputStyle:              outputStyle,
		approvalServer:           approvalServer,
		claudeHome:               claudeHome,
		planUsageReader:          sharedClaudePlanUsageReader,
		modelChoice:              concreteClaudeModel(req.PendingModel),
		modelChoiceSet:           concreteClaudeModel(req.PendingModel) != "",
		modelCatalog:             loadClaudeModelCatalog,
		pendingReasoning:         strings.TrimSpace(req.PendingReasoning),
		permissionMode:           permissionMode,
		status:                   claudeSupportStatus,
		closedCh:                 make(chan struct{}),
		assistantBlocks:          make(map[string]map[string]struct{}),
		toolCalls:                make(map[string]claudeToolCall),
		toolResults:              make(map[string]struct{}),
		interruptedTools:         make(map[string]struct{}),
		mcpUsageItemIDs:          make(map[string]struct{}),
		backgroundTasks:          make(map[string]BackgroundTaskSnapshot),
	}

	if !req.ForceNew {
		switch resumeID := strings.TrimSpace(req.ResumeID); {
		case resumeID != "":
			s.sessionID = resumeID
			s.sessionFile = claudeSessionFilePath(s.claudeHome, s.projectPath, resumeID)
			s.started = true
		default:
			sessionFile, sessionID, ok := s.findLatestSession()
			if ok {
				s.sessionFile = sessionFile
				s.sessionID = sessionID
				s.started = true
			}
		}
	}

	if s.started && req.useSavedEffort() {
		s.pendingReasoning = ""
		s.modelChoice, s.modelChoiceSet = "", false
	}
	s.savedInputs, err = loadClaudeSavedInputs(s.dataDir, s.projectPath, s.sessionID)
	if err != nil {
		_ = approvalServer.Close()
		return nil, fmt.Errorf("load saved Claude Code follow-ups: %w", err)
	}

	s.mu.Lock()
	if err := s.loadTranscriptLocked(); err != nil {
		s.mu.Unlock()
		_ = approvalServer.Close()
		if req.RequireResumeID {
			return nil, fmt.Errorf("%w: Claude Code session %s is no longer available: %v", ErrSessionChanged, strings.TrimSpace(req.ResumeID), err)
		}
		return nil, fmt.Errorf("load Claude Code session transcript: %w", err)
	}
	if req.RequireResumeID && strings.TrimSpace(s.sessionID) != strings.TrimSpace(req.ResumeID) {
		s.mu.Unlock()
		_ = approvalServer.Close()
		return nil, fmt.Errorf("%w: expected resumed Claude Code session %s, got %s", ErrSessionChanged, strings.TrimSpace(req.ResumeID), strings.TrimSpace(s.sessionID))
	}
	s.refreshActiveLocked()
	if !s.busy && !s.externalTurnActive {
		s.markBackgroundTasksUnresolvedLocked()
	}
	s.updateStatusLocked()
	s.mu.Unlock()
	if err := s.sessionModelBinding.restore(s.sessionID); err != nil {
		_ = approvalServer.Close()
		return nil, err
	}
	if !s.started && s.sessionID == "" {
		if err := s.mcpOptions.stageGuidance(req.InstructionsConfigPath); err != nil {
			_ = approvalServer.Close()
			return nil, err
		}
	}
	s.scheduleClaudePlanUsageRefresh(true)
	if approvalServer != nil {
		go s.consumeClaudeApprovalRequests()
	}

	if initialInput := launchRequestInitialInput(req); !initialInput.Empty() {
		if err := submitLaunchRequestInput(s, req, initialInput); err != nil {
			agentinstructions.Remove(s.mcpOptions.AppendFile)
			_ = approvalServer.Close()
			return nil, err
		}
	}

	return s, nil
}

func (s *claudeCodeSession) ProjectPath() string {
	return s.projectPath
}

func (s *claudeCodeSession) Snapshot() Snapshot {
	s.mu.Lock()
	entries, transcript := s.exportedTranscriptLocked()
	snapshot := s.stateSnapshotLocked()
	snapshot.Entries = entries
	snapshot.Transcript = transcript
	s.mu.Unlock()
	s.scheduleClaudePlanUsageRefresh(false)
	return snapshot
}

func (s *claudeCodeSession) TrySnapshot() (Snapshot, bool) {
	if !s.mu.TryLock() {
		return Snapshot{}, false
	}
	entries, transcript := s.exportedTranscriptLocked()
	snapshot := s.stateSnapshotLocked()
	snapshot.Entries = entries
	snapshot.Transcript = transcript
	s.mu.Unlock()
	s.scheduleClaudePlanUsageRefresh(false)
	return snapshot, true
}

func (s *claudeCodeSession) StateSnapshot() Snapshot {
	s.mu.Lock()
	snapshot := s.stateSnapshotLocked()
	s.mu.Unlock()
	s.scheduleClaudePlanUsageRefresh(false)
	return snapshot
}

func (s *claudeCodeSession) TryStateSnapshot() (Snapshot, bool) {
	if !s.mu.TryLock() {
		return Snapshot{}, false
	}
	snapshot := s.stateSnapshotLocked()
	s.mu.Unlock()
	s.scheduleClaudePlanUsageRefresh(false)
	return snapshot, true
}

func (s *claudeCodeSession) stateSnapshotLocked() Snapshot {
	s.scheduleSubagentProgressRefreshLocked(time.Now())
	permissionLevel := string(s.effectivePermissionModeLocked())
	if s.readOnlySubagent {
		permissionLevel = ""
	}
	return Snapshot{
		Provider:                 ProviderClaudeCode,
		ProjectPath:              s.projectPath,
		ThreadID:                 s.sessionID,
		Preset:                   s.preset,
		PermissionLevel:          permissionLevel,
		BrowserActivity:          s.browserActivity.Normalize(),
		ControlInput:             s.controlInput,
		ControlSessionKey:        strings.TrimSpace(s.controlSessionKey),
		ManagedBrowserSessionKey: strings.TrimSpace(s.managedBrowserSessionKey),
		CurrentBrowserPageURL:    strings.TrimSpace(s.currentBrowserPageURL),
		TranscriptRevision:       s.transcriptRevision,
		EmptyConversation:        len(s.entries) == 0 && !s.latestTurnStateKnown,
		Phase:                    s.phaseLocked(),
		Started:                  s.started,
		Busy:                     s.busy || s.externalTurnActive || s.compacting || s.checkpointPending,
		BusyExternal:             s.busyExternal,
		CheckpointPending:        s.checkpointPending,
		Compacting:               s.compacting,
		BusySince:                s.busySince,
		LatestTurnStartedAt:      s.latestTurnStartedAt,
		LatestTurnStateKnown:     s.latestTurnStateKnown,
		LatestTurnCompleted:      s.latestTurnCompleted,
		Closed:                   s.closed,
		PendingApproval:          cloneApprovalRequest(s.pendingApproval),
		PendingToolInput:         cloneToolInputRequest(s.pendingToolInput),
		ActivityPreview:          activityPreviewFromEntries(s.entries),
		Status:                   s.status,
		LastError:                s.lastError,
		LastSystemNotice:         s.lastSystemNotice,
		LastActivityAt:           s.lastActivityAt,
		Model:                    s.modelChoiceLabelLocked(),
		ReportedModel:            concreteClaudeModel(s.model),
		ReasoningEffort:          s.reasoningEffort,
		OutputStyle:              s.outputStyle,
		PendingOutputStyle:       s.pendingOutputStyle,
		AvailableOutputStyles:    append([]claudestyle.Option(nil), s.availableStyles...),
		PinnedModel:              s.sessionModelBinding.pinnedModel(),
		PendingModel:             concreteClaudeModel(s.pendingModel),
		PendingReasoning:         s.pendingReasoning,
		MCPUsage:                 exportedMCPUsageSnapshot(s.mcpUsage),
		TokenUsage:               cloneTokenUsageSnapshot(s.tokenUsage),
		UsageWindows:             cloneUsageWindowSnapshots(s.usageWindows),
		BackgroundTasks:          s.backgroundTaskSnapshotsLocked(),
		Subagents:                append([]claudeartifact.SubagentProgress(nil), s.subagentProgress...),
		SubagentProgressError:    s.subagentProgressError,
		BackgroundInputSupported: s.managedStream && s.stdin != nil && !s.interruptPending && !s.checkpointPending,
		ParentStatus:             s.claudeParentStatusLocked(),
		ParentTurnActive:         s.cmd != nil && s.managedStream && s.streamState == "running",
		ParentActivityAt:         s.lastParentActivityAt,
		MessageDeliveries:        append([]MessageDeliverySnapshot(nil), s.messageDeliveries...),

		ParentAwaitingBackgroundTasks: s.parentAwaitingBackgroundTasksLocked(),
	}
}

func cloneTokenUsageSnapshot(usage *TokenUsageSnapshot) *TokenUsageSnapshot {
	if usage == nil {
		return nil
	}
	cloned := *usage
	return &cloned
}

func (s *claudeCodeSession) phaseLocked() SessionPhase {
	phase := SessionPhaseIdle
	switch {
	case s.closed:
		phase = SessionPhaseClosed
	case s.readOnlySubagent && s.latestTurnStateKnown && !s.latestTurnCompleted && !s.externalTurnActive:
		phase = SessionPhaseStalled
	case s.externalTurnActive:
		phase = SessionPhaseExternal
	case s.compacting:
		phase = SessionPhaseReconciling
	case s.checkpointPending:
		// Retain task ownership across the interrupted process's exit until
		// its checkpoint report is submitted or explicitly canceled.
		phase = SessionPhaseRunning
	case s.busy:
		if s.pendingSubmissions > 0 || s.runningBackgroundTaskCountLocked() > 0 || (s.managedStream && s.streamState != "idle") {
			phase = SessionPhaseRunning
		} else {
			phase = SessionPhaseFinishing
		}
	}
	return phase
}

func (s *claudeCodeSession) invalidateTranscriptCacheLocked() {
	s.transcriptCache.invalidate(&s.transcriptRevision)
}

func (s *claudeCodeSession) exportedTranscriptLocked() ([]TranscriptEntry, string) {
	if !s.transcriptCache.ready || s.transcriptCache.revision != s.transcriptRevision {
		entries := cloneTranscriptEntries(s.entries)
		s.transcriptCache.entries = entries
		s.transcriptCache.transcript = buildTranscriptText(ProviderClaudeCode, entries, "\n", true)
		s.transcriptCache.revision = s.transcriptRevision
		s.transcriptCache.ready = true
	}
	return cloneTranscriptEntries(s.transcriptCache.entries), s.transcriptCache.transcript
}

func (s *claudeCodeSession) Submit(prompt string) error {
	return s.SubmitInput(Submission{Text: prompt})
}

func (s *claudeCodeSession) SubmitInput(input Submission) error {
	return s.submitInput(input, claudeSubmissionNormal, nil)
}

func (s *claudeCodeSession) continueSavedInterruptedTurn(req LaunchRequest, input Submission) error {
	return s.continueInterruptedTurn(req.InterruptedTurnStartedAt, input)
}

func (s *claudeCodeSession) continueInterruptedTurn(capturedStartedAt time.Time, input Submission) error {
	s.mu.Lock()
	known := s.latestTurnStateKnown
	completed := s.latestTurnCompleted
	verified := s.latestTurnVerified
	stateAt := s.latestTurnStateAt
	sessionID := strings.TrimSpace(s.sessionID)
	if known && completed && verified {
		if !capturedStartedAt.IsZero() && (stateAt.IsZero() || stateAt.Before(capturedStartedAt)) {
			s.mu.Unlock()
			return fmt.Errorf("cannot verify interrupted Claude Code turn in session %s: the latest terminal transcript record predates the captured turn", shortID(sessionID))
		}
		s.appendSystemNoticeLocked(claudeRestartCompletedNotice)
		s.touchLocked()
		s.mu.Unlock()
		s.notifyAsync()
		return nil
	}
	if !known {
		s.mu.Unlock()
		return fmt.Errorf("cannot verify interrupted Claude Code turn in session %s: structured turn state is unavailable", shortID(sessionID))
	}
	if !verified {
		s.mu.Unlock()
		return fmt.Errorf("cannot verify interrupted Claude Code turn in session %s: the latest transcript record has no explicit lifecycle status", shortID(sessionID))
	}
	s.mu.Unlock()
	return s.SubmitInput(input)
}

func (s *claudeCodeSession) acceptsBackgroundOwnerAnswerLocked(input Submission) bool {
	if input.BeforeStart == nil || !input.RequireIdle || s.cmd == nil || s.stdin == nil ||
		!s.managedStream || s.interruptPending || s.checkpointPending || s.busyExternal ||
		s.closed || s.sessionID != input.backgroundOwnerThread || !s.parentAwaitingBackgroundTasksLocked() ||
		s.phaseLocked() != SessionPhaseRunning || s.pendingModel != "" || s.pendingReasoning != "" {
		return false
	}
	model, _, effort := s.sessionModelBinding.selection()
	return (model == "" || model == s.modelChoice) && (effort == "" || effort == s.reasoningEffort)
}

func (s *claudeCodeSession) acceptsWorkerUpdateLocked(input Submission) bool {
	return input.BeforeStart != nil && input.ActiveWorkerKey == s.controlSessionKey &&
		s.busy && !s.busyExternal && !s.closed && !s.interruptPending && !s.compacting &&
		s.managedStream && s.cmd != nil && s.stdin != nil && s.pendingApproval == nil &&
		s.pendingToolInput == nil && s.pendingModel == "" && s.pendingReasoning == ""
}

func (s *claudeCodeSession) submitInput(input Submission, mode claudeSubmissionMode, compactCommand *claudeCompactCommand) error {
	s.submitMu.Lock()
	defer s.submitMu.Unlock()

	input = normalizeSubmission(input)
	if input.Empty() {
		return nil
	}
	unlockAdmission, admissionErr := beginManagedSubmission(s.turnAdmission, input)
	if admissionErr != nil {
		return admissionErr
	}
	defer unlockAdmission()

	displayText := strings.TrimSpace(input.TranscriptDisplayText())
	if displayText == "" {
		return fmt.Errorf("Claude Code prompt required")
	}

	messageID := newClaudeMessageID()
	payload, err := buildClaudeStreamInputWithID(input, messageID)
	if err != nil {
		return fmt.Errorf("prepare Claude Code prompt: %w", err)
	}

	s.mu.Lock()
	if input.ActiveWorkerKey != "" && !s.acceptsWorkerUpdateLocked(input) {
		s.mu.Unlock()
		return ErrCurrentSessionUnavailable
	}
	if s.checkpointPending && mode != claudeSubmissionCheckpoint {
		s.mu.Unlock()
		return fmt.Errorf("Claude Code checkpoint is in progress; ctrl+c cancels it")
	}
	var inputErr error
	if mode == claudeSubmissionCheckpoint {
		inputErr = s.controlInput.acceptCheckpoint(input)
	} else {
		inputErr = s.controlInput.accept(input)
	}
	if inputErr != nil {
		s.mu.Unlock()
		return inputErr
	}
	if input.backgroundOwnerThread != "" {
		if mode != claudeSubmissionNormal || !s.acceptsBackgroundOwnerAnswerLocked(input) {
			s.mu.Unlock()
			return ErrCurrentSessionUnavailable
		}
	} else if input.RequireIdle && (s.busy || s.closed || s.pendingApproval != nil || s.pendingToolInput != nil || s.busyExternal) {
		s.mu.Unlock()
		return fmt.Errorf("caller is not idle; review delivery cannot steer it")
	}
	if err := s.submissionStateErrorLocked(mode, compactCommand); err != nil {
		s.mu.Unlock()
		return err
	}
	if s.cmd == nil {
		s.mu.Unlock()
		if err := s.authenticationError(context.Background()); err != nil {
			s.mu.Lock()
			if s.closed {
				s.mu.Unlock()
				return fmt.Errorf("Claude Code session is closed")
			}
			s.appendSystemErrorLocked(err.Error())
			s.touchLocked()
			s.mu.Unlock()
			s.notifyAsync()
			return err
		}
		s.mu.Lock()
		if err := s.submissionStateErrorLocked(mode, compactCommand); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	if mode == claudeSubmissionNormal && !s.busy {
		s.applyFollowModelLocked()
		if name, _, _ := s.sessionModelBinding.selection(); name != "" && name != s.modelChoice && s.cmd != nil && !s.canApplyClaudeModelToRetainedStreamLocked() {
			s.mu.Unlock()
			return fmt.Errorf("Claude Code cannot switch models until the current stream settles")
		}
	}
	if mode == claudeSubmissionNormal && s.canApplyClaudeModelToRetainedStreamLocked() {
		cmd := s.cmd
		model, effort := s.pendingModel, s.pendingReasoning
		s.mu.Unlock()
		err := s.applyClaudeModelToRetainedStream(cmd, model, effort)
		s.mu.Lock()
		if err == nil {
			err = s.submissionStateErrorLocked(mode, compactCommand)
		}
		if err == nil && (s.cmd != cmd || s.stdin == nil || s.pendingModel != "" || s.pendingReasoning != "") {
			err = fmt.Errorf("%w: Claude Code stream or model selection changed while applying the selection", ErrSessionChanged)
		}
		if err != nil {
			s.mu.Unlock()
			return err
		}
	}
	if input.backgroundOwnerThread != "" {
		// The host mailbox already persists this card pointer. Never turn
		// a declined or uncertain wake into a manually resendable draft.
		cmd, revision := s.cmd, s.controlInput.Revision
		s.mu.Unlock()
		err := input.BeforeStart()
		s.mu.Lock()
		if err != nil {
			s.mu.Unlock()
			return err
		}
		if s.cmd != cmd || s.controlInput.Revision != revision || !s.acceptsBackgroundOwnerAnswerLocked(input) {
			s.mu.Unlock()
			return ErrCurrentSessionUnavailable
		}
		if err := s.submissionStateErrorLocked(mode, compactCommand); err != nil {
			s.mu.Unlock()
			return err
		}
	} else if mode == claudeSubmissionNormal && s.busy && s.cmd != nil {
		if s.sessionID == "" && s.dataDir != "" {
			s.mu.Unlock()
			return fmt.Errorf("Claude Code is still starting; wait for its session identity before queueing a follow-up")
		}
		record := claudeSavedInput{
			ID: messageID, ProjectPath: s.projectPath, SessionID: s.sessionID,
			SubmittedAt: time.Now(),
			Input: Submission{
				Text: input.Text, DisplayText: input.DisplayText,
				Attachments: append([]Attachment(nil), input.Attachments...),
			},
		}
		expectedCommand, expectedRevision := s.cmd, s.controlInput.Revision
		dataDir := s.dataDir
		// Persist before writing to Claude, without holding the snapshot lock.
		s.mu.Unlock()
		saveErr := saveClaudeInput(dataDir, record)
		if saveErr == nil && input.ActiveWorkerKey != "" {
			saveErr = input.BeforeStart()
		}
		s.mu.Lock()
		if saveErr != nil {
			s.mu.Unlock()
			return fmt.Errorf("save Claude Code follow-up before queueing: %w", saveErr)
		}
		s.savedInputs = append(s.savedInputs, record)
		if s.cmd != expectedCommand || s.controlInput.Revision != expectedRevision || s.closed || s.interruptPending ||
			input.ActiveWorkerKey != "" && !s.acceptsWorkerUpdateLocked(input) {
			s.appendEntryLocked(TranscriptEntry{ItemID: record.ID, Kind: TranscriptUser, Text: displayText})
			s.appendSystemNoticeLocked("Follow-up saved but not sent because the Claude Code turn changed while saving it. Copy the message above to resend it.")
			s.touchLocked()
			s.mu.Unlock()
			s.notifyAsync()
			return fmt.Errorf("%w: Claude Code turn changed while saving the follow-up; it was not sent", ErrSessionChanged)
		}
		if err := s.submissionStateErrorLocked(mode, compactCommand); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	s.clearUnresolvedBackgroundTasksLocked()
	previousLatestSubmittedAt := s.latestSubmittedAt

	var (
		ctx         context.Context
		cancel      context.CancelFunc
		cmd         *exec.Cmd
		stdin       io.WriteCloser
		stdout      io.ReadCloser
		stderr      io.ReadCloser
		startStream bool
	)
	if s.cmd == nil {
		model := firstNonEmptyTrimmed(concreteClaudeModel(s.pendingModel), s.modelChoice)
		reasoning := firstNonEmptyTrimmed(strings.TrimSpace(s.pendingReasoning), strings.TrimSpace(s.reasoningEffort))
		sessionID := strings.TrimSpace(s.sessionID)
		permissionMode, modeNotice := claudePermissionMode(s.requestedPermissionMode, strings.TrimSpace(s.mcpOptions.PermissionPromptTool) != "")
		s.permissionMode = permissionMode

		ctx, cancel = context.WithCancel(context.Background())
		var err error
		s.applyPendingOutputStyleLocked()
		cmd, stdin, stdout, stderr, err = startClaudeTurnWithMCP(ctx, s.projectPath, sessionID, model, reasoning, string(permissionMode), s.playwrightPolicy, s.mcpOptions, s.safetySettings, s.managedStream)
		if err != nil {
			cancel()
			s.mu.Unlock()
			return err
		}

		s.cmd = cmd
		s.stdin = stdin
		s.cancel = cancel
		s.runningPID = cmd.Process.Pid
		s.streamState = "starting"
		if s.managedStream {
			s.streamInitResult = make(chan error, 1)
		}
		// Launching consumes staged choices; anything staged from now on
		// waits for the next turn.
		s.modelChoice, s.modelChoiceSet, s.pendingModel = model, true, ""
		if reasoning != "" {
			s.reasoningEffort = reasoning
		}
		s.pendingReasoning = ""
		s.started = s.started || sessionID != ""
		s.lastSystemNotice = ""
		if modeNotice != "" && !s.modeNoticeShown {
			s.appendSystemNoticeLocked(modeNotice)
			s.modeNoticeShown = true
			if !s.managedStream {
				s.appendSystemNoticeLocked("Foreground delegation: upgrade Claude Code to " + claudecli.ManagedStreamMinimumVersion + " or later and reopen this session to keep the parent responsive while workers run.")
			}
		}
		startStream = true
	} else {
		if mode == claudeSubmissionCompact {
			s.mu.Unlock()
			return fmt.Errorf("Claude Code cannot compact while a turn is active")
		}
		stdin = s.stdin
		if stdin == nil {
			s.mu.Unlock()
			return fmt.Errorf("Claude Code is finishing the current turn")
		}
	}

	submittedAt := time.Now()
	// Only a dispatch prompt that opens an idle turn can be confirmed routine.
	s.engineerCompletion = claudeEngineerCompletion{}
	if mode == claudeSubmissionNormal && !s.busy && !s.externalTurnActive {
		s.engineerCompletion.messageID = strings.TrimSpace(input.EngineerDispatchMessageID)
	}
	if s.busySince.IsZero() {
		s.busySince = submittedAt
	}
	s.busy = true
	s.busyExternal = false
	s.pendingSubmissions++
	s.addClaudeDeliveryLocked(messageID, displayText, submittedAt)
	if mode == claudeSubmissionCompact {
		s.status = claudeCompactingStatus
	} else {
		s.status = claudeThinkingStatus
	}
	s.lastError = ""
	if mode != claudeSubmissionCompact {
		s.latestSubmittedAt = submittedAt
		s.latestTurnStartedAt = submittedAt
		s.latestTurnStateAt = submittedAt
		s.latestTurnStateKnown = true
		s.latestTurnCompleted = false
		s.latestTurnVerified = true
		s.appendEntryLocked(TranscriptEntry{ItemID: messageID, Kind: TranscriptUser, Text: displayText})
	}
	s.touchLocked()
	initResult := s.streamInitResult
	s.mu.Unlock()

	if startStream {
		go s.consumeClaudeTurn(ctx, cmd, stdout, stderr)
		if initResult != nil {
			if err := initializeClaudeStream(ctx, stdin, initResult); err != nil {
				s.mu.Lock()
				s.updateClaudeDeliveryLocked(messageID, "failed", time.Now())
				s.appendSystemErrorLocked(err.Error())
				s.mu.Unlock()
				_ = terminateAppServerCommand(cmd)
				_ = stdin.Close()
				s.notifyAsync()
				return err
			}
		}
	}

	if _, err := io.WriteString(stdin, payload+"\n"); err != nil {
		s.mu.Lock()
		s.updateClaudeDeliveryLocked(messageID, "failed", time.Now())
		s.appendSystemErrorLocked(fmt.Sprintf("Claude Code could not receive your message: %v", err))
		s.mu.Unlock()
		if startStream {
			_ = terminateAppServerCommand(cmd)
			_ = stdin.Close()
		} else {
			s.mu.Lock()
			if !s.managedStream && s.pendingSubmissions > 0 {
				s.pendingSubmissions--
			}
			if s.pendingSubmissions > 0 {
				s.latestSubmittedAt = previousLatestSubmittedAt
			} else {
				s.latestSubmittedAt = time.Time{}
			}
			s.updateStatusLocked()
			s.mu.Unlock()
		}
		s.notifyAsync()
		return err
	}
	s.mu.Lock()
	s.updateClaudeDeliveryLocked(messageID, "sent", time.Now())
	s.mu.Unlock()
	if mode != claudeSubmissionCompact {
		s.mu.Lock()
		s.clearClaudeBrowserHandoffLocked()
		s.mu.Unlock()
		requestManagedBrowserHideAfterSubmission(s.dataDir, s.managedBrowserSessionKey, s.playwrightPolicy)
	}
	s.notifyAsync()
	return nil
}

func (s *claudeCodeSession) authenticationError(ctx context.Context) error {
	if s.checkAuthentication != nil {
		return s.checkAuthentication(ctx)
	}
	return CheckClaudeCodeAuthentication(ctx)
}

func (s *claudeCodeSession) submissionStateErrorLocked(mode claudeSubmissionMode, compactCommand *claudeCompactCommand) error {
	if s.readOnlySubagent {
		return fmt.Errorf("%s", claudeSubagentReadOnly)
	}
	if s.closed {
		return fmt.Errorf("Claude Code session is closed")
	}
	s.refreshActiveLocked()
	switch {
	case s.compacting && (mode != claudeSubmissionCompact || compactCommand == nil || s.compactCommand != compactCommand):
		return fmt.Errorf("Claude Code is already compacting conversation history")
	case mode == claudeSubmissionCompact && (!s.compacting || compactCommand == nil || s.compactCommand != compactCommand):
		return fmt.Errorf("Claude Code compaction request is no longer active")
	case s.interruptPending:
		return fmt.Errorf("Claude Code is stopping the interrupted turn; wait for it to settle before sending another prompt")
	case s.permissionModeChange != nil:
		return fmt.Errorf("Claude Code has not confirmed the permission mode change; wait or use /reconnect before sending another prompt")
	case s.modelControl != nil:
		return fmt.Errorf("Claude Code has not confirmed the model selection; wait or use /reconnect before sending another prompt")
	case s.pendingApproval != nil || s.pendingToolInput != nil:
		return fmt.Errorf("Claude Code is waiting for your response")
	case s.busyExternal:
		return fmt.Errorf("this Claude Code session is already busy in another process; Little Control Room is read-only until it finishes")
	case mode == claudeSubmissionCompact && s.busy:
		return fmt.Errorf("Claude Code cannot compact while a turn is active")
	case s.busy && s.pendingSubmissions == 0 && s.runningBackgroundTaskCountLocked() > 0 && !s.managedStream:
		return fmt.Errorf("Claude Code background work is still running")
	case s.busy && s.pendingSubmissions == 0 && (!s.managedStream || s.stdin == nil):
		return fmt.Errorf("Claude Code is finishing the current turn")
	default:
		return nil
	}
}

func (s *claudeCodeSession) ShowStatus() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.loadTranscriptLocked(); err != nil && !s.canUseStreamedTranscriptLocked(err) {
		return fmt.Errorf("load Claude Code session transcript: %w", err)
	}
	s.refreshActiveLocked()
	if !s.busy && !s.externalTurnActive {
		s.markBackgroundTasksUnresolvedLocked()
	}
	s.updateStatusLocked()

	sessionID := strings.TrimSpace(s.sessionID)
	if sessionID == "" {
		sessionID = "(not started yet)"
	}
	model := "(default)"
	if choice := s.modelChoiceLabelLocked(); choice != "" {
		model = claudeCatalogModelDisplayName(choice) + " · " + choice
	}
	if reported := concreteClaudeModel(s.model); reported != "" {
		model += " · reported " + reported
	}
	mode := s.effectivePermissionModeLocked()
	sessionFile := strings.TrimSpace(s.sessionFile)
	if sessionFile == "" {
		sessionFile = "(not created yet)"
	}
	lines := []string{
		"Claude session " + sessionID,
		"Model: " + model,
		"Mode: " + mode.DisplayName(),
		"Session file: " + sessionFile,
	}
	usage := cloneTokenUsageSnapshot(s.tokenUsage)
	contextWindow := s.modelContextWindow
	if usage != nil && usage.ModelContextWindow > 0 {
		contextWindow = usage.ModelContextWindow
	}
	switch {
	case usage != nil && contextWindow > 0:
		used := usage.EstimatedContextTokens()
		usedPercent := int(float64(used)*100/float64(contextWindow) + 0.5)
		if usedPercent < 0 {
			usedPercent = 0
		}
		if usedPercent > 100 {
			usedPercent = 100
		}
		lines = append(lines, fmt.Sprintf(
			"Context: %d / %d tokens used (%d%% used, %d%% left)",
			used,
			contextWindow,
			usedPercent,
			100-usedPercent,
		))
	case usage != nil:
		lines = append(lines, fmt.Sprintf(
			"Context: %d tokens used (model context window unavailable)",
			usage.EstimatedContextTokens(),
		))
	case contextWindow > 0:
		lines = append(lines, fmt.Sprintf(
			"Context: current usage unavailable; model window is %d tokens",
			contextWindow,
		))
	default:
		lines = append(lines, "Context: unavailable until Claude completes a turn")
	}
	s.appendEntryLocked(TranscriptEntry{
		Kind: TranscriptStatus,
		Text: strings.Join(lines, "\n"),
	})
	s.notifyAsync()
	return nil
}

func (s *claudeCodeSession) ShowGoal() error {
	return fmt.Errorf("embedded Claude Code goals are not supported yet")
}

func (s *claudeCodeSession) SetGoal(objective string, tokenBudget *int64) error {
	return fmt.Errorf("embedded Claude Code goals are not supported yet")
}

func (s *claudeCodeSession) PauseGoal() error {
	return fmt.Errorf("embedded Claude Code goals are not supported yet")
}

func (s *claudeCodeSession) ResumeGoal() error {
	return fmt.Errorf("embedded Claude Code goals are not supported yet")
}

func (s *claudeCodeSession) ClearGoal() error {
	return fmt.Errorf("embedded Claude Code goals are not supported yet")
}

func (s *claudeCodeSession) Compact() error {
	_, err := s.CompactWithInstructions("")
	return err
}

func (s *claudeCodeSession) CompactWithInstructions(instructions string) (CompactionResult, error) {
	instructions = strings.TrimSpace(instructions)
	command := &claudeCompactCommand{
		done: make(chan claudeCompactCompletion, 1),
	}

	s.mu.Lock()
	if err := s.loadTranscriptLocked(); err != nil && !s.canUseStreamedTranscriptLocked(err) {
		s.mu.Unlock()
		return CompactionResult{}, fmt.Errorf("load Claude Code session transcript: %w", err)
	}
	s.refreshActiveLocked()
	switch {
	case s.closed:
		s.mu.Unlock()
		return CompactionResult{}, fmt.Errorf("Claude Code session is closed")
	case s.compacting:
		s.mu.Unlock()
		return CompactionResult{}, fmt.Errorf("Claude Code is already compacting conversation history")
	case s.busyExternal:
		s.mu.Unlock()
		return CompactionResult{}, fmt.Errorf("this Claude Code session is already open in another process; Little Control Room is read-only")
	case s.busy || s.externalTurnActive:
		s.mu.Unlock()
		return CompactionResult{}, fmt.Errorf("Claude Code cannot compact while a turn is active")
	case s.cmd != nil && s.claudeBrowserOwnsStreamLocked():
		s.mu.Unlock()
		return CompactionResult{}, fmt.Errorf("close the managed browser before compacting Claude Code; restarting its process would discard open pages")
	case strings.TrimSpace(s.sessionID) == "":
		s.mu.Unlock()
		return CompactionResult{}, fmt.Errorf("start the Claude Code session with a prompt before compacting it")
	}
	s.compacting = true
	s.compactCommand = command
	s.status = claudeCompactingStatus
	s.lastError = ""
	s.touchLocked()
	s.mu.Unlock()
	s.notifyAsync()

	prompt := "/compact"
	if instructions != "" {
		prompt += " " + instructions
	}
	if err := s.submitInput(Submission{Text: prompt}, claudeSubmissionCompact, command); err != nil {
		s.mu.Lock()
		if s.compactCommand == command {
			s.compactCommand = nil
			s.compacting = false
			s.updateStatusLocked()
		}
		s.mu.Unlock()
		s.notifyAsync()
		return CompactionResult{}, err
	}

	timer := time.NewTimer(compactionWaitTimeout)
	defer timer.Stop()
	select {
	case completion := <-command.done:
		return completion.result, completion.err
	case <-timer.C:
		s.mu.Lock()
		cmd := s.cmd
		if s.compactCommand == command {
			s.compactCommand = nil
			s.compacting = false
		}
		s.updateStatusLocked()
		s.mu.Unlock()
		if cmd != nil {
			_ = terminateAppServerCommand(cmd)
		}
		s.notifyAsync()
		return CompactionResult{}, fmt.Errorf("timed out waiting for Claude Code to compact conversation history")
	}
}

func (s *claudeCodeSession) Review() error {
	return fmt.Errorf("Embedded Claude Code review mode is not supported yet")
}

func (s *claudeCodeSession) ListModels() ([]ModelOption, error) {
	s.mu.Lock()
	catalog := s.modelCatalog
	projectPath := s.projectPath
	current := []string{s.pendingModel, s.modelChoice}
	s.mu.Unlock()

	// Ask the installed CLI outside the session lock: a cold catalog spawns it.
	models := claudeEmbeddedModelOptions()
	if catalog != nil {
		if listed, err := catalog(context.Background(), projectPath); err == nil && len(listed) > 0 {
			models = listed
		}
	}
	extra := make([]ModelOption, 0, 2)
	for _, model := range current {
		model = concreteClaudeModel(model)
		if model == "" || claudeModelOptionExists(models, model) || claudeModelOptionExists(extra, model) {
			continue
		}
		extra = append(extra, ModelOption{
			ID:                        model,
			Model:                     model,
			DisplayName:               claudeCatalogModelDisplayName(model),
			Description:               "Current Claude Code model",
			SupportedReasoningEfforts: claudeReasoningEffortOptions(),
			DefaultReasoningEffort:    claudeDefaultReasoningEffort,
		})
	}
	models = append(extra, models...)
	return models, nil
}

func (s *claudeCodeSession) StageModelOverride(model, reasoning string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return fmt.Errorf("Claude Code session is closed")
	}
	s.pendingModel = concreteClaudeModel(model)
	s.pendingReasoning = strings.TrimSpace(reasoning)
	if s.pendingModel == "" && s.pendingReasoning == "" {
		s.lastSystemNotice = ""
		s.updateStatusLocked()
		return nil
	}
	parts := []string{}
	if s.pendingModel != "" {
		parts = append(parts, "model "+claudeCatalogModelDisplayName(s.pendingModel))
	}
	if s.pendingReasoning != "" {
		parts = append(parts, "effort "+s.pendingReasoning)
	}
	timing := s.claudeStagedChangeTimingLocked()
	if s.cmd != nil && s.managedStream && s.claudeBrowserOwnsStreamLocked() {
		timing = "on the next prompt after current work finishes"
		if s.canApplyClaudeModelToRetainedStreamLocked() {
			timing = "on the next prompt"
		}
	}
	s.lastSystemNotice = "Claude Code will use " + strings.Join(parts, ", ") + " " + timing + "."
	s.updateStatusLocked()
	s.notifyAsync()
	return nil
}

func (s *claudeCodeSession) Interrupt() error {
	_, _, err := s.interruptClaudeTurn(false)
	return err
}

func (s *claudeCodeSession) interruptClaudeTurn(checkpoint bool) (ControlInputState, []BackgroundTaskSnapshot, error) {
	s.mu.Lock()
	if checkpoint && s.checkpointPending {
		s.mu.Unlock()
		return ControlInputState{}, nil, fmt.Errorf("Claude Code checkpoint is already in progress")
	}
	if checkpoint && (s.interruptPending || s.controlInput.Stopped) {
		s.mu.Unlock()
		return ControlInputState{}, nil, fmt.Errorf("%w: Claude Code was already stopped", ErrSessionChanged)
	}
	if checkpoint && s.compacting {
		s.mu.Unlock()
		return ControlInputState{}, nil, fmt.Errorf("wait for Claude Code compaction before requesting a checkpoint")
	}
	s.controlInput.stop()
	cmd := s.cmd
	approvalServer := s.approvalServer
	if s.closed {
		s.mu.Unlock()
		return ControlInputState{}, nil, fmt.Errorf("Claude Code session is closed")
	}
	if s.busyExternal || s.externalTurnActive || s.readOnlySubagent {
		s.mu.Unlock()
		return ControlInputState{}, nil, fmt.Errorf("cannot interrupt an externally owned Claude Code session")
	}
	if cmd == nil || !s.busy {
		if !checkpoint && s.checkpointPending {
			s.appendSystemNoticeLocked("Checkpoint canceled; no report turn was started.")
			s.mu.Unlock()
			s.notifyAsync()
			return ControlInputState{}, nil, nil
		}
		s.mu.Unlock()
		return ControlInputState{}, nil, fmt.Errorf("Claude Code is not currently running")
	}
	s.checkpointPending = checkpoint || s.checkpointPending
	expected := s.controlInput
	tasks := s.backgroundTaskSnapshotsLocked()
	s.markClaudeInterruptedToolsLocked()
	pendingRequests := s.takeClaudePendingRequestsLocked()
	s.interruptPending = true
	s.lastSystemNotice = claudeInterruptNotice
	s.status = claudeInterruptNotice
	s.mu.Unlock()
	for _, pendingRequest := range pendingRequests {
		if approvalServer != nil {
			_ = approvalServer.Respond(pendingRequest.ID, claudeapproval.Deny("User interrupted the active Claude Code turn in Little Control Room", true))
		}
	}

	if err := terminateAppServerCommand(cmd); err != nil {
		if checkpoint {
			s.mu.Lock()
			s.checkpointPending = false
			s.mu.Unlock()
		}
		return expected, tasks, err
	}
	s.notifyAsync()
	return expected, tasks, nil
}

func claudeEmbeddedModelOptions() []ModelOption {
	options := []ModelOption{
		{
			ID:                        claudeDefaultModelAlias,
			Model:                     claudeDefaultModelAlias,
			DisplayName:               "Sonnet",
			Description:               "Latest Claude Sonnet alias for general coding work.",
			SupportedReasoningEfforts: claudeReasoningEffortOptions(),
			DefaultReasoningEffort:    claudeDefaultReasoningEffort,
			IsDefault:                 true,
		},
		{
			ID:                        claudeFableModelAlias,
			Model:                     claudeFableModelAlias,
			DisplayName:               "Fable",
			Description:               "Latest Claude Fable alias.",
			SupportedReasoningEfforts: claudeReasoningEffortOptions(),
			DefaultReasoningEffort:    claudeDefaultReasoningEffort,
		},
		{
			ID:                        claudeOpusModelAlias,
			Model:                     claudeOpusModelAlias,
			DisplayName:               "Opus",
			Description:               "Latest Claude Opus alias for deeper reasoning.",
			SupportedReasoningEfforts: claudeReasoningEffortOptions(),
			DefaultReasoningEffort:    claudeDefaultReasoningEffort,
		},
		{
			ID:                        claudeHaikuModelAlias,
			Model:                     claudeHaikuModelAlias,
			DisplayName:               "Haiku",
			Description:               "Latest Claude Haiku alias for faster, lighter turns.",
			SupportedReasoningEfforts: claudeReasoningEffortOptions(),
			DefaultReasoningEffort:    claudeDefaultReasoningEffort,
		},
	}
	// These are native CLI aliases even when the current picker only lists
	// the base model (for example, when it already has a 1M context window).
	// Keep the requested suffix intact; the CLI checks account availability.
	for _, option := range options {
		if option.Model != claudeOpusModelAlias && option.Model != claudeDefaultModelAlias {
			continue
		}
		option.ID += "[1m]"
		option.Model += "[1m]"
		option.DisplayName += " (1M)"
		option.Description = "Native Claude Code alias requesting a 1M context window; availability is checked by Claude Code."
		option.IsDefault = false
		options = append(options, option)
	}
	return options
}

func ClaudeCodeModelOptions() []ModelOption {
	return append([]ModelOption(nil), claudeEmbeddedModelOptions()...)
}

func claudeReasoningEffortOptions() []ReasoningEffortOption {
	return []ReasoningEffortOption{
		{ReasoningEffort: "low", Description: "Fastest response"},
		{ReasoningEffort: "medium", Description: "Balanced"},
		{ReasoningEffort: "high", Description: "More deliberate"},
		{ReasoningEffort: "xhigh", Description: "Extra deliberate"},
		{ReasoningEffort: "max", Description: "Most thorough"},
	}
}

func claudeModelOptionExists(models []ModelOption, id string) bool {
	id = strings.TrimSpace(id)
	for _, option := range models {
		if strings.EqualFold(strings.TrimSpace(option.ID), id) ||
			strings.EqualFold(strings.TrimSpace(option.Model), id) {
			return true
		}
	}
	return false
}

// claudeModelNamesEquivalent treats two choices as the same model when the
// CLI catalog resolves them to the same concrete model, e.g. default and
// opus[1m] both running claude-opus-5-5[1m].
func claudeModelNamesEquivalent(left, right string) bool {
	leftResolved, leftOK := claudeKnownResolvedModel(left)
	rightResolved, rightOK := claudeKnownResolvedModel(right)
	return leftOK && rightOK && strings.EqualFold(leftResolved, rightResolved)
}

// modelChoiceLabelLocked names the session's choice, spelling out Claude
// Code's default once the session has used it.
func (s *claudeCodeSession) modelChoiceLabelLocked() string {
	if s.modelChoice != "" {
		return s.modelChoice
	}
	if s.modelChoiceSet || concreteClaudeModel(s.model) != "" {
		return claudeCLIDefaultModelValue
	}
	return ""
}

func (s *claudeCodeSession) consumeClaudeApprovalRequests() {
	server := s.approvalServer
	if server == nil {
		return
	}
	for {
		select {
		case request := <-server.Requests():
			s.handleClaudeApprovalRequest(request)
		case id := <-server.Withdrawn():
			s.handleClaudeApprovalWithdrawn(id)
		case <-server.Done():
			return
		}
	}
}

func (s *claudeCodeSession) handleClaudeApprovalRequest(request claudeapproval.Request) {
	request.ID = strings.TrimSpace(request.ID)
	request.ToolName = strings.TrimSpace(request.ToolName)
	if request.ID == "" || request.ToolName == "" {
		return
	}
	interaction := claudePendingInteraction{request: request}
	var err error
	if strings.EqualFold(request.ToolName, "AskUserQuestion") {
		interaction.toolInput, err = claudeToolInputRequest(request)
	} else {
		interaction.approval = mapClaudeApprovalRequest(request, s.projectPath)
	}
	if err != nil {
		if s.approvalServer != nil {
			_ = s.approvalServer.Respond(request.ID, claudeapproval.Deny("Little Control Room could not display Claude Code's question: "+err.Error(), false))
		}
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		if s.approvalServer != nil {
			_ = s.approvalServer.Respond(request.ID, claudeapproval.Deny("Little Control Room closed the Claude Code session", true))
		}
		return
	}
	if s.interruptPending {
		s.mu.Unlock()
		if s.approvalServer != nil {
			_ = s.approvalServer.Respond(request.ID, claudeapproval.Deny("Little Control Room is stopping the Claude Code turn", true))
		}
		return
	}
	if s.pendingClaudeInput != nil {
		s.pendingClaudeQueue = append(s.pendingClaudeQueue, cloneClaudePendingInteraction(interaction))
	} else {
		s.setClaudePendingInteractionLocked(interaction)
	}
	s.touchLocked()
	s.updateStatusLocked()
	s.mu.Unlock()
	s.notifyAsync()
}

func (s *claudeCodeSession) handleClaudeApprovalWithdrawn(id string) {
	id = strings.TrimSpace(id)
	s.mu.Lock()
	withdrawn := false
	if s.pendingClaudeInput != nil && strings.TrimSpace(s.pendingClaudeInput.ID) == id {
		s.clearClaudePendingRequestLocked(id)
		s.advanceClaudePendingInteractionLocked()
		withdrawn = true
	} else {
		for i, interaction := range s.pendingClaudeQueue {
			if strings.TrimSpace(interaction.request.ID) == id {
				s.pendingClaudeQueue = append(s.pendingClaudeQueue[:i], s.pendingClaudeQueue[i+1:]...)
				withdrawn = true
				break
			}
		}
	}
	if !withdrawn {
		s.mu.Unlock()
		return
	}
	s.appendSystemNoticeLocked(claudeRequestWithdrawnNotice)
	s.touchLocked()
	s.updateStatusLocked()
	s.mu.Unlock()
	s.notifyAsync()
}

func cloneClaudePendingInteraction(interaction claudePendingInteraction) claudePendingInteraction {
	interaction.request = *cloneClaudeApprovalRequest(&interaction.request)
	interaction.approval = cloneApprovalRequest(interaction.approval)
	interaction.toolInput = cloneToolInputRequest(interaction.toolInput)
	return interaction
}

func (s *claudeCodeSession) setClaudePendingInteractionLocked(interaction claudePendingInteraction) {
	interaction = cloneClaudePendingInteraction(interaction)
	s.pendingClaudeInput = &interaction.request
	s.pendingApproval = interaction.approval
	s.pendingToolInput = interaction.toolInput
	if s.pendingApproval != nil {
		s.pendingApproval.ThreadID = s.sessionID
	} else if s.pendingToolInput != nil {
		s.pendingToolInput.ThreadID = s.sessionID
	}
}

func (s *claudeCodeSession) advanceClaudePendingInteractionLocked() {
	if s.pendingClaudeInput != nil || len(s.pendingClaudeQueue) == 0 {
		return
	}
	next := s.pendingClaudeQueue[0]
	copy(s.pendingClaudeQueue, s.pendingClaudeQueue[1:])
	s.pendingClaudeQueue[len(s.pendingClaudeQueue)-1] = claudePendingInteraction{}
	s.pendingClaudeQueue = s.pendingClaudeQueue[:len(s.pendingClaudeQueue)-1]
	s.setClaudePendingInteractionLocked(next)
}

func (s *claudeCodeSession) takeClaudePendingRequestsLocked() []claudeapproval.Request {
	requests := make([]claudeapproval.Request, 0, 1+len(s.pendingClaudeQueue))
	if s.pendingClaudeInput != nil {
		requests = append(requests, *cloneClaudeApprovalRequest(s.pendingClaudeInput))
	}
	for _, interaction := range s.pendingClaudeQueue {
		requests = append(requests, *cloneClaudeApprovalRequest(&interaction.request))
	}
	s.pendingClaudeInput = nil
	s.pendingApproval = nil
	s.pendingToolInput = nil
	s.pendingClaudeQueue = nil
	return requests
}

func (s *claudeCodeSession) markClaudeInterruptedToolsLocked() {
	if s.interruptedTools == nil {
		s.interruptedTools = make(map[string]struct{})
	}
	for toolUseID := range s.toolCalls {
		if _, completed := s.toolResults[toolUseID]; completed {
			continue
		}
		s.interruptedTools[toolUseID] = struct{}{}
	}
}

func mapClaudeApprovalRequest(request claudeapproval.Request, projectPath string) *ApprovalRequest {
	summary, command := summarizeClaudeToolUse(request.ToolName, request.Input)
	approval := &ApprovalRequest{
		ID:          request.ID,
		ItemID:      request.ToolUseID,
		Kind:        ApprovalToolUse,
		Reason:      "Claude Code requested this tool",
		ToolName:    request.ToolName,
		ToolSummary: summary,
		OnceOnly:    true,
	}
	switch request.ToolName {
	case "Bash":
		approval.Kind = ApprovalCommandExecution
		approval.Command = command
		approval.CWD = strings.TrimSpace(projectPath)
	case "Edit", "Write", "NotebookEdit":
		approval.Kind = ApprovalFileChange
		approval.GrantRoot = firstNonEmptyTrimmed(
			claudeFileToolPath(request.ToolName, request.Input),
			summary,
		)
	}
	return approval
}

func claudeToolInputRequest(request claudeapproval.Request) (*ToolInputRequest, error) {
	var input struct {
		Questions []struct {
			Question    string `json:"question"`
			Header      string `json:"header"`
			MultiSelect bool   `json:"multiSelect"`
			Options     []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	if err := json.Unmarshal(request.Input, &input); err != nil {
		return nil, fmt.Errorf("decode questions: %w", err)
	}
	if len(input.Questions) == 0 {
		return nil, fmt.Errorf("Claude Code supplied no questions")
	}
	questions := make([]ToolInputQuestion, 0, len(input.Questions))
	for index, raw := range input.Questions {
		text := strings.TrimSpace(raw.Question)
		if text == "" {
			return nil, fmt.Errorf("question %d has no text", index+1)
		}
		options := make([]ToolInputOption, 0, len(raw.Options))
		for _, rawOption := range raw.Options {
			if label := strings.TrimSpace(rawOption.Label); label != "" {
				options = append(options, ToolInputOption{
					Label:       label,
					Description: strings.TrimSpace(rawOption.Description),
				})
			}
		}
		questions = append(questions, ToolInputQuestion{
			Header:      strings.TrimSpace(raw.Header),
			ID:          fmt.Sprintf("question-%d", index+1),
			Question:    text,
			IsOther:     true,
			MultiSelect: raw.MultiSelect,
			Options:     options,
		})
	}
	return &ToolInputRequest{
		ID:        request.ID,
		ItemID:    request.ToolUseID,
		Questions: questions,
	}, nil
}

func claudeQuestionResponseInput(input json.RawMessage, request *ToolInputRequest, answers map[string][]string) (json.RawMessage, error) {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(input, &payload); err != nil {
		return nil, fmt.Errorf("decode Claude Code question input: %w", err)
	}
	if payload == nil || request == nil {
		return nil, fmt.Errorf("Claude Code question input is unavailable")
	}
	answerPayload := make(map[string]any, len(request.Questions))
	for _, question := range request.Questions {
		values := normalizeAnswerValues(answers[question.ID])
		if len(values) == 0 {
			return nil, fmt.Errorf("answer required for %q", question.Question)
		}
		answerPayload[question.Question] = strings.Join(values, ", ")
	}
	encodedAnswers, err := json.Marshal(answerPayload)
	if err != nil {
		return nil, fmt.Errorf("encode Claude Code answers: %w", err)
	}
	payload["answers"] = encodedAnswers
	updated, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode Claude Code question response: %w", err)
	}
	return updated, nil
}

func cloneClaudeApprovalRequest(request *claudeapproval.Request) *claudeapproval.Request {
	if request == nil {
		return nil
	}
	clone := *request
	clone.Input = append(json.RawMessage(nil), request.Input...)
	return &clone
}

func (s *claudeCodeSession) clearClaudePendingRequestLocked(id string) {
	if s.pendingClaudeInput == nil || strings.TrimSpace(s.pendingClaudeInput.ID) != strings.TrimSpace(id) {
		return
	}
	s.pendingClaudeInput = nil
	s.pendingApproval = nil
	s.pendingToolInput = nil
}

func (s *claudeCodeSession) RespondApproval(decision ApprovalDecision) error {
	s.mu.Lock()
	request := cloneApprovalRequest(s.pendingApproval)
	bridgeRequest := cloneClaudeApprovalRequest(s.pendingClaudeInput)
	approvalServer := s.approvalServer
	if s.closed {
		s.mu.Unlock()
		return fmt.Errorf("Claude Code session is closed")
	}
	if request == nil || bridgeRequest == nil || approvalServer == nil {
		s.mu.Unlock()
		return fmt.Errorf("no pending Claude Code approval")
	}
	if !request.AllowsDecision(decision) {
		s.mu.Unlock()
		return fmt.Errorf("this Claude Code approval can only be accepted once")
	}
	s.mu.Unlock()

	var response claudeapproval.Response
	switch decision {
	case DecisionAccept:
		response = claudeapproval.Allow(bridgeRequest.Input)
	case DecisionDecline:
		response = claudeapproval.Deny("User declined this specific tool request in Little Control Room", false)
	case DecisionCancel:
		response = claudeapproval.Deny("User canceled the pending tool request in Little Control Room", true)
	default:
		return fmt.Errorf("unsupported Claude Code approval decision %q", decision)
	}
	if err := approvalServer.Respond(bridgeRequest.ID, response); err != nil {
		return err
	}

	var canceledRequests []claudeapproval.Request
	s.mu.Lock()
	s.clearClaudePendingRequestLocked(bridgeRequest.ID)
	if decision == DecisionCancel {
		s.markClaudeInterruptedToolsLocked()
		s.interruptPending = true
		canceledRequests = s.takeClaudePendingRequestsLocked()
		s.lastSystemNotice = claudeInterruptNotice
	} else {
		s.advanceClaudePendingInteractionLocked()
	}
	s.touchLocked()
	s.updateStatusLocked()
	s.mu.Unlock()
	for _, canceledRequest := range canceledRequests {
		_ = approvalServer.Respond(canceledRequest.ID, claudeapproval.Deny("User canceled the active Claude Code turn in Little Control Room", true))
	}
	s.notifyAsync()
	return nil
}

func (s *claudeCodeSession) RespondToolInput(answers map[string][]string) error {
	s.mu.Lock()
	request := cloneToolInputRequest(s.pendingToolInput)
	bridgeRequest := cloneClaudeApprovalRequest(s.pendingClaudeInput)
	approvalServer := s.approvalServer
	if s.closed {
		s.mu.Unlock()
		return fmt.Errorf("Claude Code session is closed")
	}
	if request == nil || bridgeRequest == nil || approvalServer == nil {
		s.mu.Unlock()
		return fmt.Errorf("no pending Claude Code question")
	}
	s.mu.Unlock()

	updatedInput, err := claudeQuestionResponseInput(bridgeRequest.Input, request, answers)
	if err != nil {
		return err
	}
	if err := approvalServer.Respond(bridgeRequest.ID, claudeapproval.Allow(updatedInput)); err != nil {
		return err
	}

	s.mu.Lock()
	s.clearClaudePendingRequestLocked(bridgeRequest.ID)
	s.advanceClaudePendingInteractionLocked()
	s.touchLocked()
	s.updateStatusLocked()
	s.mu.Unlock()
	s.notifyAsync()
	return nil
}

func (s *claudeCodeSession) RespondElicitation(_ ElicitationDecision, _ json.RawMessage) error {
	return fmt.Errorf(claudeElicitationUnsupported)
}

func (s *claudeCodeSession) Close() error {
	s.mu.Lock()
	s.controlInput.stop()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.completeClaudePermissionModeChangeLocked(fmt.Errorf("Claude Code session is closed"))
	s.completeClaudeModelControlLocked(fmt.Errorf("Claude Code session is closed"))
	s.takeClaudePendingRequestsLocked()
	s.clearClaudeBrowserHandoffLocked()
	s.managedBrowserOpen = false
	s.currentBrowserPageURL = ""
	cmd := s.cmd
	s.updateStatusLocked()
	if cmd == nil {
		s.closeClosedCh()
	}
	s.mu.Unlock()
	_ = s.approvalServer.Close()

	// Observers only learn the session is gone through this signal. Without it
	// an idle close leaves the last live snapshot cached, so the dashboard keeps
	// the session badge lit.
	s.notifyAsync()

	if cmd != nil {
		return terminateAppServerCommand(cmd)
	}
	return nil
}

func (s *claudeCodeSession) CloseDueToInactivity() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	if s.busy || s.externalTurnActive || s.compacting || s.claudeBrowserOwnsStreamLocked() {
		s.touchLocked()
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	return s.Close()
}

func (s *claudeCodeSession) WaitClosed(timeout time.Duration) bool {
	if timeout <= 0 {
		timeout = time.Second
	}
	select {
	case <-s.closedCh:
		return true
	case <-time.After(timeout):
		return false
	}
}

// RefreshBusyElsewhere implements busyElsewhereRefresher.
func (s *claudeCodeSession) RefreshBusyElsewhere() error {
	s.mu.Lock()
	if err := s.loadTranscriptLocked(); err != nil && !s.canUseStreamedTranscriptLocked(err) {
		s.mu.Unlock()
		return fmt.Errorf("refresh Claude Code session transcript: %w", err)
	}
	stdinToClose := s.finishClaudeSubmissionFromTranscriptLocked()
	s.refreshActiveLocked()
	if !s.busy && !s.externalTurnActive {
		s.markBackgroundTasksUnresolvedLocked()
	}
	s.updateStatusLocked()
	s.mu.Unlock()
	if stdinToClose != nil {
		_ = stdinToClose.Close()
	}
	s.notifyAsync()
	return nil
}

// ReconcileBusyState implements busyReconciler.
func (s *claudeCodeSession) ReconcileBusyState() error {
	return s.RefreshBusyElsewhere()
}

func (s *claudeCodeSession) consumeClaudeTurn(ctx context.Context, cmd *exec.Cmd, stdout, stderr io.ReadCloser) {
	stdoutErrCh := make(chan error, 1)
	stderrErrCh := make(chan error, 1)

	go func() {
		stdoutErrCh <- s.readClaudeStdout(stdout)
	}()
	go func() {
		stderrErrCh <- s.readClaudeStderr(stderr)
	}()

	waitErr := cmd.Wait()
	reapManagedBrowserAfterProviderExit(s.dataDir, s.managedBrowserSessionKey, cmd)
	stdoutErr := <-stdoutErrCh
	stderrErr := <-stderrErrCh

	if ctx.Err() != nil && waitErr != nil {
		waitErr = nil
	}
	if waitErr != nil {
		if authErr := s.authenticationError(context.Background()); authErr != nil {
			waitErr = authErr
		}
	}
	s.finishClaudeTurn(waitErr, stdoutErr, stderrErr)
}

func (s *claudeCodeSession) finishClaudeTurn(waitErr, stdoutErr, stderrErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	compactCommand := s.compactCommand
	s.completeClaudePermissionModeChangeLocked(fmt.Errorf("Claude Code exited before confirming the permission mode change"))
	s.completeClaudeModelControlLocked(fmt.Errorf("Claude Code exited before confirming the model selection"))
	s.finishClaudeDeliveriesLocked(s.interruptPending)
	if s.streamInitResult != nil {
		select {
		case s.streamInitResult <- fmt.Errorf("Claude Code exited before stream initialization"):
		default:
		}
		s.streamInitResult = nil
	}
	liveBackgroundTasks, liveBackgroundTaskOrder := s.backgroundTasks, s.backgroundTaskOrder
	s.busy = false
	s.pendingSubmissions = 0
	s.latestSubmittedAt = time.Time{}
	s.cmd = nil
	s.stdin = nil
	s.legacyTurnSettled = false
	s.cancel = nil
	s.runningPID = 0
	interrupted := s.interruptPending
	s.interruptPending = false
	for _, pendingRequest := range s.takeClaudePendingRequestsLocked() {
		if s.approvalServer != nil {
			_ = s.approvalServer.Respond(pendingRequest.ID, claudeapproval.Deny("Claude Code ended the turn before the pending request was answered", interrupted))
		}
	}

	if s.sessionID != "" {
		s.sessionFile = claudeSessionFilePath(s.claudeHome, s.projectPath, s.sessionID)
	}
	// Result/stderr details may exist only in the live stream, so retain them
	// before replacing entries with the persisted conversation.
	reportedError := latestClaudeTranscriptError(s.entries)
	// Even an unchanged provider file must replace the live echo before we
	// reconcile saved follow-ups; the echo is not evidence of persistence.
	if len(s.savedInputs) > 0 {
		s.lastFileModTime = time.Time{}
	}
	transcriptErr := s.loadTranscriptLocked()
	if s.managedStream {
		// Disk can lag the stream or omit task lifecycle frames altogether.
		// Preserve unresolved owned work when its process exits unexpectedly.
		s.backgroundTasks, s.backgroundTaskOrder = liveBackgroundTasks, liveBackgroundTaskOrder
	}
	if s.canUseStreamedTranscriptLocked(transcriptErr) {
		transcriptErr = nil
	}
	s.refreshActiveLocked()
	pendingBackgroundTasks := len(s.backgroundTasks)
	if interrupted {
		if s.checkpointPending {
			// Keep job identities visible if the report cannot be submitted.
			// Killing the parent is not evidence that remote/detached jobs ended.
			s.markBackgroundTasksUnresolvedLocked()
		} else {
			s.backgroundTasks = make(map[string]BackgroundTaskSnapshot)
			s.backgroundTaskOrder = nil
		}
		pendingBackgroundTasks = 0
	} else if pendingBackgroundTasks > 0 {
		s.markBackgroundTasksUnresolvedLocked()
	}
	if !s.busy && !s.externalTurnActive {
		s.busySince = time.Time{}
	}
	browserHandoffLost := s.browserHandoffPending && !s.closed
	s.clearClaudeBrowserHandoffLocked()
	s.managedBrowserOpen = false
	s.currentBrowserPageURL = ""
	s.setClaudeBrowserActivityIdleLocked()

	if compactCommand != nil {
		result, compactErr := claudeCompactionCompletion(compactCommand, waitErr, stdoutErr, stderrErr)
		if compactErr == nil && transcriptErr != nil {
			compactErr = fmt.Errorf("reload Claude Code session transcript: %w", transcriptErr)
		}
		if compactErr == nil && pendingBackgroundTasks > 0 {
			result = CompactionResult{}
			compactErr = errors.New(claudeBackgroundTaskUnresolved)
		}
		s.compactCommand = nil
		s.compacting = false
		if compactErr != nil {
			if strings.TrimSpace(s.lastError) == "" {
				s.appendSystemErrorLocked(compactErr.Error())
			}
		} else {
			s.lastError = ""
			if strings.TrimSpace(result.Message) != "" &&
				result.Message != s.lastSystemNotice &&
				!claudeTranscriptHasSystemNotice(s.entries, result.Message) {
				s.appendSystemNoticeLocked(result.Message)
			} else if strings.TrimSpace(result.Message) != "" {
				// Claude may persist compact_boundary to the transcript without
				// emitting it on stream-json. The reload above already rendered
				// that boundary, so retain its notice state without appending a
				// second identical transcript entry.
				s.lastSystemNotice = result.Message
			}
			s.updateStatusLocked()
		}
		compactCommand.done <- claudeCompactCompletion{result: result, err: compactErr}
	} else {
		switch {
		case interrupted:
			s.lastError = ""
			if !claudeTranscriptHasSystemNotice(s.entries, claudeInterruptNotice) {
				s.appendSystemNoticeLocked(claudeInterruptNotice)
			} else {
				s.lastSystemNotice = claudeInterruptNotice
			}
			s.status = claudeReadyStatus
		case errors.Is(waitErr, ErrClaudeCodeAuthenticationRequired):
			s.appendSystemErrorLocked(waitErr.Error())
		case waitErr != nil:
			message := fmt.Sprintf("Claude Code exited with error: %v", waitErr)
			detail := firstNonEmptyTrimmed(latestClaudeTranscriptError(s.entries), reportedError)
			s.appendSystemErrorLocked(message)
			if detail != "" {
				s.lastError = detail + "\n\n" + message
			}
		case stdoutErr != nil:
			s.appendSystemErrorLocked(fmt.Sprintf("Could not read Claude Code output: %v", stdoutErr))
		case stderrErr != nil:
			s.appendSystemErrorLocked(fmt.Sprintf("Could not read Claude Code stderr: %v", stderrErr))
		case transcriptErr != nil:
			s.appendSystemErrorLocked(fmt.Sprintf("Could not reload Claude Code session transcript: %v", transcriptErr))
		case browserHandoffLost:
			s.appendSystemErrorLocked("Claude Code closed before the managed browser step was completed; reconnect and navigate to the page again.")
		case pendingBackgroundTasks > 0:
			s.appendSystemErrorLocked(claudeBackgroundTaskUnresolved)
		default:
			s.lastError = ""
			s.lastSystemNotice = "Claude Code turn completed."
			s.updateStatusLocked()
		}
	}

	if s.closed {
		s.closeClosedCh()
	}
	s.notifyAsync()
}

func claudeCompactionCompletion(command *claudeCompactCommand, waitErr, stdoutErr, stderrErr error) (CompactionResult, error) {
	if command.boundarySeen {
		result := CompactionResult{
			Compacted: true,
			PreTokens: command.metadata.PreTokens,
			Trigger:   strings.TrimSpace(command.metadata.Trigger),
			Message:   claudeCompactionNotice(command.metadata),
		}
		return result, nil
	}

	message := strings.TrimSpace(command.resultText)
	switch {
	case command.resultError:
		if message == "" {
			message = "Claude Code returned an error while compacting conversation history"
		}
		return CompactionResult{}, errors.New(message)
	case errors.Is(waitErr, ErrClaudeCodeAuthenticationRequired):
		return CompactionResult{}, waitErr
	case waitErr != nil:
		return CompactionResult{}, fmt.Errorf("Claude Code exited while compacting conversation history: %w", waitErr)
	case stdoutErr != nil:
		return CompactionResult{}, fmt.Errorf("could not read Claude Code compaction output: %w", stdoutErr)
	case stderrErr != nil:
		return CompactionResult{}, fmt.Errorf("could not read Claude Code compaction stderr: %w", stderrErr)
	}

	if message == "" {
		message = "Claude Code completed /compact without compacting; the conversation may already be below its compaction threshold."
	}
	return CompactionResult{
		Compacted: false,
		Message:   message,
	}, nil
}

func claudeCompactionNotice(metadata claudeCompactMetadata) string {
	message := "Claude Code compacted conversation history."
	if metadata.PreTokens > 0 {
		message = fmt.Sprintf("Claude Code compacted conversation history (%d tokens before compaction).", metadata.PreTokens)
	}
	if trigger := strings.TrimSpace(metadata.Trigger); trigger != "" && !strings.EqualFold(trigger, "manual") {
		message = strings.TrimSuffix(message, ".") + "; trigger: " + trigger + "."
	}
	return message
}

func claudeTranscriptHasSystemNotice(entries []TranscriptEntry, notice string) bool {
	notice = strings.TrimSpace(notice)
	if notice == "" {
		return false
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Kind == TranscriptSystem && strings.TrimSpace(entries[i].Text) == notice {
			return true
		}
	}
	return false
}

func (s *claudeCodeSession) readClaudeStdout(r io.Reader) error {
	sc := linescan.New(r)
	skipped := 0
	for {
		more := sc.Scan()
		if sc.Skipped() > skipped {
			skipped = sc.Skipped()
			s.mu.Lock()
			s.appendSystemErrorLocked(fmt.Sprintf("Skipped a Claude Code output record larger than %d MiB.", linescan.MaxRecordBytes>>20))
			s.mu.Unlock()
			s.notifyAsync()
		}
		if !more {
			return sc.Err()
		}
		s.handleClaudeStdoutLine(sc.Text())
	}
}

func (s *claudeCodeSession) readClaudeStderr(r io.Reader) error {
	sc := linescan.New(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		s.mu.Lock()
		s.appendEntryLocked(TranscriptEntry{
			Kind: TranscriptError,
			Text: "claude stderr: " + line,
		})
		s.lastError = "claude stderr: " + line
		s.status = "Claude Code reported an error"
		s.touchLocked()
		s.mu.Unlock()
		s.notifyAsync()
	}
	return sc.Err()
}

func (s *claudeCodeSession) handleClaudeStdoutLine(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}

	var env claudeStreamEnvelope
	if err := json.Unmarshal([]byte(line), &env); err != nil {
		s.mu.Lock()
		s.appendEntryLocked(TranscriptEntry{
			Kind: TranscriptOther,
			Text: line,
		})
		s.touchLocked()
		s.mu.Unlock()
		s.notifyAsync()
		return
	}

	var newSessionID string
	var stdinToClose io.WriteCloser
	refreshPlanUsage := false
	s.mu.Lock()
	backgroundTaskStateChanged := s.observeClaudeBackgroundTaskEventsLocked(line, time.Now())
	if env.ParentToolUseID != "" {
		// Nested messages are worker activity, never parent replies or turn
		// boundaries. Their transcripts are exposed through the child panel.
		if backgroundTaskStateChanged {
			s.updateStatusLocked()
		}
		s.mu.Unlock()
		s.notifyAsync()
		return
	}

	if effort := strings.TrimSpace(env.Effort); effort != "" {
		s.reasoningEffort = effort
	}

	switch env.Type {
	case "control_response":
		stdinToClose = s.handleClaudeControlResponseLocked(env.Response)
	case "command_lifecycle":
		s.updateClaudeDeliveryLocked(env.CommandUUID, env.State, time.Now())
	case "system":
		switch env.Subtype {
		case "session_state_changed":
			stdinToClose = s.handleClaudeSessionStateLocked(env.State, time.Now())
		case "thinking_tokens":
			s.lastParentActivityAt = time.Now()
		case "status":
			if modeRaw := strings.TrimSpace(env.PermissionMode); modeRaw != "" {
				if mode, err := claudecli.ParsePermissionMode(modeRaw); err == nil && mode != s.effectivePermissionModeLocked() {
					s.permissionMode = mode
					s.appendSystemNoticeLocked("Claude Code reported permission mode: " + mode.DisplayName())
				}
			}
		case "init":
			if sessionID := strings.TrimSpace(env.SessionID); sessionID != "" {
				newSessionID = sessionID
				s.sessionID = sessionID
				s.sessionFile = claudeSessionFilePath(s.claudeHome, s.projectPath, sessionID)
				s.started = true
			}
			var initMsg struct {
				Model          string `json:"model"`
				PermissionMode string `json:"permissionMode"`
				OutputStyle    string `json:"output_style"`
			}
			if err := json.Unmarshal(env.Message, &initMsg); err == nil {
				env.Model = firstNonEmptyTrimmed(env.Model, initMsg.Model)
				env.PermissionMode = firstNonEmptyTrimmed(env.PermissionMode, initMsg.PermissionMode)
			}
			s.observeOutputStyleLocked(firstNonEmptyTrimmed(env.OutputStyle, initMsg.OutputStyle))
			if model := concreteClaudeModel(env.Model); model != "" {
				s.model = model
			}
			if modeRaw := strings.TrimSpace(env.PermissionMode); modeRaw != "" {
				if mode, err := claudecli.ParsePermissionMode(modeRaw); err == nil {
					launchedMode := s.effectivePermissionModeLocked()
					s.permissionMode = mode
					if mode != launchedMode {
						notice := fmt.Sprintf("Claude Code was launched in %s mode but started in %s mode. The requested mode may be unavailable for the selected model, account, or managed policy.", launchedMode.DisplayName(), mode.DisplayName())
						s.lastSystemNotice = notice
						if !s.modeFallbackShown {
							s.appendSystemNoticeLocked(notice)
							s.modeFallbackShown = true
						}
					} else {
						s.lastSystemNotice = "Claude Code permission mode: " + mode.DisplayName()
					}
				} else {
					s.lastSystemNotice = "Claude Code permission mode: " + modeRaw
				}
			}
			if s.compacting {
				s.status = claudeCompactingStatus
			} else {
				s.status = claudeThinkingStatus
			}
		case "compact_boundary":
			s.handleClaudeCompactBoundaryLocked(claudeCompactMetadataFromEnvelope(env))
		}
	case "assistant":
		s.lastParentActivityAt = time.Now()
		s.legacyTurnSettled = false
		var apiErrorCode string
		_ = json.Unmarshal(env.APIError, &apiErrorCode)
		assistantStopReason := s.handleClaudeAssistantLocked(env.Message, env.UUID, env.IsAPIErrorMessage, apiErrorCode)
		if claudeartifact.AssistantTurnCompleted(firstNonEmptyTrimmed(assistantStopReason, env.StopReason)) {
			stdinToClose = s.finishClaudeSubmissionFromAssistantLocked(time.Now())
		}
	case "user":
		if env.IsReplay {
			s.updateClaudeDeliveryLocked(env.UUID, "received", time.Now())
		} else {
			s.lastParentActivityAt = time.Now()
		}
		s.handleClaudeUserLocked(env.Message)
	case "rate_limit_event":
		s.applyClaudeRateLimitInfoLocked(env.RateLimitInfo)
	case "result":
		refreshPlanUsage = true
		interruptedResult := s.interruptPending
		s.applyClaudeModelUsageLocked(env.ModelUsage)
		if command := s.compactCommand; command != nil {
			command.resultText = firstNonEmptyTrimmed(env.Result, env.LastMessage, command.resultText)
			command.resultError = env.IsError
		}
		if env.IsError {
			message := firstNonEmptyTrimmed(strings.Join(env.Errors, "\n"), env.Result, s.lastError)
			if message == "" {
				message = "Claude Code returned an error result"
			}
			if !interruptedResult && s.compactCommand == nil {
				s.appendSystemErrorLocked(message)
			}
		}
		if !s.managedStream && !s.legacyTurnSettled && s.pendingSubmissions > 0 {
			s.pendingSubmissions--
		}
		s.legacyTurnSettled = false
		if s.pendingSubmissions == 0 {
			s.latestSubmittedAt = time.Time{}
		}
		if interruptedResult && s.pendingSubmissions <= 0 {
			s.lastError = ""
			s.lastSystemNotice = claudeInterruptNotice
		}
		if !s.managedStream && s.pendingSubmissions == 0 && s.stdin != nil && s.runningBackgroundTaskCountLocked() == 0 {
			stdinToClose = s.settleClaudeTurnInputLocked()
		}
		s.updateStatusLocked()
	default:
	}
	if backgroundTaskStateChanged || s.managedStream {
		s.updateStatusLocked()
	}

	s.touchLocked()
	s.mu.Unlock()
	if stdinToClose != nil {
		_ = stdinToClose.Close()
	}
	if err := s.sessionModelBinding.saveNewID(newSessionID); err != nil {
		s.mu.Lock()
		s.appendSystemErrorLocked(err.Error())
		s.mu.Unlock()
	}
	if refreshPlanUsage {
		s.scheduleClaudePlanUsageRefresh(true)
	}
	s.notifyAsync()
}

func (s *claudeCodeSession) handleClaudeAssistantLocked(raw json.RawMessage, envelopeUUID string, isAPIError bool, apiErrorCode string) string {
	var msg claudeStreamMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return ""
	}
	if model := concreteClaudeModel(msg.Model); model != "" {
		s.model = model
	}
	if msg.ID == "" {
		msg.ID = firstNonEmptyTrimmed(envelopeUUID, fmt.Sprintf("assistant-%d", len(s.entries)))
	}
	s.applyClaudeUsageLocked(msg.ID, msg.Usage)
	seen := s.assistantBlocks[msg.ID]
	if seen == nil {
		seen = make(map[string]struct{})
		s.assistantBlocks[msg.ID] = seen
	}
	for _, block := range msg.Content {
		switch block.Type {
		case "text":
			text := strings.TrimSpace(block.Text)
			if text == "" {
				continue
			}
			key := "text:" + text
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			kind := TranscriptAgent
			displayText := ""
			if isAPIError {
				kind = TranscriptError
				s.lastError = text
				displayText = claudeAPIErrorDisplayText(apiErrorCode, text)
				s.engineerCompletion.invalid = true
			} else {
				s.engineerCompletion.observeText()
			}
			s.appendEntryLocked(TranscriptEntry{
				ItemID:      msg.ID,
				Kind:        kind,
				Text:        text,
				DisplayText: displayText,
			})
		case "thinking":
			thinking := strings.TrimSpace(block.Thinking)
			if thinking == "" {
				continue
			}
			key := "thinking:" + thinking
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			s.appendEntryLocked(TranscriptEntry{
				ItemID: msg.ID,
				Kind:   TranscriptReasoning,
				Text:   thinking,
			})
		case "tool_use":
			summary, command := summarizeClaudeToolUse(block.Name, block.Input)
			toolPath := claudeFileToolPath(block.Name, block.Input)
			key := "tool:" + block.ID + ":" + block.Name + ":" + summary
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			text := block.Name
			if summary != "" {
				text = block.Name + ": " + summary
			}
			s.appendEntryLocked(TranscriptEntry{
				ItemID:   msg.ID,
				Kind:     TranscriptTool,
				Text:     text,
				ToolName: strings.TrimSpace(block.Name),
				ToolPath: toolPath,
			})
			s.observeClaudeToolUseLocked(block.ID, block.Name, block.Input)
			s.engineerCompletion.observeToolUse(block.ID, block.Name, block.Input)
			if block.ID != "" {
				s.toolCalls[block.ID] = claudeToolCall{
					Name:    block.Name,
					Summary: summary,
					Command: command,
					Input:   append(json.RawMessage(nil), block.Input...),

					Description: claudeToolDescription(block.Input),
				}
			}
		}
	}
	if command := s.compactCommand; command != nil {
		for _, block := range msg.Content {
			if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
				command.resultText = strings.TrimSpace(block.Text)
			}
		}
	}
	return strings.TrimSpace(msg.StopReason)
}

func (s *claudeCodeSession) finishClaudeSubmissionFromAssistantLocked(completedAt time.Time) io.WriteCloser {
	// Some Claude Code stream-json runs persist and emit the terminal assistant
	// message but never follow it with a result envelope while stdin remains
	// open. Treat the structured end-of-turn stop reason as the final-submission
	// boundary so Claude can exit unless an open browser needs its MCP children.
	// A queued submission, compaction, or provider-declared background task owns the
	// stream and must settle through its normal lifecycle.
	if s.managedStream || s.compactCommand != nil ||
		s.pendingSubmissions != 1 ||
		s.runningBackgroundTaskCountLocked() > 0 ||
		s.stdin == nil {
		return nil
	}

	s.pendingSubmissions = 0
	s.latestSubmittedAt = time.Time{}
	s.latestTurnStartedAt = time.Time{}
	s.latestTurnStateAt = completedAt
	s.latestTurnStateKnown = true
	s.latestTurnCompleted = true
	s.latestTurnVerified = true
	s.legacyTurnSettled = true
	stdin := s.settleClaudeTurnInputLocked()
	s.updateStatusLocked()
	return stdin
}

func (s *claudeCodeSession) finishClaudeSubmissionFromTranscriptLocked() io.WriteCloser {
	// Claude's stream-JSON process can remain alive without emitting a result
	// envelope or a terminal stop reason on stdout even after its durable JSONL
	// transcript records the turn's explicit end_turn. The manager periodically
	// reloads that transcript, so use the verified terminal record to release the
	// same final-submission ownership as the live stream path.
	//
	// latestSubmittedAt is deliberately separate from latestTurnStartedAt because
	// loadTranscriptLocked replaces the latter with the artifact's view. Keeping
	// the newest local submission stable across reloads prevents an older
	// completed turn from closing a queued prompt that Claude has accepted but not
	// persisted yet.
	if s.managedStream || !s.busy ||
		s.pendingSubmissions <= 0 ||
		s.latestSubmittedAt.IsZero() {
		return nil
	}
	if !s.latestTurnStateKnown ||
		!s.latestTurnCompleted ||
		!s.latestTurnVerified ||
		s.latestTurnStateAt.IsZero() {
		s.preserveLatestClaudeSubmissionLocked()
		return nil
	}
	if s.latestTurnStateAt.Before(s.latestSubmittedAt) {
		s.preserveLatestClaudeSubmissionLocked()
		return nil
	}
	if s.stdin == nil ||
		s.compactCommand != nil ||
		s.runningBackgroundTaskCountLocked() > 0 {
		return nil
	}

	s.pendingSubmissions = 0
	s.latestSubmittedAt = time.Time{}
	s.legacyTurnSettled = true
	stdin := s.settleClaudeTurnInputLocked()
	s.updateStatusLocked()
	return stdin
}

func (s *claudeCodeSession) preserveLatestClaudeSubmissionLocked() {
	if s.latestSubmittedAt.IsZero() ||
		(!s.latestTurnStartedAt.IsZero() && !s.latestTurnStartedAt.Before(s.latestSubmittedAt)) {
		return
	}
	s.latestTurnStartedAt = s.latestSubmittedAt
	s.latestTurnStateAt = s.latestSubmittedAt
	s.latestTurnStateKnown = true
	s.latestTurnCompleted = false
	s.latestTurnVerified = true
}

func (s *claudeCodeSession) applyClaudeUsageLocked(messageID string, usage claudeTokenUsage) {
	snapshot := claudeTokenUsageSnapshot(usage, s.modelContextWindow)
	if snapshot == nil {
		return
	}
	s.tokenUsage = s.tokenUsageTracker.observe(messageID, snapshot.Last, s.modelContextWindow)
}

func claudeTokenUsageSnapshot(usage claudeTokenUsage, contextWindow int64) *TokenUsageSnapshot {
	inputTokens := max(usage.InputTokens, 0)
	cacheCreationTokens := max(usage.CacheCreationInputTokens, 0)
	cacheReadTokens := max(usage.CacheReadInputTokens, 0)
	outputTokens := max(usage.OutputTokens, 0)
	contextTokens := inputTokens + cacheCreationTokens + cacheReadTokens
	if contextTokens == 0 && outputTokens == 0 {
		return nil
	}
	breakdown := TokenUsageBreakdown{
		CachedInputTokens: cacheReadTokens,
		InputTokens:       contextTokens,
		OutputTokens:      outputTokens,
		TotalTokens:       contextTokens + outputTokens,
	}
	return &TokenUsageSnapshot{
		Last:               breakdown,
		Total:              breakdown,
		ModelContextWindow: contextWindow,
		ContextTokens:      contextTokens,
	}
}

func (s *claudeCodeSession) applyClaudeModelUsageLocked(modelUsage map[string]claudeModelUsage) {
	if len(modelUsage) == 0 {
		return
	}

	currentModel := concreteClaudeModel(s.model)
	var selected claudeModelUsage
	found := false
	for model, usage := range modelUsage {
		if currentModel != "" && strings.EqualFold(strings.TrimSpace(model), currentModel) {
			selected = usage
			found = true
			break
		}
		if !found || usage.ContextWindow > selected.ContextWindow {
			selected = usage
			found = true
		}
	}
	if !found || selected.ContextWindow <= 0 {
		return
	}
	s.modelContextWindow = selected.ContextWindow
	if s.tokenUsage != nil {
		s.tokenUsage.ModelContextWindow = selected.ContextWindow
	}
}

func claudeCompactMetadataFromEnvelope(env claudeStreamEnvelope) claudeCompactMetadata {
	if env.CompactMetadata.PreTokens > 0 || strings.TrimSpace(env.CompactMetadata.Trigger) != "" {
		return env.CompactMetadata
	}
	return env.CompactMetadataV2
}

func (s *claudeCodeSession) handleClaudeCompactBoundaryLocked(metadata claudeCompactMetadata) {
	s.tokenUsage = nil
	if command := s.compactCommand; command != nil {
		command.boundarySeen = true
		command.metadata = metadata
	}
	notice := claudeCompactionNotice(metadata)
	if notice != s.lastSystemNotice {
		s.appendSystemNoticeLocked(notice)
	}
}

func (s *claudeCodeSession) handleClaudeUserLocked(raw json.RawMessage) {
	var msg claudeStreamMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}
	for _, block := range msg.Content {
		if block.Type != "tool_result" {
			continue
		}
		toolUseID := strings.TrimSpace(block.ToolUseID)
		if toolUseID == "" {
			continue
		}
		if _, ok := s.toolResults[toolUseID]; ok {
			continue
		}
		s.toolResults[toolUseID] = struct{}{}
		call := s.toolCalls[toolUseID]
		s.observeClaudeToolResultLocked(toolUseID, call, block.IsError, block.Content)
		s.engineerCompletion.observeToolResult(toolUseID, block.IsError || claudeStructuredToolResultIsError(block.Content))
		if !strings.EqualFold(call.Name, "Bash") {
			continue
		}
		text := strings.TrimSpace(flattenClaudeToolResultContent(block.Content))
		failed := block.IsError
		if s.interruptPending && block.IsError {
			if s.interruptedTools == nil {
				s.interruptedTools = make(map[string]struct{})
			}
			s.interruptedTools[toolUseID] = struct{}{}
			text = claudeInterruptedCommandResult
			failed = false
		} else if text == "" {
			text = "[command completed]"
		}
		command := strings.TrimSpace(call.Command)
		if command == "" {
			command = call.Summary
		}
		if command != "" {
			text = "$ " + command + "\n" + text
		}
		s.appendEntryLocked(TranscriptEntry{
			ItemID:      toolUseID,
			Kind:        TranscriptCommand,
			Text:        text,
			CommandText: command,
			Failed:      failed,
		})
	}
}

func claudeMCPToolCallInfo(name string) (serverName, toolName string) {
	name = strings.TrimSpace(name)
	const prefix = "mcp__"
	if !strings.HasPrefix(name, prefix) {
		return "", ""
	}
	parts := strings.SplitN(strings.TrimPrefix(name, prefix), "__", 2)
	if len(parts) != 2 {
		return "", ""
	}
	serverName = strings.ToLower(strings.TrimSpace(parts[0]))
	toolName = strings.TrimSpace(parts[1])
	if serverName == "" || toolName == "" {
		return "", ""
	}
	return serverName, toolName
}

func (s *claudeCodeSession) recordClaudeMCPToolUsageLocked(toolUseID, name string) {
	serverName, toolName := claudeMCPToolCallInfo(name)
	if serverName == "" {
		return
	}
	toolUseID = strings.TrimSpace(toolUseID)
	if toolUseID != "" {
		if s.mcpUsageItemIDs == nil {
			s.mcpUsageItemIDs = make(map[string]struct{})
		}
		if _, exists := s.mcpUsageItemIDs[toolUseID]; exists {
			return
		}
		s.mcpUsageItemIDs[toolUseID] = struct{}{}
	}
	s.mcpUsage = recordMCPToolUsage(s.mcpUsage, serverName, toolName)
}

func (s *claudeCodeSession) observeClaudeToolUseLocked(toolUseID, name string, input json.RawMessage) {
	s.recordClaudeMCPToolUsageLocked(toolUseID, name)
	serverName, toolName := claudeMCPToolCallInfo(name)
	if !browserctl.IsPlaywrightToolCall(serverName, toolName) ||
		s.playwrightPolicy.Normalize().ManagementMode != browserctl.ManagementModeManaged ||
		strings.TrimSpace(s.managedBrowserSessionKey) == "" {
		return
	}

	activity := browserctl.DefaultSessionActivity(s.playwrightPolicy)
	activity.State = browserctl.SessionActivityStateActive
	activity.ServerName = "playwright"
	activity.ToolName = toolName
	activity.LastEventAt = time.Now()
	s.browserActivity = activity.Normalize()
	if pageURL := claudeToolInputPageURL(input); pageURL != "" {
		s.currentBrowserPageURL = pageURL
	}
}

func (s *claudeCodeSession) observeClaudeToolResultLocked(toolUseID string, call claudeToolCall, isError bool, content any) {
	serverName, toolName := claudeMCPToolCallInfo(call.Name)
	if browserctl.IsPlaywrightToolCall(serverName, toolName) {
		if !isError && !claudeStructuredToolResultIsError(content) {
			if pageURL := extractPageURLFromText(flattenClaudeToolResultContent(content)); pageURL != "" {
				s.currentBrowserPageURL = pageURL
			}
			if s.playwrightPolicy.Normalize().ManagementMode == browserctl.ManagementModeManaged &&
				strings.TrimSpace(s.managedBrowserSessionKey) != "" &&
				!strings.EqualFold(toolName, "browser_install") {
				s.managedBrowserOpen = !strings.EqualFold(toolName, "browser_close")
			}
			if strings.EqualFold(toolName, "browser_close") {
				s.currentBrowserPageURL = ""
				s.clearClaudeBrowserHandoffLocked()
			}
		}
		return
	}
	if serverName != "lcr_runtime" || toolName != "request_browser_attention" {
		return
	}
	if isError || claudeStructuredToolResultIsError(content) ||
		s.playwrightPolicy.Normalize().ManagementMode != browserctl.ManagementModeManaged ||
		strings.TrimSpace(s.managedBrowserSessionKey) == "" {
		return
	}

	s.browserHandoffPending = true
	s.managedBrowserOpen = true
	s.browserHandoffAt = time.Now()
	s.browserAttentionMessage = claudeBrowserAttentionMessage(call.Input)
	s.setClaudeBrowserHandoffWaitingLocked()
	s.lastSystemNotice = "Claude Code requested browser input"
	s.updateStatusLocked()
}

func claudeToolInputPageURL(input json.RawMessage) string {
	var payload struct {
		URL     string `json:"url"`
		PageURL string `json:"pageURL"`
	}
	if err := json.Unmarshal(input, &payload); err != nil {
		return ""
	}
	return firstNonEmptyTrimmed(payload.URL, payload.PageURL)
}

func claudeBrowserAttentionMessage(input json.RawMessage) string {
	var payload struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(input, &payload); err == nil {
		if message := strings.TrimSpace(payload.Message); message != "" {
			return message
		}
	}
	return "Complete the requested step in the managed browser."
}

func claudeStructuredToolResultIsError(content any) bool {
	text := strings.TrimSpace(flattenClaudeToolResultContent(content))
	if text == "" || !json.Valid([]byte(text)) {
		return false
	}
	var payload struct {
		Success *bool `json:"success"`
		IsError bool  `json:"isError"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		return false
	}
	return payload.IsError || (payload.Success != nil && !*payload.Success)
}

func (s *claudeCodeSession) setClaudeBrowserHandoffWaitingLocked() {
	activity := browserctl.DefaultSessionActivity(s.playwrightPolicy)
	activity.State = browserctl.SessionActivityStateWaitingForUser
	activity.ServerName = "playwright"
	activity.ToolName = "browser_handoff"
	activity.AttentionMessage = s.browserAttentionMessage
	activity.LastEventAt = s.browserHandoffAt
	s.browserActivity = activity.Normalize()
}

func (s *claudeCodeSession) setClaudeBrowserActivityIdleLocked() {
	if s.browserHandoffPending {
		s.setClaudeBrowserHandoffWaitingLocked()
		return
	}
	activity := browserctl.DefaultSessionActivity(s.playwrightPolicy)
	activity.LastEventAt = s.browserActivity.Normalize().LastEventAt
	s.browserActivity = activity.Normalize()
}

func (s *claudeCodeSession) clearClaudeBrowserHandoffLocked() {
	if !s.browserHandoffPending {
		return
	}
	s.browserHandoffPending = false
	s.browserHandoffAt = time.Time{}
	s.browserAttentionMessage = ""
	s.setClaudeBrowserActivityIdleLocked()
	s.updateStatusLocked()
}

func (s *claudeCodeSession) appendEntryLocked(entry TranscriptEntry) {
	s.invalidateTranscriptCacheLocked()
	s.entries = append(s.entries, entry)
}

func (s *claudeCodeSession) appendSystemNoticeLocked(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	s.lastSystemNotice = text
	s.appendEntryLocked(TranscriptEntry{
		Kind: TranscriptSystem,
		Text: text,
	})
	s.updateStatusLocked()
}

func (s *claudeCodeSession) appendSystemErrorLocked(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	s.lastError = text
	s.appendEntryLocked(TranscriptEntry{
		Kind: TranscriptError,
		Text: text,
	})
	s.status = "Claude Code error"
}

func (s *claudeCodeSession) touchLocked() {
	s.lastActivityAt = time.Now()
}

func (s *claudeCodeSession) observeClaudeBackgroundTaskEventsLocked(line string, fallback time.Time) bool {
	if s.backgroundTasks == nil {
		s.backgroundTasks = make(map[string]BackgroundTaskSnapshot)
	}
	events := expandClaudeOrphanedTaskEvents(s.backgroundTasks, s.backgroundTaskOrder, claudeartifact.ParseAsyncTaskEvents([]byte(line)))
	if s.finishedTaskIDs == nil {
		s.finishedTaskIDs = make(map[string]time.Time)
	}
	filtered := events[:0]
	for _, event := range events {
		if event.NewRun {
			delete(s.finishedTaskIDs, event.TaskID)
		} else if _, finished := s.finishedTaskIDs[event.TaskID]; finished {
			continue
		}
		if claudeartifact.IsTerminalTaskStatus(event.Status) {
			at := event.At
			if at.IsZero() {
				at = fallback
			}
			s.finishedTaskIDs[event.TaskID] = at
		}
		filtered = append(filtered, event)
	}
	return applyClaudeTaskEvents(s.backgroundTasks, &s.backgroundTaskOrder, s.toolCalls, filtered, fallback)
}

func applyClaudeBackgroundTaskEvents(
	tasks map[string]BackgroundTaskSnapshot,
	order *[]string,
	toolCalls map[string]claudeToolCall,
	line string,
	fallback time.Time,
) bool {
	events := expandClaudeOrphanedTaskEvents(tasks, *order, claudeartifact.ParseAsyncTaskEvents([]byte(line)))
	return applyClaudeTaskEvents(tasks, order, toolCalls, events, fallback)
}

// expandClaudeOrphanedTaskEvents replaces an orphan summary with a terminal
// update for each known task it covers, so per-task bookkeeping applies.
func expandClaudeOrphanedTaskEvents(tasks map[string]BackgroundTaskSnapshot, order []string, events []claudeartifact.AsyncTaskEvent) []claudeartifact.AsyncTaskEvent {
	expanded := make([]claudeartifact.AsyncTaskEvent, 0, len(events))
	for _, event := range events {
		if event.Kind != claudeartifact.AsyncTasksOrphaned {
			expanded = append(expanded, event)
			continue
		}
		for _, taskID := range order {
			task, ok := tasks[taskID]
			if !ok || !event.FinishesOrphan(taskID, task.Source) {
				continue
			}
			expanded = append(expanded, claudeartifact.AsyncTaskEvent{
				Kind:    claudeartifact.AsyncTaskUpdated,
				TaskID:  taskID,
				Status:  event.Status,
				Summary: event.Summary,
				At:      event.At,
			})
		}
	}
	return expanded
}

func applyClaudeTaskEvents(tasks map[string]BackgroundTaskSnapshot, order *[]string, toolCalls map[string]claudeToolCall, events []claudeartifact.AsyncTaskEvent, fallback time.Time) bool {
	if len(events) == 0 {
		return false
	}
	changed := false
	for _, event := range events {
		taskID := strings.TrimSpace(event.TaskID)
		if taskID == "" {
			continue
		}
		at := event.At
		if at.IsZero() {
			at = fallback
		}
		switch event.Kind {
		case claudeartifact.AsyncTaskLaunched:
			task, exists := tasks[taskID]
			if !exists {
				task.ID = taskID
				task.StartedAt = at
				*order = append(*order, taskID)
			}
			task.ToolUseID = firstNonEmptyTrimmed(event.ToolUseID, task.ToolUseID)
			task.Source = firstNonEmptyTrimmed(event.Source, task.Source)
			task.Status = firstNonEmptyTrimmed(event.Status, "running")
			task.Summary = firstNonEmptyTrimmed(event.Summary, task.Summary)
			task.UpdatedAt = at
			if call, ok := toolCalls[task.ToolUseID]; ok {
				task.Tool = firstNonEmptyTrimmed(call.Name, task.Tool)
				task.Command = firstNonEmptyTrimmed(call.Command, call.Summary, task.Command)
				task.Description = firstNonEmptyTrimmed(call.Description, task.Description)
			}
			tasks[taskID] = task
			changed = true
		case claudeartifact.AsyncTaskUpdated:
			task, exists := tasks[taskID]
			if claudeartifact.IsTerminalTaskStatus(event.Status) {
				if exists {
					delete(tasks, taskID)
					*order = removeClaudeBackgroundTaskID(*order, taskID)
					changed = true
				}
				continue
			}
			if !exists {
				task.ID = taskID
				task.StartedAt = at
				*order = append(*order, taskID)
			}
			task.Status = firstNonEmptyTrimmed(event.Status, task.Status, "running")
			task.ToolUseID = firstNonEmptyTrimmed(event.ToolUseID, task.ToolUseID)
			task.Source = firstNonEmptyTrimmed(event.Source, task.Source)
			task.OutputPath = firstNonEmptyTrimmed(event.OutputPath, task.OutputPath)
			task.Summary = firstNonEmptyTrimmed(event.Summary, task.Summary)
			task.UpdatedAt = at
			tasks[taskID] = task
			changed = true
		}
	}
	return changed
}

func removeClaudeBackgroundTaskID(order []string, taskID string) []string {
	for i, candidate := range order {
		if candidate == taskID {
			return append(order[:i], order[i+1:]...)
		}
	}
	return order
}

func (s *claudeCodeSession) runningBackgroundTaskCountLocked() int {
	count := 0
	for _, task := range s.backgroundTasks {
		if !strings.EqualFold(strings.TrimSpace(task.Status), "unresolved") {
			count++
		}
	}
	return count
}

func (s *claudeCodeSession) markBackgroundTasksUnresolvedLocked() {
	for taskID, task := range s.backgroundTasks {
		if strings.EqualFold(strings.TrimSpace(task.Status), "unresolved") {
			continue
		}
		task.Status = "unresolved"
		task.UpdatedAt = time.Now()
		s.backgroundTasks[taskID] = task
	}
}

func (s *claudeCodeSession) clearUnresolvedBackgroundTasksLocked() {
	for taskID, task := range s.backgroundTasks {
		if !strings.EqualFold(strings.TrimSpace(task.Status), "unresolved") {
			continue
		}
		delete(s.backgroundTasks, taskID)
		s.backgroundTaskOrder = removeClaudeBackgroundTaskID(s.backgroundTaskOrder, taskID)
	}
	if len(s.backgroundTasks) == 0 {
		s.backgroundTaskOrder = nil
	}
}

func (s *claudeCodeSession) backgroundTaskSnapshotsLocked() []BackgroundTaskSnapshot {
	if len(s.backgroundTasks) == 0 {
		return nil
	}
	tasks := make([]BackgroundTaskSnapshot, 0, len(s.backgroundTasks))
	for _, taskID := range s.backgroundTaskOrder {
		if task, ok := s.backgroundTasks[taskID]; ok {
			tasks = append(tasks, task)
		}
	}
	return tasks
}

// parentAwaitingBackgroundTasksLocked reports a busy span in which Claude has
// finished every submitted turn and only background tasks remain running.
func (s *claudeCodeSession) parentAwaitingBackgroundTasksLocked() bool {
	return s.busy && !s.compacting && !s.externalTurnActive &&
		s.pendingSubmissions == 0 &&
		s.pendingApproval == nil && s.pendingToolInput == nil &&
		(!s.managedStream || s.streamState == "idle") &&
		s.runningBackgroundTaskCountLocked() > 0
}

func formatBackgroundTaskCount(count int) string {
	if count == 1 {
		return "1 background task"
	}
	return fmt.Sprintf("%d background tasks", count)
}

func (s *claudeCodeSession) updateStatusLocked() {
	switch {
	case s.closed:
		s.status = "Claude Code session closed"
	case s.readOnlySubagent && !s.latestTurnStateKnown:
		s.status = "Claude Code subagent · turn state unknown · read-only"
	case s.readOnlySubagent && s.latestTurnCompleted:
		s.status = "Claude Code subagent · completed · read-only"
	case s.readOnlySubagent && s.latestTurnStateKnown && !s.externalTurnActive:
		s.status = "Claude Code subagent · unfinished, no recent activity · read-only"
	case s.readOnlySubagent:
		s.status = "Claude Code subagent · unfinished · read-only"
	case s.externalTurnActive:
		s.status = "Claude Code session active in another terminal"
	case s.compacting:
		s.status = claudeCompactingStatus
	case s.pendingApproval != nil:
		s.status = claudePendingInteractionStatus("Waiting for Claude Code tool approval", len(s.pendingClaudeQueue))
	case s.pendingToolInput != nil:
		s.status = claudePendingInteractionStatus("Claude Code is waiting for your answer", len(s.pendingClaudeQueue))
	case s.interruptPending:
		s.status = claudeInterruptNotice
	case s.browserHandoffPending:
		s.status = "Browser needs attention"
	case s.busy:
		if s.managedStream && s.streamState == "idle" && s.runningBackgroundTaskCountLocked() > 0 {
			s.status = "Claude Code parent idle · " + formatBackgroundTaskCount(s.runningBackgroundTaskCountLocked()) + " outstanding"
		} else if s.pendingSubmissions > 0 || (s.managedStream && s.streamState == "running") {
			s.status = claudeThinkingStatus
		} else if count := s.runningBackgroundTaskCountLocked(); count > 0 {
			s.status = fmt.Sprintf("Claude Code has %s running", formatBackgroundTaskCount(count))
		} else {
			s.status = claudeFinishingStatus
		}
	case s.busyExternal:
		s.status = claudeOpenElsewhereStatus
	case strings.TrimSpace(s.lastError) != "":
		s.status = "Claude Code error"
	case len(s.backgroundTasks) > 0:
		s.status = claudeBackgroundTaskUnresolved
	case s.started:
		s.status = claudeReadyStatus
	default:
		s.status = claudeFreshReadyStatus
	}
}

func claudePendingInteractionStatus(base string, queued int) string {
	if queued <= 0 {
		return base
	}
	if queued == 1 {
		return base + " (1 more request queued)"
	}
	return fmt.Sprintf("%s (%d more requests queued)", base, queued)
}

func (s *claudeCodeSession) notifyAsync() {
	if s.notify != nil {
		s.notify()
	}
}

func (s *claudeCodeSession) closeClosedCh() {
	s.closedOnce.Do(func() {
		agentinstructions.Remove(s.mcpOptions.AppendFile)
		close(s.closedCh)
	})
}

func (s *claudeCodeSession) findLatestSession() (path string, sessionID string, ok bool) {
	projectsDir := filepath.Join(s.claudeHome, "projects")
	encodedPath := claudeartifact.ProjectDirectoryName(s.projectPath)
	projectDir := filepath.Join(projectsDir, encodedPath)

	entries, err := os.ReadDir(projectDir)
	if err != nil {
		return "", "", false
	}

	var bestPath string
	var bestMod time.Time
	var bestID string

	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".jsonl" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if bestPath == "" || info.ModTime().After(bestMod) {
			bestPath = filepath.Join(projectDir, e.Name())
			bestMod = info.ModTime()
			bestID = strings.TrimSuffix(e.Name(), ".jsonl")
		}
	}
	if bestPath == "" {
		return "", "", false
	}
	return bestPath, bestID, true
}

func (s *claudeCodeSession) loadTranscriptLocked() error {
	if strings.TrimSpace(s.sessionFile) == "" {
		return nil
	}
	file, err := os.Open(s.sessionFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && s.cmd == nil && len(s.savedInputs) > 0 {
			// A provider can exit before creating any native transcript. Keep
			// the host copies viewable on cold resume, without claiming that
			// Claude has a resumable conversation or a completed turn.
			s.entries = nil
			s.restoreClaudeSavedInputsLocked()
			s.appendSystemErrorLocked("Claude Code transcript is missing. Saved follow-ups remain available above; copy them into a new session.")
			s.invalidateTranscriptCacheLocked()
			return nil
		}
		return err
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return err
	}
	if stat.Size() == s.lastFileSize && stat.ModTime().Equal(s.lastFileModTime) {
		return nil
	}

	sc := linescan.New(file)

	var entries []TranscriptEntry
	toolCalls := make(map[string]claudeToolCall)
	toolResults := make(map[string]struct{})
	backgroundTasks := make(map[string]BackgroundTaskSnapshot)
	backgroundTaskOrder := []string{}
	var conversationTracker claudeartifact.ConversationTracker
	var turnTracker claudeartifact.TurnTracker
	lastType := ""
	latestReasoningEffort := ""
	latestModel := ""
	var latestUsage *TokenUsageSnapshot
	usageTracker := claudeTokenUsageTracker{}
	sawTokenState := false
	for sc.Scan() {
		line := sc.Text()
		lineEntries, entryType, reasoningEffort, parsedState := parseCCLineEntriesWithInterruptedTools(
			line,
			toolCalls,
			toolResults,
			s.interruptedTools,
			&conversationTracker,
		)
		entries = append(entries, lineEntries...)
		parsedState.turnObservation.AsyncEvents = claudeartifact.ParseAsyncTaskEvents([]byte(line))
		for _, event := range parsedState.turnObservation.AsyncEvents {
			// A later disk launch may belong to a resumed agent in an external
			// process. Only stale launch evidence loses to our terminal receipt.
			if completedAt, ok := s.finishedTaskIDs[event.TaskID]; ok && event.Kind == claudeartifact.AsyncTaskLaunched && event.At.After(completedAt) {
				delete(s.finishedTaskIDs, event.TaskID)
			}
		}
		turnTracker.Observe(parsedState.turnObservation)
		applyClaudeBackgroundTaskEvents(backgroundTasks, &backgroundTaskOrder, toolCalls, line, stat.ModTime())
		if entryType != "" {
			lastType = entryType
		}
		if reasoningEffort != "" {
			latestReasoningEffort = reasoningEffort
		}
		if parsedState.model != "" {
			latestModel = parsedState.model
		}
		if parsedState.usage != nil {
			latestUsage = usageTracker.observe(parsedState.usageID, parsedState.usage.Last, 0)
			sawTokenState = true
		}
		if parsedState.compactBoundary {
			latestUsage = nil
			sawTokenState = true
			if command := s.compactCommand; command != nil {
				command.boundarySeen = true
				command.metadata = parsedState.compactMetadata
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}

	s.entries = entries
	s.restoreClaudeSavedInputsLocked()
	if !s.managedStream || s.cmd == nil {
		for taskID := range s.finishedTaskIDs {
			delete(backgroundTasks, taskID)
			backgroundTaskOrder = removeClaudeBackgroundTaskID(backgroundTaskOrder, taskID)
		}
		s.backgroundTasks = backgroundTasks
		s.backgroundTaskOrder = backgroundTaskOrder
	}
	if latestReasoningEffort != "" {
		s.reasoningEffort = latestReasoningEffort
	}
	if latestModel != "" {
		s.model = latestModel
		// A resumed session with no explicit choice stays on what it ran.
		if !s.modelChoiceSet {
			s.modelChoice = latestModel
		}
	}
	if sawTokenState {
		s.tokenUsage = cloneTokenUsageSnapshot(latestUsage)
		if s.tokenUsage != nil {
			s.tokenUsage.ModelContextWindow = s.modelContextWindow
		}
	}
	s.tokenUsageTracker = usageTracker
	s.invalidateTranscriptCacheLocked()
	s.lastFileSize = stat.Size()
	s.lastFileModTime = stat.ModTime()
	turnState := turnTracker.State()
	s.latestTurnStartedAt = turnState.StartedAt
	s.latestTurnStateAt = turnState.UpdatedAt
	s.latestTurnStateKnown = turnState.Known
	s.latestTurnCompleted = turnState.Completed
	s.latestTurnVerified = turnState.Verified

	if turnState.Known {
		s.busyExternal = !turnState.Completed
		s.externalTurnActive = !turnState.Completed
	} else {
		switch lastType {
		case "assistant", "progress":
			s.busyExternal = true
			s.externalTurnActive = true
		default:
			s.busyExternal = false
			s.externalTurnActive = false
		}
	}

	if len(entries) > 0 {
		s.lastActivityAt = stat.ModTime()
	}
	return nil
}

// Claude's stream-json output can arrive before its on-disk transcript is
// materialized. Keep that live transcript usable during the short gap, while
// still surfacing a missing or unreadable persisted transcript on cold resume.
func (s *claudeCodeSession) canUseStreamedTranscriptLocked(err error) bool {
	return errors.Is(err, os.ErrNotExist) &&
		s.lastFileSize == 0 &&
		len(s.entries) > 0
}

func (s *claudeCodeSession) refreshActiveLocked() {
	if s.readOnlySubagent {
		s.refreshSubagentActivityLocked(time.Now())
		return
	}
	if strings.TrimSpace(s.sessionID) == "" {
		s.busyExternal = false
		s.externalTurnActive = false
		if !s.busy {
			s.busySince = time.Time{}
		}
		return
	}
	sessionsDir := filepath.Join(s.claudeHome, "sessions")
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		return
	}
	external := false
	turnActive := false
	activeStartedAt := time.Time{}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(sessionsDir, e.Name()))
		if err != nil {
			continue
		}
		var pidSession claudeActivePIDSession
		if err := json.Unmarshal(data, &pidSession); err != nil {
			continue
		}
		if pidSession.SessionID != s.sessionID {
			continue
		}
		if pidSession.PID > 0 && pidSession.PID == s.runningPID {
			continue
		}
		if pidSession.PID > 0 && syscall.Kill(pidSession.PID, 0) == nil {
			external = true
			if !claudePIDSessionTurnActive(pidSession.Status) {
				continue
			}
			turnActive = true
			startedAt := claudePIDSessionTurnStartedAt(pidSession)
			if activeStartedAt.IsZero() || (!startedAt.IsZero() && startedAt.Before(activeStartedAt)) {
				activeStartedAt = startedAt
			}
		}
	}
	s.busyExternal = external
	s.externalTurnActive = turnActive
	switch {
	case turnActive && !activeStartedAt.IsZero():
		s.busySince = activeStartedAt
	case !turnActive && !s.busy:
		s.busySince = time.Time{}
	}
}

func claudePIDSessionTurnActive(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case claudePIDStatusIdle:
		return false
	case claudePIDStatusBusy, claudePIDStatusShell:
		return true
	default:
		// Older Claude Code versions did not publish structured status. Preserve
		// the live-PID fallback for those versions and unknown future states.
		return true
	}
}

func claudePIDSessionTurnStartedAt(session claudeActivePIDSession) time.Time {
	if session.StatusUpdatedAt > 0 && strings.TrimSpace(session.Status) != "" {
		return time.UnixMilli(session.StatusUpdatedAt)
	}
	if session.StartedAt > 0 {
		return time.UnixMilli(session.StartedAt)
	}
	return time.Time{}
}

func startClaudeTurnWithMCP(ctx context.Context, projectPath, resumeID, model, reasoning, permissionMode string, policy browserctl.Policy, mcp claudeMCPOptions, safetySettings string, managedStream bool) (*exec.Cmd, io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	if strings.TrimSpace(safetySettings) == "" {
		return nil, nil, nil, nil, fmt.Errorf("Claude Code safety-hook settings are required")
	}
	args := claudeTurnArgsWithMCP(resumeID, model, reasoning, permissionMode, mcp, safetySettings)
	if managedStream {
		args = append(args, "--replay-user-messages")
	}

	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Dir = projectPath
	configureAppServerCommand(cmd)
	applyPlaywrightPolicyEnvironment(cmd, ProviderClaudeCode, policy)
	applyEmbeddedClaudeProcessEnvironment(cmd, managedStream)
	if err := applyClaudeSubscriptionToken(cmd); err != nil {
		return nil, nil, nil, nil, err
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	stdout, stdoutWriter, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return nil, nil, nil, nil, err
	}
	stderr, stderrWriter, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stdoutWriter.Close()
		return nil, nil, nil, nil, err
	}
	cmd.Stdout = stdoutWriter
	cmd.Stderr = stderrWriter
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stdoutWriter.Close()
		_ = stderr.Close()
		_ = stderrWriter.Close()
		return nil, nil, nil, nil, err
	}
	_ = stdoutWriter.Close()
	_ = stderrWriter.Close()

	return cmd, stdin, stdout, stderr, nil
}

func applyEmbeddedClaudeProcessEnvironment(cmd *exec.Cmd, managedStream bool) {
	if cmd == nil {
		return
	}
	base := cmd.Env
	if base == nil {
		base = os.Environ()
	}
	if managedStream {
		base = withEnvOverride(base, claudeDisableBackgroundTasksEnv, "0")
		base = withEnvOverride(base, "CLAUDE_CODE_FORK_SUBAGENT", "1")
		cmd.Env = withEnvOverride(base, "CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS", "1")
	} else {
		cmd.Env = withEnvOverride(base, claudeDisableBackgroundTasksEnv, "1")
	}
}

func claudeTurnArgs(resumeID, model, reasoning, permissionMode string) []string {
	args := []string{
		"-p",
		"--verbose",
		"--input-format=stream-json",
		"--output-format=stream-json",
		"--permission-mode", permissionMode,
	}
	if strings.TrimSpace(resumeID) != "" {
		args = append(args, "--resume", strings.TrimSpace(resumeID))
	}
	if model = concreteClaudeModel(model); model != "" {
		args = append(args, "--model", model)
	}
	if strings.TrimSpace(reasoning) != "" {
		args = append(args, "--effort", strings.TrimSpace(reasoning))
	}
	return args
}

func buildClaudeStreamInput(input Submission) (string, error) {
	return buildClaudeStreamInputWithID(input, "")
}

func buildClaudeStreamInputWithID(input Submission, messageID string) (string, error) {
	input = normalizeSubmission(input)
	content := make([]map[string]any, 0, 1+len(input.Attachments))
	if input.Text != "" {
		content = append(content, map[string]any{
			"type": "text",
			"text": input.Text,
		})
	}
	for _, attachment := range input.Attachments {
		if attachment.Kind != AttachmentLocalImage {
			return "", fmt.Errorf("unsupported Claude Code attachment kind %q", attachment.Kind)
		}
		path := strings.TrimSpace(attachment.Path)
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read image attachment %q: %w", path, err)
		}
		mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(http.DetectContentType(data), ";", 2)[0]))
		switch mediaType {
		case "image/jpeg", "image/png", "image/gif", "image/webp":
		default:
			return "", fmt.Errorf("unsupported Claude Code image type %q for %q", mediaType, path)
		}
		content = append(content, map[string]any{
			"type": "image",
			"source": map[string]any{
				"type":       "base64",
				"media_type": mediaType,
				"data":       base64.StdEncoding.EncodeToString(data),
			},
		})
	}
	if len(content) == 0 {
		return "", fmt.Errorf("Claude Code prompt required")
	}
	payload := map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": content,
		},
	}
	if messageID != "" {
		payload["uuid"] = messageID
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func claudeSessionFilePath(claudeHome, projectPath, sessionID string) string {
	if strings.TrimSpace(sessionID) == "" {
		return ""
	}
	return filepath.Join(claudeHome, "projects", claudeartifact.ProjectDirectoryName(projectPath), sessionID+".jsonl")
}

func (s *claudeCodeSession) effectivePermissionModeLocked() claudecli.PermissionMode {
	if s.permissionMode != "" {
		return s.permissionMode
	}
	if s.requestedPermissionMode != "" {
		return s.requestedPermissionMode
	}
	return claudecli.DefaultPermissionMode()
}

func claudePermissionMode(requested claudecli.PermissionMode, approvalRouting bool) (mode claudecli.PermissionMode, notice string) {
	requested, err := claudecli.ParsePermissionMode(string(requested))
	if err != nil {
		requested = claudecli.DefaultPermissionMode()
	}
	switch requested {
	case claudecli.PermissionModeAuto:
		if approvalRouting {
			return requested, claudeAutoModeNotice
		}
		return requested, claudeAutoApprovalUnavailableNotice
	case claudecli.PermissionModeBypassPermissions:
		return requested, claudeBypassPermissionsNotice
	case claudecli.PermissionModeAcceptEdits:
		if approvalRouting {
			return requested, claudeAcceptEditsModeNotice
		}
		return requested, claudeAcceptEditsUnavailableNotice
	case claudecli.PermissionModeManual:
		if approvalRouting {
			return requested, claudeManualModeNotice
		}
		return claudecli.PermissionModeDontAsk, claudeManualApprovalUnavailableNotice
	case claudecli.PermissionModeDontAsk:
		return requested, claudeDontAskModeNotice
	case claudecli.PermissionModePlan:
		if approvalRouting {
			return requested, claudePlanModeNotice
		}
		return requested, claudePlanApprovalUnavailableNotice
	default:
		if approvalRouting {
			return claudecli.PermissionModeAuto, claudeAutoModeNotice
		}
		return claudecli.PermissionModeAuto, claudeAutoApprovalUnavailableNotice
	}
}

func summarizeClaudeToolUse(name string, input json.RawMessage) (summary string, command string) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(input, &fields); err != nil {
		return "", ""
	}
	switch name {
	case "Read", "Edit", "Write":
		return ccExtractString(fields, "file_path"), ""
	case "NotebookEdit":
		return ccExtractString(fields, "notebook_path"), ""
	case "Bash":
		command = ccExtractString(fields, "command")
		if len(command) > 120 {
			return command[:120] + "...", command
		}
		return command, command
	case "Glob", "Grep":
		return ccExtractString(fields, "pattern"), ""
	case "Agent", "Task":
		return ccExtractString(fields, "description"), ""
	case "AskUserQuestion":
		return ccExtractString(fields, "question"), ""
	default:
		return "", ""
	}
}

// claudeToolDescription reads the short label Claude writes for Bash, Agent,
// and similar tools; it names background work better than its raw command.
func claudeToolDescription(input json.RawMessage) string {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(input, &fields); err != nil {
		return ""
	}
	return strings.TrimSpace(ccExtractString(fields, "description"))
}

func claudeFileToolPath(name string, input json.RawMessage) string {
	pathKey := ""
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "read", "edit", "write":
		pathKey = "file_path"
	case "notebookedit":
		pathKey = "notebook_path"
	default:
		return ""
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(input, &fields); err != nil {
		return ""
	}
	return strings.TrimSpace(ccExtractString(fields, pathKey))
}

func flattenClaudeToolResultContent(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			part := strings.TrimSpace(flattenClaudeToolResultContent(item))
			if part != "" {
				parts = append(parts, part)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		if text, ok := v["text"].(string); ok && strings.TrimSpace(text) != "" {
			return text
		}
		if file, ok := v["file"].(map[string]any); ok {
			if text, ok := file["content"].(string); ok && strings.TrimSpace(text) != "" {
				return text
			}
		}
	}
	return ""
}

func firstNonEmptyTrimmed(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

// Claude Code uses <synthetic> as message.model for locally generated
// assistant records such as usage-limit and model-access errors. It is a
// protocol placeholder, not a model name accepted by the --model flag.
func concreteClaudeModel(model string) string {
	model = strings.TrimSpace(model)
	if model == claudeSyntheticModelPlaceholder {
		return ""
	}
	return model
}

func parseCCLineEntries(
	line string,
	toolCalls map[string]claudeToolCall,
	toolResults map[string]struct{},
	conversationTracker *claudeartifact.ConversationTracker,
) ([]TranscriptEntry, string, string, claudeParsedLineState) {
	return parseCCLineEntriesWithInterruptedTools(line, toolCalls, toolResults, nil, conversationTracker)
}

func parseCCLineEntriesWithInterruptedTools(
	line string,
	toolCalls map[string]claudeToolCall,
	toolResults map[string]struct{},
	interruptedTools map[string]struct{},
	conversationTracker *claudeartifact.ConversationTracker,
) ([]TranscriptEntry, string, string, claudeParsedLineState) {
	var raw struct {
		Type              string                `json:"type"`
		Subtype           string                `json:"subtype"`
		Timestamp         string                `json:"timestamp"`
		IsMeta            bool                  `json:"isMeta"`
		IsCompactSummary  bool                  `json:"isCompactSummary"`
		UUID              string                `json:"uuid"`
		ParentUUID        string                `json:"parentUuid"`
		PromptSource      string                `json:"promptSource"`
		Effort            string                `json:"effort"`
		Model             string                `json:"model"`
		Error             string                `json:"error"`
		IsAPIErrorMessage bool                  `json:"isApiErrorMessage"`
		CompactMetadata   claudeCompactMetadata `json:"compact_metadata"`
		CompactMetadataV2 claudeCompactMetadata `json:"compactMetadata"`
		Origin            struct {
			Kind string `json:"kind"`
		} `json:"origin"`
		Attachment struct {
			Type        string          `json:"type"`
			Prompt      json.RawMessage `json:"prompt"`
			CommandMode string          `json:"commandMode"`
			SourceUUID  string          `json:"source_uuid"`
			Origin      struct {
				Kind string `json:"kind"`
			} `json:"origin"`
		} `json:"attachment"`
		Message struct {
			ID         string           `json:"id"`
			Role       string           `json:"role"`
			Content    json.RawMessage  `json:"content"`
			Model      string           `json:"model"`
			Usage      claudeTokenUsage `json:"usage"`
			StopReason string           `json:"stop_reason"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return nil, "", "", claudeParsedLineState{}
	}
	reasoningEffort := strings.TrimSpace(raw.Effort)
	state := claudeParsedLineState{
		model: concreteClaudeModel(firstNonEmptyTrimmed(raw.Message.Model, raw.Model)),
		turnObservation: claudeartifact.TurnObservation{
			Type:                raw.Type,
			Subtype:             raw.Subtype,
			AssistantStopReason: raw.Message.StopReason,
		},
	}
	if raw.Timestamp != "" {
		state.turnObservation.At, _ = time.Parse(time.RFC3339Nano, raw.Timestamp)
	}
	if raw.Type == "assistant" {
		state.usage = claudeTokenUsageSnapshot(raw.Message.Usage, 0)
		state.usageID = firstNonEmptyTrimmed(raw.Message.ID, raw.UUID)
	}
	if raw.Type == "system" && raw.Subtype == "compact_boundary" {
		state.compactBoundary = true
		state.compactMetadata = raw.CompactMetadata
		if state.compactMetadata.PreTokens == 0 && strings.TrimSpace(state.compactMetadata.Trigger) == "" {
			state.compactMetadata = raw.CompactMetadataV2
		}
	}
	includeUserText := true
	if conversationTracker != nil {
		includeUserText = conversationTracker.Observe(claudeartifact.TranscriptEntry{
			Type:             raw.Type,
			UUID:             raw.UUID,
			ParentUUID:       raw.ParentUUID,
			IsMeta:           raw.IsMeta,
			IsCompactSummary: raw.IsCompactSummary,
			PromptSource:     raw.PromptSource,
			OriginKind:       raw.Origin.Kind,
		})
	}
	state.turnObservation.ConversationalUser = includeUserText

	if raw.IsMeta || raw.IsCompactSummary {
		return nil, raw.Type, reasoningEffort, state
	}

	switch raw.Type {
	case "user":
		return extractCCUserEntries(raw.Message.Content, raw.UUID, includeUserText, toolCalls, toolResults, interruptedTools), raw.Type, reasoningEffort, state

	case "assistant":
		entries := extractCCAssistantEntries(raw.Message.Content, raw.UUID, toolCalls)
		if raw.IsAPIErrorMessage {
			entries = classifyClaudeAPIErrorEntries(entries, raw.Error)
		}
		return entries, raw.Type, reasoningEffort, state

	case "attachment":
		return extractCCQueuedPromptEntries(firstNonEmptyTrimmed(raw.Attachment.SourceUUID, raw.UUID), raw.Attachment.Type, raw.Attachment.CommandMode, raw.Attachment.Origin.Kind, raw.Attachment.Prompt), raw.Type, reasoningEffort, state

	case "progress":
		return nil, raw.Type, reasoningEffort, state
	case "system":
		if state.compactBoundary {
			return []TranscriptEntry{{
				Kind: TranscriptSystem,
				Text: claudeCompactionNotice(state.compactMetadata),
			}}, raw.Type, reasoningEffort, state
		}
		return nil, raw.Type, reasoningEffort, state
	default:
		return nil, raw.Type, reasoningEffort, state
	}
}

func classifyClaudeAPIErrorEntries(entries []TranscriptEntry, code string) []TranscriptEntry {
	// server_error also covers local failures such as OAuth refresh contention.
	// Preserve the provider's explanation and recovery advice for every error;
	// the structured API-error flag identifies failures without guessing at prose.
	for i := range entries {
		if entries[i].Kind != TranscriptAgent {
			continue
		}
		entries[i].Kind = TranscriptError
		entries[i].DisplayText = claudeAPIErrorDisplayText(code, entries[i].Text)
	}
	return entries
}

func latestClaudeTranscriptError(entries []TranscriptEntry) string {
	for i := len(entries) - 1; i >= 0; i-- {
		switch entries[i].Kind {
		case TranscriptUser, TranscriptAgent:
			// Never attribute an earlier turn's failure (or a recovered failure)
			// to the process that just exited.
			return ""
		case TranscriptError:
			if text := strings.TrimSpace(entries[i].Text); text != "" {
				return text
			}
		}
	}
	return ""
}

type claudeParsedLineState struct {
	model           string
	usage           *TokenUsageSnapshot
	usageID         string
	compactBoundary bool
	compactMetadata claudeCompactMetadata
	turnObservation claudeartifact.TurnObservation
}

func extractCCTextContent(content json.RawMessage) string {
	if len(content) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(content, &s); err == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(content, &blocks); err != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func extractCCAssistantEntries(content json.RawMessage, itemID string, toolCalls map[string]claudeToolCall) []TranscriptEntry {
	if len(content) == 0 {
		return nil
	}
	var blocks []struct {
		ID       string          `json:"id"`
		Type     string          `json:"type"`
		Text     string          `json:"text"`
		Thinking string          `json:"thinking"`
		Name     string          `json:"name"`
		Input    json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(content, &blocks); err != nil {
		return nil
	}
	entries := make([]TranscriptEntry, 0, len(blocks))
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if text := strings.TrimSpace(b.Text); text != "" {
				entries = append(entries, TranscriptEntry{
					ItemID: itemID,
					Kind:   TranscriptAgent,
					Text:   text,
				})
			}
		case "thinking":
			if thinking := strings.TrimSpace(b.Thinking); thinking != "" {
				entries = append(entries, TranscriptEntry{
					ItemID: itemID,
					Kind:   TranscriptReasoning,
					Text:   thinking,
				})
			}
		case "tool_use":
			summary, command := summarizeClaudeToolUse(b.Name, b.Input)
			toolPath := claudeFileToolPath(b.Name, b.Input)
			text := b.Name
			if summary != "" {
				text = b.Name + ": " + summary
			}
			entries = append(entries, TranscriptEntry{
				ItemID:   itemID,
				Kind:     TranscriptTool,
				Text:     text,
				ToolName: strings.TrimSpace(b.Name),
				ToolPath: toolPath,
			})
			if b.ID != "" && toolCalls != nil {
				toolCalls[b.ID] = claudeToolCall{
					Name:    b.Name,
					Summary: summary,
					Command: command,

					Description: claudeToolDescription(b.Input),
				}
			}
		}
	}
	return entries
}

// extractCCQueuedPromptEntries restores prompts the operator submitted while a
// turn was running. Claude Code absorbs those into the live turn and records
// them only as a queued_command attachment, never as a user event. Task
// notifications and peer messages use the same attachment with another
// commandMode or origin and are not operator input.
func extractCCQueuedPromptEntries(itemID, attachmentType, commandMode, originKind string, prompt json.RawMessage) []TranscriptEntry {
	if attachmentType != "queued_command" || commandMode != "prompt" {
		return nil
	}
	if originKind = strings.TrimSpace(originKind); originKind != "" && !strings.EqualFold(originKind, "human") {
		return nil
	}
	text := extractCCTextContent(prompt)
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return []TranscriptEntry{{ItemID: itemID, Kind: TranscriptUser, Text: text}}
}

func extractCCUserEntries(
	content json.RawMessage,
	itemID string,
	includeText bool,
	toolCalls map[string]claudeToolCall,
	toolResults map[string]struct{},
	interruptedTools map[string]struct{},
) []TranscriptEntry {
	if len(content) == 0 {
		return nil
	}
	entries := make([]TranscriptEntry, 0, 2)
	if includeText {
		text := extractCCTextContent(content)
		if strings.TrimSpace(text) != "" {
			entries = append(entries, TranscriptEntry{
				ItemID: itemID,
				Kind:   TranscriptUser,
				Text:   text,
			})
		}
	}

	var blocks []struct {
		Type      string          `json:"type"`
		Content   json.RawMessage `json:"content"`
		ToolUseID string          `json:"tool_use_id"`
		IsError   bool            `json:"is_error"`
	}
	if err := json.Unmarshal(content, &blocks); err != nil {
		return entries
	}
	for _, block := range blocks {
		if block.Type != "tool_result" {
			continue
		}
		toolUseID := strings.TrimSpace(block.ToolUseID)
		if toolUseID == "" {
			continue
		}
		if _, ok := toolResults[toolUseID]; ok {
			continue
		}
		if toolResults != nil {
			toolResults[toolUseID] = struct{}{}
		}
		call := toolCalls[toolUseID]
		if !strings.EqualFold(call.Name, "Bash") {
			continue
		}
		result := flattenClaudeToolResultRaw(block.Content)
		failed := block.IsError
		if _, interrupted := interruptedTools[toolUseID]; interrupted && block.IsError {
			result = claudeInterruptedCommandResult
			failed = false
		} else if result == "" {
			result = "[command completed]"
		}
		command := strings.TrimSpace(call.Command)
		if command == "" {
			command = strings.TrimSpace(call.Summary)
		}
		if command != "" {
			result = "$ " + command + "\n" + result
		}
		entries = append(entries, TranscriptEntry{
			ItemID:      toolUseID,
			Kind:        TranscriptCommand,
			Text:        result,
			CommandText: command,
			Failed:      failed,
		})
	}
	return entries
}

func flattenClaudeToolResultRaw(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var content any
	if err := json.Unmarshal(raw, &content); err != nil {
		return ""
	}
	return strings.TrimSpace(flattenClaudeToolResultContent(content))
}

func ccExtractString(fields map[string]json.RawMessage, key string) string {
	raw, ok := fields[key]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}
