package boss

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"lcroom/internal/bossrun"
	"lcroom/internal/codexskills"
	"lcroom/internal/codexstate"
	"lcroom/internal/config"
	"lcroom/internal/control"
	"lcroom/internal/helpmeta"
	"lcroom/internal/lcagent"
	"lcroom/internal/model"
)

const (
	bossActionAnswer                 = "answer"
	bossActionListProjects           = "list_projects"
	bossActionProjectDetail          = "project_detail"
	bossActionProjectScout           = "project_scout"
	bossActionSessionClassifications = "session_classifications"
	bossActionTodoReport             = "todo_report"
	bossActionAgentTaskReport        = "agent_task_report"
	bossActionReflectionReport       = "reflection_report"
	bossActionCurrentTUI             = "current_tui"
	bossActionAssessmentQueue        = "assessment_queue"
	bossActionProcessReport          = "process_report"
	bossActionSearchContext          = "search_context"
	bossActionSearchBossSessions     = "search_boss_sessions"
	bossActionContextCommand         = "context_command"
	bossActionSkillsInventory        = "skills_inventory"
	bossActionHelpReference          = "help_reference"
	bossActionGoalRunReport          = "goal_run_report"
	bossActionProposeControl         = "propose_control"
	bossActionProposeGoal            = "propose_goal"

	bossToolResultLimit = 8000
)

type bossAction struct {
	Kind                     string                         `json:"kind"`
	Answer                   string                         `json:"answer"`
	Target                   string                         `json:"target"`
	Query                    string                         `json:"query"`
	Command                  string                         `json:"command"`
	ProjectParentPath        string                         `json:"project_parent_path"`
	ProjectPath              string                         `json:"project_path"`
	ProjectName              string                         `json:"project_name"`
	SessionID                string                         `json:"session_id"`
	ControlCapability        string                         `json:"control_capability"`
	RequestID                string                         `json:"request_id"`
	TaskID                   string                         `json:"task_id"`
	StructuredResults        bool                           `json:"structured_results"`
	RepositoryWrite          bool                           `json:"repository_write"`
	TaskTitle                string                         `json:"task_title"`
	TaskKind                 string                         `json:"task_kind"`
	ParentTaskID             string                         `json:"parent_task_id"`
	TaskCloseStatus          string                         `json:"task_close_status"`
	TaskSummary              string                         `json:"task_summary"`
	ProjectArchiveAction     string                         `json:"project_archive_action"`
	ProjectCategoryName      string                         `json:"project_category_name"`
	TodoID                   int64                          `json:"todo_id"`
	TodoLabel                string                         `json:"todo_label"`
	TodoText                 string                         `json:"todo_text"`
	TodoEvidence             string                         `json:"todo_evidence"`
	SettingsChanges          []control.SettingsChange       `json:"settings_changes"`
	CommitMessage            string                         `json:"commit_message"`
	PushAfterCommit          bool                           `json:"push_after_commit"`
	EngineerModelSelection   control.EngineerModelSelection `json:"engineer_model_selection"`
	EngineerProvider         string                         `json:"engineer_provider"`
	SessionMode              string                         `json:"session_mode"`
	Prompt                   string                         `json:"prompt"`
	IntentExcerpt            string                         `json:"intent_excerpt"`
	PreservedMeaning         string                         `json:"preserved_meaning"`
	SuccessCondition         string                         `json:"success_condition"`
	Reveal                   bool                           `json:"reveal"`
	CloseSession             bool                           `json:"close_session"`
	Capabilities             []string                       `json:"capabilities"`
	Resources                []control.ResourceRef          `json:"resources"`
	GoalKind                 string                         `json:"goal_kind"`
	GoalTitle                string                         `json:"goal_title"`
	GoalObjective            string                         `json:"goal_objective"`
	GoalSuccessCriteria      string                         `json:"goal_success_criteria"`
	GoalPreview              string                         `json:"goal_preview"`
	GoalMaxRisk              string                         `json:"goal_max_risk"`
	GoalResources            []control.ResourceRef          `json:"goal_resources"`
	GoalKeepResources        []control.ResourceRef          `json:"goal_keep_resources"`
	GoalReviewResources      []control.ResourceRef          `json:"goal_review_resources"`
	GoalAllowedCapabilities  []string                       `json:"goal_allowed_capabilities"`
	GoalForbiddenSideEffects []string                       `json:"goal_forbidden_side_effects"`
	GoalPlanSteps            []bossrun.PlanStep             `json:"goal_plan_steps"`
	IncludeHistorical        bool                           `json:"include_historical"`
	Limit                    int                            `json:"limit"`
	Reason                   string                         `json:"reason"`
}

type bossToolResult struct {
	Name        string
	Text        string
	UserAnswer  string
	UserReceipt string
	Usage       model.LLMUsage
	Internal    bool
}

type bossStoreReader interface {
	ListProjects(ctx context.Context, includeHistorical bool) ([]model.ProjectSummary, error)
	GetProjectSummary(ctx context.Context, projectPath string, includeHistorical bool) (model.ProjectSummary, error)
	GetProjectDetail(ctx context.Context, path string, eventLimit int) (model.ProjectDetail, error)
	GetTodo(ctx context.Context, todoID int64) (model.TodoItem, error)
	ListSessionClassifications(ctx context.Context, projectPath, sessionID string) ([]model.SessionClassification, error)
	GetSessionClassificationCounts(ctx context.Context, inScopeOnly bool) (map[model.SessionClassificationStatus]int, error)
	SearchContext(ctx context.Context, req model.ContextSearchRequest) ([]model.ContextSearchResult, error)
	SampleProjectSessionContext(ctx context.Context, projectPath string, limit int) ([]model.SessionContextSample, error)
	GetSessionContextExcerpt(ctx context.Context, req model.SessionContextExcerptRequest) (model.SessionContextExcerpt, error)
}

type bossAgentTaskReader interface {
	GetAgentTask(ctx context.Context, id string) (model.AgentTask, error)
	ListAgentTasks(ctx context.Context, filter model.AgentTaskFilter) ([]model.AgentTask, error)
}

type bossCandidateExcerptReader interface {
	GetSessionContextExcerptFromCandidate(ctx context.Context, req model.SessionContextExcerptCandidateRequest) (model.SessionContextExcerpt, error)
}

type bossGoalRunReader interface {
	GetGoalRun(ctx context.Context, id string) (bossrun.GoalRecord, error)
	ListGoalRuns(ctx context.Context, limit int) ([]bossrun.GoalRecord, error)
}

type QueryExecutor struct {
	store              bossStoreReader
	bossSessions       []*bossSessionStore
	processReporter    processReportFunc
	nowFn              func() time.Time
	codexHome          string
	codexHomeFallbacks []string
	openCodeHome       string
	projectScout       projectScout
	dataDir            string
}

type projectScout interface {
	Scout(context.Context, lcagent.ScoutRequest) (lcagent.ScoutResult, error)
}

type ViewContext struct {
	Active                bool
	Embedded              bool
	Loading               bool
	AllProjectCount       int
	VisibleProjectCount   int
	ActiveTabProjectCount int
	ArchivedProjectCount  int
	FocusedPane           string
	SortMode              string
	Visibility            string
	Filter                string
	Status                string
	PrivacyMode           bool
	SystemNotices         []ViewSystemNotice
	EngineerActivities    []ViewEngineerActivity
	RuntimeContexts       []ViewRuntimeContext
}

type ViewSystemNotice struct {
	Code     string
	Severity string
	Summary  string
	Count    int
}

type ViewEngineerActivity struct {
	Kind        string
	TaskID      string
	ProjectPath string
	Title       string
	TodoID      int64
	TodoLabel   string
	TodoText    string
	Provider    model.SessionSource
	SessionID   string
	Status      string
	Summary     string
	Active      bool
	StartedAt   time.Time
	LastEventAt time.Time
}

type ViewRuntimeContext struct {
	ProjectPath    string
	ProjectName    string
	Command        string
	Status         string
	PrimaryURL     string
	AdditionalURLs []string
	Ports          []int
	Running        bool
	Private        bool
}

func newQueryExecutor(store bossStoreReader) *QueryExecutor {
	return newQueryExecutorWithBossSessions(store, nil)
}

func newQueryExecutorWithBossSessions(store bossStoreReader, bossSessions ...*bossSessionStore) *QueryExecutor {
	filteredSessions := make([]*bossSessionStore, 0, len(bossSessions))
	for _, sessions := range bossSessions {
		if sessions != nil {
			filteredSessions = append(filteredSessions, sessions)
		}
	}
	if store == nil && len(filteredSessions) == 0 {
		return nil
	}
	return &QueryExecutor{
		store:           store,
		bossSessions:    filteredSessions,
		processReporter: defaultProcessReporter,
		nowFn:           time.Now,
	}
}

func (e *QueryExecutor) Execute(ctx context.Context, action bossAction, snapshot StateSnapshot, view ViewContext) (bossToolResult, error) {
	if e == nil {
		return bossToolResult{}, errors.New("boss query tools are not connected to the project store")
	}
	kind := normalizeBossActionKind(action.Kind)
	if kind == bossActionSearchBossSessions {
		if view.PrivacyMode {
			return bossToolResult{}, fmt.Errorf("saved Chat history is unavailable in privacy mode because transcripts can contain private projects")
		}
		return e.searchBossSessions(ctx, action)
	}
	if kind == bossActionContextCommand {
		return e.contextCommand(ctx, action, view)
	}
	if kind == bossActionSkillsInventory {
		return e.skillsInventory(ctx, action)
	}
	if kind == bossActionHelpReference {
		return e.helpReference(action), nil
	}
	if kind == bossActionGoalRunReport {
		return e.goalRunReport(ctx, action)
	}
	if e.store == nil {
		return bossToolResult{}, errors.New("boss query tools are not connected to the project store")
	}
	switch kind {
	case bossActionListProjects:
		return e.listProjects(ctx, action, view)
	case bossActionReflectionReport:
		return e.reflectionReport(ctx, action, view)
	case bossActionProjectDetail:
		return e.projectDetail(ctx, action, view)
	case bossActionProjectScout:
		return e.projectScoutReport(ctx, action, view)
	case bossActionSessionClassifications:
		return e.sessionClassifications(ctx, action, view)
	case bossActionTodoReport:
		return e.todoReport(ctx, action, view)
	case bossActionAgentTaskReport:
		return e.agentTaskReport(ctx, action, snapshot, view)
	case bossActionCurrentTUI:
		return bossToolResult{Name: bossActionCurrentTUI, Text: e.currentTUI(snapshot, view)}, nil
	case bossActionAssessmentQueue:
		return e.assessmentQueue(ctx)
	case bossActionProcessReport:
		return e.processReport(ctx, action, view)
	case bossActionSearchContext:
		return e.searchContext(ctx, action, view)
	case bossActionGoalRunReport:
		return e.goalRunReport(ctx, action)
	default:
		return bossToolResult{}, fmt.Errorf("unknown boss action kind %q", strings.TrimSpace(action.Kind))
	}
}

func (e *QueryExecutor) skillsInventory(ctx context.Context, action bossAction) (bossToolResult, error) {
	inv, err := codexskills.LoadInventory(ctx, e.codexHome, e.now())
	if err != nil {
		return bossToolResult{}, err
	}
	return clippedToolResult(bossActionSkillsInventory, codexskills.FormatInventoryReport(inv, clampBossLimit(action.Limit, 20, 40))), nil
}

func (e *QueryExecutor) helpReference(action bossAction) bossToolResult {
	query := strings.TrimSpace(action.Query)
	if query == "" {
		query = strings.TrimSpace(action.Target)
	}
	limit := clampBossLimit(action.Limit, 8, 20)
	topics := helpReferenceTopics(query, limit)
	lines := []string{fmt.Sprintf("Little Control Room help reference: showing %d topics.", len(topics))}
	if query != "" {
		lines[0] = fmt.Sprintf("Little Control Room help reference for %q: showing %d topics.", query, len(topics))
	}
	if len(topics) == 0 {
		lines = append(lines, "No matching help topics found in the generated command/capability corpus.")
		return clippedToolResult(bossActionHelpReference, strings.Join(lines, "\n"))
	}
	for _, topic := range topics {
		lines = append(lines, "- "+formatHelpReferenceTopic(topic))
	}
	result := clippedToolResult(bossActionHelpReference, strings.Join(lines, "\n"))
	result.UserAnswer = formatHelpReferenceAnswer(topics)
	return result
}

