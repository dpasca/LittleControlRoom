package uisurface

import (
	"fmt"
	"strings"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/model"
)

const (
	engineerSessionEntryLimit             = 120
	engineerSessionConversationEntryLimit = 80
	engineerSessionTextRuneLimit          = 48000
	engineerSessionConversationRuneLimit  = 36000
	engineerSessionEntryRuneLimit         = 6000
	engineerSessionActivityEntryRuneLimit = 2400
)

type EngineerSessionItem struct {
	ModelStatus        string    `json:"model_status,omitempty"`
	ID                 string    `json:"id"`
	DisplayID          string    `json:"display_id"`
	ProjectPath        string    `json:"project_path"`
	ProjectName        string    `json:"project_name,omitempty"`
	Provider           string    `json:"provider"`
	ProviderLabel      string    `json:"provider_label"`
	Live               bool      `json:"live"`
	Status             Status    `json:"status"`
	Phase              string    `json:"phase,omitempty"`
	Summary            string    `json:"summary"`
	LastActivityAt     time.Time `json:"last_activity_at,omitempty"`
	LastActivityLabel  string    `json:"last_activity_label"`
	Model              string    `json:"model,omitempty"`
	ReasoningEffort    string    `json:"reasoning_effort,omitempty"`
	TranscriptRevision uint64    `json:"transcript_revision,omitempty"`
}

type EngineerSessionListSurface struct {
	ProjectPath string                `json:"project_path"`
	Sessions    []EngineerSessionItem `json:"sessions"`
}

type EngineerTranscriptEntry struct {
	ActivityLabel string `json:"activity_label,omitempty"`
	ItemID        string `json:"item_id,omitempty"`
	Kind          string `json:"kind"`
	Label         string `json:"label"`
	Text          string `json:"text"`
	Tone          Tone   `json:"tone"`
}

type EngineerSessionDetailSurface struct {
	Session      EngineerSessionItem       `json:"session"`
	Entries      []EngineerTranscriptEntry `json:"entries"`
	Instruments  []DetailFieldValue        `json:"instruments"`
	Input        EngineerSessionInput      `json:"input"`
	Truncated    bool                      `json:"truncated,omitempty"`
	EmptyMessage string                    `json:"empty_message,omitempty"`
}

