package sessionclassify

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"lcroom/internal/config"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/store"
)

const (
	DefaultModel      = config.DefaultOpenAIProjectModel
	ClassifierVersion = "session-v10"
)

type Result struct {
	FollowUp   string                `json:"follow_up,omitempty"`
	Category   model.SessionCategory `json:"category"`
	Summary    string                `json:"summary"`
	Confidence float64               `json:"confidence"`
	Model      string                `json:"-"`
	Usage      model.LLMUsage        `json:"-"`

	confidenceSet bool
}

func (r *Result) UnmarshalJSON(data []byte) error {
	var decoded struct {
		FollowUp   string                `json:"follow_up"`
		Category   model.SessionCategory `json:"category"`
		Summary    string                `json:"summary"`
		Confidence *float64              `json:"confidence"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	r.Category = decoded.Category
	r.FollowUp = decoded.FollowUp
	r.Summary = decoded.Summary
	r.confidenceSet = decoded.Confidence != nil
	r.Confidence = 0
	if decoded.Confidence != nil {
		r.Confidence = *decoded.Confidence
	}
	return nil
}

type Classifier interface {
	Classify(ctx context.Context, snapshot SessionSnapshot) (Result, error)
}

type ProjectUpdater func(ctx context.Context, projectPath string) error

type singleFlightClassifier interface {
	PreferSingleFlight() bool
}

type Options struct {
	Client            Classifier
	UnavailableReason string
	Workers           int
	RetryAfter        time.Duration
	StaleAfter        time.Duration
	OnProjectUpdated  ProjectUpdater
}

type Manager struct {
	store             *store.Store
	bus               *events.Bus
	mu                sync.RWMutex
	client            Classifier
	modelName         string
	unavailableReason string
	workers           int
	retryAfter        time.Duration
	staleAfter        time.Duration
	onProjectUpdated  ProjectUpdater
	notifyCh          chan struct{}
	usage             *usageTracker
	startOnce         sync.Once
	classifyMu        sync.Mutex
}

type usageTracker struct {
	mu       sync.Mutex
	snapshot model.LLMSessionUsage
}

func NewManager(st *store.Store, bus *events.Bus, opts Options) *Manager {
	workers := opts.Workers
	if workers <= 0 {
		workers = 3
	}
	retryAfter := opts.RetryAfter
	if retryAfter <= 0 {
		retryAfter = 30 * time.Minute
	}
	staleAfter := opts.StaleAfter
	if staleAfter <= 0 {
		staleAfter = 2 * time.Minute
	}

	modelName := ""
	if named, ok := opts.Client.(interface{ ModelName() string }); ok {
		modelName = strings.TrimSpace(named.ModelName())
	}

	return &Manager{
		store:             st,
		bus:               bus,
		client:            opts.Client,
		modelName:         modelName,
		unavailableReason: strings.TrimSpace(opts.UnavailableReason),
		workers:           workers,
		retryAfter:        retryAfter,
		staleAfter:        staleAfter,
		onProjectUpdated:  opts.OnProjectUpdated,
		notifyCh:          make(chan struct{}, 1),
		usage:             newUsageTracker(modelName),
	}
}

func (m *Manager) ConfigureClient(client Classifier) {
	m.ConfigureClientWithUnavailableReason(client, "")
}

func (m *Manager) ConfigureClientWithUnavailableReason(client Classifier, unavailableReason string) {
	if m == nil {
		return
	}
	modelName := ""
	if named, ok := client.(interface{ ModelName() string }); ok {
		modelName = strings.TrimSpace(named.ModelName())
	}
	m.mu.Lock()
	m.client = client
	m.modelName = modelName
	m.unavailableReason = strings.TrimSpace(unavailableReason)
	m.mu.Unlock()
}

func (m *Manager) currentClient() (Classifier, string) {
	client, modelName, _ := m.currentClientState()
	return client, modelName
}

func (m *Manager) currentClientState() (Classifier, string, string) {
	if m == nil {
		return nil, "", ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.client, m.modelName, m.unavailableReason
}

func (m *Manager) classificationHeartbeatInterval() time.Duration {
	if m == nil {
		return 30 * time.Second
	}
	if m.staleAfter > 0 {
		interval := m.staleAfter / 2
		if interval > 0 && interval < 30*time.Second {
			return interval
		}
	}
	return 30 * time.Second
}

func (m *Manager) heartbeatClassification(ctx context.Context, classification model.SessionClassification) {
	if m == nil || classification.SessionID == "" {
		return
	}
	interval := m.classificationHeartbeatInterval()
	if interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			touched, err := m.store.TouchSessionClassification(ctx, classification)
			if err != nil || !touched {
				return
			}
		}
	}
}

func (m *Manager) Enabled() bool {
	client, _ := m.currentClient()
	return client != nil
}

func (m *Manager) QueueProject(ctx context.Context, state model.ProjectState) (bool, error) {
	return m.QueueProjectRetry(ctx, state, m.retryAfter)
}

func (m *Manager) QueueProjectRetry(ctx context.Context, state model.ProjectState, retryAfter time.Duration) (bool, error) {
	client, modelName, unavailableReason := m.currentClientState()
	prepared := state
	prepared.Sessions = append([]model.SessionEvidence(nil), state.Sessions...)
	var operations []ControlOperationSnapshot
	if len(prepared.Sessions) > 0 {
		var err error
		operations, err = ControlOperationsForSession(ctx, m.store, prepared.Path, prepared.Sessions[0])
		if err != nil {
			return false, err
		}
	}
	if len(prepared.Sessions) > 0 && (len(operations) > 0 || strings.TrimSpace(prepared.Sessions[0].SnapshotHash) == "") {
		gitStatus := GitStatusForState(ctx, prepared)
		if hash, err := ComputeSnapshotHash(ctx, prepared.Path, prepared.Sessions[0], gitStatus, operations...); err == nil && strings.TrimSpace(hash) != "" {
			prepared.Sessions[0].SnapshotHash = hash
		} else if err != nil && len(operations) > 0 {
			// A stale index entry can outlive both forms of the rollout.
			// Never queue a stale hash or abort unrelated projects for it.
			if errors.Is(err, os.ErrNotExist) && model.NormalizeSessionEvidenceIdentity(prepared.Sessions[0]).Source == model.SessionSourceCodex {
				return false, nil
			}
			return false, err
		}
	}
	classification, ok := BuildClassificationRequest(prepared)
	if !ok {
		return false, nil
	}
	if modelName != "" {
		classification.Model = modelName
	}
	if retryAfter < 0 {
		retryAfter = 0
	}
	if client == nil {
		unavailableErr := &ClassifierUnavailableError{Reason: unavailableReason}
		if strings.TrimSpace(unavailableReason) != "" {
			recorded, err := m.store.RecordSessionClassificationFailure(ctx, &classification, unavailableErr.Error(), retryAfter)
			if err != nil {
				return false, err
			}
			if recorded {
				m.publishClassificationEvent(ctx, classification, "failed", unavailableErr)
			}
		}
		if retryAfter <= 0 {
			return false, unavailableErr
		}
		return false, nil
	}
	return m.store.QueueSessionClassification(ctx, classification, retryAfter)
}

func BuildClassificationRequest(state model.ProjectState) (model.SessionClassification, bool) {
	if state.Path == "" || len(state.Sessions) == 0 {
		return model.SessionClassification{}, false
	}
	latest := model.NormalizeSessionEvidenceIdentity(state.Sessions[0])
	if latest.SessionID == "" || latest.SessionFile == "" {
		return model.SessionClassification{}, false
	}
	snapshotHash := strings.TrimSpace(latest.SnapshotHash)
	if snapshotHash == "" {
		return model.SessionClassification{}, false
	}
	switch latest.Format {
	case "modern", "legacy", "opencode_db", "claude_code", "lcagent_jsonl":
	default:
		return model.SessionClassification{}, false
	}

	return model.NormalizeSessionClassificationIdentity(model.SessionClassification{
		Source:            latest.Source,
		SessionID:         latest.SessionID,
		RawSessionID:      latest.RawSessionID,
		ProjectPath:       state.Path,
		SessionFile:       latest.SessionFile,
		SessionFormat:     latest.Format,
		SnapshotHash:      snapshotHash,
		Status:            model.ClassificationPending,
		Model:             "",
		ClassifierVersion: ClassifierVersion,
		SourceUpdatedAt:   latest.LastEventAt,
	}), true
}

func SnapshotHashForSession(session model.SessionEvidence, projectPath string) string {
	if strings.TrimSpace(session.SnapshotHash) != "" {
		return strings.TrimSpace(session.SnapshotHash)
	}
	return legacySnapshotHashForSession(session, projectPath)
}

func legacySnapshotHashForSession(session model.SessionEvidence, projectPath string) string {
	session = model.NormalizeSessionEvidenceIdentity(session)
	sum := sha256.Sum256([]byte(strings.Join([]string{
		projectPath,
		session.ExternalID(),
		session.SessionFile,
		session.Format,
		session.StartedAt.UTC().Format(time.RFC3339Nano),
		session.LastEventAt.UTC().Format(time.RFC3339Nano),
		fmt.Sprintf("%d", session.ErrorCount),
		fmt.Sprintf("%t", session.LatestTurnStateKnown),
		fmt.Sprintf("%t", session.LatestTurnCompleted),
	}, "|")))
	return hex.EncodeToString(sum[:])
}

func ComputeSnapshotHash(ctx context.Context, projectPath string, session model.SessionEvidence, gitStatus GitStatusSnapshot, operations ...ControlOperationSnapshot) (string, error) {
	snapshot, err := ExtractSnapshot(ctx, model.SessionClassification{
		Source:          session.Source,
		SessionID:       session.SessionID,
		RawSessionID:    session.RawSessionID,
		ProjectPath:     projectPath,
		SessionFile:     session.SessionFile,
		SessionFormat:   session.Format,
		SourceUpdatedAt: session.LastEventAt,
	}, session, gitStatus)
	if err != nil {
		return "", err
	}
	snapshot.ControlOperations = operations
	return SnapshotHashForSnapshot(snapshot), nil
}

func SnapshotHashForSnapshot(snapshot SessionSnapshot) string {
	payload := struct {
		ProjectPath          string                     `json:"project_path"`
		SessionID            string                     `json:"session_id"`
		SessionFormat        string                     `json:"session_format"`
		LatestTurnStateKnown bool                       `json:"latest_turn_state_known"`
		LatestTurnCompleted  bool                       `json:"latest_turn_completed"`
		GitStatus            GitStatusSnapshot          `json:"git_status,omitempty"`
		Transcript           []TranscriptItem           `json:"transcript"`
		ControlOperations    []ControlOperationSnapshot `json:"control_operations,omitempty"`
	}{
		ProjectPath:          snapshot.ProjectPath,
		SessionID:            snapshot.SessionID,
		SessionFormat:        snapshot.SessionFormat,
		LatestTurnStateKnown: snapshot.LatestTurnStateKnown,
		LatestTurnCompleted:  snapshot.LatestTurnCompleted,
		GitStatus:            snapshot.GitStatus,
		Transcript:           snapshot.Transcript,
		ControlOperations:    snapshot.ControlOperations,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		sum := sha256.Sum256([]byte(strings.Join([]string{
			snapshot.ProjectPath,
			snapshot.SessionID,
			snapshot.SessionFormat,
		}, "|")))
		return hex.EncodeToString(sum[:])
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (m *Manager) Notify() {
	if !m.Enabled() {
		return
	}
	select {
	case m.notifyCh <- struct{}{}:
	default:
	}
}

func (m *Manager) UsageSnapshot() model.LLMSessionUsage {
	if m == nil {
		return model.LLMSessionUsage{}
	}
	if m.usage == nil {
		_, modelName := m.currentClient()
		return model.LLMSessionUsage{
			Enabled: m.Enabled(),
			Model:   strings.TrimSpace(modelName),
		}
	}
	return m.usage.snapshotFor(m.Enabled())
}

func (m *Manager) ResetUsage() {
	if m == nil {
		return
	}
	_, modelName := m.currentClient()
	if m.usage != nil {
		m.usage.reset(modelName)
	}
}

func (m *Manager) Start(ctx context.Context) {
	if m == nil {
		return
	}
	m.startOnce.Do(func() {
		for i := 0; i < m.workers; i++ {
			go m.runWorker(ctx)
		}
	})
	m.Notify()
}

func (m *Manager) runWorker(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		processed, err := m.processOne(ctx)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			continue
		}
		if processed {
			continue
		}

		select {
		case <-ctx.Done():
			return
		case <-m.notifyCh:
		case <-ticker.C:
		}
	}
}

func (m *Manager) processOne(ctx context.Context) (processed bool, err error) {
	var classification model.SessionClassification
	classificationClaimed := false
	usageModelName := ""
	usageStarted := false
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}
		panicErr := fmt.Errorf("session classification worker panic: %v", recovered)
		if usageStarted && m.usage != nil {
			m.usage.fail(usageModelName)
		}
		if classificationClaimed && classification.SessionID != "" {
			m.failClassification(ctx, &classification, panicErr)
			processed = true
			err = nil
			return
		}
		err = panicErr
	}()

	client, defaultModelName := m.currentClient()
	if client == nil {
		return false, nil
	}

	classification, err = m.store.ClaimNextPendingSessionClassification(ctx, m.staleAfter)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	classificationClaimed = true

	gitStatus := GitStatusSnapshot{}
	sessionEvidence := model.SessionEvidence{
		Source:       classification.Source,
		SessionID:    classification.SessionID,
		RawSessionID: classification.RawSessionID,
		ProjectPath:  classification.ProjectPath,
		SessionFile:  classification.SessionFile,
		Format:       classification.SessionFormat,
		LastEventAt:  classification.SourceUpdatedAt,
	}
	if detail, detailErr := m.store.GetProjectDetail(ctx, classification.ProjectPath, 1); detailErr == nil {
		gitStatus = GitStatusForSummary(ctx, detail.Summary)
		for _, session := range detail.Sessions {
			if session.SessionID != classification.SessionID {
				continue
			}
			sessionEvidence = session
			break
		}
	}
	_ = RecoverSessionTurnStateContext(ctx, &sessionEvidence)

	snapshot, err := ExtractSnapshot(ctx, classification, sessionEvidence, gitStatus)
	if err == nil {
		snapshot.ControlOperations, err = ControlOperationsForSession(ctx, m.store, classification.ProjectPath, sessionEvidence)
	}
	if err != nil {
		m.failClassification(ctx, &classification, err)
		return true, nil
	}
	classification.SnapshotHash = SnapshotHashForSnapshot(snapshot)
	sessionEvidence.SnapshotHash = classification.SnapshotHash
	sessionEvidence.LatestTurnStateKnown = snapshot.LatestTurnStateKnown
	sessionEvidence.LatestTurnCompleted = snapshot.LatestTurnCompleted
	if snapshot.LatestTurnCompleted {
		sessionEvidence.LatestTurnStartedAt = time.Time{}
	}
	if err := m.store.UpdateSessionEvidenceMetadata(ctx, sessionEvidence); err != nil {
		return true, err
	}
	advanced, err := m.store.AdvanceSessionClassificationStage(ctx, &classification, model.ClassificationStageWaitingForModel)
	if err != nil {
		return true, err
	}
	if !advanced {
		return true, nil
	}

	modelName := strings.TrimSpace(classification.Model)
	if modelName == "" {
		modelName = strings.TrimSpace(defaultModelName)
	}
	if m.usage != nil {
		m.usage.start(modelName)
		usageModelName = modelName
		usageStarted = true
	}

	classifyCtx, stopHeartbeat := context.WithCancel(ctx)
	defer stopHeartbeat()
	go m.heartbeatClassification(classifyCtx, classification)

	result, err := m.classify(ctx, client, snapshot)
	stopHeartbeat()
	if err != nil {
		if m.usage != nil {
			m.usage.fail(modelName)
			usageStarted = false
		}
		m.failClassification(ctx, &classification, err)
		return true, nil
	}
	if strings.TrimSpace(result.Model) != "" {
		classification.Model = strings.TrimSpace(result.Model)
		modelName = classification.Model
	}
	if m.usage != nil {
		m.usage.complete(modelName, result.Usage)
		usageStarted = false
	}

	classification.Category = result.Category
	classification.Summary = clipForStorage(sanitizeClassificationSummary(result.Summary, snapshot), 280)
	classification.Confidence = clampConfidence(result.Confidence)
	classification.CompletedAt = time.Now()
	completed, err := m.store.CompleteSessionClassificationAttempt(ctx, &classification)
	if err != nil {
		return true, err
	}
	if !completed {
		return true, nil
	}
	classificationClaimed = false

	if snapshot.LatestTurnStateKnown && snapshot.LatestTurnCompleted {
		if err := m.store.RecordDeskFollowUp(ctx, classification, recoverySignal(snapshot, result)); err != nil {
			return true, err
		}
	}
	m.publishClassificationEvent(ctx, classification, "completed", nil)
	if m.onProjectUpdated != nil {
		_ = m.onProjectUpdated(ctx, classification.ProjectPath)
	}
	return true, nil
}

// Provider stop/error events and partial tool transcripts cannot authorize a
// reminder. Never inspect a user's or assistant's wording for this decision.
func recoverySignal(snapshot SessionSnapshot, result Result) string {
	if result.FollowUp != "owner" && result.FollowUp != "continue" {
		return result.FollowUp
	}
	if len(snapshot.Transcript) == 0 || snapshot.Transcript[len(snapshot.Transcript)-1].Role != "assistant" {
		return "uncertain"
	}
	for i := len(snapshot.Transcript) - 1; i >= 0; i-- {
		switch snapshot.Transcript[i].Role {
		case "user":
			return result.FollowUp
		case "status", "error":
			return "uncertain"
		}
	}
	return result.FollowUp
}

func (m *Manager) classify(ctx context.Context, client Classifier, snapshot SessionSnapshot) (Result, error) {
	if m == nil || client == nil {
		return Result{}, errors.New("session classifier not configured")
	}
	if singleFlight, ok := client.(singleFlightClassifier); ok && singleFlight.PreferSingleFlight() {
		m.classifyMu.Lock()
		defer m.classifyMu.Unlock()
	}
	return client.Classify(ctx, snapshot)
}

func (m *Manager) failClassification(ctx context.Context, classification *model.SessionClassification, err error) {
	if classification == nil {
		return
	}
	msg := clipForStorage(err.Error(), 280)
	failed, storeErr := m.store.FailSessionClassificationAttempt(ctx, classification, msg)
	if storeErr != nil || !failed {
		return
	}
	m.publishClassificationEvent(ctx, *classification, "failed", err)
}

func (m *Manager) publishClassificationEvent(ctx context.Context, classification model.SessionClassification, state string, cause error) {
	now := time.Now()
	payload := map[string]string{
		"status":  state,
		"session": classification.ExternalID(),
	}
	if state == "completed" {
		payload["category"] = string(classification.Category)
	}
	if classification.Stage != "" {
		payload["stage"] = string(classification.Stage)
	}
	if strings.TrimSpace(classification.Model) != "" {
		payload["model"] = strings.TrimSpace(classification.Model)
	}
	if state == "completed" && classification.Summary != "" {
		payload["summary"] = classification.Summary
	}
	if state == "failed" && strings.TrimSpace(classification.LastError) != "" {
		payload["error"] = strings.TrimSpace(classification.LastError)
		if kind, diagnosis := classificationFailureMetadata(cause); kind != "" {
			payload["error_kind"] = string(kind)
			payload["error_diagnosis"] = diagnosis
		}
	}
	if m.bus != nil {
		m.bus.Publish(events.Event{
			Type:        events.ClassificationUpdated,
			At:          now,
			ProjectPath: classification.ProjectPath,
			Payload:     payload,
		})
	}

	eventPayload := fmt.Sprintf("classification %s", state)
	if state == "completed" && classification.Category != "" {
		eventPayload = fmt.Sprintf("%s category=%s", eventPayload, classification.Category)
	}
	if classification.Stage != "" {
		eventPayload = fmt.Sprintf("%s stage=%s", eventPayload, classification.Stage)
	}
	if strings.TrimSpace(classification.Model) != "" {
		eventPayload = fmt.Sprintf("%s model=%s", eventPayload, strings.TrimSpace(classification.Model))
	}
	if state == "completed" && classification.Summary != "" {
		eventPayload = fmt.Sprintf("%s summary=%s", eventPayload, classification.Summary)
	}
	if state == "failed" && strings.TrimSpace(classification.LastError) != "" {
		eventPayload = fmt.Sprintf("%s error=%s", eventPayload, strings.TrimSpace(classification.LastError))
		if kind := strings.TrimSpace(payload["error_kind"]); kind != "" {
			eventPayload = fmt.Sprintf("%s error_kind=%s", eventPayload, kind)
		}
	}
	_ = m.store.AddEvent(ctx, model.StoredEvent{
		At:          now,
		ProjectPath: classification.ProjectPath,
		Type:        string(events.ClassificationUpdated),
		Payload:     eventPayload,
	})
}

func clampConfidence(v float64) float64 {
	switch {
	case v < 0:
		return 0
	case v > 1:
		return 1
	default:
		return v
	}
}

func sanitizeClassificationSummary(summary string, snapshot SessionSnapshot) string {
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return ""
	}
	if !isSessionStatusSummary(summary) {
		return summary
	}

	preview := previewFromTranscript(snapshot.Transcript)
	if sanitized := strings.TrimSpace(preview.Summary); sanitized != "" && !isSessionStatusSummary(sanitized) {
		return sanitized
	}
	if sanitized := strings.TrimSpace(preview.Title); sanitized != "" && !isSessionStatusSummary(sanitized) {
		return sanitized
	}

	return "Session summary available in transcript, not captured by classifier."
}

// SanitizeClassificationSummary normalizes a classifier summary to avoid status-like
// text (for example "Turn completed") from leaking into the persisted value.
func SanitizeClassificationSummary(summary string, snapshot SessionSnapshot) string {
	return sanitizeClassificationSummary(summary, snapshot)
}

func isSessionStatusSummary(summary string) bool {
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return false
	}
	summary = strings.TrimRight(summary, ".,;")
	lower := strings.ToLower(strings.TrimSpace(summary))

	if isTurnCompletionStatus(lower) {
		return true
	}

	for _, value := range []string{
		"live now: waiting for turn state to settle",
		"live elsewhere: embedded view is read-only",
		"rechecking whether the turn has gone idle",
		"finishing: waiting for trailing output",
	} {
		if strings.HasPrefix(lower, value) {
			return true
		}
	}
	return false
}

func isTurnCompletionStatus(status string) bool {
	status = strings.TrimSpace(strings.ToLower(status))
	if status == "" {
		return false
	}
	if strings.HasPrefix(status, "codex turn ") {
		status = strings.TrimSpace(strings.TrimPrefix(status, "codex turn "))
		return status == "complete" || status == "completed"
	}
	if strings.HasPrefix(status, "opencode turn ") {
		status = strings.TrimSpace(strings.TrimPrefix(status, "opencode turn "))
		return status == "complete" || status == "completed"
	}
	return status == "turn completed" || status == "turn complete"
}

func newUsageTracker(modelName string) *usageTracker {
	return &usageTracker{
		snapshot: model.LLMSessionUsage{
			Model: strings.TrimSpace(modelName),
		},
	}
}

func (u *usageTracker) start(modelName string) {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if trimmed := strings.TrimSpace(modelName); trimmed != "" {
		u.snapshot.Model = trimmed
	}
	u.snapshot.Running++
	u.snapshot.Started++
	u.snapshot.LastStartedAt = time.Now()
}

func (u *usageTracker) complete(modelName string, usage model.LLMUsage) {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if trimmed := strings.TrimSpace(modelName); trimmed != "" {
		u.snapshot.Model = trimmed
	}
	if u.snapshot.Running > 0 {
		u.snapshot.Running--
	}
	u.snapshot.Completed++
	u.snapshot.LastFinishedAt = time.Now()
	u.snapshot.Totals.InputTokens += usage.InputTokens
	u.snapshot.Totals.OutputTokens += usage.OutputTokens
	u.snapshot.Totals.TotalTokens += usage.TotalTokens
	u.snapshot.Totals.CachedInputTokens += usage.CachedInputTokens
	u.snapshot.Totals.ReasoningTokens += usage.ReasoningTokens
	u.snapshot.Totals.PromptEvalDuration += usage.PromptEvalDuration
	u.snapshot.Totals.OutputEvalDuration += usage.OutputEvalDuration
}

func (u *usageTracker) fail(modelName string) {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if trimmed := strings.TrimSpace(modelName); trimmed != "" {
		u.snapshot.Model = trimmed
	}
	if u.snapshot.Running > 0 {
		u.snapshot.Running--
	}
	u.snapshot.Failed++
	u.snapshot.LastFinishedAt = time.Now()
}

func (u *usageTracker) snapshotFor(enabled bool) model.LLMSessionUsage {
	if u == nil {
		return model.LLMSessionUsage{Enabled: enabled}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	snapshot := u.snapshot
	snapshot.Enabled = enabled
	return snapshot
}

func (u *usageTracker) reset(modelName string) {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.snapshot = model.LLMSessionUsage{
		Model: strings.TrimSpace(modelName),
	}
}

func clipForStorage(s string, limit int) string {
	s = strings.TrimSpace(strings.Join(strings.Fields(s), " "))
	if limit <= 0 || len(s) <= limit {
		return s
	}
	if limit <= 3 {
		return s[:limit]
	}
	return s[:limit-3] + "..."
}