func formatHelpReferenceAnswer(topics []helpmeta.Topic) string {
	if len(topics) == 0 {
		return ""
	}
	topic := topics[0]
	lines := make([]string, 0, 3)
	if summary := strings.TrimSpace(topic.Summary); summary != "" {
		lines = append(lines, summary)
	}
	if len(topic.Usage) > 0 {
		usage := make([]string, 0, len(topic.Usage))
		for _, value := range topic.Usage {
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			if strings.Contains(value, "`") {
				usage = append(usage, strconv.Quote(value))
			} else {
				usage = append(usage, "`"+value+"`")
			}
		}
		if len(usage) > 0 {
			lines = append(lines, "Use "+joinHelpReferenceUsage(usage)+".")
		}
	}
	if len(lines) == 0 && len(topic.ManualSteps) > 0 {
		lines = append(lines, strings.TrimSpace(topic.ManualSteps[0]))
	}
	return strings.Join(lines, "\n\n")
}

func joinHelpReferenceUsage(values []string) string {
	switch len(values) {
	case 0:
		return ""
	case 1:
		return values[0]
	case 2:
		return values[0] + " or " + values[1]
	default:
		return strings.Join(values[:len(values)-1], ", ") + ", or " + values[len(values)-1]
	}
}

func helpReferenceTopics(query string, limit int) []helpmeta.Topic {
	topics := helpmeta.Topics()
	query = strings.TrimSpace(query)
	if query == "" {
		if limit > len(topics) {
			limit = len(topics)
		}
		return topics[:limit]
	}
	type scoredTopic struct {
		topic helpmeta.Topic
		score int
	}
	terms := helpReferenceTerms(query)
	scored := make([]scoredTopic, 0, len(topics))
	for _, topic := range topics {
		score := helpReferenceScore(topic, terms)
		if score <= 0 {
			continue
		}
		scored = append(scored, scoredTopic{topic: topic, score: score})
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].topic.ID < scored[j].topic.ID
	})
	if limit > len(scored) {
		limit = len(scored)
	}
	out := make([]helpmeta.Topic, 0, limit)
	for i := 0; i < limit; i++ {
		out = append(out, scored[i].topic)
	}
	return out
}

func helpReferenceTerms(query string) []string {
	fields := strings.Fields(strings.ToLower(query))
	out := make([]string, 0, len(fields))
	seen := map[string]struct{}{}
	for _, field := range fields {
		field = strings.Trim(field, " \t\r\n.,:;!?()[]{}\"'`")
		if field == "" {
			continue
		}
		if _, ok := seen[field]; ok {
			continue
		}
		seen[field] = struct{}{}
		out = append(out, field)
	}
	return out
}

func helpReferenceScore(topic helpmeta.Topic, terms []string) int {
	if len(terms) == 0 {
		return 1
	}
	haystack := strings.ToLower(strings.Join(helpReferenceTopicText(topic), "\n"))
	score := 0
	for _, term := range terms {
		if term == "" {
			continue
		}
		if strings.Contains(strings.ToLower(topic.ID), term) {
			score += 8
		}
		if strings.Contains(strings.ToLower(topic.Title), term) {
			score += 6
		}
		if strings.Contains(haystack, term) {
			score += 3
		}
	}
	return score
}

func helpReferenceTopicText(topic helpmeta.Topic) []string {
	values := []string{
		topic.ID,
		string(topic.Kind),
		string(topic.Surface),
		topic.Title,
		topic.Summary,
	}
	values = append(values, topic.Usage...)
	values = append(values, topic.ManualSteps...)
	for _, capability := range topic.CanDoVia {
		values = append(values, string(capability))
	}
	values = append(values, topic.Related...)
	return values
}

func formatHelpReferenceTopic(topic helpmeta.Topic) string {
	parts := []string{
		fmt.Sprintf("%s [%s/%s]", topic.ID, topic.Surface, topic.Kind),
	}
	if title := strings.TrimSpace(topic.Title); title != "" {
		parts = append(parts, title)
	}
	if summary := strings.TrimSpace(topic.Summary); summary != "" {
		parts = append(parts, clipText(summary, 260))
	}
	if len(topic.Usage) > 0 {
		parts = append(parts, "usage: "+strings.Join(topic.Usage, ", "))
	}
	if len(topic.ManualSteps) > 0 {
		steps := append([]string(nil), topic.ManualSteps...)
		if len(steps) > 3 {
			steps = steps[:3]
		}
		for i := range steps {
			steps[i] = clipText(strings.TrimSpace(steps[i]), 180)
		}
		parts = append(parts, "manual_steps: "+strings.Join(steps, " -> "))
	}
	if len(topic.CanDoVia) > 0 {
		capabilities := make([]string, 0, len(topic.CanDoVia))
		for _, capability := range topic.CanDoVia {
			capabilities = append(capabilities, string(capability))
		}
		parts = append(parts, "can_do_via: "+strings.Join(capabilities, ", "))
	}
	if len(topic.Related) > 0 {
		parts = append(parts, "related: "+strings.Join(topic.Related, ", "))
	}
	return strings.Join(parts, " | ")
}

func (e *QueryExecutor) goalRunReport(ctx context.Context, action bossAction) (bossToolResult, error) {
	reader, ok := e.store.(bossGoalRunReader)
	if !ok {
		return clippedToolResult(bossActionGoalRunReport, "Goal run storage is not connected."), nil
	}
	if id := strings.TrimSpace(action.Query); id != "" {
		record, err := reader.GetGoalRun(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return clippedToolResult(bossActionGoalRunReport, "No LCR goal run found for id: "+id), nil
		}
		if err != nil {
			return bossToolResult{}, err
		}
		return clippedToolResult(bossActionGoalRunReport, formatGoalRunDetail(record)), nil
	}
	records, err := reader.ListGoalRuns(ctx, clampBossLimit(action.Limit, 8, 20))
	if err != nil {
		return bossToolResult{}, err
	}
	if len(records) == 0 {
		return clippedToolResult(bossActionGoalRunReport, "No LCR goal runs have been recorded yet."), nil
	}
	lines := []string{fmt.Sprintf("Recent LCR goal runs: %d", len(records))}
	for i, record := range records {
		run := record.Proposal.Run
		updated := ""
		if !record.UpdatedAt.IsZero() {
			updated = " updated " + formatBossTimestamp(record.UpdatedAt)
		}
		lines = append(lines, fmt.Sprintf("%d. %s (%s/%s)%s", i+1, firstNonEmpty(run.Title, run.ID), run.ID, run.Status, updated))
		if objective := strings.TrimSpace(run.Objective); objective != "" {
			lines = append(lines, "   objective: "+clipText(objective, 220))
		}
		if summary := strings.TrimSpace(record.Result.Summary); summary != "" {
			lines = append(lines, "   result: "+clipText(summary, 260))
		}
		if record.Error != "" {
			lines = append(lines, "   error: "+clipText(record.Error, 220))
		}
		if len(record.Trace) > 0 {
			lines = append(lines, fmt.Sprintf("   trace entries: %d", len(record.Trace)))
		}
	}
	return clippedToolResult(bossActionGoalRunReport, strings.Join(lines, "\n")), nil
}

func formatGoalRunDetail(record bossrun.GoalRecord) string {
	run := record.Proposal.Run
	lines := []string{
		fmt.Sprintf("LCR goal run: %s", firstNonEmpty(run.Title, run.ID)),
		fmt.Sprintf("id: %s", run.ID),
		fmt.Sprintf("kind/status: %s/%s", run.Kind, run.Status),
	}
	if !record.CreatedAt.IsZero() {
		lines = append(lines, "created: "+formatBossTimestamp(record.CreatedAt))
	}
	if !record.UpdatedAt.IsZero() {
		lines = append(lines, "updated: "+formatBossTimestamp(record.UpdatedAt))
	}
	if !record.CompletedAt.IsZero() {
		lines = append(lines, "completed: "+formatBossTimestamp(record.CompletedAt))
	}
	if objective := strings.TrimSpace(run.Objective); objective != "" {
		lines = append(lines, "objective: "+clipText(objective, 500))
	}
	if success := strings.TrimSpace(run.SuccessCriteria); success != "" {
		lines = append(lines, "success criteria: "+clipText(success, 500))
	}
	if summary := strings.TrimSpace(record.Result.Summary); summary != "" {
		lines = append(lines, "result: "+clipText(summary, 500))
	}
	if record.Result.Kind == bossrun.GoalKindLCAgentTask || run.Kind == bossrun.GoalKindLCAgentTask {
		lines = appendGoalRunLCAgentDetail(lines, record.Result)
	}
	if record.Error != "" {
		lines = append(lines, "error: "+clipText(record.Error, 500))
	}
	if len(record.Trace) > 0 {
		lines = append(lines, fmt.Sprintf("trace entries: %d", len(record.Trace)))
		for i, entry := range record.Trace {
			if i >= 12 {
				lines = append(lines, fmt.Sprintf("- ... %d more", len(record.Trace)-i))
				break
			}
			label := firstNonEmpty(strings.TrimSpace(entry.StepID), strings.TrimSpace(string(entry.Capability)), "step")
			detail := strings.TrimSpace(entry.Summary)
			if entry.ResourceID != "" {
				label += " " + entry.ResourceID
			}
			if entry.Status != "" {
				label += " [" + entry.Status + "]"
			}
			if detail != "" {
				label += ": " + clipText(detail, 240)
			}
			lines = append(lines, "- "+label)
		}
	}
	return strings.Join(lines, "\n")
}

func appendGoalRunLCAgentDetail(lines []string, result bossrun.GoalResult) []string {
	if sessionID := strings.TrimSpace(result.LCAgentSessionID); sessionID != "" {
		lines = append(lines, "lcagent session: "+sessionID)
	}
	if sourceID := strings.TrimSpace(result.LCAgentContinuationSourceID); sourceID != "" {
		source := sourceID
		if sourcePath := strings.TrimSpace(result.LCAgentContinuationSource); sourcePath != "" {
			source += " (" + sourcePath + ")"
		}
		lines = append(lines, "lcagent continued from: "+clipText(source, 500))
	}
	if status := strings.TrimSpace(result.LCAgentVerificationStatus); status != "" {
		lines = append(lines, "lcagent verification: "+status)
	}
	if len(result.LCAgentFilesChanged) > 0 {
		lines = append(lines, "lcagent files: "+clipText(strings.Join(result.LCAgentFilesChanged, ", "), 500))
	}
	if len(result.LCAgentVerification) > 0 {
		lines = append(lines, "lcagent checks: "+clipText(strings.Join(result.LCAgentVerification, "; "), 500))
	}
	if len(result.LCAgentActualChecks) > 0 {
		lines = append(lines, "lcagent actual checks: "+clipText(strings.Join(result.LCAgentActualChecks, "; "), 500))
	}
	if result.LCAgentPermissionDenials > 0 {
		lines = append(lines, fmt.Sprintf("lcagent denials: %d", result.LCAgentPermissionDenials))
	}
	if result.LCAgentPatchFeedback > 0 {
		lines = append(lines, fmt.Sprintf("lcagent patch feedback: %d", result.LCAgentPatchFeedback))
	}
	if result.LCAgentVerificationFeedback > 0 {
		lines = append(lines, fmt.Sprintf("lcagent verification feedback: %d", result.LCAgentVerificationFeedback))
	}
	if len(result.LCAgentPatchSummaries) > 0 {
		lines = append(lines, "lcagent patch summary: "+clipText(strings.Join(result.LCAgentPatchSummaries, " | "), 500))
	}
	if usage := strings.TrimSpace(result.LCAgentTokenUsage); usage != "" {
		lines = append(lines, "lcagent usage: "+usage)
	}
	if quality := strings.TrimSpace(result.LCAgentTraceQuality); quality != "" {
		lines = append(lines, "lcagent trace quality: "+clipText(quality, 500))
	}
	if summary := strings.TrimSpace(result.LCAgentSummary); summary != "" {
		lines = append(lines, "lcagent final: "+clipText(summary, 500))
	}
	return lines
}

