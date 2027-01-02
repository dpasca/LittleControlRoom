package codexapp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"lcroom/internal/browserctl"
	"lcroom/internal/claudeartifact"
	"lcroom/internal/claudecli"
	"lcroom/internal/claudestyle"
	"lcroom/internal/codexcli"
	"lcroom/internal/keyedmutex"
	"lcroom/internal/model"
	"lcroom/internal/projectrun"
	"lcroom/internal/todocapture"
)

type TranscriptKind string

const (
	TranscriptUser       TranscriptKind = "user"
	TranscriptAgent      TranscriptKind = "agent"
	TranscriptSystem     TranscriptKind = "system"
	TranscriptStatus     TranscriptKind = "status"
	TranscriptError      TranscriptKind = "error"
	TranscriptPlan       TranscriptKind = "plan"
	TranscriptReasoning  TranscriptKind = "reasoning"
	TranscriptCommand    TranscriptKind = "command"
	TranscriptFileChange TranscriptKind = "file_change"
	TranscriptTool       TranscriptKind = "tool"
	TranscriptOther      TranscriptKind = "other"
)

type Provider string

const (
	ProviderCodex      Provider = "codex"
	ProviderOpenCode   Provider = "opencode"
	ProviderClaudeCode Provider = "claude_code"
	ProviderLCAgent    Provider = "lcagent"
)

func (p Provider) Normalized() Provider {
	switch strings.ToLower(strings.TrimSpace(string(p))) {
	case "", string(ProviderCodex):
		return ProviderCodex
	case string(ProviderOpenCode), "open-code":
		return ProviderOpenCode
	case string(ProviderClaudeCode), "claude-code", "claude":
		return ProviderClaudeCode
	case string(ProviderLCAgent), "lc-agent", "lc_agent":
		return ProviderLCAgent
	default:
		return ""
	}
}

func (p Provider) Label() string {
	switch p.Normalized() {
	case ProviderOpenCode:
		return "OpenCode"
	case ProviderClaudeCode:
		return "Claude Code"
	case ProviderLCAgent:
		return "LCAgent"
	default:
		return "Codex"
	}
}

func (p Provider) SourceTag() string {
	switch p.Normalized() {
	case ProviderOpenCode:
		return "OC"
	case ProviderClaudeCode:
		return "CC"
	case ProviderLCAgent:
		return "LA"
	default:
		return "CX"
	}
}

// ModelNamesEquivalent reports whether two model names identify the same
// effective model for a provider. Provider aliases are handled without
// treating distinct concrete model versions as interchangeable.
func ModelNamesEquivalent(provider Provider, left, right string) bool {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if left == "" || right == "" {
		return false
	}
	if strings.EqualFold(left, right) {
		return true
	}
	if provider.Normalized() == ProviderClaudeCode {
		return claudeModelNamesEquivalent(left, right)
	}
	return false
}

// ModelDisplayName returns the user-facing name for a provider model ID.
// Claude models read like "Opus 5.5 (1M)", with aliases showing the version
// the latest Claude Code catalog resolves them to. Other providers keep IDs.
func ModelDisplayName(provider Provider, model string) string {
	model = strings.TrimSpace(model)
	if model == "" || provider.Normalized() != ProviderClaudeCode {
		return model
	}
	return claudeCatalogModelDisplayName(model)
}

type TranscriptEntry struct {
	ItemID         string
	TurnID         string
	Kind           TranscriptKind
	Text           string
	DisplayText    string // optional; if set, used for rendering instead of Text
	ToolName       string // optional structured tool name supplied by the provider
	ToolPath       string // optional structured local path supplied to a file tool
	CommandText    string // optional command input, kept separate from its rendered result
	Failed         bool   // optional; the provider reported this command as failed
	GeneratedImage *GeneratedImageArtifact
	Activity       model.EngineerActivity
}

type GeneratedImageArtifact struct {
	ID          string
	Path        string
	SourcePath  string
	Width       int
	Height      int
	ByteSize    int64
	PreviewData []byte
}

type SessionPhase string

const (
	SessionPhaseIdle        SessionPhase = "idle"
	SessionPhaseRunning     SessionPhase = "running"
	SessionPhaseFinishing   SessionPhase = "finishing"
	SessionPhaseReconciling SessionPhase = "reconciling"
	SessionPhaseStalled     SessionPhase = "stalled"
	SessionPhaseExternal    SessionPhase = "external"
	SessionPhaseClosed      SessionPhase = "closed"
)

type AttachmentKind string

const (
	AttachmentLocalImage AttachmentKind = "local_image"
)

type Attachment struct {
	Kind AttachmentKind
	Path string
}

func (a Attachment) DisplayLabel() string {
	return attachmentDisplayLabel(a.Path)
}

func attachmentDisplayLabel(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return "attachment"
	}
	parts := strings.Split(path, "/")
	if len(parts) == 0 {
		return path
	}
	base := parts[len(parts)-1]
	if base == "" {
		return "attachment"
	}
	if strings.HasPrefix(base, "lcroom-codex-clipboard-") {
		return "clipboard image"
	}
	return base
}

type Submission struct {
	// Set only after the mailbox proves the original Claude parent is idle.
	backgroundOwnerThread string
	ActiveWorkerKey       string `json:"-"` // Strict input to an existing worker. Never start or resume a turn.
	// TurnAdmission is a host-only override for a direct operator message.
	// Automated submissions use the session's ordinary repository admission.
	TurnAdmission        func() (func(), error)                                                `json:"-"`
	ExpectedControlInput *ControlInputState                                                    `json:"-"`
	RequireIdle          bool                                                                  `json:"-"`
	BeforeStart          func() error                                                          `json:"-"`
	RecordActivity       func(context.Context, string, string) (model.EngineerActivity, error) `json:"-"`

	EngineerDispatchMessageID string `json:"-"`
	Text                      string
	DisplayText               string // optional; if set, used for transcript display instead of Text
	Attachments               []Attachment
}

// TranscriptDisplayText returns the display-friendly transcript text, using
// DisplayText when the UI needs to keep model-only context out of the echo or
// bound unusually large visible input.
func (s Submission) TranscriptDisplayText() string {
	parts := []string{}
	text := strings.TrimSpace(s.DisplayText)
	if text == "" {
		text = strings.TrimSpace(s.Text)
	}
	if text != "" {
		parts = append(parts, text)
	}
	for _, attachment := range s.Attachments {
		switch attachment.Kind {
		case AttachmentLocalImage:
			parts = append(parts, "[attached image] "+attachment.DisplayLabel())
		default:
			parts = append(parts, "[attachment] "+attachment.DisplayLabel())
		}
	}
	return strings.Join(parts, "\n")
}

func (s Submission) Empty() bool {
	if strings.TrimSpace(s.Text) != "" {
		return false
	}
	for _, attachment := range s.Attachments {
		if strings.TrimSpace(attachment.Path) != "" {
			return false
		}
	}
	return true
}

func (s Submission) TranscriptText() string {
	parts := []string{}
	if text := strings.TrimSpace(s.Text); text != "" {
		parts = append(parts, text)
	}
	for _, attachment := range s.Attachments {
		switch attachment.Kind {
		case AttachmentLocalImage:
			parts = append(parts, "[attached image] "+attachment.DisplayLabel())
		default:
			parts = append(parts, "[attachment] "+attachment.DisplayLabel())
		}
	}
	return strings.Join(parts, "\n")
}

type ApprovalKind string

const (
	ApprovalCommandExecution ApprovalKind = "command"
	ApprovalFileChange       ApprovalKind = "file_change"
	ApprovalToolUse          ApprovalKind = "tool_use"
)

type ApprovalDecision string

