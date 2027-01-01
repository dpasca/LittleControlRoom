package tui

import (
	"context"
	"errors"
	"fmt"
	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"lcroom/internal/aibackend"
	bossui "lcroom/internal/boss"
	"lcroom/internal/brand"
	"lcroom/internal/browserctl"
	"lcroom/internal/buildinfo"
	"lcroom/internal/codexapp"
	"lcroom/internal/config"
	"lcroom/internal/control"
	"lcroom/internal/events"
	"lcroom/internal/gitlock"
	"lcroom/internal/hostwatch"
	"lcroom/internal/inputcomposer"
	"lcroom/internal/model"
	"lcroom/internal/procinspect"
	"lcroom/internal/projectrun"
	"lcroom/internal/selfupdate"
	"lcroom/internal/service"
	"lcroom/internal/sessionclassify"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Model struct {
	reviewHumanBlock    int64
	chatSearch          *chatSearchDialogState
	chatSearchJump      chatSearchJumpRequest
	resolvingHumanBlock int64
	humanBlocks         []model.HumanBlock
	deskDecisions       int
	ctx                 context.Context
	svc                 *service.Service
	busCh               <-chan events.Event
	unsub               func()

	codexFastModeBusy     bool
	claudePermissionsBusy bool
	claudeOutputStyleBusy bool
	claudeAuthDialog      *claudeAuthDialogState

	allProjects               []model.ProjectSummary
	archivedProjects          []model.ProjectSummary
	projectCategories         []model.ProjectCategory
	openAgentTasks            []model.AgentTask
	orphanedWorktreesByRoot   map[string][]model.ProjectSummary
	orphanedCleanupKindByPath map[string]service.ResidualWorktreeCleanupKind
	worktreeFamilies          map[string][]model.ProjectSummary
	repositoryIntegrityByRoot map[string]model.RepositoryIntegrityState
	projectTabProjects        map[string][]model.ProjectSummary
	projectTabAgentTasks      map[string][]model.AgentTask
	managerOverviews          map[string]control.ManagerOverview
	managerRowCount           int
	archivedProjectTabCount   int
	projects                  []model.ProjectSummary
	projectRows               []projectListRow
	agentTasksExpanded        map[string]bool
	detail                    model.ProjectDetail
	selected                  int
	offset                    int
	sortMode                  projectSortMode
	visibility                projectVisibilityMode
	archiveMode               projectArchiveMode
	selectedCategoryID        string
	excludeProjectPatterns    []string
	privacyMode               bool
	privacyPatterns           []string

	loading                 bool
	status                  string
	err                     error
	demoRecordingController DemoRecordingController
	demoRecordingBusy       bool
	actionNoticeDialog      *actionNoticeDialogState
	quitConfirm             *quitConfirmState
	busySessionReplacement  *busySessionReplacementState
	gracefulQuitInFlight    bool
	relaunchAfterUpdate     bool
	installedUpdate         string

	selfUpdater               selfUpdateManager
	selfUpdateCheckInFlight   bool
	selfUpdateInstallInFlight bool
	selfUpdateStatus          selfupdate.CheckResult
	availableSelfUpdate       *selfupdate.Release
	selfUpdateDialog          *selfUpdateDialogState

	mobileServerStatus MobileServerStatus
	mobileDialogOpen   bool

	topStatusAttentionPulseStatus string
	topStatusAttentionPulseUntil  time.Time

	startupScanCompleted     bool
	startupAgentTasksPending bool
	startupAgentTasksErr     error
	suspendedTurnChecked     bool
	dismissedSuspendedTurns  map[string]struct{}
	restartWarmup            *restartWarmupState
	projectsReloadInFlight   bool
	projectsReloadQueued     bool
	projectRemovalRevision   uint64
	// agentTaskRevision orders local open-task edits against project reload
	// snapshots; see recordAgentTaskLocalChange.
	agentTaskRevision     uint64
	agentTaskLocalChanges map[string]agentTaskLocalChange
	scanInFlight          bool
	scanQueued            bool
	scanQueuedForceRetry  bool

	width     int
	height    int
	nowFn     func() time.Time
	homeDirFn func() (string, error)
	homeDir   string

	anthropicAPIKeyPresentFn        func() bool
	claudeAPIKeyWarning             *claudeAPIKeyWarningDialogState
	claudeAPIKeyWarningAcknowledged bool

	todoDialog                  *todoDialogState
	todoEditor                  *todoEditorState
	todoEditorDrafts            map[todoEditorKey]*todoEditorState
	todoReturnDialog            *todoDialogState
	todoReturnEditor            *todoEditorState
	todoDeleteConfirm           *todoDeleteConfirmState
	scratchTaskAction           *scratchTaskActionConfirmState
	agentTaskAction             *agentTaskActionConfirmState
	projectRemoveConfirm        *projectRemoveConfirmState
	externalStopConfirm         *externalProcessStopConfirmState
	todoLaunchDrafts            map[string]todoLaunchDraftState
	todoPendingSave             *todoPendingSaveState
	todoPendingLaunch           *todoPendingLaunchState
	todoCopyDialog              *todoCopyDialogState
	codexLaunchDefault          *codexLaunchDefaultPreview
	todoWorktreeEditor          *todoWorktreeEditorState
	todoExistingWorktree        *todoExistingWorktreeDialogState
	todoPendingLaunchDialog     *todoPendingLaunchDialogState
	todoModelPickerReturn       *todoModelPickerReturnState
	todoModelPickerLaunch       *todoModelPickerLaunchState
	worktreeSettingBusy         bool
	worktreeMergeConfirm        *worktreeMergeConfirmState
	worktreeMergeRecoveryDialog *worktreeMergeRecoveryDialogState
	worktreePostMerge           *worktreePostMergeState
	worktreeRemoveConfirm       *worktreeRemoveConfirmState
	orphanedWorktreeInspection  *orphanedWorktreeInspectionState
	agentTaskTrash              *agentTaskTrashState
	worktreeRestore             *worktreeRestoreDialogState
	staleWorktreeCleanup        *staleWorktreeCleanupDialogState
	codexCleanup                *codexCleanupDialogState
	repositoryIntegrityDialog   *repositoryIntegrityDialogState
	attentionDialog             *attentionDialogState
	suspendedTurnDialog         *suspendedTurnResumeDialogState

	commandMode                         bool
	commandInput                        textinput.Model
	commandSelected                     int
	helpChatMode                        bool
	helpChatModelActive                 bool
	helpChatModel                       bossui.Model
	externalControlConfirmation         *externalControlConfirmationState
	projectCollaborationDialog          *projectCollaborationDialog
	managersDialog                      *managersDialog
	managerSetupReturn                  string
	managerSetupZone                    string
	wakeupsDialog                       *wakeupsDialog
	engineerDeliveriesDialog            *engineerDeliveriesDialog
	controlContinuationsInFlight        bool
	bossSetupPrompt                     *bossSetupPromptState
	errorLogVisible                     bool
	errorLogSelected                    int
	errorLogDetailOffset                int
	errorLogEntries                     []errorLogEntry
	projectFilter                       string
	projectFilterDialog                 *projectFilterDialogState
	categoryDialog                      *categoryDialogState
	archiveDialog                       *archiveDialogState
	ignoredPickerVisible                bool
	ignoredPickerLoading                bool
	ignoredPickerSelected               int
	ignoredPickerItems                  []model.IgnoredProject
	newProjectDialog                    *newProjectDialogState
	cloneProjectDialog                  *cloneProjectDialogState
	newTaskDialog                       *newTaskDialogState
	codexHandoffDialog                  *codexHandoffDialogState
	mergeConflictResolverProviderDialog *mergeConflictResolverProviderDialogState
	runCommandDialog                    *runCommandDialogState
	renameDialog                        *renameDialogState
	runCommandRequestSeq                int64
	skillsDialog                        *skillsDialogState
	preferredSelectPath                 string
	diffView                            *diffViewState
	gitStatusDialog                     *gitStatusDialog
	gitStatusApplying                   bool
	commitPreview                       *service.CommitPreview
	commitPreviewMessageOverride        string
	commitPreviewRefreshing             bool
	commitPreviewRequestID              int
	commitApplying                      bool
	commitTodoCompletions               []commitTodoItem
	commitTodoSelected                  int
	setupMode                           bool
	setupChecked                        bool
	setupLoading                        bool
	setupSaving                         bool
	setupReviewMode                     bool
	setupSectionNavigation              bool
	setupSectionMenu                    bool
	setupSectionSelected                int
	setupStep                           setupStep
	setupFocusedRole                    setupRole
	setupSelected                       int
	setupBossSelected                   int
	setupConfigMode                     bool
	setupConfigSelected                 int
	setupModelTier                      config.ModelTier
	setupSnapshot                       aibackend.Snapshot
	localModelPickerVisible             bool
	localModelPickerBackend             config.AIBackend
	localModelPickerSelected            int
	settingsMode                        bool
	settingsSaving                      bool
	settingsFields                      []settingsField
	settingsSectionMenu                 bool
	settingsSectionSelected             int
	settingsSelected                    int
	settingsDrilldown                   settingsDrilldownID
	settingsBaseline                    *config.EditableSettings
	settingsConfigPath                  string
	settingsOpeningInstructions         bool
	appDataDirPath                      string
	appDBPath                           string
	codexHomePath                       string
	settingsRevealPrivacy               bool
	settingsPrivacyEditor               *settingsPrivacyEditorState
	settingsBossChatPickerVisible       bool
	settingsBossChatPickerSelected      int
	settingsBrowserPickerVisible        bool
	settingsBrowserPickerSelected       int
	settingsAIBackendPickerVisible      bool
	settingsAIBackendPickerSelected     int
	settingsLCAgentProviderVisible      bool
	settingsLCAgentProviderSelected     int
	settingsLCAgentSearchPickerVisible  bool
	settingsLCAgentSearchPickerSelected int
	settingsLCAgentModelPicker          *settingsLCAgentModelPickerState
	settingsLCAgentVisionCheckInFlight  bool
	settingsChoicePicker                *settingsChoicePickerState
	settingsEmbeddedProject             string
	settingsEmbeddedProvider            codexapp.Provider

	detailViewport        viewport.Model
	runtimeViewport       viewport.Model
	runtimeActionSelected int
	runtimeActionHits     []runtimeActionHit
	runtimeOutputCopyBusy bool
	focusedPane           paneFocus
	assessmentFlashUntil  map[string]time.Time
	selectionFlashUntil   time.Time
	usagePulseUntil       time.Time
	lastUsageTotals       model.LLMUsage
	haveUsageTotals       bool

	codexSelection                textSelection
	terminalHealthCheckTicks      int
	terminalHealthCheckInFlight   bool
	terminalRepairInFlight        bool
	codexManager                  *codexapp.Manager
	runtimeManager                *projectrun.Manager
	runtimeRefreshInFlight        bool
	runtimeRefreshQueued          bool
	runtimeSnapshots              map[string]projectrun.Snapshot
	runtimeProcessSnapshots       []projectrun.Snapshot
	runtimeProcessSelected        map[string]string
	hostWatch                     hostwatch.Snapshot
	sleepGuard                    *hostwatch.SleepGuard
	hostWatchBusy                 bool
	cpuSnapshot                   procinspect.CPUSnapshot
	cpuMonitorInFlight            bool
	cpuMonitorQueued              bool
	cpuDialog                     *cpuDialogState
	cpuRemediationEditor          *cpuRemediationEditorState
	processScanInFlight           bool
	processScanQueued             bool
	processScanQueuedDialogPath   string
	processReports                map[string]procinspect.ProjectReport
	processDialog                 *processDialogState
	portsDialog                   *portsDialogState
	browsersDialog                *browsersDialogState
	processWarningLastCount       int
	codexSnapshots                map[string]codexapp.Snapshot
	mergeConflictResolvers        map[string]mergeConflictResolverState
	renderCachedSessionStateOnly  bool
	embeddedProviderOverrides     map[string]codexapp.Provider
	lastEmbeddedProvider          codexapp.Provider
	embeddedActivityInFlight      map[string]bool
	embeddedActivityQueued        map[string]embeddedSessionActivityRecordRequest
	codexTranscriptRev            map[string]uint64
	codexVisibleProject           string
	codexHiddenProject            string
	codexIdleProtectedProject     string
	codexIdleProtectionManager    *codexapp.Manager
	codexPendingOpen              *codexPendingOpenState
	codexOpenRequestSeq           uint64
	codexOpenRevealByRequest      map[uint64]bool
	codexInput                    textarea.Model
	codexDrafts                   map[string]codexDraft
	codexSubmitErrors             map[string]string
	codexCheckpointPending        map[string]bool
	codexClipboardPasteInFlight   bool
	codexSuggestedDraftsApplied   map[string]string
	codexTranscriptRenderInFlight map[codexTranscriptRenderKey]struct{}
	codexPanelFocus               embeddedCodexPanelFocus
	codexSidebarSelected          embeddedCodexSidebarSection
	codexSidebarTurnSelected      int
	codexPendingTurnJump          codexTurnJumpRequest
	embeddedSidebarDetail         *embeddedSidebarDetailState
	embeddedSidebarDiffs          map[string]embeddedSidebarDiffState
	embeddedSidebarDiffSeq        int64
	embeddedSidebarDiffAutoAt     map[string]time.Time
	pendingGitOperations          map[string]pendingGitOperation
	pendingPullCancels            map[string]context.CancelFunc
	codexPasteTokenSeq            int
	codexClosedHandled            map[string]struct{}
	codexSkipNextLiveRefresh      map[string]struct{}
	pendingGitSummaries           map[string]string
	pendingGitSummaryExpireNext   map[string]bool
	codexPickerVisible            bool
	codexPickerSelected           int
	codexPickerChoices            []codexSessionChoice
	codexPickerLoading            bool
	codexPickerKind               codexPickerKind
	codexPickerTitle              string
	codexPickerHint               string
	codexPickerEmpty              string
	codexPickerProject            string
	codexPickerProvider           codexapp.Provider
	browserAttention              *browserAttentionNotification
	browserAttentionAcknowledged  map[string]string
	browserController             *browserctl.Controller
	browserLeaseSnapshot          browserctl.ControllerSnapshot
	managedBrowserStates          map[string]browserctl.ManagedPlaywrightState
	managedBrowserStateFetchedAt  map[string]time.Time
	managedBrowserAvailability    map[string]managedBrowserAvailability
	managedBrowserReadsInFlight   map[string]bool
	questionNotify                *questionNotification
	codexInputCopyDialog          *inputcomposer.CopyDialogState
	codexDetailPicker             *codexDetailPickerState
	relatedChats                  relatedChatsState
	relatedChatPicker             *relatedChatPickerState
	codexInputSelection           *codexInputSelectionState
	codexComposerSelection        textSelection
	engineerModelCatalogRefresh   map[codexapp.Provider]time.Time
	codexModelPicker              *codexModelPickerState
	codexLCAgentProviderSetup     *codexLCAgentProviderSetupState
	embeddedModelPrefs            map[codexapp.Provider]embeddedModelPreference
	recentCodexModels             []string
	recentClaudeModels            []string
	recentOpenCodeModels          []string
	recentLCAgentModels           []string
	codexDenseBlockMode           codexDenseBlockMode
	codexArtifactPicker           *codexArtifactPickerState
	codexArtifactLinkScans        map[string]codexArtifactLinkScanState
	codexArtifactLinkScanSeq      int64
	codexLCAgentStatusVisible     map[string]struct{}
	codexSlashSelected            int
	codexToolAnswers              map[string]codexToolAnswerState
	codexManualCommandOutcome     *codexManualCommandOutcomeState
	codexManualCommandCopyBusy    bool
	codexManualCommandSubmitting  string
	codexCommandSubmitProject     string
	codexToolInputSubmitting      string
	codexToolInputSubmitProject   string
	codexToolInputMinimized       map[string]string
	codexViewport                 viewport.Model
	codexTranscriptCache          codexTranscriptRenderCache
	codexViewportContent          codexViewportContentState
	codexTranscriptFullHistory    map[string]struct{}
	codexHistoryLoads             map[string]codexHistoryViewportRestore
	codexUpdateAckSeq             map[string]uint64
	codexComposerLastKeyAt        time.Time
	codexComposerLastChangeAt     time.Time
	codexComposerKeyCount         int64
	codexComposerChangeCount      int64
	uiDiagnostics                 *uiStallDiagnostics
	aiLatencyNextID               int64
	aiLatencyInFlight             map[int64]aiLatencyOp
	aiLatencyRecent               []aiLatencySample
	modelSettlePending            map[string]pendingModelSettleOp
	lastSpinnerTickAt             time.Time
	skillsInventorySeq            int64
	integrationDialogBusy         bool
	pendingBossHostNotices        []bossHostNotice
	bossTrackedTodos              map[string]bossTrackedTodo
	engineerMessagesPollInFlight  bool
	engineerMessagesRecovered     bool
	engineerMessagesCursorAt      time.Time
	engineerMessagesCursorID      string
	engineerMessageDeliveries     map[string]struct{}
	wakeupGrants                  map[string]*activeWakeupGrant

	pendingG      bool
	todoLaunchSeq int64

	spinnerFrame  int
	marqueeOffset int
	showSessions  bool
	showEvents    bool
	showAIStats   bool
	showPerf      bool

	hideReasoningSections bool

	newProjectRecentParents  []string
	detailReloadInFlight     map[string]bool
	detailReloadQueued       map[string]bool
	detailReloadErrors       map[string]string
	selectedDetailRequestSeq uint64
	selectedDetailInFlight   string
	selectedDetailQueuedPath string
	selectedDetailQueuedSeq  uint64
	summaryReloadInFlight    map[string]bool
	summaryReloadQueued      map[string]bool
}

type codexTranscriptRenderCache struct {
	projectPath    string
	width          int
	denseBlockMode codexDenseBlockMode
	fullHistory    bool
	transcriptRev  uint64
	rendered       string
	links          []codexTranscriptLinkSpan
	turnAnchors    []codexTranscriptTurnAnchor
	reports        []codexTranscriptReportSpan
}

type codexViewportContentState struct {
	projectPath    string
	width          int
	denseBlockMode codexDenseBlockMode
	fullHistory    bool
	transcriptRev  uint64
}

type codexArtifactLinkScanState struct {
	scanSeq        int64
	transcriptRev  uint64
	sourceRev      uint64
	inFlight       bool
	complete       bool
	nextEntry      int
	nextTextOffset int
	targets        []codexArtifactOpenTarget
	// pathEvidence resolves explicit relative targets but is never shown by itself.
	pathEvidence  []codexArtifactOpenTarget
	sourceEntries []codexapp.TranscriptEntry
}

type actionMsg struct {
	projectPath            string
	selectPath             string
	status                 string
	clearPendingGitSummary bool
	finishPull             bool
	refresh                projectInvalidationIntent
	err                    error
}

type browserOpenMsg struct {
	projectPath              string
	status                   string
	err                      error
	managedBrowserRef        browserctl.SessionRef
	browserLeaseSnapshot     browserctl.ControllerSnapshot
	browserLeaseSnapshotSet  bool
	managedBrowserState      browserctl.ManagedPlaywrightState
	managedBrowserStateSet   bool
	managedBrowserProbe      bool
	managedBrowserProbeLive  bool
	managedBrowserSessionKey string
}

type managedBrowserStateMsg struct {
	sessionKey             string
	state                  browserctl.ManagedPlaywrightState
	err                    error
	retryable              bool
	retryAttemptsRemaining int
}

type codexArtifactPreviewMsg struct {
	projectPath string
	path        string
	seq         int64
	data        []byte
	err         error
}

type codexArtifactLinkScanMsg struct {
	projectPath    string
	scanSeq        int64
	transcriptRev  uint64
	nextEntry      int
	nextTextOffset int
	complete       bool
	targets        []codexArtifactOpenTarget
	pathEvidence   []codexArtifactOpenTarget
	sourceEntries  []codexapp.TranscriptEntry
}

type runtimeActionMsg struct {
	projectPath string
	status      string
	err         error
}

type runtimeOutputCopyMsg struct {
	projectPath string
	err         error
}

type codexManualCommandCopyMsg struct {
	projectPath string
	requestID   string
	err         error
}

type externalProcessStopMsg struct {
	projectPath string
	pid         int
	status      string
	err         error
}

type runtimeSnapshotsMsg struct {
	snapshots []projectrun.Snapshot
}

type processScanMsg struct {
	reports           []procinspect.ProjectReport
	dialogProjectPath string
	err               error
}

type cpuSnapshotMsg struct {
	snapshot procinspect.CPUSnapshot
	err      error
}

type runCommandSavedMsg struct {
	projectPath string
	command     string
	startAfter  bool
	err         error
}

type runCommandSuggestionMsg struct {
	projectPath string
	seq         int64
	suggestions []projectrun.Suggestion
	err         error
}

type runCommandPathEntriesMsg struct {
	projectPath string
	directory   string
	seq         int64
	entries     []projectrun.PathCompletionEntry
	err         error
}

type todoActionMsg struct {
	projectPath string
	ownerPath   string
	status      string
	err         error
}

type scratchTaskActionMsg struct {
	projectPath string
	selectPath  string
	status      string
	err         error
}

type agentTaskActionMsg struct {
	task        model.AgentTask
	projectPath string
	selectPath  string
	status      string
	err         error
}

type projectRemoveActionMsg struct {
	projectPath string
	status      string
	err         error
}

type todoWorktreeLaunchMsg struct {
	launchID          int64
	perfOpID          int64
	perfDuration      time.Duration
	sourceProjectPath string
	projectPath       string
	todoID            int64
	todoText          string
	attachments       []model.TodoAttachment
	status            string
	prepProfile       string
	preparedPaths     []string
	provider          codexapp.Provider
	openModelFirst    bool
	err               error
}

type worktreeActionMsg struct {
	controlRemovalResult   *control.WorktreeRemoveResult
	mergeConfirm           *worktreeMergeConfirmState
	projectPath            string
	removedProjectPath     string
	selectPath             string
	status                 string
	clearPendingGitSummary bool
	refresh                projectInvalidationIntent
	offerPostMergeCleanup  bool
	postMergeRootPath      string
	postMergeSourceBranch  string
	postMergeTargetBranch  string
	postMergeTodoID        int64
	postMergeTodoText      string
	postMergeTodoPath      string
	closedEmbeddedSession  bool
	mergeSucceeded         bool
	err                    error
}

type worktreeRestoreCandidatesMsg struct {
	rootPath   string
	candidates []service.RestorableWorktreeSession
	err        error
}

type worktreeRestoreActionMsg struct {
	rootPath string
	result   service.RestoreWorktreeSessionResult
	err      error
}

type commitTodoItem struct {
	ID       int64
	Text     string
	Selected bool
}

type commitPreviewMsg struct {
	preview               service.CommitPreview
	projectPath           string
	intent                service.GitActionIntent
	message               string
	requestID             int
	refreshedProjectState bool
	err                   error
}

type diffPreviewMsg struct {
	preview service.DiffPreview
	err     error
}

type diffStageToggleMsg struct {
	preview      service.DiffPreview
	status       string
	path         string
	originalPath string
	selectStaged bool
	err          error
}

type gitStatusDialog struct {
	Title             string
	ProjectPath       string
	ProjectName       string
	Branch            string
	Status            string
	RemoteStatus      string
	Warnings          []string
	CanPush           bool
	Ahead             int
	ReadyStatus       string
	DismissStatus     string
	ResolveSubmodules bool
	CommitIntent      service.GitActionIntent
	CommitMessage     string
}

type settingsSavedMsg struct {
	settings config.EditableSettings
	path     string
	err      error
}

type settingsLCAgentVisionCheckMsg struct {
	result       codexapp.LCAgentVisionCheckResult
	err          error
	checkedMain  bool
	mainProvider string
	mainModel    string
}

type settingsLCAgentVisionCapabilitySavedMsg struct {
	settings config.EditableSettings
	path     string
	err      error
}

type codexLCAgentProviderSetupSavedMsg struct {
	projectPath string
	settings    config.EditableSettings
	path        string
	prelaunch   bool
	target      codexModelPickerTarget
	err         error
}

type setupSavedMsg struct {
	settings config.EditableSettings
	path     string
	err      error
}

type setupSnapshotMsg struct {
	snapshot      aibackend.Snapshot
	openOnStartup bool
}

type editableSettingsAppliedMsg struct {
	scanAfter bool
	err       error
}

type claudeOutputStyleSavedMsg struct {
	style string
	path  string
	err   error
}

type privacyModeSavedMsg struct {
	privacyMode bool
	path        string
	err         error
	applyErr    error
}

type ignoredProjectsMsg struct {
	items []model.IgnoredProject
	err   error
}

type ignoredProjectActionMsg struct {
	status string
	err    error
}

type pendingGitOperationKind string

const (
	pendingGitOperationUnknown        pendingGitOperationKind = ""
	pendingGitOperationCommit         pendingGitOperationKind = "commit"
	pendingGitOperationCommitPush     pendingGitOperationKind = "commit_push"
	pendingGitOperationPush           pendingGitOperationKind = "push"
	pendingGitOperationPull           pendingGitOperationKind = "pull"
	pendingGitOperationWorktreeUpdate pendingGitOperationKind = "worktree_update"
	pendingGitOperationCommitMerge    pendingGitOperationKind = "commit_merge"
	pendingGitOperationPrune          pendingGitOperationKind = "prune"
	pendingGitOperationPrepareCommit  pendingGitOperationKind = "prepare_commit"
	pendingGitOperationPrepareDiff    pendingGitOperationKind = "prepare_diff"
)

type pendingGitOperation struct {
	Kind            pendingGitOperationKind
	Summary         string
	Phase           string
	Progress        string
	StartedAt       time.Time
	CancelRequested bool
	Finished        bool
}

type busMsg events.Event

type spinnerTickMsg struct{}

type selectedDetailReloadMsg struct {
	path string
	seq  uint64
}

type projectSortMode string
type projectVisibilityMode string
type projectArchiveMode string
type paneFocus string

type bodyLayout struct {
	width               int
	height              int
	listPaneHeight      int
	bottomPaneHeight    int
	listContentWidth    int
	detailPaneWidth     int
	runtimePaneWidth    int
	detailContentWidth  int
	runtimeContentWidth int
}

const (
	sortByAttention projectSortMode = "attention"
	sortByRecent    projectSortMode = "recent"

	visibilityAIFolders  projectVisibilityMode = "ai_folders"
	visibilityAllFolders projectVisibilityMode = "all_folders"

	projectArchiveMain     projectArchiveMode = "main"
	projectArchiveActive   projectArchiveMode = projectArchiveMain
	projectArchiveCategory projectArchiveMode = "category"
	projectArchiveArchived projectArchiveMode = "archived"

	focusProjects paneFocus = "projects"
	focusDetail   paneFocus = "detail"
	focusRuntime  paneFocus = "runtime"

	initialProjectsStatus = "Loading projects..."
)

func New(ctx context.Context, svc *service.Service) Model {
	return NewWithManagers(ctx, svc, nil, nil)
}

func NewWithCodexManager(ctx context.Context, svc *service.Service, codexManager *codexapp.Manager) Model {
	return NewWithManagers(ctx, svc, codexManager, nil)
}

// NewWithManagers lets hosted surfaces such as the mobile console observe and
// control the exact same embedded-session and runtime registries as the TUI.
func NewWithManagers(ctx context.Context, svc *service.Service, codexManager *codexapp.Manager, runtimeManager *projectrun.Manager) Model {
	if codexManager == nil {
		codexManager = codexapp.NewManager()
	}
	if runtimeManager == nil {
		runtimeManager = projectrun.NewManager()
	}
	svc.ConfigureAgentTaskRepositoryHost(func() []codexapp.Snapshot {
		return append(codexManager.Snapshots(), codexManager.ParallelSnapshots()...)
	}, runtimeManager.Snapshots)
	codexManager.SetTurnAdmission(svc.BeginRepositoryTurn)
	runtimeManager.SetStartAdmission(svc.BeginRepositoryProcess)
	busCh, unsub := svc.Bus().Subscribe(128)
	commandInput := textinput.New()
	commandInput.Placeholder = "/chat"
	commandInput.CharLimit = 280
	commandInput.Width = 56
	codexInput := newCodexTextarea()
	detailViewport := viewport.New(0, 0)
	runtimeViewport := viewport.New(0, 0)
	codexViewport := viewport.New(0, 0)
	initialConfig := svc.Config()
	initialSettings := config.EditableSettingsFromAppConfig(initialConfig)
	if st := svc.Store(); st != nil {
		codexManager.ConfigureSessionModels(st, initialSettings)
	} else {
		codexManager.ConfigureSessionModels(nil, initialSettings)
	}
	settingsBaseline := cloneEditableSettings(initialSettings)
	homeDir, _ := os.UserHomeDir()

	m := Model{
		ctx:                           ctx,
		svc:                           svc,
		busCh:                         busCh,
		unsub:                         unsub,
		loading:                       true,
		startupAgentTasksPending:      true,
		status:                        initialProjectsStatus,
		selfUpdater:                   selfupdate.New(selfupdate.Options{DataDir: initialConfig.DataDir, CurrentVersion: buildinfo.Version(), Distribution: buildinfo.Distribution()}),
		selfUpdateCheckInFlight:       true,
		commandInput:                  commandInput,
		codexInput:                    codexInput,
		codexPanelFocus:               embeddedCodexFocusMain,
		embeddedSidebarDiffs:          make(map[string]embeddedSidebarDiffState),
		embeddedSidebarDiffAutoAt:     make(map[string]time.Time),
		dismissedSuspendedTurns:       make(map[string]struct{}),
		codexDrafts:                   make(map[string]codexDraft),
		codexSuggestedDraftsApplied:   make(map[string]string),
		codexTranscriptRenderInFlight: make(map[codexTranscriptRenderKey]struct{}),
		codexClosedHandled:            make(map[string]struct{}),
		pendingGitOperations:          make(map[string]pendingGitOperation),
		pendingPullCancels:            make(map[string]context.CancelFunc),
		pendingGitSummaries:           make(map[string]string),
		codexSnapshots:                make(map[string]codexapp.Snapshot),
		mergeConflictResolvers:        make(map[string]mergeConflictResolverState),
		embeddedActivityInFlight:      make(map[string]bool),
		embeddedActivityQueued:        make(map[string]embeddedSessionActivityRecordRequest),
		codexTranscriptRev:            make(map[string]uint64),
		codexTranscriptFullHistory:    make(map[string]struct{}),
		codexHistoryLoads:             make(map[string]codexHistoryViewportRestore),
		codexArtifactLinkScans:        make(map[string]codexArtifactLinkScanState),
		codexToolAnswers:              make(map[string]codexToolAnswerState),
		codexToolInputMinimized:       make(map[string]string),
		browserAttentionAcknowledged:  make(map[string]string),
		aiLatencyInFlight:             make(map[int64]aiLatencyOp),
		detailViewport:                detailViewport,
		runtimeViewport:               runtimeViewport,
		codexViewport:                 codexViewport,
		uiDiagnostics:                 newUIStallDiagnostics(initialConfig.DataDir, os.Getpid()),
		focusedPane:                   focusProjects,
		assessmentFlashUntil:          make(map[string]time.Time),
		sortMode:                      sortByRecent,
		visibility:                    visibilityAIFolders,
		archiveMode:                   projectArchiveMain,
		settingsBaseline:              &settingsBaseline,
		settingsConfigPath:            strings.TrimSpace(initialConfig.ConfigPath),
		appDataDirPath:                strings.TrimSpace(initialConfig.DataDir),
		appDBPath:                     strings.TrimSpace(initialConfig.DBPath),
		codexHomePath:                 strings.TrimSpace(initialConfig.CodexHome),
		excludeProjectPatterns:        append([]string(nil), initialSettings.ExcludeProjectPatterns...),
		privacyMode:                   initialSettings.PrivacyMode,
		privacyPatterns:               append([]string(nil), initialSettings.PrivacyPatterns...),
		codexManager:                  codexManager,
		runtimeManager:                runtimeManager,
		runtimeSnapshots:              make(map[string]projectrun.Snapshot),
		runtimeProcessSnapshots:       nil,
		runtimeProcessSelected:        make(map[string]string),
		processReports:                make(map[string]procinspect.ProjectReport),
		embeddedModelPrefs:            embeddedModelPreferencesFromSettings(initialSettings),
		recentCodexModels:             append([]string(nil), initialSettings.RecentCodexModels...),
		recentClaudeModels:            append([]string(nil), initialSettings.RecentClaudeModels...),
		recentOpenCodeModels:          append([]string(nil), initialSettings.RecentOpenCodeModels...),
		recentLCAgentModels:           append([]string(nil), initialSettings.RecentLCAgentModels...),
		hideReasoningSections:         initialSettings.HideReasoningSections,
		codexDenseBlockMode:           codexDenseBlockNarrative,
		browserController:             browserctl.NewController(),
		managedBrowserStates:          make(map[string]browserctl.ManagedPlaywrightState),
		managedBrowserStateFetchedAt:  make(map[string]time.Time),
		managedBrowserAvailability:    make(map[string]managedBrowserAvailability),
		managedBrowserReadsInFlight:   make(map[string]bool),
		detailReloadInFlight:          make(map[string]bool),
		detailReloadQueued:            make(map[string]bool),
		detailReloadErrors:            make(map[string]string),
		summaryReloadInFlight:         make(map[string]bool),
		summaryReloadQueued:           make(map[string]bool),
		nowFn:                         time.Now,
		homeDirFn:                     os.UserHomeDir,
		homeDir:                       strings.TrimSpace(homeDir),
		anthropicAPIKeyPresentFn:      anthropicAPIKeyPresentInEnvironment,
		engineerMessagesPollInFlight:  true,
		engineerMessageDeliveries:     make(map[string]struct{}),
	}
	if issue := settingsLocalFileIssue(initialSettings); issue != nil {
		m.appendSettingsConfigIssue(issue)
		m.status = errorStatusWithHint(settingsConfigIssueStatus)
	}
	return m
}

func (m Model) currentTime() time.Time {
	if m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func (m Model) assessmentStallThreshold() time.Duration {
	if m.settingsBaseline != nil {
		return sessionclassify.EffectiveAssessmentStallThreshold(
			m.settingsBaseline.ActiveThreshold,
			m.settingsBaseline.StuckThreshold,
		)
	}
	cfg := config.Default()
	return sessionclassify.EffectiveAssessmentStallThreshold(cfg.ActiveThreshold, cfg.StuckThreshold)
}

func (m *Model) markAssessmentFlash(projectPath string, at time.Time) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return
	}
	if at.IsZero() {
		at = m.currentTime()
	}
	if m.assessmentFlashUntil == nil {
		m.assessmentFlashUntil = make(map[string]time.Time)
	}
	m.assessmentFlashUntil[projectPath] = at.Add(assessmentFlashDuration)
}