func (e *QueryExecutor) searchBossSessions(ctx context.Context, action bossAction) (bossToolResult, error) {
	if e == nil || len(e.bossSessions) == 0 {
		return clippedToolResult(bossActionSearchBossSessions, `<boss_session_search matches="0"><note>Chat session search is not connected.</note></boss_session_search>`), nil
	}
	query := strings.TrimSpace(action.Query)
	if query == "" {
		query = strings.TrimSpace(action.Target)
	}
	if query == "" {
		return clippedToolResult(bossActionSearchBossSessions, `<boss_session_search matches="0"><note>Chat session search needs a non-empty query.</note></boss_session_search>`), nil
	}
	results, err := e.searchChatSessions(ctx, query, clampBossLimit(action.Limit, 6, 16))
	if err != nil {
		return bossToolResult{}, err
	}
	// Search count and per-message previews are already bounded. Clipping the
	// serialized XML can sever source references and hide truncation markers.
	return bossToolResult{Name: bossActionSearchBossSessions, Text: formatBossSessionSearchXML(query, results, e.now())}, nil
}

func (e *QueryExecutor) listProjects(ctx context.Context, action bossAction, view ViewContext) (bossToolResult, error) {
	projects, err := e.store.ListProjects(ctx, action.IncludeHistorical)
	if err != nil {
		return bossToolResult{}, err
	}
	projects = filterProjectSummariesForBossPrivacy(projects, view)
	limit := clampBossLimit(action.Limit, 12, 40)
	now := e.now()
	lines := []string{fmt.Sprintf("Project list: showing %d of %d projects.", minInt(limit, len(projects)), len(projects))}
	if reflectionLines, err := e.projectReflectionLines(ctx, view); err == nil && len(reflectionLines) > 0 {
		lines = append(lines, reflectionLines...)
	}
	if action.IncludeHistorical {
		lines[0] += " Historical/out-of-scope projects are included."
	}
	for i, project := range projects {
		if i >= limit {
			break
		}
		brief := projectBriefFromSummary(project)
		lines = append(lines, fmt.Sprintf("%d. %s", i+1, operationalProjectLine(brief, now)))
		if metadata := projectReferenceMetadata(brief, now); metadata != "" {
			lines = append(lines, "   reference metadata: "+metadata)
		}
	}
	if len(projects) == 0 {
		lines = append(lines, "No projects matched the current store query.")
	}
	return clippedToolResult(bossActionListProjects, strings.Join(lines, "\n")), nil
}

func (e *QueryExecutor) reflectionReport(ctx context.Context, action bossAction, view ViewContext) (bossToolResult, error) {
	lines, err := e.projectReflectionLines(ctx, view)
	if err != nil {
		return bossToolResult{}, err
	}
	if len(lines) == 0 {
		lines = []string{"Reflection report: no projects matched the current store query."}
	}
	return clippedToolResult(bossActionReflectionReport, strings.Join(lines, "\n")), nil
}

func (e *QueryExecutor) projectReflectionLines(ctx context.Context, view ViewContext) ([]string, error) {
	projects, err := e.store.ListProjects(ctx, true)
	if err != nil {
		return nil, err
	}
	projects = filterProjectSummariesForBossPrivacy(projects, view)
	inventory := buildProjectInventory(projects)
	lines := []string{
		"Reflection report:",
		"Project inventory facets:",
		"- " + formatProjectInventoryHeadline(inventory),
		"- dashboard_bucket: " + formatNamedCounts(inventory.DashboardBuckets, []string{projectDashboardBucketActive, projectDashboardBucketArchived}),
		"- active_tab_status: " + formatNamedCounts(inventory.ActiveTabStatuses, []string{string(model.StatusActive), string(model.StatusPossiblyStuck), string(model.StatusIdle)}),
		"- kind: " + formatNamedCounts(inventory.Kinds, []string{string(model.ProjectKindProject), string(model.ProjectKindScratchTask), string(model.ProjectKindAgentTask)}),
		"- scope: " + formatNamedCounts(inventory.Scopes, []string{projectScopeInScope, projectScopeOutOfScope}),
		"- archive_state: " + formatNamedCounts(inventory.ArchiveStates, []string{projectArchiveExplicit, projectArchiveNotArchived}),
		"- active_tab_repo_health: " + formatNamedCounts(inventory.ActiveTabRepoHealth, []string{projectRepoHealthDirty, projectRepoHealthConflict}),
		`- Count semantics: dashboard_bucket is the dashboard tab split; active_tab_status is operational state inside the Active tab only.`,
	}
	coverageLines := e.reflectionCoverageLines(ctx, view)
	if len(coverageLines) > 0 {
		lines = append(lines, "Data coverage:")
		lines = append(lines, coverageLines...)
	}
	if view.PrivacyMode {
		lines = append(lines, "- Privacy mode is enabled; counts omit private projects.")
	}
	return lines, nil
}

func (e *QueryExecutor) reflectionCoverageLines(ctx context.Context, view ViewContext) []string {
	var lines []string
	if counts, err := e.store.GetSessionClassificationCounts(ctx, true); err == nil {
		lines = append(lines, "- session_assessments: "+formatNamedCounts(map[string]int{
			string(model.ClassificationPending):   counts[model.ClassificationPending],
			string(model.ClassificationRunning):   counts[model.ClassificationRunning],
			string(model.ClassificationFailed):    counts[model.ClassificationFailed],
			string(model.ClassificationCompleted): counts[model.ClassificationCompleted],
		}, []string{
			string(model.ClassificationPending),
			string(model.ClassificationRunning),
			string(model.ClassificationFailed),
			string(model.ClassificationCompleted),
		}))
	}
	taskReader, ok := e.store.(bossAgentTaskReader)
	if !ok {
		return lines
	}
	tasks, err := taskReader.ListAgentTasks(ctx, model.AgentTaskFilter{IncludeArchived: true})
	if err != nil {
		return lines
	}
	if view.PrivacyMode {
		tasks = filterAgentTasksForBossPrivacy(tasks)
	}
	taskCounts := map[string]int{
		string(model.AgentTaskStatusActive):    0,
		string(model.AgentTaskStatusWaiting):   0,
		string(model.AgentTaskStatusCompleted): 0,
		string(model.AgentTaskStatusArchived):  0,
	}
	for _, task := range tasks {
		status := string(model.NormalizeAgentTaskStatus(task.Status))
		if status == "" {
			status = string(model.AgentTaskStatusActive)
		}
		taskCounts[status]++
	}
	lines = append(lines, "- delegated_agent_tasks: "+formatNamedCounts(taskCounts, []string{
		string(model.AgentTaskStatusActive),
		string(model.AgentTaskStatusWaiting),
		string(model.AgentTaskStatusCompleted),
		string(model.AgentTaskStatusArchived),
	}))
	return lines
}