const (
	DecisionAccept           ApprovalDecision = "accept"
	DecisionAcceptForSession ApprovalDecision = "acceptForSession"
	DecisionDecline          ApprovalDecision = "decline"
	DecisionCancel           ApprovalDecision = "cancel"
)

type ApprovalRequest struct {
	ID          string
	Kind        ApprovalKind
	ThreadID    string
	TurnID      string
	ItemID      string
	Command     string
	CWD         string
	Reason      string
	Scope       string
	GrantRoot   string
	ToolName    string
	ToolSummary string
	OnceOnly    bool
}

func (r ApprovalRequest) AllowsDecision(decision ApprovalDecision) bool {
	switch decision {
	case DecisionAcceptForSession:
		return r.Kind == ApprovalCommandExecution && !r.OnceOnly
	default:
		return true
	}
}

func (r ApprovalRequest) Summary() string {
	switch r.Kind {
	case ApprovalFileChange:
		if r.GrantRoot != "" {
			if r.OnceOnly {
				return "File change approval: " + r.GrantRoot
			}
			return "File changes want write access under " + r.GrantRoot
		}
		if r.Reason != "" {
			return "File changes need approval: " + r.Reason
		}
		return "File changes need approval"
	case ApprovalToolUse:
		toolName := strings.TrimSpace(r.ToolName)
		if toolName == "" {
			toolName = "Tool"
		}
		if summary := strings.TrimSpace(r.ToolSummary); summary != "" {
			return "Tool approval: " + toolName + ": " + summary
		}
		if reason := strings.TrimSpace(r.Reason); reason != "" {
			return "Tool approval: " + toolName + " (" + reason + ")"
		}
		return "Tool approval: " + toolName
	default:
		parts := []string{}
		if r.Command != "" {
			parts = append(parts, r.Command)
		}
		if r.CWD != "" {
			parts = append(parts, "in "+r.CWD)
		}
		if r.Scope != "" {
			parts = append(parts, "scope "+r.Scope)
		}
		if r.Reason != "" {
			parts = append(parts, "("+r.Reason+")")
		}
		if len(parts) == 0 {
			return "Command execution needs approval"
		}
		return "Command approval: " + strings.Join(parts, " ")
	}
}

type ToolInputOption struct {
	Label       string
	Description string
}

type ToolInputQuestion struct {
	Header   string
	ID       string
	Question string
	IsOther  bool
	IsSecret bool
	// MultiSelect allows more than one labeled option to be returned for this
	// question. The provider-specific responder decides how to encode them.
	MultiSelect bool
	Options     []ToolInputOption
}

// ManualCommandRequest describes a command that an embedded engineer cannot
// execute within its current authority and has asked the operator to review.
// The surrounding ToolInputRequest still carries the provider response shape,
// while this metadata lets host surfaces present the request as a deliberate
// command approval or manual action instead of a generic questionnaire.
type ManualCommandRequest struct {
	CanExecute     bool
	QuestionID     string
	Prompt         string
	Command        string
	CWD            string
	Reason         string
	CompletedLabel string
	DeclinedLabel  string
}

type ToolInputRequest struct {
	ID            string
	ThreadID      string
	TurnID        string
	ItemID        string
	Questions     []ToolInputQuestion
	ManualCommand *ManualCommandRequest
}

func (r ToolInputRequest) Summary() string {
	if r.ManualCommand != nil {
		if r.ManualCommand.CanExecute {
			return "Command approval required"
		}
		return "Manual terminal action required"
	}
	if len(r.Questions) == 0 {
		return "Codex requested structured user input"
	}
	if len(r.Questions) == 1 {
		question := strings.TrimSpace(r.Questions[0].Question)
		if question != "" {
			return question
		}
	}
	return fmt.Sprintf("Codex requested answers for %d question(s)", len(r.Questions))
}

type ElicitationMode string

const (
	ElicitationModeForm ElicitationMode = "form"
	ElicitationModeURL  ElicitationMode = "url"
)

type ElicitationDecision string

const (
	ElicitationAccept  ElicitationDecision = "accept"
	ElicitationDecline ElicitationDecision = "decline"
	ElicitationCancel  ElicitationDecision = "cancel"
)

type ElicitationRequest struct {
	ID              string
	ServerName      string
	ThreadID        string
	TurnID          string
	Mode            ElicitationMode
	Message         string
	URL             string
	ElicitationID   string
	RequestedSchema json.RawMessage
}

func (r ElicitationRequest) Summary() string {
	message := strings.TrimSpace(r.Message)
	if message != "" {
		return message
	}
	if strings.TrimSpace(r.ServerName) != "" {
		return "MCP server " + r.ServerName + " requested input"
	}
	return "MCP server requested input"
}

type TokenUsageSnapshot struct {
	Last               TokenUsageBreakdown
	Total              TokenUsageBreakdown
	ModelContextWindow int64
	// CompactionTokenBudget is the approximate harness threshold, separate from capacity.
	CompactionTokenBudget int64
	// ContextTokens is current occupancy reported by a provider or harness when
	// it differs from the generic input-plus-visible-output estimate.
	ContextTokens          int64
	ContextTokensEstimated bool
}

type TokenUsageBreakdown struct {
	CachedInputTokens     int64
	InputTokens           int64
	OutputTokens          int64
	ReasoningOutputTokens int64
	TotalTokens           int64
}

func (b TokenUsageBreakdown) EstimatedVisibleOutputTokens() int64 {
	output := b.OutputTokens
	if output < 0 {
		output = 0
	}
	reasoning := b.ReasoningOutputTokens
	if reasoning <= 0 {
		return output
	}
	visible := output - reasoning
	if visible < 0 {
		return 0
	}
	return visible
}

func (b TokenUsageBreakdown) EstimatedContextTokens() int64 {
	input := b.InputTokens
	if input < 0 {
		input = 0
	}
	return input + b.EstimatedVisibleOutputTokens()
}

func (u *TokenUsageSnapshot) EstimatedContextTokens() int64 {
	if u == nil {
		return 0
	}
	if u.ContextTokens > 0 {
		return u.ContextTokens
	}
	if used := u.Last.EstimatedContextTokens(); used > 0 {
		return used
	}
	if used := u.Total.EstimatedContextTokens(); used > 0 {
		return used
	}
	if u.Last.TotalTokens > 0 {
		return u.Last.TotalTokens
	}
	if u.Total.TotalTokens > 0 {
		return u.Total.TotalTokens
	}
	return 0
}

func (u *TokenUsageSnapshot) ContextLeftTokens() int64 {
	if u == nil || u.ModelContextWindow <= 0 {
		return 0
	}
	left := u.ModelContextWindow - u.EstimatedContextTokens()
	if left < 0 {
		return 0
	}
	return left
}

func (u *TokenUsageSnapshot) ContextLeftPercent() int {
	if u == nil || u.ModelContextWindow <= 0 {
		return 0
	}
	used := u.EstimatedContextTokens()
	if used < 0 {
		used = 0
	}
	percent := 100 - int(float64(used)*100/float64(u.ModelContextWindow))
	switch {
	case percent < 0:
		return 0
	case percent > 100:
		return 100
	default:
		return percent
	}
}

type UsageWindowSnapshot struct {
	Limit            string
	Plan             string
	Window           string
	LeftPercent      int
	ResetsAt         time.Time
	CreditBalance    string
	HasCredits       bool
	CreditsUnlimited bool
}

type ThreadGoalStatus string

const (
	ThreadGoalStatusActive        ThreadGoalStatus = "active"
	ThreadGoalStatusPaused        ThreadGoalStatus = "paused"
	ThreadGoalStatusBlocked       ThreadGoalStatus = "blocked"
	ThreadGoalStatusBudgetLimited ThreadGoalStatus = "budgetLimited"
	ThreadGoalStatusComplete      ThreadGoalStatus = "complete"
)

