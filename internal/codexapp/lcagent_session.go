package codexapp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"lcroom/internal/agentinstructions"
	"lcroom/internal/appfs"
	"lcroom/internal/browserctl"
	"lcroom/internal/config"
	"lcroom/internal/lcagent"
	"lcroom/internal/lcagent/modeladapter"
	lcrmodel "lcroom/internal/model"
	"lcroom/internal/modelcatalog"
	"lcroom/internal/projectrun"
	"lcroom/internal/todocapture"
)

const (
	lcagentDefaultAuto            = "low"
	lcagentDefaultProvider        = "openrouter"
	lcagentDefaultToolProfile     = "balanced"
	lcagentDefaultContextProfile  = "balanced"
	lcagentDefaultRequestTimeout  = 10 * time.Minute
	lcagentDefaultUtilityProvider = "main"
	lcagentDefaultVisionProvider  = "auto"
	lcagentDefaultWebSearch       = "off"

	lcagentManagedProcessExitPollInterval = 250 * time.Millisecond
)

type lcagentRunOptions struct {
	autoOverride   string
	disableResume  bool
	startingStatus string
	runningStatus  string
}

type lcagentSession struct {
	*sessionModelBinding
	localGuidance       string
	controlInput        ControlInputState
	controlSessionKey   string
	turnAdmission       func() (func(), error)
	projectPath         string
	dataDir             string
	appDBPath           string
	appConfigPath       string
	execPath            string
	envFile             string
	openAIAPIKey        string
	openRouterAPIKey    string
	deepSeekAPIKey      string
	moonshotAPIKey      string
	xiaomiAPIKey        string
	xiaomiBaseURL       string
	zaiAPIKey           string
	zaiBaseURL          string
	ollamaAPIKey        string
	ollamaBaseURL       string
	ollamaModel         string
	providerAccessCheck bool
	routePreset         string
	provider            string
	auto                string
	sessionAuto         string
	adminWrite          bool
	writableRoots       []string
	toolProfile         string
	contextProfile      string
	requestTimeout      time.Duration
	utilityProvider     string
	utilityModel        string
	utilityReasoning    string
	visionProvider      string
	visionModel         string
	visionReasoning     string
	mainVisionProvider  string
	mainVisionModel     string
	modelWarning        string
	webSearchBackend    string
	webSearchAPIKey     string
	webSearchEngineID   string
	webSearchURL        string
	runtimeManager      *projectrun.Manager
	todoCaptureHandler  todocapture.Handler
	todoCaptureMode     todocapture.CaptureMode
	notify              func()
	playwrightPolicy    browserctl.Policy

	mu                          sync.Mutex
	cmd                         *exec.Cmd
	stdin                       io.WriteCloser
	cancel                      context.CancelFunc
	threadID                    string
	runID                       string
	resumeIDs                   map[string]struct{}
	started                     bool
	busy                        bool
	closed                      bool
	busySince                   time.Time
	lastBusyActivityAt          time.Time
	lastActivityAt              time.Time
	status                      string
	lastError                   string
	model                       string
	modelProvider               string
	reasoningEffort             string
	pendingModel                string
	pendingModelProvider        string
	pendingReasoning            string
	pendingLaunchSettings       *LaunchRequest
	tokenUsage                  *threadTokenUsage
	pendingApproval             *ApprovalRequest
	pendingToolInput            *ToolInputRequest
	replayLoaded                bool
	managedBrowserSessionKey    string
	browserProfileKey           string
	browserLaunchMode           browserctl.ManagedLaunchMode
	browserActivity             browserctl.SessionActivity
	currentBrowserPageURL       string
	currentBrowserPageStale     bool
	pendingInitialUserEcho      string
	pendingSteerEchoes          []string
	entries                     []TranscriptEntry
	revision                    uint64
	cache                       transcriptExportCache
	suggestedInputDraftID       string
	suggestedInputDraft         string
	imageAnalysisActive         bool
	imageAnalyses               int
	imageAnalysisFailures       int
	imageAnalysisLastSummary    string
	qualityPlanUpdates          int
	qualityPlanPhases           int
	qualityPlanVerified         int
	qualityPlanSkipped          int
	qualityPlanNeedsRepair      int
	qualityPlanRequiresRuntime  bool
	qualityPlanRequiresVisual   bool
	qualityPlanRequiresTemporal bool
	qualityPlanLastSummary      string
	qualityPlanPhaseItems       []QualityPlanPhaseSnapshot
	watchedManagedProcesses     map[string]struct{}
}

const lcagentIdleShutdownNotice = "Closed embedded LCAgent session after 1 hour of inactivity."

func newLCAgentSession(req LaunchRequest, notify func()) (Session, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	ensureManagedPlaywrightSessionKey(&req)
	ensureTodoCaptureSessionKey(&req)
	playwrightPolicy := req.PlaywrightPolicy.Normalize()
	managedSessionKey := strings.TrimSpace(req.ManagedBrowserSessionKey)
	browserLaunchMode := browserctl.ManagedLaunchModeForPolicy(playwrightPolicy)
	browserProfileKey := ""
	if managedSessionKey != "" && playwrightPolicy.ManagementMode == browserctl.ManagementModeManaged {
		browserProfileKey = browserctl.ManagedProfileKey(playwrightPolicy, string(ProviderLCAgent), req.ProjectPath, req.ResumeID, managedSessionKey)
	}
	dataDir := strings.TrimSpace(req.AppDataDir)
	if dataDir == "" {
		dataDir = appfs.DefaultDataDir()
	}
	provider, err := lcagentProviderValue(req.LCAgentProvider)
	if err != nil {
		return nil, err
	}
	routePreset, err := lcagentRoutePresetValue(req.LCAgentRoutePreset)
	if err != nil {
		return nil, err
	}
	toolProfile, err := lcagentToolProfileValue(req.LCAgentToolProfile)
	if err != nil {
		return nil, err
	}
	contextProfile, err := lcagentContextProfileValue(req.LCAgentContextProfile)
	if err != nil {
		return nil, err
	}
	requestTimeout := lcagentRequestTimeoutValue(req.LCAgentRequestTimeout)
	configuredProvider := provider
	configuredRoutePreset := routePreset
	model := strings.TrimSpace(req.PendingModel)
	if model == "" && strings.EqualFold(provider, "ollama") {
		model = strings.TrimSpace(req.LCAgentOllamaModel)
	}
	if model == "" && !config.LCAgentHasBundledRoute(routePreset) {
		model = lcagentDefaultModel(provider)
	}
	if model != "" && routePreset != "" && !lcagentRoutePresetMatchesModel(routePreset, model) {
		routePreset = ""
	}
	if model != "" && !config.LCAgentHasBundledRoute(routePreset) {
		provider = lcagentProviderForExplicitModel(provider, model)
	}
	modelProvider := firstNonEmpty(lcagentRoutePresetProvider(routePreset), provider)
	model = modeladapter.NormalizeModelForProvider(modelProvider, model)
	launchModel := lcagentResolvedModelForSelection(modelProvider, routePreset, model)
	launchReasoning := firstNonEmpty(strings.TrimSpace(req.PendingReasoning), lcagentRoutePresetReasoningEffort(routePreset))
	launchReasoning = lcagentReasoningEffortForProvider(modelProvider, model, launchReasoning)
	hasLaunchOverride := strings.TrimSpace(req.PendingModel) != "" || strings.TrimSpace(req.PendingReasoning) != "" || config.LCAgentHasBundledRoute(routePreset)
	modelWarning := lcagentModelSelectionWarning(configuredRoutePreset, configuredProvider, strings.TrimSpace(req.PendingModel), routePreset, provider, model)
	utilityProvider := lcagentResolvedUtilityProvider(routePreset, provider, req.LCAgentUtilityProvider)
	utilityModel := modeladapter.NormalizeModelForProvider(utilityProvider, lcagentResolvedUtilityModel(routePreset, provider, model, req.LCAgentUtilityProvider, req.LCAgentUtilityModel))
	if utilityModel == "" && strings.EqualFold(utilityProvider, "ollama") {
		utilityModel = strings.TrimSpace(req.LCAgentOllamaModel)
		if utilityModel == "" && strings.EqualFold(modelProvider, "ollama") {
			utilityModel = model
		}
	}
	utilityReasoning := lcagentReasoningEffortForProvider(utilityProvider, utilityModel, req.LCAgentUtilityReasoning)
	// Keep operator routing separate from historical model events. Resolve the
	// effective route for each run so /model changes can enable native vision.
	visionProvider := lcagentVisionProviderValue(req.LCAgentVisionProvider)
	visionModel := strings.TrimSpace(req.LCAgentVisionModel)
	visionReasoning := strings.TrimSpace(req.LCAgentVisionReasoning)
	session := &lcagentSession{
		sessionModelBinding:      req.binding,
		turnAdmission:            turnAdmissionForLaunch(req),
		controlSessionKey:        strings.TrimSpace(req.TodoCaptureSessionKey),
		projectPath:              strings.TrimSpace(req.ProjectPath),
		dataDir:                  dataDir,
		appDBPath:                strings.TrimSpace(req.AppDBPath),
		appConfigPath:            req.AppConfigPath,
		execPath:                 strings.TrimSpace(req.LCAgentPath),
		envFile:                  strings.TrimSpace(req.LCAgentEnvFile),
		openAIAPIKey:             strings.TrimSpace(req.LCAgentOpenAIAPIKey),
		openRouterAPIKey:         strings.TrimSpace(req.LCAgentOpenRouterAPIKey),
		deepSeekAPIKey:           strings.TrimSpace(req.LCAgentDeepSeekAPIKey),
		moonshotAPIKey:           strings.TrimSpace(req.LCAgentMoonshotAPIKey),
		xiaomiAPIKey:             strings.TrimSpace(req.LCAgentXiaomiAPIKey),
		xiaomiBaseURL:            strings.TrimSpace(req.LCAgentXiaomiBaseURL),
		zaiAPIKey:                strings.TrimSpace(req.LCAgentZaiAPIKey),
		zaiBaseURL:               strings.TrimSpace(req.LCAgentZaiBaseURL),
		ollamaAPIKey:             strings.TrimSpace(req.LCAgentOllamaAPIKey),
		ollamaBaseURL:            strings.TrimSpace(req.LCAgentOllamaBaseURL),
		ollamaModel:              strings.TrimSpace(req.LCAgentOllamaModel),
		providerAccessCheck:      req.LCAgentProviderAccessCheck,
		routePreset:              routePreset,
		provider:                 provider,
		auto:                     strings.TrimSpace(req.LCAgentAuto),
		adminWrite:               req.LCAgentAdminWrite,
		writableRoots:            append([]string(nil), req.LCAgentWritableRoots...),
		toolProfile:              toolProfile,
		contextProfile:           contextProfile,
		requestTimeout:           requestTimeout,
		utilityProvider:          utilityProvider,
		utilityModel:             utilityModel,
		utilityReasoning:         utilityReasoning,
		visionProvider:           visionProvider,
		visionModel:              visionModel,
		visionReasoning:          visionReasoning,
		mainVisionProvider:       req.LCAgentMainVisionProvider,
		mainVisionModel:          req.LCAgentMainVisionModel,
		modelWarning:             modelWarning,
		webSearchBackend:         lcagentWebSearchBackendValue(req.LCAgentWebSearchBackend),
		webSearchAPIKey:          strings.TrimSpace(req.LCAgentWebSearchAPIKey),
		webSearchEngineID:        strings.TrimSpace(req.LCAgentWebSearchEngineID),
		webSearchURL:             strings.TrimSpace(req.LCAgentWebSearchURL),
		runtimeManager:           req.RuntimeManager,
		todoCaptureHandler:       req.TodoCaptureHandler,
		todoCaptureMode:          todocapture.NormalizeCaptureMode(req.TodoCaptureMode),
		notify:                   notify,
		playwrightPolicy:         playwrightPolicy,
		model:                    model,
		modelProvider:            modelProvider,
		reasoningEffort:          lcagentReasoningEffortForProvider(modelProvider, model, strings.TrimSpace(req.PendingReasoning)),
		status:                   "Ready",
		managedBrowserSessionKey: managedSessionKey,
		browserProfileKey:        browserProfileKey,
		browserLaunchMode:        browserLaunchMode,
		browserActivity:          browserctl.DefaultSessionActivity(playwrightPolicy),
		resumeIDs:                make(map[string]struct{}),
	}
	if replay, err := loadLCAgentReplay(req); err != nil {
		if req.RequireResumeID {
			return nil, fmt.Errorf("%w: LCAgent session %s is no longer available: %v", ErrSessionChanged, strings.TrimSpace(req.ResumeID), err)
		}
		return nil, err
	} else if replay != nil {
		session.applyReplay(replay)
		if hasLaunchOverride && !req.useSavedEffort() {
			session.stagePendingLaunchSelection(launchModel, modelProvider, launchReasoning)
		}
	}
	if resumeID := strings.TrimSpace(req.ResumeID); resumeID != "" {
		session.mu.Lock()
		exactMatch := session.started && session.matchesResumeIDLocked(resumeID)
		session.mu.Unlock()
		if req.RequireResumeID && !exactMatch {
			return nil, fmt.Errorf("%w: expected resumed LCAgent session %s", ErrSessionChanged, resumeID)
		}
	}
	if err := session.sessionModelBinding.restore(session.threadID); err != nil {
		return nil, err
	}
	if !session.started {
		session.localGuidance, err = agentinstructions.Snapshot(req.InstructionsConfigPath)
		if err != nil {
			return nil, err
		}
	}
	if initialInput := launchRequestInitialInput(req); !initialInput.Empty() {
		if err := session.SubmitInput(initialInput); err != nil {
			return nil, err
		}
	} else if !session.started {
		session.appendEntryLocked(TranscriptStatus, "Experimental LCAgent is ready. Send a prompt to start a one-shot run.")
		session.appendModelSelectionWarningLocked()
		if warning := session.webSearchWarning(); warning != "" {
			session.appendEntryLocked(TranscriptStatus, warning)
		}
	}
	return session, nil
}

func (s *lcagentSession) ProjectPath() string {
	if s == nil {
		return ""
	}
	return s.projectPath
}

func (s *lcagentSession) MatchesResumeID(resumeID string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.matchesResumeIDLocked(resumeID)
}

func (s *lcagentSession) matchesResumeIDLocked(resumeID string) bool {
	resumeID = strings.TrimSpace(resumeID)
	if resumeID == "" {
		return false
	}
	if resumeID == strings.TrimSpace(s.threadID) || resumeID == strings.TrimSpace(s.runID) {
		return true
	}
	_, ok := s.resumeIDs[resumeID]
	return ok
}

func (s *lcagentSession) rememberResumeIDLocked(resumeID string) {
	resumeID = strings.TrimSpace(resumeID)
	if resumeID == "" {
		return
	}
	if s.resumeIDs == nil {
		s.resumeIDs = make(map[string]struct{})
	}
	s.resumeIDs[resumeID] = struct{}{}
}

func (s *lcagentSession) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

func (s *lcagentSession) TrySnapshot() (Snapshot, bool) {
	if s == nil || !s.mu.TryLock() {
		return Snapshot{}, false
	}
	defer s.mu.Unlock()
	return s.snapshotLocked(), true
}

func (s *lcagentSession) StateSnapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stateSnapshotLocked()
}

func (s *lcagentSession) TryStateSnapshot() (Snapshot, bool) {
	if s == nil || !s.mu.TryLock() {
		return Snapshot{}, false
	}
	defer s.mu.Unlock()
	return s.stateSnapshotLocked(), true
}

func (s *lcagentSession) Submit(prompt string) error {
	return s.SubmitInput(Submission{Text: prompt})
}

func (s *lcagentSession) SubmitInput(input Submission) error {

	if input.Empty() {
		return nil
	}
	unlockAdmission, admissionErr := beginManagedSubmission(s.turnAdmission, input)
	if admissionErr != nil {
		return admissionErr
	}
	defer unlockAdmission()
	transcriptText := input.TranscriptText()
	displayText := firstNonEmpty(input.TranscriptDisplayText(), transcriptText)
	s.mu.Lock()
	if err := s.controlInput.accept(input); err != nil {
		s.mu.Unlock()
		return err
	}
	if input.RequireIdle && (s.busy || s.closed || s.pendingApproval != nil || s.pendingToolInput != nil) {
		s.mu.Unlock()
		return fmt.Errorf("caller is not idle; review delivery cannot steer it")
	}
	if s.busy && s.stdin != nil {
		stdin := s.stdin
		s.status = "Queued steer for LCAgent"
		s.lastError = ""
		s.appendEntryLocked(TranscriptUser, displayText)
		s.appendEntryLocked(TranscriptStatus, "Queued for LCAgent; it will be read at the next turn boundary. Use ctrl+c to interrupt the current run.")
		s.pendingSteerEchoes = append(s.pendingSteerEchoes, strings.TrimSpace(transcriptText))
		s.mu.Unlock()
		if s.notify != nil {
			s.notify()
		}
		payload, err := json.Marshal(map[string]string{
			"type":    "steer",
			"message": transcriptText,
		})
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintln(stdin, string(payload)); err != nil {
			s.appendAsync(TranscriptError, "LCAgent steer failed: "+err.Error())
			return err
		}
		requestManagedBrowserHideAfterSubmission(s.dataDir, s.managedBrowserSessionKey, s.playwrightPolicy)
		return nil
	}
	s.mu.Unlock()
	if err := s.startRunAsync(transcriptText, input.TranscriptDisplayText()); err != nil {
		return err
	}
	requestManagedBrowserHideAfterSubmission(s.dataDir, s.managedBrowserSessionKey, s.playwrightPolicy)
	return nil
}

func (s *lcagentSession) ShowStatus() error {
	s.mu.Lock()
	s.appendEntryLocked(TranscriptStatus, s.statusTextLocked())
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}
	return nil
}

func (s *lcagentSession) ShowPermissions() error {
	s.mu.Lock()
	s.appendEntryLocked(TranscriptStatus, s.permissionsTextLocked(false))
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}
	return nil
}

func (s *lcagentSession) SetPermissionLevel(level string) error {
	level, err := lcagentNormalizeAutoLevel(level)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return fmt.Errorf("LCAgent session is closed")
	}
	s.sessionAuto = level
	message := "LCAgent permission level set to " + lcagentAutoLabel(level) + "."
	if s.busy {
		message += " The running turn keeps the level it launched with; the next prompt in this session will use " + lcagentAutoLabel(level) + "."
	} else {
		message += " The next prompt in this session will use " + lcagentAutoLabel(level) + "."
	}
	s.status = message
	s.appendEntryLocked(TranscriptStatus, message)
	s.touchLocked()
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}
	return nil
}

func (s *lcagentSession) ShowGoal() error {
	return s.unsupportedNotice("LCAgent goal state is not wired yet.")
}

func (s *lcagentSession) SetGoal(string, *int64) error {
	return s.unsupportedNotice("LCAgent goals are not wired yet.")
}

func (s *lcagentSession) PauseGoal() error {
	return s.unsupportedNotice("LCAgent goals are not wired yet.")
}

func (s *lcagentSession) ResumeGoal() error {
	return s.unsupportedNotice("LCAgent goals are not wired yet.")
}

func (s *lcagentSession) ClearGoal() error {
	return s.unsupportedNotice("LCAgent goals are not wired yet.")
}

func (s *lcagentSession) Compact() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return fmt.Errorf("LCAgent session is closed")
	}
	if s.busy {
		s.mu.Unlock()
		return fmt.Errorf("cannot compact while LCAgent is running")
	}
	sessionID := strings.TrimSpace(s.runID)
	dataDir := s.dataDir
	projectPath := s.projectPath
	s.mu.Unlock()

	trace, err := LoadLCAgentTrace(dataDir, sessionID, projectPath)
	if err != nil {
		if sessionID == "" && strings.Contains(err.Error(), "artifact not found") {
			return s.unsupportedNotice("No LCAgent session to compact yet.")
		}
		return err
	}
	path, summary, err := writeLCAgentCompactSummary(dataDir, trace)
	if err != nil {
		return err
	}
	notice := "LCAgent compact summary refreshed"
	if path != "" {
		notice += ": " + path
	}
	s.mu.Lock()
	if trace.SessionID != "" {
		s.runID = trace.SessionID
		s.rememberResumeIDLocked(trace.SessionID)
	}
	s.status = notice
	s.appendEntryLocked(TranscriptStatus, notice)
	s.appendEntryLocked(TranscriptStatus, summary)
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}
	return nil
}

func (s *lcagentSession) Review() error {
	prompt, ok, err := lcagentReviewPrompt(s.projectPath)
	if err != nil {
		return err
	}
	if !ok {
		return s.unsupportedNotice("No uncommitted changes to review.")
	}
	return s.startRunWithOptionsAsync(prompt, "/review current uncommitted changes", lcagentRunOptions{
		autoOverride:   "off",
		disableResume:  true,
		startingStatus: "Starting LCAgent review",
		runningStatus:  "LCAgent reviewing uncommitted changes",
	})
}

func (s *lcagentSession) ListModels() ([]ModelOption, error) {
	s.mu.Lock()
	cfg := LCAgentModelListConfig{
		Provider:         firstNonEmpty(s.pendingModelProvider, s.provider),
		Model:            firstNonEmpty(s.pendingModel, s.model),
		IncludeAvailable: true,
		EnvFile:          s.envFile,
		OpenAIAPIKey:     s.openAIAPIKey,
		OpenRouterAPIKey: s.openRouterAPIKey,
		DeepSeekAPIKey:   s.deepSeekAPIKey,
		MoonshotAPIKey:   s.moonshotAPIKey,
		XiaomiAPIKey:     s.xiaomiAPIKey,
		XiaomiBaseURL:    s.xiaomiBaseURL,
		OllamaAPIKey:     s.ollamaAPIKey,
		OllamaBaseURL:    s.ollamaBaseURL,
		OllamaModel:      s.ollamaModel,
		RequestTimeout:   s.requestTimeout,
	}
	s.mu.Unlock()
	models, err := LCAgentModelOptions(context.Background(), cfg)
	if len(models) > 0 {
		return models, nil
	}
	return nil, err
}

