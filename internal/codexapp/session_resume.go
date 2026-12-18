package codexapp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"lcroom/internal/codexcli"
	"strconv"
	"strings"
	"time"
)

const resumedHistorySummaryItemID = "lcroom-resumed-history-summary"

func (s *appServerSession) hydrateResumedThread(thread resumedThread) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hydrateResumedThreadLocked(thread)
}

// hydrateCompleteResumedThread reconciles a non-paginated thread/read response
// with the bounded tail loaded by thread/resume. Missing older turns must be
// prepended before ordinary item hydration; otherwise they are appended after
// the recent tail and the restarted transcript appears incomplete or scrambled.
func (s *appServerSession) hydrateCompleteResumedThread(thread resumedThread) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.prependHistoryTurnsLocked(thread.Turns)
	s.historyNextCursor = ""
	s.historyHasMore = false
	s.historyLoading = false
	s.historyLoadError = ""
	s.historySummaryOnly = s.historySummaryOnly || thread.HistorySummaryOnly || resumedTurnsUseSummaryItems(thread.Turns)
	s.historyInitialized = true
	s.syncHistorySummaryNoticeLocked()
	s.hydrateResumedThreadLocked(thread)
}

func (s *appServerSession) hydrateResumedThreadLocked(thread resumedThread) {
	s.touchLocked()
	if thread.ID != "" {
		s.threadID = thread.ID
	}
	wasBusy := s.busy
	previousBusySince := s.busySince
	previousBusyActivityAt := s.lastBusyActivityAt
	previousTurnID := strings.TrimSpace(s.activeTurnID)

	activeTurnID := activeTurnIDFromThread(thread)
	latestTurn, hasLatestTurn := latestResumedTurn(thread)
	rolloutState := s.rolloutResumeState
	rolloutMatchesLatest := rolloutState.TurnStateKnown && strings.TrimSpace(rolloutState.TurnID) != "" &&
		(strings.TrimSpace(rolloutState.TurnID) == strings.TrimSpace(activeTurnID) ||
			(hasLatestTurn && strings.TrimSpace(rolloutState.TurnID) == strings.TrimSpace(latestTurn.ID)))
	switch {
	case rolloutMatchesLatest && rolloutState.TurnSettled:
		// The rollout is durable on disk. During resume, app-server can briefly
		// report this exact completed turn as inProgress and replay its item
		// notifications; keep the terminal state and ignore that stale activity.
		s.applyRolloutResumeStateLocked(rolloutState)
		activeTurnID = ""
	case hasLatestTurn && turnStatusSettled(latestTurn.Status):
		// A later terminal turn also proves that any older inProgress entry in
		// the bounded response is stale.
		s.markTurnSettledLocked(latestTurn.ID)
		activeTurnID = ""
	case activeTurnID != "":
		startedAt := time.Time{}
		if rolloutMatchesLatest && !rolloutState.TurnSettled {
			startedAt = rolloutState.TurnStartedAt
		}
		if !s.markTurnStartedLocked(activeTurnID, startedAt) {
			activeTurnID = ""
		}
	}
	busy := activeTurnID != ""
	busyExternal := busy && !s.compacting
	s.activeItems = nil
	s.pendingCompletion = nil
	currentBrowserPageURL := s.mergeResumedThreadItemsLocked(thread)
	s.mergeReconnectTranscriptLocked(thread.ID)
	if busy && activeTurnID != previousTurnID {
		s.lastError = ""
	}
	if hasLatestTurn && !busy {
		switch {
		case normalizeTurnStatus(latestTurn.Status) == "failed":
			s.lastError = codexTurnFailureWithoutDetails
			if latestTurn.Error != nil {
				if detail := latestTurn.Error.diagnosticText(); detail != "" {
					s.lastError = detail
				}
			}
		case latestTurn.Error == nil && isCompletedTurnStatus(latestTurn.Status):
			s.lastError = ""
		}
	}

	busySince := time.Time{}
	lastBusyActivityAt := time.Time{}
	switch {
	case !busy:
		busySince = time.Time{}
	case !previousBusySince.IsZero() && wasBusy && previousTurnID == strings.TrimSpace(activeTurnID):
		busySince = previousBusySince
		lastBusyActivityAt = previousBusyActivityAt
	case strings.TrimSpace(s.latestTurnID) == strings.TrimSpace(activeTurnID) && !s.latestTurnStartedAt.IsZero():
		busySince = s.latestTurnStartedAt
	}

	s.busy = busy
	s.busyExternal = busyExternal
	s.busySince = busySince
	s.lastBusyActivityAt = lastBusyActivityAt
	s.activeTurnID = activeTurnID
	s.currentBrowserPageURL = strings.TrimSpace(currentBrowserPageURL)
	s.currentBrowserPageStale = s.currentBrowserPageURL != ""
}