type ThreadGoal struct {
	ThreadID        string
	Objective       string
	Status          ThreadGoalStatus
	TokenBudget     *int64
	TokensUsed      int64
	TimeUsedSeconds int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type ReasoningEffortOption struct {
	ReasoningEffort string
	Description     string
}

type ModelOption struct {
	ID            string
	Model         string
	ModelProvider string
	// ResolvedModel is the concrete model an alias such as Claude's "opus"
	// currently maps to, when the provider reports it.
	ResolvedModel             string
	DisplayName               string
	Description               string
	Hidden                    bool
	SupportedReasoningEfforts []ReasoningEffortOption
	DefaultReasoningEffort    string
	SupportsPersonality       bool
	IsDefault                 bool
}

type QualityPlanPhaseSnapshot struct {
	Name          string
	Status        string
	EvidenceCount int
	Notes         string
}

type MCPToolUsageSnapshot struct {
	Name  string
	Calls int
}

type MCPUsageSnapshot struct {
	ServerName string
	ToolCalls  int
	LastTool   string
	Tools      []MCPToolUsageSnapshot
}

// BackgroundTaskSnapshot describes provider-declared work that outlives the
// model response which launched it. These tasks are separate from managed
// runtimes: they belong to the embedded engineer turn and must settle before
// that provider process can be released safely.
type BackgroundTaskSnapshot struct {
	ID         string
	ToolUseID  string
	Source     string
	Tool       string
	Command    string
	OutputPath string
	Status     string
	Summary    string
	StartedAt  time.Time
	UpdatedAt  time.Time

	// Description is the launching tool call's own short label, when present.
	Description string
}

type Snapshot struct {
	PinnedModel  string
	ControlInput ControlInputState
	// ControlSessionKey identifies the host control channel, not a provider transcript.
	ControlSessionKey         string
	ImageReviewEnabled        bool
	Provider                  Provider
	ProjectPath               string
	ThreadID                  string
	Preset                    codexcli.Preset
	PermissionLevel           string
	BrowserActivity           browserctl.SessionActivity
	ManagedBrowserSessionKey  string
	CurrentBrowserPageURL     string
	CurrentBrowserPageStale   bool
	TranscriptRevision        uint64
	EmptyConversation         bool // Provider-verified emptiness, also present in state-only snapshots.
	Phase                     SessionPhase
	Started                   bool
	Busy                      bool // A turn or provider-owned background task remains open, whether local or external; not proof of progress.
	BusyExternal              bool // Another process owns the session; controls must remain read-only even when Busy is false.
	Compacting                bool // Distinguishes known conversation compaction from generic reconciling state.
	BusySince                 time.Time
	LastBusyActivityAt        time.Time
	Closed                    bool
	ActiveTurnID              string
	LatestTurnStartedAt       time.Time
	LatestTurnStateKnown      bool
	LatestTurnCompleted       bool
	HistoryHasMore            bool
	HistoryLoading            bool
	HistoryLoadError          string
	PendingApproval           *ApprovalRequest
	PendingToolInput          *ToolInputRequest
	PendingElicitation        *ElicitationRequest
	BackgroundTasks           []BackgroundTaskSnapshot          // Provider-declared background work still awaiting a terminal notification.
	Subagents                 []claudeartifact.SubagentProgress // Cached child activity; does not establish turn ownership.
	SubagentProgressError     string
	BackgroundInputSupported  bool // The owned provider stream accepts input while workers run.
	CheckpointPending         bool // An explicit interrupt-and-report action is settling the old turn.
	ParentStatus              string
	ParentTurnActive          bool
	ParentActivityAt          time.Time
	MessageDeliveries         []MessageDeliverySnapshot
	ActivityPreview           []TranscriptEntry // Bounded text-only tail for lightweight state snapshots.
	Entries                   []TranscriptEntry
	Transcript                string
	Status                    string
	LastError                 string
	LastSystemNotice          string
	SuggestedInputDraftID     string
	SuggestedInputDraft       string
	SuggestedInputDraftSource string
	LastActivityAt            time.Time
	CurrentCWD                string
	Model                     string
	ModelProvider             string
	// ReportedModel is the model ID the provider last reported when Model is
	// a selection that differs from it, such as a Claude alias.
	ReportedModel string
	// OutputStyle is the Claude Code response style in effect, empty for the
	// built-in default. PendingOutputStyle is a selection that applies on the
	// next prompt.
	OutputStyle        string
	PendingOutputStyle string
	// AvailableOutputStyles lets the UI complete style names, with their
	// descriptions as hints, without reading the style directory on the render
	// path. It refreshes whenever the session lists or stages a style.
	AvailableOutputStyles       []claudestyle.Option
	VisionModel                 string
	VisionModelProvider         string
	ImageAnalysisActive         bool
	ImageAnalyses               int
	ImageAnalysisFailures       int
	ImageAnalysisLastSummary    string
	QualityPlanUpdates          int
	QualityPlanPhases           int
	QualityPlanVerified         int
	QualityPlanSkipped          int
	QualityPlanNeedsRepair      int
	QualityPlanRequiresRuntime  bool
	QualityPlanRequiresVisual   bool
	QualityPlanRequiresTemporal bool
	QualityPlanLastSummary      string
	QualityPlanPhaseItems       []QualityPlanPhaseSnapshot
	ReasoningEffort             string
	ServiceTier                 string
	FastMode                    FastModeSnapshot
	PendingModel                string
	PendingModelProvider        string
	PendingReasoning            string
	MCPUsage                    []MCPUsageSnapshot
	TokenUsage                  *TokenUsageSnapshot
	UsageWindows                []UsageWindowSnapshot
	Goal                        *ThreadGoal

	// ParentAwaitingBackgroundTasks marks a busy span whose parent turn has
	// ended while background tasks lack terminal receipts. It does not prove
	// the parent needs their results or that those tasks are making progress.
	ParentAwaitingBackgroundTasks bool
}

type CompactionResult struct {
	Compacted bool
	Message   string
	PreTokens int64
	Trigger   string
}

// CanReplaceEmptyConversation requires affirmative emptiness and an idle state.
// It is checked again by the manager when an asynchronous recovery open executes.
func (s Snapshot) CanReplaceEmptyConversation() bool {
	if !s.Started || s.Closed || !s.EmptyConversation || s.Busy || s.BusyExternal || s.Compacting || s.ActiveTurnID != "" ||
		s.PendingApproval != nil || s.PendingToolInput != nil || s.PendingElicitation != nil {
		return false
	}
	return s.Phase == "" || s.Phase == SessionPhaseIdle
}

// InstructionCompactor is implemented by providers that support optional
// focus instructions and can report whether a compaction actually occurred.
type InstructionCompactor interface {
	CompactWithInstructions(instructions string) (CompactionResult, error)
}

type Session interface {
	ProjectPath() string
	Snapshot() Snapshot
	// TrySnapshot returns the current snapshot without blocking. If the
	// session's internal lock is contended it returns (Snapshot{}, false)
	// immediately so the caller can fall back to a cached value instead of
	// freezing the event loop.
	TrySnapshot() (Snapshot, bool)
	Submit(prompt string) error
	SubmitInput(input Submission) error
	ShowStatus() error
	ShowGoal() error
	SetGoal(objective string, tokenBudget *int64) error
	PauseGoal() error
	ResumeGoal() error
	ClearGoal() error
	Compact() error
	Review() error
	ListModels() ([]ModelOption, error)
	StageModelOverride(model, reasoningEffort string) error
	Interrupt() error
	RespondApproval(decision ApprovalDecision) error
	RespondToolInput(answers map[string][]string) error
	RespondElicitation(decision ElicitationDecision, content json.RawMessage) error
	Close() error
}

type LaunchRequest struct {
	PinModel        bool // explicit per-conversation choice, never a launch default
	binding         *sessionModelBinding
	RequireLiveIdle bool
	// RequireLiveSession prevents a project-directed message from launching or
	// replacing a conversation if its selected recipient disappears.
	RequireLiveSession bool
	// RequireExactIdleThread excludes aliases and checks identity and idle state before submitting, including after a cold resume.
	RequireExactIdleThread bool
	// BackgroundOwnerAnswer is a host-only delivery to a live, idle Claude
	// parent whose managed stream still owns a background command.
	BackgroundOwnerAnswer bool `json:"-"`
	// RequireNoLiveSession prevents a conditional fresh launch from replacing
	// a session that opened after the mailbox selected its delivery route.
	RequireNoLiveSession bool
	// KeepExistingProvider protects a session opened while a prompt delivery is preparing.
	KeepExistingProvider bool
	SubmissionCheck      func() error  `json:"-"`
	TurnAdmission        TurnAdmission `json:"-"`
	SubmissionAdmission  TurnAdmission `json:"-"`
	// ImageReviewEnabled is operator-selected for this session only, never a global default.
	ImageReviewEnabled bool
	// ImageReviewAPIKey is passed only to the recovery MCP helper environment.
	ImageReviewAPIKey string `json:"-"`
	Provider          Provider
	ProjectPath       string
	ResumeID          string
	// RequireResumeID makes ResumeID an exact target. The launch must fail
	// instead of replacing a different live session or falling back to a new
	// provider session when the target can no longer be resumed.
	RequireResumeID bool
	// ReplaceEmptySessionID permits automatic recovery only while this exact
	// managed session is still empty and idle when the open command executes.
	ReplaceEmptySessionID string

	// ContinueInterruptedTurn is set only for a turn captured by LCR's
	// graceful-shutdown journal. Reopening a provider session restores context;
	// this flag authorizes starting a new turn that continues the interrupted
	// work after the provider helper has restarted.
	ContinueInterruptedTurn  bool
	InterruptedTurnID        string
	InterruptedTurnStartedAt time.Time

	// ReconnectTranscript carries the richer live transcript across an explicit
	// helper restart. Codex resume responses can omit tool activity from an
	// interrupted turn, so the replacement helper merges this history back in.
	ReconnectTranscript []TranscriptEntry

	// ConfirmedReplacementSessionID authorizes interrupting only this exact
	// busy session during a forced-new launch, after operator confirmation.
	ConfirmedReplacementSessionID string

	ForceNew             bool
	ephemeral            bool // Disposable internal Codex helpers.
	Prompt               string
	InitialInput         Submission
	LoadActivity         func(context.Context, string) (map[string]model.EngineerActivity, error) `json:"-"`
	Preset               codexcli.Preset
	ClaudePermissionMode claudecli.PermissionMode
	PendingModel         string
	PendingReasoning     string
	// ClaudeOutputStyle names a Claude Code output style by its frontmatter
	// name. An unknown name is ignored rather than failing the launch.
	ClaudeOutputStyle        string
	PlaywrightPolicy         browserctl.Policy
	ManagedBrowserSessionKey string
	// ClaudeApprovalSocket is an ephemeral, session-owned callback bridge used
	// only by the embedded Claude Code runtime MCP server.
	ClaudeApprovalSocket       string
	AppDataDir                 string
	AppDBPath                  string
	AppConfigPath              string
	TodoCaptureMode            todocapture.CaptureMode
	TodoCaptureHandler         todocapture.Handler
	TodoCaptureSessionKey      string
	ReportContract             bool
	UserName                   string
	InstructionsConfigPath     string `json:"-"`
	instructionFile            string
	OpenCodeDataHome           string
	CodexHome                  string
	LCAgentPath                string
	LCAgentEnvFile             string
	LCAgentOpenAIAPIKey        string
	LCAgentOpenRouterAPIKey    string
	LCAgentDeepSeekAPIKey      string
	LCAgentMoonshotAPIKey      string
	LCAgentXiaomiAPIKey        string
	LCAgentXiaomiBaseURL       string
	LCAgentZaiAPIKey           string
	LCAgentZaiBaseURL          string
	LCAgentOllamaAPIKey        string
	LCAgentOllamaBaseURL       string
	LCAgentOllamaModel         string
	LCAgentProviderAccessCheck bool
	LCAgentRoutePreset         string
	LCAgentProvider            string
	LCAgentAuto                string
	LCAgentAdminWrite          bool
	LCAgentWritableRoots       []string
	LCAgentToolProfile         string
	LCAgentContextProfile      string
	LCAgentRequestTimeout      time.Duration
	LCAgentUtilityProvider     string
	LCAgentUtilityModel        string
	LCAgentUtilityReasoning    string
	LCAgentVisionProvider      string
	LCAgentVisionModel         string
	LCAgentMainVisionProvider  string
	LCAgentMainVisionModel     string
	LCAgentVisionReasoning     string
	LCAgentWebSearchBackend    string
	LCAgentWebSearchAPIKey     string
	LCAgentWebSearchEngineID   string
	LCAgentWebSearchURL        string
	RuntimeManager             *projectrun.Manager
	CLIExecutablePath          string
	WorkspaceContract          WorkspaceContract
	WorkspaceExcursionHandler  WorkspaceExcursionHandler
}

type WorkspaceContract struct {
	AssignedPath        string
	RepositoryRootPath  string
	ExpectedRootBranch  string
	CallerWorkspacePath string
}

type WorkspaceExcursion struct {
	At                 time.Time
	ProjectPath        string
	RepositoryRootPath string
	ExpectedRootBranch string
	Provider           Provider
	SessionID          string
	ItemID             string
	Command            string
	CWD                string
}

type WorkspaceExcursionHandler func(WorkspaceExcursion)

func (r LaunchRequest) Validate() error {
	if r.InitialInput.ActiveWorkerKey != "" && (!r.RequireLiveSession || r.SubmissionCheck == nil ||
		r.SubmissionAdmission == nil || r.ContinueInterruptedTurn || r.PendingModel != "" || r.PendingReasoning != "") {
		return fmt.Errorf("worker updates require live admission without a model change")
	}
	if strings.TrimSpace(r.ProjectPath) == "" {
		return fmt.Errorf("project path required")
	}
	if r.BackgroundOwnerAnswer && (r.Provider != ProviderClaudeCode || !r.RequireExactIdleThread || !r.RequireLiveSession ||
		r.InitialInput.ActiveWorkerKey != "" || r.PendingModel != "" || r.PendingReasoning != "" || r.PinModel) {
		return fmt.Errorf("background answers require a live exact Claude parent without a model change")
	}
	if r.RequireExactIdleThread && (!r.RequireResumeID || !r.RequireLiveIdle || r.SubmissionCheck == nil || r.ContinueInterruptedTurn) {
		return fmt.Errorf("exact idle delivery requires an exact resume ID, idle admission and a submission check")
	}
	if r.RequireLiveSession && !r.RequireResumeID {
		return fmt.Errorf("live session delivery requires an exact session id")
	}
	if r.RequireNoLiveSession && !r.ForceNew {
		return fmt.Errorf("conditional fresh delivery requires a fresh launch")
	}
	if r.RequireResumeID {
		if r.ForceNew {
			return fmt.Errorf("exact session resume cannot force a new session")
		}
		if strings.TrimSpace(r.ResumeID) == "" {
			return fmt.Errorf("exact session resume requires a session id")
		}
		if strings.TrimSpace(string(r.Provider)) == "" || r.Provider.Normalized() == "" {
			return fmt.Errorf("exact session resume requires an explicit provider")
		}
	}
	if r.ContinueInterruptedTurn {
		if r.ForceNew {
			return fmt.Errorf("interrupted turn continuation cannot force a new session")
		}
		if strings.TrimSpace(r.ResumeID) == "" {
			return fmt.Errorf("interrupted turn continuation requires a session id")
		}
		if launchRequestInitialInput(r).Empty() {
			return fmt.Errorf("interrupted turn continuation requires a prompt")
		}
	}
	if err := r.PlaywrightPolicy.Validate(); err != nil {
		return err
	}
	preset := r.Preset
	if preset == "" {
		preset = codexcli.DefaultPreset()
	}
	switch r.Provider.Normalized() {
	case ProviderCodex, ProviderOpenCode:
		if _, err := codexcli.ParsePreset(string(preset)); err != nil {
			return err
		}
	case ProviderClaudeCode:
		if _, err := claudecli.ParsePermissionMode(string(r.ClaudePermissionMode)); err != nil {
			return err
		}
	case ProviderLCAgent:
		// LCAgent does not use Codex or Claude Code launch modes.
	default:
		return fmt.Errorf("embedded provider must be one of: codex, opencode, claude_code, lcagent")
	}
	return nil
}

type sessionFactory func(req LaunchRequest, notify func()) (Session, error)

type idleClosable interface {
	CloseDueToInactivity() error
}

type busyElsewhereRefresher interface {
	RefreshBusyElsewhere() error
}

type closeWaiter interface {
	WaitClosed(timeout time.Duration) bool
}

type busyReconciler interface {
	ReconcileBusyState() error
}

type stateSnapshooter interface {
	StateSnapshot() Snapshot
}

type resumeIdentityMatcher interface {
	MatchesResumeID(string) bool
}

type savedInterruptedTurnContinuer interface {
	continueSavedInterruptedTurn(LaunchRequest, Submission) error
}

func submitLaunchRequestInput(session Session, req LaunchRequest, input Submission) error {
	if req.SubmissionAdmission != nil {
		input.TurnAdmission = func() (func(), error) {
			return req.SubmissionAdmission(req.ProjectPath, sessionStateSnapshot(session).ControlSessionKey)
		}
	}
	if req.ContinueInterruptedTurn {
		if continuer, ok := session.(savedInterruptedTurnContinuer); ok {
			return continuer.continueSavedInterruptedTurn(req, input)
		}
	}
	return session.SubmitInput(input)
}

func sessionStateSnapshot(session Session) Snapshot {
	if session == nil {
		return Snapshot{}
	}
	if state, ok := session.(stateSnapshooter); ok {
		return state.StateSnapshot()
	}
	return session.Snapshot()
}

// Manager's mu protects the registry and notification bookkeeping only. Never
// call provider session methods while holding it: providers can notify the
// manager with their state lock held. Project lifecycle operations use opLocks.
type Manager struct {
	models                  sessionModels
	turnAdmission           TurnAdmission
	mu                      sync.Mutex
	shutdownMu              sync.Mutex
	sessions                map[string]Session
	sessionProviders        map[string]Provider
	parallelSessions        map[string]Session
	updates                 chan string
	parallelUpdates         chan string
	pendingUpdates          map[string]struct{}
	deferredUpdates         map[string]struct{}
	pendingParallelUpdates  map[string]struct{}
	deferredParallelUpdates map[string]struct{}
	idleProtected           map[string]struct{}
	opLocks                 keyedmutex.Locker
	factory                 sessionFactory
	claudeModelCatalog      func(context.Context, string) ([]ModelOption, error)

	idleTimeout  time.Duration
	reapInterval time.Duration

	busyReconcileAfter time.Duration
	restartStateSaved  bool
}

func NewManager() *Manager {
	manager := NewManagerWithFactory(newEmbeddedSession)
	manager.claudeModelCatalog = loadClaudeModelCatalog
	return manager
}

func NewManagerWithFactory(factory func(req LaunchRequest, notify func()) (Session, error)) *Manager {
	if factory == nil {
		factory = newEmbeddedSession
	}
	manager := &Manager{
		sessions:                make(map[string]Session),
		sessionProviders:        make(map[string]Provider),
		parallelSessions:        make(map[string]Session),
		updates:                 make(chan string, 256),
		parallelUpdates:         make(chan string, 64),
		pendingUpdates:          make(map[string]struct{}),
		deferredUpdates:         make(map[string]struct{}),
		pendingParallelUpdates:  make(map[string]struct{}),
		deferredParallelUpdates: make(map[string]struct{}),
		idleProtected:           make(map[string]struct{}),
		factory:                 factory,
		idleTimeout:             idleShutdownAfter,
		reapInterval:            time.Minute,
		busyReconcileAfter:      busyStateReconcileAfter,
	}
	go manager.reapLoop()
	return manager
}

func (m *Manager) Updates() <-chan string {
	if m == nil {
		return nil
	}
	return m.updates
}

func (m *Manager) ParallelUpdates() <-chan string {
	if m == nil {
		return nil
	}
	return m.parallelUpdates
}

func (m *Manager) Session(projectPath string) (Session, bool) {
	if m == nil {
		return nil, false
	}
	projectPath = strings.TrimSpace(projectPath)
	m.mu.Lock()
	defer m.mu.Unlock()
	session, ok := m.sessions[projectPath]
	return session, ok
}

// SessionProvider returns the identity of the interactive provider without
// consulting the provider session's state lock. This remains available while a
// busy session cannot produce a non-blocking snapshot.
func (m *Manager) SessionProvider(projectPath string) (Provider, bool) {
	if m == nil {
		return "", false
	}
	projectPath = strings.TrimSpace(projectPath)
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[projectPath]; !ok {
		return "", false
	}
	provider, ok := m.sessionProviders[projectPath]
	if !ok {
		return "", false
	}
	provider = provider.Normalized()
	if provider == "" {
		return "", false
	}
	return provider, true
}

// TrySessionSnapshot returns a live project snapshot without waiting on a
// contended session lock. Read-only observers can use recorded state instead.
func (m *Manager) TrySessionSnapshot(projectPath string) (Snapshot, bool) {
	session, ok := m.Session(projectPath)
	if !ok || session == nil {
		return Snapshot{}, false
	}
	return session.TrySnapshot()
}

func (m *Manager) Snapshots() []Snapshot {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	sessions := make([]Session, 0, len(m.sessions))
	for _, session := range m.sessions {
		sessions = append(sessions, session)
	}
	m.mu.Unlock()

	snapshots := make([]Snapshot, 0, len(sessions))
	for _, session := range sessions {
		snapshots = append(snapshots, session.Snapshot())
	}
	return snapshots
}

// ParallelSession returns the background session for a project, if one is
// currently managed. Parallel sessions are deliberately separate from
// Session: they must not replace the interactive session shown by the TUI.
func (m *Manager) ParallelSession(projectPath string) (Session, bool) {
	if m == nil {
		return nil, false
	}
	projectPath = strings.TrimSpace(projectPath)
	m.mu.Lock()
	defer m.mu.Unlock()
	session, ok := m.parallelSessions[projectPath]
	return session, ok
}

// ParallelSnapshots returns background-session state for diagnostics and
// shutdown coordination without mixing it into the interactive project
// snapshot registry.
func (m *Manager) ParallelSnapshots() []Snapshot {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	sessions := make([]Session, 0, len(m.parallelSessions))
	for _, session := range m.parallelSessions {
		sessions = append(sessions, session)
	}
	m.mu.Unlock()

	snapshots := make([]Snapshot, 0, len(sessions))
	for _, session := range sessions {
		snapshots = append(snapshots, sessionStateSnapshot(session))
	}
	return snapshots
}

func (m *Manager) SetIdleProtectedProject(projectPath string) {
	if m == nil {
		return
	}
	projectPath = strings.TrimSpace(projectPath)
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.idleProtected)
	if projectPath != "" {
		if m.idleProtected == nil {
			m.idleProtected = make(map[string]struct{})
		}
		m.idleProtected[projectPath] = struct{}{}
	}
}