type EngineerSessionInput struct {
	Enabled   bool   `json:"enabled"`
	Available bool   `json:"available"`
	Mode      string `json:"mode,omitempty"`
	Label     string `json:"label,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

func BuildEngineerSessionInput(snapshot codexapp.Snapshot, enabled bool) EngineerSessionInput {
	if !enabled {
		return EngineerSessionInput{Reason: "Session messages are disabled in Mobile settings."}
	}
	availability := codexapp.DescribeSessionInput(snapshot)
	input := EngineerSessionInput{
		Enabled:   true,
		Available: availability.Available,
		Mode:      string(availability.Mode),
		Reason:    availability.Reason,
	}
	switch availability.Mode {
	case codexapp.SessionInputSteer:
		input.Label = "Steer"
	case codexapp.SessionInputQueue:
		input.Label = "Queue"
	default:
		input.Label = "Send"
	}
	return input
}

func BuildLiveEngineerSession(snapshot codexapp.Snapshot, now time.Time) EngineerSessionItem {
	if now.IsZero() {
		now = time.Now()
	}
	source := sessionSourceForProvider(snapshot.Provider)
	rawID := strings.TrimSpace(snapshot.ThreadID)
	id := model.BuildCanonicalSessionID(source, rawID)
	if id == "" {
		id = "live"
	}
	lastActivity := snapshot.LastActivityAt
	if lastActivity.IsZero() {
		lastActivity = snapshot.BusySince
	}

	status := liveEngineerSessionStatus(snapshot)
	summary := liveEngineerSessionSummary(snapshot, now)
	if summary == "" {
		summary = status.Label
	}
	return EngineerSessionItem{
		ID:                 id,
		DisplayID:          shortSessionID(rawID),
		ProjectPath:        strings.TrimSpace(snapshot.ProjectPath),
		Provider:           string(source),
		ProviderLabel:      snapshot.Provider.Label(),
		Live:               true,
		Status:             status,
		Phase:              string(snapshot.Phase),
		Summary:            clipSessionText(summary, 240),
		LastActivityAt:     lastActivity,
		LastActivityLabel:  formatLastActivity(now, lastActivity),
		Model:              codexapp.ModelDisplayName(snapshot.Provider, snapshot.Model),
		ReasoningEffort:    strings.TrimSpace(snapshot.ReasoningEffort),
		TranscriptRevision: snapshot.TranscriptRevision,
	}
}

func BuildRecordedEngineerSession(evidence model.SessionEvidence, classification model.SessionClassification, now time.Time) EngineerSessionItem {
	if now.IsZero() {
		now = time.Now()
	}
	evidence = model.NormalizeSessionEvidenceIdentity(evidence)
	status := recordedEngineerSessionStatus(evidence, classification)
	summary := strings.TrimSpace(classification.Summary)
	if summary == "" {
		summary = recordedEngineerSessionSummary(evidence)
	}
	return EngineerSessionItem{
		ID:                evidence.SessionID,
		DisplayID:         shortSessionID(evidence.RawSessionID),
		ProjectPath:       strings.TrimSpace(evidence.ProjectPath),
		Provider:          string(evidence.Source),
		ProviderLabel:     sessionSourceLabel(evidence.Source),
		Status:            status,
		Phase:             "recorded",
		Summary:           clipSessionText(summary, 240),
		LastActivityAt:    evidence.LastEventAt,
		LastActivityLabel: formatLastActivity(now, evidence.LastEventAt),
	}
}

func BuildLiveEngineerSessionDetail(snapshot codexapp.Snapshot, now time.Time) EngineerSessionDetailSurface {
	if now.IsZero() {
		now = time.Now()
	}
	item := BuildLiveEngineerSession(snapshot, now)
	entries, truncated := liveEngineerTranscriptEntries(snapshot.Entries)
	instruments := []DetailFieldValue{
		FieldValue("Link", "Live from the TUI", TonePositive),
		FieldValue("Provider", item.ProviderLabel, ToneValue),
		FieldValue("Status", item.Status.Label, item.Status.Tone),
	}
	if phase := sessionPhaseLabel(snapshot.Phase); phase != "" {
		tone := sessionPhaseTone(snapshot.Phase)
		if _, _, backgroundOnly := snapshot.BackgroundWait(); backgroundOnly && snapshot.Phase == codexapp.SessionPhaseRunning {
			phase, tone = "Background tasks", ToneInfo
		}
		instruments = append(instruments, FieldValue("Phase", phase, tone))
	}
	if item.Model != "" {
		instruments = append(instruments, FieldValue("Model", item.Model, ToneValue))
	}
	if item.ReasoningEffort != "" {
		instruments = append(instruments, FieldValue("Reasoning", item.ReasoningEffort, ToneValue))
	}
	if permission := strings.TrimSpace(snapshot.PermissionLevel); permission != "" {
		instruments = append(instruments, FieldValue("Permission", permission, ToneWarning))
	}
	if threadID := strings.TrimSpace(snapshot.ThreadID); threadID != "" {
		instruments = append(instruments, FieldValue("Thread", threadID, ToneMuted))
	}
	if snapshot.Goal != nil && strings.TrimSpace(snapshot.Goal.Objective) != "" {
		instruments = append(instruments, FieldValue("Goal", clipSessionText(snapshot.Goal.Objective, 320), ToneInfo))
	}
	if parent, quiet := snapshot.ParentActivitySummary(now); parent != "" {
		tone := ToneValue
		if quiet {
			tone = ToneWarning
		}
		instruments = append(instruments, FieldValue("Parent", parent, tone))
	}
	if summary, warning := snapshot.MessageDeliverySummary(now); summary != "" {
		tone := ToneValue
		if warning {
			tone = ToneWarning
		}
		instruments = append(instruments, FieldValue("Message delivery", summary, tone))
	}
	for _, task := range snapshot.BackgroundTasks {
		status := strings.TrimSpace(task.Status)
		if status == "" {
			status = "unknown"
		}
		text := fmt.Sprintf("%s · reported %s · last update %s", task.ID, status, task.ReportedUpdateAge(now))
		if task.Description != "" {
			text += " · launch label: " + task.Description
		}
		instruments = append(instruments, FieldValue("Background task", clipSessionText(text, 640), ToneMuted))
	}
	if len(snapshot.BackgroundTasks) > 0 {
		instruments = append(instruments, FieldValue("Task evidence", "Progress and remote queue state unverified.", ToneMuted))
	}

	emptyMessage := ""
	if len(entries) == 0 {
		emptyMessage = "The live session is connected but has no transcript yet."
	}
	return EngineerSessionDetailSurface{
		Session:      item,
		Entries:      entries,
		Instruments:  instruments,
		Truncated:    truncated,
		EmptyMessage: emptyMessage,
	}
}

func BuildRecordedEngineerSessionDetail(evidence model.SessionEvidence, classification model.SessionClassification, excerpt model.SessionContextExcerpt, now time.Time) EngineerSessionDetailSurface {
	item := BuildRecordedEngineerSession(evidence, classification, now)
	entries := make([]EngineerTranscriptEntry, 0, len(excerpt.Turns))
	for _, turn := range excerpt.Turns {
		text := strings.TrimSpace(turn.Text)
		if text == "" {
			continue
		}
		kind := "agent"
		label := item.ProviderLabel
		tone := ToneInfo
		if strings.EqualFold(strings.TrimSpace(turn.Role), "user") {
			kind = "user"
			label = "You"
			tone = ToneWarning
		}
		entries = append(entries, EngineerTranscriptEntry{
			ItemID: fmt.Sprintf("turn-%d", turn.Index),
			Kind:   kind,
			Label:  label,
			Text:   clipSessionText(text, engineerSessionEntryRuneLimit),
			Tone:   tone,
		})
	}

	instruments := []DetailFieldValue{
		FieldValue("Link", "Recorded transcript", ToneMuted),
		FieldValue("Provider", item.ProviderLabel, ToneValue),
		FieldValue("Status", item.Status.Label, item.Status.Tone),
	}
	if item.LastActivityLabel != "Never" {
		instruments = append(instruments, FieldValue("Activity", item.LastActivityLabel, ToneValue))
	}
	if item.DisplayID != "" {
		instruments = append(instruments, FieldValue("Session", item.DisplayID, ToneMuted))
	}
	if format := strings.TrimSpace(evidence.Format); format != "" {
		instruments = append(instruments, FieldValue("Format", format, ToneMuted))
	}

	emptyMessage := ""
	if len(entries) == 0 {
		emptyMessage = "No readable transcript was found for this recorded session."
	}
	return EngineerSessionDetailSurface{
		Session:      item,
		Entries:      entries,
		Instruments:  instruments,
		Truncated:    excerpt.Truncated,
		EmptyMessage: emptyMessage,
	}
}

func liveEngineerSessionStatus(snapshot codexapp.Snapshot) Status {
	switch {
	case snapshot.PendingApproval != nil || snapshot.PendingToolInput != nil || snapshot.PendingElicitation != nil:
		return Status{Label: "Input needed", Tone: ToneWarning}
	case strings.TrimSpace(snapshot.LastError) != "":
		return Status{Label: "Error", Tone: ToneDanger}
	case snapshot.Closed || snapshot.Phase == codexapp.SessionPhaseClosed:
		return Status{Label: "Closed", Tone: ToneMuted}
	case snapshot.Phase == codexapp.SessionPhaseStalled:
		return Status{Label: "Stalled", Tone: ToneDanger}
	case snapshot.BusyExternal && snapshot.Busy:
		return Status{Label: "External work", Tone: ToneInfo}
	case snapshot.BusyExternal:
		return Status{Label: "Open externally", Tone: ToneInfo}
	case snapshot.Busy && snapshot.BackgroundWaitSummary() != "":
		return Status{Label: "Parent idle", Tone: ToneInfo}
	case snapshot.Busy:
		return Status{Label: "Working", Tone: TonePositive}
	case snapshot.Started:
		return Status{Label: "Ready", Tone: ToneInfo}
	default:
		return Status{Label: "Starting", Tone: ToneInfo}
	}
}

func recordedEngineerSessionStatus(evidence model.SessionEvidence, classification model.SessionClassification) Status {
	if evidence.ErrorCount > 0 {
		return Status{Label: "Errors", Tone: ToneDanger}
	}
	if evidence.LatestTurnStateKnown && !evidence.LatestTurnCompleted {
		return Status{Label: "In progress", Tone: TonePositive}
	}
	if classification.Status == model.ClassificationRunning || classification.Status == model.ClassificationPending {
		return Status{Label: "Assessing", Tone: ToneInfo}
	}
	switch classification.Category {
	case model.SessionCategoryBlocked:
		return Status{Label: "Blocked", Tone: ToneDanger}
	case model.SessionCategoryWaitingForUser:
		return Status{Label: "Waiting", Tone: ToneWarning}
	case model.SessionCategoryNeedsFollowUp:
		return Status{Label: "Follow-up", Tone: ToneWarning}
	case model.SessionCategoryInProgress:
		return Status{Label: "In progress", Tone: TonePositive}
	case model.SessionCategoryCompleted:
		return Status{Label: "Complete", Tone: ToneMuted}
	default:
		return Status{Label: "Recorded", Tone: ToneMuted}
	}
}

func recordedEngineerSessionSummary(evidence model.SessionEvidence) string {
	if evidence.LatestTurnStateKnown && !evidence.LatestTurnCompleted {
		return "The latest recorded turn is still in progress."
	}
	if evidence.LatestTurnCompleted {
		return "Recorded engineer exchange."
	}
	return "Recorded engineer session."
}

func liveEngineerSessionSummary(snapshot codexapp.Snapshot, now time.Time) string {
	if delivery, delayed := snapshot.MessageDeliverySummary(now); delayed {
		return delivery
	}
	if parent, quiet := snapshot.ParentActivitySummary(now); quiet {
		return parent
	}
	if failure := codexapp.StoppedSessionError(snapshot); failure != "" {
		return failure
	}
	if snapshot.Busy {
		if len(snapshot.Subagents) == 0 && snapshot.SubagentProgressError != "" {
			return snapshot.SubagentProgressError
		}
		// Completed children are receipts; only unfinished ones replace the
		// parent's own latest message.
		for _, child := range snapshot.Subagents {
			state := child.State(now)
			if state == "completed" {
				continue
			}
			progress := snapshot.SubagentActivitySummary(now) + " · " + child.Description
			if state == "active" && child.LatestAction != "" {
				progress += " — " + child.LatestAction
			}
			return progress
		}
		if wait := snapshot.BackgroundWaitSummary(); wait != "" {
			return wait
		}
	}
	for i := len(snapshot.Entries) - 1; i >= 0; i-- {
		entry := snapshot.Entries[i]
		if entry.Kind == codexapp.TranscriptReasoning {
			continue
		}
		text := strings.TrimSpace(entry.DisplayText)
		if text == "" {
			text = strings.TrimSpace(entry.Text)
		}
		if text != "" {
			return text
		}
	}
	return strings.TrimSpace(snapshot.Status)
}

type engineerTranscriptCandidate struct {
	index        int
	conversation bool
	entry        EngineerTranscriptEntry
}

func liveEngineerTranscriptEntries(entries []codexapp.TranscriptEntry) ([]EngineerTranscriptEntry, bool) {
	candidates := make([]engineerTranscriptCandidate, 0, len(entries))
	for index, entry := range entries {
		text := strings.TrimSpace(entry.DisplayText)
		if text == "" {
			text = strings.TrimSpace(entry.Text)
		}
		if text == "" && entry.GeneratedImage != nil {
			text = "Generated image"
		}
		if text == "" {
			continue
		}
		kind, label, tone := engineerTranscriptPresentation(entry.Kind)
		activityLabel := ""
		if entry.Kind == codexapp.TranscriptUser {
			activityLabel = entry.Activity.Label()
		}
		candidates = append(candidates, engineerTranscriptCandidate{
			index:        index,
			conversation: engineerTranscriptConversationKind(entry.Kind),
			entry: EngineerTranscriptEntry{
				ActivityLabel: activityLabel,
				ItemID:        strings.TrimSpace(entry.ItemID),
				Kind:          kind,
				Label:         label,
				Text:          text,
				Tone:          tone,
			},
		})
	}
	if len(candidates) == 0 {
		return nil, false
	}

	selected := make(map[int]EngineerTranscriptEntry, min(len(candidates), engineerSessionEntryLimit))
	usedRunes := 0
	clippedAny := false
	selectCandidate := func(candidate engineerTranscriptCandidate, runeBudget, entryRuneLimit int) bool {
		if len(selected) >= engineerSessionEntryLimit || runeBudget <= 0 {
			return false
		}
		remaining := engineerSessionTextRuneLimit - usedRunes
		entryLimit := min(entryRuneLimit, runeBudget, remaining)
		if entryLimit <= 0 {
			return false
		}
		clipped := clipSessionText(candidate.entry.Text, entryLimit)
		if clipped == "" {
			return false
		}
		if clipped != candidate.entry.Text {
			clippedAny = true
		}
		candidate.entry.Text = clipped
		selected[candidate.index] = candidate.entry
		usedRunes += len([]rune(clipped))
		return true
	}

	conversationRunes := 0
	conversationEntries := 0
	for i := len(candidates) - 1; i >= 0; i-- {
		candidate := candidates[i]
		if !candidate.conversation || conversationEntries >= engineerSessionConversationEntryLimit {
			continue
		}
		budget := engineerSessionConversationRuneLimit - conversationRunes
		before := usedRunes
		if selectCandidate(candidate, budget, engineerSessionEntryRuneLimit) {
			conversationRunes += usedRunes - before
			conversationEntries++
		}
	}

	for i := len(candidates) - 1; i >= 0; i-- {
		candidate := candidates[i]
		if candidate.conversation {
			continue
		}
		if _, ok := selected[candidate.index]; ok {
			continue
		}
		selectCandidate(candidate, engineerSessionTextRuneLimit-usedRunes, engineerSessionActivityEntryRuneLimit)
	}

	// If activity used less than its reserved share, spend the remaining payload
	// budget on older conversation entries instead of leaving useful history out.
	for i := len(candidates) - 1; i >= 0; i-- {
		candidate := candidates[i]
		if !candidate.conversation {
			continue
		}
		if _, ok := selected[candidate.index]; ok {
			continue
		}
		selectCandidate(candidate, engineerSessionTextRuneLimit-usedRunes, engineerSessionEntryRuneLimit)
	}

	out := make([]EngineerTranscriptEntry, 0, len(selected))
	for _, candidate := range candidates {
		if entry, ok := selected[candidate.index]; ok {
			out = append(out, entry)
		}
	}
	return out, clippedAny || len(out) < len(candidates)
}

func engineerTranscriptConversationKind(kind codexapp.TranscriptKind) bool {
	switch kind {
	case codexapp.TranscriptUser, codexapp.TranscriptAgent, codexapp.TranscriptPlan, codexapp.TranscriptError:
		return true
	default:
		return false
	}
}

func engineerTranscriptPresentation(kind codexapp.TranscriptKind) (string, string, Tone) {
	switch kind {
	case codexapp.TranscriptUser:
		return "user", "You", ToneWarning
	case codexapp.TranscriptAgent:
		return "agent", "Engineer", ToneInfo
	case codexapp.TranscriptTool:
		return "tool", "Tool activity", TonePositive
	case codexapp.TranscriptCommand:
		return "command", "Command", TonePositive
	case codexapp.TranscriptFileChange:
		return "file_change", "File change", TonePositive
	case codexapp.TranscriptPlan:
		return "plan", "Plan", ToneInfo
	case codexapp.TranscriptReasoning:
		return "reasoning", "Reasoning", ToneMuted
	case codexapp.TranscriptError:
		return "error", "Error", ToneDanger
	case codexapp.TranscriptSystem:
		return "system", "System", ToneMuted
	case codexapp.TranscriptStatus:
		return "status", "Status", ToneMuted
	default:
		return "other", "Activity", ToneMuted
	}
}

func sessionSourceForProvider(provider codexapp.Provider) model.SessionSource {
	switch provider.Normalized() {
	case codexapp.ProviderOpenCode:
		return model.SessionSourceOpenCode
	case codexapp.ProviderClaudeCode:
		return model.SessionSourceClaudeCode
	case codexapp.ProviderLCAgent:
		return model.SessionSourceLCAgent
	default:
		return model.SessionSourceCodex
	}
}

func sessionSourceLabel(source model.SessionSource) string {
	switch model.NormalizeSessionSource(source) {
	case model.SessionSourceOpenCode:
		return "OpenCode"
	case model.SessionSourceClaudeCode:
		return "Claude Code"
	case model.SessionSourceLCAgent:
		return "LCAgent"
	default:
		return "Codex"
	}
}

func sessionPhaseLabel(phase codexapp.SessionPhase) string {
	switch phase {
	case codexapp.SessionPhaseRunning:
		return "Running"
	case codexapp.SessionPhaseFinishing:
		return "Finishing"
	case codexapp.SessionPhaseReconciling:
		return "Reconciling"
	case codexapp.SessionPhaseStalled:
		return "Stalled"
	case codexapp.SessionPhaseExternal:
		return "External"
	case codexapp.SessionPhaseClosed:
		return "Closed"
	case codexapp.SessionPhaseIdle:
		return "Idle"
	default:
		return ""
	}
}

func sessionPhaseTone(phase codexapp.SessionPhase) Tone {
	switch phase {
	case codexapp.SessionPhaseStalled:
		return ToneDanger
	case codexapp.SessionPhaseRunning, codexapp.SessionPhaseFinishing, codexapp.SessionPhaseReconciling:
		return TonePositive
	case codexapp.SessionPhaseExternal:
		return ToneInfo
	default:
		return ToneMuted
	}
}

func shortSessionID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "Pending"
	}
	runes := []rune(id)
	if len(runes) <= 10 {
		return id
	}
	return string(runes[:10])
}

func clipSessionText(text string, limit int) string {
	text = strings.TrimSpace(text)
	if limit <= 0 || text == "" {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	marker := "..."
	if limit <= len(marker) {
		return string(runes[:limit])
	}
	return strings.TrimSpace(string(runes[:limit-len(marker)])) + marker
}