func formatNamedCounts(counts map[string]int, preferredOrder []string) string {
	if len(counts) == 0 && len(preferredOrder) == 0 {
		return "none"
	}
	seen := map[string]bool{}
	parts := make([]string, 0, len(counts))
	for _, key := range preferredOrder {
		seen[key] = true
		parts = append(parts, fmt.Sprintf("%s=%d", key, counts[key]))
	}
	var rest []string
	for key := range counts {
		if seen[key] {
			continue
		}
		rest = append(rest, key)
	}
	sort.Strings(rest)
	for _, key := range rest {
		parts = append(parts, fmt.Sprintf("%s=%d", key, counts[key]))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

func filterProjectSummariesForBossPrivacy(projects []model.ProjectSummary, view ViewContext) []model.ProjectSummary {
	if !view.PrivacyMode {
		return projects
	}
	return filterProjectSummariesByPrivacy(projects)
}

func (e *QueryExecutor) projectDetail(ctx context.Context, action bossAction, view ViewContext) (bossToolResult, error) {
	path, _, err := e.resolveProjectPath(ctx, action, view)
	if err != nil {
		return bossToolResult{}, err
	}
	detail, err := e.store.GetProjectDetail(ctx, path, clampBossLimit(action.Limit, 8, 30))
	if errors.Is(err, sql.ErrNoRows) {
		return clippedToolResult(bossActionProjectDetail, "Project detail not found for path: "+path), nil
	}
	if err != nil {
		return bossToolResult{}, err
	}

	now := e.now()
	brief := projectBriefFromSummary(detail.Summary)
	if len(detail.Reasons) > 0 {
		brief.Reasons = append([]model.AttentionReason(nil), detail.Reasons...)
	}
	lines := []string{"Project detail:"}
	if samples, err := e.store.SampleProjectSessionContext(ctx, path, 1); err == nil && len(samples) > 0 {
		lines = append(lines, "Live engineer work context:")
		for _, sample := range samples {
			line := fmt.Sprintf("- %s %s", sample.Source, sample.ExternalID())
			if !sample.UpdatedAt.IsZero() {
				line += ", sampled artifact updated " + relativeAge(now, sample.UpdatedAt)
			}
			if sample.LatestTurnStateKnown && !sample.LatestTurnCompleted {
				line += ", latest turn open"
			} else if sample.ArtifactUpdatedAfterScan {
				line += ", artifact moved since last scan"
			}
			lines = append(lines, line)
			for _, excerptLine := range liveSessionSampleLines(sample.Text) {
				lines = append(lines, "  "+clipText(engineerRoleLine(excerptLine), 360))
			}
		}
	}
	lines = append(lines, "Operational snapshot:", "- "+operationalProjectSubstanceLine(brief, now))
	if detail.LatestSessionClassification != nil {
		c := detail.LatestSessionClassification
		lines = append(lines, "Assessment evidence:")
		if c.Summary != "" {
			lines = append(lines, "- "+clipText(c.Summary, 260))
		}
		if c.LastError != "" {
			lines = append(lines, "- last error: "+clipText(c.LastError, 260))
		}
		lines = append(lines, fmt.Sprintf("- reference metadata: status=%s category=%s confidence=%.2f", c.Status, c.Category, c.Confidence))
	}
	if len(detail.Reasons) > 0 {
		lines = append(lines, "Attention reasons:")
		for _, reason := range detail.Reasons {
			if text := strings.TrimSpace(reason.Text); text != "" {
				lines = append(lines, fmt.Sprintf("- %s (weight %d)", clipText(text, 220), reason.Weight))
			}
		}
	}
	if familyLines, err := e.worktreeFamilyActivity(ctx, detail.Summary, action.IncludeHistorical, view, now, 4); err == nil && len(familyLines) > 0 {
		lines = append(lines, "Worktree family activity:")
		lines = append(lines, familyLines...)
	}
	openTodos := openTodosOnly(detail.Todos)
	if len(openTodos) > 0 {
		lines = append(lines, fmt.Sprintf("Open TODOs (%d):", len(openTodos)))
		for i, item := range openTodos {
			if i >= clampBossLimit(action.Limit, 8, 20) {
				break
			}
			lines = append(lines, fmt.Sprintf("- #%d %s", item.ID, clipText(item.Text, 240)))
		}
	}
	reference := "name=" + brief.Name
	if metadata := projectReferenceMetadata(brief, now); metadata != "" {
		reference += "; " + metadata
	}
	lines = append(lines,
		"Reference metadata (use only for disambiguation/blockers):",
		"- "+reference,
	)
	if len(detail.Sessions) > 0 {
		lines = append(lines, "Recent sessions:")
		for i, session := range detail.Sessions {
			if i >= 6 {
				break
			}
			line := fmt.Sprintf("- %s %s, last event %s", session.Source, session.ExternalID(), relativeAge(now, session.LastEventAt))
			if session.LatestTurnStateKnown {
				if session.LatestTurnCompleted {
					line += ", latest turn completed"
				} else {
					line += ", latest turn may still be open"
				}
			}
			lines = append(lines, line)
		}
	}
	if len(detail.RecentEvents) > 0 {
		lines = append(lines, "Recent events:")
		for i, event := range detail.RecentEvents {
			if i >= 6 {
				break
			}
			lines = append(lines, fmt.Sprintf("- %s %s: %s", relativeAge(now, event.At), event.Type, clipText(event.Payload, 220)))
		}
	}
	return clippedToolResult(bossActionProjectDetail, strings.Join(lines, "\n")), nil
}

func (e *QueryExecutor) worktreeFamilyActivity(ctx context.Context, project model.ProjectSummary, includeHistorical bool, view ViewContext, now time.Time, limit int) ([]string, error) {
	if e == nil || e.store == nil {
		return nil, nil
	}
	rootPath := projectWorktreeRootPath(project)
	if rootPath == "" {
		return nil, nil
	}
	projects, err := e.store.ListProjects(ctx, includeHistorical)
	if err != nil {
		return nil, err
	}
	projects = filterProjectSummariesForBossPrivacy(projects, view)
	selectedPath := filepath.Clean(strings.TrimSpace(project.Path))
	family := make([]model.ProjectSummary, 0, len(projects))
	for _, candidate := range projects {
		if filepath.Clean(strings.TrimSpace(candidate.Path)) == selectedPath {
			continue
		}
		if projectWorktreeRootPath(candidate) == rootPath {
			family = append(family, candidate)
		}
	}
	if len(family) == 0 {
		return nil, nil
	}
	sort.SliceStable(family, func(i, j int) bool {
		left := family[i]
		right := family[j]
		switch {
		case left.LastActivity.IsZero() != right.LastActivity.IsZero():
			return !left.LastActivity.IsZero()
		case !left.LastActivity.Equal(right.LastActivity):
			return left.LastActivity.After(right.LastActivity)
		default:
			return displayProjectName(left) < displayProjectName(right)
		}
	})
	limit = clampBossLimit(limit, 3, 8)
	lines := make([]string, 0, minInt(limit, len(family))*2)
	for i, member := range family {
		if i >= limit {
			break
		}
		brief := projectBriefFromSummary(member)
		label := "worktree"
		switch member.WorktreeKind {
		case model.WorktreeKindMain:
			label = "root"
		case model.WorktreeKindLinked:
			label = "linked"
		}
		lines = append(lines, "- "+label+": "+operationalProjectLine(brief, now))
		if metadata := projectReferenceMetadata(brief, now); metadata != "" {
			lines = append(lines, "  reference metadata: "+metadata)
		}
	}
	return lines, nil
}

func projectWorktreeRootPath(project model.ProjectSummary) string {
	rootPath := strings.TrimSpace(project.WorktreeRootPath)
	if rootPath == "" {
		rootPath = strings.TrimSpace(project.Path)
	}
	if rootPath == "" {
		return ""
	}
	return filepath.Clean(rootPath)
}

func liveSessionSampleLines(text string) []string {
	rawLines := strings.Split(strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")), "\n")
	lines := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func (e *QueryExecutor) sessionClassifications(ctx context.Context, action bossAction, view ViewContext) (bossToolResult, error) {
	path := strings.TrimSpace(action.ProjectPath)
	note := ""
	if (path == "" && strings.TrimSpace(action.ProjectName) != "") || strings.EqualFold(strings.TrimSpace(action.Target), "selected") {
		resolved, resolvedNote, err := e.resolveProjectPath(ctx, action, view)
		if err != nil {
			return bossToolResult{}, err
		}
		path = resolved
		note = resolvedNote
	}
	items, err := e.store.ListSessionClassifications(ctx, path, strings.TrimSpace(action.SessionID))
	if err != nil {
		return bossToolResult{}, err
	}
	if view.PrivacyMode && path == "" {
		privatePaths, err := e.privateProjectPaths(ctx, action.IncludeHistorical, view)
		if err != nil {
			return bossToolResult{}, err
		}
		items = filterSessionClassificationsForBossPrivacy(items, privatePaths)
	}
	limit := clampBossLimit(action.Limit, 10, 40)
	lines := []string{fmt.Sprintf("Session assessments: showing %d of %d.", minInt(limit, len(items)), len(items))}
	if path != "" {
		lines[0] += " Project path: " + path + "."
	}
	if note != "" {
		lines = append(lines, "Target note: "+note)
	}
	for i, item := range items {
		if i >= limit {
			break
		}
		line := fmt.Sprintf("- %s | project: %s | status: %s", item.ExternalID(), item.ProjectPath, item.Status)
		if item.Category != "" {
			line += " | category: " + string(item.Category)
		}
		if item.Stage != "" {
			line += " | stage: " + string(item.Stage)
		}
		if item.Summary != "" {
			line += " | " + clipText(item.Summary, 180)
		}
		if item.LastError != "" {
			line += " | error: " + clipText(item.LastError, 180)
		}
		lines = append(lines, line)
	}
	if len(items) == 0 {
		lines = append(lines, "No session assessments matched this query.")
	}
	return clippedToolResult(bossActionSessionClassifications, strings.Join(lines, "\n")), nil
}

func (e *QueryExecutor) todoReport(ctx context.Context, action bossAction, view ViewContext) (bossToolResult, error) {
	if action.TodoID > 0 {
		return e.todoReportByID(ctx, action.TodoID, view)
	}
	projects, err := e.store.ListProjects(ctx, action.IncludeHistorical)
	if err != nil {
		return bossToolResult{}, err
	}
	projects = filterProjectSummariesForBossPrivacy(projects, view)
	limit := clampBossLimit(action.Limit, 8, 20)
	lines := []string{"TODO report (project TODOs, not delegated agent tasks):"}
	shown := 0
	for _, project := range projects {
		if project.OpenTODOCount <= 0 {
			continue
		}
		lines = append(lines, fmt.Sprintf("- %s | path: %s | %d open TODOs | attention %d", displayProjectName(project), project.Path, project.OpenTODOCount, project.AttentionScore))
		shown++
		if shown >= limit {
			break
		}
	}
	if shown == 0 {
		lines = append(lines, "No open project TODOs found in the visible project set.")
	}

	hasTarget := strings.TrimSpace(action.ProjectPath) != "" ||
		strings.TrimSpace(action.ProjectName) != "" ||
		strings.EqualFold(strings.TrimSpace(action.Target), "selected")
	path, note, err := e.resolveProjectPath(ctx, action, view)
	if err == nil && path != "" {
		detail, detailErr := e.store.GetProjectDetail(ctx, path, 0)
		if detailErr == nil {
			openTodos := openTodosOnly(detail.Todos)
			lines = append(lines, "", fmt.Sprintf("Selected/target project TODOs: %s (%s)", displayProjectName(detail.Summary), path))
			if note != "" {
				lines = append(lines, "Target note: "+note)
			}
			if len(openTodos) == 0 {
				lines = append(lines, "- no open TODOs")
			}
			for i, item := range openTodos {
				if i >= limit {
					break
				}
				label := todoBriefLabelFromItem(item)
				if label == "" {
					label = clipText(item.Text, 240)
				}
				if text := strings.TrimSpace(item.Text); text != "" && text != label {
					lines = append(lines, fmt.Sprintf("- #%d %s | text: %s", item.ID, label, clipText(text, 240)))
					continue
				}
				lines = append(lines, fmt.Sprintf("- #%d %s", item.ID, label))
			}
		} else if hasTarget {
			lines = append(lines, "", "Target project TODO detail unavailable: "+detailErr.Error())
		}
	} else if hasTarget && err != nil {
		lines = append(lines, "", "Target project TODO detail unavailable: "+err.Error())
	}
	return clippedToolResult(bossActionTodoReport, strings.Join(lines, "\n")), nil
}

func (e *QueryExecutor) todoReportByID(ctx context.Context, todoID int64, view ViewContext) (bossToolResult, error) {
	item, err := e.store.GetTodo(ctx, todoID)
	if errors.Is(err, sql.ErrNoRows) {
		return clippedToolResult(bossActionTodoReport, fmt.Sprintf("TODO report: no TODO found with ID #%d.", todoID)), nil
	}
	if err != nil {
		return bossToolResult{}, err
	}

	project, projectErr := e.store.GetProjectSummary(ctx, item.ProjectPath, true)
	if view.PrivacyMode {
		if projectErr != nil || bossProjectHiddenByPrivacy(project, view) {
			return clippedToolResult(bossActionTodoReport, fmt.Sprintf("TODO report: no visible TODO found with ID #%d.", todoID)), nil
		}
	} else if projectErr != nil && !errors.Is(projectErr, sql.ErrNoRows) {
		return bossToolResult{}, projectErr
	}

	projectName := ""
	if projectErr == nil {
		projectName = displayProjectName(project)
	}
	if strings.TrimSpace(projectName) == "" {
		projectName = strings.TrimSpace(filepath.Base(item.ProjectPath))
	}
	status := "open"
	if item.Done {
		status = "completed"
	}
	lines := []string{
		fmt.Sprintf("TODO report for #%d:", item.ID),
		fmt.Sprintf("- status: %s", status),
		fmt.Sprintf("- project: %s | path: %s", projectName, item.ProjectPath),
		"- text: " + clipText(strings.TrimSpace(item.Text), 1200),
	}
	if label := todoBriefLabelFromItem(item); label != "" && label != strings.TrimSpace(item.Text) {
		lines = append(lines, "- label: "+label)
	}
	if work := operationalTodoWorkState(todoBriefFromItem(item, projectName)); work != "" {
		lines = append(lines, "- "+work)
	}
	if count := len(item.Attachments); count > 0 {
		lines = append(lines, fmt.Sprintf("- attachments: %d", count))
	}
	return clippedToolResult(bossActionTodoReport, strings.Join(lines, "\n")), nil
}

func (e *QueryExecutor) agentTaskReport(ctx context.Context, action bossAction, snapshot StateSnapshot, view ViewContext) (bossToolResult, error) {
	limit := clampBossLimit(action.Limit, 20, 40)
	tasks := append([]AgentTaskBrief(nil), snapshot.OpenAgentTasks...)
	if view.PrivacyMode {
		tasks = filterAgentTaskBriefsForBossPrivacy(tasks)
	}
	if taskReader, ok := e.store.(bossAgentTaskReader); ok {
		filter := model.AgentTaskFilter{
			Limit: limit,
		}
		if action.IncludeHistorical {
			filter.IncludeArchived = true
		} else {
			filter.Statuses = []model.AgentTaskStatus{
				model.AgentTaskStatusActive,
				model.AgentTaskStatusWaiting,
				model.AgentTaskStatusNeedsOwner,
			}
		}
		loaded, err := taskReader.ListAgentTasks(ctx, filter)
		if err != nil {
			return bossToolResult{}, err
		}
		if view.PrivacyMode {
			loaded = filterAgentTasksForBossPrivacy(loaded)
		}
		tasks = make([]AgentTaskBrief, 0, len(loaded))
		for _, task := range loaded {
			tasks = append(tasks, agentTaskBriefFromTask(task))
		}
	}

	reportScope := "open delegated agent"
	if action.IncludeHistorical {
		reportScope = "delegated agent"
	}
	taskNoun := "tasks"
	if len(tasks) == 1 {
		taskNoun = "task"
	}
	lines := []string{
		fmt.Sprintf("Agent task report: %d %s %s.", len(tasks), reportScope, taskNoun),
		"Note: delegated agent tasks are separate from project TODOs.",
	}
	if action.IncludeHistorical {
		lines = append(lines, "Historical mode is enabled; active, review, completed, and archived agent tasks may be included.")
	}
	if view.PrivacyMode {
		lines = append(lines, "Privacy mode is enabled; agent tasks matching private titles, summaries, or resources are omitted.")
	}
	if len(tasks) == 0 {
		if action.IncludeHistorical {
			lines = append(lines, "- no agent tasks")
		} else {
			lines = append(lines, "- no open agent tasks")
		}
		return clippedToolResult(bossActionAgentTaskReport, strings.Join(lines, "\n")), nil
	}
	now := e.now()
	for i, task := range tasks {
		if i >= limit {
			break
		}
		lines = append(lines, "- "+operationalAgentTaskLine(task, now))
	}
	lines = append(lines, "Transcript hint: use ctx show agent_task:<task-id> before describing an agent's exact output.")
	return clippedToolResult(bossActionAgentTaskReport, strings.Join(lines, "\n")), nil
}

func (e *QueryExecutor) currentTUI(snapshot StateSnapshot, view ViewContext) string {
	parts := []string{BuildStateBrief(snapshot, e.now())}
	if brief := BuildViewContextBrief(view, e.now()); brief != "" {
		parts = append(parts, brief)
	}
	return strings.Join(parts, "\n\n")
}

func (e *QueryExecutor) assessmentQueue(ctx context.Context) (bossToolResult, error) {
	counts, err := e.store.GetSessionClassificationCounts(ctx, true)
	if err != nil {
		return bossToolResult{}, err
	}
	lines := []string{
		"AI assessment queue:",
		fmt.Sprintf("- pending: %d", counts[model.ClassificationPending]),
		fmt.Sprintf("- running: %d", counts[model.ClassificationRunning]),
		fmt.Sprintf("- failed: %d", counts[model.ClassificationFailed]),
		fmt.Sprintf("- completed: %d", counts[model.ClassificationCompleted]),
	}
	return clippedToolResult(bossActionAssessmentQueue, strings.Join(lines, "\n")), nil
}

func (e *QueryExecutor) searchContext(ctx context.Context, action bossAction, view ViewContext) (bossToolResult, error) {
	query := strings.TrimSpace(action.Query)
	if query == "" {
		query = strings.TrimSpace(action.Target)
	}
	if query == "" {
		return clippedToolResult(bossActionSearchContext, "Context search needs a non-empty query."), nil
	}

	path := strings.TrimSpace(action.ProjectPath)
	note := ""
	if path != "" || strings.TrimSpace(action.ProjectName) != "" || strings.EqualFold(strings.TrimSpace(action.Target), "selected") {
		resolved, resolvedNote, err := e.resolveProjectPath(ctx, action, view)
		if err != nil {
			return bossToolResult{}, err
		}
		path = resolved
		note = resolvedNote
	}

	results, err := e.store.SearchContext(ctx, model.ContextSearchRequest{
		Query:             query,
		ProjectPath:       path,
		IncludeHistorical: action.IncludeHistorical,
		Limit:             clampBossLimit(action.Limit, 8, 24),
	})
	if err != nil {
		return bossToolResult{}, err
	}
	if view.PrivacyMode {
		privatePaths, err := e.privateProjectPaths(ctx, action.IncludeHistorical, view)
		if err != nil {
			return bossToolResult{}, err
		}
		results = filterContextSearchResultsForBossPrivacy(results, view, privatePaths)
	}
	exactProjectMatches, exactProjectTotal, exactProjectErr := e.exactProjectMatchesForContext(ctx, query, action.IncludeHistorical, view, clampBossLimit(action.Limit, 80, 80))

	now := e.now()
	lines := []string{
		fmt.Sprintf("Context search for %q: %d matches.", query, len(results)),
		"Internal routing note: use matches to choose project/context; do not present alias-to-project/repo mappings unless the user asks what or where the alias is.",
		"Query time: " + formatBossTimestamp(now) + ".",
	}
	if action.IncludeHistorical {
		lines[0] += " Historical/out-of-scope projects are included."
	}
	if path != "" {
		lines[0] += " Reference project path: " + path + "."
	}
	if note != "" {
		lines = append(lines, "Target note: "+note)
	}
	if exactProjectErr == nil && exactProjectTotal > 0 {
		lines = append(lines, fmt.Sprintf("Exact project name/path matches: showing %d of %d.", len(exactProjectMatches), exactProjectTotal))
		for i, project := range exactProjectMatches {
			state := "active"
			if project.Archived {
				state = "archived"
			} else if !project.InScope {
				state = "outside_scope"
			}
			lines = append(lines, fmt.Sprintf("   %d. %s | %s | kind=%s | path=%s", i+1, displayProjectName(project), state, model.NormalizeProjectKind(project.Kind), project.Path))
		}
		if exactProjectTotal > len(exactProjectMatches) {
			lines = append(lines, fmt.Sprintf("   ... %d more exact project matches not shown", exactProjectTotal-len(exactProjectMatches)))
		}
		lines = append(lines, "   Batch control hint: for bulk project.set_archive_state, put exact targets in resources as kind=project with project_path and label.")
	} else if exactProjectErr != nil {
		lines = append(lines, "Exact project match lookup unavailable: "+exactProjectErr.Error())
	}
	for i, result := range results {
		label := result.Source
		if label == "" {
			label = "context"
		}
		line := fmt.Sprintf("%d. [%s] internal match", i+1, label)
		metadata := []string{}
		if project := strings.TrimSpace(firstNonEmpty(result.ProjectName, result.Title, result.ProjectPath)); project != "" {
			metadata = append(metadata, "project="+project)
		}
		if path := strings.TrimSpace(result.ProjectPath); path != "" {
			metadata = append(metadata, "path="+path)
		}
		if result.SessionID != "" {
			metadata = append(metadata, "session="+result.SessionID)
		}
		if !result.UpdatedAt.IsZero() {
			metadata = append(metadata, "updated_at="+formatBossTimestamp(result.UpdatedAt))
			metadata = append(metadata, "age_at_query="+ageAtTime(now, result.UpdatedAt))
		}
		lines = append(lines, line)
		if len(metadata) > 0 {
			lines = append(lines, "   reference metadata: "+strings.Join(metadata, "; "))
		}
		if title := strings.TrimSpace(result.Title); title != "" && title != result.ProjectName {
			lines = append(lines, "   title: "+clipText(title, 220))
		}
		if snippet := strings.TrimSpace(result.Snippet); snippet != "" {
			lines = append(lines, "   snippet: "+clipText(snippet, 420))
		}
	}
	if len(results) == 0 {
		lines = append(lines, "No project summaries, assessments, or cached session transcripts matched that query.")
	}
	return clippedToolResult(bossActionSearchContext, strings.Join(lines, "\n")), nil
}

func (e *QueryExecutor) exactProjectMatchesForContext(ctx context.Context, query string, includeHistorical bool, view ViewContext, limit int) ([]model.ProjectSummary, int, error) {
	if e == nil || e.store == nil {
		return nil, 0, nil
	}
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil, 0, nil
	}
	projects, err := e.store.ListProjects(ctx, includeHistorical)
	if err != nil {
		return nil, 0, err
	}
	projects = filterProjectSummariesForBossPrivacy(projects, view)
	matches := make([]model.ProjectSummary, 0)
	seen := map[string]struct{}{}
	for _, project := range projects {
		if !projectMatchesContextQuery(project, query) {
			continue
		}
		key := filepath.Clean(strings.TrimSpace(project.Path))
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(project.Name))
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		matches = append(matches, project)
	}
	sort.SliceStable(matches, func(i, j int) bool {
		left := strings.ToLower(displayProjectName(matches[i]))
		right := strings.ToLower(displayProjectName(matches[j]))
		if left != right {
			return left < right
		}
		return matches[i].Path < matches[j].Path
	})
	total := len(matches)
	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}
	return matches, total, nil
}

func projectMatchesContextQuery(project model.ProjectSummary, query string) bool {
	for _, candidate := range []string{
		project.Name,
		project.Path,
		filepath.Base(strings.TrimSpace(project.Path)),
	} {
		if strings.Contains(strings.ToLower(strings.TrimSpace(candidate)), query) {
			return true
		}
	}
	return false
}

type parsedContextCommand struct {
	Verb              string
	Domain            string
	Query             string
	Handle            string
	Project           string
	Limit             int
	BeforeTurns       int
	AfterTurns        int
	MaxChars          int
	IncludeHistorical bool
}

func (e *QueryExecutor) contextCommand(ctx context.Context, action bossAction, view ViewContext) (bossToolResult, error) {
	command := strings.TrimSpace(action.Command)
	if command == "" {
		command = strings.TrimSpace(action.Query)
	}
	parsed, err := parseContextCommand(command)
	if err != nil {
		return clippedToolResult(bossActionContextCommand, "Context command error: "+err.Error()+"\nAllowed forms:\n- ctx search engineer \"query\" --project <name-or-path> --limit 5\n- ctx show engineer:<session-id> --query \"query\" --before 1 --after 2 --max-chars 6000\n- ctx show agent_task:<task-id> --before 1 --after 4 --max-chars 6000\n- ctx recent engineer --project <name-or-path> --limit 5\n- ctx search boss \"query\" --limit 5"), nil
	}
	switch parsed.Verb {
	case "search":
		switch normalizeContextCommandDomain(parsed.Domain) {
		case "boss":
			if view.PrivacyMode {
				return bossToolResult{}, fmt.Errorf("saved Chat history is unavailable in privacy mode because transcripts can contain private projects")
			}
			return e.contextCommandSearchBoss(ctx, parsed)
		case "engineer":
			return e.contextCommandSearchEngineer(ctx, parsed, view)
		default:
			return clippedToolResult(bossActionContextCommand, "Context command error: search domain must be boss or engineer."), nil
		}
	case "show":
		return e.contextCommandShow(ctx, parsed, view)
	case "recent":
		if normalizeContextCommandDomain(parsed.Domain) != "engineer" {
			return clippedToolResult(bossActionContextCommand, "Context command error: recent currently supports only engineer sessions."), nil
		}
		return e.contextCommandRecentEngineer(ctx, parsed, view)
	default:
		return clippedToolResult(bossActionContextCommand, "Context command error: unknown verb "+parsed.Verb+"."), nil
	}
}

func (e *QueryExecutor) contextCommandSearchBoss(ctx context.Context, parsed parsedContextCommand) (bossToolResult, error) {
	if e == nil || len(e.bossSessions) == 0 {
		return clippedToolResult(bossActionContextCommand, "Chat transcript search is not connected."), nil
	}
	query := strings.TrimSpace(parsed.Query)
	if query == "" {
		return clippedToolResult(bossActionContextCommand, "Context command error: ctx search boss needs a query."), nil
	}
	results, err := e.searchChatSessions(ctx, query, clampBossLimit(parsed.Limit, 5, 12))
	if err != nil {
		return bossToolResult{}, err
	}
	return bossToolResult{Name: bossActionContextCommand, Text: formatBossSessionSearchXML(query, results, e.now())}, nil
}

func (e *QueryExecutor) contextCommandSearchEngineer(ctx context.Context, parsed parsedContextCommand, view ViewContext) (bossToolResult, error) {
	if e == nil || e.store == nil {
		return clippedToolResult(bossActionContextCommand, "Engineer transcript search is not connected."), nil
	}
	query := strings.TrimSpace(parsed.Query)
	if query == "" {
		return clippedToolResult(bossActionContextCommand, "Context command error: ctx search engineer needs a query."), nil
	}
	projectPath, note, err := e.contextCommandProjectPath(ctx, parsed, view)
	if err != nil {
		return bossToolResult{}, err
	}
	results, err := e.store.SearchContext(ctx, model.ContextSearchRequest{
		Query:             query,
		ProjectPath:       projectPath,
		IncludeHistorical: parsed.IncludeHistorical,
		Limit:             clampBossLimit(parsed.Limit, 8, 24),
	})
	if err != nil {
		return bossToolResult{}, err
	}
	if view.PrivacyMode {
		privatePaths, err := e.privateProjectPaths(ctx, parsed.IncludeHistorical, view)
		if err != nil {
			return bossToolResult{}, err
		}
		results = filterContextSearchResultsForBossPrivacy(results, view, privatePaths)
	}
	sessionResults := make([]model.ContextSearchResult, 0, len(results))
	for _, result := range results {
		if strings.EqualFold(strings.TrimSpace(result.Source), "session") && strings.TrimSpace(result.SessionID) != "" {
			sessionResults = append(sessionResults, result)
		}
	}
	limit := clampBossLimit(parsed.Limit, 5, 12)
	if len(sessionResults) > limit {
		sessionResults = sessionResults[:limit]
	}

	now := e.now()
	lines := []string{
		fmt.Sprintf("ctx search engineer %q: %d matches.", query, len(sessionResults)),
		"Engineer search covers Codex, OpenCode, or Claude Code task/project work logs. Use ctx search boss for Chat transcripts.",
		"Use the handle with ctx show to fetch a bounded nearby exchange before quoting or correcting details.",
	}
	if projectPath != "" {
		lines[0] += " Project path: " + projectPath + "."
	}
	if note != "" {
		lines = append(lines, "Target note: "+note)
	}
	for i, result := range sessionResults {
		handle := contextEngineerHandle(result.SessionID)
		lines = append(lines, fmt.Sprintf("%d. handle: %s", i+1, handle))
		metadata := []string{}
		if project := strings.TrimSpace(firstNonEmpty(result.ProjectName, result.ProjectPath)); project != "" {
			metadata = append(metadata, "project="+project)
		}
		if path := strings.TrimSpace(result.ProjectPath); path != "" {
			metadata = append(metadata, "path="+path)
		}
		if !result.UpdatedAt.IsZero() {
			metadata = append(metadata, "updated_at="+formatBossTimestamp(result.UpdatedAt))
			metadata = append(metadata, "age_at_query="+ageAtTime(now, result.UpdatedAt))
		}
		if len(metadata) > 0 {
			lines = append(lines, "   reference metadata: "+strings.Join(metadata, "; "))
		}
		if snippet := strings.TrimSpace(result.Snippet); snippet != "" {
			lines = append(lines, "   snippet: "+clipText(snippet, 420))
		}
		lines = append(lines, "   show: "+formatContextShowCommand(handle, query))
	}
	if len(sessionResults) == 0 {
		lines = append(lines, "No engineer transcript matches found.")
	}
	return clippedToolResult(bossActionContextCommand, strings.Join(lines, "\n")), nil
}

func (e *QueryExecutor) contextCommandShow(ctx context.Context, parsed parsedContextCommand, view ViewContext) (bossToolResult, error) {
	if e == nil || e.store == nil {
		return clippedToolResult(bossActionContextCommand, "Engineer exchange lookup is not connected."), nil
	}
	handle := strings.TrimSpace(parsed.Handle)
	if taskID, ok := strings.CutPrefix(handle, "agent_task:"); ok {
		if strings.TrimSpace(taskID) == "" {
			return clippedToolResult(bossActionContextCommand, "Context command error: ctx show needs an agent_task:<task-id> handle."), nil
		}
		return e.contextCommandShowAgentTask(ctx, taskID, parsed, view)
	}
	sessionID, ok := strings.CutPrefix(handle, "engineer:")
	if !ok || strings.TrimSpace(sessionID) == "" {
		return clippedToolResult(bossActionContextCommand, "Context command error: ctx show needs an engineer:<session-id> or agent_task:<task-id> handle."), nil
	}
	excerpt, err := e.store.GetSessionContextExcerpt(ctx, model.SessionContextExcerptRequest{
		SessionID:   sessionID,
		Query:       parsed.Query,
		BeforeTurns: clampContextCommandCount(parsed.BeforeTurns, 1, 6),
		AfterTurns:  clampContextCommandCount(parsed.AfterTurns, 2, 6),
		MaxChars:    clampContextCommandCount(parsed.MaxChars, 6000, 12000),
	})
	if err != nil {
		var fallbackErr error
		excerpt, fallbackErr = e.contextCommandShowEngineerViaAgentTask(ctx, sessionID, parsed, view)
		if fallbackErr != nil {
			return bossToolResult{}, fallbackErr
		}
	}
	if e.excerptHiddenByPrivacy(ctx, excerpt, view) {
		return clippedToolResult(bossActionContextCommand, "Engineer exchange is hidden while privacy mode is enabled."), nil
	}
	return clippedToolResult(bossActionContextCommand, formatEngineerExcerpt(excerpt, e.now())), nil
}

func (e *QueryExecutor) contextCommandShowAgentTask(ctx context.Context, taskID string, parsed parsedContextCommand, view ViewContext) (bossToolResult, error) {
	excerpt, err := e.agentTaskContextExcerpt(ctx, strings.TrimSpace(taskID), parsed, view)
	if err != nil {
		return bossToolResult{}, err
	}
	return clippedToolResult(bossActionContextCommand, formatEngineerExcerpt(excerpt, e.now())), nil
}

func (e *QueryExecutor) contextCommandShowEngineerViaAgentTask(ctx context.Context, sessionID string, parsed parsedContextCommand, view ViewContext) (model.SessionContextExcerpt, error) {
	if view.PrivacyMode {
		return model.SessionContextExcerpt{}, errors.New("engineer exchange is hidden while privacy mode is enabled")
	}
	taskReader, ok := e.store.(bossAgentTaskReader)
	if !ok {
		return model.SessionContextExcerpt{}, errors.New("agent task lookup is not connected")
	}
	tasks, err := taskReader.ListAgentTasks(ctx, model.AgentTaskFilter{IncludeArchived: true, Limit: 100})
	if err != nil {
		return model.SessionContextExcerpt{}, err
	}
	for _, task := range tasks {
		provider, matchedSessionID, ok := agentTaskMatchingEngineerSession(task, sessionID)
		if !ok {
			continue
		}
		return e.agentTaskContextExcerptForSession(ctx, task, provider, matchedSessionID, parsed, view)
	}
	return model.SessionContextExcerpt{}, fmt.Errorf("engineer session not found: %s", strings.TrimSpace(sessionID))
}

func (e *QueryExecutor) agentTaskContextExcerpt(ctx context.Context, taskID string, parsed parsedContextCommand, view ViewContext) (model.SessionContextExcerpt, error) {
	if view.PrivacyMode {
		return model.SessionContextExcerpt{}, errors.New("agent task exchange is hidden while privacy mode is enabled")
	}
	taskReader, ok := e.store.(bossAgentTaskReader)
	if !ok {
		return model.SessionContextExcerpt{}, errors.New("agent task lookup is not connected")
	}
	task, err := taskReader.GetAgentTask(ctx, taskID)
	if err != nil {
		return model.SessionContextExcerpt{}, err
	}
	provider, sessionID, ok := primaryAgentTaskEngineerSession(task)
	if !ok {
		return model.SessionContextExcerpt{}, fmt.Errorf("agent task %s has no tracked engineer session yet", task.ID)
	}
	return e.agentTaskContextExcerptForSession(ctx, task, provider, sessionID, parsed, view)
}

func (e *QueryExecutor) agentTaskContextExcerptForSession(ctx context.Context, task model.AgentTask, provider model.SessionSource, sessionID string, parsed parsedContextCommand, view ViewContext) (model.SessionContextExcerpt, error) {
	if view.PrivacyMode {
		return model.SessionContextExcerpt{}, errors.New("agent task exchange is hidden while privacy mode is enabled")
	}
	excerptReader, ok := e.store.(bossCandidateExcerptReader)
	if !ok {
		return model.SessionContextExcerpt{}, errors.New("agent task transcript lookup is not connected")
	}
	source, canonicalSessionID, rawSessionID := model.NormalizeSessionIdentity(provider, agentTaskSessionFormat(provider), sessionID, "")
	sessionFile := e.agentTaskSessionFile(source, rawSessionID, task)
	if strings.TrimSpace(sessionFile) == "" {
		return model.SessionContextExcerpt{}, fmt.Errorf("agent task %s has %s session %s, but no transcript artifact was found", task.ID, source, rawSessionID)
	}
	return excerptReader.GetSessionContextExcerptFromCandidate(ctx, model.SessionContextExcerptCandidateRequest{
		Source:        source,
		SessionID:     canonicalSessionID,
		RawSessionID:  rawSessionID,
		ProjectPath:   task.WorkspacePath,
		ProjectName:   task.Title,
		SessionFile:   sessionFile,
		SessionFormat: agentTaskSessionFormat(source),
		Query:         parsed.Query,
		BeforeTurns:   clampContextCommandCount(parsed.BeforeTurns, 1, 6),
		AfterTurns:    clampContextCommandCount(parsed.AfterTurns, 2, 6),
		MaxChars:      clampContextCommandCount(parsed.MaxChars, 6000, 12000),
	})
}

func (e *QueryExecutor) contextCommandRecentEngineer(ctx context.Context, parsed parsedContextCommand, view ViewContext) (bossToolResult, error) {
	if e == nil || e.store == nil {
		return clippedToolResult(bossActionContextCommand, "Recent engineer session lookup is not connected."), nil
	}
	projectPath, note, err := e.contextCommandProjectPath(ctx, parsed, view)
	if err != nil {
		return bossToolResult{}, err
	}
	if projectPath == "" {
		return clippedToolResult(bossActionContextCommand, "Context command error: ctx recent engineer needs --project <name-or-path>."), nil
	}
	samples, err := e.store.SampleProjectSessionContext(ctx, projectPath, clampBossLimit(parsed.Limit, 3, 6))
	if err != nil {
		return bossToolResult{}, err
	}
	now := e.now()
	lines := []string{
		fmt.Sprintf("ctx recent engineer: %d recent sessions for %s.", len(samples), projectPath),
		"Engineer search covers Codex, OpenCode, or Claude Code task/project work logs.",
	}
	if note != "" {
		lines = append(lines, "Target note: "+note)
	}
	for i, sample := range samples {
		handle := contextEngineerHandle(sample.SessionID)
		line := fmt.Sprintf("%d. handle: %s", i+1, handle)
		line += fmt.Sprintf(" | source=%s | updated=%s", sample.Source, ageAtTime(now, sample.UpdatedAt))
		if sample.LatestTurnStateKnown && !sample.LatestTurnCompleted {
			line += " | latest turn open"
		}
		lines = append(lines, line)
		for _, excerptLine := range liveSessionSampleLines(sample.Text) {
			lines = append(lines, "   "+clipText(engineerRoleLine(excerptLine), 360))
		}
		lines = append(lines, "   show: "+formatContextShowCommand(handle, ""))
	}
	if len(samples) == 0 {
		lines = append(lines, "No recent live engineer session samples found for that project.")
	}
	return clippedToolResult(bossActionContextCommand, strings.Join(lines, "\n")), nil
}

func (e *QueryExecutor) contextCommandProjectPath(ctx context.Context, parsed parsedContextCommand, view ViewContext) (string, string, error) {
	project := strings.TrimSpace(parsed.Project)
	if project == "" {
		return "", "", nil
	}
	action := bossAction{}
	if strings.HasPrefix(project, "/") || strings.HasPrefix(project, ".") {
		action.ProjectPath = project
	} else {
		action.ProjectName = project
	}
	return e.resolveProjectPath(ctx, action, view)
}

func primaryAgentTaskEngineerSession(task model.AgentTask) (model.SessionSource, string, bool) {
	provider := model.NormalizeSessionSource(task.Provider)
	sessionID := strings.TrimSpace(task.SessionID)
	if provider != model.SessionSourceUnknown && sessionID != "" {
		return provider, sessionID, true
	}
	for _, resource := range task.Resources {
		if model.NormalizeAgentTaskResourceKind(resource.Kind) != model.AgentTaskResourceEngineerSession {
			continue
		}
		provider := model.NormalizeSessionSource(resource.Provider)
		sessionID := strings.TrimSpace(resource.SessionID)
		if sessionID == "" {
			sessionID = strings.TrimSpace(resource.RefID)
		}
		if provider != model.SessionSourceUnknown && sessionID != "" {
			return provider, sessionID, true
		}
	}
	return model.SessionSourceUnknown, "", false
}

func agentTaskMatchingEngineerSession(task model.AgentTask, wantedSessionID string) (model.SessionSource, string, bool) {
	wantedSource, _, wantedRaw := model.NormalizeSessionIdentity(model.SessionSourceUnknown, "", wantedSessionID, "")
	matches := func(provider model.SessionSource, sessionID string) bool {
		source, canonical, raw := model.NormalizeSessionIdentity(provider, agentTaskSessionFormat(provider), sessionID, "")
		if canonical == "" && raw == "" {
			return false
		}
		if wantedSource != model.SessionSourceUnknown && source != wantedSource {
			return false
		}
		return strings.TrimSpace(wantedSessionID) == canonical || wantedRaw == raw || strings.TrimSpace(wantedSessionID) == raw
	}
	if provider := model.NormalizeSessionSource(task.Provider); provider != model.SessionSourceUnknown && strings.TrimSpace(task.SessionID) != "" {
		if matches(provider, task.SessionID) {
			return provider, strings.TrimSpace(task.SessionID), true
		}
	}
	for _, resource := range task.Resources {
		if model.NormalizeAgentTaskResourceKind(resource.Kind) != model.AgentTaskResourceEngineerSession {
			continue
		}
		provider := model.NormalizeSessionSource(resource.Provider)
		sessionID := strings.TrimSpace(resource.SessionID)
		if sessionID == "" {
			sessionID = strings.TrimSpace(resource.RefID)
		}
		if provider != model.SessionSourceUnknown && sessionID != "" && matches(provider, sessionID) {
			return provider, sessionID, true
		}
	}
	return model.SessionSourceUnknown, "", false
}

func (e *QueryExecutor) agentTaskSessionFile(source model.SessionSource, rawSessionID string, task model.AgentTask) string {
	source = model.NormalizeSessionSource(source)
	rawSessionID = strings.TrimSpace(rawSessionID)
	if rawSessionID == "" {
		return ""
	}
	switch source {
	case model.SessionSourceOpenCode:
		if home := strings.TrimSpace(e.openCodeHome); home != "" {
			return filepath.Join(home, "opencode.db") + "#session:" + rawSessionID
		}
	case model.SessionSourceCodex:
		for _, codexHome := range e.bossCodexHomes() {
			if sessionFile := resolveBossCodexSessionFile(codexHome, rawSessionID, task.CreatedAt, task.LastTouchedAt, task.UpdatedAt); sessionFile != "" {
				return sessionFile
			}
		}
	}
	return ""
}

func (e *QueryExecutor) bossCodexHomes() []string {
	if e == nil {
		return nil
	}
	homes := make([]string, 0, 1+len(e.codexHomeFallbacks))
	seen := map[string]struct{}{}
	add := func(home string) {
		home = normalizeBossCodexHome(home)
		if home == "" {
			return
		}
		if _, ok := seen[home]; ok {
			return
		}
		seen[home] = struct{}{}
		homes = append(homes, home)
	}
	add(e.codexHome)
	for _, fallback := range e.codexHomeFallbacks {
		add(fallback)
	}
	return homes
}

func bossDefaultCodexHomeFallbacks(primary string) []string {
	defaultHome := normalizeBossCodexHome(config.Default().CodexHome)
	if defaultHome == "" || defaultHome == normalizeBossCodexHome(primary) {
		return nil
	}
	return []string{defaultHome}
}

func normalizeBossCodexHome(home string) string {
	home = strings.TrimSpace(home)
	if home == "" {
		return ""
	}
	home = strings.TrimSpace(codexstate.ResolveHomeRoot(home))
	if home == "" || home == "." {
		return ""
	}
	return filepath.Clean(home)
}

func agentTaskSessionFormat(source model.SessionSource) string {
	switch model.NormalizeSessionSource(source) {
	case model.SessionSourceOpenCode:
		return "opencode_db"
	case model.SessionSourceClaudeCode:
		return "claude_code"
	default:
		return "modern"
	}
}

func resolveBossCodexSessionFile(codexHome, sessionID string, times ...time.Time) string {
	codexHome = codexstate.ResolveHomeRoot(codexHome)
	sessionID = strings.TrimSpace(sessionID)
	if codexHome == "" || sessionID == "" {
		return ""
	}
	for _, root := range []string{"sessions", "archived_sessions"} {
		for _, day := range bossCodexSessionDateCandidates(times...) {
			pattern := filepath.Join(
				codexHome,
				root,
				day.Format("2006"),
				day.Format("01"),
				day.Format("02"),
				"*"+sessionID+"*.jsonl",
			)
			matches, err := filepath.Glob(pattern)
			if err != nil || len(matches) == 0 {
				continue
			}
			sort.Strings(matches)
			return matches[len(matches)-1]
		}
	}
	return ""
}

func bossCodexSessionDateCandidates(times ...time.Time) []time.Time {
	seen := map[string]struct{}{}
	out := make([]time.Time, 0, len(times)*3+1)
	add := func(t time.Time) {
		if t.IsZero() {
			return
		}
		day := time.Date(t.UTC().Year(), t.UTC().Month(), t.UTC().Day(), 0, 0, 0, 0, time.UTC)
		key := day.Format("2006-01-02")
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, day)
	}
	for _, t := range times {
		add(t)
	}
	now := time.Now().UTC()
	add(now)
	add(now.Add(-24 * time.Hour))
	add(now.Add(24 * time.Hour))
	return out
}