func (m *Model) markSelectionFlash(at time.Time) {
	if at.IsZero() {
		at = m.currentTime()
	}
	m.selectionFlashUntil = at.Add(projectListSelectionFlashDuration)
}

func (m *Model) setPendingGitSummary(projectPath, summary string) {
	op := inferPendingGitOperation(summary)
	m.setPendingGitOperation(projectPath, op.Kind, op.Summary)
}

func (m *Model) setPendingGitOperation(projectPath string, kind pendingGitOperationKind, summary string) {
	projectPath = strings.TrimSpace(projectPath)
	summary = strings.TrimSpace(summary)
	if projectPath == "" || summary == "" {
		return
	}
	if kind == pendingGitOperationUnknown {
		kind = inferPendingGitOperation(summary).Kind
	}
	if m.pendingGitOperations == nil {
		m.pendingGitOperations = make(map[string]pendingGitOperation)
	}
	op := pendingGitOperation{Kind: kind, Summary: summary}
	if kind == pendingGitOperationPull {
		op.StartedAt = m.currentTime()
		op.Progress = "Starting fetch"
	}
	m.pendingGitOperations[projectPath] = op
	if m.pendingGitSummaries == nil {
		m.pendingGitSummaries = make(map[string]string)
	}
	m.pendingGitSummaries[projectPath] = summary
}

func (m *Model) clearPendingGitSummary(projectPath string) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return
	}
	if m.pendingGitSummaries != nil {
		delete(m.pendingGitSummaries, projectPath)
	}
	if m.pendingGitOperations != nil {
		delete(m.pendingGitOperations, projectPath)
	}
}

func (m *Model) setPendingPullCancel(projectPath string, cancel context.CancelFunc) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" || cancel == nil {
		return
	}
	if m.pendingPullCancels == nil {
		m.pendingPullCancels = make(map[string]context.CancelFunc)
	}
	m.pendingPullCancels[projectPath] = cancel
}