type LCAgentModelListConfig struct {
	Provider         string
	Model            string
	IncludeAvailable bool
	EnvFile          string
	OpenAIAPIKey     string
	OpenRouterAPIKey string
	DeepSeekAPIKey   string
	MoonshotAPIKey   string
	XiaomiAPIKey     string
	XiaomiBaseURL    string
	ZaiAPIKey        string
	ZaiBaseURL       string
	OllamaAPIKey     string
	OllamaBaseURL    string
	OllamaModel      string
	RequestTimeout   time.Duration
}

func LCAgentModelOptions(ctx context.Context, cfg LCAgentModelListConfig) ([]ModelOption, error) {
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" {
		provider = lcagentDefaultProvider
	}
	if strings.TrimSpace(cfg.Model) == "" && strings.EqualFold(provider, "ollama") {
		cfg.Model = strings.TrimSpace(cfg.OllamaModel)
	}
	if cfg.IncludeAvailable {
		return lcagentAvailableModelOptions(ctx, cfg, provider)
	}
	cfg.Model = modeladapter.NormalizeModelForProvider(provider, cfg.Model)
	curated := lcagentModelOptionsForProvider(provider)
	live, err := lcagentProviderModelOptions(ctx, cfg, provider)
	if err != nil {
		return lcagentModelOptionsWithCurrent(curated, cfg.Model, false, provider), err
	}
	merged := mergeLCAgentModelOptions(curated, live)
	return lcagentModelOptionsWithCurrent(merged, cfg.Model, true, provider), nil
}

func CheckLCAgentProviderAccess(ctx context.Context, req LaunchRequest) error {
	provider, err := lcagentProviderValue(req.LCAgentProvider)
	if err != nil {
		return err
	}
	routePreset, err := lcagentRoutePresetValue(req.LCAgentRoutePreset)
	if err != nil {
		return err
	}
	modelProvider := firstNonEmpty(lcagentRoutePresetProvider(routePreset), provider)
	model := modeladapter.NormalizeModelForProvider(modelProvider, req.PendingModel)
	if model == "" && strings.EqualFold(modelProvider, "ollama") {
		model = strings.TrimSpace(req.LCAgentOllamaModel)
	}
	if model == "" {
		model = lcagentDefaultModel(modelProvider)
	}
	if !lcagentLaunchHasCredential(req, modelProvider) {
		return nil
	}
	cfg := LCAgentModelListConfig{
		Provider:         modelProvider,
		Model:            model,
		EnvFile:          req.LCAgentEnvFile,
		OpenAIAPIKey:     req.LCAgentOpenAIAPIKey,
		OpenRouterAPIKey: req.LCAgentOpenRouterAPIKey,
		DeepSeekAPIKey:   req.LCAgentDeepSeekAPIKey,
		MoonshotAPIKey:   req.LCAgentMoonshotAPIKey,
		XiaomiAPIKey:     req.LCAgentXiaomiAPIKey,
		XiaomiBaseURL:    req.LCAgentXiaomiBaseURL,
		ZaiAPIKey:        req.LCAgentZaiAPIKey,
		ZaiBaseURL:       req.LCAgentZaiBaseURL,
		OllamaAPIKey:     req.LCAgentOllamaAPIKey,
		OllamaBaseURL:    req.LCAgentOllamaBaseURL,
		OllamaModel:      req.LCAgentOllamaModel,
		RequestTimeout:   req.LCAgentRequestTimeout,
	}
	checkCtx := ctx
	cancel := func() {}
	if _, ok := ctx.Deadline(); !ok {
		checkCtx, cancel = context.WithTimeout(ctx, lcagentModelListTimeout(req.LCAgentRequestTimeout))
	}
	defer cancel()
	if _, err := LCAgentModelOptions(checkCtx, cfg); err != nil {
		return fmt.Errorf("LCAgent %s provider check failed before launch: %w", lcagentProviderDisplayName(modelProvider), err)
	}
	return nil
}

func lcagentLaunchHasCredential(req LaunchRequest, provider string) bool {
	if strings.EqualFold(strings.TrimSpace(provider), "ollama") {
		return true
	}
	if strings.TrimSpace(req.LCAgentEnvFile) != "" {
		return true
	}
	keyName, key := lcagentLaunchCredential(req, provider)
	if strings.TrimSpace(key) != "" {
		return true
	}
	return keyName != "" && strings.TrimSpace(os.Getenv(keyName)) != ""
}

func lcagentLaunchCredential(req LaunchRequest, provider string) (string, string) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai":
		return "OPENAI_API_KEY", strings.TrimSpace(req.LCAgentOpenAIAPIKey)
	case "", "openrouter":
		return "OPENROUTER_API_KEY", strings.TrimSpace(req.LCAgentOpenRouterAPIKey)
	case "deepseek":
		return "DEEPSEEK_API_KEY", strings.TrimSpace(req.LCAgentDeepSeekAPIKey)
	case "moonshot":
		return "MOONSHOT_API_KEY", strings.TrimSpace(req.LCAgentMoonshotAPIKey)
	case "xiaomi":
		return "XIAOMI_API_KEY", strings.TrimSpace(req.LCAgentXiaomiAPIKey)
	case "zai":
		return "ZAI_API_KEY", strings.TrimSpace(req.LCAgentZaiAPIKey)
	case "ollama":
		return "OLLAMA_API_KEY", strings.TrimSpace(req.LCAgentOllamaAPIKey)
	default:
		return "", ""
	}
}

func lcagentAvailableModelOptions(ctx context.Context, cfg LCAgentModelListConfig, selectedProvider string) ([]ModelOption, error) {
	providers := lcagentAvailableModelProviders(cfg, selectedProvider)
	var merged []ModelOption
	var firstErr error
	for _, provider := range providers {
		providerCfg := cfg
		providerCfg.Provider = provider
		providerCfg.IncludeAvailable = false
		providerCfg.Model = ""
		if provider == selectedProvider {
			providerCfg.Model = modeladapter.NormalizeModelForProvider(provider, cfg.Model)
		}
		options, err := LCAgentModelOptions(ctx, providerCfg)
		if err != nil && firstErr == nil && lcagentModelListErrorShouldSurface(cfg, selectedProvider, provider) {
			firstErr = err
		}
		for _, option := range options {
			if strings.TrimSpace(option.ModelProvider) == "" {
				option.ModelProvider = provider
			}
			if provider != selectedProvider && option.IsDefault {
				option.IsDefault = false
			}
			if provider != selectedProvider {
				option.DisplayName = lcagentProviderDisplayName(provider) + ": " + strings.TrimSpace(firstNonEmpty(option.DisplayName, option.Model))
			}
			merged = append(merged, option)
		}
	}
	if len(merged) == 0 {
		return nil, firstErr
	}
	return merged, firstErr
}

func lcagentAvailableModelProviders(cfg LCAgentModelListConfig, selectedProvider string) []string {
	selectedProvider = strings.ToLower(strings.TrimSpace(selectedProvider))
	if selectedProvider == "" {
		selectedProvider = lcagentDefaultProvider
	}
	all := []string{"openrouter", "openai", "deepseek", "moonshot", "xiaomi", "zai", "ollama"}
	out := []string{selectedProvider}
	for _, provider := range all {
		if provider == selectedProvider {
			continue
		}
		out = append(out, provider)
	}
	return out
}

func lcagentModelListErrorShouldSurface(cfg LCAgentModelListConfig, selectedProvider, provider string) bool {
	provider = strings.ToLower(strings.TrimSpace(provider))
	selectedProvider = strings.ToLower(strings.TrimSpace(selectedProvider))
	if provider == selectedProvider {
		return true
	}
	if strings.TrimSpace(lcagentModelListAPIKey(provider, cfg)) != "" {
		return true
	}
	switch provider {
	case "openai":
		return strings.TrimSpace(os.Getenv("OPENAI_API_KEY")) != ""
	case "deepseek":
		return strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY")) != ""
	case "moonshot":
		return strings.TrimSpace(os.Getenv("MOONSHOT_API_KEY")) != ""
	case "xiaomi":
		return strings.TrimSpace(os.Getenv("XIAOMI_API_KEY")) != ""
	case "zai":
		return strings.TrimSpace(os.Getenv("ZAI_API_KEY")) != ""
	case "ollama":
		return strings.TrimSpace(cfg.OllamaBaseURL) != "" ||
			strings.TrimSpace(cfg.OllamaAPIKey) != "" ||
			strings.TrimSpace(os.Getenv("OLLAMA_BASE_URL")) != "" ||
			strings.TrimSpace(os.Getenv("OLLAMA_API_KEY")) != ""
	default:
		return strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")) != ""
	}
}

func lcagentProviderModelOptions(ctx context.Context, cfg LCAgentModelListConfig, provider string) ([]ModelOption, error) {
	client, err := lcagentModelListClient(provider, cfg)
	if err != nil {
		return nil, err
	}
	listed, err := client.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	defaultModel := lcagentDefaultModel(provider)
	options := make([]ModelOption, 0, len(listed))
	for _, item := range listed {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		displayName := strings.TrimSpace(item.Name)
		if displayName == "" {
			displayName = id
		}
		description := strings.TrimSpace(item.Description)
		if description == "" {
			description = "Returned by the " + lcagentProviderDisplayName(provider) + " model list."
		}
		options = append(options, ModelOption{
			ID:                        id,
			Model:                     id,
			ModelProvider:             provider,
			DisplayName:               displayName,
			Description:               description,
			SupportedReasoningEfforts: lcagentReasoningEffortOptionsForProvider(provider, id),
			DefaultReasoningEffort:    lcagentDefaultReasoningEffort(provider, id),
			IsDefault:                 strings.EqualFold(id, defaultModel),
		})
	}
	if len(options) == 0 {
		return nil, fmt.Errorf("%s model list returned no usable models", lcagentProviderDisplayName(provider))
	}
	return options, nil
}

func lcagentModelListClient(provider string, cfg LCAgentModelListConfig) (*modeladapter.Client, error) {
	adapterCfg := modeladapter.OpenRouterConfig{
		APIKey:         lcagentModelListAPIKey(provider, cfg),
		BaseURL:        lcagentModelListBaseURL(provider, cfg),
		Model:          firstNonEmpty(strings.TrimSpace(cfg.Model), lcagentModelListDefaultModel(provider, cfg)),
		EnvFile:        strings.TrimSpace(cfg.EnvFile),
		RequestTimeout: lcagentModelListTimeout(cfg.RequestTimeout),
	}
	switch provider {
	case "openai":
		return modeladapter.NewOpenAIClient(adapterCfg)
	case "deepseek":
		return modeladapter.NewDeepSeekClient(adapterCfg)
	case "moonshot":
		return modeladapter.NewMoonshotClient(adapterCfg)
	case "xiaomi":
		return modeladapter.NewXiaomiClient(adapterCfg)
	case "zai":
		return modeladapter.NewZaiClient(adapterCfg)
	case "ollama":
		return modeladapter.NewOllamaClient(adapterCfg)
	default:
		return modeladapter.NewOpenRouterClient(adapterCfg)
	}
}

func lcagentModelListBaseURL(provider string, cfg LCAgentModelListConfig) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "xiaomi":
		return strings.TrimSpace(cfg.XiaomiBaseURL)
	case "zai":
		return strings.TrimSpace(cfg.ZaiBaseURL)
	case "ollama":
		return strings.TrimSpace(cfg.OllamaBaseURL)
	}
	return ""
}

func lcagentModelListAPIKey(provider string, cfg LCAgentModelListConfig) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai":
		return strings.TrimSpace(cfg.OpenAIAPIKey)
	case "deepseek":
		return strings.TrimSpace(cfg.DeepSeekAPIKey)
	case "moonshot":
		return strings.TrimSpace(cfg.MoonshotAPIKey)
	case "xiaomi":
		return strings.TrimSpace(cfg.XiaomiAPIKey)
	case "zai":
		return strings.TrimSpace(cfg.ZaiAPIKey)
	case "ollama":
		return strings.TrimSpace(cfg.OllamaAPIKey)
	default:
		return strings.TrimSpace(cfg.OpenRouterAPIKey)
	}
}

func lcagentModelListDefaultModel(provider string, cfg LCAgentModelListConfig) string {
	if strings.EqualFold(strings.TrimSpace(provider), "ollama") {
		return strings.TrimSpace(cfg.OllamaModel)
	}
	return lcagentDefaultModel(provider)
}

func lcagentModelListTimeout(timeout time.Duration) time.Duration {
	if timeout <= 0 {
		return 15 * time.Second
	}
	if timeout > 30*time.Second {
		return 30 * time.Second
	}
	return timeout
}

func lcagentModelOptionsForProvider(provider string) []ModelOption {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		provider = lcagentDefaultProvider
	}
	defaultModel := lcagentDefaultModel(provider)
	option := func(model, displayName, description, defaultReasoning string, isDefault bool) ModelOption {
		return ModelOption{
			ID:                        model,
			Model:                     model,
			ModelProvider:             provider,
			DisplayName:               displayName,
			Description:               description,
			SupportedReasoningEfforts: lcagentReasoningEffortOptionsForProvider(provider, model),
			DefaultReasoningEffort:    defaultReasoning,
			IsDefault:                 isDefault,
		}
	}
	switch provider {
	case "openrouter":
		return []ModelOption{
			option(modeladapter.DefaultOpenRouterModel, "Balanced: DeepSeek V4 Pro", "Recommended balanced OpenRouter coding route.", "", defaultModel == modeladapter.DefaultOpenRouterModel),
			option("openai/gpt-5.6", "Quality: GPT-5.6", "Higher-quality OpenRouter coding route.", "low", defaultModel == "openai/gpt-5.6"),
			option("xiaomi/mimo-v2.5-pro", "Benchmark: MiMo 2.5 Pro", "Xiaomi MiMo-V2.5-Pro benchmark route through OpenRouter.", "low", defaultModel == "xiaomi/mimo-v2.5-pro"),
			option("deepseek/deepseek-v4-flash", "Cheap Scout: DeepSeek V4 Flash", "Lower-cost route for bounded read-first exploration.", "", defaultModel == "deepseek/deepseek-v4-flash"),
		}
	case "deepseek":
		return []ModelOption{
			option(modelcatalog.DeepSeekProModel, "DeepSeek V4 Pro", "Direct DeepSeek Pro coding route.", lcagentDefaultReasoningEffort(provider, modelcatalog.DeepSeekProModel), defaultModel == modelcatalog.DeepSeekProModel),
			option(modelcatalog.DeepSeekLatestFlashModel, "DeepSeek V4.1 Flash", "Direct DeepSeek Flash route (rolling alias).", lcagentDefaultReasoningEffort(provider, modelcatalog.DeepSeekLatestFlashModel), defaultModel == modelcatalog.DeepSeekLatestFlashModel),
		}
	case "moonshot":
		return []ModelOption{
			option(modeladapter.DefaultMoonshotModel, "Balanced: Kimi K2.7 Code", "Direct Moonshot/Kimi coding route.", "", true),
			option("kimi-k3", "Thinking: Kimi K3", "Direct Moonshot/Kimi thinking route with reasoning effort control.", lcagentDefaultReasoningEffort(provider, "kimi-k3"), defaultModel == "kimi-k3"),
		}
	case "zai":
		return []ModelOption{
			option(modeladapter.DefaultZaiModel, "Balanced: GLM-5.1", "Direct Z.ai GLM coding route.", "", true),
			option(modelcatalog.ZaiProModel, "Quality: GLM-5.3", "Direct Z.ai GLM-5.3 route with reasoning effort control.", lcagentDefaultReasoningEffort(provider, modelcatalog.ZaiProModel), defaultModel == modelcatalog.ZaiProModel),
			option(modelcatalog.ZaiFlashModel, "Fast: GLM-5.3 Flash", "Lower-cost Z.ai GLM route for bounded work.", "", defaultModel == modelcatalog.ZaiFlashModel),
		}
	case "xiaomi":
		return []ModelOption{
			option(modeladapter.DefaultXiaomiModel, "Balanced: MiMo 2.5 Pro", "Direct Xiaomi MiMo coding route.", "low", true),
		}
	case "openai":
		return []ModelOption{
			option(modeladapter.DefaultOpenAIModel, "Quality: GPT-5.6", "Direct OpenAI coding route.", "low", true),
			option(config.DefaultOpenAIProjectModel, "Fast: GPT-5.6 Luna", "Efficient OpenAI route for bounded background work.", "low", false),
		}
	case "ollama":
		return nil
	default:
		return []ModelOption{
			option(defaultModel, defaultModel, "Experimental LCAgent tool-calling model.", "", true),
		}
	}
}

func lcagentOpenAIStyleReasoningEffortOptions() []ReasoningEffortOption {
	return []ReasoningEffortOption{
		{ReasoningEffort: "low", Description: "Light reasoning for coding turns."},
		{ReasoningEffort: "medium", Description: "More reasoning for harder coding turns."},
		{ReasoningEffort: "high", Description: "Deeper reasoning for difficult reviews or refactors."},
		{ReasoningEffort: "xhigh", Description: "Extra reasoning depth above high for demanding coding turns."},
	}
}

// lcagentOpenAIReasoningEffortOptions is model-aware because the GPT-5.6
// generation added a "max" rung above "xhigh" that GPT-5.5 and earlier reject.
// The shared OpenAI-style ladder stops at xhigh, which hid that rung from every
// direct OpenAI route even though the API accepts it.
func lcagentOpenAIReasoningEffortOptions(model string) []ReasoningEffortOption {
	options := lcagentOpenAIStyleReasoningEffortOptions()
	if modeladapter.OpenAISupportsMaxReasoningEffort(model) {
		options = append(options, ReasoningEffortOption{
			ReasoningEffort: "max",
			Description:     "Maximum OpenAI reasoning for the hardest coding turns; slowest and most expensive.",
		})
	}
	return options
}

// lcagentOpenRouterReasoningEffortOptions keys the ladder off the routed model
// rather than the router. A DeepSeek or Kimi model reached through OpenRouter is
// still that model: it keeps its own "max" rung, and a kimi-k2.x route still
// rejects reasoning effort outright. Treating every OpenRouter model as
// OpenAI-style both hid rungs and offered ones the model refuses.
func lcagentOpenRouterReasoningEffortOptions(model string) []ReasoningEffortOption {
	switch modeladapter.ProviderForModel(model) {
	case "deepseek":
		return lcagentDeepSeekReasoningEffortOptions()
	case "moonshot":
		if modeladapter.MoonshotSupportsReasoningEffort(model) {
			return lcagentMoonshotReasoningEffortOptions()
		}
		return nil
	case "openai":
		return lcagentOpenAIReasoningEffortOptions(model)
	default:
		return lcagentOpenAIStyleReasoningEffortOptions()
	}
}

func lcagentGenericReasoningEffortOptions() []ReasoningEffortOption {
	return []ReasoningEffortOption{
		{ReasoningEffort: "low", Description: "Light reasoning for coding turns."},
		{ReasoningEffort: "medium", Description: "More reasoning for harder coding turns."},
		{ReasoningEffort: "high", Description: "Deeper reasoning for difficult reviews or refactors."},
	}
}

func lcagentDeepSeekReasoningEffortOptions() []ReasoningEffortOption {
	return []ReasoningEffortOption{
		{ReasoningEffort: "high", Description: "Recommended DeepSeek thinking effort for coding turns; this is the safer default."},
		{ReasoningEffort: "max", Description: "Maximum DeepSeek reasoning for hard diagnostics; can cost more and over-invest in a bad repair path."},
	}
}

// lcagentReasoningEffortOptionsForProvider is model-aware: some providers gate
// reasoning effort per model (for example Moonshot supports it on kimi-k3 but
// not on kimi-k2.x), so capability is keyed by model identity, not just route.
func lcagentReasoningEffortOptionsForProvider(provider, model string) []ReasoningEffortOption {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "", "xiaomi":
		return lcagentOpenAIStyleReasoningEffortOptions()
	case "openai":
		return lcagentOpenAIReasoningEffortOptions(model)
	case "openrouter":
		return lcagentOpenRouterReasoningEffortOptions(model)
	case "moonshot":
		if modeladapter.MoonshotSupportsReasoningEffort(model) {
			return lcagentMoonshotReasoningEffortOptions()
		}
		return nil
	case "zai":
		if modeladapter.ZaiSupportsReasoningEffort(model) {
			return lcagentZaiReasoningEffortOptions()
		}
		return nil
	case "ollama":
		return nil
	case "deepseek":
		return lcagentDeepSeekReasoningEffortOptions()
	default:
		return lcagentGenericReasoningEffortOptions()
	}
}

func LCAgentReasoningEffortOptionsForProvider(provider string) []ReasoningEffortOption {
	return append([]ReasoningEffortOption(nil), lcagentReasoningEffortOptionsForProvider(provider, "")...)
}

// LCAgentReasoningEffortOptionsForModel returns the reasoning effort options
// for a specific provider model. Prefer it over the provider-level helper
// whenever the model ID is known.
func LCAgentReasoningEffortOptionsForModel(provider, model string) []ReasoningEffortOption {
	return append([]ReasoningEffortOption(nil), lcagentReasoningEffortOptionsForProvider(provider, model)...)
}

func lcagentReasoningEffortForProvider(provider, model, reasoningEffort string) string {
	reasoningEffort = strings.TrimSpace(reasoningEffort)
	options := lcagentReasoningEffortOptionsForProvider(provider, model)
	if len(options) == 0 || reasoningEffort == "" {
		return ""
	}
	for _, option := range options {
		if strings.EqualFold(strings.TrimSpace(option.ReasoningEffort), reasoningEffort) {
			return strings.TrimSpace(option.ReasoningEffort)
		}
	}
	return lcagentFallbackReasoningEffortWithin(options, provider, model)
}

// lcagentFallbackReasoningEffortWithin keeps the fallback inside the ladder the
// picker actually offered. The provider default is derived separately from the
// options list, so for a custom or router-qualified model it could name a rung
// the options omit and hand the session an effort no UI ever showed.
func lcagentFallbackReasoningEffortWithin(options []ReasoningEffortOption, provider, model string) string {
	fallback := strings.TrimSpace(lcagentDefaultReasoningEffort(provider, model))
	for _, option := range options {
		if strings.EqualFold(strings.TrimSpace(option.ReasoningEffort), fallback) {
			return strings.TrimSpace(option.ReasoningEffort)
		}
	}
	return strings.TrimSpace(options[0].ReasoningEffort)
}