func (e *QueryExecutor) excerptHiddenByPrivacy(ctx context.Context, excerpt model.SessionContextExcerpt, view ViewContext) bool {
	if !view.PrivacyMode {
		return false
	}
	privatePaths, err := e.privateProjectPaths(ctx, true, view)
	if err != nil {
		return true
	}
	_, private := privatePaths[filepath.Clean(strings.TrimSpace(excerpt.ProjectPath))]
	return private
}

func parseContextCommand(command string) (parsedContextCommand, error) {
	tokens, err := contextCommandTokens(command)
	if err != nil {
		return parsedContextCommand{}, err
	}
	if len(tokens) < 2 || strings.ToLower(tokens[0]) != "ctx" {
		return parsedContextCommand{}, errors.New(`command must start with "ctx"`)
	}
	parsed := parsedContextCommand{Verb: strings.ToLower(tokens[1])}
	switch parsed.Verb {
	case "search":
		if len(tokens) < 4 {
			return parsedContextCommand{}, errors.New("ctx search needs a domain and query")
		}
		parsed.Domain = normalizeContextCommandDomain(tokens[2])
		parsed.Query = tokens[3]
		if err := parseContextCommandFlags(tokens[4:], &parsed); err != nil {
			return parsedContextCommand{}, err
		}
	case "show":
		if len(tokens) < 3 {
			return parsedContextCommand{}, errors.New("ctx show needs a handle")
		}
		parsed.Handle = tokens[2]
		if err := parseContextCommandFlags(tokens[3:], &parsed); err != nil {
			return parsedContextCommand{}, err
		}
	case "recent":
		if len(tokens) < 3 {
			return parsedContextCommand{}, errors.New("ctx recent needs a domain")
		}
		parsed.Domain = normalizeContextCommandDomain(tokens[2])
		if err := parseContextCommandFlags(tokens[3:], &parsed); err != nil {
			return parsedContextCommand{}, err
		}
	default:
		return parsedContextCommand{}, fmt.Errorf("unknown ctx verb %q", parsed.Verb)
	}
	return parsed, nil
}