func (m *Model) finishPendingPull(projectPath string) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return
	}
	if op, ok := m.pendingGitOperations[projectPath]; ok && op.Kind == pendingGitOperationPull {
		op.Finished = true
		m.pendingGitOperations[projectPath] = op
	}
	if m.pendingPullCancels == nil {
		return
	}
	if cancel := m.pendingPullCancels[projectPath]; cancel != nil {
		cancel()
	}
	delete(m.pendingPullCancels, projectPath)
}

func (m *Model) cancelPendingPull(projectPath string) bool {
	projectPath = strings.TrimSpace(projectPath)
	cancel := m.pendingPullCancels[projectPath]
	if projectPath == "" || cancel == nil {
		return false
	}
	op, ok := m.pendingGitOperations[projectPath]
	if !ok || op.Kind != pendingGitOperationPull {
		return false
	}
	if !op.CancelRequested {
		op.CancelRequested = true
		op.Progress = "Cancellation requested"
		m.pendingGitOperations[projectPath] = op
		m.refreshPendingPullSummary(projectPath, m.currentTime())
		cancel()
	}
	return true
}

func (m *Model) applyPendingPullProgress(projectPath, phase, detail string, at time.Time, elapsed time.Duration) bool {
	projectPath = strings.TrimSpace(projectPath)
	op, ok := m.pendingGitOperations[projectPath]
	if !ok || op.Kind != pendingGitOperationPull || op.CancelRequested || op.Finished {
		return false
	}
	if at.IsZero() {
		at = m.currentTime()
	}
	if op.StartedAt.IsZero() {
		if elapsed < 0 {
			elapsed = 0
		}
		op.StartedAt = at.Add(-elapsed)
	}
	op.Phase = strings.TrimSpace(phase)
	if detail = strings.TrimSpace(detail); detail != "" {
		op.Progress = detail
	}
	m.pendingGitOperations[projectPath] = op
	m.refreshPendingPullSummary(projectPath, at)
	return true
}

func (m *Model) refreshPendingPullSummaries(now time.Time) {
	for projectPath, op := range m.pendingGitOperations {
		if op.Kind == pendingGitOperationPull && !op.Finished {
			m.refreshPendingPullSummary(projectPath, now)
		}
	}
}

func (m *Model) refreshPendingPullSummary(projectPath string, now time.Time) {
	op, ok := m.pendingGitOperations[projectPath]
	if !ok || op.Kind != pendingGitOperationPull {
		return
	}
	if now.IsZero() {
		now = m.currentTime()
	}
	elapsed := time.Duration(0)
	if !op.StartedAt.IsZero() {
		elapsed = now.Sub(op.StartedAt)
	}
	verb := "Pulling"
	if op.CancelRequested {
		verb = "Canceling pull"
	}
	summary := verb + " " + formatRunningDuration(elapsed)
	if detail := strings.TrimSpace(op.Progress); detail != "" {
		summary += " · " + detail
	}
	op.Summary = summary
	m.pendingGitOperations[projectPath] = op
	if m.pendingGitSummaries == nil {
		m.pendingGitSummaries = make(map[string]string)
	}
	m.pendingGitSummaries[projectPath] = summary
}

func (m *Model) expirePendingGitSummaryOnRefresh(projectPath string) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return
	}
	if m.pendingGitSummaryExpireNext == nil {
		m.pendingGitSummaryExpireNext = make(map[string]bool)
	}
	m.pendingGitSummaryExpireNext[projectPath] = true
}

func (m *Model) flushExpiredPendingGitSummaries() {
	for path := range m.pendingGitSummaryExpireNext {
		m.clearPendingGitSummary(path)
	}
	m.pendingGitSummaryExpireNext = nil
}

func (m *Model) clearExpiredPendingGitSummaryForPath(projectPath string) {
	projectPath = normalizeProjectPath(projectPath)
	if projectPath == "" || m.pendingGitSummaryExpireNext == nil {
		return
	}
	if !m.pendingGitSummaryExpireNext[projectPath] {
		return
	}
	delete(m.pendingGitSummaryExpireNext, projectPath)
	if len(m.pendingGitSummaryExpireNext) == 0 {
		m.pendingGitSummaryExpireNext = nil
	}
	m.clearPendingGitSummary(projectPath)
}

func (m Model) pendingGitSummary(projectPath string) string {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" || m.pendingGitSummaries == nil {
		return ""
	}
	return strings.TrimSpace(m.pendingGitSummaries[projectPath])
}

func inferPendingGitOperation(summary string) pendingGitOperation {
	summary = strings.TrimSpace(summary)
	switch summary {
	case "Committing...":
		return pendingGitOperation{Kind: pendingGitOperationCommit, Summary: summary}
	case "Committing and pushing...":
		return pendingGitOperation{Kind: pendingGitOperationCommitPush, Summary: summary}
	case "Pushing...", "Pushing existing commits...":
		return pendingGitOperation{Kind: pendingGitOperationPush, Summary: summary}
	case "Pulling...":
		return pendingGitOperation{Kind: pendingGitOperationPull, Summary: summary}
	case worktreeUpdatePendingSummary:
		return pendingGitOperation{Kind: pendingGitOperationWorktreeUpdate, Summary: summary}
	case "Committing and merging worktree back...":
		return pendingGitOperation{Kind: pendingGitOperationCommitMerge, Summary: summary}
	case "Pruning worktrees...", "Pruning stale git worktrees...":
		return pendingGitOperation{Kind: pendingGitOperationPrune, Summary: summary}
	case "Preparing commit preview...", "Preparing finish preview...", "Refreshing commit preview...", "Resolving submodule commits...":
		return pendingGitOperation{Kind: pendingGitOperationPrepareCommit, Summary: summary}
	case "Preparing diff view...":
		return pendingGitOperation{Kind: pendingGitOperationPrepareDiff, Summary: summary}
	default:
		return pendingGitOperation{Kind: pendingGitOperationUnknown, Summary: summary}
	}
}

func normalizePendingGitLabel(summary string) string {
	summary = strings.TrimSpace(summary)
	summary = strings.TrimRight(summary, ".")
	if summary == "" {
		return "git op"
	}
	return strings.ToLower(summary[:1]) + summary[1:]
}

func (op pendingGitOperation) summaryText() string {
	return strings.TrimSpace(op.Summary)
}

func (op pendingGitOperation) shortLabel() string {
	switch op.Kind {
	case pendingGitOperationCommit:
		return "committing"
	case pendingGitOperationCommitPush:
		return "commit + push"
	case pendingGitOperationPush:
		return "pushing"
	case pendingGitOperationPull:
		return "pulling"
	case pendingGitOperationWorktreeUpdate:
		return "updating worktree"
	case pendingGitOperationCommitMerge:
		return "commit + merge"
	case pendingGitOperationPrune:
		return "pruning"
	case pendingGitOperationPrepareCommit:
		return "preparing commit"
	case pendingGitOperationPrepareDiff:
		return "preparing diff"
	default:
		return normalizePendingGitLabel(op.Summary)
	}
}

func (m Model) pendingGitOperation(projectPath string) (pendingGitOperation, bool) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return pendingGitOperation{}, false
	}
	if m.pendingGitOperations != nil {
		if op, ok := m.pendingGitOperations[projectPath]; ok && strings.TrimSpace(op.Summary) != "" {
			if op.Kind == pendingGitOperationUnknown {
				op.Kind = inferPendingGitOperation(op.Summary).Kind
			}
			return op, true
		}
	}
	if summary := m.pendingGitSummary(projectPath); summary != "" {
		op := inferPendingGitOperation(summary)
		if strings.TrimSpace(op.Summary) == "" {
			op.Summary = summary
		}
		return op, true
	}
	return pendingGitOperation{}, false
}

func (m Model) assessmentFlashActive(projectPath string) bool {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return false
	}
	until, ok := m.assessmentFlashUntil[projectPath]
	if !ok {
		return false
	}
	return until.After(m.currentTime())
}

func (m Model) selectionFlashActive() bool {
	return m.selectionFlashUntil.After(m.currentTime())
}

func (m *Model) pruneTransientHighlights(now time.Time) {
	if now.IsZero() {
		now = m.currentTime()
	}
	for projectPath, until := range m.assessmentFlashUntil {
		if !until.After(now) {
			delete(m.assessmentFlashUntil, projectPath)
		}
	}
	if !m.usagePulseUntil.After(now) {
		m.usagePulseUntil = time.Time{}
	}
	if !m.selectionFlashUntil.After(now) {
		m.selectionFlashUntil = time.Time{}
	}
	if !m.topStatusAttentionPulseUntil.After(now) {
		m.topStatusAttentionPulseStatus = ""
		m.topStatusAttentionPulseUntil = time.Time{}
	}
}

func (m Model) projectBrowserPulseActive(projectPath string) bool {
	if !m.projectBrowserAttentionNeedsAcknowledgement(projectPath) {
		return false
	}
	return m.spinnerFrame%2 == 0
}

func (m *Model) refreshUsagePulse() {
	usage := m.currentUsage()
	if !usage.Enabled {
		m.lastUsageTotals = model.LLMUsage{}
		m.haveUsageTotals = false
		m.usagePulseUntil = time.Time{}
		return
	}
	totals := usage.Totals
	if !m.haveUsageTotals {
		m.lastUsageTotals = totals
		m.haveUsageTotals = true
		return
	}
	if llmUsageTotalsIncreased(totals, m.lastUsageTotals) {
		m.usagePulseUntil = m.currentTime().Add(usagePulseDuration)
	}
	m.lastUsageTotals = totals
}

func llmUsageTotalsIncreased(current, previous model.LLMUsage) bool {
	return current.EstimatedCostUSD > previous.EstimatedCostUSD ||
		current.InputTokens > previous.InputTokens ||
		current.OutputTokens > previous.OutputTokens ||
		current.TotalTokens > previous.TotalTokens ||
		current.CachedInputTokens > previous.CachedInputTokens ||
		current.ReasoningTokens > previous.ReasoningTokens
}

func (m Model) Init() tea.Cmd {
	m.noteUIProgress("Init")
	done := m.beginUIPhase("Init", "", "")
	defer done()
	cmds := []tea.Cmd{
		tea.EnableMouseCellMotion,
		m.pollHumanBlocks(),
		m.loadStartupAgentTasksCmd(),
		m.requestProjectsReloadCmd(),
		m.requestScanCmd(false),
		m.loadSuspendedTurnResumeChoicesCmd(),
		m.loadRecentProjectParentsCmd(),
		m.loadRuntimeSnapshotsCmd(),
		m.loadCPUSnapshotCmd(),
		m.waitBusCmd(),
		m.waitCodexCmd(),
		m.waitMergeConflictResolverUpdateCmd(),
		m.loadEngineerMessagesCmd(true),
		spinnerTickCmd(),
		m.checkSelfUpdateCmd(false),
	}
	if setupCmd := m.startupSetupSnapshotCmd(); setupCmd != nil {
		cmds = append(cmds, setupCmd)
	}
	return tea.Batch(cmds...)
}

func batchCmds(cmds ...tea.Cmd) tea.Cmd {
	nonNil := make([]tea.Cmd, 0, len(cmds))
	for _, cmd := range cmds {
		if cmd != nil {
			nonNil = append(nonNil, cmd)
		}
	}
	switch len(nonNil) {
	case 0:
		return nil
	case 1:
		return nonNil[0]
	default:
		return tea.Batch(nonNil...)
	}
}

func (m Model) loadRuntimeSnapshotsCmd() tea.Cmd {
	manager := m.runtimeManager
	if manager == nil {
		return nil
	}
	return func() tea.Msg {
		return runtimeSnapshotsMsg{snapshots: manager.Snapshots()}
	}
}

func (m *Model) requestRuntimeSnapshotsRefreshCmd() tea.Cmd {
	if m.runtimeManager == nil {
		return nil
	}
	if m.runtimeRefreshInFlight {
		m.runtimeRefreshQueued = true
		return nil
	}
	m.runtimeRefreshInFlight = true
	return m.loadRuntimeSnapshotsCmd()
}

func (m *Model) finishRuntimeSnapshotsRefreshCmd() tea.Cmd {
	if !m.runtimeRefreshInFlight {
		return nil
	}
	if m.runtimeRefreshQueued {
		m.runtimeRefreshQueued = false
		return m.loadRuntimeSnapshotsCmd()
	}
	m.runtimeRefreshInFlight = false
	return nil
}

func cloneRuntimeSnapshots(snapshots []projectrun.Snapshot) map[string]projectrun.Snapshot {
	if len(snapshots) == 0 {
		return make(map[string]projectrun.Snapshot)
	}
	cloned := make(map[string]projectrun.Snapshot, len(snapshots))
	for _, snapshot := range snapshots {
		path := normalizeProjectPath(snapshot.ProjectPath)
		if path == "" {
			continue
		}
		snapshot.ProjectPath = path
		if existing, ok := cloned[path]; !ok || runtimeSnapshotPreferred(snapshot, existing) {
			cloned[path] = snapshot
		}
	}
	return cloned
}

func cloneRuntimeProcessSnapshots(snapshots []projectrun.Snapshot) []projectrun.Snapshot {
	if len(snapshots) == 0 {
		return nil
	}
	out := make([]projectrun.Snapshot, 0, len(snapshots))
	for _, snapshot := range snapshots {
		path := normalizeProjectPath(snapshot.ProjectPath)
		if path == "" {
			continue
		}
		snapshot.ProjectPath = path
		out = append(out, snapshot)
	}
	return out
}

func runtimeSnapshotPreferred(candidate, existing projectrun.Snapshot) bool {
	if candidate.Running != existing.Running {
		return candidate.Running
	}
	if candidate.Default != existing.Default {
		return candidate.Default
	}
	if candidate.StartedAt.Equal(existing.StartedAt) {
		return strings.TrimSpace(candidate.ID) < strings.TrimSpace(existing.ID)
	}
	return candidate.StartedAt.After(existing.StartedAt)
}

func runtimeRunningStateChanged(prev, next map[string]projectrun.Snapshot) bool {
	seen := make(map[string]struct{}, len(prev))
	for path, snapshot := range prev {
		seen[path] = struct{}{}
		if snapshot.Running != next[path].Running {
			return true
		}
	}
	for path, snapshot := range next {
		if _, ok := seen[path]; ok {
			continue
		}
		if snapshot.Running {
			return true
		}
	}
	return false
}

func normalizeProjectPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	return filepath.Clean(path)
}

func (m Model) currentSelectedProjectPath() string {
	if p, ok := m.selectedProject(); ok {
		return normalizeProjectPath(p.Path)
	}
	return ""
}

func (m Model) currentDetailTargetPath() string {
	if m.todoDialog != nil {
		if path := normalizeProjectPath(m.todoDialog.ProjectPath); path != "" {
			return path
		}
	}
	if p, ok := m.selectedProject(); ok {
		return normalizeProjectPath(p.Path)
	}
	return normalizeProjectPath(m.detail.Summary.Path)
}