func lcagentDefaultReasoningEffort(provider, model string) string {
	provider = strings.ToLower(strings.TrimSpace(provider))
	model = strings.ToLower(strings.TrimSpace(model))
	if provider == "deepseek" {
		return "high"
	}
	if provider == "openai" || strings.HasPrefix(model, "openai/") {
		return "low"
	}
	if provider == "zai" && modeladapter.ZaiSupportsReasoningEffort(model) {
		return "high"
	}
	if modeladapter.MoonshotSupportsReasoningEffort(model) {
		return "max"
	}
	return ""
}

// LCAgentDefaultReasoningEffort returns the default reasoning effort lcagent
// requests for a provider model, or "" when the provider default should apply.
func LCAgentDefaultReasoningEffort(provider, model string) string {
	return lcagentDefaultReasoningEffort(provider, model)
}

func lcagentMoonshotReasoningEffortOptions() []ReasoningEffortOption {
	return []ReasoningEffortOption{
		{ReasoningEffort: "low", Description: "Light Kimi thinking for simpler coding turns."},
		{ReasoningEffort: "high", Description: "Deeper Kimi thinking for difficult reviews or refactors."},
		{ReasoningEffort: "max", Description: "Maximum Kimi thinking effort; this is the kimi-k3 default."},
	}
}

func lcagentZaiReasoningEffortOptions() []ReasoningEffortOption {
	return []ReasoningEffortOption{
		{ReasoningEffort: "low", Description: "Light GLM thinking for simpler coding turns."},
		{ReasoningEffort: "high", Description: "Deeper GLM thinking for difficult reviews or refactors."},
		{ReasoningEffort: "max", Description: "Maximum GLM thinking effort."},
	}
}

func mergeLCAgentModelOptions(curated, discovered []ModelOption) []ModelOption {
	// Discovery determines availability and ordering. The built-in catalog only
	// supplies friendly metadata; unlisted recommendations must not masquerade
	// as currently available models. The caller preserves a configured custom ID.
	metadata := map[string]ModelOption{}
	for _, option := range curated {
		key := strings.ToLower(strings.TrimSpace(option.Model))
		if key != "" {
			metadata[key] = option
		}
	}
	merged := make([]ModelOption, 0, len(discovered))
	for _, option := range discovered {
		key := strings.ToLower(strings.TrimSpace(option.Model))
		if key == "" {
			continue
		}
		if hint, ok := metadata[key]; ok {
			if strings.TrimSpace(option.DisplayName) == "" || strings.EqualFold(option.DisplayName, option.Model) {
				option.DisplayName = hint.DisplayName
			}
			option.Description = strings.TrimSpace(option.Description + " " + hint.Description + " Verified by provider model list.")
			option.IsDefault = option.IsDefault || hint.IsDefault
		}
		merged = append(merged, option)
	}
	return merged
}

func lcagentModelOptionsWithCurrent(models []ModelOption, current string, checkedProviderList bool, provider string) []ModelOption {
	current = strings.TrimSpace(current)
	if current == "" || lcagentModelOptionExists(models, current) {
		return models
	}
	reasoningEfforts := lcagentReasoningEffortOptionsForProvider(provider, current)
	description := "Custom LCAgent model."
	if checkedProviderList {
		description = "Custom LCAgent model. The provider model list did not return this ID."
	}
	return append([]ModelOption{{
		ID:                        current,
		Model:                     current,
		ModelProvider:             provider,
		DisplayName:               current,
		Description:               description,
		SupportedReasoningEfforts: reasoningEfforts,
		DefaultReasoningEffort:    lcagentDefaultReasoningEffort(provider, current),
	}}, models...)
}

func lcagentProviderDisplayName(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai":
		return "OpenAI"
	case "deepseek":
		return "DeepSeek"
	case "moonshot":
		return "Moonshot"
	case "xiaomi":
		return "Xiaomi"
	case "zai":
		return "Z.ai"
	case "ollama":
		return "Ollama"
	default:
		return "OpenRouter"
	}
}

// LCAgentModelProviderMismatch describes a direct-provider model selection
// that would be resolved to another known direct provider at launch time.
type LCAgentModelProviderMismatch struct {
	ConfiguredProvider string
	ResolvedProvider   string
	Model              string
	NormalizedModel    string
}

// LCAgentKnownModelProviderMismatch reports whether model is recognized as
// belonging to a different direct LCAgent provider than provider. OpenRouter is
// intentionally accepted because it can route cross-provider model IDs.
func LCAgentKnownModelProviderMismatch(provider, model string) (LCAgentModelProviderMismatch, bool) {
	configuredProvider := strings.ToLower(strings.TrimSpace(provider))
	if configuredProvider == "" {
		configuredProvider = lcagentDefaultProvider
	}
	model = strings.TrimSpace(model)
	if configuredProvider == "openrouter" || model == "" {
		return LCAgentModelProviderMismatch{}, false
	}
	if modeladapter.ModelIsKnownForProvider(configuredProvider, modeladapter.NormalizeModelForProvider(configuredProvider, model)) {
		return LCAgentModelProviderMismatch{}, false
	}
	resolvedProvider := lcagentDirectProviderForKnownModel(model)
	if resolvedProvider == "" || resolvedProvider == configuredProvider {
		return LCAgentModelProviderMismatch{}, false
	}
	return LCAgentModelProviderMismatch{
		ConfiguredProvider: configuredProvider,
		ResolvedProvider:   resolvedProvider,
		Model:              model,
		NormalizedModel:    modeladapter.NormalizeModelForProvider(resolvedProvider, model),
	}, true
}

// LCAgentProviderDisplayName returns the user-facing provider label.
func LCAgentProviderDisplayName(provider string) string {
	return lcagentProviderDisplayName(provider)
}

func lcagentModelOptionExists(models []ModelOption, id string) bool {
	for _, option := range models {
		if strings.EqualFold(strings.TrimSpace(option.ID), strings.TrimSpace(id)) ||
			strings.EqualFold(strings.TrimSpace(option.Model), strings.TrimSpace(id)) {
			return true
		}
	}
	return false
}

// StageLaunchSettings saves configuration for the next turn without replacing
// the session or canceling its current subprocess. Apply it only after idle so
// tools and provider requests in flight retain the settings they started with.
func (s *lcagentSession) StageLaunchSettings(req LaunchRequest) error {
	if err := req.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(req.ProjectPath) != s.projectPath {
		return ErrSessionChanged
	}
	provider, err := lcagentProviderValue(req.LCAgentProvider)
	if err != nil {
		return err
	}
	route, err := lcagentRoutePresetValue(req.LCAgentRoutePreset)
	if err != nil {
		return err
	}
	if _, err := lcagentToolProfileValue(req.LCAgentToolProfile); err != nil {
		return err
	}
	if _, err := lcagentContextProfileValue(req.LCAgentContextProfile); err != nil {
		return err
	}
	modelProvider := firstNonEmpty(lcagentRoutePresetProvider(route), provider)
	model := strings.TrimSpace(req.PendingModel)
	if model == "" && strings.EqualFold(modelProvider, "ollama") {
		model = strings.TrimSpace(req.LCAgentOllamaModel)
	}
	model = lcagentResolvedModelForSelection(modelProvider, route, model)
	reasoning := firstNonEmpty(req.PendingReasoning, lcagentRoutePresetReasoningEffort(route))
	req.LCAgentWritableRoots = append([]string(nil), req.LCAgentWritableRoots...)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("LCAgent session is closed")
	}
	s.pendingLaunchSettings = &req
	s.setPendingLaunchSelectionLocked(model, modelProvider, reasoning)
	// A local provider may resolve Auto only when its next process starts.
	// Retain that provider change even though no concrete model exists yet.
	if model == "" {
		s.pendingModelProvider = modelProvider
	}
	return nil
}

func (s *lcagentSession) applyPendingLaunchSettingsLocked() {
	req := s.pendingLaunchSettings
	if req == nil {
		return
	}
	s.pendingLaunchSettings = nil
	if s.pendingModelProvider != "" && s.pendingModelProvider != s.modelProvider && s.pendingModel == "" {
		s.model = ""
	}
	// Values were validated before staging. Preserve thread state, transcript,
	// task ownership and session permission overrides across configuration edits.
	s.provider, _ = lcagentProviderValue(req.LCAgentProvider)
	s.routePreset, _ = lcagentRoutePresetValue(req.LCAgentRoutePreset)
	s.toolProfile, _ = lcagentToolProfileValue(req.LCAgentToolProfile)
	s.contextProfile, _ = lcagentContextProfileValue(req.LCAgentContextProfile)
	s.requestTimeout = lcagentRequestTimeoutValue(req.LCAgentRequestTimeout)
	s.execPath = strings.TrimSpace(req.LCAgentPath)
	s.envFile = strings.TrimSpace(req.LCAgentEnvFile)
	s.openAIAPIKey = strings.TrimSpace(req.LCAgentOpenAIAPIKey)
	s.openRouterAPIKey = strings.TrimSpace(req.LCAgentOpenRouterAPIKey)
	s.deepSeekAPIKey = strings.TrimSpace(req.LCAgentDeepSeekAPIKey)
	s.moonshotAPIKey = strings.TrimSpace(req.LCAgentMoonshotAPIKey)
	s.xiaomiAPIKey = strings.TrimSpace(req.LCAgentXiaomiAPIKey)
	s.xiaomiBaseURL = strings.TrimSpace(req.LCAgentXiaomiBaseURL)
	s.zaiAPIKey = strings.TrimSpace(req.LCAgentZaiAPIKey)
	s.zaiBaseURL = strings.TrimSpace(req.LCAgentZaiBaseURL)
	s.ollamaAPIKey = strings.TrimSpace(req.LCAgentOllamaAPIKey)
	s.ollamaBaseURL = strings.TrimSpace(req.LCAgentOllamaBaseURL)
	s.ollamaModel = strings.TrimSpace(req.LCAgentOllamaModel)
	s.providerAccessCheck = req.LCAgentProviderAccessCheck
	s.auto = strings.TrimSpace(req.LCAgentAuto)
	s.adminWrite = req.LCAgentAdminWrite
	s.writableRoots = req.LCAgentWritableRoots
	s.utilityProvider = lcagentResolvedUtilityProvider(s.routePreset, s.provider, req.LCAgentUtilityProvider)
	s.utilityModel = modeladapter.NormalizeModelForProvider(s.utilityProvider, lcagentResolvedUtilityModel(s.routePreset, s.provider, firstNonEmpty(s.pendingModel, s.model), req.LCAgentUtilityProvider, req.LCAgentUtilityModel))
	s.utilityReasoning = strings.TrimSpace(req.LCAgentUtilityReasoning)
	s.visionProvider = lcagentVisionProviderValue(req.LCAgentVisionProvider)
	s.visionModel = strings.TrimSpace(req.LCAgentVisionModel)
	s.visionReasoning = strings.TrimSpace(req.LCAgentVisionReasoning)
	s.mainVisionProvider = req.LCAgentMainVisionProvider
	s.mainVisionModel = req.LCAgentMainVisionModel
	s.webSearchBackend = lcagentWebSearchBackendValue(req.LCAgentWebSearchBackend)
	s.webSearchAPIKey = strings.TrimSpace(req.LCAgentWebSearchAPIKey)
	s.webSearchEngineID = strings.TrimSpace(req.LCAgentWebSearchEngineID)
	s.webSearchURL = strings.TrimSpace(req.LCAgentWebSearchURL)
	s.todoCaptureHandler = req.TodoCaptureHandler
	s.todoCaptureMode = todocapture.NormalizeCaptureMode(req.TodoCaptureMode)
	s.appDBPath = strings.TrimSpace(req.AppDBPath)
	s.appConfigPath = req.AppConfigPath
}

func (s *lcagentSession) StageModelOverride(model, reasoningEffort string) error {
	return s.StageModelProviderOverride("", model, reasoningEffort)
}

func (s *lcagentSession) StageModelProviderOverride(provider, model, reasoningEffort string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	provider = strings.ToLower(strings.TrimSpace(provider))
	model = strings.TrimSpace(model)
	if model != "" && strings.TrimSpace(s.routePreset) != "" && !lcagentRoutePresetMatchesModel(s.routePreset, model) {
		s.routePreset = ""
	}
	if provider != "" {
		s.provider = provider
		s.routePreset = ""
		model = modeladapter.NormalizeModelForProvider(provider, model)
	} else if model != "" && strings.TrimSpace(s.routePreset) == "" {
		provider = lcagentProviderForExplicitModel(s.provider, model)
		if provider != "" && !strings.EqualFold(provider, strings.TrimSpace(s.provider)) {
			s.provider = provider
			model = modeladapter.NormalizeModelForProvider(provider, model)
		}
	}
	if provider == "" {
		provider = firstNonEmpty(lcagentRoutePresetProvider(s.routePreset), s.provider, s.modelProvider, lcagentDefaultProvider)
	}
	if model == "" && provider != "" {
		model = lcagentDefaultModel(provider)
	}
	s.modelWarning = ""
	s.setPendingLaunchSelectionLocked(model, provider, reasoningEffort)
	return nil
}

func (s *lcagentSession) stagePendingLaunchSelection(model, provider, reasoningEffort string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setPendingLaunchSelectionLocked(model, provider, reasoningEffort)
}

func (s *lcagentSession) setPendingLaunchSelectionLocked(model, provider, reasoningEffort string) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	model = strings.TrimSpace(model)
	requestedReasoning := strings.TrimSpace(reasoningEffort)
	reasoningEffort = requestedReasoning
	currentProvider := firstNonEmpty(s.modelProvider, lcagentRoutePresetProvider(s.routePreset), s.provider, lcagentDefaultProvider)
	currentModel := firstNonEmpty(s.model, lcagentRoutePresetModel(s.routePreset), lcagentDefaultModel(currentProvider))
	currentReasoning := strings.TrimSpace(s.reasoningEffort)
	if provider == "" && model != "" {
		provider = lcagentProviderForExplicitModel(currentProvider, model)
	}
	if provider == "" {
		provider = currentProvider
	}
	if model == "" && reasoningEffort != "" {
		model = currentModel
	}
	if model != "" {
		model = modeladapter.NormalizeModelForProvider(provider, model)
	}
	if requestedReasoning != "" {
		reasoningEffort = lcagentReasoningEffortForProvider(provider, model, requestedReasoning)
	}
	if model == "" && reasoningEffort == "" {
		s.pendingModel = ""
		s.pendingModelProvider = ""
		s.pendingReasoning = ""
		return
	}
	if lcagentSameModelSelection(currentProvider, currentModel, currentReasoning, provider, model, reasoningEffort) {
		s.pendingModel = ""
		s.pendingModelProvider = ""
		s.pendingReasoning = ""
		return
	}
	s.pendingModel = model
	s.pendingModelProvider = provider
	s.pendingReasoning = reasoningEffort
}

func lcagentSameModelSelection(leftProvider, leftModel, leftReasoning, rightProvider, rightModel, rightReasoning string) bool {
	leftProvider = strings.ToLower(strings.TrimSpace(leftProvider))
	rightProvider = strings.ToLower(strings.TrimSpace(rightProvider))
	leftModel = modeladapter.NormalizeModelForProvider(leftProvider, leftModel)
	rightModel = modeladapter.NormalizeModelForProvider(rightProvider, rightModel)
	return strings.EqualFold(leftProvider, rightProvider) &&
		strings.EqualFold(strings.TrimSpace(leftModel), strings.TrimSpace(rightModel)) &&
		strings.EqualFold(strings.TrimSpace(leftReasoning), strings.TrimSpace(rightReasoning))
}

func (s *lcagentSession) Interrupt() error {
	s.mu.Lock()
	s.controlInput.stop()
	cancel := s.cancel
	cmd := s.cmd
	runID := strings.TrimSpace(s.runID)
	dataDir := s.dataDir
	if s.busy {
		s.status = "Interrupting LCAgent run..."
		s.lastError = "LCAgent run interrupted"
		s.appendEntryLocked(TranscriptStatus, s.status)
	}
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}
	if runID != "" {
		if err := appendLCAgentAbortMarker(dataDir, runID, "interrupted"); err != nil {
			s.appendAsync(TranscriptError, "LCAgent abort marker failed: "+err.Error())
		}
	}
	return cancelLCAgentRun(cancel, cmd)
}

func cancelLCAgentRun(cancel context.CancelFunc, cmd *exec.Cmd) error {
	if cancel != nil {
		cancel()
	}
	if cmd != nil {
		return terminateAppServerCommand(cmd)
	}
	return nil
}

func appendLCAgentAbortMarker(dataDir, runID, reason string) error {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return nil
	}
	path, err := findLCAgentSessionFile(dataDir, runID)
	if err != nil || path == "" {
		return err
	}
	event := map[string]any{
		"type":       "turn_aborted",
		"event_id":   "lcroom_interrupt_" + strconv.FormatInt(time.Now().UnixNano(), 10),
		"timestamp":  time.Now().Format(time.RFC3339Nano),
		"session_id": runID,
		"reason":     firstNonEmpty(strings.TrimSpace(reason), "interrupted"),
		"source":     "little_control_room",
	}
	line, err := json.Marshal(event)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.Write(append(line, '\n'))
	return err
}

func (s *lcagentSession) RespondApproval(decision ApprovalDecision) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return fmt.Errorf("LCAgent session is closed")
	}
	request := cloneApprovalRequest(s.pendingApproval)
	if request == nil {
		s.mu.Unlock()
		return fmt.Errorf("no pending approval")
	}
	if !request.AllowsDecision(decision) {
		s.mu.Unlock()
		return fmt.Errorf("approval decision %q is not supported for %s approvals", decision, request.Kind)
	}
	stdin := s.stdin
	if stdin == nil {
		s.mu.Unlock()
		return fmt.Errorf("LCAgent approval channel is not available")
	}
	s.status = "Sending LCAgent approval decision..."
	s.touchLocked()
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}

	payload, err := json.Marshal(map[string]string{
		"type":     "approval_response",
		"id":       request.ID,
		"decision": string(decision),
	})
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(stdin, string(payload)); err != nil {
		s.appendAsync(TranscriptError, "LCAgent approval response failed: "+err.Error())
		return err
	}
	s.mu.Lock()
	s.status = "LCAgent approval decision sent"
	action := "LCAgent approval decision sent"
	if decision == DecisionAcceptForSession {
		action = "LCAgent permission level changed to Medium for this run"
	}
	if request.Command != "" {
		s.appendEntryLocked(TranscriptStatus, action+": "+request.Command)
	} else {
		s.appendEntryLocked(TranscriptStatus, action)
	}
	s.touchLocked()
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}
	return nil
}

func (s *lcagentSession) RespondToolInput(answers map[string][]string) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return fmt.Errorf("LCAgent session is closed")
	}
	request := cloneToolInputRequest(s.pendingToolInput)
	if request == nil {
		s.mu.Unlock()
		return fmt.Errorf("no pending LCAgent input request")
	}
	stdin := s.stdin
	if stdin == nil {
		s.mu.Unlock()
		return fmt.Errorf("LCAgent input channel is not available")
	}
	normalized := make(map[string][]string, len(request.Questions))
	for _, question := range request.Questions {
		values := normalizeAnswerValues(answers[question.ID])
		if len(values) == 0 {
			s.mu.Unlock()
			return fmt.Errorf("answer required for %q", question.Question)
		}
		normalized[question.ID] = values
	}
	s.pendingToolInput = nil
	s.status = "Sending LCAgent user response..."
	s.touchLocked()
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}

	payload, err := json.Marshal(map[string]any{
		"type":    "user_command_response",
		"id":      request.ID,
		"answers": normalized,
	})
	if err != nil {
		s.restoreLCAgentToolInputAfterSendFailure(request)
		return err
	}
	if _, err := fmt.Fprintln(stdin, string(payload)); err != nil {
		s.restoreLCAgentToolInputAfterSendFailure(request)
		s.appendAsync(TranscriptError, "LCAgent user response failed: "+err.Error())
		return err
	}
	s.mu.Lock()
	if s.status == "Sending LCAgent user response..." {
		s.status = "LCAgent user response sent"
	}
	s.appendEntryLocked(TranscriptStatus, "Response sent to LCAgent; waiting for it to continue.")
	s.touchLocked()
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}
	return nil
}

func (s *lcagentSession) restoreLCAgentToolInputAfterSendFailure(request *ToolInputRequest) {
	s.mu.Lock()
	if s.pendingToolInput == nil && s.busy && !s.closed {
		s.pendingToolInput = cloneToolInputRequest(request)
		s.status = "Waiting for you to run a command"
		if request.ManualCommand.CanExecute {
			s.status = "Waiting for command approval"
		}
		s.touchLocked()
	}
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}
}

func (s *lcagentSession) RespondElicitation(ElicitationDecision, json.RawMessage) error {
	return fmt.Errorf("LCAgent elicitation is not supported yet")
}

func (s *lcagentSession) Close() error {
	s.mu.Lock()
	s.controlInput.stop()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.status = "Closed"
	cancel := s.cancel
	cmd := s.cmd
	s.mu.Unlock()
	err := cancelLCAgentRun(cancel, cmd)
	if s.notify != nil {
		s.notify()
	}
	return err
}

func (s *lcagentSession) CloseDueToInactivity() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	if s.busy || s.pendingApproval != nil || s.pendingToolInput != nil {
		s.touchLocked()
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.status = lcagentIdleShutdownNotice
	s.appendEntryLocked(TranscriptSystem, lcagentIdleShutdownNotice)
	cancel := s.cancel
	cmd := s.cmd
	s.mu.Unlock()

	err := cancelLCAgentRun(cancel, cmd)
	if s.notify != nil {
		s.notify()
	}
	return err
}

// WaitClosed waits for the run's stream readers and process waiter to finish.
// Marking the pane closed alone does not prove the worker has stopped writing.
func (s *lcagentSession) WaitClosed(timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		s.mu.Lock()
		running := s.cmd != nil || s.busy
		s.mu.Unlock()
		if !running {
			return true
		}
		select {
		case <-timer.C:
			return false
		case <-ticker.C:
		}
	}
}