// continueInterruptedTurn converts a turn captured during LCR shutdown into a
// fresh continuation turn. Codex thread/resume restores the conversation but
// intentionally does not restart generation. A hard helper exit can also
// leave the captured turn reported as inProgress, so that exact turn is first
// interrupted through the newly attached app-server.
func (s *appServerSession) continueSavedInterruptedTurn(req LaunchRequest, input Submission) error {
	return s.continueInterruptedTurn(req.InterruptedTurnID, input)
}

func (s *appServerSession) continueInterruptedTurn(capturedTurnID string, input Submission) error {
	capturedTurnID = strings.TrimSpace(capturedTurnID)
	s.mu.Lock()
	threadID := strings.TrimSpace(s.threadID)
	s.mu.Unlock()
	if threadID == "" {
		return fmt.Errorf("cannot continue interrupted Codex turn without a thread id")
	}

	ctx, cancel := context.WithTimeout(context.Background(), rpcTimeout)
	defer cancel()

	thread, err := s.readThreadState(ctx, threadID)
	if err != nil {
		return fmt.Errorf("refresh interrupted Codex turn: %w", err)
	}
	s.hydrateCompleteResumedThread(thread)

	needed, err := restartContinuationNeeded(thread, capturedTurnID)
	if err != nil {
		return err
	}
	if !needed {
		s.appendSystemNotice("Session already completed; skipped restart continuation.")
		return nil
	}

	activeTurnID := strings.TrimSpace(s.StateSnapshot().ActiveTurnID)
	if activeTurnID != "" {
		if capturedTurnID != "" && activeTurnID != capturedTurnID {
			return fmt.Errorf("refusing to interrupt Codex turn %s while restoring captured turn %s", shortID(activeTurnID), shortID(capturedTurnID))
		}
		_, interruptErr := s.call(ctx, "turn/interrupt", turnInterruptParams{
			ThreadID: threadID,
			TurnID:   activeTurnID,
		})
		if interruptErr == nil {
			if err := s.waitForThreadIdleAfterInterrupt(ctx, threadID); err != nil {
				return fmt.Errorf("wait for captured Codex turn to stop: %w", err)
			}
		}
		// Completion or another turn can race with the interrupt. Validate the
		// refreshed history before submitting any continuation, even when the
		// interrupt failed because the captured turn had already finished.
		refreshed, err := s.readThreadState(ctx, threadID)
		if err != nil {
			return fmt.Errorf("refresh captured Codex turn after interrupt: %w", err)
		}
		s.hydrateCompleteResumedThread(refreshed)
		needed, err = restartContinuationNeeded(refreshed, capturedTurnID)
		if err != nil {
			return err
		}
		if !needed {
			s.appendSystemNotice("Session already completed; skipped restart continuation.")
			return nil
		}
		if s.StateSnapshot().ActiveTurnID != "" {
			if interruptErr != nil {
				return fmt.Errorf("interrupt captured Codex turn: %w", interruptErr)
			}
			return fmt.Errorf("captured Codex turn is still active after interrupt")
		}
	}

	s.appendSystemNotice("Starting a continuation turn for work interrupted by the LCR restart.")
	return s.SubmitInput(input)
}