func (req *LaunchRequest) applyLaunchPreset() {
	if req.Preset == "" {
		req.Preset = codexcli.DefaultPreset()
	}
	// Automatic review is Codex-only. Preserve OpenCode's previous default and badge.
	if req.Provider.Normalized() == ProviderOpenCode && req.Preset == codexcli.PresetApproveForMe {
		req.Preset = codexcli.PresetYolo
	}
}

func checkExactIdleThread(req LaunchRequest, state Snapshot) error {
	if state.Provider.Normalized() != req.Provider.Normalized() || state.ThreadID != req.ResumeID {
		return ErrSessionChanged
	}
	if !state.Started || state.Closed || state.Busy || state.BusyExternal || state.ActiveTurnID != "" || state.Compacting ||
		state.PendingApproval != nil || state.PendingToolInput != nil || state.PendingElicitation != nil || len(state.BackgroundTasks) != 0 {
		return ErrCurrentSessionUnavailable
	}
	return nil
}

// CanWakeClaudeParent uses an explicit idle stream receipt. A task list,
// a quiet transcript or an incomplete top-level turn alone proves nothing.
func CanWakeClaudeParent(state Snapshot, thread string) bool {
	return thread != "" && state.ThreadID == thread && state.Provider == ProviderClaudeCode &&
		state.ParentAwaitingBackgroundTasks && !state.ParentTurnActive && state.ActiveTurnID == "" &&
		state.Busy && !state.Compacting && state.Phase == SessionPhaseRunning && len(state.BackgroundTasks) != 0 &&
		state.PendingModel == "" && state.PendingReasoning == "" && DescribeSessionInput(state).Mode == SessionInputQueue
}