func (s *lcagentSession) startRunAsync(prompt, displayPrompt string) error {
	return s.startRunWithOptionsAsync(prompt, displayPrompt, lcagentRunOptions{})
}

type lcagentPreparedRun struct {
	prompt              string
	resumeID            string
	provider            string
	routePreset         string
	autoOverride        string
	autoLevel           string
	sessionAuto         string
	runningStatus       string
	model               string
	modelProvider       string
	toolProfile         string
	contextProfile      string
	adminWrite          bool
	requestTimeout      time.Duration
	maxTurns            int
	reasoningEffort     string
	credentialProvider  string
	providerAPIKeyName  string
	providerAPIKey      string
	providerAccessCheck bool
	providerAccessReq   LaunchRequest
	webSearchBackend    string
	webSearchAPIKey     string
	webSearchEngineID   string
	webSearchURL        string
	xiaomiBaseURL       string
	zaiBaseURL          string
	ollamaBaseURL       string
	utilityProvider     string
	utilityModel        string
	utilityReasoning    string
	utilityAPIKeyName   string
	utilityAPIKey       string
	visionProvider      string
	visionModel         string
	visionReasoning     string
	visionAPIKeyName    string
	visionAPIKey        string
	browserControl      string
	browserSessionKey   string
	browserProfileKey   string
	browserLaunchMode   browserctl.ManagedLaunchMode
}

func (s *lcagentSession) startRunWithOptionsAsync(prompt, displayPrompt string, opts lcagentRunOptions) error {
	prepared, err := s.prepareRun(prompt, displayPrompt, opts)
	if err != nil {
		return err
	}
	go func() {
		_ = s.launchPreparedRun(prepared)
	}()
	return nil
}

func (s *lcagentSession) prepareRun(prompt, displayPrompt string, opts lcagentRunOptions) (lcagentPreparedRun, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return lcagentPreparedRun{}, fmt.Errorf("LCAgent session is closed")
	}
	if s.busy {
		s.mu.Unlock()
		return lcagentPreparedRun{}, fmt.Errorf("LCAgent is already running")
	}
	s.applyPendingLaunchSettingsLocked()
	now := time.Now()
	s.started = true
	s.busy = true
	s.busySince = now
	s.lastBusyActivityAt = now
	s.lastActivityAt = now
	s.status = firstNonEmpty(opts.startingStatus, "Starting LCAgent")
	s.lastError = ""
	resumeID := strings.TrimSpace(s.threadID)
	if opts.disableResume {
		resumeID = ""
	}
	if resumeID != "" {
		if s.replayLoaded && len(s.entries) > 0 {
			s.appendEntryLocked(TranscriptStatus, "Starting a continuing LCAgent run from thread "+resumeID+".")
		} else {
			s.appendEntryLocked(TranscriptStatus, "Continuing LCAgent thread "+resumeID+".")
		}
		s.replayLoaded = false
	}
	renderedPrompt := firstNonEmpty(displayPrompt, prompt)
	s.appendEntryLocked(TranscriptUser, renderedPrompt)
	s.pendingInitialUserEcho = strings.TrimSpace(renderedPrompt)
	s.suggestedInputDraftID = ""
	s.suggestedInputDraft = ""
	provider := firstNonEmpty(s.provider, lcagentDefaultProvider)
	routePreset := strings.TrimSpace(s.routePreset)
	configuredProvider := provider
	configuredRoutePreset := routePreset
	sessionAuto := strings.TrimSpace(s.sessionAuto)
	autoLevel := lcagentAutoLevel(firstNonEmpty(opts.autoOverride, s.sessionAuto, s.auto))
	pendingModel := strings.TrimSpace(s.pendingModel)
	pendingProvider := strings.TrimSpace(s.pendingModelProvider)
	name, route, effort := s.sessionModelBinding.selection()
	if name != "" {
		pendingModel, pendingProvider = name, route
		if route != "" {
			routePreset = ""
		}
	}
	if pendingProvider != "" {
		provider = pendingProvider
	}
	model := strings.TrimSpace(firstNonEmpty(pendingModel, s.model))
	if model == "" && strings.EqualFold(provider, "ollama") {
		model = strings.TrimSpace(s.ollamaModel)
	}
	if model == "" && !config.LCAgentHasBundledRoute(routePreset) {
		model = lcagentDefaultModel(provider)
	}
	if model != "" && routePreset != "" && !lcagentRoutePresetMatchesModel(routePreset, model) {
		routePreset = ""
		provider = lcagentProviderForExplicitModel(provider, model)
	}
	modelProvider := firstNonEmpty(lcagentRoutePresetProvider(routePreset), provider)
	model = modeladapter.NormalizeModelForProvider(modelProvider, model)
	requestedModel := strings.TrimSpace(firstNonEmpty(pendingModel, s.model))
	if warning := lcagentModelSelectionWarning(configuredRoutePreset, configuredProvider, requestedModel, routePreset, provider, model); warning != "" {
		s.modelWarning = warning
	}
	s.appendModelSelectionWarningLocked()
	pendingReasoning := firstNonEmptyTrimmed(effort, s.pendingReasoning)
	reasoningEffort := lcagentReasoningEffortForProvider(modelProvider, model, firstNonEmpty(pendingReasoning, s.reasoningEffort, lcagentRoutePresetReasoningEffort(routePreset)))
	s.provider = provider
	s.routePreset = routePreset
	s.model = model
	s.modelProvider = modelProvider
	s.reasoningEffort = reasoningEffort
	s.pendingModel = ""
	s.pendingModelProvider = ""
	s.pendingReasoning = ""
	toolProfile := firstNonEmpty(s.toolProfile, lcagentDefaultToolProfile)
	contextProfile := firstNonEmpty(s.contextProfile, lcagentDefaultContextProfile)
	adminWrite := s.adminWrite
	requestTimeout := s.requestTimeout
	if requestTimeout <= 0 {
		requestTimeout = lcagentDefaultRequestTimeout
	}
	maxTurns := modeladapter.MaxTurnsForRequestTimeout(requestTimeout)
	credentialProvider := modelProvider
	providerAPIKeyName, providerAPIKey := s.providerCredentialLocked(credentialProvider)
	providerAccessCheck := s.providerAccessCheck
	providerAccessReq := LaunchRequest{
		Provider:                ProviderLCAgent,
		ProjectPath:             s.projectPath,
		PendingModel:            model,
		LCAgentEnvFile:          s.envFile,
		LCAgentOpenAIAPIKey:     s.openAIAPIKey,
		LCAgentOpenRouterAPIKey: s.openRouterAPIKey,
		LCAgentDeepSeekAPIKey:   s.deepSeekAPIKey,
		LCAgentMoonshotAPIKey:   s.moonshotAPIKey,
		LCAgentXiaomiAPIKey:     s.xiaomiAPIKey,
		LCAgentXiaomiBaseURL:    s.xiaomiBaseURL,
		LCAgentZaiAPIKey:        s.zaiAPIKey,
		LCAgentZaiBaseURL:       s.zaiBaseURL,
		LCAgentOllamaAPIKey:     s.ollamaAPIKey,
		LCAgentOllamaBaseURL:    s.ollamaBaseURL,
		LCAgentOllamaModel:      s.ollamaModel,
		LCAgentRoutePreset:      routePreset,
		LCAgentProvider:         provider,
		LCAgentRequestTimeout:   requestTimeout,
	}
	webSearchBackend := firstNonEmpty(s.webSearchBackend, lcagentDefaultWebSearch)
	webSearchAPIKey := strings.TrimSpace(s.webSearchAPIKey)
	webSearchEngineID := strings.TrimSpace(s.webSearchEngineID)
	webSearchURL := strings.TrimSpace(s.webSearchURL)
	xiaomiBaseURL := strings.TrimSpace(s.xiaomiBaseURL)
	zaiBaseURL := strings.TrimSpace(s.zaiBaseURL)
	ollamaBaseURL := strings.TrimSpace(s.ollamaBaseURL)
	utilityProvider := firstNonEmpty(s.utilityProvider, lcagentDefaultUtilityProvider)
	utilityModel := modeladapter.NormalizeModelForProvider(utilityProvider, s.utilityModel)
	if utilityModel == "" && strings.EqualFold(utilityProvider, "ollama") {
		utilityModel = strings.TrimSpace(s.ollamaModel)
		if utilityModel == "" && strings.EqualFold(modelProvider, "ollama") {
			utilityModel = model
		}
	}
	utilityAPIKeyName, utilityAPIKey := s.providerCredentialLocked(utilityProvider)
	utilityReasoning := lcagentReasoningEffortForProvider(utilityProvider, utilityModel, s.utilityReasoning)
	if config.LCAgentUsesSingleModel(routePreset) {
		utilityProvider, utilityModel = "main", model
		utilityReasoning = reasoningEffort
		utilityAPIKeyName, utilityAPIKey = s.providerCredentialLocked(modelProvider)
	}
	visionProvider, visionModel := s.visionRouteLocked(modelProvider, model)
	visionCredentialProvider := lcagentResolvedVisionProvider(routePreset, provider, visionProvider)
	if visionCredentialProvider != "" {
		visionModel = modeladapter.NormalizeModelForProvider(visionCredentialProvider, visionModel)
		if visionModel == "" && strings.EqualFold(visionCredentialProvider, "ollama") {
			visionModel = strings.TrimSpace(s.ollamaModel)
		}
	}
	visionAPIKeyName, visionAPIKey := s.providerCredentialLocked(visionCredentialProvider)
	visionReasoning := lcagentReasoningEffortForProvider(visionCredentialProvider, visionModel, s.visionReasoning)
	if visionProvider == "main" {
		visionReasoning = reasoningEffort
	}
	browserControl := "off"
	browserSessionKey := strings.TrimSpace(s.managedBrowserSessionKey)
	browserProfileKey := strings.TrimSpace(s.browserProfileKey)
	browserLaunchMode := s.browserLaunchMode.Normalize()
	if s.playwrightPolicy.Normalize().ManagementMode == browserctl.ManagementModeManaged && browserSessionKey != "" && browserProfileKey != "" {
		browserControl = "managed"
	}
	if warning := s.webSearchWarningLocked(); warning != "" {
		s.appendEntryLocked(TranscriptStatus, warning)
	}
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}

	return lcagentPreparedRun{
		prompt:              prompt,
		resumeID:            resumeID,
		provider:            provider,
		routePreset:         routePreset,
		autoOverride:        opts.autoOverride,
		autoLevel:           autoLevel,
		sessionAuto:         sessionAuto,
		runningStatus:       opts.runningStatus,
		model:               model,
		modelProvider:       modelProvider,
		toolProfile:         toolProfile,
		contextProfile:      contextProfile,
		adminWrite:          adminWrite,
		requestTimeout:      requestTimeout,
		maxTurns:            maxTurns,
		reasoningEffort:     reasoningEffort,
		credentialProvider:  credentialProvider,
		providerAPIKeyName:  providerAPIKeyName,
		providerAPIKey:      providerAPIKey,
		providerAccessCheck: providerAccessCheck,
		providerAccessReq:   providerAccessReq,
		webSearchBackend:    webSearchBackend,
		webSearchAPIKey:     webSearchAPIKey,
		webSearchEngineID:   webSearchEngineID,
		webSearchURL:        webSearchURL,
		xiaomiBaseURL:       xiaomiBaseURL,
		zaiBaseURL:          zaiBaseURL,
		ollamaBaseURL:       ollamaBaseURL,
		utilityProvider:     utilityProvider,
		utilityModel:        utilityModel,
		utilityReasoning:    utilityReasoning,
		utilityAPIKeyName:   utilityAPIKeyName,
		utilityAPIKey:       utilityAPIKey,
		visionProvider:      visionProvider,
		visionModel:         visionModel,
		visionReasoning:     visionReasoning,
		visionAPIKeyName:    visionAPIKeyName,
		visionAPIKey:        visionAPIKey,
		browserControl:      browserControl,
		browserSessionKey:   browserSessionKey,
		browserProfileKey:   browserProfileKey,
		browserLaunchMode:   browserLaunchMode,
	}, nil
}

func (s *lcagentSession) launchPreparedRun(prepared lcagentPreparedRun) error {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	if s.closed || !s.busy {
		s.mu.Unlock()
		cancel()
		return nil
	}
	s.cancel = cancel
	s.mu.Unlock()

	if prepared.resumeID != "" {
		// Force-stabilize the thread state if it's stuck in a non-stable status
		// (e.g. in_flight_model_response from a previous crashed run).
		if err := lcagent.ForceStabilizeThreadState(s.dataDir, prepared.resumeID, s.projectPath); err != nil {
			err = fmt.Errorf("LCAgent resume stabilize: %w", err)
			s.finishRun("", false, err)
			return err
		}
	}

	if prepared.providerAccessCheck {
		if err := CheckLCAgentProviderAccess(ctx, prepared.providerAccessReq); err != nil {
			s.finishRun("", false, err)
			return err
		}
	}

	spec, err := lcagentCommandSpec(s.execPath, s.projectPath)
	if err != nil {
		s.finishRun("", false, err)
		return err
	}
	args := append([]string{}, spec.Args...)
	args = append(args,
		"exec",
		"--cwd", s.projectPath,
		"--data-dir", s.dataDir,
		"--output", "stream-json",
		"--approval-mode", "ask",
		"--utility-provider", prepared.utilityProvider,
		"--vision-provider", prepared.visionProvider,
		"--web-search-backend", prepared.webSearchBackend,
		"--browser-control", prepared.browserControl,
		"--max-turns", strconv.Itoa(prepared.maxTurns),
		"--require-final-response-tool",
	)
	if strings.TrimSpace(s.appDBPath) != "" {
		args = append(args,
			"--lcr-db-path", s.appDBPath,
			"--lcr-query-scope", "portfolio",
			"--lcr-control-scope", "portfolio",
		)
	}
	if s.todoCaptureHandler != nil && s.todoCaptureMode.Enabled() {
		args = append(args, "--lcr-todo-capture-mode", string(s.todoCaptureMode))
	}
	if prepared.browserControl == "managed" {
		args = append(args,
			"--browser-session-key", prepared.browserSessionKey,
			"--browser-profile-key", prepared.browserProfileKey,
			"--browser-launch-mode", string(prepared.browserLaunchMode),
		)
	}
	if prepared.utilityModel != "" {
		args = append(args, "--utility-model", prepared.utilityModel)
	}
	if prepared.utilityReasoning != "" {
		args = append(args, "--utility-reasoning-effort", prepared.utilityReasoning)
	}
	if prepared.visionModel != "" {
		args = append(args, "--vision-model", prepared.visionModel)
	}
	if prepared.visionReasoning != "" {
		args = append(args, "--vision-reasoning-effort", prepared.visionReasoning)
	}
	for _, root := range s.writableRoots {
		args = append(args, "--writable-root", root)
	}
	if prepared.adminWrite {
		args = append(args, "--admin-write")
	}
	if config.LCAgentHasBundledRoute(prepared.routePreset) && prepared.autoOverride == "" {
		args = append(args,
			"--route-preset", prepared.routePreset,
			"--request-timeout", prepared.requestTimeout.String(),
		)
		if strings.TrimSpace(prepared.sessionAuto) != "" {
			args = append(args, "--auto", prepared.autoLevel)
		}
	} else {
		if config.LCAgentUsesSingleModel(prepared.routePreset) {
			args = append(args, "--route-preset", config.LCAgentSingleModel)
		}
		args = append(args,
			"--auto", prepared.autoLevel,
			"--provider", prepared.provider,
		)
		if prepared.model != "" {
			args = append(args, "--model", prepared.model)
		}
		args = append(args,
			"--tool-profile", prepared.toolProfile,
			"--context-profile", prepared.contextProfile,
			"--request-timeout", prepared.requestTimeout.String(),
		)
		if prepared.reasoningEffort != "" {
			args = append(args, "--reasoning-effort", prepared.reasoningEffort)
		}
	}
	if prepared.webSearchEngineID != "" {
		args = append(args, "--web-search-engine-id", prepared.webSearchEngineID)
	}
	if prepared.webSearchURL != "" {
		args = append(args, "--web-search-url", prepared.webSearchURL)
	}
	envFile := firstNonEmpty(s.envFile, os.Getenv("LCROOM_LCAGENT_ENV_FILE"))
	if envFile != "" {
		args = append(args, "--env-file", envFile)
	}
	if prepared.resumeID != "" {
		args = append(args, "--continue-from", prepared.resumeID)
	}
	guidanceFile, err := agentinstructions.Stage(s.localGuidance)
	if err != nil {
		cancel()
		s.finishRun("", false, err)
		return err
	}
	started := false
	defer func() {
		if !started {
			agentinstructions.Remove(guidanceFile)
		}
	}()
	if guidanceFile != "" {
		args = append(args, "--lcr-guidance-file", guidanceFile)
	}
	args = append(args, prepared.prompt)
	cmd := exec.CommandContext(ctx, spec.Command, args...)
	configureAppServerCommand(cmd)
	cmd.Dir = spec.Dir
	cmd.Env = browserctl.AppendEnv(os.Environ(), string(ProviderLCAgent), s.playwrightPolicy)
	cmd.Env = setCommandEnv(cmd.Env, config.EmbeddedConfigPathEnv, s.appConfigPath)
	if prepared.providerAPIKeyName != "" && prepared.providerAPIKey != "" {
		cmd.Env = setCommandEnv(cmd.Env, prepared.providerAPIKeyName, prepared.providerAPIKey)
	}
	if prepared.utilityAPIKeyName != "" && prepared.utilityAPIKey != "" {
		cmd.Env = setCommandEnv(cmd.Env, prepared.utilityAPIKeyName, prepared.utilityAPIKey)
	}
	if prepared.visionAPIKeyName != "" && prepared.visionAPIKey != "" {
		cmd.Env = setCommandEnv(cmd.Env, prepared.visionAPIKeyName, prepared.visionAPIKey)
	}
	if prepared.xiaomiBaseURL != "" && (strings.EqualFold(prepared.credentialProvider, "xiaomi") || strings.EqualFold(prepared.utilityProvider, "xiaomi") || strings.EqualFold(lcagentResolvedVisionProvider(prepared.routePreset, prepared.provider, prepared.visionProvider), "xiaomi")) {
		cmd.Env = setCommandEnv(cmd.Env, "XIAOMI_BASE_URL", prepared.xiaomiBaseURL)
	}
	if prepared.zaiBaseURL != "" && (strings.EqualFold(prepared.credentialProvider, "zai") || strings.EqualFold(prepared.utilityProvider, "zai") || strings.EqualFold(lcagentResolvedVisionProvider(prepared.routePreset, prepared.provider, prepared.visionProvider), "zai")) {
		cmd.Env = setCommandEnv(cmd.Env, "ZAI_BASE_URL", prepared.zaiBaseURL)
	}
	if prepared.ollamaBaseURL != "" && (strings.EqualFold(prepared.credentialProvider, "ollama") || strings.EqualFold(prepared.utilityProvider, "ollama") || strings.EqualFold(lcagentResolvedVisionProvider(prepared.routePreset, prepared.provider, prepared.visionProvider), "ollama")) {
		cmd.Env = setCommandEnv(cmd.Env, "OLLAMA_BASE_URL", prepared.ollamaBaseURL)
	}
	if prepared.webSearchAPIKey != "" {
		switch prepared.webSearchBackend {
		case "exa":
			cmd.Env = setCommandEnv(cmd.Env, "EXA_API_KEY", prepared.webSearchAPIKey)
		default:
			cmd.Env = setCommandEnv(cmd.Env, "GOOGLE_SEARCH_API_KEY", prepared.webSearchAPIKey)
		}
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		s.finishRun("", false, err)
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		s.finishRun("", false, err)
		return err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		s.finishRun("", false, err)
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		cancel()
		s.finishRun("", false, err)
		return err
	}
	s.mu.Lock()
	s.cmd = cmd
	started = true
	s.stdin = stdin
	s.cancel = cancel
	s.status = firstNonEmpty(prepared.runningStatus, "LCAgent running")
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}

	stdoutDone := make(chan error, 1)
	stderrDone := make(chan error, 1)
	go func() {
		stdoutDone <- s.readStream(stdout)
	}()
	go func() {
		stderrDone <- s.readStderr(stderr)
	}()
	go func() {
		stdoutErr := <-stdoutDone
		stderrErr := <-stderrDone
		err := cmd.Wait()
		agentinstructions.Remove(guidanceFile)
		reapManagedBrowserAfterProviderExit(s.dataDir, s.managedBrowserSessionKey, cmd)
		cancel()
		if stdoutErr != nil && !lcagentIgnorableStreamError(stdoutErr) {
			s.appendAsync(TranscriptError, "LCAgent stream error: "+stdoutErr.Error())
		}
		if stderrErr != nil && !lcagentIgnorableStreamError(stderrErr) {
			s.appendAsync(TranscriptError, "LCAgent stderr stream error: "+stderrErr.Error())
		}
		if ctx.Err() == context.Canceled && err != nil {
			err = errors.New("LCAgent run interrupted")
		}
		processState := ""
		if cmd.ProcessState != nil {
			processState = cmd.ProcessState.String()
		}
		s.finishRun(processState, err == nil, err)
	}()
	return nil
}

func (s *lcagentSession) providerCredentialLocked(provider string) (string, string) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai":
		return "OPENAI_API_KEY", strings.TrimSpace(s.openAIAPIKey)
	case "", "openrouter":
		return "OPENROUTER_API_KEY", strings.TrimSpace(s.openRouterAPIKey)
	case "deepseek":
		return "DEEPSEEK_API_KEY", strings.TrimSpace(s.deepSeekAPIKey)
	case "moonshot":
		return "MOONSHOT_API_KEY", strings.TrimSpace(s.moonshotAPIKey)
	case "xiaomi":
		return "XIAOMI_API_KEY", strings.TrimSpace(s.xiaomiAPIKey)
	case "zai":
		return "ZAI_API_KEY", strings.TrimSpace(s.zaiAPIKey)
	case "ollama":
		return "OLLAMA_API_KEY", strings.TrimSpace(s.ollamaAPIKey)
	default:
		return "", ""
	}
}