// restartContinuationNeeded uses chronological provider history to reject stale
// restart intents. An unverifiable intent stays available for manual review;
// only a verified completion can settle it without starting another turn.
func restartContinuationNeeded(thread resumedThread, capturedTurnID string) (bool, error) {
	capturedTurnID = strings.TrimSpace(capturedTurnID)
	if _, found := resumedTurnStatus(thread, capturedTurnID); !found {
		return false, fmt.Errorf("cannot verify captured Codex turn; refusing automatic restart continuation")
	}
	latest, found := latestResumedTurn(thread)
	if !found {
		return false, fmt.Errorf("cannot verify latest Codex turn; refusing automatic restart continuation")
	}
	if turnStatusCompleted(latest.Status) {
		return false, nil
	}
	if strings.TrimSpace(latest.ID) != capturedTurnID {
		return false, fmt.Errorf("a newer Codex turn supersedes the captured turn; refusing automatic restart continuation")
	}
	if normalizeTurnStatus(latest.Status) != "inprogress" && !turnStatusSettled(latest.Status) {
		return false, fmt.Errorf("cannot verify captured Codex turn status; refusing automatic restart continuation")
	}
	return true, nil
}

func resumedTurnStatus(thread resumedThread, turnID string) (string, bool) {
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return "", false
	}
	for i := len(thread.Turns) - 1; i >= 0; i-- {
		if strings.TrimSpace(thread.Turns[i].ID) == turnID {
			return strings.TrimSpace(thread.Turns[i].Status), true
		}
	}
	return "", false
}

func turnStatusCompleted(status string) bool {
	switch normalizeTurnStatus(status) {
	case "complete", "completed":
		return true
	default:
		return false
	}
}

func turnStatusSettled(status string) bool {
	switch normalizeTurnStatus(status) {
	case "complete", "completed", "interrupted", "failed", "aborted", "canceled", "cancelled":
		return true
	default:
		return false
	}
}

func (s *appServerSession) mergeReconnectTranscriptLocked(threadID string) {
	prior := s.reconnectTranscript
	expectedThreadID := strings.TrimSpace(s.reconnectThreadID)
	s.reconnectTranscript = nil
	s.reconnectThreadID = ""

	if len(prior) == 0 || expectedThreadID == "" || strings.TrimSpace(threadID) != expectedThreadID {
		return
	}

	preserved := reconnectTranscriptEntries(prior)
	if len(preserved) == 0 {
		return
	}

	s.entries = mergeReconnectTranscriptEntries(s.entries, preserved)
	s.entryIndex = make(map[string]int, len(s.entries))
	for i := range s.entries {
		if itemID := strings.TrimSpace(s.entries[i].ItemID); itemID != "" {
			s.entryIndex[itemID] = i
		}
	}
	s.invalidateTranscriptCacheLocked()
}

func reconnectTranscriptEntries(entries []TranscriptEntry) []transcriptEntry {
	if len(entries) == 0 {
		return nil
	}
	out := make([]transcriptEntry, 0, len(entries))
	for _, entry := range entries {
		if reconnectTranscriptOmissionMarker(entry) {
			continue
		}
		if strings.TrimSpace(entry.Text) == "" && entry.GeneratedImage == nil {
			continue
		}
		out = append(out, transcriptEntry{
			ItemID:         strings.TrimSpace(entry.ItemID),
			TurnID:         strings.TrimSpace(entry.TurnID),
			Kind:           entry.Kind,
			Text:           entry.Text,
			DisplayText:    entry.DisplayText,
			CommandText:    entry.CommandText,
			GeneratedImage: cloneGeneratedImageArtifact(entry.GeneratedImage),
		})
	}
	return out
}

func mergeReconnectTranscriptSnapshots(current, recovered []TranscriptEntry) []TranscriptEntry {
	if len(current) == 0 {
		return cloneTranscriptEntries(recovered)
	}
	if len(recovered) == 0 {
		return cloneTranscriptEntries(current)
	}
	merged := mergeReconnectTranscriptEntries(reconnectTranscriptEntries(current), reconnectTranscriptEntries(recovered))
	out := make([]TranscriptEntry, 0, len(merged))
	for _, entry := range merged {
		if strings.TrimSpace(entry.Text) == "" && entry.GeneratedImage == nil {
			continue
		}
		out = append(out, TranscriptEntry{
			ItemID:         entry.ItemID,
			TurnID:         entry.TurnID,
			Kind:           entry.Kind,
			Text:           entry.Text,
			DisplayText:    entry.DisplayText,
			CommandText:    entry.CommandText,
			GeneratedImage: cloneGeneratedImageArtifact(entry.GeneratedImage),
		})
	}
	return out
}