func CanMessageActiveWorker(state Snapshot, thread, key string) bool {
	return key != "" && state.ControlSessionKey == key && thread != "" && state.ThreadID == thread &&
		state.Busy && !state.Compacting && (state.Provider == ProviderCodex || state.Provider == ProviderClaudeCode) &&
		DescribeSessionInput(state).Available
}

func (m *Manager) Open(req LaunchRequest) (Session, bool, error) {
	if m == nil {
		return nil, false, fmt.Errorf("manager required")
	}
	req.applyLaunchPreset()
	if err := req.Validate(); err != nil {
		return nil, false, err
	}

	req = m.enrichTurnAdmission(req)
	projectPath := strings.TrimSpace(req.ProjectPath)
	ensureManagedPlaywrightSessionKey(&req)
	ensureTodoCaptureSessionKey(&req)
	unlock := m.opLocks.Lock(projectPath)
	defer unlock()

	m.mu.Lock()
	existing, ok := m.sessions[projectPath]
	m.mu.Unlock()
	replaceExisting := false
	existingState := Snapshot{}
	if ok {
		existingState = sessionStateSnapshot(existing)
	}
	if ok && existingState.Closed {
		m.mu.Lock()
		delete(m.sessions, projectPath)
		delete(m.sessionProviders, projectPath)
		m.mu.Unlock()
		existing = nil
		ok = false
	}
	if req.RequireLiveSession && (!ok || existingState.Provider.Normalized() != req.Provider.Normalized() ||
		!sessionMatchesResumeID(existing, existingState, req.ResumeID)) {
		return nil, false, ErrCurrentSessionUnavailable
	}
	if key := req.InitialInput.ActiveWorkerKey; key != "" {
		if !CanMessageActiveWorker(existingState, req.ResumeID, key) {
			return nil, false, ErrCurrentSessionUnavailable
		}
		return existing, true, submitLaunchRequestInput(existing, req, launchRequestInitialInput(req))
	}
	if req.BackgroundOwnerAnswer {
		if !CanWakeClaudeParent(existingState, req.ResumeID) {
			return nil, false, ErrCurrentSessionUnavailable
		}
		input := launchRequestInitialInput(req)
		input.backgroundOwnerThread = req.ResumeID
		return existing, true, submitLaunchRequestInput(existing, req, input)
	}
	if req.RequireExactIdleThread && ok {
		if err := checkExactIdleThread(req, existingState); err != nil {
			return nil, false, err
		}
	}
	if req.RequireNoLiveSession && ok {
		return nil, false, ErrCurrentSessionUnavailable
	}
	if req.RequireLiveIdle && ok && (existingState.ActiveTurnID != "" || existingState.Busy || existingState.BusyExternal || existingState.Closed || existingState.PendingApproval != nil || existingState.PendingToolInput != nil) {
		return nil, false, fmt.Errorf("review delivery will not steer a busy session")
	}
	if expected := strings.TrimSpace(req.ReplaceEmptySessionID); expected != "" &&
		(!ok || existingState.ThreadID != expected || !existingState.CanReplaceEmptyConversation()) {
		return nil, false, fmt.Errorf("%w: the empty session changed before recovery; reopen the project to review its current conversation", ErrSessionChanged)
	}
	if req.ForceNew && ok {
		confirmedID := strings.TrimSpace(req.ConfirmedReplacementSessionID)
		if confirmedID != "" && confirmedID != strings.TrimSpace(existingState.ThreadID) {
			return nil, false, fmt.Errorf("%w: the session changed before replacement", ErrSessionChanged)
		}
		if existingState.Busy && !existingState.BusyExternal && confirmedID == "" {
			return nil, false, &BusySessionReplacementError{SessionID: existingState.ThreadID}
		}
	}
	if ok && req.RequireResumeID {
		expectedThreadID := strings.TrimSpace(req.ResumeID)
		existingThreadID := strings.TrimSpace(existingState.ThreadID)
		existingProvider := existingState.Provider.Normalized()
		if existingProvider == "" {
			existingProvider = ProviderCodex
		}
		requestedProvider := req.Provider.Normalized()
		if requestedProvider == "" {
			requestedProvider = ProviderCodex
		}
		if existingProvider != requestedProvider || !sessionMatchesResumeID(existing, existingState, expectedThreadID) {
			return nil, false, fmt.Errorf("%w: expected %s session %s, found %s session %s", ErrSessionChanged, requestedProvider.Label(), expectedThreadID, existingProvider.Label(), existingThreadID)
		}
	}
	if ok {
		existingProvider := existingState.Provider.Normalized()
		if existingProvider == "" {
			existingProvider = ProviderCodex
		}
		requestedProvider := req.Provider.Normalized()
		if requestedProvider == "" {
			requestedProvider = ProviderCodex
		}
		if existingProvider != requestedProvider {
			if req.KeepExistingProvider {
				return nil, false, fmt.Errorf("%w: this project has an open %s session. Send to that session, or use a separate task or worktree for %s work", ErrSessionChanged, existingProvider.Label(), requestedProvider.Label())
			}
			replaceExisting = true
			ok = false
		}
	}
	if ok && !req.ForceNew {
		requestedResumeID := strings.TrimSpace(req.ResumeID)
		if requestedResumeID != "" {
			if !sessionMatchesResumeID(existing, existingState, requestedResumeID) {
				replaceExisting = true
				ok = false
			}
		}
	}
	if ok && !req.ForceNew {
		if updater, ok := existing.(workspaceContractUpdater); ok {
			updater.SetWorkspaceContract(req.WorkspaceContract, req.WorkspaceExcursionHandler)
		}
		if existingState.BusyExternal {
			if refresher, ok := existing.(busyElsewhereRefresher); ok {
				_ = refresher.RefreshBusyElsewhere()
			}
		}
		if strings.TrimSpace(req.PendingModel) != "" || strings.TrimSpace(req.PendingReasoning) != "" {
			var err error
			if req.Provider.Normalized() == ProviderLCAgent && strings.TrimSpace(req.LCAgentProvider) != "" {
				if staged, ok := existing.(interface {
					StageModelProviderOverride(string, string, string) error
				}); ok {
					err = staged.StageModelProviderOverride(req.LCAgentProvider, req.PendingModel, req.PendingReasoning)
				} else {
					err = existing.StageModelOverride(req.PendingModel, req.PendingReasoning)
				}
			} else {
				err = existing.StageModelOverride(req.PendingModel, req.PendingReasoning)
			}
			if err != nil {
				return nil, true, err
			}
		}
		if req.PinModel && req.PendingModel != "" {
			if err := SetSessionModelPin(existing, req.modelPin()); err != nil {
				return nil, true, err
			}
		}
		if initialInput := launchRequestInitialInput(req); !initialInput.Empty() {
			if err := submitLaunchRequestInput(existing, req, initialInput); err != nil {
				return nil, true, err
			}
		}
		return existing, true, nil
	}
	if ok {
		replaceExisting = true
	}

	if replaceExisting {
		_ = existing.Close()
		if waiter, ok := existing.(closeWaiter); ok {
			waiter.WaitClosed(5 * time.Second)
		}
	}

	req, finishInitialAdmission, unlockAdmission, err := admitManagedLaunch(req)
	if err != nil {
		return nil, false, err
	}
	defer unlockAdmission()
	// A cold wake must prove the restored thread is idle and exact before
	// the provider sees any duty. Keep the launch admission through submission.
	m.bindSessionModel(&req)
	openRequest := req
	if req.RequireExactIdleThread {
		if err := req.SubmissionCheck(); err != nil {
			return nil, false, err
		}
		openRequest.Prompt, openRequest.InitialInput = "", Submission{}
	}
	session, err := m.factory(openRequest, func() {
		m.notify(projectPath)
	})
	if err == nil && req.RequireExactIdleThread {
		err = checkExactIdleThread(req, sessionStateSnapshot(session))
		if err == nil {
			err = submitLaunchRequestInput(session, req, launchRequestInitialInput(req))
		}
		if err != nil {
			_ = session.Close()
		}
	}
	finishInitialAdmission()
	if err != nil {
		return nil, false, err
	}
	if req.RequireResumeID && !req.RequireExactIdleThread {
		expectedThreadID := strings.TrimSpace(req.ResumeID)
		snapshot := sessionStateSnapshot(session)
		actualThreadID := strings.TrimSpace(snapshot.ThreadID)
		if !sessionMatchesResumeID(session, snapshot, expectedThreadID) {
			_ = session.Close()
			return nil, false, fmt.Errorf("%w: expected resumed session %s, got %s", ErrSessionChanged, expectedThreadID, actualThreadID)
		}
	}

	m.mu.Lock()
	m.sessions[projectPath] = session
	m.sessionProviders[projectPath] = req.Provider.Normalized()
	m.mu.Unlock()
	m.notify(projectPath)
	return session, false, nil
}