func setCommandEnv(env []string, key, value string) []string {
	key = strings.TrimSpace(key)
	if key == "" {
		return env
	}
	prefix := key + "="
	out := env[:0]
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return append(out, prefix+value)
}

func (s *lcagentSession) readStream(reader io.Reader) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		s.handleEvent(scanner.Bytes())
	}
	return scanner.Err()
}

func (s *lcagentSession) readStderr(reader io.Reader) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		text := strings.TrimSpace(scanner.Text())
		if text != "" {
			s.appendAsync(TranscriptError, text)
		}
	}
	return scanner.Err()
}

func lcagentIgnorableStreamError(err error) bool {
	return err == nil || errors.Is(err, os.ErrClosed)
}

func (s *lcagentSession) handleEvent(line []byte) {
	var event map[string]json.RawMessage
	if err := json.Unmarshal(line, &event); err != nil {
		s.appendAsync(TranscriptOther, string(line))
		return
	}
	eventType := rawJSONString(event["type"])
	switch eventType {
	case "session_meta":
		id := rawJSONString(event["id"])
		threadID := firstNonEmpty(rawJSONString(event["thread_id"]), id)
		s.mu.Lock()
		if id != "" {
			s.runID = id
			s.rememberResumeIDLocked(id)
		}
		if threadID != "" {
			s.threadID = threadID
			s.rememberResumeIDLocked(threadID)
		}
		s.status = "LCAgent thread " + firstNonEmpty(threadID, id, "started")
		s.touchLocked()
		s.mu.Unlock()
		if err := s.sessionModelBinding.saveNewID(threadID); err != nil {
			s.appendAsync(TranscriptError, err.Error())
		}
	case "model_request_started", "model_request_progress":
		if text := lcagentModelRequestText(event); text != "" {
			s.mu.Lock()
			s.status = text
			s.upsertEntryLocked(lcagentModelRequestItemID(event), TranscriptStatus, text)
			s.mu.Unlock()
		}
	case "context_usage":
		s.mu.Lock()
		if model := rawJSONString(event["model"]); model != "" {
			s.model = model
		}
		s.tokenUsage = applyLCAgentContextUsageEvent(s.tokenUsage, event)
		s.touchLocked()
		s.mu.Unlock()
	case "model_response":
		modelName := rawJSONString(event["model"])
		usage, ok := lcagentUsageFromModelResponseEvent(event, modelName)
		s.mu.Lock()
		if modelName != "" {
			s.model = modelName
		}
		if ok {
			s.addTokenUsageLocked(usage)
		}
		if text := lcagentModelResponseText(event); text != "" {
			s.status = text
			s.upsertExistingEntryLocked(lcagentModelRequestItemID(event), TranscriptStatus, text)
		}
		s.touchLocked()
		s.mu.Unlock()
	case "user_message":
		s.handleUserMessageEvent(event)
	case "tool_call":
		tool := rawJSONString(event["tool"])
		s.appendAsync(TranscriptTool, lcagentToolCallText(tool, event["args"]))
	case "tool_result":
		tool := rawJSONString(event["tool"])
		text := lcagentToolResultText(tool, event["result"])
		s.appendAsync(TranscriptTool, text)
	case "browser_activity_started":
		s.handleBrowserActivityEvent(event, browserctl.SessionActivityStateActive)
	case "browser_activity_finished":
		s.handleBrowserActivityEvent(event, browserctl.SessionActivityStateIdle)
	case "browser_waiting_for_user":
		s.handleBrowserActivityEvent(event, browserctl.SessionActivityStateWaitingForUser)
		s.handleBrowserPageEvent(event)
		if text := lcagentBrowserWaitingText(event); text != "" {
			s.appendAsync(TranscriptStatus, text)
		}
	case "browser_page":
		s.handleBrowserPageEvent(event)
	case "permission_denied":
		reason := rawJSONString(event["reason"])
		tool := rawJSONString(event["tool"])
		if tool != "" {
			reason = firstNonEmpty(reason, tool+" denied")
		}
		if reason == "" {
			reason = "LCAgent permission denied"
		}
		s.appendAsync(TranscriptError, "Permission denied: "+reason)
	case "approval_request":
		request := lcagentApprovalRequestFromEvent(event, "")
		if request != nil {
			s.mu.Lock()
			s.pendingApproval = request
			s.status = "Waiting for command approval"
			s.touchLocked()
			s.mu.Unlock()
			s.appendAsync(TranscriptStatus, "LCAgent requested command approval: "+request.Summary())
		}
	case "approval_resolved":
		id := rawJSONString(event["id"])
		status := lcagentApprovalResolvedStatus(event)
		s.mu.Lock()
		if s.pendingApproval != nil && (id == "" || id == s.pendingApproval.ID) {
			s.pendingApproval = nil
		}
		if status != "" {
			s.status = status
		}
		s.touchLocked()
		s.mu.Unlock()
		if text := lcagentApprovalResolvedText(event); text != "" {
			s.appendAsync(TranscriptStatus, text)
		}
	case "user_command_request":
		request := lcagentUserCommandRequestFromEvent(event)
		if request != nil {
			s.mu.Lock()
			s.pendingToolInput = request
			s.status = "Waiting for you to run a command"
			s.touchLocked()
			s.mu.Unlock()
			s.appendAsync(TranscriptStatus, lcagentUserCommandRequestText(event))
		}
	case "user_command_resolved":
		id := rawJSONString(event["id"])
		status := strings.ToLower(strings.TrimSpace(rawJSONString(event["status"])))
		s.mu.Lock()
		if s.pendingToolInput != nil && (id == "" || id == s.pendingToolInput.ID) {
			s.pendingToolInput = nil
		}
		s.status = lcagentUserCommandResolvedStatus(status)
		s.touchLocked()
		s.mu.Unlock()
		s.appendAsync(TranscriptStatus, lcagentUserCommandResolvedText(event))
	case "permission_level_changed":
		if text := lcagentPermissionLevelChangedText(event); text != "" {
			s.mu.Lock()
			s.status = text
			s.touchLocked()
			s.mu.Unlock()
			s.appendAsync(TranscriptStatus, text)
		}
	case "process_request":
		s.handleLCAgentProcessRequest(event)
	case "todo_request":
		s.handleLCAgentTodoRequest(event)
	case "patch_diff_summary":
		if summary := rawJSONString(event["summary"]); summary != "" {
			s.appendAsync(TranscriptFileChange, summary)
		}
	case "patch_feedback":
		s.appendAsync(TranscriptError, lcagentPatchFeedbackText(event))
	case "verification_check":
		s.appendAsync(TranscriptStatus, lcagentVerificationCheckText(event))
	case "verification_feedback":
		s.appendAsync(TranscriptStatus, lcagentVerificationFeedbackText(event))
	case "repair_feedback_suppressed":
		s.appendAsync(TranscriptStatus, lcagentRepairFeedbackSuppressedText(event))
	case "repair_guidance":
		s.appendAsync(TranscriptStatus, lcagentRepairGuidanceText(event))
	case "provider_failure":
		if !rawJSONBool(event["retrying"]) {
			if text := lcagentModelRequestFailureText(event); text != "" {
				s.mu.Lock()
				s.status = text
				s.upsertExistingEntryLocked(lcagentModelRequestItemID(event), TranscriptStatus, text)
				s.mu.Unlock()
			}
		}
		s.appendAsync(TranscriptError, lcagentProviderFailureText(event))
	case "provider_retry":
		s.appendAsync(TranscriptStatus, lcagentProviderRetryText(event))
	case "provider_retry_succeeded":
		s.appendAsync(TranscriptStatus, lcagentProviderRetrySucceededText(event))
	case "verification_summary":
		status := rawJSONString(event["status"])
		message := rawJSONString(event["message"])
		if message == "" && status != "" {
			message = "Verification status: " + status
		}
		if message != "" {
			s.appendAsync(TranscriptStatus, message)
		}
	case "continuation":
		s.appendAsync(TranscriptStatus, lcagentContinuationText(event))
	case "resume_context":
		s.appendAsync(TranscriptStatus, lcagentResumeContextText(event))
	case "context_compacted":
		s.appendAsync(TranscriptStatus, lcagentContextCompactedText(event))
	case "web_search_profile":
		enabled := rawJSONBool(event["enabled"])
		message := rawJSONString(event["message"])
		backend := rawJSONString(event["backend"])
		if !enabled {
			s.appendAsync(TranscriptStatus, firstNonEmpty(message, "LCAgent web search is not available. Use /settings here to configure a web search backend."))
		} else if backend != "" {
			s.appendAsync(TranscriptStatus, "LCAgent web search enabled: "+backend)
		}
	case "search_refine_profile":
		enabled := rawJSONBool(event["enabled"])
		message := rawJSONString(event["message"])
		provider := rawJSONString(event["provider"])
		model := rawJSONString(event["model"])
		if enabled {
			label := strings.TrimSpace(strings.Join([]string{provider, model}, " "))
			s.appendAsync(TranscriptStatus, "LCAgent oversized search refinement enabled: "+strings.TrimSpace(label))
		} else if strings.TrimSpace(message) != "" && provider != "off" {
			s.appendAsync(TranscriptStatus, message)
		}
	case "search_refine_result":
		if rawJSONBool(event["success"]) {
			model := rawJSONString(event["model"])
			if model != "" {
				s.appendAsync(TranscriptStatus, "LCAgent condensed an oversized search with "+model)
			}
		} else if message := rawJSONString(event["message"]); message != "" {
			s.appendAsync(TranscriptStatus, "LCAgent search refinement skipped: "+message)
		}
	case "image_analysis_started":
		text := "LCAgent vision analyzing image"
		if question := rawJSONString(event["question"]); question != "" {
			text += ": " + lcagentCondenseStatusText(question, 160)
		}
		s.mu.Lock()
		s.status = text
		s.imageAnalysisActive = true
		s.imageAnalysisLastSummary = ""
		s.touchLocked()
		s.mu.Unlock()
		s.appendAsync(TranscriptStatus, text)
	case "image_analysis_result":
		s.handleLCAgentImageAnalysisResult(event)
	case "image_analysis_failed":
		message := firstNonEmpty(rawJSONString(event["message"]), "image analysis failed")
		text := "LCAgent vision analysis failed: " + message
		s.mu.Lock()
		s.status = text
		s.imageAnalysisActive = false
		s.imageAnalysisFailures++
		s.imageAnalysisLastSummary = strings.TrimSpace(message)
		s.touchLocked()
		s.mu.Unlock()
		s.appendAsync(TranscriptStatus, text)
	case "phase_write_gate_result":
		if text := lcagentPhaseWriteGateText(event); text != "" {
			s.mu.Lock()
			s.status = text
			s.touchLocked()
			s.mu.Unlock()
			s.appendAsync(TranscriptStatus, text)
		}
	case "phase_write_gate_failed":
		message := firstNonEmpty(rawJSONString(event["message"]), "phase write gate failed")
		text := "LCAgent phase write gate failed: " + message
		if rawJSONBool(event["fail_open"]) {
			text += " (continuing current phase)"
		}
		s.mu.Lock()
		s.status = text
		s.touchLocked()
		s.mu.Unlock()
		s.appendAsync(TranscriptStatus, text)
	case "quality_plan_update":
		s.handleLCAgentQualityPlanUpdate(event)
	case "plan_update":
		s.appendAsync(TranscriptPlan, lcagentPlanText(event["items"]))
	case "assistant_message":
		if text := rawJSONString(event["message"]); text != "" {
			s.appendAsync(TranscriptAgent, text)
		}
	case "files_touched":
		s.appendAsync(TranscriptFileChange, lcagentFilesTouchedText(event["files"]))
	case "turn_complete":
		if text := lcagentTurnCompleteTraceText(event); text != "" {
			s.appendAsync(TranscriptStatus, text)
		}
		s.mu.Lock()
		s.lastError = ""
		s.status = "LCAgent run complete"
		s.touchLocked()
		s.mu.Unlock()
	case "turn_aborted":
		reason := rawJSONString(event["reason"])
		if reason == "" {
			reason = "LCAgent run aborted"
		}
		s.mu.Lock()
		s.lastError = reason
		s.status = s.lastError
		s.touchLocked()
		s.mu.Unlock()
		s.appendAsync(TranscriptError, reason)
	}
	if s.notify != nil {
		s.notify()
	}
}

func (s *lcagentSession) handleUserMessageEvent(event map[string]json.RawMessage) {
	message := strings.TrimSpace(rawJSONString(event["message"]))
	if message == "" {
		return
	}
	origin := strings.TrimSpace(rawJSONString(event["origin"]))
	s.mu.Lock()
	if s.shouldSuppressPendingSteerEchoLocked(message, origin) {
		s.touchLocked()
		s.mu.Unlock()
		if s.notify != nil {
			s.notify()
		}
		return
	}
	if s.shouldSuppressInitialUserEchoLocked(message, origin) {
		s.pendingInitialUserEcho = ""
		s.touchLocked()
		s.mu.Unlock()
		if s.notify != nil {
			s.notify()
		}
		return
	}
	s.pendingInitialUserEcho = ""
	s.appendEntryLocked(TranscriptUser, message)
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}
}

func (s *lcagentSession) shouldSuppressPendingSteerEchoLocked(message, origin string) bool {
	if !strings.EqualFold(origin, "steer") && !strings.EqualFold(origin, "browser_handoff") {
		return false
	}
	message = strings.TrimSpace(message)
	for i, pending := range s.pendingSteerEchoes {
		if strings.TrimSpace(pending) != message {
			continue
		}
		s.pendingSteerEchoes = append(s.pendingSteerEchoes[:i], s.pendingSteerEchoes[i+1:]...)
		return true
	}
	return false
}

func (s *lcagentSession) shouldSuppressInitialUserEchoLocked(message, origin string) bool {
	pending := strings.TrimSpace(s.pendingInitialUserEcho)
	if pending == "" {
		return false
	}
	if strings.EqualFold(origin, "initial_prompt") {
		return true
	}
	return origin == "" && message == pending
}

func (s *lcagentSession) handleBrowserActivityEvent(event map[string]json.RawMessage, state browserctl.SessionActivityState) {
	s.mu.Lock()
	activity := s.browserActivity.Normalize()
	activity.Policy = s.playwrightPolicy.Normalize()
	activity.State = state
	activity.ServerName = firstNonEmpty(rawJSONString(event["server_name"]), "playwright")
	activity.ToolName = firstNonEmpty(rawJSONString(event["tool"]), rawJSONString(event["tool_name"]), activity.ToolName)
	if state == browserctl.SessionActivityStateWaitingForUser {
		activity.AttentionMessage = strings.TrimSpace(rawJSONString(event["message"]))
	}
	activity.LastEventAt = rawJSONTime(event["timestamp"])
	if activity.LastEventAt.IsZero() {
		activity.LastEventAt = time.Now()
	}
	s.browserActivity = activity.Normalize()
	if state == browserctl.SessionActivityStateWaitingForUser {
		s.status = "Browser waiting for user input"
	}
	s.touchLocked()
	s.mu.Unlock()
}

func (s *lcagentSession) handleBrowserPageEvent(event map[string]json.RawMessage) {
	url := strings.TrimSpace(rawJSONString(event["url"]))
	if url == "" {
		return
	}
	fresh := true
	if _, ok := event["fresh"]; ok {
		fresh = rawJSONBool(event["fresh"])
	}
	s.mu.Lock()
	s.currentBrowserPageURL = url
	s.currentBrowserPageStale = !fresh
	if key := strings.TrimSpace(rawJSONString(event["session_key"])); key != "" {
		s.managedBrowserSessionKey = key
	}
	s.touchLocked()
	s.mu.Unlock()
}

func lcagentBrowserWaitingText(event map[string]json.RawMessage) string {
	message := strings.TrimSpace(rawJSONString(event["message"]))
	if message != "" {
		return message
	}
	if url := strings.TrimSpace(rawJSONString(event["url"])); url != "" {
		return "Browser waiting for user input: " + url
	}
	return "Browser waiting for user input"
}

func lcagentApprovalRequestFromEvent(event map[string]json.RawMessage, fallbackThreadID string) *ApprovalRequest {
	id := rawJSONString(event["id"])
	if id == "" {
		return nil
	}
	return &ApprovalRequest{
		ID:       id,
		Kind:     ApprovalCommandExecution,
		ThreadID: firstNonEmpty(rawJSONString(event["session_id"]), fallbackThreadID),
		Command:  rawJSONString(event["command"]),
		CWD:      rawJSONString(event["cwd"]),
		Reason:   rawJSONString(event["reason"]),
		Scope:    rawJSONString(event["scope"]),
	}
}

func lcagentUserCommandRequestFromEvent(event map[string]json.RawMessage) *ToolInputRequest {
	id := strings.TrimSpace(rawJSONString(event["id"]))
	command := strings.TrimSpace(rawJSONString(event["command"]))
	if id == "" || command == "" {
		return nil
	}
	questionID := firstNonEmpty(strings.TrimSpace(rawJSONString(event["question_id"])), "command_status")
	prompt := firstNonEmpty(
		strings.TrimSpace(rawJSONString(event["question"])),
		"Run this command in your terminal, then report what happened.",
	)
	cwd := strings.TrimSpace(rawJSONString(event["cwd"]))
	reason := strings.TrimSpace(rawJSONString(event["reason"]))
	completedLabel := firstNonEmpty(strings.TrimSpace(rawJSONString(event["completed_label"])), "Ran it")
	declinedLabel := firstNonEmpty(strings.TrimSpace(rawJSONString(event["declined_label"])), "Didn't run it")
	request := &ToolInputRequest{
		ID:       id,
		ThreadID: strings.TrimSpace(rawJSONString(event["session_id"])),
		ManualCommand: &ManualCommandRequest{
			CanExecute:     rawJSONBool(event["can_execute"]),
			QuestionID:     questionID,
			Prompt:         prompt,
			Command:        command,
			CWD:            cwd,
			Reason:         reason,
			CompletedLabel: completedLabel,
			DeclinedLabel:  declinedLabel,
		},
		Questions: []ToolInputQuestion{
			{
				Header:   "User command",
				ID:       questionID,
				Question: prompt,
				IsOther:  true,
				Options: []ToolInputOption{
					{
						Label:       completedLabel,
						Description: "I ran this exact command; LCAgent should verify the result.",
					},
					{
						Label:       declinedLabel,
						Description: "I did not run it; continue without assuming changes.",
					},
				},
			},
		},
	}
	if request.ManualCommand.CanExecute {
		request.Questions[0].Options = append([]ToolInputOption{{Label: "Approve and run once", Description: "Execute this exact command and capture its result."}}, request.Questions[0].Options...)
	}
	return request
}

func lcagentUserCommandRequestText(event map[string]json.RawMessage) string {
	if rawJSONBool(event["can_execute"]) {
		return "LCAgent requested one-time command approval. Review the action dialog to continue."
	}
	return "LCAgent paused for a manual terminal command. Review the action dialog to continue."
}

func lcagentUserCommandResolvedStatus(status string) string {
	if status == "approved" {
		return "Running approved command"
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed":
		return "User reported the requested command ran"
	case "declined":
		return "User did not run the requested command"
	case "responded":
		return "User responded to the command request"
	default:
		return "User command request canceled"
	}
}

func lcagentUserCommandResolvedText(event map[string]json.RawMessage) string {
	text := lcagentUserCommandResolvedStatus(rawJSONString(event["status"]))
	if response := strings.TrimSpace(rawJSONString(event["user_response"])); response != "" {
		text += ": " + response
	}
	return text
}

func lcagentApprovalResolvedStatus(event map[string]json.RawMessage) string {
	switch rawJSONString(event["decision"]) {
	case string(DecisionAcceptForSession):
		return "LCAgent permission level is Medium for this run"
	case string(DecisionAccept):
		return "LCAgent command approval accepted"
	case string(DecisionDecline):
		return "LCAgent command approval declined"
	case string(DecisionCancel):
		return "LCAgent command approval canceled"
	default:
		switch rawJSONString(event["status"]) {
		case "approved":
			return "LCAgent command approval accepted"
		case "declined":
			return "LCAgent command approval declined"
		case "canceled":
			return "LCAgent command approval canceled"
		default:
			return ""
		}
	}
}

func lcagentPermissionLevelChangedText(event map[string]json.RawMessage) string {
	from := strings.ToLower(strings.TrimSpace(rawJSONString(event["from"])))
	to := strings.ToLower(strings.TrimSpace(rawJSONString(event["to"])))
	if to == "" {
		return ""
	}
	if from != "" && from != to {
		return "LCAgent permission level changed from " + lcagentPermissionLevelLabel(from) + " to " + lcagentPermissionLevelLabel(to) + " for this run"
	}
	return "LCAgent permission level is " + lcagentPermissionLevelLabel(to) + " for this run"
}

func lcagentPermissionLevelLabel(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "off":
		return "Off"
	case "low":
		return "Low"
	case "medium":
		return "Medium"
	default:
		return strings.TrimSpace(level)
	}
}

func lcagentApprovalResolvedText(event map[string]json.RawMessage) string {
	status := lcagentApprovalResolvedStatus(event)
	if status == "" {
		return ""
	}
	if command := rawJSONString(event["command"]); command != "" {
		return status + ": " + command
	}
	return status
}

func (s *lcagentSession) handleLCAgentProcessRequest(event map[string]json.RawMessage) {
	request := lcagentManagedProcessRequest{
		ID:              rawJSONString(event["id"]),
		Action:          strings.TrimSpace(rawJSONString(event["action"])),
		ProjectPath:     strings.TrimSpace(rawJSONString(event["project_path"])),
		ProcessID:       strings.TrimSpace(rawJSONString(event["process_id"])),
		Name:            strings.TrimSpace(rawJSONString(event["name"])),
		Command:         strings.TrimSpace(rawJSONString(event["command"])),
		CWD:             strings.TrimSpace(rawJSONString(event["cwd"])),
		CreateNew:       rawJSONBool(event["create_new"]),
		ReplaceExisting: rawJSONBool(event["replace_existing"]),
	}
	if request.ID == "" {
		return
	}
	s.mu.Lock()
	bridge := lcagentProcessBridge{
		manager:          s.runtimeManager,
		projectPath:      s.projectPath,
		writableRoots:    s.writableRoots,
		stdin:            s.stdin,
		appendAsync:      s.appendDisplayAsync,
		watchProcessExit: s.watchManagedProcessExit,
	}
	s.status = lcagentProcessRequestStatus(request.Action)
	s.touchLocked()
	s.mu.Unlock()

	bridge.handle(request)
}