func normalizeUpdateModel(m tea.Model) Model {
	switch mm := m.(type) {
	case Model:
		return mm
	case *Model:
		if mm == nil {
			panic("tui update returned nil *Model")
		}
		return *mm
	default:
		panic(fmt.Sprintf("tui update returned unsupported model type %T", m))
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.noteUIProgress("Update " + uiMessageLabel(msg))
	done := m.beginUIPhase("Update", m.currentLatencyProjectPath(), uiMessageLabel(msg))
	defer done()
	mdl, cmd := m.update(msg)
	mm := normalizeUpdateModel(mdl)
	mm.syncEmbeddedSessionIdleProtection()
	return mm, cmd
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok && key.String() == "alt+d" {
		if url := m.mobileServerStatus.DeskURL; url != "" {
			return m, m.openBrowserURLCmd(url, "open decision desk", "Opened decision desk")
		}
		m.status = "Decision desk unavailable. " + m.mobileServerStatus.Error
		return m, nil
	}
	if key, ok := msg.(tea.KeyMsg); ok && (m.reviewHumanBlock != 0 || key.String() == browserAttentionReviewKey) {
		if next, cmd, handled := m.updateHumanBlockAttention(key); handled {
			return next, cmd
		}
	}
	if next, cmd, handled := m.updateChatSearch(msg); handled {
		return next, cmd
	}
	switch v := msg.(type) {
	case humanBlocksPoll:
		return m, m.pollHumanBlocks()
	case humanBlocksLoaded:
		if v.err == nil {
			m.deskDecisions = v.decisions
		}
		if v.blocks != nil {
			changed := len(m.humanBlocks) != len(v.blocks)
			if !changed {
				for i, b := range v.blocks {
					if b.ID != m.humanBlocks[i].ID {
						changed = true
						break
					}
				}
			}
			firstArrival := len(m.humanBlocks) == 0
			m.humanBlocks = v.blocks
			// The durable prompt now owns this handoff, including its dismissal.
			// Keep a failed reveal available for retry or explicit takeover.
			if n := m.browserAttention; n != nil && !n.revealFailed() {
				for _, b := range v.blocks {
					if b.Project == n.ProjectPath && b.Key == n.ManagedBrowserSessionKey && b.Request == "browser:"+n.AttentionMessage {
						m.dismissBrowserAttentionNotification()
						break
					}
				}
			}
			visible := m.visibleHumanBlocks()
			if len(visible) == 0 {
				m.reviewHumanBlock = 0
			} else if m.reviewHumanBlock != 0 || (firstArrival && !m.codexVisible() && !m.commandMode && !m.settingsMode && !m.setupMode) {
				found := false
				for _, b := range visible {
					if b.ID == m.reviewHumanBlock {
						found = true
					}
				}
				if !found {
					m.reviewHumanBlock = visible[0].ID
				}
			}
			if changed {
				m.rebuildProjectList(m.currentSelectedProjectPath())
			}
		}
		if v.err != nil {
			m.appendBackgroundErrorLogEntry("Human block alert failed", v.err, "")
		}
		return m, tea.Tick(2*time.Second, func(time.Time) tea.Msg { return humanBlocksPoll{} })
	case humanBlockActionDone:
		m.resolvingHumanBlock = 0
		if v.err != nil {
			m.status = v.err.Error()
		} else {
			m.status = "Updated human block."
		}
		return m, nil
	}
	if msg, ok := msg.(controlContinuationsProcessedMsg); ok {
		m.controlContinuationsInFlight = false
		if msg.err != nil {
			m.appendBackgroundErrorLogEntry("Control continuation failed", msg.err, "")
		}
		return m, nil
	}
	if msg, ok := msg.(projectCollaborationApprovedMsg); ok {
		return m.applyProjectCollaborationApproved(msg)
	}
	if msg, ok := msg.(projectCollaborationsLoadedMsg); ok {
		if m.projectCollaborationDialog != nil && m.projectCollaborationDialog.project == msg.project {
			d := *m.projectCollaborationDialog
			d.busy = false
			d.errorText = ""
			if msg.err != nil {
				d.errorText = "Collaboration settings failed: " + msg.err.Error()
			} else {
				d.pairs = msg.pairs
				d.permissions = msg.permissions
			}
			d.selected = min(d.selected, max(0, len(d.pairs)+len(d.permissions)-1))
			m.projectCollaborationDialog = &d
		}
		return m, nil
	}
	if key, ok := msg.(tea.KeyMsg); ok && m.projectCollaborationDialog != nil {
		return m.updateProjectCollaborations(key)
	}
	if _, ok := msg.(tea.MouseMsg); ok && m.projectCollaborationDialog != nil {
		return m, nil
	}
	if result, ok := msg.(managersMsg); ok {
		return m.applyManagers(result)
	}
	if m.managersDialog != nil {
		switch key := msg.(type) {
		case tea.KeyMsg:
			return m.updateManagers(key)
		case tea.MouseMsg:
			return m, nil
		}
	}
	if msg, ok := msg.(wakeupsLoadedMsg); ok {
		return m.applyWakeupsLoaded(msg)
	}
	if msg, ok := msg.(engineerDeliveriesLoadedMsg); ok {
		if m.engineerDeliveriesDialog != nil {
			dialog := *m.engineerDeliveriesDialog
			dialog.items = msg.items
			dialog.err = msg.err
			dialog.busy = false
			dialog.selected = min(dialog.selected, max(0, len(m.displayableEngineerDeliveries(msg.items))-1))
			m.engineerDeliveriesDialog = &dialog
		}
		return m, nil
	}
	if m.engineerDeliveriesDialog != nil {
		if key, ok := msg.(tea.KeyMsg); ok {
			return m.updateEngineerDeliveries(key)
		}
		if _, ok := msg.(tea.MouseMsg); ok {
			return m, nil
		}
	}
	if loaded, ok := msg.(agentTaskTrashLoadedMsg); ok {
		return m.applyAgentTaskTrashLoaded(loaded)
	}
	if m.agentTaskTrash != nil && m.orphanedWorktreeInspection == nil {
		if key, ok := msg.(tea.KeyMsg); ok {
			return m.updateAgentTaskTrash(key)
		}
		if _, ok := msg.(tea.MouseMsg); ok {
			return m, nil
		}
	}
	if msg, ok := msg.(wakeupCanceledMsg); ok {
		return m.applyWakeupCanceled(msg)
	}
	if key, ok := msg.(tea.KeyMsg); ok && m.wakeupsDialog != nil {
		return m.updateWakeups(key)
	}
	if _, ok := msg.(tea.MouseMsg); ok && m.wakeupsDialog != nil {
		return m, nil
	}
	if _, ok := msg.(bossui.ExitMsg); ok {
		m.closeHelpChatMode("Chat hidden")
		return m, nil
	}
	if msg, ok := msg.(bossui.ControlInvocationConfirmedMsg); ok {
		if control.IsExternalOperationID(msg.Invocation.RequestID) && !msg.OperationRecorded {
			return m, m.recordExternalControlConfirmationCmd(msg)
		}
		return m.executeBossControlInvocation(msg)
	}
	if msg, ok := msg.(bossui.ControlInvocationCanceledMsg); ok {
		if control.IsExternalOperationID(msg.Invocation.RequestID) {
			return m, m.recordExternalControlCancellationCmd(msg)
		}
		return m, nil
	}
	if msg, ok := msg.(bossui.ControlInvocationResultMsg); ok &&
		control.IsExternalOperationID(msg.Invocation.RequestID) &&
		!msg.OperationRecorded {
		return m, m.recordExternalControlResultCmd(msg)
	}
	if msg, ok := msg.(externalControlConfirmationRecordedMsg); ok {
		if msg.err != nil {
			m.appendBackgroundErrorLogEntry("Agent control confirmation failed", msg.err, "")
			m.status = "Agent control confirmation failed: " + msg.err.Error()
			return m, nil
		}
		return m, func() tea.Msg { return msg.confirmed }
	}
	if msg, ok := msg.(externalControlResultRecordedMsg); ok {
		if msg.err != nil {
			m.appendBackgroundErrorLogEntry("Agent control result audit failed", msg.err, "")
		}
		return m, func() tea.Msg { return msg.result }
	}
	if msg, ok := msg.(externalControlCancellationRecordedMsg); ok {
		if msg.err != nil {
			m.appendBackgroundErrorLogEntry("Agent control cancellation audit failed", msg.err, "")
		} else if msg.operation.Status == control.OperationCanceled {
			m.status = "Agent control proposal canceled; no action was run"
		}
		return m, nil
	}
	if msg, ok := msg.(acceptedFollowUpPreviewRefreshedMsg); ok {
		return m.applyAcceptedFollowUpPreviewRefreshed(msg)
	}
	if msg, ok := msg.(externalControlProposalLoadedMsg); ok {
		return m.applyExternalControlProposalLoaded(msg)
	}
	if msg, ok := msg.(claudeAPIKeyWarningRequestedMsg); ok {
		return m.applyClaudeAPIKeyWarningRequested(msg)
	}
	if msg, ok := msg.(claudeAuthResultMsg); ok {
		return m.applyClaudeAuthResult(msg)
	}
	if msg, ok := msg.(claudeAuthSetupFinishedMsg); ok {
		return m.applyClaudeAuthSetupFinished(msg)
	}
	if m.claudeAuthDialog != nil {
		if key, ok := msg.(tea.KeyMsg); ok {
			return m.updateClaudeAuthDialog(key)
		}
		if _, ok := msg.(tea.MouseMsg); ok {
			return m, nil
		}
	}
	if key, ok := msg.(tea.KeyMsg); ok && m.claudeAPIKeyWarning != nil {
		return m.updateClaudeAPIKeyWarningMode(key)
	}
	if _, ok := msg.(tea.MouseMsg); ok && m.claudeAPIKeyWarning != nil {
		return m, nil
	}
	if key, ok := msg.(tea.KeyMsg); ok && m.externalControlConfirmation != nil {
		if m.externalControlReviewActive() {
			return m.updateExternalControlConfirmationMode(key)
		}
		if key.String() == externalControlReviewKey {
			return m.openExternalControlConfirmationReview()
		}
	}
	if _, ok := msg.(tea.MouseMsg); ok && m.externalControlReviewActive() {
		return m, nil
	}
	if key, ok := msg.(tea.KeyMsg); ok && m.quitConfirm != nil {
		return m.updateQuitConfirmMode(key)
	}
	if _, ok := msg.(tea.MouseMsg); ok && m.quitConfirm != nil {
		return m, nil
	}
	if key, ok := msg.(tea.KeyMsg); ok && m.busySessionReplacement != nil {
		return m.updateBusySessionReplacement(key)
	}
	if _, ok := msg.(tea.MouseMsg); ok && m.busySessionReplacement != nil {
		return m, nil
	}
	if msg, ok := msg.(bossTrackedTodoLoadedMsg); ok {
		return m.applyBossTrackedTodoLoaded(msg)
	}
	if msg, ok := msg.(bossAgentTaskCreatedMsg); ok {
		return m.applyBossAgentTaskCreated(msg)
	}
	if msg, ok := msg.(bossAgentTaskContinueLoadedMsg); ok {
		return m.applyBossAgentTaskContinueLoaded(msg)
	}
	if msg, ok := msg.(bossAgentTaskCloseLoadedMsg); ok {
		return m.applyBossAgentTaskCloseLoaded(msg)
	}
	if msg, ok := msg.(bossAgentTaskClosedMsg); ok {
		return m.applyBossAgentTaskClosed(msg)
	}
	if msg, ok := msg.(bossScratchTaskArchivedMsg); ok {
		return m.applyBossScratchTaskArchived(msg)
	}
	if msg, ok := msg.(bossProjectArchiveChangedMsg); ok {
		return m.applyBossProjectArchiveChanged(msg)
	}
	if msg, ok := msg.(todoOwnerRepairedMsg); ok {
		return m.applyTodoOwnerRepaired(msg)
	}
	if msg, ok := msg.(bossTodoCompletedMsg); ok {
		return m.applyBossTodoCompleted(msg)
	}
	if key, ok := msg.(tea.KeyMsg); ok && key.String() == "ctrl+l" {
		return m.beginTerminalRepair(false)
	}
	if msg, ok := msg.(bossProjectCreateAndStartEngineerCreatedMsg); ok {
		return m.applyBossProjectCreateAndStartEngineerCreated(msg)
	}
	if msg, ok := msg.(bossProjectCategorySetMsg); ok {
		return m.applyBossProjectCategorySet(msg)
	}
	if msg, ok := msg.(bossTodoWorktreeTodoCreatedMsg); ok {
		return m.applyBossTodoWorktreeTodoCreated(msg)
	}
	if msg, ok := msg.(bossTodoAddedMsg); ok {
		return m.applyBossTodoAdded(msg)
	}
	if msg, ok := msg.(bossTodoWorktreePreparedMsg); ok {
		return m.applyBossTodoWorktreePrepared(msg)
	}
	if msg, ok := msg.(bossLCAgentGoalPreparedMsg); ok {
		return m.applyBossLCAgentGoalPrepared(msg)
	}
	if msg, ok := msg.(bossui.GoalRunConfirmedMsg); ok {
		return m.executeBossGoalRun(msg)
	}
	if msg, ok := msg.(bossui.GoalRunResultMsg); ok {
		m = m.applyBossGoalRunResultToHost(msg)
	}
	if msg, ok := msg.(bossui.ControlInvocationResultMsg); ok {
		m = m.recordBossTrackedTodoFromControlResult(msg)
		if msg.Err != nil && !msg.OperationPending && !errors.Is(msg.Err, context.Canceled) {
			// Control failures set only the transient status line; keep the full
			// error reachable from /errors.
			m.appendErrorLogEntry("Control request failed", msg.Err, "")
		}
	}
	if msg, ok := msg.(helpChatHostNoticePersistedMsg); ok {
		if msg.err != nil {
			m.appendBackgroundErrorLogEntry("Chat notice save failed", msg.err, "")
		}
		return m, nil
	}
	if m.helpChatMode && bossui.IsMessage(msg) {
		return m.updateHelpChatModeMessage(msg)
	}
	if !m.helpChatMode && m.helpChatModelActive && bossui.IsBackgroundMessage(msg) {
		return m.updateHelpChatModeMessage(msg)
	}

	switch msg := msg.(type) {
	case gracefulQuitFinishedMsg:
		return m.applyGracefulQuitFinishedMsg(msg)
	case demoRecordingStartedMsg:
		return m.applyDemoRecordingStartedMsg(msg)
	case demoRecordingStoppedMsg:
		return m.applyDemoRecordingStoppedMsg(msg)
	case terminalHealthCheckMsg:
		return m.applyTerminalHealthCheckMsg(msg)
	case terminalRepairFinishedMsg:
		return m.applyTerminalRepairFinishedMsg(msg)
	case engineerMessageQueuedMsg:
		return m.applyEngineerMessageQueued(msg)
	case engineerMessagesLoadedMsg:
		return m.applyEngineerMessagesLoaded(msg)
	case engineerMessageClaimedMsg:
		return m.applyEngineerMessageClaimed(msg)
	case engineerMessageDeliveryRecordedMsg:
		return m.applyEngineerMessageDeliveryRecorded(msg)
	case engineerMessageReceiptRetryMsg:
		return m.applyEngineerMessageReceiptRetry(msg)
	case engineerDispatchReplyRoutedMsg:
		return m.applyEngineerDispatchReplyRouted(msg)
	case codexClipboardPasteMsg:
		return m.applyCodexClipboardPasteMsg(msg)
	case todoClipboardPasteMsg:
		return m.applyTodoClipboardPasteMsg(msg)
	case selfUpdateCheckMsg:
		return m.applySelfUpdateCheckMsg(msg)
	case selfUpdateInstallMsg:
		return m.applySelfUpdateInstallMsg(msg)
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ensureSelectionVisible()
		m.syncCommandInputWidth()
		m.syncTodoDialogSize()
		m.syncTodoEditorSize()
		m.syncCPURemediationEditorSize()
		m.syncDiffView(false)
		m.syncDetailViewport(false)
		m.syncCodexComposerSize()
		m.syncCodexViewport(false)
		m.syncRuntimeViewport(false)
		codexTranscriptCmd := m.requestVisibleCodexTranscriptRenderCmd()
		if m.helpChatMode {
			updated, bossCmd := m.updateHelpChatModeWindowSize()
			return updated, batchCmds(codexTranscriptCmd, bossCmd)
		}
		return m, codexTranscriptCmd
	case cursor.BlinkMsg:
		if m.claudeAuthDialog != nil {
			var cmd tea.Cmd
			m.claudeAuthDialog.Input, cmd = m.claudeAuthDialog.Input.Update(msg)
			return m, cmd
		}
		if m.skillsDialog != nil && m.skillsDialog.Editor != nil {
			e := m.skillsDialog.Editor
			var cmd tea.Cmd
			e.Fields[e.Focus], cmd = e.Fields[e.Focus].Update(msg)
			return m, cmd
		}
		if m.codexVisible() && m.codexInput.Focused() {
			var cmd tea.Cmd
			m.codexInput, cmd = m.codexInput.Update(msg)
			return m, cmd
		}
		return m, nil
	case tea.MouseMsg:
		if m.codexCleanupVisible() {
			return m.updateCodexCleanupMouse(msg)
		}
		if m.helpChatMode {
			return m.updateHelpChatModeMouse(msg)
		}
		if m.todoDialog != nil && (msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown) {
			return m.updateTodoDialogMouseScroll(msg)
		}
		if m.diffView != nil && m.diffView.hasFiles() {
			var cmd tea.Cmd
			m.diffView.contentViewport, cmd = m.diffView.contentViewport.Update(msg)
			m.updateDiffSelectionFromScroll()
			return m, cmd
		}
		if m.codexVisible() {
			// Try composer selection first (bottom area), then viewport.
			if cmd, handled := m.handleCodexComposerMouseSelection(msg); handled {
				return m, cmd
			}
			if cmd, handled := m.handleCodexMouseSelection(msg); handled {
				// Clear any stale composer selection when viewport drag starts.
				m.codexComposerSelection = textSelection{}
				return m, cmd
			}
			// Unhandled mouse event: finalize any pending drag (missed
			// release), clear selection, and only let scoped wheel presses
			// reach the transcript viewport.
			if m.codexSelection.dragging {
				m.finalizeCodexSelection()
			}
			if m.codexComposerSelection.dragging {
				m.finalizeCodexComposerSelection()
			}
			m.codexSelection = textSelection{}
			m.codexComposerSelection = textSelection{}
			if !codexMouseWheelPress(msg) {
				return m, nil
			}
			if codexHorizontalMouseWheel(msg) {
				return m, nil
			}
			var cmd tea.Cmd
			m.codexViewport, cmd = m.codexViewport.Update(msg)
			historyCmd := tea.Cmd(nil)
			if msg.Button == tea.MouseButtonWheelUp {
				historyCmd = m.maybeRequestOlderCodexHistoryAtViewportTop()
				if historyCmd == nil {
					m.maybeLoadFullCodexHistoryAtViewportTop()
				}
			}
			return m, batchCmds(cmd, historyCmd)
		}
		if m.dashboardStorageClicked(msg) {
			return m.openCodexCleanup()
		}
		return m, m.handleDashboardMouse(msg)
	case tea.KeyMsg:
		if m.helpChatMode {
			return m.updateHelpChatModeKey(msg)
		}
		if m.actionNoticeDialog != nil {
			return m.updateActionNoticeDialogMode(msg)
		}
		if m.selfUpdateDialog != nil {
			return m.updateSelfUpdateDialogMode(msg)
		}
		if m.attentionDialog != nil {
			return m.updateAttentionDialogMode(msg)
		}
		if m.bossSetupPrompt != nil {
			return m.updateBossSetupPromptMode(msg)
		}
		if m.codexArtifactPicker != nil {
			return m.updateCodexArtifactPickerMode(msg)
		}
		if m.codexLCAgentProviderSetup != nil {
			return m.updateCodexLCAgentProviderSetupMode(msg)
		}
		if m.codexModelPickerVisible() {
			return m.updateCodexModelPickerMode(msg)
		}
		if m.codexHandoffDialog != nil {
			return m.updateCodexHandoffDialogMode(msg)
		}
		if m.codexPickerVisible {
			return m.updateCodexPickerMode(msg)
		}
		if m.localModelPickerVisible {
			return m.updateLocalBackendModelPickerMode(msg)
		}
		if m.settingsLCAgentModelPicker != nil {
			return m.updateSettingsLCAgentModelPickerMode(msg)
		}
		if m.settingsAIBackendPickerVisible {
			return m.updateSettingsAIBackendPickerMode(msg)
		}
		if m.settingsBossChatPickerVisible {
			return m.updateSettingsBossChatBackendPickerMode(msg)
		}
		if m.settingsLCAgentProviderVisible {
			return m.updateSettingsLCAgentProviderPickerMode(msg)
		}
		if m.settingsBrowserPickerVisible {
			return m.updateSettingsBrowserAutomationPickerMode(msg)
		}
		if m.settingsLCAgentSearchPickerVisible {
			return m.updateSettingsLCAgentWebSearchPickerMode(msg)
		}
		if m.settingsChoicePicker != nil {
			return m.updateSettingsChoicePickerMode(msg)
		}
		if m.ignoredPickerVisible {
			return m.updateIgnoredPickerMode(msg)
		}
		if m.errorLogVisible {
			return m.updateErrorLogMode(msg)
		}
		if m.mobileDialogOpen {
			return m.updateMobileDialogMode(msg)
		}
		if m.cpuRemediationEditor != nil {
			return m.updateCPURemediationEditorMode(msg)
		}
		if m.cpuDialog != nil {
			return m.updateCPUDialogMode(msg)
		}
		if m.portsDialog != nil {
			return m.updatePortsDialogMode(msg)
		}
		if m.browsersDialog != nil {
			return m.updateBrowsersDialogMode(msg)
		}
		if m.processDialog != nil {
			return m.updateProcessDialogMode(msg)
		}
		if m.skillsDialog != nil {
			return m.updateSkillsDialogMode(msg)
		}
		if m.suspendedTurnDialog != nil {
			return m.updateSuspendedTurnResumeDialogMode(msg)
		}
		if m.cloneProjectDialog != nil {
			return m.updateCloneProjectMode(msg)
		}
		if m.newProjectDialog != nil {
			return m.updateNewProjectMode(msg)
		}
		if m.newTaskDialog != nil {
			return m.updateNewTaskDialogMode(msg)
		}
		if m.mergeConflictResolverProviderDialog != nil {
			return m.updateMergeConflictResolverProviderDialogMode(msg)
		}
		if m.renameDialog != nil {
			return m.updateRenameDialogMode(msg)
		}
		if m.runCommandDialog != nil {
			return m.updateRunCommandDialogMode(msg)
		}
		if m.staleWorktreeCleanupVisible() {
			return m.updateStaleWorktreeCleanupMode(msg)
		}
		if m.codexCleanupVisible() {
			return m.updateCodexCleanupMode(msg)
		}
		if m.worktreeRestore != nil {
			return m.updateWorktreeRestoreMode(msg)
		}
		if m.worktreeMergeRecoveryDialog != nil {
			return m.updateWorktreeMergeRecoveryDialogMode(msg)
		}
		if m.worktreeMergeConfirm != nil {
			return m.updateWorktreeMergeConfirmMode(msg)
		}
		if m.worktreePostMerge != nil {
			return m.updateWorktreePostMergeMode(msg)
		}
		if m.worktreeRemoveConfirm != nil {
			return m.updateWorktreeRemoveConfirmMode(msg)
		}
		if m.orphanedWorktreeInspection != nil {
			return m.updateOrphanedWorktreeInspectionMode(msg)
		}
		if m.repositoryIntegrityDialog != nil {
			return m.updateRepositoryIntegrityDialogMode(msg)
		}
		if m.scratchTaskAction != nil {
			return m.updateScratchTaskActionConfirmMode(msg)
		}
		if m.agentTaskAction != nil {
			return m.updateAgentTaskActionConfirmMode(msg)
		}
		if m.projectRemoveConfirm != nil {
			return m.updateProjectRemoveConfirmMode(msg)
		}
		if m.externalStopConfirm != nil {
			return m.updateExternalProcessStopConfirmMode(msg)
		}
		if m.todoDeleteConfirm != nil {
			return m.updateTodoDeleteConfirmMode(msg)
		}
		if m.todoExistingWorktree != nil {
			return m.updateTodoExistingWorktreeMode(msg)
		}
		if m.todoPendingLaunchDialog != nil {
			return m.updateTodoPendingLaunchDialogMode(msg)
		}
		if m.todoCopyDialog != nil {
			return m.updateTodoCopyDialogMode(msg)
		}
		if m.todoWorktreeEditor != nil {
			return m.updateTodoWorktreeEditorMode(msg)
		}
		if m.todoEditor != nil {
			return m.updateTodoEditorMode(msg)
		}
		if m.todoDialog != nil {
			return m.updateTodoDialogMode(msg)
		}
		if m.projectFilterDialog != nil {
			return m.updateProjectFilterMode(msg)
		}
		if m.categoryDialog != nil {
			return m.updateCategoryDialogMode(msg)
		}
		if m.archiveDialog != nil {
			return m.updateArchiveDialogMode(msg)
		}
		if m.gitStatusDialog != nil {
			return m.updateGitStatusDialogMode(msg)
		}
		if m.commitPreview != nil {
			return m.updateCommitPreviewMode(msg)
		}
		if m.commandMode {
			return m.updateCommandMode(msg)
		}
		if m.diffView != nil {
			return m.updateDiffMode(msg)
		}
		if m.codexVisible() {
			if m.browserAttentionReviewAvailable() && (m.browserAttention.Reviewing || msg.String() == browserAttentionReviewKey) {
				return m.updateBrowserAttentionMode(msg)
			}
			return m.updateCodexMode(msg)
		}
		if m.setupMode {
			return m.updateSetupMode(msg)
		}
		if m.settingsMode {
			return m.updateSettingsMode(msg)
		}
		if m.showPerf {
			return m.updatePerfMode(msg)
		}
		if m.showAIStats {
			return m.updateAIStatsMode(msg)
		}
		if m.browserAttention != nil {
			return m.updateBrowserAttentionMode(msg)
		}
		if m.questionNotify != nil {
			return m.updateQuestionNotifyMode(msg)
		}
		return m.updateNormalMode(msg)
	case mergeConflictResolveTargetMsg:
		return m.applyMergeConflictResolveTargetMsg(msg)
	case mergeConflictResolverProviderSavedMsg:
		return m.applyMergeConflictResolverProviderSavedMsg(msg)
	case repositoryIntegrityActionMsg:
		return m.applyRepositoryIntegrityActionMsg(msg)
	case worktreeMergeRecoveryTaskMsg:
		return m.applyWorktreeMergeRecoveryTaskMsg(msg)
	case mergeConflictResolverOpenedMsg:
		return m.applyMergeConflictResolverOpenedMsg(msg)
	case mergeConflictResolverUpdateMsg:
		return m.applyMergeConflictResolverUpdateMsg(msg)
	case startupAgentTasksMsg:
		return m.applyStartupAgentTasks(msg)
	case projectsMsg:
		m.flushExpiredPendingGitSummaries()
		reloadCmd := m.finishProjectsReloadCmd()
		// Ignore snapshots captured before a confirmed removal.
		if msg.removalRevision != m.projectRemovalRevision {
			if reloadCmd == nil {
				reloadCmd = m.requestProjectsReloadCmd()
			}
			return m, reloadCmd
		}
		if msg.err != nil {
			m.loading = false
			m.err = msg.err
			m.status = projectLoadFailedStatus(len(m.projects) > 0)
			m.finishNewTaskSelection(reloadCmd != nil, msg.err)
			return m, reloadCmd
		}
		startupEmptyCache := m.status == initialProjectsStatus && len(msg.projects) == 0 && len(msg.archivedProjects) == 0
		if !startupEmptyCache {
			m.loading = false
		}
		m.err = msg.filterErr
		selectedPath := ""
		if strings.TrimSpace(m.preferredSelectPath) != "" {
			selectedPath = strings.TrimSpace(m.preferredSelectPath)
			m.preferredSelectPath = ""
		} else if p, ok := m.selectedProject(); ok {
			selectedPath = p.Path
		}

		m.excludeProjectPatterns = append([]string(nil), msg.excludeProjectPatterns...)
		m.allProjects = m.prepareProjectAssessmentDisplays(msg.projects)
		m.archivedProjects = m.prepareProjectAssessmentDisplays(msg.archivedProjects)
		m.projectCategories = append([]model.ProjectCategory(nil), msg.categories...)
		if msg.managerProjectsErr == nil {
			m.managerOverviews = msg.managerOverviews
		}
		m.ensureSelectedCategoryTab()
		if msg.agentTaskErr == nil {
			m.applyAgentTaskSnapshot(msg.openAgentTasks, msg.agentTaskRevision)
			m.startupAgentTasksPending = false
			m.startupAgentTasksErr = nil
		}
		if msg.orphanedWorktreeErr == nil {
			m.orphanedWorktreesByRoot = msg.orphanedWorktreesByRoot
			m.orphanedCleanupKindByPath = msg.orphanedCleanupKindByPath
		}
		if msg.repositoryIntegrityErr == nil {
			m.repositoryIntegrityByRoot = msg.repositoryIntegrityByRoot
		}
		m.rebuildProjectList(selectedPath)
		m.reconcileMergeConflictResolverProjects()
		recoveredProjectLoad := m.status == projectLoadFailedStatus(true) || m.status == projectLoadFailedStatus(false)
		if !startupEmptyCache && (strings.TrimSpace(m.status) == "" || m.status == initialProjectsStatus || recoveredProjectLoad || len(m.projects) == 0) {
			m.status = loadedProjectsStatus(len(m.projects), m.sortMode, m.visibility, m.projectFilter)
		}
		m.finishNewTaskSelection(reloadCmd != nil, nil)
		if len(m.projects) > 0 {
			m.syncDetailViewport(false)
			return m, batchCmds(reloadCmd, m.requestSelectedProjectDetailViewCmd(), m.requestProcessScanCmd(""))
		}
		m.detail = model.ProjectDetail{}
		m.syncDetailViewport(true)
		return m, reloadCmd
	case agentTaskEngineerReturnedMsg:
		if strings.TrimSpace(msg.projectPath) != "" && msg.snapshot.Started {
			m.storeCodexSnapshot(msg.projectPath, msg.snapshot)
		}
		if msg.superseded {
			if msg.task.ID != "" {
				m.upsertOpenAgentTask(msg.task)
			}
			label := strings.TrimSpace(msg.label)
			if label == "" {
				label = strings.TrimSpace(msg.taskID)
			}
			m.status = "Agent task " + label + ": earlier result superseded by a follow-up"
			return m, nil
		}
		if msg.err != nil {
			m.status = fmt.Sprintf("Agent task %s handoff failed: %v", msg.taskID, msg.err)
			notice := bossEngineerCompletionNotice(msg.label, msg.summary) + "\n\nI couldn't save that review handoff: " + msg.err.Error()
			var cmd tea.Cmd
			m, cmd = m.recordBossHostNotice(bossHostNotice{Content: notice, AnnounceInChat: true})
			return m, cmd
		}
		if msg.callbackErr != nil {
			m.appendBackgroundErrorLogEntry("Agent task result callback failed", msg.callbackErr, msg.projectPath)
		}
		m.upsertOpenAgentTask(msg.task)
		label := strings.TrimSpace(msg.label)
		if label == "" {
			label = strings.TrimSpace(msg.taskID)
		}
		if label == "" {
			label = "agent task"
		}
		if msg.task.Workflow.Enabled {
			m.status = "Agent task " + label + ": " + agentTaskListStatus(msg.task)
			return m, m.requestEngineerMessagesPollCmd()
		}
		m.status = "Agent task " + label + " needs your call"
		var cmd tea.Cmd
		m, cmd = m.recordBossHostNotice(bossHostNotice{Content: msg.notice, AnnounceInChat: true, Handoff: msg.handoff})
		if m.helpChatMode {
			cmd = batchCmds(cmd, m.helpChatModel.RefreshCmd())
		}
		return m, batchCmds(cmd, m.requestEngineerMessagesPollCmd())
	case bossEngineerReturnedMsg:
		if strings.TrimSpace(msg.projectPath) != "" && msg.snapshot.Started {
			m.storeCodexSnapshot(msg.projectPath, msg.snapshot)
		}
		var cmd tea.Cmd
		m, cmd = m.recordBossHostNotice(bossHostNotice{Content: msg.notice, AnnounceInChat: true, Handoff: msg.handoff})
		return m, cmd
	case recentProjectParentsMsg:
		if msg.err == nil {
			m.newProjectRecentParents = append([]string(nil), msg.paths...)
		}
		return m, nil
	case newProjectPreviewMsg:
		if m.newProjectDialog == nil || msg.seq != m.newProjectDialog.PreviewSeq {
			return m, nil
		}
		m.newProjectDialog.Preview = msg.preview
		m.newProjectDialog.PreviewPending = false
		return m, nil
	case newProjectPathSuggestionsMsg:
		if m.newProjectDialog == nil || msg.seq != m.newProjectDialog.PathSuggestionSeq {
			return m, nil
		}
		m.newProjectDialog.PathSuggestionItems = append([]newProjectPathSuggestion(nil), msg.result.Suggestions...)
		m.newProjectDialog.PathSuggestionHidden = msg.result.HiddenCount
		m.newProjectDialog.PathInput.SetSuggestions(newProjectPathSuggestionStrings(msg.result.Suggestions))
		m.newProjectDialog.PathSuggestionsPending = false
		return m, nil
	case cloneProjectPreviewMsg:
		if m.cloneProjectDialog == nil || msg.seq != m.cloneProjectDialog.PreviewSeq {
			return m, nil
		}
		m.cloneProjectDialog.Preview = msg.preview
		m.cloneProjectDialog.PreviewPending = false
		m.cloneProjectDialog.PreviewError = ""
		if msg.err != nil {
			m.cloneProjectDialog.PreviewError = msg.err.Error()
		}
		return m, nil
	case cloneProjectPathSuggestionsMsg:
		if m.cloneProjectDialog == nil || msg.seq != m.cloneProjectDialog.PathSuggestionSeq {
			return m, nil
		}
		m.cloneProjectDialog.PathSuggestionItems = append([]newProjectPathSuggestion(nil), msg.result.Suggestions...)
		m.cloneProjectDialog.PathSuggestionHidden = msg.result.HiddenCount
		m.cloneProjectDialog.PathInput.SetSuggestions(newProjectPathSuggestionStrings(msg.result.Suggestions))
		m.cloneProjectDialog.PathSuggestionsPending = false
		return m, nil
	case setupSnapshotMsg:
		m.setupChecked = true
		m.setupLoading = false
		m.setupSnapshot = msg.snapshot
		if msg.openOnStartup && msg.snapshot.NeedsSetup() {
			return m, m.openQuickSetupSettingsMode(false)
		}
		return m, nil
	case newProjectResultMsg:
		if m.newProjectDialog != nil {
			m.newProjectDialog.Submitting = false
		}
		if msg.err != nil {
			m.reportError("Project setup failed", msg.err, "")
			return m, nil
		}
		m.err = nil
		m.newProjectRecentParents = append([]string(nil), msg.result.RecentParentPaths...)
		m.newProjectDialog = nil
		m.focusedPane = focusProjects
		m.preferredSelectPath = msg.result.ProjectPath
		provider := explicitEmbeddedProvider(msg.provider)
		if provider != "" {
			m.rememberEmbeddedProvider(provider)
			m.setEmbeddedLaunchProviderOverride(msg.result.ProjectPath, provider)
		}
		switch msg.result.Action {
		case service.CreateOrAttachProjectCreated:
			if msg.result.GitRepoCreated {
				m.status = "Project created, git initialized, and added to the list"
			} else {
				m.status = "Project created and added to the list"
			}
		case service.CreateOrAttachProjectAdded:
			if msg.result.NameDerivedFromPath {
				m.status = fmt.Sprintf("Existing folder added to the list using %q as the project name", msg.result.ProjectName)
			} else {
				m.status = "Existing folder added to the list"
			}
		default:
			if msg.result.NameDerivedFromPath {
				m.status = fmt.Sprintf("Project already in the list as %q", msg.result.ProjectName)
			} else {
				m.status = "Project already in the list"
			}
		}
		if provider != "" {
			m.status += "; Enter opens " + provider.Label()
		}
		return m, m.requestProjectInvalidationCmd(invalidateProjectStructure(""))
	case cloneProjectResultMsg:
		return m.applyCloneProjectResultMsg(msg)
	case newTaskResultMsg:
		return m.applyNewTaskResultMsg(msg)
	case cpuRemediationTaskCreatedMsg:
		return m.applyCPURemediationTaskCreatedMsg(msg)
	case detailMsg:
		reloadCmd := m.finishDetailReloadCmd(msg.path)
		selectedReloadCmd := m.finishSelectedDetailReloadCmd(msg.path)
		followUp := batchCmds(reloadCmd, selectedReloadCmd)
		m.rememberDetailReloadResult(msg.path, msg.err)
		if targetPath := m.currentDetailTargetPath(); targetPath != "" && normalizeProjectPath(msg.path) != targetPath {
			return m, followUp
		}
		m.err = msg.err
		if msg.err == nil {
			m.detail = msg.detail
			m.syncTodoDialogSelection()
			m.syncDetailViewport(false)
		}
		return m, followUp
	case selectedDetailReloadMsg:
		if msg.seq != m.selectedDetailRequestSeq || normalizeProjectPath(msg.path) != m.currentDetailTargetPath() {
			return m, nil
		}
		return m, m.requestSelectedDetailReloadCmd(msg.path, msg.seq)
	case projectSummaryMsg:
		reloadCmd := m.finishProjectSummaryReloadCmd(msg.path)
		if msg.removalRevision != m.projectRemovalRevision {
			return m, reloadCmd
		}
		m.clearExpiredPendingGitSummaryForPath(msg.path)
		if msg.err != nil {
			m.err = msg.err
			return m, reloadCmd
		}
		selectedPath := ""
		if p, ok := m.selectedProject(); ok {
			selectedPath = p.Path
		}
		if msg.found {
			m.loading = false
			m.upsertProjectSummary(m.prepareProjectAssessmentDisplay(msg.summary))
			m.reconcileMergeConflictResolverProject(msg.summary)
			m.syncWorktreeMergeConfirmFromProjects(msg.path)
		} else {
			m.removeProjectSummary(msg.path)
			m.syncWorktreeMergeConfirmFromProjects(msg.path)
			if filepath.Clean(selectedPath) == filepath.Clean(strings.TrimSpace(msg.path)) {
				selectedPath = ""
			}
		}
		m.rebuildProjectList(selectedPath)
		if len(m.projects) > 0 && strings.TrimSpace(m.detail.Summary.Path) == "" {
			m.syncDetailViewport(false)
			return m, batchCmds(reloadCmd, m.requestSelectedProjectDetailViewCmd())
		}
		if len(m.projects) == 0 {
			m.detail = model.ProjectDetail{}
			m.syncDetailViewport(true)
		}
		return m, reloadCmd
	case projectSessionSeenMsg:
		if msg.err != nil {
			m.reportError("Could not mark session as read", msg.err, msg.path)
			return m, nil
		}
		return m, m.requestProjectInvalidationCmd(msg.refresh)
	case projectLastOpenedAgentSavedMsg:
		if msg.err != nil {
			m.appendBackgroundErrorLogEntry("Could not remember the opened agent", msg.err, msg.path)
		}
		return m, nil
	case embeddedSessionActivityRecordedMsg:
		followUp := m.finishEmbeddedSessionActivityRecordCmd(msg)
		if msg.err != nil {
			m.reportError("Embedded session activity update failed", msg.err, msg.projectPath)
			return m, followUp
		}
		return m, followUp
	case projectStatusRefreshedMsg:
		if worktreeMergeConfirmTracksPath(m.worktreeMergeConfirm, msg.projectPath) &&
			worktreeMergeConfirmRefreshing(m.worktreeMergeConfirm) {
			if msg.err != nil {
				m.worktreeMergeConfirm.ErrorMessage = "Could not refresh live git status: " + msg.err.Error()
			}
			if worktreeMergeConfirmMarkRefreshDone(m.worktreeMergeConfirm, msg.projectPath) {
				m.worktreeMergeConfirm.Busy = false
				m.worktreeMergeConfirm.BusyMessage = ""
			}
			m.status = worktreeMergeConfirmStatus(m.worktreeMergeConfirm)
		}
		if msg.err != nil {
			m.failMergeConflictResolverRefresh(msg.projectPath, msg.err)
			m.reportError("Project status refresh failed", msg.err, msg.projectPath)
			return m, nil
		}
		return m, m.requestProjectInvalidationCmd(invalidateProjectData(msg.projectPath))
	case scanMsg:
		reloadCmd := m.finishScanCmd()
		m.loading = false
		if msg.err != nil {
			m.reportError("Scan failed", msg.err, "")
			return m, reloadCmd
		}
		m.startupScanCompleted = true
		m.status = scanCompleteStatus(msg.report)
		suspendedTurnsCmd := tea.Cmd(nil)
		if !m.suspendedTurnChecked {
			suspendedTurnsCmd = m.loadSuspendedTurnResumeChoicesCmd()
		}
		return m, batchCmds(reloadCmd, m.requestProjectInvalidationCmd(invalidateProjectStructure("")), suspendedTurnsCmd)
	case suspendedTurnResumeChoicesMsg:
		return m.applySuspendedTurnResumeChoicesMsg(msg)
	case restartIntentsAcknowledgedMsg:
		if msg.err != nil {
			m.appendBackgroundErrorLogEntry("Interrupted turn acknowledgement failed", msg.err, "")
		}
		return m, nil
	case commitPreviewMsg:
		if msg.requestID != 0 && msg.requestID != m.commitPreviewRequestID {
			return m, nil
		}
		m.clearPendingGitSummary(msg.projectPath)
		m.diffView = nil
		m.commitPreviewRefreshing = false
		if msg.err != nil {
			var noChangesErr service.NoChangesToCommitError
			if errors.As(msg.err, &noChangesErr) {
				dialog := gitStatusDialogFromNoChanges(noChangesErr)
				m.err = nil
				m.gitStatusDialog = &dialog
				m.gitStatusApplying = false
				m.commitPreview = nil
				m.commitTodoCompletions = nil
				m.commitPreviewMessageOverride = ""
				m.commitApplying = false
				m.status = gitStatusDialogReadyStatus(dialog)
				if msg.refreshedProjectState {
					return m, m.requestProjectInvalidationCmd(invalidateProjectData(noChangesErr.ProjectPath))
				}
				return m, m.refreshProjectStatusCmd(noChangesErr.ProjectPath)
			}
			var submoduleErr service.SubmoduleAttentionError
			if errors.As(msg.err, &submoduleErr) {
				dialog := gitStatusDialogFromSubmoduleAttention(submoduleErr, msg.intent, msg.message)
				m.err = nil
				m.gitStatusDialog = &dialog
				m.gitStatusApplying = false
				m.commitPreview = nil
				m.commitTodoCompletions = nil
				m.commitPreviewMessageOverride = ""
				m.commitApplying = false
				m.status = gitStatusDialogReadyStatus(dialog)
				return m, m.refreshProjectStatusCmd(submoduleErr.ProjectPath)
			}
			var submoduleResolvedErr service.SubmoduleResolvedNoParentChangesError
			if errors.As(msg.err, &submoduleResolvedErr) {
				dialog := gitStatusDialogFromSubmoduleResolved(submoduleResolvedErr)
				m.err = nil
				m.gitStatusDialog = &dialog
				m.gitStatusApplying = false
				m.commitPreview = nil
				m.commitTodoCompletions = nil
				m.commitPreviewMessageOverride = ""
				m.commitApplying = false
				m.status = gitStatusDialogReadyStatus(dialog)
				return m, m.refreshProjectStatusCmd(submoduleResolvedErr.ProjectPath)
			}
			m.reportError("Commit preview failed", msg.err, msg.projectPath)
			m.gitStatusDialog = nil
			m.gitStatusApplying = false
			m.commitPreview = nil
			m.commitTodoCompletions = nil
			m.commitPreviewMessageOverride = ""
			m.commitApplying = false
			return m, nil
		}
		m.err = nil
		m.gitStatusDialog = nil
		m.gitStatusApplying = false
		var backgroundError errorLogAppendResult
		if errText := strings.TrimSpace(msg.preview.CommitMessageError); errText != "" {
			previouslyLogged := m.commitPreview != nil &&
				m.commitPreview.StateHash == msg.preview.StateHash &&
				strings.TrimSpace(m.commitPreview.CommitMessageError) == errText
			if !previouslyLogged {
				backgroundError = m.appendBackgroundErrorLogEntry("Commit message fallback used", errors.New(errText), msg.projectPath)
			}
		}
		m.commitPreview = &msg.preview
		m.commitPreviewMessageOverride = msg.message
		m.commitApplying = false
		m.commitTodoCompletions = buildCommitTodoItems(msg.preview.SuggestedTodos)
		m.commitTodoSelected = 0
		if backgroundError.Escalated {
			m.status = errorStatusWithHint(backgroundError.Status)
		} else {
			m.status = commitPreviewReadyStatus(msg.preview)
		}
		return m, nil
	case diffPreviewMsg:
		if m.diffView == nil {
			return m, nil
		}
		m.clearPendingGitSummary(m.diffView.ProjectPath)
		m.diffView.loading = false
		if msg.err != nil {
			var noDiffErr service.NoDiffChangesError
			if errors.As(msg.err, &noDiffErr) {
				m.err = nil
				m.rememberEmbeddedSidebarCleanDiff(noDiffErr.ProjectPath, noDiffErr.ProjectName, noDiffErr.Branch)
				m.diffView.preview = &service.DiffPreview{
					ProjectPath: noDiffErr.ProjectPath,
					ProjectName: noDiffErr.ProjectName,
					Branch:      noDiffErr.Branch,
				}
				m.diffView.selected = 0
				m.diffView.offset = 0
				m.diffView.resetRenderCache()
				m.syncDiffView(true)
				m.status = diffViewReadyStatus(*m.diffView)
				return m, m.refreshProjectStatusCmd(noDiffErr.ProjectPath)
			}
			m.diffView = nil
			m.reportError("Diff preview failed", msg.err, "")
			return m, nil
		}
		m.err = nil
		m.rememberEmbeddedSidebarDiffPreview(msg.preview)
		m.diffView.preview = &msg.preview
		m.diffView.selected = 0
		m.diffView.offset = 0
		m.diffView.resetRenderCache()
		m.syncDiffView(true)
		m.status = diffViewReadyStatus(*m.diffView)
		return m, nil
	case diffStageToggleMsg:
		if m.diffView == nil {
			return m, nil
		}
		m.diffView.loading = false
		if msg.err != nil {
			var noDiffErr service.NoDiffChangesError
			if errors.As(msg.err, &noDiffErr) {
				m.err = nil
				m.rememberEmbeddedSidebarCleanDiff(noDiffErr.ProjectPath, noDiffErr.ProjectName, noDiffErr.Branch)
				m.diffView.preview = &service.DiffPreview{
					ProjectPath: noDiffErr.ProjectPath,
					ProjectName: noDiffErr.ProjectName,
					Branch:      noDiffErr.Branch,
				}
				m.diffView.selected = 0
				m.diffView.offset = 0
				m.diffView.resetRenderCache()
				m.syncDiffView(true)
				m.status = diffViewReadyStatus(*m.diffView)
				return m, m.refreshProjectStatusCmd(noDiffErr.ProjectPath)
			}
			m.reportError("Diff staging failed", msg.err, "")
			return m, nil
		}
		m.err = nil
		m.rememberEmbeddedSidebarDiffPreview(msg.preview)
		m.diffView.preview = &msg.preview
		m.diffView.selected = diffPreviewStagedSelectionIndex(msg.preview.Files, msg.path, msg.originalPath, m.diffView.selected, msg.selectStaged)
		m.diffView.resetRenderCache()
		m.syncDiffView(true)
		if strings.TrimSpace(msg.status) != "" {
			m.status = msg.status
		} else {
			m.status = diffViewReadyStatus(*m.diffView)
		}
		return m, nil
	case actionMsg:
		m.gitStatusApplying = false
		m.gitStatusDialog = nil
		m.commitApplying = false
		m.commitPreviewRefreshing = false
		if msg.finishPull {
			m.finishPendingPull(msg.projectPath)
		}
		if msg.clearPendingGitSummary {
			if msg.err != nil {
				m.clearPendingGitSummary(msg.projectPath)
			} else {
				m.expirePendingGitSummaryOnRefresh(msg.projectPath)
			}
		}
		m.commitPreview = nil
		m.commitTodoCompletions = nil
		m.commitPreviewMessageOverride = ""
		m.diffView = nil
		if msg.err != nil {
			m.reportError("Action failed", msg.err, msg.projectPath)
			if msg.refresh.kind != projectInvalidationNone {
				return m, m.requestProjectInvalidationCmd(msg.refresh)
			}
			return m, nil
		}
		m.status = msg.status
		if strings.TrimSpace(msg.selectPath) != "" {
			m.preferredSelectPath = strings.TrimSpace(msg.selectPath)
		}
		if msg.refresh.kind != projectInvalidationNone {
			return m, m.requestProjectInvalidationCmd(msg.refresh)
		}
		return m, m.requestProjectInvalidationCmd(invalidateProjectScan("", false))
	case browserOpenMsg:
		if msg.browserLeaseSnapshotSet {
			m.browserLeaseSnapshot = msg.browserLeaseSnapshot
		}
		if msg.managedBrowserStateSet {
			if msg.managedBrowserState.UpdatedAt.IsZero() {
				msg.managedBrowserState.UpdatedAt = m.currentTime()
			}
			m.rememberManagedBrowserState(msg.managedBrowserState)
		} else if msg.managedBrowserProbe && !msg.managedBrowserProbeLive {
			m.markManagedBrowserStateGone(msg.managedBrowserSessionKey)
		}
		if msg.err != nil {
			m.reportError("Open failed", msg.err, msg.projectPath)
			if strings.TrimSpace(msg.managedBrowserSessionKey) != "" {
				m.restoreBrowserAttentionAfterRevealFailure(msg)
			}
			return m, nil
		}
		m.err = nil
		m.status = msg.status
		if msg.managedBrowserStateSet {
			m.appendManagedBrowserPreflightWarning(msg.managedBrowserState)
		}
		if m.helpChatMode && strings.TrimSpace(msg.status) != "" {
			var hostCmd tea.Cmd
			m, hostCmd = m.updateBossHostNotice("Browser handoff: " + strings.TrimSpace(msg.status))
			return m, hostCmd
		}
		return m, nil
	case managedBrowserStateMsg:
		if msg.err == nil {
			m.finishManagedBrowserStateRead(msg.sessionKey)
			m.rememberManagedBrowserState(msg.state)
			m.appendManagedBrowserPreflightWarning(msg.state)
			m.redetectBrowserAttentionForManagedSession(msg.sessionKey)
		} else {
			if msg.retryable && msg.retryAttemptsRemaining > 0 {
				return m, m.delayedReadManagedBrowserStateCmd(msg.sessionKey, msg.retryAttemptsRemaining-1)
			}
			m.finishManagedBrowserStateRead(msg.sessionKey)
			m.markManagedBrowserStateGone(msg.sessionKey)
		}
		return m, nil
	case codexArtifactPreviewMsg:
		return m.applyCodexArtifactPreviewMsg(msg)
	case codexArtifactLinkScanMsg:
		return m.applyCodexArtifactLinkScanMsg(msg)
	case runtimeOutputCopyMsg:
		return m.applyRuntimeOutputCopyMsg(msg)
	case codexManualCommandCopyMsg:
		return m.applyCodexManualCommandCopyMsg(msg)
	case runtimeActionMsg:
		if msg.err != nil {
			m.reportError("Runtime action failed", msg.err, msg.projectPath)
			return m, nil
		}
		m.err = nil
		if strings.TrimSpace(msg.status) != "" {
			m.status = msg.status
		}
		selectedPath := msg.projectPath
		if selectedPath == "" {
			if p, ok := m.selectedProject(); ok {
				selectedPath = p.Path
			}
		}
		m.rebuildProjectList(selectedPath)
		m.syncRuntimeViewport(false)
		return m, m.requestRuntimeSnapshotsRefreshCmd()
	case externalProcessStopMsg:
		if m.externalStopConfirm != nil && m.externalStopConfirm.PID == msg.pid {
			m.externalStopConfirm.Submitting = false
		}
		if msg.err != nil {
			m.reportError("External process stop failed", msg.err, msg.projectPath)
			return m, nil
		}
		m.externalStopConfirm = nil
		m.err = nil
		if strings.TrimSpace(msg.status) != "" {
			m.status = msg.status
		}
		selectedPath := msg.projectPath
		if selectedPath == "" {
			if p, ok := m.selectedProject(); ok {
				selectedPath = p.Path
			}
		}
		m.rebuildProjectList(selectedPath)
		m.syncRuntimeViewport(false)
		return m, batchCmds(m.requestProcessScanCmd(msg.projectPath), m.requestRuntimeSnapshotsRefreshCmd())
	case runtimeSnapshotsMsg:
		reloadCmd := m.finishRuntimeSnapshotsRefreshCmd()
		prevSnapshots := m.runtimeSnapshots
		m.runtimeProcessSnapshots = cloneRuntimeProcessSnapshots(msg.snapshots)
		m.runtimeSnapshots = cloneRuntimeSnapshots(msg.snapshots)
		selectedPath := ""
		if p, ok := m.selectedProject(); ok {
			selectedPath = p.Path
		}
		if runtimeRunningStateChanged(prevSnapshots, m.runtimeSnapshots) {
			m.rebuildProjectList(selectedPath)
		}
		m.syncRuntimeViewport(false)
		return m, reloadCmd
	case processScanMsg:
		return m, m.applyProcessScanMsg(msg)
	case managedBrowsersListedMsg:
		return m.applyManagedBrowsersListedMsg(msg)
	case managedBrowserClosedMsg:
		return m.applyManagedBrowserClosedMsg(msg)
	case relatedChatsLoadedMsg:
		return m.applyRelatedChatsLoaded(msg)
	case embeddedSidebarDiffPreviewMsg:
		return m.applyEmbeddedSidebarDiffPreviewMsg(msg)
	case hostwatch.Snapshot:
		m.hostWatchBusy = false
		m.hostWatch = msg
		return m, nil
	case cpuSnapshotMsg:
		return m, m.applyCPUSnapshotMsg(msg)
	case skillsInventoryMsg:
		return m.applySkillsInventoryMsg(msg)
	case integrationAppliedMsg:
		return m.applyIntegrationResult(msg)
	case projectRenamedMsg:
		return m.applyProjectRenamed(msg)
	case runCommandSavedMsg:
		if m.runCommandDialog != nil && m.runCommandDialog.ProjectPath == msg.projectPath {
			m.runCommandDialog.Submitting = false
		}
		if msg.err != nil {
			m.reportError("Run command save failed", msg.err, msg.projectPath)
			return m, nil
		}
		m.closeRunCommandDialog("")
		m.applyRunCommandSavedLocal(msg.projectPath, msg.command)
		refreshCmd := m.requestProjectInvalidationCmd(invalidateProjectData(msg.projectPath))
		if strings.TrimSpace(msg.command) != "" && msg.startAfter {
			return m, batchCmds(refreshCmd, m.startProjectRuntimeCmd(msg.projectPath, msg.command))
		} else {
			m.status = "Saved run command"
		}
		return m, refreshCmd
	case runCommandSuggestionMsg:
		dialog := m.runCommandDialog
		if dialog == nil || filepath.Clean(dialog.ProjectPath) != filepath.Clean(msg.projectPath) || dialog.SuggestionSeq != msg.seq {
			return m, nil
		}
		dialog.SuggestionPending = false
		dialog.SuggestionChecked = true
		if msg.err != nil {
			dialog.SuggestionError = strings.TrimSpace(msg.err.Error())
			return m, nil
		}
		dialog.SuggestionError = ""
		dialog.CommandSuggestions = append([]projectrun.Suggestion(nil), msg.suggestions...)
		commands := make([]string, 0, len(dialog.CommandSuggestions))
		for _, suggestion := range dialog.CommandSuggestions {
			if command := strings.TrimSpace(suggestion.Command); command != "" {
				commands = append(commands, command)
			}
		}
		if len(commands) == 0 {
			return m, m.refreshRunCommandAutocomplete()
		}
		if strings.TrimSpace(dialog.Input.Value()) == "" {
			dialog.Input.SetValue(commands[0])
			dialog.Input.CursorEnd()
		}
		return m, m.refreshRunCommandAutocomplete()
	case runCommandPathEntriesMsg:
		dialog := m.runCommandDialog
		if dialog == nil || filepath.Clean(dialog.ProjectPath) != filepath.Clean(msg.projectPath) {
			return m, nil
		}
		ensureRunCommandPathMaps(dialog)
		if dialog.PathLoadingDirectories[msg.directory] != msg.seq {
			return m, nil
		}
		delete(dialog.PathLoadingDirectories, msg.directory)
		if msg.err != nil {
			dialog.PathDirectoryErrors[msg.directory] = strings.TrimSpace(msg.err.Error())
		} else {
			delete(dialog.PathDirectoryErrors, msg.directory)
			dialog.PathEntries[msg.directory] = append([]projectrun.PathCompletionEntry(nil), msg.entries...)
			dialog.PathLoadedDirectories[msg.directory] = true
		}
		return m, m.refreshRunCommandAutocomplete()
	case todoActionMsg:
		if m.todoCopyDialog != nil && m.todoCopyDialog.ProjectPath == msg.projectPath && msg.err != nil {
			m.todoCopyDialog.Submitting = false
		}
		if msg.err != nil {
			m.reportError("TODO action failed", msg.err, msg.projectPath)
			if m.todoDialog != nil && filepath.Clean(strings.TrimSpace(m.todoDialog.ProjectPath)) == filepath.Clean(strings.TrimSpace(msg.projectPath)) {
				m.todoDialog.Busy = false
			}
			if m.todoPendingSave != nil && filepath.Clean(strings.TrimSpace(m.todoPendingSave.ProjectPath)) == filepath.Clean(strings.TrimSpace(msg.projectPath)) {
				return m, m.reopenPendingTodoEditor()
			}
			if m.todoEditor != nil {
				m.todoEditor.Submitting = false
			}
			return m, nil
		}
		if m.todoDialog != nil && filepath.Clean(strings.TrimSpace(m.todoDialog.ProjectPath)) == filepath.Clean(strings.TrimSpace(msg.projectPath)) {
			m.todoDialog.Busy = false
		}
		if m.todoPendingSave != nil && filepath.Clean(strings.TrimSpace(m.todoPendingSave.ProjectPath)) == filepath.Clean(strings.TrimSpace(msg.projectPath)) {
			delete(m.todoEditorDrafts, todoEditorKey{m.todoPendingSave.ProjectPath, m.todoPendingSave.TodoID})
			m.todoPendingSave = nil
		}
		if msg.ownerPath != "" && msg.ownerPath != msg.projectPath && m.todoDialog != nil && m.todoDialog.ProjectPath == msg.projectPath {
			// The owner may be outside the current project filter. Show the
			// saved TODO's backlog without changing the selected checkout.
			m.todoDialog.ProjectPath = msg.ownerPath
			m.todoDialog.ProjectName = filepath.Base(msg.ownerPath)
			m.todoDialog.Selected, m.todoDialog.Offset = 0, 0
		}
		m.todoDeleteConfirm = nil
		m.err = nil
		if strings.TrimSpace(msg.status) != "" {
			m.status = msg.status
		}
		if msg.ownerPath != "" && msg.ownerPath != msg.projectPath {
			return m, batchCmds(m.requestProjectInvalidationCmd(invalidateProjectData(msg.ownerPath)), m.requestProjectInvalidationCmd(invalidateProjectData(msg.projectPath)))
		}
		return m, m.requestProjectInvalidationCmd(invalidateProjectData(msg.projectPath))
	case scratchTaskActionMsg:
		if msg.err != nil {
			if m.scratchTaskAction != nil && filepath.Clean(strings.TrimSpace(m.scratchTaskAction.ProjectPath)) == filepath.Clean(strings.TrimSpace(msg.projectPath)) {
				m.scratchTaskAction.Submitting = false
			}
			m.reportError("Scratch task action failed", msg.err, msg.projectPath)
			return m, nil
		}
		m.scratchTaskAction = nil
		m.err = nil
		m.preferredSelectPath = strings.TrimSpace(msg.selectPath)
		if strings.TrimSpace(msg.status) != "" {
			m.status = msg.status
		}
		return m, m.requestProjectInvalidationCmd(invalidateProjectStructure(""))
	case agentTaskActionMsg:
		if msg.err != nil {
			if m.agentTaskAction != nil && filepath.Clean(strings.TrimSpace(m.agentTaskAction.ProjectPath)) == filepath.Clean(strings.TrimSpace(msg.projectPath)) {
				m.agentTaskAction.Submitting = false
			}
			m.reportError("Agent task action failed", msg.err, msg.projectPath)
			return m, nil
		}
		m.agentTaskAction = nil
		m.err = nil
		m.preferredSelectPath = strings.TrimSpace(msg.selectPath)
		if strings.TrimSpace(msg.task.ID) != "" {
			m.upsertOpenAgentTask(msg.task)
			if strings.TrimSpace(msg.selectPath) != "" {
				m.rebuildProjectList(msg.selectPath)
			}
		}
		if strings.TrimSpace(msg.status) != "" {
			m.status = msg.status
		}
		return m, m.requestProjectInvalidationCmd(invalidateProjectStructure(""))
	case projectRemoveActionMsg:
		if msg.err != nil {
			if m.projectRemoveConfirm != nil && filepath.Clean(strings.TrimSpace(m.projectRemoveConfirm.ProjectPath)) == filepath.Clean(strings.TrimSpace(msg.projectPath)) {
				m.projectRemoveConfirm.Submitting = false
			}
			m.reportError("Remove action failed", msg.err, msg.projectPath)
			return m, nil
		}
		m.projectRemoveConfirm = nil
		m.err = nil
		m.projectRemovalRevision++
		selectPath := ""
		if m.currentSelectedProjectPath() == normalizeProjectPath(msg.projectPath) {
			selectPath = m.nextProjectSelectionPathAfter(msg.projectPath)
		}
		m.applyRemovedProjectLocally(msg.projectPath, selectPath)
		if strings.TrimSpace(msg.status) != "" {
			m.status = msg.status
		}
		return m, m.requestProjectInvalidationCmd(invalidateProjectStructure(""))
	case worktreeSettingMsg:
		m.worktreeSettingBusy = false
		if msg.err != nil {
			m.status = "Worktree setting failed: " + msg.err.Error()
			return m, nil
		}
		m.status = msg.status
		cmd := m.requestProjectInvalidationCmd(invalidateProjectData(msg.path))
		return m, cmd
	case todoWorktreeLaunchMsg:
		m.completeAILatencyOp(msg.perfOpID, msg.perfDuration, msg.err, msg.status)
		pendingCanceled := false
		pendingRootPath := ""
		selectAfterPending := m.currentSelectedProjectPath()
		if msg.launchID != 0 {
			pending := m.todoPendingLaunch
			if pending == nil || pending.ID != msg.launchID {
				return m, nil
			}
			pendingRootPath = pending.ProjectPath
			if _, selectedWasPending := m.todoPendingLaunchForProjectPath(selectAfterPending); selectedWasPending {
				selectAfterPending = pendingRootPath
			}
			pendingCanceled = pending.Canceled
			m.todoPendingLaunch = nil
		}
		if m.todoPendingLaunchDialog != nil && (msg.launchID == 0 || m.todoPendingLaunchDialog.LaunchID == msg.launchID) {
			m.todoPendingLaunchDialog = nil
		}
		if m.todoCopyDialog != nil && (msg.launchID == 0 || m.todoCopyDialog.LaunchID == 0 || m.todoCopyDialog.LaunchID == msg.launchID) {
			m.todoCopyDialog.Submitting = false
			m.todoCopyDialog.LaunchID = 0
		}
		if pendingCanceled {
			m.err = nil
			m.clearTodoLaunchDraft(msg.projectPath)
			if pendingRootPath != "" {
				m.rebuildProjectList(selectAfterPending)
			}
			if msg.err == nil {
				m.status = "TODO start canceled after worktree creation"
				if m.svc == nil {
					return m, nil
				}
				return m, m.requestProjectInvalidationCmd(invalidateProjectStructure(m.detail.Summary.Path))
			}
			if errors.Is(msg.err, context.Canceled) {
				m.status = "TODO start canceled"
				return m, nil
			}
			m.status = "TODO start canceled"
			return m, nil
		}
		if msg.err != nil {
			m.clearTodoLaunchDraft(msg.projectPath)
			if pendingRootPath != "" {
				m.rebuildProjectList(selectAfterPending)
			}
			m.reportTodoLaunchError(msg.err, msg.projectPath)
			return m, nil
		}
		provider := msg.provider.Normalized()
		if provider == "" {
			provider = codexapp.ProviderCodex
		}
		m.todoDialog = nil
		m.todoCopyDialog = nil
		m.todoWorktreeEditor = nil
		m.todoExistingWorktree = nil
		m.err = nil
		codexAttachments := codexAttachmentsFromTodo(msg.attachments)
		if msg.openModelFirst {
			m.restoreCodexDraft(msg.projectPath, codexDraftFromTodo(msg.todoText, msg.attachments))
		} else {
			m.clearCodexDraft(msg.projectPath)
		}
		m.storeTodoLaunchDraft(todoLaunchDraftState{
			sourceProjectPath: firstNonEmptyTrimmed(msg.sourceProjectPath, msg.projectPath),
			projectPath:       msg.projectPath,
			todoID:            msg.todoID,
			provider:          provider,
			openModelFirst:    msg.openModelFirst,
			autoSubmit:        !msg.openModelFirst,
			attachments:       codexAttachments,
		})
		req := codexapp.LaunchRequest{
			Provider:                   provider,
			ProjectPath:                strings.TrimSpace(msg.projectPath),
			ForceNew:                   true,
			Preset:                     m.currentCodexLaunchPreset(),
			PlaywrightPolicy:           m.currentPlaywrightPolicy(),
			AppDataDir:                 m.appDataDir(),
			CodexHome:                  m.codexHome(),
			LCAgentPath:                m.lcagentPath(),
			LCAgentEnvFile:             m.lcagentEnvFile(),
			LCAgentOpenAIAPIKey:        m.openAIAPIKey(),
			LCAgentOpenRouterAPIKey:    m.openRouterAPIKey(),
			LCAgentDeepSeekAPIKey:      m.deepSeekAPIKey(),
			LCAgentMoonshotAPIKey:      m.moonshotAPIKey(),
			LCAgentXiaomiAPIKey:        m.xiaomiAPIKey(),
			LCAgentXiaomiBaseURL:       m.xiaomiBaseURL(),
			LCAgentZaiAPIKey:           m.zaiAPIKey(),
			LCAgentZaiBaseURL:          m.zaiBaseURL(),
			LCAgentOllamaAPIKey:        m.ollamaAPIKey(),
			LCAgentOllamaBaseURL:       m.ollamaBaseURL(),
			LCAgentOllamaModel:         m.ollamaModel(),
			LCAgentProviderAccessCheck: true,
			LCAgentRoutePreset:         m.lcagentRoutePreset(),
			LCAgentProvider:            m.lcagentProvider(),
			LCAgentAuto:                m.lcagentAuto(),
			LCAgentAdminWrite:          m.lcagentAdminWrite(),
			LCAgentToolProfile:         m.lcagentToolProfile(),
			LCAgentContextProfile:      m.lcagentContextProfile(),
			LCAgentRequestTimeout:      m.lcagentRequestTimeout(),
			LCAgentUtilityProvider:     m.lcagentUtilityProvider(),
			LCAgentUtilityModel:        m.lcagentUtilityModel(),
			LCAgentUtilityReasoning:    m.lcagentUtilityReasoning(),
		}
		if !msg.openModelFirst {
			if len(codexAttachments) > 0 {
				req.InitialInput = codexapp.Submission{
					Text:        msg.todoText,
					Attachments: codexAttachments,
				}
			} else {
				req.Prompt = msg.todoText
			}
		}
		if err := req.Validate(); err != nil {
			m.clearTodoLaunchDraft(msg.projectPath)
			m.reportTodoLaunchError(err, msg.projectPath)
			return m, nil
		}
		m.ensureCodexRuntime()
		m.rememberEmbeddedProvider(provider)
		m.beginNewCodexPendingOpenWithVisibilityAndReveal(req.ProjectPath, provider, msg.openModelFirst, msg.openModelFirst)
		if msg.openModelFirst {
			m.codexInput.Blur()
		}
		m.status = todoWorktreeSessionStartStatus(provider, msg.openModelFirst, len(msg.preparedPaths))
		if pendingRootPath != "" {
			m.rebuildProjectList(selectAfterPending)
		}
		return m, batchCmds(
			m.requestProjectInvalidationCmd(invalidateProjectStructure(msg.projectPath)),
			m.openCodexSessionCmdWithVisibility(req, msg.openModelFirst),
		)
	case worktreeRestoreCandidatesMsg:
		return m.applyWorktreeRestoreCandidates(msg)
	case worktreeRestoreActionMsg:
		return m.applyWorktreeRestoreAction(msg)
	case staleRecoveryActionMsg:
		return m.applyStaleRecoveryAction(msg)
	case staleWorktreeCleanupAuditMsg:
		return m.applyStaleWorktreeCleanupAudit(msg)
	case staleWorktreeCleanupRevalidateMsg:
		return m.applyStaleWorktreeCleanupRevalidate(msg)
	case staleWorktreeCleanupRemoveMsg:
		return m.applyStaleWorktreeCleanupRemove(msg)
	case codexCleanupAuditMsg:
		return m.applyCodexCleanupAudit(msg)
	case codexCleanupDeleteMsg:
		return m.applyCodexCleanupDelete(msg)
	case orphanedWorktreeInspectionMsg:
		return m.applyOrphanedWorktreeInspection(msg)
	case orphanedWorktreeResolutionMsg:
		return m.applyOrphanedWorktreeResolution(msg)
	case submoduleAlignActionMsg:
		return m.applySubmoduleAlignAction(msg)
	case boardWatchControlMsg:
		return m.applyBoardWatchControl(msg)
	case responsibilityControlMsg:
		return m.applyResponsibilityControl(msg)
	case worktreeActionMsg:
		if msg.closedEmbeddedSession {
			m.dropCodexSnapshot(msg.projectPath)
			if normalizeProjectPath(m.codexVisibleProject) == normalizeProjectPath(msg.projectPath) {
				m.codexVisibleProject = ""
				m.codexInput.Blur()
			}
			if normalizeProjectPath(m.codexHiddenProject) == normalizeProjectPath(msg.projectPath) {
				m.codexHiddenProject = ""
			}
		}
		if msg.clearPendingGitSummary {
			if msg.err != nil {
				m.clearPendingGitSummary(msg.projectPath)
			} else {
				m.expirePendingGitSummaryOnRefresh(msg.projectPath)
			}
		}
		if msg.err != nil {
			if msg.mergeSucceeded {
				m.appendErrorLogEntry("Merge succeeded; cleanup incomplete", msg.err, msg.projectPath)
				m.worktreeMergeConfirm = nil
				m.worktreePostMerge = nil
				m.worktreeRemoveConfirm = nil
				m.err = nil
				m.status = appendWorktreeStatusClause(msg.status, "Cleanup incomplete (use /errors).")
				return m, m.refreshProjectStatusPathsCmd(msg.projectPath, msg.selectPath)
			}
			refreshCmd := tea.Cmd(nil)
			if shouldRefreshWorktreeMergeFamilyAfterError(msg.err) {
				refreshCmd = m.refreshProjectStatusPathsCmd(msg.projectPath, msg.selectPath)
			}
			var indexLockErr gitlock.IndexLockError
			if msg.mergeConfirm != nil && errors.As(msg.err, &indexLockErr) {
				m.appendErrorLogEntry("Git index lock blocked merge", msg.err, msg.projectPath)
				m.showWorktreeMergeBlockedDialog(msg, msg.err)
				return m, refreshCmd
			}
			var submodulePublishErr service.SubmodulePublishBlockedError
			if errors.As(msg.err, &submodulePublishErr) {
				m.appendErrorLogEntry("Submodule publish blocked", msg.err, msg.projectPath)
				m.showWorktreeMergeBlockedDialog(msg, submodulePublishErr)
				return m, refreshCmd
			}
			m.reportError("Worktree action failed", msg.err, msg.projectPath)
			if m.worktreeMergeConfirm != nil && filepath.Clean(strings.TrimSpace(m.worktreeMergeConfirm.ProjectPath)) == filepath.Clean(strings.TrimSpace(msg.projectPath)) {
				m.worktreeMergeConfirm.Busy = false
				m.worktreeMergeConfirm.BusyMessage = ""
				m.worktreeMergeConfirm.ErrorMessage = msg.err.Error()
				m.worktreeMergeConfirm.RecoveryBlocker = nil
				m.worktreeMergeConfirm.Selected = worktreeMergeConfirmApplyIndex(m.worktreeMergeConfirm)
				m.worktreePostMerge = nil
				m.worktreeRemoveConfirm = nil
				return m, refreshCmd
			}
			if m.worktreePostMerge != nil && filepath.Clean(strings.TrimSpace(m.worktreePostMerge.ProjectPath)) == filepath.Clean(strings.TrimSpace(msg.projectPath)) {
				m.worktreePostMerge.Busy = false
				m.worktreePostMerge.BusyTitle = ""
				m.worktreePostMerge.BusyMessage = ""
				m.worktreePostMerge.ErrorMessage = msg.err.Error()
				return m, refreshCmd
			}
			m.worktreeMergeConfirm = nil
			m.worktreePostMerge = nil
			m.worktreeRemoveConfirm = nil
			return m, refreshCmd
		}
		m.worktreeMergeConfirm = nil
		m.worktreePostMerge = nil
		m.worktreeRemoveConfirm = nil
		m.err = nil
		if strings.TrimSpace(msg.removedProjectPath) != "" {
			selectPath := strings.TrimSpace(msg.selectPath)
			if currentPath := m.currentSelectedProjectPath(); currentPath != "" && currentPath != normalizeProjectPath(msg.removedProjectPath) {
				selectPath = ""
			}
			m.applyRemovedProjectLocally(msg.removedProjectPath, selectPath)
		}
		if strings.TrimSpace(msg.status) != "" {
			m.status = msg.status
		}
		if msg.offerPostMergeCleanup {
			m.worktreePostMerge = &worktreePostMergeState{
				ProjectPath:  strings.TrimSpace(msg.projectPath),
				RootPath:     strings.TrimSpace(msg.postMergeRootPath),
				BranchName:   strings.TrimSpace(msg.postMergeSourceBranch),
				TargetBranch: strings.TrimSpace(msg.postMergeTargetBranch),
				TodoID:       msg.postMergeTodoID,
				TodoText:     strings.TrimSpace(msg.postMergeTodoText),
				TodoPath:     strings.TrimSpace(msg.postMergeTodoPath),
				Status:       strings.TrimSpace(msg.status),
				Selected:     defaultWorktreePostMergeSelection(msg.postMergeTodoID > 0),
			}
		}
		refresh := msg.refresh
		if refresh.kind == projectInvalidationNone {
			refresh = invalidateProjectScan(msg.selectPath, false)
		}
		return m, m.requestProjectInvalidationCmd(refresh)
	case instructionsEditedMsg:
		m.settingsOpeningInstructions = false
		m.status = "Opened agent instructions. Changes apply to new conversations."
		if msg.err != nil {
			m.status = msg.err.Error()
		}
		return m, nil
	case settingsSavedMsg:
		m.settingsSaving = false
		m.err = nil
		if msg.err != nil {
			m.reportError("Settings save failed", msg.err, "")
			return m, nil
		}
		previousSettings := m.currentSettingsBaseline()
		scopeSettingsChanged := projectScopeSettingsChanged(previousSettings, msg.settings)
		attentionSettingsChanged := projectAttentionSettingsChanged(previousSettings, msg.settings)
		projectScanSettingsChanged := scopeSettingsChanged || attentionSettingsChanged
		mobileSettingsChanged := mobileServerSettingsChanged(previousSettings, msg.settings)
		stageLCAgentProject, shouldStageLCAgent := m.shouldStageEmbeddedLCAgentAfterSettingsSave(previousSettings, msg.settings)
		settingsEmbeddedProject := m.settingsEmbeddedProject
		settingsEmbeddedProvider := m.settingsEmbeddedProvider
		lcagentSettingsChanged := strings.TrimSpace(settingsEmbeddedProject) != "" &&
			settingsEmbeddedProvider.Normalized() == codexapp.ProviderLCAgent &&
			lcagentLaunchSettingsChanged(previousSettings, msg.settings)
		m.settingsEmbeddedProject = ""
		m.settingsEmbeddedProvider = ""
		selectedPath := ""
		if p, ok := m.selectedProject(); ok {
			selectedPath = p.Path
		}
		saved := cloneEditableSettings(msg.settings)
		m.settingsBaseline = &saved
		m.settingsConfigPath = strings.TrimSpace(msg.path)
		m.excludeProjectPatterns = append([]string(nil), msg.settings.ExcludeProjectPatterns...)
		m.privacyPatterns = append([]string(nil), msg.settings.PrivacyPatterns...)
		m.embeddedModelPrefs = embeddedModelPreferencesFromSettings(msg.settings)
		m.codexManager.UpdateSessionModels(msg.settings)
		m.hideReasoningSections = msg.settings.HideReasoningSections
		m.settingsMode = false
		m.status = fmt.Sprintf("Settings saved to %s. Filters, API keys, local endpoint/model overrides, Codex launch mode, and browser automation policy are applying in the background now. Scan timing updates immediately.", msg.path)
		if scopeSettingsChanged {
			m.status = fmt.Sprintf("Settings saved to %s. Project scope changed; rescanning projects in the background now.", msg.path)
		} else if attentionSettingsChanged {
			m.status = fmt.Sprintf("Settings saved to %s. Project scoring thresholds changed; rescanning projects in the background now.", msg.path)
		}
		if shouldStageLCAgent {
			m.status = fmt.Sprintf("Settings saved to %s. LCAgent will use the new configuration for its next prompt.", msg.path)
		} else if lcagentSettingsChanged {
			m.status = fmt.Sprintf("Settings saved to %s. New LCAgent sessions will use the saved configuration.", msg.path)
		}
		if mobileSettingsChanged {
			m.status += fmt.Sprintf(" Restart %s to apply the mobile interface change.", brand.CLIName)
		}
		if issue := settingsLocalFileIssue(msg.settings); issue != nil {
			m.appendSettingsConfigIssue(issue)
			m.status += " " + errorStatusWithHint(settingsConfigIssueStatus) + "."
		}
		m.rebuildProjectList(selectedPath)
		cmds := []tea.Cmd{m.applyEditableSettingsCmdWithScan(msg.settings, projectScanSettingsChanged), m.refreshSetupSnapshotCmd(false)}
		if shouldStageLCAgent {
			cmds = append(cmds, m.stageEmbeddedLCAgentSettingsCmd(stageLCAgentProject, msg.settings))
		}
		if len(m.projects) > 0 {
			m.syncDetailViewport(false)
			cmds = append(cmds, m.requestSelectedProjectDetailViewCmd())
			return m, tea.Batch(cmds...)
		}
		m.detail = model.ProjectDetail{}
		m.syncDetailViewport(true)
		return m, tea.Batch(cmds...)
	case settingsLCAgentModelListMsg:
		return m.applySettingsLCAgentModelListMsg(msg)
	case settingsLCAgentVisionCheckMsg:
		return m.applySettingsLCAgentVisionCheckMsg(msg)
	case settingsLCAgentVisionCapabilitySavedMsg:
		if msg.err != nil {
			m.reportError("LCAgent vision capability save failed", msg.err, "")
			m.status = "LCAgent vision capability check succeeded, but saving the capability cache failed: " + truncateText(msg.err.Error(), 160)
			return m, nil
		}
		saved := cloneEditableSettings(msg.settings)
		m.settingsBaseline = &saved
		m.settingsConfigPath = strings.TrimSpace(msg.path)
		return m, nil
	case codexLCAgentProviderSetupSavedMsg:
		return m.applyCodexLCAgentProviderSetupSavedMsg(msg)
	case setupSavedMsg:
		m.setupSaving = false
		m.err = nil
		if msg.err != nil {
			m.reportError("AI setup save failed", msg.err, "")
			return m, nil
		}
		saved := cloneEditableSettings(msg.settings)
		m.settingsBaseline = &saved
		m.settingsConfigPath = strings.TrimSpace(msg.path)
		m.embeddedModelPrefs = embeddedModelPreferencesFromSettings(msg.settings)
		m.codexManager.UpdateSessionModels(msg.settings)
		m.setupSnapshot.Selected = msg.settings.AIBackend
		m.setupMode = false
		m.status = fmt.Sprintf("AI setup saved to %s. %s is now selected.", msg.path, msg.settings.AIBackend.Label())
		return m, tea.Batch(m.applyEditableSettingsCmd(msg.settings), m.refreshSetupSnapshotCmd(false))
	case editableSettingsAppliedMsg:
		if msg.err != nil {
			m.reportError("Settings saved, but the live TODO capture policy could not be applied", msg.err, "")
			if msg.scanAfter {
				return m, m.requestScanCmd(false)
			}
			return m, nil
		}
		if msg.scanAfter {
			return m, m.requestScanCmd(false)
		}
		return m, nil
	case embeddedModelPreferencesSavedMsg:
		if msg.err != nil {
			m.reportError("Embedded model updated for this run; config save failed", msg.err, "")
			return m, nil
		}
		m.err = nil
		// Embedded model preferences are already persisted to disk and mirrored in
		// the TUI baseline below. Re-entering Service.ApplyEditableSettings here
		// can block Update behind long-running scan/worktree mutex holders and
		// freeze the UI during /model changes.
		saved := cloneEditableSettings(msg.settings)
		m.settingsBaseline = &saved
		m.settingsConfigPath = strings.TrimSpace(msg.path)
		m.embeddedModelPrefs = embeddedModelPreferencesFromSettings(msg.settings)
		m.codexManager.UpdateSessionModels(msg.settings)
		return m, nil
	case claudeOutputStyleSavedMsg:
		if msg.err != nil {
			// The session already uses the style; only the saved default failed.
			m.reportError("Claude Code output style applied for this session; config save failed", msg.err, "")
			return m, nil
		}
		m.settingsConfigPath = strings.TrimSpace(msg.path)
		if m.settingsBaseline != nil {
			m.settingsBaseline.EmbeddedClaudeOutputStyle = msg.style
		}
		return m, nil
	case privacyModeSavedMsg:
		if msg.err != nil {
			m.reportError("Privacy mode updated for this run; config save failed", msg.err, "")
			return m, nil
		}
		if msg.applyErr != nil {
			m.reportError("Privacy mode saved, but the live TODO capture policy could not be applied", msg.applyErr, "")
			return m, nil
		}
		m.err = nil
		m.settingsConfigPath = strings.TrimSpace(msg.path)
		if m.settingsBaseline != nil {
			m.settingsBaseline.PrivacyMode = msg.privacyMode
		}
		return m, nil
	case ignoredProjectsMsg:
		if msg.err != nil {
			m.closeIgnoredPicker(msg.err.Error())
			return m, nil
		}
		if len(msg.items) == 0 {
			m.closeIgnoredPicker("No ignored projects")
			return m, nil
		}
		m.ignoredPickerLoading = false
		m.ignoredPickerItems = append([]model.IgnoredProject(nil), msg.items...)
		if m.ignoredPickerSelected >= len(m.ignoredPickerItems) {
			m.ignoredPickerSelected = len(m.ignoredPickerItems) - 1
		}
		if m.ignoredPickerSelected < 0 {
			m.ignoredPickerSelected = 0
		}
		m.status = "Ignored projects"
		return m, nil
	case ignoredProjectActionMsg:
		if msg.err != nil {
			m.reportError("Ignore action failed", msg.err, "")
			return m, nil
		}
		m.status = msg.status
		cmds := []tea.Cmd{m.requestProjectInvalidationCmd(invalidateProjectStructure(""))}
		if m.ignoredPickerVisible {
			cmds = append(cmds, m.loadIgnoredProjectsCmd())
		}
		return m, batchCmds(cmds...)
	case controlEngineerModelValidatedMsg:
		return m.applyControlEngineerModelValidated(msg)
	case busySessionReplacementRequestedMsg:
		if m.busySessionReplacement != nil {
			return m, msg.cancelCmd
		}
		m.busySessionReplacement = &busySessionReplacementState{request: msg}
		return m, nil
	case codexSessionOpenedMsg:
		return m.applyCodexSessionOpenedMsg(msg)
	case codexOutputStyleMsg:
		m.claudeOutputStyleBusy = false
		updated, cmd := m.applyCodexActionMsg(msg.action)
		if msg.action.err != nil {
			return updated, cmd
		}
		// Persist only a style the session accepted as a real style file.
		saved := normalizeUpdateModel(updated)
		return saved, tea.Batch(cmd, saved.saveClaudeOutputStyleCmd(msg.style))
	case codexFastModeMsg:
		m.codexFastModeBusy = false
		return m.applyCodexActionMsg(msg.action)
	case codexToolInputSubmittedMsg:
		if msg.RequestID == m.codexToolInputSubmitting && msg.ProjectPath == m.codexToolInputSubmitProject {
			m.codexToolInputSubmitting = ""
			m.codexToolInputSubmitProject = ""
		}
		if result, ok := msg.Result.(codexActionMsg); ok {
			return m.applyCodexActionMsg(result)
		}
		if msg.Result != nil {
			return m, func() tea.Msg { return msg.Result }
		}
		return m, nil
	case codexManualCommandSubmittedMsg:
		if msg.RequestID == m.codexManualCommandSubmitting && msg.ProjectPath == m.codexCommandSubmitProject {
			m.codexManualCommandSubmitting = ""
			m.codexCommandSubmitProject = ""
		}
		if result, ok := msg.Result.(codexActionMsg); ok {
			return m.applyCodexActionMsg(result)
		}
		if msg.Result != nil {
			return m, func() tea.Msg { return msg.Result }
		}
		return m, nil
	case claudePermissionsResultMsg:
		m.claudePermissionsBusy = false
		return m.applyCodexActionMsg(msg.codexActionMsg)
	case codexActionMsg:
		return m.applyCodexActionMsg(msg)
	case codexModelListMsg:
		return m.applyCodexModelListMsg(msg)
	case codexLaunchDefaultMsg:
		if msg.request != nil && m.codexLaunchDefault == msg.request {
			m.codexLaunchDefault = &codexLaunchDefaultPreview{projectPath: msg.request.projectPath, value: msg.value}
		}
		return m, nil
	case codexResumeChoicesMsg:
		return m.applyCodexResumeChoices(msg)
	case busMsg:
		cmds := []tea.Cmd{m.waitBusCmd()}
		if m.helpChatMode && msg.Type != events.WorktreeRemovalProgress {
			m.helpChatModel = m.helpChatModel.WithViewContext(m.bossViewContext())
			cmds = append(cmds, m.helpChatModel.RefreshCmd())
		}
		switch msg.Type {
		case events.WorktreeRemovalProgress:
			detail := strings.TrimSpace(msg.Payload["detail"])
			// Late events must not recreate a completed action's pending state.
			if detail != "" && m.pendingGitSummary(msg.ProjectPath) != "" {
				m.setPendingGitSummary(msg.ProjectPath, firstNonEmptyErrorLine(detail))
				if normalizeProjectPath(msg.ProjectPath) == m.currentSelectedProjectPath() {
					m.status = firstNonEmptyErrorLine(detail)
				}
				if m.staleWorktreeCleanupFinalizing(msg.ProjectPath) {
					m.staleWorktreeCleanup.ProgressMessage = detail
					m.staleWorktreeCleanup.ProgressAt = m.currentTime()
				}
			}
			return m, batchCmds(cmds...)
		case events.GitPullProgress:
			elapsed, _ := time.ParseDuration(strings.TrimSpace(msg.Payload["elapsed"]))
			if m.applyPendingPullProgress(msg.ProjectPath, msg.Payload["phase"], msg.Payload["detail"], msg.At, elapsed) {
				if normalizeProjectPath(msg.ProjectPath) == m.currentSelectedProjectPath() {
					m.status = m.pendingGitSummary(msg.ProjectPath)
				}
			}
			return m, batchCmds(cmds...)
		case events.ControlReviewRequested:
			for _, b := range m.visibleHumanBlocks() {
				if fmt.Sprint(b.ID) == msg.Payload["block_id"] && b.Project == msg.ProjectPath && msg.Payload["operation_id"] == "" {
					m.reviewHumanBlock = b.ID
					return m, batchCmds(cmds...)
				}
			}
			c := m.externalControlConfirmation
			if c != nil && !c.reviewing && c.operation.ID == msg.Payload["operation_id"] && c.operation.ProjectPath == msg.ProjectPath {
				next, cmd := m.openExternalControlConfirmationReview()
				return next, batchCmds(append(cmds, cmd)...)
			}
			return m, batchCmds(cmds...)
		case events.ControlProposed:
			operationID := strings.TrimSpace(msg.Payload["operation_id"])
			if operationID == "" {
				m.appendBackgroundErrorLogEntry("Agent control proposal failed", errors.New("operation id missing"), msg.ProjectPath)
				return m, batchCmds(cmds...)
			}
			cmds = append(cmds, m.loadExternalControlProposalCmd(operationID))
			return m, batchCmds(cmds...)
		case events.ClassificationUpdated:
			if msg.Payload["status"] == "failed" {
				m.appendBackgroundErrorLogEntry(classificationUpdateStatus(msg.Payload), classificationUpdateError(msg.Payload), msg.ProjectPath)
			}
			cmds = append(cmds, m.requestProjectInvalidationCmd(invalidateProjectData(msg.ProjectPath)))
			return m, batchCmds(cmds...)
		case events.ProjectChanged, events.ActionApplied:
			action := msg.Payload["action"]
			if msg.Type == events.ActionApplied && action == "merge_worktree_back" {
				m.clearResolvedMergeConflictResolver(msg.ProjectPath)
			}
			if action == "todo_worktree_suggestion_failed" {
				m.appendBackgroundErrorLogEntry("TODO worktree suggestion failed", todoSuggestionEventError(msg.Payload), msg.ProjectPath)
			}
			if msg.Type == events.ActionApplied && actionChangesProjectStructure(action) {
				cmds = append(cmds, m.requestProjectInvalidationCmd(invalidateProjectStructure(structureActionDetailPath(events.Event(msg), m.currentSelectedProjectPath()))))
			} else if strings.TrimSpace(msg.ProjectPath) != "" {
				cmds = append(cmds, m.requestProjectInvalidationCmd(invalidateProjectData(msg.ProjectPath)))
			} else {
				cmds = append(cmds, m.requestProjectInvalidationCmd(invalidateProjectStructure("")))
			}
			return m, batchCmds(cmds...)
		case events.ScanCompleted:
			if err := scanGitMetadataTimeoutEventError(msg.Payload); err != nil {
				m.appendScanErrorLogEntry("Git metadata scan warning", err)
			}
			if err := scanWorktreeExpansionEventError(msg.Payload); err != nil {
				m.appendScanErrorLogEntry("Worktree discovery scan warning", err)
			}
			if strings.TrimSpace(msg.Payload["updated"]) == "0" {
				// A stable scan refreshed the in-memory working set but changed no
				// project data. Keep the current view instead of re-querying SQLite.
				return m, batchCmds(cmds...)
			}
			cmds = append(cmds, m.requestProjectInvalidationCmd(invalidateProjectStructure(m.currentSelectedProjectPath())))
			return m, batchCmds(cmds...)
		case events.ScanFailed:
			status, err := scheduledScanFailureEventError(msg.Payload)
			m.appendScanErrorLogEntry(status, err)
			return m, batchCmds(cmds...)
		case events.ProjectMoved, events.EventsDropped:
			cmds = append(cmds, m.requestProjectInvalidationCmd(invalidateProjectStructure(m.currentSelectedProjectPath())))
			return m, batchCmds(cmds...)
		}
		cmds = append(cmds, m.requestProjectInvalidationCmd(invalidateProjectStructure("")))
		return m, batchCmds(cmds...)
	case spinnerTickMsg:
		now := m.currentTime()
		m.recordUIStallFromSpinnerTick(now)
		selectedPullPath := m.currentSelectedProjectPath()
		previousPullStatus := m.pendingGitSummary(selectedPullPath)
		m.refreshPendingPullSummaries(now)
		if previousPullStatus != "" && m.status == previousPullStatus {
			m.status = m.pendingGitSummary(selectedPullPath)
		}
		m.spinnerFrame = (m.spinnerFrame + 1) % spinnerAnimationFrameWrap
		m.marqueeOffset += marqueeColumnsPerTick
		m.refreshUsagePulse()
		m.pruneTransientHighlights(now)
		refreshCmd := tea.Cmd(nil)
		if m.spinnerFrame%runtimeSnapshotRefreshEveryTicks == 0 {
			refreshCmd = m.requestRuntimeSnapshotsRefreshCmd()
		}
		processScanCmd := tea.Cmd(nil)
		if m.spinnerFrame%processScanRefreshEveryTicks == 0 {
			processScanCmd = m.requestProcessScanCmd("")
		}
		cpuSnapshotCmd := tea.Cmd(nil)
		if m.spinnerFrame%cpuSnapshotRefreshEveryTicks == 0 {
			cpuSnapshotCmd = batchCmds(m.requestCPUSnapshotRefreshCmd(), m.requestHostWatch(now))
		}
		engineerMessagesCmd := tea.Cmd(nil)
		if m.spinnerFrame%engineerMessagePollEveryTick == 0 {
			engineerMessagesCmd = batchCmds(m.requestEngineerMessagesPollCmd(), m.requestControlContinuationsCmd())
		}
		sidebarDiffCmd := m.requestVisibleBusyEmbeddedSidebarDiffRefreshCmd()
		relatedChatsCmd := m.requestRelatedChatsCmd(false)
		browserStateCmd := m.maybeRefreshVisibleManagedBrowserStateCmd()
		m.terminalHealthCheckTicks++
		terminalHealthCmd := tea.Cmd(nil)
		if m.terminalHealthCheckTicks >= terminalHealthCheckEveryTicks {
			m.terminalHealthCheckTicks = 0
			terminalHealthCmd = m.requestTerminalHealthCheckCmd()
		}
		return m, batchCmds(spinnerTickCmd(), refreshCmd, processScanCmd, cpuSnapshotCmd, engineerMessagesCmd, sidebarDiffCmd, relatedChatsCmd, browserStateCmd, terminalHealthCmd)
	case codexUpdateMsg:
		return m.applyCodexUpdateMsg(msg)
	case codexUpdateAckMsg:
		return m.applyCodexUpdateAckMsg(msg)
	case codexDeferredSnapshotMsg:
		return m.applyCodexDeferredSnapshotMsg(msg)
	case codexTranscriptRenderedMsg:
		return m.applyCodexTranscriptRenderedMsg(msg)
	case codexHistoryPageLoadedMsg:
		return m.applyCodexHistoryPageLoadedMsg(msg)
	}

	return m, nil
}