func reconnectTranscriptOmissionMarker(entry TranscriptEntry) bool {
	return entry.Kind == TranscriptSystem &&
		strings.Contains(strings.TrimSpace(entry.Text), "older transcript entries omitted from the embedded view")
}

func mergeReconnectTranscriptEntries(current, preserved []transcriptEntry) []transcriptEntry {
	if len(current) == 0 {
		return cloneInternalTranscriptEntries(preserved)
	}
	if len(preserved) == 0 {
		return current
	}

	byItemID := make(map[string][]int, len(current))
	byContent := make(map[string][]int, len(current))
	for i := range current {
		if itemID := strings.TrimSpace(current[i].ItemID); itemID != "" {
			byItemID[itemID] = append(byItemID[itemID], i)
		}
		if key := reconnectTranscriptContentKey(current[i]); key != "" {
			byContent[key] = append(byContent[key], i)
		}
	}

	out := make([]transcriptEntry, 0, len(current)+len(preserved))
	pending := make([]transcriptEntry, 0, 8)
	currentStart := 0
	lastMatch := -1
	for _, entry := range preserved {
		match := -1
		if itemID := strings.TrimSpace(entry.ItemID); itemID != "" {
			match = nextReconnectTranscriptMatch(byItemID[itemID], lastMatch)
		}
		if match < 0 {
			match = nextReconnectTranscriptMatch(byContent[reconnectTranscriptContentKey(entry)], lastMatch)
		}
		if match < 0 {
			pending = append(pending, cloneInternalTranscriptEntry(entry))
			continue
		}

		out = append(out, cloneInternalTranscriptEntries(current[currentStart:match])...)
		out = append(out, pending...)
		pending = pending[:0]
		out = append(out, mergeReconnectTranscriptEntry(current[match], entry))
		currentStart = match + 1
		lastMatch = match
	}
	out = append(out, cloneInternalTranscriptEntries(current[currentStart:])...)
	out = append(out, pending...)
	return out
}

func nextReconnectTranscriptMatch(indices []int, after int) int {
	for _, index := range indices {
		if index > after {
			return index
		}
	}
	return -1
}

func reconnectTranscriptContentKey(entry transcriptEntry) string {
	text := strings.TrimSpace(entry.Text)
	if text == "" {
		return ""
	}
	return string(entry.Kind) + "\x00" + text
}

func mergeReconnectTranscriptEntry(current, preserved transcriptEntry) transcriptEntry {
	out := cloneInternalTranscriptEntry(current)
	if reconnectTranscriptToolEntry(preserved.Kind) && reconnectTranscriptToolEntry(current.Kind) &&
		reconnectTranscriptToolDetailScore(preserved) > reconnectTranscriptToolDetailScore(current) {
		out.Kind = preserved.Kind
		out.Text = preserved.Text
		out.DisplayText = preserved.DisplayText
		out.CommandText = preserved.CommandText
	}
	if out.Kind == "" || out.Kind == TranscriptOther {
		out.Kind = preserved.Kind
	}
	currentText := strings.TrimSpace(out.Text)
	preservedText := strings.TrimSpace(preserved.Text)
	if currentText == "" || (preservedText != "" && strings.HasPrefix(preservedText, currentText)) {
		out.Text = preserved.Text
		if preserved.CommandText != "" {
			out.CommandText = preserved.CommandText
		}
		if strings.TrimSpace(preserved.DisplayText) != "" {
			out.DisplayText = preserved.DisplayText
		}
	} else if strings.TrimSpace(out.DisplayText) == "" {
		out.DisplayText = preserved.DisplayText
	}
	if out.GeneratedImage == nil || len(out.GeneratedImage.PreviewData) < generatedImagePreviewLen(preserved) {
		out.GeneratedImage = cloneGeneratedImageArtifact(preserved.GeneratedImage)
	}
	return out
}