func (s *lcagentSession) handleLCAgentTodoRequest(event map[string]json.RawMessage) {
	request := lcagentTodoRequest{
		ID:             strings.TrimSpace(rawJSONString(event["id"])),
		Action:         todocapture.Action(strings.TrimSpace(rawJSONString(event["action"]))),
		Text:           strings.TrimSpace(rawJSONString(event["text"])),
		CaptureKind:    todocapture.CaptureKind(strings.TrimSpace(rawJSONString(event["capture_kind"]))),
		ReviewRevision: strings.TrimSpace(rawJSONString(event["review_revision"])),
	}
	if request.ID == "" {
		return
	}

	s.mu.Lock()
	bridge := lcagentTodoBridge{
		handler: s.todoCaptureHandler,
		mode:    s.todoCaptureMode,
		origin: todocapture.Origin{
			ProjectPath: s.projectPath,
			Provider:    string(ProviderLCAgent),
			SessionKey:  firstNonEmpty(s.runID, s.threadID),
		},
		stdin:       s.stdin,
		appendAsync: s.appendAsync,
	}
	switch request.Action {
	case todocapture.ActionList:
		s.status = "Reviewing project TODOs"
		s.appendEntryLocked(TranscriptStatus, "LCAgent reviewing open LCR TODOs for this project")
	case todocapture.ActionAdd:
		s.status = "Adding project TODO"
		s.appendEntryLocked(TranscriptStatus, "LCAgent adding an LCR TODO for this project")
	default:
		s.status = "Handling project TODO request"
	}
	s.touchLocked()
	s.mu.Unlock()

	bridge.handle(request)
}

func (s *lcagentSession) watchManagedProcessExit(snapshot projectrun.Snapshot) {
	if s == nil || s.runtimeManager == nil || !lcagentSnapshotHasProcessDetail(snapshot) {
		return
	}
	watchKey := lcagentManagedProcessWatchKey(snapshot)
	projectPath := filepath.Clean(strings.TrimSpace(snapshot.ProjectPath))
	processID := strings.TrimSpace(snapshot.ID)
	if watchKey == "" || projectPath == "" || processID == "" {
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.watchedManagedProcesses == nil {
		s.watchedManagedProcesses = make(map[string]struct{})
	}
	if _, exists := s.watchedManagedProcesses[watchKey]; exists {
		s.mu.Unlock()
		return
	}
	s.watchedManagedProcesses[watchKey] = struct{}{}
	manager := s.runtimeManager
	s.mu.Unlock()

	if !snapshot.Running {
		s.appendManagedProcessExit(snapshot)
		return
	}
	go s.waitForManagedProcessExit(manager, watchKey, projectPath, processID)
}

func (s *lcagentSession) waitForManagedProcessExit(manager *projectrun.Manager, watchKey, projectPath, processID string) {
	if s == nil || manager == nil {
		return
	}
	ticker := time.NewTicker(lcagentManagedProcessExitPollInterval)
	defer ticker.Stop()
	for {
		snapshot, err := manager.SnapshotProcess(projectPath, processID)
		if err != nil {
			s.appendAsync(TranscriptError, "Managed process exit watch failed: "+err.Error())
			return
		}
		if lcagentManagedProcessWatchKey(snapshot) != watchKey {
			return
		}
		if !snapshot.Running {
			s.appendManagedProcessExit(snapshot)
			return
		}
		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return
		}
		<-ticker.C
	}
}

func (s *lcagentSession) appendManagedProcessExit(snapshot projectrun.Snapshot) {
	text := lcagentManagedProcessExitText(snapshot)
	if text == "" {
		return
	}
	kind := TranscriptStatus
	if strings.TrimSpace(snapshot.LastError) != "" || (snapshot.ExitCodeKnown && snapshot.ExitCode != 0) {
		kind = TranscriptError
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	// A background process may finish after the turn, or during a new one.
	// Its receipt must not replace the session's current lifecycle status.
	s.appendEntryLocked(kind, text)
	s.entries[len(s.entries)-1].DisplayText = lcagentManagedProcessSummary(snapshot)
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}
}

func lcagentManagedProcessWatchKey(snapshot projectrun.Snapshot) string {
	projectPath := filepath.Clean(strings.TrimSpace(snapshot.ProjectPath))
	processID := strings.TrimSpace(snapshot.ID)
	if projectPath == "" || processID == "" {
		return ""
	}
	startedAt := "unknown"
	if !snapshot.StartedAt.IsZero() {
		startedAt = snapshot.StartedAt.UTC().Format(time.RFC3339Nano)
	}
	return strings.Join([]string{
		projectPath,
		processID,
		startedAt,
		strings.TrimSpace(snapshot.Command),
	}, "\x00")
}

func lcagentManagedProcessExitText(snapshot projectrun.Snapshot) string {
	line := lcagentManagedProcessLine(snapshot)
	if line == "" {
		return ""
	}
	prefix := "Managed process stopped"
	if strings.TrimSpace(snapshot.LastError) != "" || (snapshot.ExitCodeKnown && snapshot.ExitCode != 0) {
		prefix = "Managed process failed"
	} else if snapshot.ExitCodeKnown {
		prefix = "Managed process finished"
	}
	return prefix + ": " + line
}

func lcagentPhaseWriteGateText(event map[string]json.RawMessage) string {
	if rawJSONBool(event["allow"]) && rawJSONBool(event["fits_active_phase"]) && !rawJSONBool(event["contains_later_phase_work"]) && !rawJSONBool(event["too_much_at_once"]) {
		return ""
	}
	tool := firstNonEmpty(rawJSONString(event["tool"]), "write")
	text := "LCAgent phase gate blocked " + tool
	if phase := rawJSONString(event["active_phase"]); phase != "" {
		text += " for " + phase
	}
	if reason := lcagentCondenseStatusText(rawJSONString(event["reason"]), 180); reason != "" {
		text += ": " + reason
	}
	return text
}

type lcagentQualityPlanStats struct {
	Phases           int
	Verified         int
	Skipped          int
	NeedsRepair      int
	RequiresRuntime  bool
	RequiresVisual   bool
	RequiresTemporal bool
	Items            []QualityPlanPhaseSnapshot
}

func lcagentQualityPlanStatsFromEvent(event map[string]json.RawMessage) lcagentQualityPlanStats {
	stats := lcagentQualityPlanStats{
		RequiresRuntime:  rawJSONBool(event["requires_runtime_verification"]),
		RequiresVisual:   rawJSONBool(event["requires_visual_verification"]),
		RequiresTemporal: rawJSONBool(event["requires_temporal_visual_verification"]),
	}
	if stats.RequiresTemporal {
		stats.RequiresVisual = true
	}
	var phases []struct {
		Name     string   `json:"name"`
		Status   string   `json:"status"`
		Evidence []string `json:"evidence"`
		Notes    string   `json:"notes"`
	}
	_ = json.Unmarshal(event["phases"], &phases)
	stats.Phases = len(phases)
	stats.Items = make([]QualityPlanPhaseSnapshot, 0, len(phases))
	for i, phase := range phases {
		status := lcagentQualityPlanStatusKey(phase.Status)
		switch status {
		case "verified":
			stats.Verified++
		case "skipped":
			stats.Skipped++
		case "needs_repair":
			stats.NeedsRepair++
		}
		name := strings.TrimSpace(phase.Name)
		if name == "" {
			name = fmt.Sprintf("phase %d", i+1)
		}
		evidenceCount := 0
		for _, evidence := range phase.Evidence {
			if strings.TrimSpace(evidence) != "" {
				evidenceCount++
			}
		}
		stats.Items = append(stats.Items, QualityPlanPhaseSnapshot{
			Name:          name,
			Status:        status,
			EvidenceCount: evidenceCount,
			Notes:         strings.TrimSpace(phase.Notes),
		})
	}
	return stats
}

func lcagentQualityPlanStatusKey(status string) string {
	status = strings.ToLower(strings.TrimSpace(status))
	status = strings.ReplaceAll(status, "-", "_")
	status = strings.ReplaceAll(status, " ", "_")
	return status
}

func lcagentQualityPlanUpdateText(stats lcagentQualityPlanStats) string {
	parts := []string{fmt.Sprintf("%d phase%s", stats.Phases, lcagentCountSuffix(stats.Phases))}
	if stats.Verified > 0 {
		parts = append(parts, fmt.Sprintf("%d verified", stats.Verified))
	}
	if stats.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", stats.Skipped))
	}
	if stats.NeedsRepair > 0 {
		parts = append(parts, fmt.Sprintf("%d needs repair", stats.NeedsRepair))
	}
	if stats.RequiresRuntime {
		parts = append(parts, "runtime evidence required")
	}
	if stats.RequiresVisual {
		parts = append(parts, "visual evidence required")
	}
	if stats.RequiresTemporal {
		parts = append(parts, "temporal visual evidence required")
	}
	return "LCAgent quality plan updated: " + strings.Join(parts, ", ")
}

func lcagentCountSuffix(count int) string {
	if count == 1 {
		return ""
	}
	return "s"
}

func (s *lcagentSession) handleLCAgentQualityPlanUpdate(event map[string]json.RawMessage) {
	stats := lcagentQualityPlanStatsFromEvent(event)
	text := lcagentQualityPlanUpdateText(stats)
	s.mu.Lock()
	s.status = text
	s.qualityPlanUpdates++
	s.qualityPlanPhases = stats.Phases
	s.qualityPlanVerified = stats.Verified
	s.qualityPlanSkipped = stats.Skipped
	s.qualityPlanNeedsRepair = stats.NeedsRepair
	s.qualityPlanRequiresRuntime = stats.RequiresRuntime
	s.qualityPlanRequiresVisual = stats.RequiresVisual
	s.qualityPlanRequiresTemporal = stats.RequiresTemporal
	s.qualityPlanLastSummary = text
	s.qualityPlanPhaseItems = cloneQualityPlanPhaseSnapshots(stats.Items)
	s.touchLocked()
	s.mu.Unlock()
	s.appendAsync(TranscriptStatus, text)
}

func cloneQualityPlanPhaseSnapshots(in []QualityPlanPhaseSnapshot) []QualityPlanPhaseSnapshot {
	if len(in) == 0 {
		return nil
	}
	out := make([]QualityPlanPhaseSnapshot, len(in))
	copy(out, in)
	return out
}

func (s *lcagentSession) handleLCAgentImageAnalysisResult(event map[string]json.RawMessage) {
	output := strings.TrimSpace(rawJSONString(event["output"]))
	verdict := strings.TrimSpace(rawJSONString(event["verdict"]))
	summary := strings.TrimSpace(rawJSONString(event["summary"]))
	modelName := rawJSONString(event["model"])
	usage, usageOK := lcagentUsageFromModelResponseEvent(event, modelName)

	text := "LCAgent vision analysis complete"
	if rawJSONBool(event["temporal"]) {
		text = "LCAgent temporal vision analysis complete"
	}
	if verdict != "" {
		text += " (" + verdict + ")"
	}
	if summary != "" {
		text += ": " + lcagentCondenseStatusText(summary, 180)
	} else if output != "" {
		text += ": " + lcagentCondenseStatusText(output, 180)
	}

	s.mu.Lock()
	s.status = text
	s.imageAnalysisActive = false
	s.imageAnalyses++
	s.imageAnalysisLastSummary = firstNonEmpty(summary, output)
	if usageOK {
		s.addTokenUsageLocked(usage)
	}
	s.appendEntryLocked(TranscriptStatus, text)
	s.touchLocked()
	s.mu.Unlock()
}

func (s *lcagentSession) finishRun(processState string, ok bool, err error) {
	s.mu.Lock()
	runID := strings.TrimSpace(s.runID)
	dataDir := s.dataDir
	projectPath := s.projectPath
	stdin := s.stdin
	s.busy = false
	s.cancel = nil
	s.cmd = nil
	s.stdin = nil
	s.pendingApproval = nil
	s.pendingToolInput = nil
	s.lastBusyActivityAt = time.Now()
	s.lastActivityAt = s.lastBusyActivityAt
	if err != nil {
		s.lastError = err.Error()
		if strings.EqualFold(strings.TrimSpace(s.lastError), "LCAgent run interrupted") {
			s.status = s.lastError
		} else {
			s.status = "LCAgent failed: " + err.Error()
		}
		s.appendEntryLocked(TranscriptError, s.status)
	} else if ok {
		s.lastError = ""
		s.status = "LCAgent run complete"
	} else {
		s.status = firstNonEmpty(processState, "LCAgent stopped")
	}
	s.mu.Unlock()
	if stdin != nil {
		_ = stdin.Close()
	}
	if err == nil && ok {
		if trace, traceErr := LoadLCAgentTrace(dataDir, runID, projectPath); traceErr == nil {
			if quality := trace.TraceQualitySummaryLabel(); quality != "" {
				s.appendAsync(TranscriptStatus, "LCAgent "+quality)
			}
		}
	}
	if s.notify != nil {
		s.notify()
	}
}

func (s *lcagentSession) unsupportedNotice(text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appendEntryLocked(TranscriptStatus, text)
	return nil
}

func (s *lcagentSession) appendModelSelectionWarningLocked() {
	warning := strings.TrimSpace(s.modelWarning)
	if warning == "" {
		return
	}
	for _, entry := range s.entries {
		if entry.Kind == TranscriptStatus && strings.TrimSpace(entry.Text) == warning {
			return
		}
	}
	s.appendEntryLocked(TranscriptStatus, warning)
}

func (s *lcagentSession) statusTextLocked() string {
	status := strings.TrimSpace(s.status)
	if status == "" {
		status = "LCAgent status unavailable"
	}
	parts := []string{
		"Embedded LCAgent status",
		"status: " + status,
		"permissions: " + lcagentAutoLabel(s.effectiveAutoLocked()),
	}
	if route := strings.TrimSpace(s.routePreset); route != "" {
		parts = append(parts, "route preset: "+route)
	}
	if provider := strings.TrimSpace(firstNonEmpty(s.modelProvider, lcagentRoutePresetProvider(s.routePreset), s.provider)); provider != "" {
		parts = append(parts, "provider: "+provider)
	}
	if model := strings.TrimSpace(firstNonEmpty(s.model, lcagentRoutePresetModel(s.routePreset), lcagentDefaultModel(s.provider))); model != "" {
		parts = append(parts, "model: "+model)
	}
	if reasoning := strings.TrimSpace(s.reasoningEffort); reasoning != "" {
		parts = append(parts, "reasoning effort: "+reasoning)
	}
	if warning := strings.TrimSpace(s.modelWarning); warning != "" {
		parts = append(parts, warning)
	}
	tokenUsage := cloneThreadTokenUsage(s.tokenUsage)
	s.applyContextWindowToTokenUsageLocked(tokenUsage)
	appendThreadTokenUsageStatusLines(&parts, tokenUsage)
	parts = append(parts, s.permissionsTextLocked(true))
	return strings.Join(parts, "\n")
}

func (s *lcagentSession) permissionsTextLocked(compact bool) string {
	current := s.effectiveAutoLocked()
	lines := []string{
		"LCAgent permissions",
		"current: " + lcagentAutoLabel(current),
	}
	if strings.TrimSpace(s.routePreset) != "" && strings.TrimSpace(s.sessionAuto) == "" {
		lines = append(lines, "source: route preset "+s.routePreset)
	}
	if strings.TrimSpace(s.sessionAuto) != "" {
		lines = append(lines, "source: this session override")
	}
	if s.adminWrite {
		lines = append(lines, "admin write: on; explicit absolute-path writes outside the workspace are allowed")
	} else {
		lines = append(lines, "admin write: off; write tools stay inside the workspace and authorized repository roots")
	}
	for _, root := range s.writableRoots {
		lines = append(lines, "authorized repository: "+root)
	}
	lines = append(lines,
		"",
		"Off: write tools are denied. Commands are limited to explicit read-only forms.",
		"Low: project-local file edits are allowed. Commands may inspect, or run approved argv-only verification forms such as go test ./..., npm run test, make test, cargo test, pytest, tsc --noEmit, eslint, ruff, prettier --check, or similar checks. Other commands ask for approval.",
		"Medium: project-local file edits stay allowed, and command execution no longer uses the Low allowlist, so trusted local setup/build/process commands can run without repeated approval. Write tools stay inside the workspace and authorized repository roots unless admin write is on.",
	)
	if !compact {
		lines = append(lines, "", "Change it here with /permissions off, /permissions low, or /permissions medium.")
	}
	return strings.Join(lines, "\n")
}

func (s *lcagentSession) effectiveAutoLocked() string {
	if auto := strings.TrimSpace(s.sessionAuto); auto != "" {
		return lcagentAutoLevel(auto)
	}
	if routeAuto := lcagentRoutePresetAuto(s.routePreset); routeAuto != "" {
		return routeAuto
	}
	return lcagentAutoLevel(s.auto)
}

func (s *lcagentSession) appendDisplayAsync(kind TranscriptKind, text, displayText string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	s.mu.Lock()
	s.appendEntryLocked(kind, text)
	s.entries[len(s.entries)-1].DisplayText = displayText
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}
}

func (s *lcagentSession) appendAsync(kind TranscriptKind, text string) {
	s.appendDisplayAsync(kind, text, "")
}

func (s *lcagentSession) appendEntryLocked(kind TranscriptKind, text string) {
	s.appendEntryWithIDLocked("", kind, text)
}

func (s *lcagentSession) appendEntryWithIDLocked(itemID string, kind TranscriptKind, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if strings.TrimSpace(itemID) == "" {
		itemID = fmt.Sprintf("lcagent-%d", len(s.entries)+1)
	}
	s.entries = append(s.entries, TranscriptEntry{
		ItemID: itemID,
		Kind:   kind,
		Text:   text,
	})
	s.touchLocked()
}

func (s *lcagentSession) upsertEntryLocked(itemID string, kind TranscriptKind, text string) {
	if s.upsertExistingEntryLocked(itemID, kind, text) {
		return
	}
	s.appendEntryWithIDLocked(itemID, kind, text)
}

func (s *lcagentSession) upsertExistingEntryLocked(itemID string, kind TranscriptKind, text string) bool {
	itemID = strings.TrimSpace(itemID)
	text = strings.TrimSpace(text)
	if itemID == "" || text == "" {
		return false
	}
	for index := len(s.entries) - 1; index >= 0; index-- {
		if s.entries[index].ItemID != itemID {
			continue
		}
		if s.entries[index].Kind == kind && s.entries[index].Text == text && s.entries[index].DisplayText == "" && s.entries[index].GeneratedImage == nil {
			s.touchLocked()
			return true
		}
		s.entries[index].Kind = kind
		s.entries[index].Text = text
		s.entries[index].DisplayText = ""
		s.entries[index].GeneratedImage = nil
		s.touchLocked()
		return true
	}
	return false
}

func (s *lcagentSession) applyReplay(replay *lcagentReplay) {
	if s == nil || replay == nil {
		return
	}
	openedAt := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.threadID = firstNonEmpty(strings.TrimSpace(replay.threadID), strings.TrimSpace(replay.sessionID))
	s.runID = strings.TrimSpace(replay.sessionID)
	s.rememberResumeIDLocked(s.threadID)
	s.rememberResumeIDLocked(s.runID)
	for _, resumeID := range replay.resumeIDs {
		s.rememberResumeIDLocked(resumeID)
	}
	s.started = true
	s.busy = false
	s.closed = false
	s.busySince = time.Time{}
	s.lastBusyActivityAt = time.Time{}
	s.lastActivityAt = replay.lastActivityAt
	if s.lastActivityAt.IsZero() {
		s.lastActivityAt = replay.startedAt
	}
	if s.lastActivityAt.IsZero() {
		s.lastActivityAt = time.Now()
	}
	s.lastError = strings.TrimSpace(replay.lastError)
	if activity := replay.browserActivity.Normalize(); activity.State != "" || activity.ServerName != "" || activity.ToolName != "" {
		activity.Policy = s.playwrightPolicy.Normalize()
		s.browserActivity = activity.Normalize()
	}
	if key := strings.TrimSpace(replay.managedBrowserSessionKey); key != "" {
		s.managedBrowserSessionKey = key
	}
	s.currentBrowserPageURL = strings.TrimSpace(replay.currentBrowserPageURL)
	s.currentBrowserPageStale = replay.currentBrowserPageStale
	if model := strings.TrimSpace(replay.model); model != "" {
		s.model = model
	}
	if provider := strings.TrimSpace(replay.modelProvider); provider != "" {
		s.modelProvider = provider
		s.provider = provider
	}
	s.reasoningEffort = strings.TrimSpace(replay.reasoningEffort)
	// Vision in the replay describes past requests. Current launch settings
	// remain authoritative for the next run and its sidebar route.
	s.tokenUsage = cloneThreadTokenUsage(replay.tokenUsage)
	s.imageAnalysisActive = replay.imageAnalysisActive
	s.imageAnalyses = replay.imageAnalyses
	s.imageAnalysisFailures = replay.imageAnalysisFailures
	s.imageAnalysisLastSummary = strings.TrimSpace(replay.imageAnalysisLastSummary)
	s.qualityPlanUpdates = replay.qualityPlanUpdates
	s.qualityPlanPhases = replay.qualityPlanPhases
	s.qualityPlanVerified = replay.qualityPlanVerified
	s.qualityPlanSkipped = replay.qualityPlanSkipped
	s.qualityPlanNeedsRepair = replay.qualityPlanNeedsRepair
	s.qualityPlanRequiresRuntime = replay.qualityPlanRequiresRuntime
	s.qualityPlanRequiresVisual = replay.qualityPlanRequiresVisual
	s.qualityPlanRequiresTemporal = replay.qualityPlanRequiresTemporal
	s.qualityPlanLastSummary = strings.TrimSpace(replay.qualityPlanLastSummary)
	s.qualityPlanPhaseItems = cloneQualityPlanPhaseSnapshots(replay.qualityPlanPhaseItems)
	s.suggestedInputDraftID = strings.TrimSpace(replay.suggestedInputDraftID)
	s.suggestedInputDraft = strings.TrimSpace(replay.suggestedInputDraft)
	label := firstNonEmpty(s.threadID, "history")
	s.status = "Loaded LCAgent thread " + label + " from disk"
	s.replayLoaded = true
	s.entries = nil
	s.revision = 0
	s.cache.ready = false
	s.appendEntryLocked(TranscriptStatus, "Loaded LCAgent thread "+label+" from disk. Sending a prompt starts a continuing run from canonical thread state.")
	for _, entry := range replay.entries {
		text := strings.TrimSpace(entry.Text)
		if text == "" {
			continue
		}
		s.entries = append(s.entries, TranscriptEntry{
			ItemID:      firstNonEmpty(strings.TrimSpace(entry.ItemID), fmt.Sprintf("lcagent-replay-%d", len(s.entries)+1)),
			Kind:        entry.Kind,
			Text:        text,
			DisplayText: strings.TrimSpace(entry.DisplayText),
		})
	}
	s.lastActivityAt = openedAt
	s.cache.invalidate(&s.revision)
}