func parseContextCommandFlags(tokens []string, parsed *parsedContextCommand) error {
	for i := 0; i < len(tokens); i++ {
		token := strings.TrimSpace(tokens[i])
		switch token {
		case "--project":
			value, next, err := contextCommandFlagValue(tokens, i)
			if err != nil {
				return err
			}
			parsed.Project = value
			i = next
		case "--query":
			value, next, err := contextCommandFlagValue(tokens, i)
			if err != nil {
				return err
			}
			parsed.Query = value
			i = next
		case "--limit":
			value, next, err := contextCommandIntFlag(tokens, i)
			if err != nil {
				return err
			}
			parsed.Limit = value
			i = next
		case "--before":
			value, next, err := contextCommandIntFlag(tokens, i)
			if err != nil {
				return err
			}
			parsed.BeforeTurns = value
			i = next
		case "--after":
			value, next, err := contextCommandIntFlag(tokens, i)
			if err != nil {
				return err
			}
			parsed.AfterTurns = value
			i = next
		case "--max-chars":
			value, next, err := contextCommandIntFlag(tokens, i)
			if err != nil {
				return err
			}
			parsed.MaxChars = value
			i = next
		case "--historical", "--include-historical":
			parsed.IncludeHistorical = true
		default:
			return fmt.Errorf("unknown ctx flag %q", token)
		}
	}
	return nil
}