func sessionMatchesResumeID(session Session, snapshot Snapshot, resumeID string) bool {
	resumeID = strings.TrimSpace(resumeID)
	if resumeID == "" || session == nil {
		return false
	}
	if matcher, ok := session.(resumeIdentityMatcher); ok {
		return matcher.MatchesResumeID(resumeID)
	}
	return strings.TrimSpace(snapshot.ThreadID) == resumeID
}

// OpenParallel opens a background session for the project without replacing
// its interactive session. The request may start fresh work or resume a
// journaled background turn. At most one active parallel session is kept per
// project: a repeated request reuses active work, while an idle or closed
// background session is replaced.
func (m *Manager) OpenParallel(req LaunchRequest) (Session, bool, error) {
	if m == nil {
		return nil, false, fmt.Errorf("manager required")
	}
	req.applyLaunchPreset()
	if err := req.Validate(); err != nil {
		return nil, false, err
	}

	req = m.enrichTurnAdmission(req)
	projectPath := strings.TrimSpace(req.ProjectPath)
	ensureManagedPlaywrightSessionKey(&req)
	ensureTodoCaptureSessionKey(&req)
	unlock := m.opLocks.Lock("parallel\x00" + projectPath)
	defer unlock()

	m.mu.Lock()
	existing, ok := m.parallelSessions[projectPath]
	m.mu.Unlock()
	if ok {
		state := sessionStateSnapshot(existing)
		if parallelSessionActive(state) {
			m.notifyParallel(projectPath)
			return existing, true, nil
		}
		m.mu.Lock()
		delete(m.parallelSessions, projectPath)
		m.mu.Unlock()
	}

	if ok {
		_ = existing.Close()
		if waiter, waitable := existing.(closeWaiter); waitable {
			waiter.WaitClosed(5 * time.Second)
		}
	}

	// Parallel sessions use a separate update stream so their progress cannot
	// overwrite the foreground project's interactive snapshot cache.
	req, finishInitialAdmission, unlockAdmission, err := admitManagedLaunch(req)
	if err != nil {
		return nil, false, err
	}
	defer unlockAdmission()
	session, err := m.factory(req, func() {
		m.notifyParallel(projectPath)
	})
	finishInitialAdmission()
	if err != nil {
		return nil, false, err
	}

	m.mu.Lock()
	m.parallelSessions[projectPath] = session
	m.mu.Unlock()
	m.notifyParallel(projectPath)
	return session, false, nil
}