func reconnectTranscriptToolEntry(kind TranscriptKind) bool {
	switch kind {
	case TranscriptCommand, TranscriptFileChange, TranscriptTool:
		return true
	default:
		return false
	}
}

func reconnectTranscriptToolDetailScore(entry transcriptEntry) int {
	score := len(strings.TrimSpace(entry.Text)) + len(strings.TrimSpace(entry.DisplayText))
	switch entry.Kind {
	case TranscriptCommand, TranscriptFileChange:
		score += maxExportedTranscriptEntryBytes
	}
	if entry.GeneratedImage != nil {
		score += maxExportedGeneratedImagePreviewBytes + len(entry.GeneratedImage.PreviewData)
	}
	return score
}

func generatedImagePreviewLen(entry transcriptEntry) int {
	if entry.GeneratedImage == nil {
		return 0
	}
	return len(entry.GeneratedImage.PreviewData)
}

func cloneInternalTranscriptEntries(entries []transcriptEntry) []transcriptEntry {
	if len(entries) == 0 {
		return nil
	}
	out := make([]transcriptEntry, len(entries))
	for i := range entries {
		out[i] = cloneInternalTranscriptEntry(entries[i])
	}
	return out
}

func cloneInternalTranscriptEntry(entry transcriptEntry) transcriptEntry {
	entry.GeneratedImage = cloneGeneratedImageArtifact(entry.GeneratedImage)
	return entry
}

func (s *appServerSession) mergeResumedThreadItemsLocked(thread resumedThread) string {
	if thread.ID != "" {
		s.threadID = thread.ID
	}
	if thread.HistorySummaryOnly && !s.historyInitialized {
		s.historySummaryOnly = true
		s.historyNextCursor = strings.TrimSpace(thread.HistoryNextCursor)
		s.historyHasMore = s.historyNextCursor != "" || thread.HistoryTruncated
		s.historyInitialized = true
	}
	s.syncHistorySummaryNoticeLocked()
	currentBrowserPageURL := s.currentBrowserPageURL
	browserHandoffPending := s.browserHandoffPending
	browserHandoffAt := s.browserHandoffAt
	browserHandoffMessage := s.browserHandoffMessage
	if !thread.HistorySummaryOnly {
		currentBrowserPageURL = ""
		browserHandoffPending = false
		browserHandoffAt = time.Time{}
		browserHandoffMessage = ""
	}
	for _, turn := range thread.Turns {
		turnActivityAt := unixSecondsTime(turn.CompletedAt)
		if turnActivityAt.IsZero() {
			turnActivityAt = unixSecondsTime(turn.StartedAt)
		}
		for _, item := range turn.Items {
			if strings.TrimSpace(decodeRawString(item["type"])) == "userMessage" {
				browserHandoffPending = false
				browserHandoffAt = time.Time{}
				browserHandoffMessage = ""
			}
			if isManagedBrowserAttentionToolCall(item) {
				browserHandoffPending = true
				browserHandoffAt = turnActivityAt
				browserHandoffMessage = managedBrowserAttentionMessage(item)
			}
			itemID := strings.TrimSpace(decodeRawString(item["id"]))
			s.recordCodexMCPToolUsageLocked(itemID, item)
			if call, ok := s.browserToolCallForItem(item); ok {
				if pageURL := extractPlaywrightPageURL(item["result"]); pageURL != "" {
					currentBrowserPageURL = pageURL
				} else if strings.EqualFold(strings.TrimSpace(call.ToolName), "browser_close") {
					currentBrowserPageURL = ""
				}
			}
			itemID, kind, text, image := s.renderThreadItemForTurn(turn.Status, item)
			s.mergeRenderedHistoryItemLocked(turn.ID, itemID, kind, text, image)
			s.setCommandTextLocked(itemID, item)
		}
		if turn.Status == "failed" && turn.Error != nil && strings.TrimSpace(turn.Error.diagnosticText()) != "" {
			s.appendErrorEntryLocked(turn.Error.diagnosticText())
		}
	}
	s.browserHandoffPending = browserHandoffPending
	s.browserHandoffMessage = browserHandoffMessage
	if browserHandoffPending && browserHandoffAt.IsZero() {
		browserHandoffAt = time.Now()
	}
	s.browserHandoffAt = browserHandoffAt
	s.refreshBrowserActivityLocked(time.Now())
	return currentBrowserPageURL
}