func contextCommandFlagValue(tokens []string, i int) (string, int, error) {
	if i+1 >= len(tokens) || strings.HasPrefix(tokens[i+1], "--") {
		return "", i, fmt.Errorf("ctx flag %s needs a value", tokens[i])
	}
	return strings.TrimSpace(tokens[i+1]), i + 1, nil
}

func contextCommandIntFlag(tokens []string, i int) (int, int, error) {
	value, next, err := contextCommandFlagValue(tokens, i)
	if err != nil {
		return 0, i, err
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, i, fmt.Errorf("ctx flag %s needs an integer value", tokens[i])
	}
	return parsed, next, nil
}

func contextCommandTokens(command string) ([]string, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, errors.New("empty context command")
	}
	tokens := []string{}
	var b strings.Builder
	var quote rune
	escaped := false
	for _, r := range command {
		switch {
		case escaped:
			b.WriteRune(r)
			escaped = false
		case r == '\\' && quote != 0:
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				b.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t' || r == '\n':
			if b.Len() > 0 {
				tokens = append(tokens, b.String())
				b.Reset()
			}
		default:
			b.WriteRune(r)
		}
	}
	if escaped {
		b.WriteRune('\\')
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote in context command")
	}
	if b.Len() > 0 {
		tokens = append(tokens, b.String())
	}
	return tokens, nil
}

func normalizeContextCommandDomain(domain string) string {
	switch strings.ToLower(strings.TrimSpace(domain)) {
	case "engineer", "engineers", "work", "agent", "agents", "assistant", "assistants", "ai":
		return "engineer"
	case "boss", "boss-chat", "boss_chat", "chat", "desk":
		return "boss"
	default:
		return strings.ToLower(strings.TrimSpace(domain))
	}
}

func contextEngineerHandle(sessionID string) string {
	return "engineer:" + strings.TrimSpace(sessionID)
}

func formatContextShowCommand(handle, query string) string {
	command := "ctx show " + shellQuoteContextToken(handle)
	if strings.TrimSpace(query) != "" {
		command += " --query " + shellQuoteContextToken(query)
	}
	return command + " --before 1 --after 2 --max-chars 6000"
}

func shellQuoteContextToken(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return `""`
	}
	if !strings.ContainsAny(value, " \t\n\"'") {
		return value
	}
	return `"` + strings.ReplaceAll(value, `"`, `\"`) + `"`
}

func formatEngineerExcerpt(excerpt model.SessionContextExcerpt, now time.Time) string {
	lines := []string{
		"Engineer exchange:",
		fmt.Sprintf("- handle: %s", contextEngineerHandle(excerpt.SessionID)),
		fmt.Sprintf("- source: %s", excerpt.Source),
	}
	if project := strings.TrimSpace(firstNonEmpty(excerpt.ProjectName, excerpt.ProjectPath)); project != "" {
		lines = append(lines, "- project: "+project)
	}
	if path := strings.TrimSpace(excerpt.ProjectPath); path != "" {
		lines = append(lines, "- path: "+path)
	}
	if !excerpt.UpdatedAt.IsZero() {
		lines = append(lines, "- updated: "+ageAtTime(now, excerpt.UpdatedAt))
	}
	if query := strings.TrimSpace(excerpt.Query); query != "" {
		if excerpt.AnchorMatched {
			lines = append(lines, fmt.Sprintf("- anchor: turn %d matched %q", excerpt.AnchorIndex, query))
		} else {
			lines = append(lines, fmt.Sprintf("- anchor: latest turn; query %q was not found inside fetched transcript text", query))
		}
	}
	lines = append(lines, "Transcript excerpt:")
	for _, turn := range excerpt.Turns {
		role := engineerTranscriptRole(turn.Role)
		lines = append(lines, fmt.Sprintf("<turn index=\"%d\" role=\"%s\"><![CDATA[%s]]></turn>", turn.Index, role, cdataSafe(turn.Text)))
	}
	if excerpt.Truncated {
		lines = append(lines, "<note>Excerpt truncated by max-chars.</note>")
	}
	return strings.Join(lines, "\n")
}

func engineerTranscriptRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "assistant":
		return "engineer"
	case "user":
		return "boss"
	default:
		return strings.ToLower(strings.TrimSpace(role))
	}
}

func engineerRoleLine(line string) string {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "assistant:") {
		return "engineer:" + strings.TrimPrefix(line, "assistant:")
	}
	if strings.HasPrefix(line, "user:") {
		return "boss:" + strings.TrimPrefix(line, "user:")
	}
	return line
}

func cdataSafe(text string) string {
	return strings.ReplaceAll(text, "]]>", "]]]]><![CDATA[>")
}

func clampContextCommandCount(value, defaultValue, maxValue int) int {
	if value <= 0 {
		value = defaultValue
	}
	if value > maxValue {
		value = maxValue
	}
	return value
}