func parallelSessionActive(snapshot Snapshot) bool {
	if snapshot.Closed {
		return false
	}
	if snapshot.Busy || snapshot.BusyExternal || strings.TrimSpace(snapshot.ActiveTurnID) != "" {
		return true
	}
	if snapshot.PendingApproval != nil || snapshot.PendingToolInput != nil || snapshot.PendingElicitation != nil {
		return true
	}
	switch snapshot.Phase {
	case SessionPhaseRunning, SessionPhaseFinishing, SessionPhaseReconciling, SessionPhaseStalled, SessionPhaseExternal:
		return true
	default:
		return false
	}
}

func (m *Manager) CloseParallelProject(projectPath string) error {
	if m == nil {
		return nil
	}
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return nil
	}
	unlock := m.opLocks.Lock("parallel\x00" + projectPath)
	defer unlock()

	m.mu.Lock()
	session, ok := m.parallelSessions[projectPath]
	if ok {
		delete(m.parallelSessions, projectPath)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	return session.Close()
}

func (m *Manager) CloseProject(projectPath string) error {
	if m == nil {
		return nil
	}
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return nil
	}
	unlock := m.opLocks.Lock(projectPath)
	defer unlock()

	m.mu.Lock()
	session, ok := m.sessions[projectPath]
	if ok {
		delete(m.sessions, projectPath)
		delete(m.sessionProviders, projectPath)
		delete(m.idleProtected, projectPath)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	return session.Close()
}