func readLines(r io.Reader, handle func([]byte)) error {
	reader := bufio.NewReader(r)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			line = bytes.TrimRight(line, "\r\n")
			if len(line) > 0 {
				handle(line)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func approvalPolicyForPreset(p codexcli.Preset) string {
	switch p {
	case codexcli.PresetApproveForMe, codexcli.PresetFullAuto, codexcli.PresetSafe:
		return "on-request"
	default:
		return "never"
	}
}

func sandboxModeForPreset(p codexcli.Preset) string {
	switch p {
	case codexcli.PresetApproveForMe, codexcli.PresetFullAuto:
		return "workspace-write"
	case codexcli.PresetSafe:
		return "read-only"
	default:
		return "danger-full-access"
	}
}

func decodeRawString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return ""
	}
	return value
}

func decodeRawInt(raw json.RawMessage) int {
	if len(raw) == 0 {
		return -1
	}
	var value int
	if err := json.Unmarshal(raw, &value); err != nil {
		return -1
	}
	return value
}

func idKey(raw json.RawMessage) string {
	return strings.TrimSpace(string(raw))
}

func decodeRequestID(value string) any {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	if value[0] == '"' {
		var raw string
		if err := json.Unmarshal([]byte(value), &raw); err == nil {
			return raw
		}
	}
	if n, err := strconv.ParseInt(value, 10, 64); err == nil {
		return n
	}
	return value
}

func normalizeRequestID(value any) string {
	switch v := value.(type) {
	case string:
		return strconv.Quote(v)
	case float64:
		return strconv.FormatInt(int64(v), 10)
	case int64:
		return strconv.FormatInt(v, 10)
	case int:
		return strconv.Itoa(v)
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(raw))
	}
}

func cloneApprovalRequest(req *ApprovalRequest) *ApprovalRequest {
	if req == nil {
		return nil
	}
	clone := *req
	return &clone
}

func cloneToolInputRequest(req *ToolInputRequest) *ToolInputRequest {
	if req == nil {
		return nil
	}
	clone := *req
	if req.ManualCommand != nil {
		manualCommand := *req.ManualCommand
		clone.ManualCommand = &manualCommand
	}
	if len(req.Questions) > 0 {
		clone.Questions = make([]ToolInputQuestion, len(req.Questions))
		copy(clone.Questions, req.Questions)
		for i := range req.Questions {
			if len(req.Questions[i].Options) > 0 {
				clone.Questions[i].Options = append([]ToolInputOption(nil), req.Questions[i].Options...)
			}
		}
	}
	return &clone
}

func cloneElicitationRequest(req *ElicitationRequest) *ElicitationRequest {
	if req == nil {
		return nil
	}
	clone := *req
	if len(req.RequestedSchema) > 0 {
		clone.RequestedSchema = append(json.RawMessage(nil), req.RequestedSchema...)
	}
	return &clone
}

func shortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

type activeTurnMismatch struct {
	ExpectedTurnID string
	FoundTurnID    string
}

func isActiveTurnMismatchError(err error) bool {
	return parseActiveTurnMismatchError(err) != nil
}

func isRecoverableSteerError(err error) bool {
	return isActiveTurnMismatchError(err) || isNoActiveTurnToSteerError(err)
}

func isBusyTurnLikelyStuckError(err error) bool {
	return errors.Is(err, errBusyTurnLikelyStuck)
}