func (s *lcagentSession) touchLocked() {
	now := time.Now()
	s.lastActivityAt = now
	if s.busy {
		s.lastBusyActivityAt = now
	}
	s.revision++
	s.cache.invalidate(nil)
}

func (s *lcagentSession) addTokenUsageLocked(usage lcrmodel.LLMUsage) {
	if !lcagentUsageTracked(usage) {
		return
	}
	breakdown := lcagentTokenUsageBreakdown(usage)
	if s.tokenUsage == nil {
		s.tokenUsage = &threadTokenUsage{}
	}
	s.applyContextWindowToTokenUsageLocked(s.tokenUsage)
	s.tokenUsage.Last = breakdown
	s.tokenUsage.Total.CachedInputTokens += breakdown.CachedInputTokens
	s.tokenUsage.Total.InputTokens += breakdown.InputTokens
	s.tokenUsage.Total.OutputTokens += breakdown.OutputTokens
	s.tokenUsage.Total.ReasoningOutputTokens += breakdown.ReasoningOutputTokens
	s.tokenUsage.Total.TotalTokens += breakdown.TotalTokens
}

func (s *lcagentSession) applyContextWindowToTokenUsageLocked(tokenUsage *threadTokenUsage) {
	if tokenUsage == nil {
		return
	}
	provider := firstNonEmpty(s.modelProvider, lcagentRoutePresetProvider(s.routePreset), s.provider)
	model := firstNonEmpty(s.model, lcagentRoutePresetModel(s.routePreset), lcagentDefaultModel(s.provider))
	tokenUsage.CompactionTokenBudget = lcagent.ContextCompactionApproxTokenBudgetForModel(s.contextProfile, provider, model)
	tokenUsage.ModelContextWindow = nil
	if window := lcagent.ModelContextWindowTokens(provider, model); window > 0 {
		tokenUsage.ModelContextWindow = &window
	}
}

func lcagentUsageFromModelResponseEvent(event map[string]json.RawMessage, modelName string) (lcrmodel.LLMUsage, bool) {
	var usage lcrmodel.LLMUsage
	if raw := event["usage_summary"]; len(raw) > 0 {
		_ = json.Unmarshal(raw, &usage)
	}
	if !lcagentUsageTracked(usage) {
		usage = modeladapter.UsageFromRaw(event["usage"], modelName)
	}
	return usage, lcagentUsageTracked(usage)
}

func lcagentTokenUsageBreakdown(usage lcrmodel.LLMUsage) tokenUsageBreakdown {
	total := usage.TotalTokens
	if total == 0 && (usage.InputTokens > 0 || usage.OutputTokens > 0) {
		total = usage.InputTokens + usage.OutputTokens
	}
	return tokenUsageBreakdown{
		CachedInputTokens:     usage.CachedInputTokens,
		InputTokens:           usage.InputTokens,
		OutputTokens:          usage.OutputTokens,
		ReasoningOutputTokens: usage.ReasoningTokens,
		TotalTokens:           total,
	}
}

func lcagentUsageTracked(usage lcrmodel.LLMUsage) bool {
	return usage.InputTokens != 0 ||
		usage.OutputTokens != 0 ||
		usage.TotalTokens != 0 ||
		usage.CachedInputTokens != 0 ||
		usage.ReasoningTokens != 0 ||
		usage.EstimatedCostUSD != 0
}

func lcagentProviderValue(configured string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(firstNonEmpty(configured, os.Getenv("LCROOM_LCAGENT_PROVIDER"))))
	if value == "" {
		return lcagentDefaultProvider, nil
	}
	switch value {
	case "openrouter", "openai", "deepseek", "moonshot", "xiaomi", "ollama":
		return value, nil
	case "zai", "z-ai", "z.ai":
		return "zai", nil
	default:
		return "", fmt.Errorf("LCAgent provider must be one of: openrouter, openai, deepseek, moonshot, xiaomi, zai, ollama")
	}
}

func lcagentRoutePresetValue(configured string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(firstNonEmpty(configured, os.Getenv("LCROOM_LCAGENT_ROUTE_PRESET"))))
	value = strings.ReplaceAll(value, "_", "-")
	switch value {
	case "":
		return "", nil
	case "scout", "cheap", "cheapscout":
		return "cheap-scout", nil
	case "mimo", "mimo-pro", "mimo25pro", "mimo-25-pro", "mimo-2.5-pro", "xiaomi", "xiaomi-mimo":
		return "mimo-2.5-pro-low", nil
	case "glm", "glm-5", "glm51", "zai", "zai-glm":
		return "glm-5.1", nil
	case "single-model", "balanced", "quality", "mimo-2.5-pro-low", "mimo-2.5-pro-high", "mimo-2.5-pro-max", "glm-5.1", "cheap-scout":
		return value, nil
	default:
		return "", fmt.Errorf("LCAgent route preset must be blank or one of: single-model, balanced, quality, mimo-2.5-pro-low, mimo-2.5-pro-high, mimo-2.5-pro-max, glm-5.1, cheap-scout")
	}
}

func lcagentToolProfileValue(configured string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(firstNonEmpty(configured, os.Getenv("LCROOM_LCAGENT_TOOL_PROFILE"))))
	if value == "" {
		return lcagentDefaultToolProfile, nil
	}
	switch value {
	case "balanced", "generous":
		return value, nil
	default:
		return "", fmt.Errorf("LCAgent tool profile must be one of: balanced, generous")
	}
}

func lcagentContextProfileValue(configured string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(firstNonEmpty(configured, os.Getenv("LCROOM_LCAGENT_CONTEXT_PROFILE"))))
	if value == "" {
		return lcagentDefaultContextProfile, nil
	}
	switch value {
	case "balanced", "large":
		return value, nil
	default:
		return "", fmt.Errorf("LCAgent context profile must be one of: balanced, large")
	}
}

func lcagentWebSearchBackendValue(configured string) string {
	value := strings.ToLower(strings.TrimSpace(firstNonEmpty(configured, os.Getenv("LCROOM_LCAGENT_WEB_SEARCH_BACKEND"))))
	switch value {
	case "exa", "google", "searxng", "browser":
		return value
	default:
		return lcagentDefaultWebSearch
	}
}

func lcagentUtilityProviderValue(configured string) string {
	value := strings.ToLower(strings.TrimSpace(firstNonEmpty(configured, os.Getenv("LCROOM_LCAGENT_UTILITY_PROVIDER"))))
	value = strings.ReplaceAll(value, "_", "-")
	switch value {
	case "main", "same", "same-as-main":
		return lcagentDefaultUtilityProvider
	case "off", "openai", "deepseek", "moonshot", "xiaomi", "ollama":
		return value
	case "openrouter":
		return "openrouter"
	case "zai", "z-ai", "z.ai":
		return "zai"
	default:
		return lcagentDefaultUtilityProvider
	}
}

func lcagentResolvedUtilityProvider(routePreset string, mainProvider string, configured string) string {
	utilityProvider := lcagentUtilityProviderValue(configured)
	if utilityProvider != lcagentDefaultUtilityProvider {
		return utilityProvider
	}
	return firstNonEmpty(lcagentRoutePresetProvider(routePreset), mainProvider, lcagentDefaultProvider)
}

func lcagentResolvedUtilityModel(routePreset string, mainProvider string, mainModel string, configuredProvider string, configuredModel string) string {
	model := strings.TrimSpace(configuredModel)
	if model != "" {
		return model
	}
	utilityProvider := lcagentUtilityProviderValue(configuredProvider)
	if utilityProvider != lcagentDefaultUtilityProvider {
		return ""
	}
	resolvedProvider := firstNonEmpty(lcagentRoutePresetProvider(routePreset), mainProvider, lcagentDefaultProvider)
	if strings.EqualFold(strings.TrimSpace(resolvedProvider), "xiaomi") {
		return modeladapter.DefaultXiaomiUtilityModel
	}
	if strings.EqualFold(strings.TrimSpace(resolvedProvider), "zai") {
		return modeladapter.DefaultZaiUtilityModel
	}
	return firstNonEmpty(lcagentRoutePresetModel(routePreset), mainModel)
}

func lcagentVisionProviderValue(configured string) string {
	value := strings.ToLower(strings.TrimSpace(firstNonEmpty(configured, os.Getenv("LCROOM_LCAGENT_VISION_PROVIDER"))))
	value = strings.ReplaceAll(value, "_", "-")
	switch value {
	case "auto":
		return "auto"
	case "main", "same", "same-as-main":
		return "main"
	case "openrouter", "openai", "deepseek", "moonshot", "xiaomi", "ollama":
		return value
	case "zai", "z-ai", "z.ai":
		return "zai"
	default:
		return lcagentDefaultVisionProvider
	}
}

func lcagentResolvedVisionProvider(routePreset string, mainProvider string, configured string) string {
	visionProvider := lcagentVisionProviderValue(configured)
	switch visionProvider {
	case "auto", "off":
		return ""
	case "main":
		return firstNonEmpty(lcagentRoutePresetProvider(routePreset), mainProvider, lcagentDefaultProvider)
	default:
		return visionProvider
	}
}

func (s *lcagentSession) webSearchWarning() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.webSearchWarningLocked()
}

func (s *lcagentSession) webSearchWarningLocked() string {
	backend := lcagentWebSearchBackendValue(s.webSearchBackend)
	switch backend {
	case "exa":
		hasAPIKey := firstNonEmpty(s.webSearchAPIKey, os.Getenv("EXA_API_KEY")) != ""
		if !hasAPIKey && strings.TrimSpace(s.envFile) == "" {
			return "LCAgent web search is not available. Use /settings here to configure the Exa API key."
		}
	case "google":
		hasAPIKey := firstNonEmpty(s.webSearchAPIKey, os.Getenv("GOOGLE_SEARCH_API_KEY"), os.Getenv("GOOGLE_API_KEY")) != ""
		hasEngineID := firstNonEmpty(s.webSearchEngineID, os.Getenv("GOOGLE_SEARCH_ENGINE_ID"), os.Getenv("GOOGLE_CSE_ID")) != ""
		if (!hasAPIKey || !hasEngineID) && strings.TrimSpace(s.envFile) == "" {
			return "LCAgent web search is not available. Use /settings here to configure the Google search API key and search engine ID."
		}
	case "searxng":
		hasURL := firstNonEmpty(s.webSearchURL, os.Getenv("LCAGENT_WEB_SEARCH_URL"), os.Getenv("LCAGENT_SEARXNG_URL")) != ""
		if !hasURL && strings.TrimSpace(s.envFile) == "" {
			return "LCAgent web search is not available. Use /settings here to configure the SearXNG URL."
		}
	case "browser":
		if s.playwrightPolicy.Normalize().UsesLegacyLaunchBehavior() || strings.TrimSpace(s.managedBrowserSessionKey) == "" || strings.TrimSpace(s.browserProfileKey) == "" {
			return "LCAgent browser web search is not available. Use /settings here to enable managed browser automation."
		}
	default:
		return "LCAgent web search is not available. Use /settings here to configure a web search backend."
	}
	return ""
}

func lcagentRequestTimeoutValue(configured time.Duration) time.Duration {
	if configured > 0 {
		return configured
	}
	if raw := strings.TrimSpace(os.Getenv("LCROOM_LCAGENT_REQUEST_TIMEOUT")); raw != "" {
		if parsed, err := time.ParseDuration(raw); err == nil && parsed > 0 {
			return parsed
		}
	}
	return lcagentDefaultRequestTimeout
}

func lcagentDefaultModel(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai":
		return modeladapter.DefaultOpenAIModel
	case "deepseek":
		return modeladapter.DefaultDeepSeekModel
	case "moonshot":
		return modeladapter.DefaultMoonshotModel
	case "xiaomi":
		return modeladapter.DefaultXiaomiModel
	case "zai":
		return modeladapter.DefaultZaiModel
	case "ollama":
		return ""
	default:
		return modeladapter.DefaultOpenRouterModel
	}
}

func lcagentRoutePresetProvider(preset string) string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "quality":
		return "openai"
	case "balanced", "cheap-scout":
		return "deepseek"
	case "mimo-2.5-pro-low", "mimo-2.5-pro-high", "mimo-2.5-pro-max":
		return "xiaomi"
	case "glm-5.1":
		return "zai"
	default:
		return ""
	}
}

func lcagentRoutePresetModel(preset string) string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "quality":
		return modeladapter.DefaultOpenAIModel
	case "balanced":
		return modelcatalog.DeepSeekProModel
	case "mimo-2.5-pro-low", "mimo-2.5-pro-high", "mimo-2.5-pro-max":
		return modeladapter.DefaultXiaomiModel
	case "glm-5.1":
		return modeladapter.DefaultZaiModel
	case "cheap-scout":
		return "deepseek-v4-flash"
	default:
		return ""
	}
}

func lcagentRoutePresetReasoningEffort(preset string) string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "balanced":
		return "high"
	case "quality", "mimo-2.5-pro-low":
		return "low"
	case "mimo-2.5-pro-high":
		return "high"
	case "mimo-2.5-pro-max":
		return "xhigh"
	default:
		return ""
	}
}

func lcagentResolvedModelForSelection(provider, routePreset, model string) string {
	provider = firstNonEmpty(provider, lcagentRoutePresetProvider(routePreset), lcagentDefaultProvider)
	model = firstNonEmpty(model, lcagentRoutePresetModel(routePreset), lcagentDefaultModel(provider))
	return modeladapter.NormalizeModelForProvider(provider, model)
}

func lcagentRoutePresetMatchesModel(preset string, model string) bool {
	if config.LCAgentUsesSingleModel(preset) {
		return true
	}
	provider := lcagentRoutePresetProvider(preset)
	routeModel := lcagentRoutePresetModel(preset)
	if provider == "" || routeModel == "" || strings.TrimSpace(model) == "" {
		return false
	}
	return strings.EqualFold(
		modeladapter.NormalizeModelForProvider(provider, routeModel),
		modeladapter.NormalizeModelForProvider(provider, model),
	)
}

func lcagentModelSelectionWarning(configuredRoutePreset, configuredProvider, requestedModel, resolvedRoutePreset, resolvedProvider, resolvedModel string) string {
	requestedModel = strings.TrimSpace(requestedModel)
	if requestedModel == "" {
		return ""
	}
	configuredRoutePreset = strings.TrimSpace(configuredRoutePreset)
	resolvedRoutePreset = strings.TrimSpace(resolvedRoutePreset)
	configuredProvider = strings.ToLower(strings.TrimSpace(configuredProvider))
	resolvedProvider = strings.ToLower(strings.TrimSpace(resolvedProvider))
	resolvedModel = strings.TrimSpace(resolvedModel)
	if configuredRoutePreset != "" && resolvedRoutePreset == "" && !lcagentRoutePresetMatchesModel(configuredRoutePreset, requestedModel) {
		return "LCAgent model selection warning: route preset " + configuredRoutePreset + " was ignored because the pending model is " + requestedModel + ". This run will use " + lcagentProviderDisplayName(resolvedProvider) + " / " + resolvedModel + ". Use /model to choose another model, or /settings to save the intended LCAgent route."
	}
	if configuredProvider != "" && configuredProvider != resolvedProvider && configuredProvider != "openrouter" {
		return "LCAgent model selection warning: " + requestedModel + " does not match the saved " + lcagentProviderDisplayName(configuredProvider) + " provider. This run will use " + lcagentProviderDisplayName(resolvedProvider) + " / " + resolvedModel + ". Use /settings to save the intended LCAgent provider, or /model to choose another model."
	}
	return ""
}

func lcagentProviderForExplicitModel(provider string, model string) string {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		provider = lcagentDefaultProvider
	}
	model = strings.TrimSpace(model)
	if model == "" || provider == "openrouter" {
		return provider
	}
	if modeladapter.ModelIsKnownForProvider(provider, modeladapter.NormalizeModelForProvider(provider, model)) {
		return provider
	}
	if inferred := lcagentDirectProviderForKnownModel(model); inferred != "" {
		return inferred
	}
	return provider
}

func lcagentDirectProviderForKnownModel(model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return ""
	}
	for _, provider := range []string{"openai", "deepseek", "moonshot", "xiaomi"} {
		normalized := modeladapter.NormalizeModelForProvider(provider, model)
		if modeladapter.ModelIsKnownForProvider(provider, normalized) {
			return provider
		}
	}
	return ""
}

func lcagentRoutePresetAuto(preset string) string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "balanced", "quality", "mimo-2.5-pro-low", "mimo-2.5-pro-high", "mimo-2.5-pro-max":
		return "low"
	case "cheap-scout":
		return "off"
	default:
		return ""
	}
}

func (s *lcagentSession) snapshotLocked() Snapshot {
	entries := cloneTranscriptEntries(s.entries)
	transcript := ""
	if s.cache.ready && s.cache.revision == s.revision {
		transcript = s.cache.transcript
	} else {
		transcript = buildTranscriptText(ProviderLCAgent, entries, "\n", false)
		s.cache.ready = true
		s.cache.revision = s.revision
		s.cache.entries = entries
		s.cache.transcript = transcript
	}
	snapshot := s.stateSnapshotLocked()
	snapshot.Entries = cloneTranscriptEntries(entries)
	snapshot.Transcript = transcript
	return snapshot
}

func (s *lcagentSession) stateSnapshotLocked() Snapshot {
	phase := SessionPhaseIdle
	if s.closed {
		phase = SessionPhaseClosed
	} else if s.busy {
		phase = SessionPhaseRunning
	}
	tokenUsage := cloneThreadTokenUsage(s.tokenUsage)
	s.applyContextWindowToTokenUsageLocked(tokenUsage)
	suggestedDraftID := strings.TrimSpace(s.suggestedInputDraftID)
	suggestedDraft := strings.TrimSpace(s.suggestedInputDraft)
	suggestedDraftSource := ""
	model := firstNonEmpty(s.model, lcagentRoutePresetModel(s.routePreset), lcagentDefaultModel(s.provider))
	modelProvider := firstNonEmpty(s.modelProvider, lcagentRoutePresetProvider(s.routePreset), lcagentDefaultProvider)
	visionModel, visionModelProvider := s.resolvedVisionModelLocked(modelProvider, model)
	pendingModel, pendingModelProvider, pendingReasoning := s.pendingModelSnapshotLocked(modelProvider, model, s.reasoningEffort)
	return Snapshot{
		Provider:                    ProviderLCAgent,
		ProjectPath:                 s.projectPath,
		ThreadID:                    s.threadID,
		BrowserActivity:             s.browserActivity.Normalize(),
		ControlInput:                s.controlInput,
		ControlSessionKey:           s.controlSessionKey, // Match host admission; native controls separately use ThreadID.
		ManagedBrowserSessionKey:    strings.TrimSpace(s.managedBrowserSessionKey),
		CurrentBrowserPageURL:       strings.TrimSpace(s.currentBrowserPageURL),
		CurrentBrowserPageStale:     s.currentBrowserPageStale,
		TranscriptRevision:          s.revision,
		Phase:                       phase,
		Started:                     s.started,
		Busy:                        s.busy,
		BusySince:                   s.busySince,
		LastBusyActivityAt:          s.lastBusyActivityAt,
		Closed:                      s.closed,
		Status:                      s.status,
		LastError:                   s.lastError,
		SuggestedInputDraftID:       suggestedDraftID,
		SuggestedInputDraft:         suggestedDraft,
		SuggestedInputDraftSource:   suggestedDraftSource,
		PendingApproval:             cloneApprovalRequest(s.pendingApproval),
		PendingToolInput:            cloneToolInputRequest(s.pendingToolInput),
		ActivityPreview:             activityPreviewFromEntries(s.entries),
		LastActivityAt:              s.lastActivityAt,
		CurrentCWD:                  s.projectPath,
		PermissionLevel:             s.effectiveAutoLocked(),
		Model:                       model,
		ModelProvider:               modelProvider,
		VisionModel:                 visionModel,
		VisionModelProvider:         visionModelProvider,
		ImageAnalysisActive:         s.imageAnalysisActive,
		ImageAnalyses:               s.imageAnalyses,
		ImageAnalysisFailures:       s.imageAnalysisFailures,
		ImageAnalysisLastSummary:    strings.TrimSpace(s.imageAnalysisLastSummary),
		QualityPlanUpdates:          s.qualityPlanUpdates,
		QualityPlanPhases:           s.qualityPlanPhases,
		QualityPlanVerified:         s.qualityPlanVerified,
		QualityPlanSkipped:          s.qualityPlanSkipped,
		QualityPlanNeedsRepair:      s.qualityPlanNeedsRepair,
		QualityPlanRequiresRuntime:  s.qualityPlanRequiresRuntime,
		QualityPlanRequiresVisual:   s.qualityPlanRequiresVisual,
		QualityPlanRequiresTemporal: s.qualityPlanRequiresTemporal,
		QualityPlanLastSummary:      strings.TrimSpace(s.qualityPlanLastSummary),
		QualityPlanPhaseItems:       cloneQualityPlanPhaseSnapshots(s.qualityPlanPhaseItems),
		ReasoningEffort:             s.reasoningEffort,
		PinnedModel:                 s.sessionModelBinding.pinnedModel(),
		PendingModel:                pendingModel,
		PendingModelProvider:        pendingModelProvider,
		PendingReasoning:            pendingReasoning,
		TokenUsage:                  exportedTokenUsageSnapshot(tokenUsage),
	}
}