func (m *Manager) CloseAll() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	sessions := make([]Session, 0, len(m.sessions)+len(m.parallelSessions))
	for _, session := range m.sessions {
		sessions = append(sessions, session)
	}
	for _, session := range m.parallelSessions {
		sessions = append(sessions, session)
	}
	m.sessions = make(map[string]Session)
	m.sessionProviders = make(map[string]Provider)
	m.parallelSessions = make(map[string]Session)
	clear(m.idleProtected)
	m.mu.Unlock()

	var firstErr error
	for _, session := range sessions {
		if err := session.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// CloseAllForRestart durably captures locally-owned in-flight turns before it
// interrupts and closes provider helpers. Repeated calls are safe and do not
// erase intents written by the first shutdown pass.
func (m *Manager) CloseAllForRestart(dataDir string) ([]RestartIntent, error) {
	if m == nil {
		return nil, nil
	}
	m.shutdownMu.Lock()
	defer m.shutdownMu.Unlock()

	if m.restartStateSaved {
		return nil, m.CloseAll()
	}

	type managedSession struct {
		session  Session
		parallel bool
	}
	m.mu.Lock()
	sessions := make([]managedSession, 0, len(m.sessions)+len(m.parallelSessions))
	for _, session := range m.sessions {
		sessions = append(sessions, managedSession{session: session})
	}
	for _, session := range m.parallelSessions {
		sessions = append(sessions, managedSession{session: session, parallel: true})
	}
	m.mu.Unlock()

	capturedAt := time.Now()
	interactiveSnapshots := make([]Snapshot, 0, len(sessions))
	parallelSnapshots := make([]Snapshot, 0, len(sessions))
	for _, managed := range sessions {
		snapshot := sessionStateSnapshot(managed.session)
		if managed.parallel {
			parallelSnapshots = append(parallelSnapshots, snapshot)
		} else {
			interactiveSnapshots = append(interactiveSnapshots, snapshot)
		}
	}
	intents := append(
		RestartIntentsFromSnapshots(interactiveSnapshots, capturedAt),
		restartIntentsFromSnapshots(parallelSnapshots, capturedAt, true)...,
	)
	intents = normalizeRestartIntents(intents)
	if len(intents) > 0 {
		if err := mergeRestartIntents(dataDir, intents); err != nil {
			return nil, err
		}
	}
	m.restartStateSaved = true

	restartKeys := make(map[string]struct{}, len(intents))
	for _, intent := range intents {
		restartKeys[intent.Key()] = struct{}{}
	}
	for _, managed := range sessions {
		snapshot := sessionStateSnapshot(managed.session)
		intent := RestartIntent{
			Provider:    snapshot.Provider,
			ProjectPath: snapshot.ProjectPath,
			SessionID:   snapshot.ThreadID,
			Parallel:    managed.parallel,
		}
		if _, ok := restartKeys[intent.Key()]; ok {
			// Best effort: provider-specific Interrupt methods make the durable
			// artifact explicitly interrupted before the helper is terminated.
			_ = managed.session.Interrupt()
		}
	}
	if err := m.CloseAll(); err != nil {
		return intents, err
	}
	return intents, nil
}

func (m *Manager) notify(projectPath string) {
	if m == nil {
		return
	}
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return
	}
	m.mu.Lock()
	if _, ok := m.pendingUpdates[projectPath]; ok {
		m.deferredUpdates[projectPath] = struct{}{}
		m.mu.Unlock()
		return
	}
	delete(m.deferredUpdates, projectPath)
	m.pendingUpdates[projectPath] = struct{}{}
	m.mu.Unlock()
	if !m.enqueueUpdate(projectPath) {
		m.mu.Lock()
		delete(m.pendingUpdates, projectPath)
		m.deferredUpdates[projectPath] = struct{}{}
		m.mu.Unlock()
	}
}

func (m *Manager) AckUpdate(projectPath string) {
	if m == nil {
		return
	}
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return
	}
	m.mu.Lock()
	delete(m.pendingUpdates, projectPath)
	_, replay := m.deferredUpdates[projectPath]
	if replay {
		delete(m.deferredUpdates, projectPath)
		m.pendingUpdates[projectPath] = struct{}{}
	}
	m.mu.Unlock()
	if !replay {
		return
	}
	if !m.enqueueUpdate(projectPath) {
		m.mu.Lock()
		delete(m.pendingUpdates, projectPath)
		m.deferredUpdates[projectPath] = struct{}{}
		m.mu.Unlock()
	}
}

func (m *Manager) notifyParallel(projectPath string) {
	if m == nil {
		return
	}
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return
	}
	m.mu.Lock()
	if _, ok := m.pendingParallelUpdates[projectPath]; ok {
		m.deferredParallelUpdates[projectPath] = struct{}{}
		m.mu.Unlock()
		return
	}
	delete(m.deferredParallelUpdates, projectPath)
	m.pendingParallelUpdates[projectPath] = struct{}{}
	m.mu.Unlock()
	if !m.enqueueParallelUpdate(projectPath) {
		m.mu.Lock()
		delete(m.pendingParallelUpdates, projectPath)
		m.deferredParallelUpdates[projectPath] = struct{}{}
		m.mu.Unlock()
	}
}

func (m *Manager) AckParallelUpdate(projectPath string) {
	if m == nil {
		return
	}
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return
	}
	m.mu.Lock()
	delete(m.pendingParallelUpdates, projectPath)
	_, replay := m.deferredParallelUpdates[projectPath]
	if replay {
		delete(m.deferredParallelUpdates, projectPath)
		m.pendingParallelUpdates[projectPath] = struct{}{}
	}
	m.mu.Unlock()
	if !replay {
		return
	}
	if !m.enqueueParallelUpdate(projectPath) {
		m.mu.Lock()
		delete(m.pendingParallelUpdates, projectPath)
		m.deferredParallelUpdates[projectPath] = struct{}{}
		m.mu.Unlock()
	}
}

func (m *Manager) enqueueUpdate(projectPath string) bool {
	select {
	case m.updates <- projectPath:
		return true
	default:
		return false
	}
}

func (m *Manager) enqueueParallelUpdate(projectPath string) bool {
	select {
	case m.parallelUpdates <- projectPath:
		return true
	default:
		return false
	}
}

func (m *Manager) reapLoop() {
	if m == nil || m.reapInterval <= 0 {
		return
	}
	ticker := time.NewTicker(m.reapInterval)
	defer ticker.Stop()
	for range ticker.C {
		m.reconcileBusySessions(time.Now())
		m.reapIdleSessions(time.Now())
	}
}

func (m *Manager) reconcileBusySessions(now time.Time) {
	if m == nil || m.busyReconcileAfter <= 0 {
		return
	}

	for _, session := range m.managedSessions() {
		snapshot := sessionStateSnapshot(session)
		if snapshot.Closed {
			continue
		}
		if snapshot.BusyExternal {
			if refresher, ok := session.(busyElsewhereRefresher); ok {
				_ = refresher.RefreshBusyElsewhere()
			}
			continue
		}
		reconciler, ok := session.(busyReconciler)
		if !ok {
			continue
		}
		if !snapshot.Busy {
			continue
		}
		if snapshot.PendingApproval != nil || snapshot.PendingToolInput != nil || snapshot.PendingElicitation != nil {
			continue
		}
		lastBusyActivityAt := snapshot.LastActivityAt
		if !snapshot.LastBusyActivityAt.IsZero() {
			lastBusyActivityAt = snapshot.LastBusyActivityAt
		}
		if lastBusyActivityAt.IsZero() {
			continue
		}
		if now.Sub(lastBusyActivityAt) < m.busyReconcileAfter {
			continue
		}
		_ = reconciler.ReconcileBusyState()
	}
}

func (m *Manager) reapIdleSessions(now time.Time) {
	if m == nil || m.idleTimeout <= 0 {
		return
	}

	m.mu.Lock()
	sessions := make(map[string]Session, len(m.sessions)+len(m.parallelSessions))
	idleProtected := make(map[string]struct{}, len(m.idleProtected))
	for projectPath, session := range m.sessions {
		sessions[projectPath] = session
	}
	for projectPath, session := range m.parallelSessions {
		sessions["parallel\x00"+projectPath] = session
	}
	for projectPath := range m.idleProtected {
		idleProtected[projectPath] = struct{}{}
	}
	m.mu.Unlock()

	for projectPath, session := range sessions {
		if _, ok := idleProtected[projectPath]; ok {
			continue
		}
		snapshot := sessionStateSnapshot(session)
		if snapshot.Closed || snapshot.Busy || snapshot.PendingApproval != nil {
			continue
		}
		if snapshot.LastActivityAt.IsZero() {
			continue
		}
		if now.Sub(snapshot.LastActivityAt) < m.idleTimeout {
			continue
		}
		if idleSession, ok := session.(idleClosable); ok {
			_ = idleSession.CloseDueToInactivity()
			continue
		}
		_ = session.Close()
	}
}