func parseActiveTurnMismatchError(err error) *activeTurnMismatch {
	if err == nil {
		return nil
	}
	message := strings.TrimSpace(err.Error())
	const prefix = "expected active turn id "
	if !strings.HasPrefix(message, prefix) {
		return nil
	}
	rest := strings.TrimPrefix(message, prefix)
	expectedTurnID, remainder, ok := parseQuotedTurnID(rest)
	if !ok {
		return nil
	}
	const separator = " but found "
	if !strings.HasPrefix(remainder, separator) {
		return nil
	}
	foundTurnID, remainder, ok := parseQuotedTurnID(strings.TrimPrefix(remainder, separator))
	if !ok || strings.TrimSpace(remainder) != "" {
		return nil
	}
	return &activeTurnMismatch{
		ExpectedTurnID: expectedTurnID,
		FoundTurnID:    foundTurnID,
	}
}

func isNoActiveTurnToSteerError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(strings.TrimSpace(err.Error()))
	if message == "" {
		return false
	}
	return strings.Contains(message, "no active turn to steer")
}

func parseQuotedTurnID(value string) (string, string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "", false
	}
	quote := value[0]
	if quote != '`' && quote != '"' && quote != '\'' {
		return "", "", false
	}
	end := strings.IndexByte(value[1:], quote)
	if end < 0 {
		return "", "", false
	}
	end++
	return value[1:end], value[end+1:], true
}

func activeTurnIDFromThread(thread resumedThread) string {
	for i := len(thread.Turns) - 1; i >= 0; i-- {
		turn := thread.Turns[i]
		if strings.EqualFold(strings.TrimSpace(turn.Status), "inProgress") && strings.TrimSpace(turn.ID) != "" {
			return strings.TrimSpace(turn.ID)
		}
	}
	return ""
}

func latestResumedTurn(thread resumedThread) (resumedTurn, bool) {
	for i := len(thread.Turns) - 1; i >= 0; i-- {
		if strings.TrimSpace(thread.Turns[i].ID) != "" {
			return thread.Turns[i], true
		}
	}
	return resumedTurn{}, false
}

func effectiveThreadStatus(thread resumedThread) resumedThreadStatus {
	if latest, ok := latestResumedTurn(thread); ok && turnStatusSettled(latest.Status) {
		return resumedThreadStatus{Type: "idle"}
	}
	if activeTurnIDFromThread(thread) == "" {
		return resumedThreadStatus{Type: "idle"}
	}
	return thread.Status
}

func (s *appServerSession) waitForCompactionCompletion(ctx context.Context, threadID string) error {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return nil
	}

	for {
		thread, err := s.readThreadState(ctx, threadID)
		if err != nil {
			s.clearCompactionProgress()
			s.appendSystemError(err)
			return err
		}

		status := effectiveThreadStatus(thread)
		if strings.TrimSpace(thread.Status.Type) == "systemError" {
			status = thread.Status
		}

		s.mu.Lock()
		s.hydrateResumedThreadLocked(thread)
		s.syncThreadStatusLocked(threadID, status, true)
		s.mu.Unlock()
		s.notify()

		switch strings.TrimSpace(status.Type) {
		case "", "idle":
			return nil
		case "systemError":
			err := fmt.Errorf("codex reported a system error while compacting the conversation")
			s.clearCompactionProgress()
			s.appendSystemError(err)
			return err
		}

		select {
		case <-ctx.Done():
			err := ctx.Err()
			s.clearCompactionProgress()
			s.appendSystemError(err)
			return err
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (s *appServerSession) clearCompactionProgress() {
	s.mu.Lock()
	s.compacting = false
	s.contextCompactionActive = false
	if !s.busy {
		s.busySince = time.Time{}
	}
	s.mu.Unlock()
}

func threadHasRetainedHistory(thread resumedThread) bool {
	if activeTurnIDFromThread(thread) != "" {
		return true
	}
	for _, turn := range thread.Turns {
		if len(turn.Items) > 0 {
			return true
		}
	}
	return false
}

func isFreshThreadHistoryUnavailableError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(strings.TrimSpace(err.Error()))
	if strings.Contains(message, "list_turns is not supported yet") {
		return true
	}
	return strings.Contains(message, "not materialized yet") &&
		strings.Contains(message, "includeturns is unavailable before first user message")
}