func (e *QueryExecutor) resolveProjectPath(ctx context.Context, action bossAction, view ViewContext) (string, string, error) {
	if strings.EqualFold(strings.TrimSpace(action.Target), "selected") {
		return "", "", errors.New("Chat cannot use the hidden classic TUI selection; ask for a project name or path")
	}
	if path := strings.TrimSpace(action.ProjectPath); path != "" {
		path = filepath.Clean(path)
		project, err := e.store.GetProjectSummary(ctx, path, true)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return path, "exact path supplied by Chat, but no project summary matched", nil
			}
			return "", "", err
		}
		if bossProjectHiddenByPrivacy(project, view) {
			return "", "", fmt.Errorf("project is hidden while privacy mode is enabled")
		}
		return path, "exact project path supplied by Chat", nil
	}
	if name := strings.TrimSpace(action.ProjectName); name != "" {
		projects, err := e.store.ListProjects(ctx, true)
		if err != nil {
			return "", "", err
		}
		projects = filterProjectSummariesForBossPrivacy(projects, view)
		var matches []model.ProjectSummary
		for _, project := range projects {
			if strings.EqualFold(strings.TrimSpace(project.Name), name) || strings.EqualFold(displayProjectName(project), name) {
				matches = append(matches, project)
			}
		}
		switch len(matches) {
		case 0:
			return e.resolveProjectPathFromContextSearch(ctx, name, view)
		case 1:
			return strings.TrimSpace(matches[0].Path), fmt.Sprintf("resolved exact project name %q", name), nil
		default:
			paths := make([]string, 0, len(matches))
			for _, match := range matches {
				paths = append(paths, strings.TrimSpace(match.Path))
			}
			return "", "", fmt.Errorf("project name %q is ambiguous; matching paths: %s", name, strings.Join(paths, ", "))
		}
	}
	return "", "", errors.New("project query needs a project_path or exact project_name")
}

func (e *QueryExecutor) resolveProjectPathFromContextSearch(ctx context.Context, name string, view ViewContext) (string, string, error) {
	results, err := e.store.SearchContext(ctx, model.ContextSearchRequest{
		Query:             name,
		IncludeHistorical: true,
		Limit:             8,
	})
	if err != nil {
		return "", "", err
	}
	if view.PrivacyMode {
		privatePaths, err := e.privateProjectPaths(ctx, true, view)
		if err != nil {
			return "", "", err
		}
		results = filterContextSearchResultsForBossPrivacy(results, view, privatePaths)
	}

	paths := make([]string, 0, len(results))
	seen := map[string]struct{}{}
	for _, result := range results {
		path := strings.TrimSpace(result.ProjectPath)
		if path == "" {
			continue
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		paths = append(paths, path)
	}

	switch len(paths) {
	case 0:
		return "", "", fmt.Errorf("no project exactly matched name %q and context search found no project", name)
	case 1:
		return paths[0], fmt.Sprintf("resolved %q through context search", name), nil
	default:
		return "", "", fmt.Errorf("project name %q did not exactly match; context search matched multiple projects: %s", name, strings.Join(paths, ", "))
	}
}

func (e *QueryExecutor) privateProjectPaths(ctx context.Context, includeHistorical bool, view ViewContext) (map[string]struct{}, error) {
	privatePaths := map[string]struct{}{}
	if !view.PrivacyMode {
		return privatePaths, nil
	}
	projects, err := e.store.ListProjects(ctx, includeHistorical)
	if err != nil {
		return nil, err
	}
	for _, project := range projects {
		if bossProjectHiddenByPrivacy(project, view) {
			privatePaths[filepath.Clean(strings.TrimSpace(project.Path))] = struct{}{}
		}
	}
	return privatePaths, nil
}

func bossProjectHiddenByPrivacy(project model.ProjectSummary, view ViewContext) bool {
	return view.PrivacyMode && project.CategoryPrivate
}

func filterSessionClassificationsForBossPrivacy(items []model.SessionClassification, privatePaths map[string]struct{}) []model.SessionClassification {
	if len(items) == 0 || len(privatePaths) == 0 {
		return items
	}
	filtered := make([]model.SessionClassification, 0, len(items))
	for _, item := range items {
		if _, private := privatePaths[filepath.Clean(strings.TrimSpace(item.ProjectPath))]; !private {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func filterContextSearchResultsForBossPrivacy(results []model.ContextSearchResult, view ViewContext, privatePaths map[string]struct{}) []model.ContextSearchResult {
	if len(results) == 0 || (!view.PrivacyMode && len(privatePaths) == 0) {
		return results
	}
	filtered := make([]model.ContextSearchResult, 0, len(results))
	for _, result := range results {
		if _, private := privatePaths[filepath.Clean(strings.TrimSpace(result.ProjectPath))]; private {
			continue
		}
		filtered = append(filtered, result)
	}
	return filtered
}

func BuildViewContextBrief(view ViewContext, now time.Time) string {
	if now.IsZero() {
		now = time.Now()
	}
	if !view.Active && view.AllProjectCount == 0 && view.VisibleProjectCount == 0 && len(view.SystemNotices) == 0 && len(view.EngineerActivities) == 0 && len(view.RuntimeContexts) == 0 {
		return "Current TUI view: no embedded classic TUI context was supplied."
	}
	mode := "standalone Chat"
	if view.Embedded {
		mode = "embedded over classic TUI"
	}
	lines := []string{
		"Current TUI view:",
		"- mode: " + mode,
		viewProjectListLine(view),
	}
	if view.SortMode != "" || view.Visibility != "" || view.Filter != "" {
		lines = append(lines, fmt.Sprintf("- list controls: sort=%s visibility=%s filter=%q", emptyLabel(view.SortMode), emptyLabel(view.Visibility), strings.TrimSpace(view.Filter)))
	}
	if view.PrivacyMode {
		lines = append(lines, "- privacy mode: enabled")
	}
	if view.FocusedPane != "" {
		lines = append(lines, "- focused pane before Chat: "+view.FocusedPane)
	}
	if view.Loading {
		lines = append(lines, "- classic TUI was loading when Chat opened")
	}
	if status := strings.TrimSpace(view.Status); status != "" {
		lines = append(lines, "- classic TUI status: "+clipText(status, 220))
	}
	if len(view.EngineerActivities) > 0 {
		limit := minInt(len(view.EngineerActivities), 5)
		lines = append(lines, "- active engineer work (mid-turn or waiting for input):")
		for i := 0; i < limit; i++ {
			activity := view.EngineerActivities[i]
			label := strings.TrimSpace(firstNonEmpty(activity.Title, activity.ProjectPath, activity.TaskID, "engineer work"))
			status := strings.TrimSpace(firstNonEmpty(activity.Status, "working"))
			timer := ""
			if !activity.StartedAt.IsZero() {
				timer = " " + bossRunningDuration(now.Sub(activity.StartedAt))
			}
			provider := strings.TrimSpace(string(model.NormalizeSessionSource(activity.Provider)))
			if provider == "" {
				provider = "engineer"
			}
			lines = append(lines, fmt.Sprintf("  - %s: %s%s via %s", clipText(label, 120), status, timer, provider))
		}
		if len(view.EngineerActivities) > limit {
			lines = append(lines, fmt.Sprintf("  - ... %d more", len(view.EngineerActivities)-limit))
		}
	}
	if len(view.RuntimeContexts) > 0 {
		limit := minInt(len(view.RuntimeContexts), 5)
		runtimeLines := []string{}
		for i := 0; i < limit; i++ {
			if line := compactViewRuntimeContextLine(view.RuntimeContexts[i], view); line != "" {
				runtimeLines = append(runtimeLines, "  - "+line)
			}
		}
		if len(runtimeLines) > 0 {
			lines = append(lines, "- managed runtimes/testing context:")
			lines = append(lines, runtimeLines...)
			if len(view.RuntimeContexts) > limit {
				lines = append(lines, fmt.Sprintf("  - ... %d more", len(view.RuntimeContexts)-limit))
			}
		}
	}
	noticeLines := []string{}
	if len(view.SystemNotices) > 0 {
		limit := minInt(len(view.SystemNotices), 5)
		for i := 0; i < limit; i++ {
			notice := view.SystemNotices[i]
			summary := strings.TrimSpace(notice.Summary)
			if summary == "" {
				continue
			}
			severity := strings.TrimSpace(notice.Severity)
			if severity == "" {
				severity = "notice"
			}
			code := strings.TrimSpace(notice.Code)
			if code == "" {
				code = "system"
			}
			count := ""
			if notice.Count > 0 {
				count = fmt.Sprintf(" count=%d", notice.Count)
			}
			noticeLines = append(noticeLines, fmt.Sprintf("  - %s/%s%s: %s", severity, code, count, clipText(summary, 220)))
		}
		if len(view.SystemNotices) > limit {
			noticeLines = append(noticeLines, fmt.Sprintf("  - ... %d more", len(view.SystemNotices)-limit))
		}
	}
	if len(noticeLines) > 0 {
		lines = append(lines, "- system notices:")
		lines = append(lines, noticeLines...)
	}
	return strings.Join(lines, "\n")
}

func viewProjectListLine(view ViewContext) string {
	if view.ActiveTabProjectCount > 0 || view.ArchivedProjectCount > 0 {
		total := view.AllProjectCount
		if total == 0 {
			total = view.ActiveTabProjectCount + view.ArchivedProjectCount
		}
		return fmt.Sprintf(
			"- project list: %d visible in current tab; %d total known (%d Active tab, %d Archived tab)",
			view.VisibleProjectCount,
			total,
			view.ActiveTabProjectCount,
			view.ArchivedProjectCount,
		)
	}
	return fmt.Sprintf("- project list: %d visible of %d known", view.VisibleProjectCount, view.AllProjectCount)
}

func compactViewRuntimeContextLine(runtime ViewRuntimeContext, view ViewContext) string {
	if view.PrivacyMode && runtime.Private {
		return ""
	}
	label := strings.TrimSpace(firstNonEmpty(runtime.ProjectName, runtime.ProjectPath, "project"))
	parts := []string{label}
	if status := strings.TrimSpace(runtime.Status); status != "" {
		parts = append(parts, "runtime "+status)
	} else if runtime.Running {
		parts = append(parts, "runtime running")
	}
	if url := strings.TrimSpace(runtime.PrimaryURL); url != "" {
		parts = append(parts, "test URL "+url)
	}
	if len(runtime.AdditionalURLs) > 0 {
		parts = append(parts, "additional URLs "+strings.Join(runtime.AdditionalURLs, ", "))
	}
	if strings.TrimSpace(runtime.PrimaryURL) == "" && len(runtime.AdditionalURLs) == 0 {
		parts = append(parts, "no test URL detected")
	}
	if len(runtime.Ports) > 0 {
		ports := make([]string, 0, len(runtime.Ports))
		for _, port := range runtime.Ports {
			if port > 0 {
				ports = append(ports, strconv.Itoa(port))
			}
		}
		if len(ports) > 0 {
			parts = append(parts, "ports "+strings.Join(ports, ","))
		}
	}
	if command := strings.TrimSpace(runtime.Command); command != "" {
		parts = append(parts, "run command "+clipText(command, 160))
	}
	return strings.Join(parts, "; ")
}

func openTodosOnly(items []model.TodoItem) []model.TodoItem {
	out := make([]model.TodoItem, 0, len(items))
	for _, item := range items {
		if !item.Done {
			out = append(out, item)
		}
	}
	return out
}

func clippedToolResult(name, text string) bossToolResult {
	return bossToolResult{Name: name, Text: clipToolText(text, bossToolResultLimit)}
}

func clampBossLimit(value, defaultValue, maxValue int) int {
	if value <= 0 {
		value = defaultValue
	}
	if maxValue > 0 && value > maxValue {
		value = maxValue
	}
	if value < 1 {
		value = 1
	}
	return value
}

func normalizeBossActionKind(kind string) string {
	return strings.TrimSpace(strings.ToLower(kind))
}

func emptyLabel(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "unset"
	}
	return value
}

func bossRunningDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalSeconds := int64(d / time.Second)
	days := totalSeconds / (24 * 60 * 60)
	hours := (totalSeconds % (24 * 60 * 60)) / (60 * 60)
	minutes := (totalSeconds % (60 * 60)) / 60
	seconds := totalSeconds % 60

	switch {
	case days > 0:
		if hours > 0 {
			return fmt.Sprintf("%dd %02dh", days, hours)
		}
		return fmt.Sprintf("%dd", days)
	case totalSeconds >= int64(time.Hour/time.Second):
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	default:
		return fmt.Sprintf("%02d:%02d", minutes, seconds)
	}
}

func clipToolText(text string, limit int) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if limit <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	if limit <= 3 {
		return string(runes[:limit])
	}
	return string(runes[:limit-3]) + "..."
}

func (e *QueryExecutor) now() time.Time {
	if e != nil && e.nowFn != nil {
		return e.nowFn()
	}
	return time.Now()
}