func (s *lcagentSession) pendingModelSnapshotLocked(currentProvider, currentModel, currentReasoning string) (string, string, string) {
	pendingModel := strings.TrimSpace(s.pendingModel)
	pendingReasoning := strings.TrimSpace(s.pendingReasoning)
	if pendingModel == "" && pendingReasoning == "" {
		return "", "", ""
	}
	pendingProvider := firstNonEmpty(s.pendingModelProvider, currentProvider, lcagentDefaultProvider)
	if pendingModel == "" {
		pendingModel = currentModel
	}
	pendingModel = modeladapter.NormalizeModelForProvider(pendingProvider, pendingModel)
	if lcagentSameModelSelection(currentProvider, currentModel, currentReasoning, pendingProvider, pendingModel, pendingReasoning) {
		return "", "", ""
	}
	return pendingModel, pendingProvider, pendingReasoning
}

func (s *lcagentSession) visionRouteLocked(mainProvider, mainModel string) (string, string) {
	provider := lcagentVisionProviderValue(s.visionProvider)
	model := s.visionModel
	if config.LCAgentUsesSingleModel(s.routePreset) {
		provider, model = "auto", ""
	}
	verified := strings.EqualFold(s.mainVisionProvider, mainProvider) && strings.EqualFold(s.mainVisionModel, mainModel) && mainModel != ""
	return modelcatalog.ResolveVisionRoute(mainProvider, mainModel, provider, model, verified)
}

func (s *lcagentSession) resolvedVisionModelLocked(mainProvider, mainModel string) (string, string) {
	visionProvider, model := s.visionRouteLocked(mainProvider, mainModel)
	if visionProvider == "off" {
		return "", ""
	}
	resolvedProvider := lcagentResolvedVisionProvider(s.routePreset, mainProvider, visionProvider)
	if resolvedProvider == "" {
		return "", ""
	}
	if model == "" && visionProvider == "main" {
		model = mainModel
	}
	if model == "" {
		model = lcagentDefaultModel(resolvedProvider)
	}
	return modeladapter.NormalizeModelForProvider(resolvedProvider, model), resolvedProvider
}

type lcagentCommand struct {
	Command string
	Args    []string
	Dir     string
}

func lcagentCommandSpec(configuredPath, projectPath string) (lcagentCommand, error) {
	if configured := firstNonEmpty(configuredPath, os.Getenv("LCROOM_LCAGENT_PATH")); configured != "" {
		return lcagentCommand{Command: configured}, nil
	}
	if exe, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(exe), "lcagent")
		if info, statErr := os.Stat(sibling); statErr == nil && !info.IsDir() {
			return lcagentCommand{Command: sibling}, nil
		}
	}
	if path, err := exec.LookPath("lcagent"); err == nil {
		return lcagentCommand{Command: path}, nil
	}
	for _, dir := range lcagentSourceFallbackDirs(projectPath) {
		if _, statErr := os.Stat(filepath.Join(dir, "cmd", "lcagent", "main.go")); statErr == nil {
			return lcagentCommand{Command: "go", Args: []string{"run", "./cmd/lcagent"}, Dir: dir}, nil
		}
	}
	return lcagentCommand{}, fmt.Errorf("lcagent executable not found; install lcagent on PATH, place it next to lcroom, " +
		"set lcagent_path or LCROOM_LCAGENT_PATH, or run from a Little Control Room source checkout")
}

func lcagentSourceFallbackDirs(projectPath string) []string {
	var dirs []string
	seen := map[string]struct{}{}
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		dirs = append(dirs, clean)
	}
	if exe, err := os.Executable(); err == nil {
		add(filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil {
		add(wd)
	}
	add(projectPath)
	return dirs
}

func lcagentAutoLevel(configured string) string {
	raw := firstNonEmpty(configured, os.Getenv("LCROOM_LCAGENT_AUTO"))
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "off", "low", "medium":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return lcagentDefaultAuto
	}
}

func lcagentNormalizeAutoLevel(configured string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(configured)) {
	case "off", "low", "medium":
		return strings.ToLower(strings.TrimSpace(configured)), nil
	default:
		return "", fmt.Errorf("LCAgent permissions must be one of: off, low, medium")
	}
}

func lcagentAutoLabel(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "off":
		return "Off"
	case "medium":
		return "Medium"
	default:
		return "Low"
	}
}

func rawJSONString(raw json.RawMessage) string {
	var value string
	_ = json.Unmarshal(raw, &value)
	return strings.TrimSpace(value)
}

func rawJSONBool(raw json.RawMessage) bool {
	var value bool
	_ = json.Unmarshal(raw, &value)
	return value
}

func rawJSONInt(raw json.RawMessage) int {
	var value int
	_ = json.Unmarshal(raw, &value)
	return value
}

func lcagentCondenseStatusText(text string, limit int) string {
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	runes := []rune(text)
	if limit <= 0 || len(runes) <= limit {
		return text
	}
	if limit <= 16 {
		return string(runes[:limit])
	}
	return strings.TrimSpace(string(runes[:limit-13])) + "...[truncated]"
}

func lcagentToolCallText(tool string, raw json.RawMessage) string {
	tool = firstNonEmpty(strings.TrimSpace(tool), "unknown")
	summary := lcagentToolArgsSummary(tool, raw)
	if summary != "" {
		return fmt.Sprintf("Tool %s running: %s", tool, summary)
	}
	return fmt.Sprintf("Tool %s running", tool)
}

func lcagentToolResultText(tool string, raw json.RawMessage) string {
	var result struct {
		Success      bool          `json:"success"`
		Output       string        `json:"output"`
		Error        string        `json:"error"`
		Command      string        `json:"command"`
		CWD          string        `json:"cwd"`
		ExitCode     int           `json:"exit_code"`
		Duration     time.Duration `json:"duration"`
		TimedOut     bool          `json:"timed_out"`
		Truncated    bool          `json:"truncated"`
		Binary       bool          `json:"binary"`
		ArtifactPath string        `json:"artifact_path"`
		FilesTouched []string      `json:"files_touched"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "Tool " + firstNonEmpty(tool, "unknown") + " completed"
	}
	tool = firstNonEmpty(strings.TrimSpace(tool), "unknown")
	status := "completed"
	if result.TimedOut {
		status = "timed out"
	} else if !result.Success {
		status = "failed"
	}
	summary := lcagentToolResultSummary(tool, result.Output, result.Error, result.Command, result.CWD, result.ExitCode, result.Duration, result.Truncated, result.Binary, result.ArtifactPath, result.FilesTouched)
	if summary != "" {
		return fmt.Sprintf("Tool %s %s: %s", tool, status, summary)
	}
	return fmt.Sprintf("Tool %s %s", tool, status)
}

func lcagentToolArgsSummary(tool string, raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	switch strings.TrimSpace(tool) {
	case "read_file":
		var args struct {
			Path   string `json:"path"`
			Offset int    `json:"offset"`
			Limit  int    `json:"limit"`
		}
		if json.Unmarshal(raw, &args) == nil {
			parts := []string{strings.TrimSpace(args.Path)}
			if args.Offset > 0 || args.Limit > 0 {
				lineSpec := "lines"
				if args.Offset > 0 && args.Limit > 0 {
					lineSpec = fmt.Sprintf("lines %d-%d", args.Offset, args.Offset+args.Limit-1)
				} else if args.Offset > 0 {
					lineSpec = fmt.Sprintf("from line %d", args.Offset)
				} else {
					lineSpec = fmt.Sprintf("%d lines", args.Limit)
				}
				parts = append(parts, lineSpec)
			}
			return strings.Join(nonEmptyStrings(parts), " ")
		}
	case "file_outline":
		var args struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(raw, &args) == nil {
			return strings.TrimSpace(args.Path)
		}
	case "repo_overview":
		var args struct {
			Path          string `json:"path"`
			MaxFiles      int    `json:"max_files"`
			IncludeHidden bool   `json:"include_hidden"`
		}
		if json.Unmarshal(raw, &args) == nil {
			parts := []string{firstNonEmpty(args.Path, ".")}
			if args.MaxFiles > 0 {
				parts = append(parts, fmt.Sprintf("%d files", args.MaxFiles))
			}
			if args.IncludeHidden {
				parts = append(parts, "include hidden")
			}
			return strings.Join(nonEmptyStrings(parts), " ")
		}
	case "list_files":
		var args struct {
			Path       string `json:"path"`
			Glob       string `json:"glob"`
			MaxEntries int    `json:"max_entries"`
		}
		if json.Unmarshal(raw, &args) == nil {
			parts := []string{firstNonEmpty(args.Path, ".")}
			if strings.TrimSpace(args.Glob) != "" {
				parts = append(parts, "glob "+strings.TrimSpace(args.Glob))
			}
			return strings.Join(nonEmptyStrings(parts), " ")
		}
	case "search":
		var args struct {
			Query         string `json:"query"`
			Path          string `json:"path"`
			FileGlob      string `json:"file_glob"`
			ContextBefore int    `json:"context_before"`
			ContextAfter  int    `json:"context_after"`
		}
		if json.Unmarshal(raw, &args) == nil {
			parts := []string{quoteIfSpaced(args.Query)}
			if strings.TrimSpace(args.Path) != "" {
				parts = append(parts, "in "+strings.TrimSpace(args.Path))
			}
			if strings.TrimSpace(args.FileGlob) != "" {
				parts = append(parts, "glob "+strings.TrimSpace(args.FileGlob))
			}
			if args.ContextBefore > 0 || args.ContextAfter > 0 {
				parts = append(parts, fmt.Sprintf("context %d/%d", args.ContextBefore, args.ContextAfter))
			}
			return strings.Join(nonEmptyStrings(parts), " ")
		}
	case "web_search":
		var args struct {
			Query       string `json:"query"`
			MaxResults  int    `json:"max_results"`
			Site        string `json:"site"`
			RecencyDays int    `json:"recency_days"`
		}
		if json.Unmarshal(raw, &args) == nil {
			parts := []string{quoteIfSpaced(args.Query)}
			if strings.TrimSpace(args.Site) != "" {
				parts = append(parts, "site "+strings.TrimSpace(args.Site))
			}
			if args.RecencyDays > 0 {
				parts = append(parts, fmt.Sprintf("last %dd", args.RecencyDays))
			}
			if args.MaxResults > 0 {
				parts = append(parts, fmt.Sprintf("%d results", args.MaxResults))
			}
			return strings.Join(nonEmptyStrings(parts), " ")
		}
	case "browser_navigate":
		var args struct {
			URL string `json:"url"`
		}
		if json.Unmarshal(raw, &args) == nil {
			return strings.TrimSpace(args.URL)
		}
	case "browser_snapshot":
		var args struct {
			MaxChars int `json:"max_chars"`
		}
		if json.Unmarshal(raw, &args) == nil && args.MaxChars > 0 {
			return fmt.Sprintf("max %d chars", args.MaxChars)
		}
	case "browser_click":
		var args struct {
			Ref string `json:"ref"`
		}
		if json.Unmarshal(raw, &args) == nil {
			return strings.TrimSpace(args.Ref)
		}
	case "browser_fill":
		var args struct {
			Ref string `json:"ref"`
		}
		if json.Unmarshal(raw, &args) == nil {
			return strings.TrimSpace(args.Ref)
		}
	case "browser_press":
		var args struct {
			Key string `json:"key"`
		}
		if json.Unmarshal(raw, &args) == nil {
			return strings.TrimSpace(args.Key)
		}
	case "browser_screenshot":
		var args struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(raw, &args) == nil {
			return strings.TrimSpace(args.Path)
		}
	case "load_skill":
		var args struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &args) == nil {
			return strings.TrimSpace(args.Name)
		}
	case "run_command":
		var args struct {
			Command string   `json:"command"`
			Argv    []string `json:"argv"`
			CWD     string   `json:"cwd"`
		}
		if json.Unmarshal(raw, &args) == nil {
			cwd := strings.TrimSpace(args.CWD)
			var command string
			if strings.TrimSpace(args.Command) != "" {
				command = strings.TrimSpace(args.Command)
			} else {
				command = strings.Join(nonEmptyStrings(args.Argv), " ")
			}
			if cwd != "" {
				return strings.TrimSpace(command + " in " + cwd)
			}
			return command
		}
	case "request_user_command":
		var args struct {
			Command string `json:"command"`
			CWD     string `json:"cwd"`
		}
		if json.Unmarshal(raw, &args) == nil {
			command := strings.TrimSpace(args.Command)
			if cwd := strings.TrimSpace(args.CWD); cwd != "" {
				return strings.TrimSpace(command + " in " + cwd)
			}
			return command
		}
	case "create_file", "replace_file":
		var args struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(raw, &args) == nil {
			return strings.TrimSpace(args.Path)
		}
	case "start_process":
		var args struct {
			Command string `json:"command"`
			CWD     string `json:"cwd"`
		}
		if json.Unmarshal(raw, &args) == nil {
			command := strings.TrimSpace(args.Command)
			if cwd := strings.TrimSpace(args.CWD); cwd != "" {
				return strings.TrimSpace(command + " in " + cwd)
			}
			return command
		}
	}
	return ""
}

func lcagentToolResultSummary(tool, output, errText, command, cwd string, exitCode int, duration time.Duration, truncated, binary bool, artifactPath string, filesTouched []string) string {
	if strings.TrimSpace(errText) != "" {
		prefix := lcagentCommandCWDPrefix(command, cwd)
		return strings.TrimSpace(prefix + strings.TrimSpace(errText))
	}
	switch strings.TrimSpace(tool) {
	case "read_file":
		return lcagentFileReadSummary(output, truncated)
	case "file_outline":
		return lcagentFileOutlineSummary(output)
	case "repo_overview":
		return lcagentRepoOverviewSummary(output, truncated)
	case "list_files":
		return lcagentListFilesSummary(output, truncated)
	case "search":
		return lcagentSearchSummary(output, truncated)
	case "web_search":
		return lcagentWebSearchSummary(output, truncated)
	case "browser_navigate", "browser_snapshot", "browser_click", "browser_fill", "browser_press", "browser_screenshot", "browser_current_page":
		if strings.TrimSpace(artifactPath) != "" {
			return "artifact " + strings.TrimSpace(artifactPath)
		}
		return firstOutputLine(output)
	case "run_command":
		summary := lcagentCommandResultSummary(output, exitCode, duration, truncated, binary, artifactPath)
		return strings.TrimSpace(lcagentCommandCWDPrefix(command, cwd) + summary)
	case "start_process", "list_processes", "stop_process":
		return firstOutputLine(output)
	case "apply_patch", "create_file", "replace_file", "replace_text", "replace_lines":
		if len(filesTouched) > 0 {
			return fmt.Sprintf("touched %s", strings.Join(filesTouched, ", "))
		}
		return firstOutputLine(output)
	case "load_skill":
		return lcagentLoadedSkillSummary(output, truncated)
	default:
		return firstOutputLine(output)
	}
}

func lcagentCommandCWDPrefix(command, cwd string) string {
	parts := []string{}
	if command = strings.TrimSpace(command); command != "" {
		parts = append(parts, command)
	}
	if cwd = strings.TrimSpace(cwd); cwd != "" {
		parts = append(parts, "in "+cwd)
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " ") + ": "
}

func lcagentWebSearchSummary(output string, truncated bool) string {
	values := lcagentOutputHeaderValues(output)
	parts := []string{}
	if values["query"] != "" {
		parts = append(parts, quoteIfSpaced(values["query"]))
	}
	if values["backend"] != "" {
		parts = append(parts, "via "+values["backend"])
	}
	if values["results"] != "" {
		parts = append(parts, values["results"]+" results")
	}
	if truncated {
		parts = append(parts, "truncated")
	}
	return strings.Join(nonEmptyStrings(parts), " ")
}

func lcagentFileReadSummary(output string, truncated bool) string {
	values := lcagentOutputHeaderValues(output)
	linePart := ""
	if values["lines"] != "" {
		linePart = "lines " + values["lines"]
	}
	summary := strings.Join(nonEmptyStrings([]string{values["file"], linePart}), " ")
	if truncated {
		summary = strings.TrimSpace(summary + " truncated")
	}
	return summary
}

func lcagentFileOutlineSummary(output string) string {
	values := lcagentOutputHeaderValues(output)
	parts := []string{values["file"]}
	if values["type"] != "" {
		parts = append(parts, values["type"])
	}
	if values["total_lines"] != "" {
		parts = append(parts, values["total_lines"]+" lines")
	}
	return strings.Join(nonEmptyStrings(parts), " ")
}

func lcagentListFilesSummary(output string, truncated bool) string {
	values := lcagentOutputHeaderValues(output)
	parts := []string{values["path"]}
	if values["glob"] != "" {
		parts = append(parts, "glob "+values["glob"])
	}
	if values["entries"] != "" {
		parts = append(parts, values["entries"]+" entries")
	}
	if truncated {
		parts = append(parts, "truncated")
	}
	return strings.Join(nonEmptyStrings(parts), " ")
}

func lcagentRepoOverviewSummary(output string, truncated bool) string {
	values := lcagentOutputHeaderValues(output)
	parts := []string{values["path"]}
	if values["git"] == "true" {
		if values["branch"] != "" {
			parts = append(parts, "git "+values["branch"])
		} else {
			parts = append(parts, "git")
		}
		if values["dirty"] == "true" {
			parts = append(parts, "dirty")
		}
	} else if values["git"] == "false" {
		parts = append(parts, "no git")
	}
	if values["tracked_files"] != "" {
		parts = append(parts, values["tracked_files"]+" tracked")
	}
	if values["source"] != "" {
		parts = append(parts, "via "+values["source"])
	}
	if truncated {
		parts = append(parts, "truncated")
	}
	return strings.Join(nonEmptyStrings(parts), " ")
}

func lcagentSearchSummary(output string, truncated bool) string {
	values := lcagentOutputHeaderValues(output)
	parts := []string{}
	if values["query"] != "" {
		parts = append(parts, quoteIfSpaced(values["query"]))
	}
	if values["path"] != "" {
		parts = append(parts, "in "+values["path"])
	}
	if values["matches"] != "" {
		parts = append(parts, values["matches"]+" matches")
	}
	if truncated {
		parts = append(parts, "truncated")
	}
	return strings.Join(nonEmptyStrings(parts), " ")
}

func lcagentCommandResultSummary(output string, exitCode int, duration time.Duration, truncated, binary bool, artifactPath string) string {
	if binary {
		return "binary output suppressed"
	}
	parts := []string{}
	if outputLine := firstNonMetadataOutputLine(output); outputLine != "" {
		parts = append(parts, outputLine)
	}
	if exitCode != 0 {
		parts = append(parts, fmt.Sprintf("exit %d", exitCode))
	}
	if duration > 0 {
		parts = append(parts, duration.Round(time.Millisecond).String())
	}
	if truncated {
		if strings.TrimSpace(artifactPath) != "" {
			parts = append(parts, "truncated; full output saved")
		} else {
			parts = append(parts, "truncated")
		}
	}
	return strings.Join(nonEmptyStrings(parts), " | ")
}

func lcagentLoadedSkillSummary(output string, truncated bool) string {
	values := lcagentOutputHeaderValues(output)
	summary := strings.Join(nonEmptyStrings([]string{values["skill"], values["source"]}), " from ")
	if truncated {
		summary = strings.TrimSpace(summary + " truncated")
	}
	return summary
}

func lcagentOutputHeaderValues(output string) map[string]string {
	values := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		values[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return values
}

func firstOutputLine(output string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

func firstNonMetadataOutputLine(output string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[exit:") || strings.HasPrefix(line, "--- output truncated") || strings.HasPrefix(line, "Full output:") || strings.HasPrefix(line, "Explore:") {
			continue
		}
		return line
	}
	return ""
}

func nonEmptyStrings(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

func quoteIfSpaced(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || (!strings.ContainsAny(value, " \t\n") && !strings.Contains(value, `"`)) {
		return value
	}
	return strconv.Quote(value)
}

func lcagentPlanText(raw json.RawMessage) string {
	var items []struct {
		Step   string `json:"step"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(raw, &items); err != nil || len(items) == 0 {
		return "Plan updated"
	}
	lines := make([]string, 0, len(items))
	for _, item := range items {
		step := strings.TrimSpace(item.Step)
		if step == "" {
			continue
		}
		if marker := lcagentPlanStatusMarker(item.Status); marker != "" {
			lines = append(lines, marker+" "+step)
			continue
		}
		status := strings.TrimSpace(item.Status)
		if status == "" {
			lines = append(lines, step)
			continue
		}
		lines = append(lines, "["+status+"] "+step)
	}
	if len(lines) == 0 {
		return "Plan updated"
	}
	return strings.Join(lines, "\n")
}

func lcagentPlanStatusMarker(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "complete", "done":
		return "[x]"
	case "in_progress", "inprogress", "active", "running":
		return "[>]"
	case "pending", "todo", "not_started":
		return "[ ]"
	default:
		return ""
	}
}

func lcagentFilesTouchedText(raw json.RawMessage) string {
	var files []string
	if err := json.Unmarshal(raw, &files); err != nil || len(files) == 0 {
		return "Files touched"
	}
	return "Files touched:\n" + strings.Join(files, "\n")
}

// Context occupancy is separate from cumulative billing and utility-model usage.
func applyLCAgentContextUsageEvent(usage *threadTokenUsage, event map[string]json.RawMessage) *threadTokenUsage {
	tokens := rawJSONInt(event["context_tokens"])
	if tokens <= 0 {
		return usage
	}
	if usage == nil {
		usage = &threadTokenUsage{}
	}
	usage.ContextTokens = int64(tokens)
	usage.ContextTokensEstimated = rawJSONString(event["context_source"]) != "provider"
	if budget := rawJSONInt(event["compaction_token_budget"]); budget > 0 {
		usage.CompactionTokenBudget = int64(budget)
	}
	return usage
}
