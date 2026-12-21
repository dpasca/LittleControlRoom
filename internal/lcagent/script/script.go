package script

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"lcroom/internal/agentcontrol"
	"lcroom/internal/agentquery"
	"lcroom/internal/commandguard"
	"lcroom/internal/lcagent/policy"
	"lcroom/internal/lcagent/session"
	skillcatalog "lcroom/internal/lcagent/skills"
	"lcroom/internal/lcagent/tools"
	lcrmodel "lcroom/internal/model"
	"lcroom/internal/ownerboard"
	"lcroom/internal/projectbrief"
	"lcroom/internal/todocapture"
)

const (
	DefaultSearchRefineMinBytes   = 12000
	maxImageAnalysisQuestionChars = 1200
	maxImageAnalysisContextChars  = 4000
	maxImageAnalysisChecks        = 10
	maxQualityPlanPhases          = 12
	maxQualityPlanAcceptanceItems = 8
	maxQualityPlanEvidenceItems   = 8
	maxQualityPlanTextChars       = 240
	maxChangeReviewFiles          = 8
	maxChangeReviewLinesPerFile   = 260
	maxChangeReviewTotalChars     = 36000
)

const (
	ImageAnalysisVerdictPass      = "pass"
	ImageAnalysisVerdictFail      = "fail"
	ImageAnalysisVerdictUncertain = "uncertain"
)

type Runner struct {
	Session              *session.Writer
	Command              tools.CommandRunner
	Patch                tools.PatchApplier
	Files                tools.FileTools
	WebSearch            tools.WebSearchRunner
	WebSearchOn          bool
	BrowserAvailable     bool
	Browser              BrowserRunner
	DesktopScreenshot    DesktopScreenshotRunner
	SearchRefiner        SearchRefiner
	CodeScout            CodeScout
	ImageAnalyzer        ImageAnalyzer
	ImageViewer          ImageViewer
	SearchRefineMinBytes int
	Approvals            ApprovalBroker
	UserCommands         UserCommandBroker
	Processes            ProcessBroker
	ProjectTodos         ProjectTodoBroker
	LCRQueries           *agentquery.Executor
	LCRControls          *agentcontrol.Executor
	LCRBriefs            *projectbrief.Writer
	ReadOnlyTools        bool
	TodoCaptureMode      todocapture.CaptureMode
	Skills               skillcatalog.Catalog
	SessionID            string
	Prompt               string
	ArtifactsDir         string
	SteerMessages        <-chan string

	verificationChecks           []tools.VerificationCheck
	operationalActions           []OperationalAction
	filesTouched                 []string
	fileTouchEvents              int
	commandApprovalGrants        []commandApprovalGrant
	toolFailures                 []tools.ToolResult
	browserToolsUsed             bool
	browserWaitForUserUsed       bool
	imageAnalyses                int
	temporalImageAnalyses        int
	passingImageAnalyses         int
	passingTemporalImageAnalyses int
	nonPassingImageAnalyses      int
	latestImageAnalysisVerdict   string
	latestImageAnalysisPath      string
	latestImageAnalysisCompare   string
	latestImageAnalysisSummary   string
	latestImageAnalysisProvider  string
	latestImageAnalysisModel     string
	latestImageAnalysisErrorKind string
	inspectionEvidence           int
	qualityPlan                  *QualityPlan
	qualityPlanUpdates           int
	editSummaries                []tools.PatchSummary
}

type SearchRefiner interface {
	RefineSearch(context.Context, SearchRefineRequest) (SearchRefineResult, error)
}

type CodeScout interface {
	ScoutFiles(context.Context, ScoutFilesRequest) (ScoutFilesResult, error)
}

type ImageAnalyzer interface {
	AnalyzeImage(context.Context, ImageAnalysisRequest) (ImageAnalysisResult, error)
}

// ImageViewer loads pixels for the ongoing model conversation without inference.
type ImageViewer interface {
	ViewImage(context.Context, ImageAnalysisRequest) (tools.ToolResult, error)
}

type BrowserRunner interface {
	RunBrowserTool(context.Context, string, json.RawMessage) tools.ToolResult
}

type DesktopScreenshotRunner interface {
	CaptureScreenshot(context.Context, string, time.Duration) tools.ToolResult
}

type DesktopScreenshotFunc func(context.Context, string, time.Duration) tools.ToolResult

func (f DesktopScreenshotFunc) CaptureScreenshot(ctx context.Context, path string, delay time.Duration) tools.ToolResult {
	return f(ctx, path, delay)
}

type SearchRefineRequest struct {
	Query               string
	Intent              string
	Path                string
	FileGlob            string
	MaxMatches          int
	SearchOutput        string
	OriginalOutputBytes int
	CompactOutputBytes  int
	Truncated           bool
}

type ScoutFilesRequest struct {
	Question        string
	Path            string
	FileGlob        string
	MaxFiles        int
	MaxLinesPerFile int
	FilePack        string
	PackBytes       int
	Truncated       bool
}

type ScoutFilesResult struct {
	Output       string
	Provider     string
	Model        string
	Usage        json.RawMessage
	UsageSummary lcrmodel.LLMUsage
}

type SearchRefineResult struct {
	Output       string
	Provider     string
	Model        string
	Usage        json.RawMessage
	UsageSummary lcrmodel.LLMUsage
}

type ImageAnalysisRequest struct {
	SessionID      string
	Purpose        string
	UserRequest    string
	Path           string
	ComparisonPath string
	Question       string
	Context        string
	Checks         []string
}

type ImageAnalysisResult struct {
	Output         string
	Verdict        string
	Summary        string
	Observations   []string
	BlockingIssues []string
	Limitations    []string
	Provider       string
	Model          string
	ErrorKind      string
	ErrorRetryable bool
	ErrorStatus    int
	Usage          json.RawMessage
	UsageSummary   lcrmodel.LLMUsage
}

type ImageAnalysisEvidence struct {
	Analyses             int    `json:"analyses,omitempty"`
	Passing              int    `json:"passing,omitempty"`
	NonPassing           int    `json:"non_passing,omitempty"`
	Temporal             int    `json:"temporal,omitempty"`
	PassingTemporal      int    `json:"passing_temporal,omitempty"`
	LatestVerdict        string `json:"latest_verdict,omitempty"`
	LatestPath           string `json:"latest_path,omitempty"`
	LatestComparisonPath string `json:"latest_comparison_path,omitempty"`
	LatestSummary        string `json:"latest_summary,omitempty"`
	LatestTemporal       bool   `json:"latest_temporal,omitempty"`
	LatestProvider       string `json:"latest_provider,omitempty"`
	LatestModel          string `json:"latest_model,omitempty"`
	LatestErrorKind      string `json:"latest_error_kind,omitempty"`
}

func NormalizeImageAnalysisVerdict(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case ImageAnalysisVerdictPass:
		return ImageAnalysisVerdictPass
	case ImageAnalysisVerdictFail:
		return ImageAnalysisVerdictFail
	case ImageAnalysisVerdictUncertain:
		return ImageAnalysisVerdictUncertain
	default:
		return ImageAnalysisVerdictUncertain
	}
}

func imageAnalysisPassed(result ImageAnalysisResult) bool {
	return NormalizeImageAnalysisVerdict(result.Verdict) == ImageAnalysisVerdictPass
}

type VerificationFeedback struct {
	Status  string `json:"status"`
	Command string `json:"command,omitempty"`
	Message string `json:"message"`
}

type FinalResponseAudit struct {
	Outcome            string `json:"outcome"`
	FinalOutcome       string `json:"final_outcome,omitempty"`
	VerificationStatus string `json:"verification_status,omitempty"`
	Code               string `json:"code,omitempty"`
	Message            string `json:"message"`
	Blocking           bool   `json:"blocking,omitempty"`
	ToolFailures       int    `json:"tool_failures,omitempty"`
	OperationalActions int    `json:"operational_actions,omitempty"`
	RequirementStatus  string `json:"requirement_status,omitempty"`
	RequirementIssues  int    `json:"requirement_issues,omitempty"`
}

type QualityPlan struct {
	ArtifactType                       string             `json:"artifact_type"`
	RequiresRuntimeVerification        bool               `json:"requires_runtime_verification"`
	RequiresVisualVerification         bool               `json:"requires_visual_verification"`
	RequiresTemporalVisualVerification bool               `json:"requires_temporal_visual_verification,omitempty"`
	Phases                             []QualityPlanPhase `json:"phases"`
	Notes                              string             `json:"notes,omitempty"`
}

type QualityPlanPhase struct {
	Name       string   `json:"name"`
	Status     string   `json:"status"`
	Acceptance []string `json:"acceptance,omitempty"`
	Evidence   []string `json:"evidence,omitempty"`
	Notes      string   `json:"notes,omitempty"`
}

type ChangeReviewEvidence struct {
	FileTouchEvents int                       `json:"file_touch_events"`
	FilesTouched    []string                  `json:"files_touched,omitempty"`
	PatchSummaries  []tools.PatchSummary      `json:"patch_summaries,omitempty"`
	Files           []ChangeReviewFile        `json:"files,omitempty"`
	Verification    []tools.VerificationCheck `json:"verification,omitempty"`
	QualityPlan     *QualityPlan              `json:"quality_plan,omitempty"`
	Truncated       bool                      `json:"truncated,omitempty"`
}

type ChangeReviewFile struct {
	Path              string `json:"path"`
	Exists            bool   `json:"exists"`
	Snapshot          string `json:"snapshot,omitempty"`
	SnapshotTruncated bool   `json:"snapshot_truncated,omitempty"`
	Error             string `json:"error,omitempty"`
	Binary            bool   `json:"binary,omitempty"`
}

type OperationalAction struct {
	Action                   string `json:"action"`
	ProcessID                string `json:"process_id,omitempty"`
	Name                     string `json:"name,omitempty"`
	Command                  string `json:"command,omitempty"`
	CWD                      string `json:"cwd,omitempty"`
	Success                  bool   `json:"success"`
	Denied                   bool   `json:"denied,omitempty"`
	Error                    string `json:"error,omitempty"`
	VerificationChecksBefore int    `json:"verification_checks_before"`
}

type PatchFeedback struct {
	Stage          string                 `json:"stage"`
	Path           string                 `json:"path,omitempty"`
	Message        string                 `json:"message"`
	SuggestedReads []tools.ReadSuggestion `json:"suggested_reads,omitempty"`
}

type Action struct {
	Type         string          `json:"type"`
	Tool         string          `json:"tool,omitempty"`
	Args         json.RawMessage `json:"args,omitempty"`
	Summary      string          `json:"summary,omitempty"`
	Outcome      string          `json:"outcome,omitempty"`
	FilesChanged []string        `json:"files_changed,omitempty"`
	Verification []string        `json:"verification,omitempty"`
}

type replaceTextArgs struct {
	Path                 string `json:"path"`
	OldText              string `json:"old_text"`
	NewText              string `json:"new_text"`
	ExpectedReplacements int    `json:"expected_replacements,omitempty"`
}

type replaceLinesArgs struct {
	Path              string `json:"path"`
	StartLine         int    `json:"start_line"`
	EndLine           int    `json:"end_line"`
	NewText           string `json:"new_text"`
	ExpectedFirstLine string `json:"expected_first_line,omitempty"`
	ExpectedLastLine  string `json:"expected_last_line,omitempty"`
}

type createFileArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type replaceFileArgs struct {
	Path           string `json:"path"`
	Content        string `json:"content"`
	ExpectedSHA256 string `json:"expected_sha256"`
}

type analyzeImageArgs struct {
	Purpose        string   `json:"purpose"`
	Path           string   `json:"path"`
	ComparisonPath string   `json:"comparison_path,omitempty"`
	Question       string   `json:"question"`
	Context        string   `json:"context,omitempty"`
	Checks         []string `json:"checks,omitempty"`
}

type captureScreenshotArgs struct {
	Path    string `json:"path,omitempty"`
	DelayMS int    `json:"delay_ms,omitempty"`
}

type listProjectTodosArgs struct{}

type addProjectTodoArgs struct {
	Text           string                  `json:"text"`
	CaptureKind    todocapture.CaptureKind `json:"capture_kind"`
	ReviewRevision string                  `json:"review_revision"`
}

type qualityPlanArgs QualityPlan

type finalResponseArgs struct {
	Summary      string   `json:"summary"`
	Outcome      string   `json:"outcome"`
	FilesChanged []string `json:"files_changed"`
	Verification []string `json:"verification"`
}

func VerificationFeedbackForResult(result tools.ToolResult) (VerificationFeedback, bool) {
	return verificationFeedbackForResult(result, "")
}

func (r *Runner) VerificationFeedbackForResult(result tools.ToolResult) (VerificationFeedback, bool) {
	hint := ""
	if r != nil {
		hint = r.packageScriptCWDHint(result)
	}
	return verificationFeedbackForResult(result, hint)
}

func verificationFeedbackForResult(result tools.ToolResult, hint string) (VerificationFeedback, bool) {
	if !strings.EqualFold(result.Purpose, tools.CommandPurposeVerify) || result.Success {
		return VerificationFeedback{}, false
	}
	check := tools.VerificationCheckFromResult(result)
	command := firstNonEmpty(verificationCheckDisplayLabel(check), "verification check")
	status := firstNonEmpty(check.Status, "failed")
	var next string
	switch status {
	case tools.VerificationStatusDenied:
		next = "Choose an approved argv-only verification command, or explain clearly why verification is blocked."
	case tools.VerificationStatusTimedOut:
		next = "Narrow the verification command, inspect the timeout, or explain clearly why verification is blocked."
	default:
		next = "Inspect the failure, fix the issue if it is caused by your changes, and rerun a purpose=verify check."
	}
	detail := firstNonEmpty(check.Error, result.Error)
	message := fmt.Sprintf("Verification feedback: %s %s. %s", command, verificationStatusPhrase(status), next)
	if detail != "" {
		message += " Error: " + detail
	}
	if hint = strings.TrimSpace(hint); hint != "" {
		message += " " + hint
	}
	return VerificationFeedback{Status: status, Command: command, Message: message}, true
}

func verificationStatusPhrase(status string) string {
	switch status {
	case tools.VerificationStatusDenied:
		return "was denied"
	case tools.VerificationStatusTimedOut:
		return "timed out"
	case tools.VerificationStatusPassed:
		return "passed"
	case tools.VerificationStatusFailed:
		return "failed"
	default:
		return "finished with status " + status
	}
}

func (r *Runner) VerificationFeedbackForFinal(action Action) (VerificationFeedback, bool) {
	audit := r.FinalResponseAudit(action)
	return audit.VerificationFeedback()
}

func (r *Runner) FinalResponseAudit(action Action) FinalResponseAudit {
	return r.finalResponseAudit(action, r.requirementEvidenceAuditForAction(action))
}

func (r *Runner) finalResponseAudit(action Action, requirementAudit RequirementEvidenceAudit) FinalResponseAudit {
	action.FilesChanged = cleanStringList(action.FilesChanged)
	action.Verification = cleanStringList(action.Verification)
	finalOutcome := normalizeFinalResponseOutcome(action.Outcome)
	var verificationChecks []tools.VerificationCheck
	var operationalActions []OperationalAction
	toolFailures := 0
	if r != nil {
		verificationChecks = r.verificationChecks
		operationalActions = append([]OperationalAction(nil), r.operationalActions...)
		toolFailures = len(r.toolFailures)
	}
	verificationStatus, verificationMessage := finalVerificationStatus(action.FilesChanged, action.Verification, verificationChecks, r.VisualEvidence())
	audit := FinalResponseAudit{
		Outcome:            "pass",
		FinalOutcome:       finalOutcome,
		VerificationStatus: verificationStatus,
		RequirementStatus:  requirementAudit.Status,
		RequirementIssues:  len(requirementAudit.Issues),
		Message:            "Final response audit passed.",
		ToolFailures:       toolFailures,
		OperationalActions: len(operationalActions),
	}
	if len(action.FilesChanged) > 0 && len(verificationChecks) == 0 && (verificationStatus == "missing_after_changes" || verificationStatus == "reported_only") {
		audit.Outcome = "block"
		audit.Blocking = true
		audit.Message = finalAuditBlockingMessage(verificationStatus)
		return audit
	}
	if verificationStatus == "failed" {
		audit.Outcome = "warn"
		audit.Message = "Final response audit warning: verification evidence did not pass. The final response must present this as failed, timed out, denied, or blocked rather than completed. " + verificationMessage
		if finalOutcome == "completed" {
			audit.Outcome = "block"
			audit.Blocking = true
			audit.Message = "final_response outcome was completed, but verification evidence did not pass. Set outcome to failed, blocked, or partial and explain the failed, timed-out, or denied verification before calling final_response again. " + verificationMessage
		}
		return audit
	}
	if toolFailures > 0 {
		audit.Outcome = "warn"
		audit.Message = fmt.Sprintf("Final response audit warning: %d tool failure(s) occurred in this turn; the final response must not imply failed actions succeeded.", toolFailures)
	}
	if requirementAudit.Status == RequirementEvidenceStatusWarn && audit.Outcome == "pass" {
		audit.Outcome = "warn"
		audit.Code = "requirement_evidence_warn"
		audit.Message = "Final response audit warning: generated artifact evidence has requirement-relevant caveats. " + requirementEvidenceAuditMessage(requirementAudit)
	}
	if finalOutcome == "unknown" && r != nil && r.BrowserAvailable && r.browserToolsUsed && !r.browserWaitForUserUsed {
		audit.Outcome = "block"
		audit.Blocking = true
		audit.Code = "browser_wait_required"
		audit.Message = "final_response outcome was unknown after using the managed browser. If login, MFA, CAPTCHA, payment, or human judgment may unblock the browser task, call browser_wait_for_user instead of ending the turn. Otherwise set outcome to blocked, failed, partial, or completed and explain the concrete browser evidence."
		return audit
	}
	if finalOutcome == "completed" || finalOutcome == "partial" || finalOutcome == "unknown" {
		if blocking := r.qualityPlanTerminalBlock(finalOutcome, verificationChecks); blocking != nil {
			audit.Outcome = "block"
			audit.Blocking = true
			audit.Code = blocking.Code
			audit.Message = blocking.Message
			return audit
		}
	}
	if finalOutcome == "completed" {
		if op, ok := latestOperationalActionRequiringVerification(operationalActions); ok && len(verificationChecks) <= op.VerificationChecksBefore {
			audit.Outcome = "block"
			audit.Blocking = true
			audit.Message = fmt.Sprintf("final_response outcome was completed, but managed process action %q has no later verification check. Run a separate purpose=verify probe after the operation, such as list_processes for runtime liveness or a run_command probe against the service, or set outcome to blocked, failed, or partial and explain why verification is blocked before calling final_response again.", op.Action)
		}
	}
	return audit
}

func (r *Runner) qualityPlanTerminalBlock(finalOutcome string, verificationChecks []tools.VerificationCheck) *FinalResponseAudit {
	finalOutcome = normalizeFinalResponseOutcome(finalOutcome)
	if finalOutcome == "completed" {
		return r.qualityPlanCompletionBlock(verificationChecks)
	}
	if finalOutcome == "partial" {
		return nil
	}
	if finalOutcome != "unknown" {
		return nil
	}
	if r == nil {
		return nil
	}
	if r.qualityPlan == nil {
		return nil
	}
	if phase := firstUnverifiedQualityPlanPhase(r.qualityPlan.Phases); phase.Name != "" {
		return &FinalResponseAudit{
			Code:    "quality_plan_partial_unfinished",
			Message: fmt.Sprintf("final_response outcome was %s, but required quality plan phase %q is still %s. Continue with that phase now; use outcome blocked or failed only when work cannot continue for a concrete reason.", finalOutcome, phase.Name, qualityPlanPhaseStatusForMessage(phase.Status)),
		}
	}
	return nil
}

func (r *Runner) qualityPlanCompletionBlock(verificationChecks []tools.VerificationCheck) *FinalResponseAudit {
	if r == nil {
		return nil
	}
	if r.qualityPlan == nil {
		return nil
	}
	plan := r.qualityPlan
	if phase := firstUnverifiedQualityPlanPhase(plan.Phases); phase.Name != "" {
		return &FinalResponseAudit{
			Code:    "quality_plan_phase_unverified",
			Message: fmt.Sprintf("final_response outcome was completed, but quality plan phase %q is still %s. Mark planned phases verified with concrete evidence, skip them with a reason, or set outcome to partial/blocked/failed before calling final_response again.", phase.Name, qualityPlanPhaseStatusForMessage(phase.Status)),
		}
	}
	if phase := firstQualityPlanPhaseMissingEvidence(plan.Phases); phase.Name != "" {
		return &FinalResponseAudit{
			Code:    "quality_plan_phase_evidence_missing",
			Message: fmt.Sprintf("final_response outcome was completed, but quality plan phase %q is marked %s without evidence or a note. Add concrete phase evidence, add a skip reason, or set outcome to partial/blocked/failed before calling final_response again.", phase.Name, qualityPlanPhaseStatusForMessage(phase.Status)),
		}
	}
	if plan.RequiresRuntimeVerification && len(passedVerificationChecks(verificationChecks)) == 0 {
		return &FinalResponseAudit{
			Code:    "quality_plan_runtime_evidence_missing",
			Message: "final_response outcome was completed, but the quality plan requires runtime verification and no passing purpose=verify check is recorded. Run an appropriate runtime/build/test check, or use list_processes with purpose=verify for managed-process liveness, or set outcome to partial/blocked/failed and explain why runtime verification is unavailable.",
		}
	}
	if plan.RequiresTemporalVisualVerification && r.passingTemporalImageAnalyses == 0 {
		code := "quality_plan_temporal_visual_evidence_missing"
		message := "final_response outcome was completed, but the quality plan requires temporal visual verification and no passing analyze_image verdict with comparison_path is recorded. Capture or locate two observations separated in time, using capture_screenshot or browser_screenshot when available, run one focused analyze_image with purpose=verify, path, and comparison_path, or set outcome to partial/blocked/failed and explain why temporal visual verification is unavailable."
		if r.temporalImageAnalyses > 0 {
			code = "quality_plan_temporal_visual_evidence_not_passing"
			message = "final_response outcome was completed, but the quality plan requires temporal visual verification and the recorded analyze_image result with comparison_path did not return a passing verdict. Fix the visible issue and rerun one focused temporal check, or set outcome to partial/blocked/failed and explain the remaining visual defect."
		}
		return &FinalResponseAudit{
			Code:    code,
			Message: message,
		}
	}
	if plan.RequiresVisualVerification && r.passingImageAnalyses == 0 {
		code := "quality_plan_visual_evidence_missing"
		message := "final_response outcome was completed, but the quality plan requires visual verification and no passing analyze_image verdict is recorded. Capture or locate a screenshot/image, using capture_screenshot or browser_screenshot when available, and run one focused analyze_image check with purpose=verify, or set outcome to partial/blocked/failed and explain why visual verification is unavailable."
		if r.imageAnalyses > 0 {
			code = "quality_plan_visual_evidence_not_passing"
			message = "final_response outcome was completed, but the quality plan requires visual verification and the recorded analyze_image result did not return a passing verdict. Fix the visible issue and rerun one focused visual check, or set outcome to partial/blocked/failed and explain the remaining visual defect."
		}
		return &FinalResponseAudit{
			Code:    code,
			Message: message,
		}
	}
	return nil
}

func lcQualityPlanStatusKey(status string) string {
	status = strings.ToLower(strings.TrimSpace(status))
	status = strings.ReplaceAll(status, "-", "_")
	status = strings.ReplaceAll(status, " ", "_")
	return status
}

func (r *Runner) validateQualityPlanProgression(plan QualityPlan) tools.ToolResult {
	if phase, ok := firstOutOfOrderQualityPlanPhase(plan.Phases); ok {
		message := fmt.Sprintf("quality plan phases must advance one at a time; phase %q is %s before the previous phase is verified or skipped", phase.Name, qualityPlanPhaseStatusForMessage(phase.Status))
		return tools.ToolResult{Success: false, Error: message}
	}
	newCompleted := qualityPlanCompletedPrefix(plan.Phases)
	if r == nil || r.qualityPlan == nil {
		if phase := firstQualityPlanPhaseMissingEvidence(plan.Phases[:newCompleted]); phase.Name != "" {
			message := fmt.Sprintf("initial quality plan phase %q is %s but has no evidence; include concrete evidence for already completed phases, or start with that phase in_progress", phase.Name, qualityPlanPhaseStatusForMessage(phase.Status))
			return tools.ToolResult{Success: false, Error: message}
		}
		return tools.ToolResult{Success: true}
	}
	if len(plan.Phases) < len(r.qualityPlan.Phases) {
		message := fmt.Sprintf("quality plan cannot shrink from %d phases to %d while work is active; keep the phase list stable and advance phases one at a time", len(r.qualityPlan.Phases), len(plan.Phases))
		return tools.ToolResult{Success: false, Error: message}
	}
	if r.qualityPlan.RequiresRuntimeVerification && !plan.RequiresRuntimeVerification {
		message := "quality plan cannot turn off runtime verification after it was required; keep the requirement or finish partial/blocked/failed if evidence is unavailable"
		return tools.ToolResult{Success: false, Error: message}
	}
	if r.qualityPlan.RequiresVisualVerification && !plan.RequiresVisualVerification {
		message := "quality plan cannot turn off visual verification after it was required; keep the requirement or finish partial/blocked/failed if evidence is unavailable"
		return tools.ToolResult{Success: false, Error: message}
	}
	oldCompleted := qualityPlanCompletedPrefix(r.qualityPlan.Phases)
	if newCompleted > oldCompleted+1 {
		message := fmt.Sprintf("quality plan advanced %d phases at once; advance at most one phase per update after concrete evidence", newCompleted-oldCompleted)
		return tools.ToolResult{Success: false, Error: message}
	}
	return tools.ToolResult{Success: true}
}

func firstOutOfOrderQualityPlanPhase(phases []QualityPlanPhase) (QualityPlanPhase, bool) {
	stage := 0 // verified/skipped prefix, then at most one active phase, then planned tail.
	for _, phase := range phases {
		status := normalizeQualityPlanPhaseStatus(phase.Status)
		if status == "" {
			status = "planned"
		}
		switch stage {
		case 0:
			switch {
			case qualityPlanPhaseCompleteStatus(status):
				continue
			case qualityPlanPhaseActiveStatus(status):
				stage = 1
			case status == "planned":
				stage = 2
			}
		case 1:
			if status == "planned" {
				stage = 2
				continue
			}
			return phase, true
		default:
			if status != "planned" {
				return phase, true
			}
		}
	}
	return QualityPlanPhase{}, false
}

func qualityPlanCompletedPrefix(phases []QualityPlanPhase) int {
	completed := 0
	for _, phase := range phases {
		if !qualityPlanPhaseCompleteStatus(normalizeQualityPlanPhaseStatus(phase.Status)) {
			break
		}
		completed++
	}
	return completed
}

func qualityPlanPhaseCompleteStatus(status string) bool {
	return status == "verified" || status == "skipped"
}

func qualityPlanPhaseActiveStatus(status string) bool {
	switch status {
	case "in_progress", "implemented", "needs_repair":
		return true
	default:
		return false
	}
}

func firstUnverifiedQualityPlanPhase(phases []QualityPlanPhase) QualityPlanPhase {
	for _, phase := range phases {
		switch normalizeQualityPlanPhaseStatus(phase.Status) {
		case "verified", "skipped":
			continue
		default:
			if strings.TrimSpace(phase.Name) != "" {
				return phase
			}
		}
	}
	return QualityPlanPhase{}
}

func firstQualityPlanPhaseMissingEvidence(phases []QualityPlanPhase) QualityPlanPhase {
	for _, phase := range phases {
		switch normalizeQualityPlanPhaseStatus(phase.Status) {
		case "verified", "skipped":
			if len(cleanStringList(phase.Evidence)) == 0 && strings.TrimSpace(phase.Notes) == "" {
				if strings.TrimSpace(phase.Name) != "" {
					return phase
				}
			}
		}
	}
	return QualityPlanPhase{}
}

func qualityPlanPhaseStatusForMessage(status string) string {
	status = normalizeQualityPlanPhaseStatus(status)
	if status == "" {
		return "unverified"
	}
	return strings.ReplaceAll(status, "_", " ")
}

func latestOperationalActionRequiringVerification(actions []OperationalAction) (OperationalAction, bool) {
	for i := len(actions) - 1; i >= 0; i-- {
		action := actions[i]
		switch strings.TrimSpace(action.Action) {
		case string(ProcessActionStart), string(ProcessActionStop):
			return action, true
		}
	}
	return OperationalAction{}, false
}

func normalizeFinalResponseOutcome(outcome string) string {
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case "completed", "blocked", "failed", "partial":
		return strings.ToLower(strings.TrimSpace(outcome))
	default:
		return "unknown"
	}
}

func (a FinalResponseAudit) VerificationFeedback() (VerificationFeedback, bool) {
	if !a.Blocking {
		return VerificationFeedback{}, false
	}
	message := strings.TrimSpace(a.Message)
	if !strings.HasPrefix(message, "Verification feedback:") {
		message = "Verification feedback: " + message
	}
	return VerificationFeedback{Status: a.VerificationStatus, Message: message}, true
}

func finalAuditBlockingMessage(status string) string {
	switch status {
	case "reported_only":
		return "final_response reported verification, but no purpose=verify check has run. Run an appropriate verification command, or explain clearly why verification is blocked, then call final_response again."
	default:
		return "final_response listed changed files, but no purpose=verify check has run. Run an appropriate verification command, or explain clearly why verification is blocked, then call final_response again."
	}
}

func (f VerificationFeedback) ModelMessage() string {
	return strings.TrimSpace(f.Message)
}

func (r *Runner) WriteVerificationFeedback(feedback VerificationFeedback) error {
	return r.Session.Write(verificationFeedbackEvent(r.SessionID, feedback))
}

func (r *Runner) WriteFinalResponseAudit(audit FinalResponseAudit) error {
	if r == nil || r.Session == nil {
		return nil
	}
	return r.Session.Write(finalResponseAuditEvent(r.SessionID, audit))
}

func PatchFeedbackForResult(result tools.ToolResult) (PatchFeedback, bool) {
	if result.Success || result.PatchFailure == nil {
		return PatchFeedback{}, false
	}
	failure := result.PatchFailure
	target := firstNonEmpty(failure.Path, "patch")
	message := "Patch feedback: " + target + " failed during " + firstNonEmpty(failure.Stage, "apply_patch") + ": " + firstNonEmpty(failure.Message, result.Error)
	if hint := strings.TrimSpace(failure.Hint); hint != "" {
		message += ". " + hint
	}
	return PatchFeedback{
		Stage:          failure.Stage,
		Path:           failure.Path,
		Message:        message,
		SuggestedReads: append([]tools.ReadSuggestion(nil), failure.SuggestedReads...),
	}, true
}

func (f PatchFeedback) ModelMessage() string {
	return strings.TrimSpace(f.Message)
}

func PatchRetryGuidance(feedback PatchFeedback, repeatCount int) string {
	message := strings.TrimSpace(feedback.Message)
	if message == "" || repeatCount < 2 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Patch retry guidance: the same patch feedback has repeated %d times. Stop retrying the same patch unchanged.", repeatCount)
	if len(feedback.SuggestedReads) > 0 {
		b.WriteString(" First call ")
		b.WriteString(formatReadSuggestionsForModel(feedback.SuggestedReads))
		b.WriteString(" to refresh exact current lines.")
	} else {
		b.WriteString(" Re-read the affected file before another patch attempt.")
	}
	b.WriteString(" Then retry with a smaller hunk that preserves current unchanged context, use replace_lines when exact current line numbers are known, or use replace_text with exact old_text copied from the current file for a small literal edit.")
	return b.String()
}

func (r *Runner) WritePatchFeedback(feedback PatchFeedback) error {
	return r.Session.Write(patchFeedbackEvent(r.SessionID, feedback))
}

func formatReadSuggestionsForModel(suggestions []tools.ReadSuggestion) string {
	calls := make([]string, 0, len(suggestions))
	for _, suggestion := range suggestions {
		if strings.TrimSpace(suggestion.Path) == "" || suggestion.Offset <= 0 || suggestion.Limit <= 0 {
			continue
		}
		calls = append(calls, fmt.Sprintf(`read_file {"path":%q,"offset":%d,"limit":%d}`, suggestion.Path, suggestion.Offset, suggestion.Limit))
		if len(calls) >= 2 {
			break
		}
	}
	if len(calls) == 0 {
		return "read_file on the affected range"
	}
	return strings.Join(calls, " and ")
}

type commandArgs struct {
	Command          string   `json:"command"`
	Argv             []string `json:"argv"`
	CWD              string   `json:"cwd"`
	Shell            bool     `json:"shell"`
	TimeoutMS        int      `json:"timeout_ms"`
	Purpose          string   `json:"purpose"`
	AdminScope       string   `json:"admin_scope"`
	AllowedExitCodes []int    `json:"allowed_exit_codes"`
}

type processArgs struct {
	Command         string `json:"command"`
	ProjectPath     string `json:"project_path"`
	CWD             string `json:"cwd"`
	ProcessID       string `json:"process_id"`
	Name            string `json:"name"`
	Purpose         string `json:"purpose"`
	CreateNew       bool   `json:"create_new"`
	ReplaceExisting bool   `json:"replace_existing"`
}

type patchArgs struct {
	Patch string `json:"patch"`
}

type planArgs struct {
	Items []tools.PlanItem `json:"items"`
}

func (p *planArgs) UnmarshalJSON(raw []byte) error {
	var args struct {
		Items json.RawMessage `json:"items"`
		Todos json.RawMessage `json:"todos"`
		Plan  json.RawMessage `json:"plan"`
	}
	decoder := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("multiple JSON values")
		}
		return err
	}

	var provided []string
	if len(args.Items) > 0 {
		items, err := parsePlanItemsJSON(args.Items, "items")
		if err != nil {
			return err
		}
		provided = append(provided, "items")
		p.Items = items
	}
	if len(args.Todos) > 0 {
		items, err := parsePlanItemsJSON(args.Todos, "todos")
		if err != nil {
			return err
		}
		provided = append(provided, "todos")
		p.Items = items
	}
	if len(args.Plan) > 0 {
		items, err := parsePlanItemsJSON(args.Plan, "plan")
		if err != nil {
			return err
		}
		provided = append(provided, "plan")
		p.Items = items
	}
	switch len(provided) {
	case 0:
		return fmt.Errorf(`missing plan items; expected {"items":[{"step":"Inspect","status":"in_progress"}]}`)
	case 1:
		return nil
	default:
		return fmt.Errorf(`provide only one of "items", "todos", or "plan" for update_plan; got %s`, strings.Join(provided, ", "))
	}
}

func parsePlanItemsJSON(raw json.RawMessage, field string) ([]tools.PlanItem, error) {
	raw = bytes.TrimSpace(raw)
	var items []tools.PlanItem
	if len(raw) > 0 && raw[0] == '"' {
		var encoded string
		if err := json.Unmarshal(raw, &encoded); err != nil {
			return nil, fmt.Errorf("%s must be an array of plan items or a JSON-encoded array string: %w", field, err)
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(encoded)), &items); err != nil {
			return nil, fmt.Errorf("%s string must contain a JSON array of plan items: %w", field, err)
		}
		return items, nil
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("%s must be an array of plan items: %w", field, err)
	}
	return items, nil
}

type readFileArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

type listFilesArgs struct {
	Path          string `json:"path"`
	Glob          string `json:"glob"`
	MaxEntries    int    `json:"max_entries"`
	IncludeHidden bool   `json:"include_hidden"`
	CaseSensitive *bool  `json:"case_sensitive"`
}

type repoOverviewArgs struct {
	Path          string `json:"path"`
	MaxFiles      int    `json:"max_files"`
	IncludeHidden bool   `json:"include_hidden"`
}

type searchArgs struct {
	Query         string `json:"query"`
	Path          string `json:"path"`
	FileGlob      string `json:"file_glob"`
	MaxMatches    int    `json:"max_matches"`
	ContextBefore *int   `json:"context_before"`
	ContextAfter  *int   `json:"context_after"`
	IncludeHidden bool   `json:"include_hidden"`
	OutputMode    string `json:"output_mode"`
	Intent        string `json:"intent"`
}

type webSearchArgs struct {
	Query       string `json:"query"`
	MaxResults  int    `json:"max_results"`
	Site        string `json:"site"`
	RecencyDays int    `json:"recency_days"`
}

type browserNavigateArgs struct {
	URL string `json:"url"`
}

type browserSnapshotArgs struct {
	MaxChars int `json:"max_chars"`
}

type browserRefArgs struct {
	Ref string `json:"ref"`
}

type browserFillArgs struct {
	Ref   string `json:"ref"`
	Value string `json:"value"`
}

type browserPressArgs struct {
	Key string `json:"key"`
}

type browserFileUploadArgs struct {
	Paths []string `json:"paths"`
}

type browserScreenshotArgs struct {
	Path string `json:"path"`
}

type browserWaitForUserArgs struct {
	Message string `json:"message"`
	URL     string `json:"url"`
}

type requestUserCommandArgs struct {
	Command string `json:"command"`
	CWD     string `json:"cwd"`
	Reason  string `json:"reason"`
}

type fileOutlineArgs struct {
	Path string `json:"path"`
}

type moduleOutlineArgs struct {
	Path          string `json:"path"`
	FileGlob      string `json:"file_glob"`
	MaxFiles      int    `json:"max_files"`
	IncludeHidden bool   `json:"include_hidden"`
}

type scoutFilesArgs struct {
	Question        string `json:"question"`
	Path            string `json:"path"`
	FileGlob        string `json:"file_glob"`
	MaxFiles        int    `json:"max_files"`
	MaxLinesPerFile int    `json:"max_lines_per_file"`
	IncludeHidden   bool   `json:"include_hidden"`
}

type loadSkillArgs struct {
	Name string `json:"name"`
}

type listLCRQueriesArgs struct {
	Domain string `json:"domain"`
}

type describeLCRQueryArgs struct {
	Name string `json:"name"`
}

type runLCRQueryArgs struct {
	Query     string          `json:"query"`
	Arguments json.RawMessage `json:"arguments"`
}

type listControlCapabilitiesArgs struct {
	Domain string `json:"domain"`
}

type describeControlCapabilityArgs struct {
	Name string `json:"name"`
}

type proposeControlOperationArgs struct {
	ResumeOnSuccess bool            `json:"resume_on_success"`
	Capability      string          `json:"capability"`
	Arguments       json.RawMessage `json:"arguments"`
	RequestID       string          `json:"request_id"`
}

type getControlOperationArgs struct {
	OperationID string `json:"operation_id"`
}

func DecodeFinalResponseArgs(raw json.RawMessage) (Action, error) {
	var args finalResponseArgs
	if err := decodeStrictJSON(raw, &args); err != nil {
		return Action{}, err
	}
	return Action{
		Type:         "final_response",
		Summary:      args.Summary,
		Outcome:      args.Outcome,
		FilesChanged: args.FilesChanged,
		Verification: args.Verification,
	}, nil
}

func decodeToolArgs(tool string, raw json.RawMessage, dst any) (tools.ToolResult, bool) {
	if err := decodeStrictJSON(raw, dst); err != nil {
		return tools.ToolResult{
			Success: false,
			Error:   FormatInvalidToolArgumentsError(tool, err),
		}, false
	}
	return tools.ToolResult{}, true
}

// FormatInvalidToolArgumentsError returns a model-facing decode error with any
// tool-specific recovery hint appended.
func FormatInvalidToolArgumentsError(tool string, err error) string {
	tool = strings.TrimSpace(tool)
	return fmt.Sprintf("invalid %s arguments: %v", firstNonEmpty(tool, "tool"), toolArgumentErrorHint(tool, err))
}

func toolArgumentErrorHint(tool string, err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	switch tool {
	case "update_plan":
		if strings.Contains(msg, "unknown field") || strings.Contains(msg, "missing plan items") {
			return msg + `; expected {"items":[{"step":"Inspect","status":"pending|in_progress|completed"}]}; legacy aliases "todos" and "plan" are also accepted`
		}
	case "update_quality_plan":
		if strings.Contains(msg, "unknown field") || strings.Contains(msg, "cannot unmarshal") {
			return msg + `; expected {"artifact_type":"game","requires_runtime_verification":true,"requires_visual_verification":true,"phases":[{"name":"Scene setup","status":"in_progress","acceptance":["ground visible"],"evidence":[]}]}; phase fields are name, status, acceptance, evidence, and notes`
		}
	case "final_response":
		if strings.Contains(msg, "unknown field") || strings.Contains(msg, "cannot unmarshal") {
			return msg + `; expected {"summary":"complete user-facing answer","outcome":"completed|blocked|failed|partial","files_changed":[],"verification":["check or not-run reason"]}`
		}
	}
	return msg
}

func decodeStrictJSON(raw json.RawMessage, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("multiple JSON values")
		}
		return err
	}
	return nil
}

func Load(path string) ([]Action, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var actions []Action
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var action Action
		if err := json.Unmarshal(line, &action); err != nil {
			return nil, err
		}
		actions = append(actions, action)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return actions, nil
}

func (r *Runner) Run(ctx context.Context, actions []Action) error {
	if err := r.Session.Write(session.Event{
		"type":       "user_message",
		"session_id": r.SessionID,
		"origin":     "initial_prompt",
		"message":    r.Prompt,
	}); err != nil {
		return err
	}
	if objective := strings.TrimSpace(r.Prompt); objective != "" {
		if err := r.Session.Write(session.Event{
			"type":       "active_objective",
			"session_id": r.SessionID,
			"objective":  objective,
		}); err != nil {
			return err
		}
	}
	for _, action := range actions {
		switch action.Type {
		case "tool_call":
			result, err := r.RunTool(ctx, action)
			if err != nil {
				if feedback, ok := PatchFeedbackForResult(result); ok {
					_ = r.WritePatchFeedback(feedback)
				}
				if feedback, ok := r.VerificationFeedbackForResult(result); ok {
					_ = r.WriteVerificationFeedback(feedback)
				}
				_ = r.Session.Write(session.Event{
					"type":       "turn_aborted",
					"session_id": r.SessionID,
					"reason":     err.Error(),
				})
				return err
			}
		case "final_response":
			return r.Final(action)
		default:
			err := fmt.Errorf("unsupported script action type: %s", action.Type)
			_ = r.Session.Write(session.Event{
				"type":       "turn_aborted",
				"session_id": r.SessionID,
				"reason":     err.Error(),
			})
			return err
		}
	}
	err := fmt.Errorf("script ended without final_response")
	_ = r.Session.Write(session.Event{
		"type":       "turn_aborted",
		"session_id": r.SessionID,
		"reason":     err.Error(),
	})
	return err
}

func commandSpecFromArgs(args commandArgs) (tools.CommandSpec, tools.ToolResult, bool) {
	argv := cleanCommandArgv(args.Argv)
	command := strings.TrimSpace(args.Command)
	switch {
	case len(argv) == 0 && command == "":
		return tools.CommandSpec{}, invalidRunCommandArguments("provide exactly one of argv or command"), false
	case len(argv) > 0 && command != "":
		return tools.CommandSpec{}, invalidRunCommandArguments("provide either argv or command, not both; use argv for simple commands such as [\"git\",\"init\"], or command only for shell syntax"), false
	case len(argv) > 0 && args.Shell:
		return tools.CommandSpec{}, invalidRunCommandArguments("shell is only valid with command; omit shell when using argv"), false
	}
	return tools.CommandSpec{
		Command:          command,
		Argv:             argv,
		CWD:              args.CWD,
		Shell:            command != "" || args.Shell,
		TimeoutMS:        args.TimeoutMS,
		Purpose:          args.Purpose,
		AdminScope:       args.AdminScope,
		AllowedExitCodes: args.AllowedExitCodes,
	}, tools.ToolResult{}, true
}

func invalidRunCommandArguments(message string) tools.ToolResult {
	return tools.ToolResult{Success: false, Error: "invalid run_command arguments: " + strings.TrimSpace(message)}
}

func (r *Runner) RunTool(ctx context.Context, action Action) (tools.ToolResult, error) {
	if err := r.Session.Write(session.Event{
		"type":       "tool_call",
		"session_id": r.SessionID,
		"tool":       action.Tool,
		"args":       json.RawMessage(action.Args),
	}); err != nil {
		return tools.ToolResult{}, err
	}

	var result tools.ToolResult
	browserTool := isBrowserTool(action.Tool)
	if browserTool {
		r.browserToolsUsed = true
		if err := r.writeBrowserActivityEvent("browser_activity_started", action.Tool, nil); err != nil {
			return tools.ToolResult{}, err
		}
	}
	switch action.Tool {
	case "list_lcr_queries":
		var args listLCRQueriesArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		if r.LCRQueries == nil {
			result = tools.ToolResult{Success: false, Error: "LCR queries are not available for this LCAgent run"}
			break
		}
		report, err := agentquery.ListReport(args.Domain, r.LCRQueries.Scope(), true)
		result = lcrQueryToolResult(report, err)
	case "describe_lcr_query":
		var args describeLCRQueryArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		if r.LCRQueries == nil {
			result = tools.ToolResult{Success: false, Error: "LCR queries are not available for this LCAgent run"}
			break
		}
		report, err := agentquery.DescribeReport(args.Name, r.LCRQueries.Scope(), "run_lcr_query")
		result = lcrQueryToolResult(report, err)
	case "run_lcr_query":
		var args runLCRQueryArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		if r.LCRQueries == nil {
			result = tools.ToolResult{Success: false, Error: "LCR queries are not available for this LCAgent run"}
			break
		}
		report, err := r.LCRQueries.Execute(ctx, agentquery.Name(strings.TrimSpace(args.Query)), args.Arguments)
		result = lcrQueryToolResult(report, err)
	case ownerboard.ToolName:
		w := r.LCRBriefs
		if w == nil || w.Store == nil || r.ReadOnlyTools {
			result = tools.ToolResult{Success: false, Error: "managed conversation required"}
			break
		}
		var req ownerboard.Request
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &req); !ok {
			result = invalid
			break
		}
		report, err := w.Store.ManageOwnerCard(ctx, w.CheckoutPath, w.Provider, w.SessionKey, req, r.LCRQueries.Scope() == agentquery.ScopePortfolio)
		result = lcrQueryToolResult(report, err)
	case projectbrief.ToolName:
		if r.LCRBriefs == nil {
			result = tools.ToolResult{Success: false, Error: "project briefs require a managed project session"}
			break
		}
		var input lcrmodel.ProjectBriefText
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &input); !ok {
			result = invalid
			break
		}
		report, err := r.LCRBriefs.Record(ctx, input)
		result = lcrQueryToolResult(report, err)
	case "list_control_capabilities":
		var args listControlCapabilitiesArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		if r.LCRControls == nil {
			result = tools.ToolResult{Success: false, Error: "LCR controls are not available for this LCAgent run"}
			break
		}
		report, err := r.LCRControls.List(args.Domain)
		result = lcrQueryToolResult(report, err)
	case "describe_control_capability":
		var args describeControlCapabilityArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		if r.LCRControls == nil {
			result = tools.ToolResult{Success: false, Error: "LCR controls are not available for this LCAgent run"}
			break
		}
		report, err := r.LCRControls.Describe(args.Name)
		result = lcrQueryToolResult(report, err)
	case "propose_control_operation":
		var args proposeControlOperationArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		if r.LCRControls == nil {
			result = tools.ToolResult{Success: false, Error: "LCR controls are not available for this LCAgent run"}
			break
		}
		report, err := r.LCRControls.Propose(ctx, args.Capability, args.Arguments, args.RequestID, args.ResumeOnSuccess)
		result = lcrQueryToolResult(report, err)
	case "get_control_operation":
		var args getControlOperationArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		if r.LCRControls == nil {
			result = tools.ToolResult{Success: false, Error: "LCR controls are not available for this LCAgent run"}
			break
		}
		report, err := r.LCRControls.Get(ctx, args.OperationID)
		result = lcrQueryToolResult(report, err)
	case "read_file":
		var args readFileArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = r.Files.Read(args.Path, args.Offset, args.Limit)
	case "list_files":
		var args listFilesArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = r.Files.ListWithOptions(args.Path, args.Glob, args.MaxEntries, tools.ListOptions{IncludeHidden: args.IncludeHidden, CaseSensitive: args.CaseSensitive})
	case "repo_overview":
		var args repoOverviewArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = r.Files.RepoOverview(args.Path, tools.RepoOverviewOptions{MaxFiles: args.MaxFiles, IncludeHidden: args.IncludeHidden})
	case "search":
		var args searchArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		var err error
		result, err = r.runSearch(ctx, args)
		if err != nil {
			return tools.ToolResult{}, err
		}
	case "scout_files":
		var args scoutFilesArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		var err error
		result, err = r.runScoutFiles(ctx, args)
		if err != nil {
			return tools.ToolResult{}, err
		}
	case "list_project_todos":
		var args listProjectTodosArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		if r.ProjectTodos == nil || !todocapture.NormalizeCaptureMode(r.TodoCaptureMode).Enabled() {
			result = tools.ToolResult{Success: false, Error: "project TODO tools are not available for this LCAgent run"}
			break
		}
		var err error
		result, err = r.ProjectTodos.RequestProjectTodo(ctx, ProjectTodoRequest{
			SessionID: r.SessionID,
			Action:    todocapture.ActionList,
		})
		if err != nil {
			return tools.ToolResult{}, err
		}
	case "add_project_todo":
		var args addProjectTodoArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		if r.ProjectTodos == nil || !todocapture.NormalizeCaptureMode(r.TodoCaptureMode).Enabled() {
			result = tools.ToolResult{Success: false, Error: "project TODO tools are not available for this LCAgent run"}
			break
		}
		kind, err := todocapture.ParseCaptureKind(string(args.CaptureKind))
		if err != nil {
			result = tools.ToolResult{Success: false, Error: err.Error()}
			break
		}
		if !todocapture.NormalizeCaptureMode(r.TodoCaptureMode).Allows(kind) {
			result = tools.ToolResult{Success: false, Error: fmt.Sprintf("capture kind %q is not allowed in %s mode", kind, todocapture.NormalizeCaptureMode(r.TodoCaptureMode))}
			break
		}
		result, err = r.ProjectTodos.RequestProjectTodo(ctx, ProjectTodoRequest{
			SessionID:      r.SessionID,
			Action:         todocapture.ActionAdd,
			Text:           strings.TrimSpace(args.Text),
			CaptureKind:    kind,
			ReviewRevision: strings.TrimSpace(args.ReviewRevision),
		})
		if err != nil {
			return tools.ToolResult{}, err
		}
	case "view_image":
		var args struct {
			Path     string `json:"path"`
			Question string `json:"question"`
		}
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		question := strings.TrimSpace(args.Question)
		if question == "" {
			question = "Describe the visible content relevant to the user's request, including any uncertainty."
		}
		var err error
		result, err = r.runAnalyzeImage(ctx, analyzeImageArgs{Path: args.Path, Question: question, Purpose: tools.CommandPurposeInspect})
		if err != nil {
			return tools.ToolResult{}, err
		}
	case "analyze_image":
		var args analyzeImageArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		var err error
		result, err = r.runAnalyzeImage(ctx, args)
		if err != nil {
			return tools.ToolResult{}, err
		}
	case "capture_screenshot":
		var args captureScreenshotArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = r.runCaptureScreenshot(ctx, args)
	case "update_quality_plan":
		var args qualityPlanArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		plan, planResult := normalizeQualityPlan(QualityPlan(args))
		if !planResult.Success {
			result = planResult
			break
		}
		if planResult := r.validateQualityPlanProgression(plan); !planResult.Success {
			result = planResult
			break
		}
		r.qualityPlan = &plan
		r.qualityPlanUpdates++
		result = tools.ToolResult{Success: true, Output: formatQualityPlanResult(plan)}
		if err := r.Session.Write(session.Event{
			"type":                                  "quality_plan_update",
			"session_id":                            r.SessionID,
			"update":                                r.qualityPlanUpdates,
			"artifact_type":                         plan.ArtifactType,
			"requires_runtime_verification":         plan.RequiresRuntimeVerification,
			"requires_visual_verification":          plan.RequiresVisualVerification,
			"requires_temporal_visual_verification": plan.RequiresTemporalVisualVerification,
			"phases":                                plan.Phases,
			"notes":                                 plan.Notes,
		}); err != nil {
			return tools.ToolResult{}, err
		}
	case "web_search":
		var args webSearchArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		if !r.WebSearchOn {
			result = tools.ToolResult{Success: false, Error: "web_search is not configured for this LCAgent run"}
			break
		}
		result = r.WebSearch.Search(ctx, args.Query, args.MaxResults, args.Site, args.RecencyDays)
	case "browser_navigate", "browser_snapshot", "browser_click", "browser_fill", "browser_press", "browser_file_upload", "browser_screenshot", "browser_current_page":
		if invalid, ok := validateBrowserToolArgs(action.Tool, action.Args); !ok {
			result = invalid
			break
		}
		if !r.BrowserAvailable {
			result = tools.ToolResult{Success: false, Error: "browser tools are not available for this LCAgent run"}
			break
		}
		if r.Browser == nil {
			result = tools.ToolResult{Success: false, Error: "managed browser runtime is not configured for this LCAgent run"}
			break
		}
		result = r.Browser.RunBrowserTool(ctx, action.Tool, action.Args)
		if action.Tool == "browser_screenshot" {
			result = validateBrowserScreenshotResult(result)
		}
	case "browser_wait_for_user":
		r.browserWaitForUserUsed = true
		var args browserWaitForUserArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = r.runBrowserWaitForUser(ctx, args)
	case "request_user_command":
		var args requestUserCommandArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = r.runUserCommandRequest(ctx, args)
	case "file_outline":
		var args fileOutlineArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = r.Files.Outline(args.Path)
	case "module_outline":
		var args moduleOutlineArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = r.Files.ModuleOutlineWithOptions(args.Path, args.FileGlob, args.MaxFiles, tools.ModuleOutlineOptions{IncludeHidden: args.IncludeHidden})
	case "load_skill":
		var args loadSkillArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		loaded, err := r.Skills.Load(args.Name)
		if err != nil {
			result = tools.ToolResult{Success: false, Error: err.Error()}
			break
		}
		result = tools.ToolResult{Success: true, Output: formatLoadedSkill(loaded), Truncated: loaded.Truncated}
		if err := r.Session.Write(session.Event{
			"type":        "skill_loaded",
			"session_id":  r.SessionID,
			"name":        loaded.Skill.Name,
			"source":      loaded.Skill.Source,
			"path":        loaded.Skill.Path,
			"description": loaded.Skill.Description,
			"truncated":   loaded.Truncated,
		}); err != nil {
			return tools.ToolResult{}, err
		}
	case "run_command":
		var args commandArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		spec, invalid, ok := commandSpecFromArgs(args)
		if !ok {
			result = invalid
			break
		}
		result = r.runCommandWithApproval(ctx, spec)
		if strings.EqualFold(result.Purpose, tools.CommandPurposeVerify) {
			check := tools.VerificationCheckFromResult(result)
			r.verificationChecks = append(r.verificationChecks, check)
			if err := r.Session.Write(verificationCheckEvent(r.SessionID, check)); err != nil {
				return tools.ToolResult{}, err
			}
		}
	case "start_process":
		var args processArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		spec := tools.CommandSpec{
			Command: strings.TrimSpace(args.Command),
			CWD:     strings.TrimSpace(args.CWD),
			Shell:   true,
		}
		if spec.Command == "" {
			result = tools.ToolResult{Success: false, Error: "start_process command is required"}
			break
		}
		approvalCWD := spec.CWD
		if strings.TrimSpace(approvalCWD) == "" {
			approvalCWD = strings.TrimSpace(args.ProjectPath)
		}
		approvalSpec := spec
		approvalSpec.CWD = approvalCWD
		result = r.runProcessWithApproval(ctx, ProcessRequest{
			SessionID:       r.SessionID,
			Action:          ProcessActionStart,
			ProjectPath:     strings.TrimSpace(args.ProjectPath),
			Command:         spec.Command,
			CWD:             spec.CWD,
			Name:            strings.TrimSpace(args.Name),
			Purpose:         args.Purpose,
			CreateNew:       args.CreateNew,
			ReplaceExisting: args.ReplaceExisting,
		}, approvalSpec, "start_process")
	case "list_processes":
		var args processArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = r.runProcess(ctx, ProcessRequest{
			SessionID:   r.SessionID,
			Action:      ProcessActionList,
			ProjectPath: strings.TrimSpace(args.ProjectPath),
			Purpose:     args.Purpose,
		})
	case "stop_process":
		var args processArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = r.runProcess(ctx, ProcessRequest{
			SessionID:   r.SessionID,
			Action:      ProcessActionStop,
			ProjectPath: strings.TrimSpace(args.ProjectPath),
			ProcessID:   strings.TrimSpace(args.ProcessID),
			Purpose:     args.Purpose,
		})
	case "apply_patch":
		var args patchArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = r.Patch.Apply(args.Patch)
	case "create_file":
		var args createFileArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = tools.TextEditor{Workspace: r.Patch.Workspace}.CreateFile(tools.CreateFileSpec{
			Path:    args.Path,
			Content: args.Content,
		})
	case "replace_file":
		var args replaceFileArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = tools.TextEditor{Workspace: r.Patch.Workspace}.ReplaceFile(tools.ReplaceFileSpec{
			Path:           args.Path,
			Content:        args.Content,
			ExpectedSHA256: args.ExpectedSHA256,
		})
	case "replace_text":
		var args replaceTextArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = tools.TextEditor{Workspace: r.Patch.Workspace}.ReplaceText(tools.ReplaceTextSpec{
			Path:                 args.Path,
			OldText:              args.OldText,
			NewText:              args.NewText,
			ExpectedReplacements: args.ExpectedReplacements,
		})
	case "replace_lines":
		var args replaceLinesArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = tools.TextEditor{Workspace: r.Patch.Workspace}.ReplaceLines(tools.ReplaceLinesSpec{
			Path:              args.Path,
			StartLine:         args.StartLine,
			EndLine:           args.EndLine,
			NewText:           args.NewText,
			ExpectedFirstLine: args.ExpectedFirstLine,
			ExpectedLastLine:  args.ExpectedLastLine,
		})
	case "update_plan":
		var args planArgs
		if invalid, ok := decodeToolArgs(action.Tool, action.Args, &args); !ok {
			result = invalid
			break
		}
		result = tools.ToolResult{Success: true, Output: "plan updated"}
		if err := r.Session.Write(session.Event{
			"type":       "plan_update",
			"session_id": r.SessionID,
			"items":      args.Items,
		}); err != nil {
			return tools.ToolResult{}, err
		}
	default:
		result = tools.ToolResult{Success: false, Error: "unsupported tool: " + action.Tool}
	}

	if action.Tool == "apply_patch" || action.Tool == "create_file" || action.Tool == "replace_file" || action.Tool == "replace_text" || action.Tool == "replace_lines" {
		r.recordEditSummary(result.PatchSummary)
		if len(result.FilesTouched) > 0 {
			r.fileTouchEvents++
			r.filesTouched = appendCleanUniqueStrings(r.filesTouched, result.FilesTouched...)
			if err := r.Session.Write(session.Event{
				"type":       "files_touched",
				"session_id": r.SessionID,
				"files":      result.FilesTouched,
			}); err != nil {
				return tools.ToolResult{}, err
			}
		}
		if result.PatchSummary != nil || strings.TrimSpace(result.DiffSummary) != "" {
			if err := r.Session.Write(session.Event{
				"type":          "patch_diff_summary",
				"session_id":    r.SessionID,
				"files":         result.FilesTouched,
				"summary":       result.DiffSummary,
				"patch_summary": result.PatchSummary,
			}); err != nil {
				return tools.ToolResult{}, err
			}
		}
	}

	if result.Denied {
		if err := r.Session.Write(session.Event{
			"type":       "permission_denied",
			"session_id": r.SessionID,
			"tool":       action.Tool,
			"reason":     firstNonEmpty(result.DenialReason, result.Error),
		}); err != nil {
			return tools.ToolResult{}, err
		}
	}

	if browserTool {
		if page := browserPageFromToolResult(result); page != nil {
			if err := r.Session.Write(page.event(r.SessionID)); err != nil {
				return tools.ToolResult{}, err
			}
		}
		if err := r.writeBrowserActivityEvent("browser_activity_finished", action.Tool, &result); err != nil {
			return tools.ToolResult{}, err
		}
	}
	if result.Success && isInspectionEvidenceTool(action.Tool) {
		r.inspectionEvidence++
	}

	if err := r.Session.Write(session.Event{
		"type":       "tool_result",
		"session_id": r.SessionID,
		"tool":       action.Tool,
		"result":     result,
	}); err != nil {
		return tools.ToolResult{}, err
	}
	if !result.Success {
		r.toolFailures = append(r.toolFailures, result)
		return result, fmt.Errorf("%s failed: %s", action.Tool, result.Error)
	}
	return result, nil
}

func lcrQueryToolResult(report map[string]any, err error) tools.ToolResult {
	if err != nil {
		return tools.ToolResult{Success: false, Error: err.Error()}
	}
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return tools.ToolResult{Success: false, Error: fmt.Sprintf("encode LCR query result: %v", err)}
	}
	return tools.ToolResult{Success: true, Output: string(encoded)}
}

func (r *Runner) runCaptureScreenshot(ctx context.Context, args captureScreenshotArgs) tools.ToolResult {
	path, err := r.captureScreenshotPath(args.Path)
	if err != nil {
		return tools.ToolResult{Success: false, Error: err.Error()}
	}
	delay := time.Duration(clampScreenshotDelayMS(args.DelayMS)) * time.Millisecond
	capturer := r.DesktopScreenshot
	if capturer == nil {
		capturer = osDesktopScreenshotRunner{}
	}
	result := capturer.CaptureScreenshot(ctx, path, delay)
	result = validateScreenshotArtifactResult(result, "capture_screenshot")
	if result.Success {
		if strings.TrimSpace(result.Output) == "" {
			result.Output = "status: screenshot\nartifact: " + result.ArtifactPath + "\n"
		}
		if r.Session != nil {
			_ = r.Session.Write(session.Event{
				"type":       "screenshot_artifact",
				"session_id": r.SessionID,
				"tool":       "capture_screenshot",
				"path":       result.ArtifactPath,
			})
		}
	}
	return result
}

func (r *Runner) captureScreenshotPath(raw string) (string, error) {
	dir := strings.TrimSpace(r.ArtifactsDir)
	if dir == "" {
		return "", fmt.Errorf("capture_screenshot artifact directory is not configured")
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return "", err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return filepath.Join(absDir, fmt.Sprintf("desktop-screenshot-%d.png", time.Now().UnixNano())), nil
	}
	var target string
	if filepath.IsAbs(raw) {
		target = filepath.Clean(raw)
		if !pathWithin(absDir, target) {
			return "", fmt.Errorf("capture_screenshot path must stay inside the session artifact directory: %s", raw)
		}
	} else {
		clean := filepath.Clean(raw)
		if clean == "." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) || clean == ".." {
			return "", fmt.Errorf("capture_screenshot path escapes the session artifact directory: %s", raw)
		}
		target = filepath.Join(absDir, clean)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}
	return target, nil
}

func clampScreenshotDelayMS(delay int) int {
	switch {
	case delay < 0:
		return 0
	case delay > 5000:
		return 5000
	default:
		return delay
	}
}

func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}

type osDesktopScreenshotRunner struct{}

func (osDesktopScreenshotRunner) CaptureScreenshot(ctx context.Context, path string, delay time.Duration) tools.ToolResult {
	if delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return tools.ToolResult{Success: false, Error: ctx.Err().Error(), ArtifactPath: path}
		case <-timer.C:
		}
	}
	if runtime.GOOS != "darwin" {
		return tools.ToolResult{Success: false, Error: "capture_screenshot is only implemented for macOS desktop sessions in this build", ArtifactPath: path}
	}
	cmd := exec.CommandContext(ctx, "/usr/sbin/screencapture", "-x", path)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return tools.ToolResult{Success: false, Error: ctx.Err().Error(), ArtifactPath: path}
	}
	if err != nil {
		detail := strings.TrimSpace(string(output))
		if detail != "" {
			return tools.ToolResult{Success: false, Error: fmt.Sprintf("desktop screenshot failed: %v: %s", err, detail), ArtifactPath: path}
		}
		return tools.ToolResult{Success: false, Error: fmt.Sprintf("desktop screenshot failed: %v", err), ArtifactPath: path}
	}
	return tools.ToolResult{
		Success:      true,
		Output:       "status: screenshot\nartifact: " + path + "\n",
		ArtifactPath: path,
	}
}

func (r *Runner) runBrowserWaitForUser(ctx context.Context, args browserWaitForUserArgs) tools.ToolResult {
	message := strings.TrimSpace(args.Message)
	if message == "" {
		return tools.ToolResult{Success: false, Error: "browser_wait_for_user message is required"}
	}
	if !r.BrowserAvailable {
		return tools.ToolResult{Success: false, Error: "browser tools are not available for this LCAgent run"}
	}
	if r.SteerMessages == nil {
		return tools.ToolResult{Success: false, Error: "browser user handoff is not available for this LCAgent run"}
	}
	page := browserPageEvent{URL: strings.TrimSpace(args.URL), Fresh: true}
	if page.URL == "" && r.Browser != nil {
		current := r.Browser.RunBrowserTool(ctx, "browser_current_page", json.RawMessage(`{}`))
		if parsed := browserPageFromToolResult(current); parsed != nil {
			page = *parsed
		}
	}
	event := session.Event{
		"type":        "browser_waiting_for_user",
		"session_id":  r.SessionID,
		"server_name": "playwright",
		"tool":        "browser_wait_for_user",
		"message":     message,
	}
	if page.URL != "" {
		event["url"] = page.URL
		event["title"] = page.Title
		event["fresh"] = page.Fresh
	}
	if err := r.Session.Write(event); err != nil {
		return tools.ToolResult{Success: false, Error: err.Error()}
	}
	for {
		select {
		case <-ctx.Done():
			_ = r.writeBrowserActivityEvent("browser_activity_finished", "browser_wait_for_user", &tools.ToolResult{Success: false, Error: ctx.Err().Error()})
			return tools.ToolResult{Success: false, Error: ctx.Err().Error()}
		case message, ok := <-r.SteerMessages:
			if !ok {
				_ = r.writeBrowserActivityEvent("browser_activity_finished", "browser_wait_for_user", &tools.ToolResult{Success: false, Error: "browser user handoff channel closed"})
				return tools.ToolResult{Success: false, Error: "browser user handoff channel closed"}
			}
			message = strings.TrimSpace(message)
			if message == "" {
				continue
			}
			if err := r.Session.Write(session.Event{
				"type":       "user_message",
				"session_id": r.SessionID,
				"origin":     "browser_handoff",
				"message":    message,
			}); err != nil {
				return tools.ToolResult{Success: false, Error: err.Error()}
			}
			if err := r.writeBrowserActivityEvent("browser_activity_finished", "browser_wait_for_user", &tools.ToolResult{Success: true}); err != nil {
				return tools.ToolResult{Success: false, Error: err.Error()}
			}
			return tools.ToolResult{
				Success: true,
				Output:  "User responded after browser handoff.\nuser_message: " + message,
			}
		}
	}
}

func isBrowserTool(tool string) bool {
	switch tool {
	case "browser_navigate", "browser_snapshot", "browser_click", "browser_fill", "browser_press", "browser_file_upload", "browser_screenshot", "browser_current_page":
		return true
	default:
		return false
	}
}

func validateBrowserScreenshotResult(result tools.ToolResult) tools.ToolResult {
	return validateScreenshotArtifactResult(result, "browser_screenshot")
}

func validateScreenshotArtifactResult(result tools.ToolResult, toolName string) tools.ToolResult {
	if !result.Success {
		return result
	}
	path := strings.TrimSpace(result.ArtifactPath)
	if path == "" {
		path = browserScreenshotArtifactPathFromOutput(result.Output)
	}
	if path == "" {
		result.Success = false
		result.Error = toolName + " did not report an artifact path"
		return result
	}
	info, err := os.Stat(path)
	if err != nil {
		result.Success = false
		result.Error = toolName + " artifact missing: " + err.Error()
		return result
	}
	if info.IsDir() {
		result.Success = false
		result.Error = toolName + " artifact is a directory: " + path
		return result
	}
	if info.Size() == 0 {
		result.Success = false
		result.Error = toolName + " artifact is empty: " + path
		return result
	}
	file, err := os.Open(path)
	if err != nil {
		result.Success = false
		result.Error = "open " + toolName + " artifact: " + err.Error()
		return result
	}
	defer file.Close()
	img, _, err := image.Decode(file)
	if err != nil {
		result.Success = false
		result.Error = "decode " + toolName + " artifact: " + err.Error()
		return result
	}
	if img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
		result.Success = false
		result.Error = toolName + " artifact has invalid dimensions: " + path
		return result
	}
	if imageLooksUniform(img) {
		result.Success = false
		result.Error = toolName + " artifact appears blank or uniform: " + path
		return result
	}
	result.ArtifactPath = path
	return result
}

func browserScreenshotArtifactPathFromOutput(output string) string {
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(key), "artifact") {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func imageLooksUniform(img image.Image) bool {
	bounds := img.Bounds()
	if bounds.Empty() {
		return true
	}
	stepX := maxInt(1, bounds.Dx()/32)
	stepY := maxInt(1, bounds.Dy()/32)
	var first color.NRGBA
	sampled := false
	for y := bounds.Min.Y; y < bounds.Max.Y; y += stepY {
		for x := bounds.Min.X; x < bounds.Max.X; x += stepX {
			current := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if !sampled {
				first = current
				sampled = true
				continue
			}
			if colorDistance(first, current) > 3 {
				return false
			}
		}
	}
	return true
}

func colorDistance(a, b color.NRGBA) int {
	return absInt(int(a.R)-int(b.R)) +
		absInt(int(a.G)-int(b.G)) +
		absInt(int(a.B)-int(b.B)) +
		absInt(int(a.A)-int(b.A))
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func isInspectionEvidenceTool(tool string) bool {
	switch tool {
	case "read_file",
		"list_files",
		"repo_overview",
		"search",
		"scout_files",
		"file_outline",
		"module_outline",
		"capture_screenshot",
		"view_image",
		"analyze_image",
		"web_search",
		"browser_snapshot",
		"browser_current_page",
		"browser_screenshot",
		"list_lcr_queries",
		"describe_lcr_query",
		"run_lcr_query":
		return true
	default:
		return false
	}
}

func (r *Runner) writeBrowserActivityEvent(eventType, tool string, result *tools.ToolResult) error {
	event := session.Event{
		"type":        eventType,
		"session_id":  r.SessionID,
		"server_name": "playwright",
		"tool":        strings.TrimSpace(tool),
	}
	if result != nil {
		event["success"] = result.Success
		if strings.TrimSpace(result.Error) != "" {
			event["error"] = strings.TrimSpace(result.Error)
		}
	}
	return r.Session.Write(event)
}

type browserPageEvent struct {
	URL   string
	Title string
	Fresh bool
}

func (p browserPageEvent) event(sessionID string) session.Event {
	return session.Event{
		"type":       "browser_page",
		"session_id": sessionID,
		"url":        p.URL,
		"title":      p.Title,
		"fresh":      p.Fresh,
	}
}

func browserPageFromToolResult(result tools.ToolResult) *browserPageEvent {
	if !result.Success {
		return nil
	}
	var page browserPageEvent
	page.Fresh = true
	for _, line := range strings.Split(result.Output, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "url":
			page.URL = strings.TrimSpace(value)
		case "title":
			page.Title = strings.TrimSpace(value)
		case "fresh":
			switch strings.ToLower(strings.TrimSpace(value)) {
			case "false", "no", "0":
				page.Fresh = false
			case "true", "yes", "1":
				page.Fresh = true
			}
		}
	}
	if page.URL == "" {
		return nil
	}
	return &page
}

func validateBrowserToolArgs(tool string, raw json.RawMessage) (tools.ToolResult, bool) {
	switch tool {
	case "browser_navigate":
		var args browserNavigateArgs
		if invalid, ok := decodeToolArgs(tool, raw, &args); !ok {
			return invalid, false
		}
		if strings.TrimSpace(args.URL) == "" {
			return tools.ToolResult{Success: false, Error: "browser_navigate url is required"}, false
		}
	case "browser_snapshot":
		var args browserSnapshotArgs
		if invalid, ok := decodeToolArgs(tool, raw, &args); !ok {
			return invalid, false
		}
	case "browser_click":
		var args browserRefArgs
		if invalid, ok := decodeToolArgs(tool, raw, &args); !ok {
			return invalid, false
		}
		if strings.TrimSpace(args.Ref) == "" {
			return tools.ToolResult{Success: false, Error: "browser_click ref is required"}, false
		}
	case "browser_fill":
		var args browserFillArgs
		if invalid, ok := decodeToolArgs(tool, raw, &args); !ok {
			return invalid, false
		}
		if strings.TrimSpace(args.Ref) == "" {
			return tools.ToolResult{Success: false, Error: "browser_fill ref is required"}, false
		}
	case "browser_press":
		var args browserPressArgs
		if invalid, ok := decodeToolArgs(tool, raw, &args); !ok {
			return invalid, false
		}
		if strings.TrimSpace(args.Key) == "" {
			return tools.ToolResult{Success: false, Error: "browser_press key is required"}, false
		}
	case "browser_file_upload":
		var args browserFileUploadArgs
		if invalid, ok := decodeToolArgs(tool, raw, &args); !ok {
			return invalid, false
		}
		if len(args.Paths) == 0 {
			return tools.ToolResult{Success: false, Error: "browser_file_upload paths is required"}, false
		}
		for _, path := range args.Paths {
			if strings.TrimSpace(path) == "" {
				return tools.ToolResult{Success: false, Error: "browser_file_upload paths cannot contain empty entries"}, false
			}
		}
	case "browser_screenshot":
		var args browserScreenshotArgs
		if invalid, ok := decodeToolArgs(tool, raw, &args); !ok {
			return invalid, false
		}
	case "browser_current_page":
		var args struct{}
		if invalid, ok := decodeToolArgs(tool, raw, &args); !ok {
			return invalid, false
		}
	}
	return tools.ToolResult{}, true
}

func (r *Runner) runCommandWithApproval(ctx context.Context, spec tools.CommandSpec) tools.ToolResult {
	result := r.Command.RunSpec(ctx, spec)
	if tools.IsWorkspaceWriteCommandDenied(result) {
		return result
	}
	if tools.IsSystemMutationCommandDenied(result) {
		return result
	}
	if !result.Denied || r.Approvals == nil || r.Command.Workspace.Auto != policy.AutonomyLow {
		return result
	}
	if r.commandApprovalGranted(spec, "run_command") {
		return r.runCommandAtMedium(ctx, spec)
	}
	grant := newCommandApprovalGrant(r.Command.Workspace.Root, spec, "run_command")
	request := CommandApprovalRequest{
		SessionID: r.SessionID,
		Tool:      "run_command",
		Command:   firstNonEmpty(result.Command, commandLabelForApproval(spec)),
		CWD:       firstNonEmpty(result.CWD, commandCWDForApproval(r.Command.Workspace.Root, spec)),
		Reason:    firstNonEmpty(result.DenialReason, result.Error),
		Scope:     grant.ScopeText(),
	}
	decision, err := r.Approvals.RequestCommandApproval(ctx, request)
	if err != nil {
		return result
	}
	switch decision {
	case DecisionAccept:
		return r.runCommandAtMedium(ctx, spec)
	case DecisionAcceptForSession:
		r.promoteCommandAutonomyForSession(grant)
		return r.runCommandAtMedium(ctx, spec)
	default:
		return result
	}
}

func (r *Runner) runUserCommandRequest(ctx context.Context, args requestUserCommandArgs) tools.ToolResult {
	command := strings.TrimSpace(args.Command)
	reason := strings.TrimSpace(args.Reason)
	root := ""
	if r != nil {
		root = r.Command.Workspace.Root
	}
	cwd := commandCWDForApproval(root, tools.CommandSpec{CWD: args.CWD})
	result := tools.ToolResult{
		Command: command,
		CWD:     cwd,
	}
	switch {
	case r == nil || r.UserCommands == nil:
		result.Error = "user command requests are unavailable outside an interactive Little Control Room session"
		return result
	case command == "":
		result.Error = "request_user_command command is required"
		return result
	case len(command) > 4000:
		result.Error = "request_user_command command exceeds 4000 bytes"
		return result
	case strings.ContainsRune(command, '\x00'):
		result.Error = "request_user_command command contains a NUL byte"
		return result
	case reason == "":
		result.Error = "request_user_command reason is required"
		return result
	case len(reason) > 1200:
		result.Error = "request_user_command reason exceeds 1200 bytes"
		return result
	case len(cwd) > 1200:
		result.Error = "request_user_command cwd exceeds 1200 bytes"
		return result
	}

	spec := tools.CommandSpec{Command: command, CWD: cwd, Shell: true, TimeoutMS: 60000}
	canExecute := r.Command.ApprovalDenialReason(spec) == ""
	response, err := r.UserCommands.RequestUserCommand(ctx, UserCommandRequest{
		CanExecute: canExecute,
		SessionID:  r.SessionID,
		Command:    command,
		CWD:        cwd,
		Reason:     reason,
	})
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.UserCommandStatus = strings.ToLower(strings.TrimSpace(response.Status))
	result.UserResponse = strings.TrimSpace(response.Message)
	switch result.UserCommandStatus {
	case UserCommandStatusApproved:
		if !canExecute {
			result.Error = r.Command.ApprovalDenialReason(spec)
			result.Denied = true
			result.DenialReason = result.Error
			return result
		}
		result = r.Command.RunApprovedSpec(ctx, spec)
		result.UserCommandStatus = UserCommandStatusExecuted
		return result
	case UserCommandStatusCompleted:
		result.Success = true
		result.Output = "The user reported that they ran the requested command. This is user-reported, not verification; inspect the resulting state before claiming success."
	case UserCommandStatusDeclined:
		result.Success = true
		result.Output = "The user reported that they did not run the requested command. Continue without assuming any command effects."
	case UserCommandStatusResponded:
		result.Success = true
		result.Output = "The user responded to the command request. Do not assume the command ran unless their response says so."
		if result.UserResponse != "" {
			result.Output += " User response: " + result.UserResponse
		}
	default:
		result.Error = "user command request ended without a recognized response"
	}
	return result
}

func (r *Runner) runCommandAtMedium(ctx context.Context, spec tools.CommandSpec) tools.ToolResult {
	approved := r.Command
	approved.Workspace.Auto = policy.AutonomyMedium
	return approved.RunSpec(ctx, spec)
}

func (r *Runner) runProcessWithApproval(ctx context.Context, request ProcessRequest, spec tools.CommandSpec, tool string) tools.ToolResult {
	if r == nil {
		return tools.ToolResult{Success: false, Error: "runner unavailable"}
	}
	if commandguard.ContainsRecursiveRM(spec.Command) {
		result := tools.ToolResult{
			Success:      false,
			Denied:       true,
			DenialReason: commandguard.RecursiveRMDenialReason,
			Error:        commandguard.RecursiveRMDenialReason,
			Command:      commandLabelForApproval(spec),
			CWD:          commandCWDForApproval(r.Command.Workspace.Root, spec),
		}
		_ = r.writeOperationalAction(request, result)
		return result
	}
	if r.Command.Workspace.Auto == policy.AutonomyLow {
		if !r.processApprovalGranted(ctx, spec, tool) {
			result := tools.ToolResult{
				Success:      false,
				Denied:       true,
				DenialReason: "managed background process requires approval at low autonomy",
				Error:        "managed background process requires approval at low autonomy",
				Command:      commandLabelForApproval(spec),
				CWD:          commandCWDForApproval(r.Command.Workspace.Root, spec),
			}
			_ = r.writeOperationalAction(request, result)
			return result
		}
	}
	return r.runProcess(ctx, request)
}

func (r *Runner) runProcess(ctx context.Context, request ProcessRequest) tools.ToolResult {
	if r == nil || r.Processes == nil {
		result := tools.ToolResult{Success: false, Error: "managed background process tools are unavailable outside an embedded LCR session"}
		if r != nil {
			_ = r.writeOperationalAction(request, result)
		}
		return result
	}
	request.SessionID = firstNonEmpty(strings.TrimSpace(request.SessionID), r.SessionID)
	result, err := r.Processes.RequestProcess(ctx, request)
	if err != nil {
		result = tools.ToolResult{Success: false, Error: err.Error()}
	}
	_ = r.writeOperationalAction(request, result)
	if err := r.recordProcessVerification(request, &result); err != nil {
		return tools.ToolResult{Success: false, Error: err.Error()}
	}
	return result
}

func (r *Runner) recordProcessVerification(request ProcessRequest, result *tools.ToolResult) error {
	if r == nil || result == nil {
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(request.Purpose), tools.CommandPurposeVerify) {
		return nil
	}
	check := processVerificationCheck(request, *result)
	r.verificationChecks = append(r.verificationChecks, check)
	if r.Session != nil {
		if err := r.Session.Write(verificationCheckEvent(r.SessionID, check)); err != nil {
			return err
		}
	}
	if !check.Success && result.Success {
		result.Success = false
		result.Error = firstNonEmpty(check.Error, "managed process verification failed")
	}
	return nil
}

func processVerificationCheck(request ProcessRequest, result tools.ToolResult) tools.VerificationCheck {
	check := tools.VerificationCheck{
		Command: processVerificationCommand(request),
		CWD:     strings.TrimSpace(firstNonEmpty(result.CWD, request.CWD, processVerificationCWD(result))),
		Purpose: tools.CommandPurposeVerify,
		Status:  tools.VerificationStatusFailed,
		Error:   strings.TrimSpace(result.Error),
		Denied:  result.Denied,
	}
	if result.Denied {
		check.Status = tools.VerificationStatusDenied
		return check
	}
	if !result.Success {
		if check.Error == "" {
			check.Error = "managed process request failed"
		}
		return check
	}
	switch request.Action {
	case ProcessActionList:
		if managedProcessEvidenceHasRunning(result) {
			check.Status = tools.VerificationStatusPassed
			check.Success = true
			return check
		}
		check.Error = "no running managed process reported"
		return check
	default:
		check.Status = tools.VerificationStatusPassed
		check.Success = true
		return check
	}
}

func processVerificationCommand(request ProcessRequest) string {
	switch request.Action {
	case ProcessActionStart:
		return "start_process"
	case ProcessActionStop:
		return "stop_process"
	case ProcessActionList:
		return "list_processes"
	default:
		return "managed process"
	}
}

func managedProcessEvidenceHasRunning(result tools.ToolResult) bool {
	if result.ManagedProcess != nil && result.ManagedProcess.Running {
		return true
	}
	for _, process := range result.ManagedProcesses {
		if process.Running {
			return true
		}
	}
	return false
}

func processVerificationCWD(result tools.ToolResult) string {
	if result.ManagedProcess != nil && strings.TrimSpace(result.ManagedProcess.CWD) != "" {
		return strings.TrimSpace(result.ManagedProcess.CWD)
	}
	for _, process := range result.ManagedProcesses {
		if strings.TrimSpace(process.CWD) != "" {
			return strings.TrimSpace(process.CWD)
		}
	}
	return ""
}

func (r *Runner) writeOperationalAction(request ProcessRequest, result tools.ToolResult) error {
	if r == nil {
		return nil
	}
	processID := strings.TrimSpace(request.ProcessID)
	if processID == "" && result.ManagedProcess != nil {
		processID = strings.TrimSpace(result.ManagedProcess.ProcessID)
	}
	name := strings.TrimSpace(request.Name)
	if name == "" && result.ManagedProcess != nil {
		name = strings.TrimSpace(result.ManagedProcess.Name)
	}
	action := OperationalAction{
		Action:                   strings.TrimSpace(string(request.Action)),
		ProcessID:                processID,
		Name:                     name,
		Command:                  strings.TrimSpace(firstNonEmpty(result.Command, request.Command)),
		CWD:                      strings.TrimSpace(firstNonEmpty(result.CWD, request.CWD, request.ProjectPath)),
		Success:                  result.Success,
		Denied:                   result.Denied,
		Error:                    strings.TrimSpace(result.Error),
		VerificationChecksBefore: len(r.verificationChecks),
	}
	r.operationalActions = append(r.operationalActions, action)
	if r.Session == nil {
		return nil
	}
	event := session.Event{
		"type":       "operational_action",
		"session_id": r.SessionID,
		"action":     action.Action,
		"process_id": action.ProcessID,
		"name":       action.Name,
		"command":    action.Command,
		"cwd":        action.CWD,
		"success":    action.Success,
		"denied":     action.Denied,
		"error":      action.Error,
	}
	if request.CreateNew {
		event["create_new"] = true
	}
	if request.ReplaceExisting {
		event["replace_existing"] = true
	}
	if result.ExitCode != 0 {
		event["exit_code"] = result.ExitCode
	}
	if artifactPath := strings.TrimSpace(result.ArtifactPath); artifactPath != "" {
		event["artifact_path"] = artifactPath
	}
	if result.ManagedProcess != nil {
		event["managed_process"] = result.ManagedProcess
	}
	if len(result.ManagedProcesses) > 0 {
		event["managed_processes"] = result.ManagedProcesses
	}
	return r.Session.Write(event)
}

func (r *Runner) processApprovalGranted(ctx context.Context, spec tools.CommandSpec, tool string) bool {
	if r == nil || r.Approvals == nil {
		return false
	}
	if r.commandApprovalGranted(spec, tool) {
		return true
	}
	grant := newCommandApprovalGrant(r.Command.Workspace.Root, spec, tool)
	request := CommandApprovalRequest{
		SessionID: r.SessionID,
		Tool:      firstNonEmpty(strings.TrimSpace(tool), "start_process"),
		Command:   firstNonEmpty(commandLabelForApproval(spec), "managed process"),
		CWD:       firstNonEmpty(commandCWDForApproval(r.Command.Workspace.Root, spec), r.Command.Workspace.Root),
		Reason:    "managed background process requires approval at low autonomy",
		Scope:     grant.ScopeText(),
	}
	decision, err := r.Approvals.RequestCommandApproval(ctx, request)
	if err != nil {
		return false
	}
	switch decision {
	case DecisionAccept:
		return true
	case DecisionAcceptForSession:
		r.promoteCommandAutonomyForSession(grant)
		return true
	default:
		return false
	}
}

func (r *Runner) promoteCommandAutonomyForSession(grant commandApprovalGrant) {
	if r == nil {
		return
	}
	if r.Command.Workspace.Auto == policy.AutonomyMedium {
		return
	}
	r.Command.Workspace.Auto = policy.AutonomyMedium
	r.commandApprovalGrants = append(r.commandApprovalGrants, grant)
	if r.Session != nil {
		_ = r.Session.Write(session.Event{
			"type":       "permission_level_changed",
			"session_id": r.SessionID,
			"from":       string(policy.AutonomyLow),
			"to":         string(policy.AutonomyMedium),
			"reason":     "approval accepted for session",
		})
	}
}

func (r *Runner) commandApprovalGranted(spec tools.CommandSpec, tool string) bool {
	if r == nil || len(r.commandApprovalGrants) == 0 {
		return false
	}
	for _, grant := range r.commandApprovalGrants {
		if grant.Matches(r.Command.Workspace.Root, spec, tool) {
			return true
		}
	}
	return false
}

func commandLabelForApproval(spec tools.CommandSpec) string {
	if len(spec.Argv) > 0 {
		return strings.Join(spec.Argv, " ")
	}
	return strings.TrimSpace(spec.Command)
}

func commandCWDForApproval(root string, spec tools.CommandSpec) string {
	cwd := strings.TrimSpace(spec.CWD)
	if cwd == "" {
		return root
	}
	if filepath.IsAbs(cwd) {
		return filepath.Clean(cwd)
	}
	return filepath.Clean(filepath.Join(root, cwd))
}

type commandApprovalGrant struct {
	Tool           string
	Command        string
	CWD            string
	Scope          string
	PackageManager string
}

const (
	commandApprovalScopeExact       = "exact_command"
	commandApprovalScopePackageDeps = "package_dependency_family"
)

func newCommandApprovalGrant(root string, spec tools.CommandSpec, tool string) commandApprovalGrant {
	grant := commandApprovalGrant{
		Tool:    firstNonEmpty(strings.TrimSpace(tool), "run_command"),
		Command: commandLabelForApproval(spec),
		CWD:     commandCWDForApproval(root, spec),
		Scope:   commandApprovalScopeExact,
	}
	if manager, ok := packageManagerDependencyCommand(spec); ok {
		grant.Scope = commandApprovalScopePackageDeps
		grant.PackageManager = manager
	}
	return grant
}

func (g commandApprovalGrant) Matches(root string, spec tools.CommandSpec, tool string) bool {
	next := newCommandApprovalGrant(root, spec, tool)
	if g.Tool != "" && next.Tool != "" && g.Tool != next.Tool {
		return false
	}
	if g.CWD != next.CWD {
		return false
	}
	if g.Scope == commandApprovalScopePackageDeps && next.Scope == commandApprovalScopePackageDeps {
		return g.PackageManager == next.PackageManager
	}
	return g.Scope == commandApprovalScopeExact && g.Command == next.Command
}

func (g commandApprovalGrant) ScopeText() string {
	switch g.Scope {
	case commandApprovalScopePackageDeps:
		return strings.TrimSpace(strings.Join(nonEmptyStrings([]string{
			g.PackageManager,
			"dependency commands in",
			g.CWD,
		}), " "))
	default:
		if g.CWD != "" {
			return "this exact command in " + g.CWD
		}
		return "this exact command"
	}
}

func packageManagerDependencyCommand(spec tools.CommandSpec) (string, bool) {
	argv := cleanCommandArgv(spec.Argv)
	if len(argv) == 0 {
		if strings.ContainsAny(spec.Command, "|;&<>$`") {
			return "", false
		}
		argv = simpleCommandFields(spec.Command)
	}
	if len(argv) < 2 {
		return "", false
	}
	manager := strings.ToLower(filepath.Base(argv[0]))
	subcommand := strings.ToLower(strings.TrimSpace(argv[1]))
	switch manager {
	case "npm":
		switch subcommand {
		case "install", "i", "add", "uninstall", "remove", "rm", "update", "upgrade", "ci", "dedupe", "prune":
			return manager, true
		}
	case "pnpm":
		switch subcommand {
		case "install", "i", "add", "remove", "rm", "update", "upgrade", "up", "import", "dedupe", "prune":
			return manager, true
		}
	case "yarn":
		switch subcommand {
		case "install", "add", "remove", "upgrade", "up", "dedupe":
			return manager, true
		}
	case "bun":
		switch subcommand {
		case "install", "i", "add", "remove", "rm", "update", "upgrade":
			return manager, true
		}
	}
	return "", false
}

func cleanCommandArgv(argv []string) []string {
	out := make([]string, 0, len(argv))
	for _, value := range argv {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

func simpleCommandFields(command string) []string {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil
	}
	command = normalizedVerificationCommand(command)
	if strings.ContainsAny(command, "|;&<>$`") {
		return nil
	}
	return strings.Fields(command)
}

func (r *Runner) packageScriptCWDHint(result tools.ToolResult) string {
	if r == nil || r.Command.Workspace.Root == "" || result.Success {
		return ""
	}
	if !strings.EqualFold(result.Purpose, tools.CommandPurposeVerify) {
		return ""
	}
	scriptName := packageScriptNameFromResult(result)
	if scriptName == "" || !resultLooksLikeMissingPackageScript(result, scriptName) {
		return ""
	}
	dirs := packageScriptDirs(r.Command.Workspace.Root, scriptName, result.CWD)
	if len(dirs) == 0 {
		return ""
	}
	dir := dirs[0]
	packagePath := filepath.ToSlash(filepath.Join(dir, "package.json"))
	return fmt.Sprintf("Try rerunning with run_command cwd set to %q because %s defines script %q.", dir, packagePath, scriptName)
}

func packageScriptNameFromResult(result tools.ToolResult) string {
	if scriptName := packageScriptNameFromArgv(cleanCommandArgv(result.Argv)); scriptName != "" {
		return scriptName
	}
	return packageScriptNameFromArgv(simpleCommandFields(result.Command))
}

func packageScriptNameFromArgv(argv []string) string {
	if len(argv) < 2 {
		return ""
	}
	manager := strings.ToLower(filepath.Base(argv[0]))
	subcommand := strings.ToLower(strings.TrimSpace(argv[1]))
	switch manager {
	case "npm", "pnpm":
		if len(argv) >= 3 && (subcommand == "run" || subcommand == "run-script") {
			return strings.TrimSpace(argv[2])
		}
		if manager == "npm" && subcommand == "test" {
			return "test"
		}
	case "yarn":
		if subcommand == "run" && len(argv) >= 3 {
			return strings.TrimSpace(argv[2])
		}
		if packageScriptNameLooksLikeScript(subcommand) {
			return strings.TrimSpace(argv[1])
		}
	case "bun":
		if subcommand == "run" && len(argv) >= 3 {
			return strings.TrimSpace(argv[2])
		}
	}
	return ""
}

func packageScriptNameLooksLikeScript(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "-") {
		return false
	}
	switch strings.ToLower(value) {
	case "install", "add", "remove", "rm", "update", "upgrade", "up", "exec", "dlx", "publish", "node":
		return false
	default:
		return true
	}
}

func resultLooksLikeMissingPackageScript(result tools.ToolResult, scriptName string) bool {
	text := strings.ToLower(result.Output + "\n" + result.Error)
	scriptName = strings.ToLower(strings.TrimSpace(scriptName))
	if text == "" || scriptName == "" {
		return false
	}
	markers := []string{
		"missing script",
		"no script named " + scriptName,
		"couldn't find a script named",
		"could not find a script named",
		"script not found",
		"err_pnpm_no_script",
	}
	for _, marker := range markers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func packageScriptDirs(root, scriptName, currentCWD string) []string {
	root = filepath.Clean(root)
	currentCWD = filepath.Clean(firstNonEmpty(currentCWD, root))
	var dirs []string
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if path != root {
				name := entry.Name()
				if name == "node_modules" || name == ".git" || name == "dist" || name == "build" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				rel, relErr := filepath.Rel(root, path)
				if relErr == nil && pathDepth(rel) > 3 {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if entry.Name() != "package.json" {
			return nil
		}
		dir := filepath.Dir(path)
		if filepath.Clean(dir) == currentCWD {
			return nil
		}
		if packageJSONDefinesScript(path, scriptName) {
			if rel, relErr := filepath.Rel(root, dir); relErr == nil && rel != "." {
				dirs = append(dirs, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	return dirs
}

func packageJSONDefinesScript(path, scriptName string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var pkg struct {
		Scripts map[string]json.RawMessage `json:"scripts"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return false
	}
	_, ok := pkg.Scripts[scriptName]
	return ok
}

func pathDepth(rel string) int {
	rel = filepath.ToSlash(filepath.Clean(rel))
	if rel == "." || rel == "" {
		return 0
	}
	return strings.Count(rel, "/") + 1
}

func (r *Runner) runSearch(ctx context.Context, args searchArgs) (tools.ToolResult, error) {
	contextBefore := 1
	contextAfter := 2
	outputMode := strings.ToLower(strings.TrimSpace(args.OutputMode))
	if outputMode == "compact" || outputMode == "summary" {
		contextBefore = 0
		contextAfter = 0
	}
	if args.ContextBefore != nil {
		contextBefore = *args.ContextBefore
	}
	if args.ContextAfter != nil {
		contextAfter = *args.ContextAfter
	}
	result := r.Files.SearchContextWithOptions(args.Query, args.Path, args.FileGlob, args.MaxMatches, contextBefore, contextAfter, tools.SearchOptions{
		IncludeHidden: args.IncludeHidden,
		OutputMode:    outputMode,
		Intent:        args.Intent,
	})
	if !result.Success {
		return result, nil
	}
	refined, err := r.maybeRefineSearch(ctx, args, result, outputMode)
	if err != nil {
		return tools.ToolResult{}, err
	}
	return refined, nil
}

func (r *Runner) maybeRefineSearch(ctx context.Context, args searchArgs, result tools.ToolResult, outputMode string) (tools.ToolResult, error) {
	if r.SearchRefiner == nil {
		return result, nil
	}
	minBytes := r.SearchRefineMinBytes
	if minBytes <= 0 {
		minBytes = DefaultSearchRefineMinBytes
	}
	originalBytes := len(result.Output)
	if originalBytes < minBytes {
		return result, nil
	}

	compact := result
	normalizedMode := strings.ToLower(strings.TrimSpace(outputMode))
	if normalizedMode != "compact" && normalizedMode != "summary" {
		compact = r.Files.SearchContextWithOptions(args.Query, args.Path, args.FileGlob, args.MaxMatches, 0, 0, tools.SearchOptions{
			IncludeHidden: args.IncludeHidden,
			OutputMode:    "compact",
			Intent:        args.Intent,
		})
		if !compact.Success {
			return result, nil
		}
	}
	compactBytes := len(compact.Output)
	if compactBytes < minBytes/2 {
		compact.Output = annotateSearchOutput(compact.Output,
			"search_compacted: true",
			fmt.Sprintf("original_output_bytes: %d", originalBytes),
			fmt.Sprintf("compact_output_bytes: %d", compactBytes),
			"compact_note: The original contextual search result was large; this compact result omits per-match context. Use read_file on relevant lines before making final claims.",
		)
		compact.Truncated = true
		return compact, nil
	}

	if err := r.writeSearchRefineEvent(args, originalBytes, compactBytes); err != nil {
		return tools.ToolResult{}, err
	}
	refined, err := r.SearchRefiner.RefineSearch(ctx, SearchRefineRequest{
		Query:               args.Query,
		Intent:              args.Intent,
		Path:                args.Path,
		FileGlob:            args.FileGlob,
		MaxMatches:          args.MaxMatches,
		SearchOutput:        compact.Output,
		OriginalOutputBytes: originalBytes,
		CompactOutputBytes:  compactBytes,
		Truncated:           result.Truncated || compact.Truncated,
	})
	if err != nil || strings.TrimSpace(refined.Output) == "" {
		message := "search refinement failed"
		if err != nil {
			message = err.Error()
		}
		if writeErr := r.writeSearchRefineResultEvent(false, message, refined); writeErr != nil {
			return tools.ToolResult{}, writeErr
		}
		compact.Output = annotateSearchOutput(compact.Output,
			"search_refine_failed: true",
			fmt.Sprintf("original_output_bytes: %d", originalBytes),
			fmt.Sprintf("compact_output_bytes: %d", compactBytes),
			"refine_note: Returning compact matches because the utility refiner was unavailable. Use read_file on relevant lines before making final claims.",
		)
		compact.Truncated = true
		return compact, nil
	}
	if err := r.writeUtilityModelResponseEvent("search_refine", refined); err != nil {
		return tools.ToolResult{}, err
	}
	if err := r.writeSearchRefineResultEvent(true, "", refined); err != nil {
		return tools.ToolResult{}, err
	}
	result.Output = strings.TrimSpace(refined.Output) + "\n"
	result.Truncated = true
	return result, nil
}

func (r *Runner) runScoutFiles(ctx context.Context, args scoutFilesArgs) (tools.ToolResult, error) {
	question := strings.TrimSpace(args.Question)
	if question == "" {
		return tools.ToolResult{Success: false, Error: "question is required"}, nil
	}
	pack := r.Files.ScoutPack(args.Path, tools.ScoutPackOptions{
		FileGlob:        args.FileGlob,
		MaxFiles:        args.MaxFiles,
		MaxLinesPerFile: args.MaxLinesPerFile,
		IncludeHidden:   args.IncludeHidden,
		Question:        question,
	})
	if !pack.Success {
		return pack, nil
	}
	if r.CodeScout == nil {
		pack.Output = annotateSearchOutput(pack.Output,
			"scout_model_unavailable: true",
			"scout_note: Returning the deterministic file pack because no utility scout model is configured. Use file_outline, search, or read_file to inspect likely relevant files.",
		)
		pack.Truncated = true
		return pack, nil
	}
	if err := r.writeScoutFilesEvent(args, len(pack.Output), pack.Truncated); err != nil {
		return tools.ToolResult{}, err
	}
	scouted, err := r.CodeScout.ScoutFiles(ctx, ScoutFilesRequest{
		Question:        question,
		Path:            args.Path,
		FileGlob:        args.FileGlob,
		MaxFiles:        args.MaxFiles,
		MaxLinesPerFile: args.MaxLinesPerFile,
		FilePack:        pack.Output,
		PackBytes:       len(pack.Output),
		Truncated:       pack.Truncated,
	})
	if err != nil || strings.TrimSpace(scouted.Output) == "" {
		message := "scout failed"
		if err != nil {
			message = err.Error()
		}
		if writeErr := r.writeScoutFilesResultEvent(false, message, scouted); writeErr != nil {
			return tools.ToolResult{}, writeErr
		}
		pack.Output = annotateSearchOutput(pack.Output,
			"scout_failed: true",
			"scout_note: Returning the deterministic file pack because the utility scout was unavailable. Use read_file on relevant lines before making final claims.",
		)
		pack.Truncated = true
		return pack, nil
	}
	if err := r.writeUtilityModelResponseEvent("scout_files", ScoutFilesResult{
		Provider:     scouted.Provider,
		Model:        scouted.Model,
		Usage:        scouted.Usage,
		UsageSummary: scouted.UsageSummary,
	}); err != nil {
		return tools.ToolResult{}, err
	}
	if err := r.writeScoutFilesResultEvent(true, "", scouted); err != nil {
		return tools.ToolResult{}, err
	}
	return tools.ToolResult{Success: true, Output: strings.TrimSpace(scouted.Output) + "\n", Truncated: true}, nil
}

func (r *Runner) runAnalyzeImage(ctx context.Context, args analyzeImageArgs) (tools.ToolResult, error) {
	if r.ImageAnalyzer == nil && r.ImageViewer == nil {
		return tools.ToolResult{Success: false, Error: "analyze_image is not available for this LCAgent run"}, nil
	}
	purpose := strings.TrimSpace(args.Purpose)
	if purpose == "" {
		purpose = tools.CommandPurposeInspect
	}
	if purpose != tools.CommandPurposeInspect && purpose != tools.CommandPurposeVerify {
		return tools.ToolResult{Success: false, Error: "analyze_image purpose must be inspect or verify"}, nil
	}
	path := strings.TrimSpace(args.Path)
	if path == "" {
		return tools.ToolResult{Success: false, Error: "analyze_image path is required"}, nil
	}
	comparisonPath := strings.TrimSpace(args.ComparisonPath)
	question, questionTruncated := boundedToolText(args.Question, maxImageAnalysisQuestionChars)
	if question == "" {
		return tools.ToolResult{Success: false, Error: "analyze_image question is required"}, nil
	}
	contextText, contextTruncated := boundedToolText(args.Context, maxImageAnalysisContextChars)
	checks := cleanImageAnalysisChecks(args.Checks)
	request := ImageAnalysisRequest{
		SessionID:      r.SessionID,
		Purpose:        purpose,
		UserRequest:    strings.TrimSpace(r.Prompt),
		Path:           path,
		ComparisonPath: comparisonPath,
		Question:       question,
		Context:        contextText,
		Checks:         checks,
	}
	inputTruncated := questionTruncated || contextTruncated || len(args.Checks) > len(checks)
	if purpose == tools.CommandPurposeInspect && r.ImageViewer != nil {
		result, err := r.ImageViewer.ViewImage(ctx, request)
		if err != nil {
			return tools.ToolResult{Success: false, Error: err.Error()}, nil
		}
		result.Truncated = inputTruncated
		return result, nil
	}
	if r.ImageAnalyzer == nil {
		return tools.ToolResult{Success: false, Error: "independent image analysis is not configured"}, nil
	}
	if err := r.writeImageAnalysisStartedEvent(request, inputTruncated); err != nil {
		return tools.ToolResult{}, err
	}
	analyzed, err := r.ImageAnalyzer.AnalyzeImage(ctx, request)
	if err != nil {
		analyzed = normalizeImageAnalysisFailure(analyzed, err)
		message := formatImageAnalysisFailureMessage(analyzed, err)
		if writeErr := r.writeImageAnalysisFailedEvent(request, analyzed, message); writeErr != nil {
			return tools.ToolResult{}, writeErr
		}
		if writeErr := r.recordImageAnalysisResult(request, analyzed); writeErr != nil {
			return tools.ToolResult{}, writeErr
		}
		return tools.ToolResult{Success: false, Error: "image analysis failed: " + message}, nil
	}
	analyzed = normalizeImageAnalysisResult(analyzed)
	if err := r.recordImageAnalysisResult(request, analyzed); err != nil {
		return tools.ToolResult{}, err
	}
	output := formatImageAnalysisResult(analyzed, r.nonPassingImageAnalyses)
	if purpose == tools.CommandPurposeInspect {
		output = formatImageInspectionResult(analyzed)
	}
	return tools.ToolResult{Success: true, Output: output, Truncated: inputTruncated}, nil
}

func (r *Runner) recordImageAnalysisResult(request ImageAnalysisRequest, analyzed ImageAnalysisResult) error {
	analyzed = normalizeImageAnalysisResult(analyzed)
	if request.Purpose == tools.CommandPurposeInspect {
		// Observation is useful context, but cannot satisfy or invalidate an
		// acceptance check, including a previously failed verification.
		analyzed.Verdict = ""
		return r.writeImageAnalysisResultEvent(request, analyzed)
	}
	comparisonPath := strings.TrimSpace(request.ComparisonPath)
	if imageAnalysisPassed(analyzed) {
		r.passingImageAnalyses++
		if comparisonPath != "" {
			r.passingTemporalImageAnalyses++
		}
	} else {
		r.nonPassingImageAnalyses++
	}
	r.latestImageAnalysisVerdict = analyzed.Verdict
	r.latestImageAnalysisPath = strings.TrimSpace(request.Path)
	r.latestImageAnalysisCompare = comparisonPath
	r.latestImageAnalysisSummary = analyzed.Summary
	r.latestImageAnalysisProvider = analyzed.Provider
	r.latestImageAnalysisModel = analyzed.Model
	r.latestImageAnalysisErrorKind = analyzed.ErrorKind
	if comparisonPath != "" {
		r.temporalImageAnalyses++
	}
	r.imageAnalyses++
	return r.writeImageAnalysisResultEvent(request, analyzed)
}

func normalizeImageAnalysisResult(result ImageAnalysisResult) ImageAnalysisResult {
	result.Output = strings.TrimSpace(result.Output)
	result.Verdict = NormalizeImageAnalysisVerdict(result.Verdict)
	result.Summary = strings.TrimSpace(result.Summary)
	result.Observations = cleanStringList(result.Observations)
	result.BlockingIssues = cleanStringList(result.BlockingIssues)
	result.Provider = strings.TrimSpace(result.Provider)
	result.Model = strings.TrimSpace(result.Model)
	result.ErrorKind = strings.TrimSpace(result.ErrorKind)
	return result
}

func normalizeImageAnalysisFailure(result ImageAnalysisResult, err error) ImageAnalysisResult {
	result = normalizeImageAnalysisResult(result)
	message := ""
	if err != nil {
		message = strings.TrimSpace(err.Error())
	}
	result.Verdict = ImageAnalysisVerdictUncertain
	result.Output = message
	if result.Summary == "" {
		result.Summary = "image analysis failed"
		if route := imageAnalysisFailureRoute(result); route != "" {
			result.Summary += ": " + route
		}
	}
	if message != "" {
		result.BlockingIssues = append(result.BlockingIssues, message)
	}
	if len(result.BlockingIssues) == 0 {
		result.BlockingIssues = []string{"image analysis provider failed"}
	}
	return result
}

func formatImageAnalysisFailureMessage(result ImageAnalysisResult, err error) string {
	message := ""
	if err != nil {
		message = strings.TrimSpace(err.Error())
	}
	route := imageAnalysisFailureRoute(result)
	if route != "" && message != "" {
		return route + ": " + message
	}
	if route != "" {
		return route
	}
	if message != "" {
		return message
	}
	return "image analysis provider failed"
}

func imageAnalysisFailureRoute(result ImageAnalysisResult) string {
	parts := []string{}
	if provider := strings.TrimSpace(result.Provider); provider != "" {
		parts = append(parts, "provider="+provider)
	}
	if model := strings.TrimSpace(result.Model); model != "" {
		parts = append(parts, "model="+model)
	}
	if kind := strings.TrimSpace(result.ErrorKind); kind != "" {
		parts = append(parts, "error_kind="+kind)
	}
	return strings.Join(parts, " ")
}

func cleanImageAnalysisChecks(checks []string) []string {
	out := make([]string, 0, len(checks))
	seen := map[string]struct{}{}
	for _, check := range checks {
		check, _ = boundedToolText(check, 100)
		if check == "" {
			continue
		}
		key := strings.ToLower(check)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, check)
		if len(out) >= maxImageAnalysisChecks {
			break
		}
	}
	return out
}

func normalizeQualityPlan(plan QualityPlan) (QualityPlan, tools.ToolResult) {
	plan.ArtifactType = normalizeQualityPlanArtifactType(plan.ArtifactType)
	if plan.RequiresTemporalVisualVerification {
		plan.RequiresVisualVerification = true
	}
	if qualityPlanArtifactRequiresVisualVerification(plan.ArtifactType) {
		plan.RequiresVisualVerification = true
	}
	plan.Notes, _ = boundedToolText(plan.Notes, maxQualityPlanTextChars)
	if len(plan.Phases) == 0 {
		return QualityPlan{}, tools.ToolResult{Success: false, Error: "update_quality_plan requires at least one phase"}
	}
	if len(plan.Phases) > maxQualityPlanPhases {
		plan.Phases = plan.Phases[:maxQualityPlanPhases]
	}
	out := make([]QualityPlanPhase, 0, len(plan.Phases))
	for _, phase := range plan.Phases {
		phase.Name, _ = boundedToolText(phase.Name, maxQualityPlanTextChars)
		if phase.Name == "" {
			return QualityPlan{}, tools.ToolResult{Success: false, Error: "update_quality_plan phase name is required"}
		}
		phase.Status = normalizeQualityPlanPhaseStatus(phase.Status)
		if phase.Status == "" {
			phase.Status = "planned"
		}
		phase.Acceptance = cleanQualityPlanTextList(phase.Acceptance, maxQualityPlanAcceptanceItems)
		phase.Evidence = cleanQualityPlanTextList(phase.Evidence, maxQualityPlanEvidenceItems)
		phase.Notes, _ = boundedToolText(phase.Notes, maxQualityPlanTextChars)
		out = append(out, phase)
	}
	plan.Phases = out
	return plan, tools.ToolResult{Success: true}
}

func normalizeQualityPlanArtifactType(value string) string {
	switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(value), "-", "_")) {
	case "game", "ui", "cli", "library", "doc", "other", "unknown":
		return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(value), "-", "_"))
	default:
		return "unknown"
	}
}

func qualityPlanArtifactRequiresVisualVerification(value string) bool {
	switch normalizeQualityPlanArtifactType(value) {
	case "game", "ui":
		return true
	default:
		return false
	}
}

func normalizeQualityPlanPhaseStatus(value string) string {
	switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(value), "-", "_")) {
	case "planned", "in_progress", "implemented", "verified", "needs_repair", "skipped":
		return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(value), "-", "_"))
	default:
		return ""
	}
}

func cleanQualityPlanTextList(values []string, limit int) []string {
	if limit <= 0 {
		return nil
	}
	capacity := len(values)
	if capacity > limit {
		capacity = limit
	}
	out := make([]string, 0, capacity)
	seen := map[string]struct{}{}
	for _, value := range values {
		value, _ = boundedToolText(value, maxQualityPlanTextChars)
		if value == "" {
			continue
		}
		key := strings.ToLower(value)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, value)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func formatQualityPlanResult(plan QualityPlan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "quality_plan: %s\n", plan.ArtifactType)
	fmt.Fprintf(&b, "requires_runtime_verification: %t\n", plan.RequiresRuntimeVerification)
	fmt.Fprintf(&b, "requires_visual_verification: %t\n", plan.RequiresVisualVerification)
	fmt.Fprintf(&b, "requires_temporal_visual_verification: %t\n", plan.RequiresTemporalVisualVerification)
	b.WriteString("phases:\n")
	for _, phase := range plan.Phases {
		fmt.Fprintf(&b, "- [%s] %s\n", firstNonEmpty(phase.Status, "planned"), phase.Name)
		if len(phase.Evidence) > 0 {
			fmt.Fprintf(&b, "  evidence: %s\n", strings.Join(phase.Evidence, "; "))
		}
	}
	return b.String()
}

func boundedToolText(value string, limit int) (string, bool) {
	value = strings.TrimSpace(value)
	if limit <= 0 || value == "" {
		return "", value != ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value, false
	}
	if limit <= 24 {
		return string(runes[:limit]), true
	}
	return strings.TrimSpace(string(runes[:limit-24])) + "\n...[truncated]...", true
}

func formatImageAnalysisResult(result ImageAnalysisResult, nonPassingCount int) string {
	result = normalizeImageAnalysisResult(result)
	var b strings.Builder
	b.WriteString("image_analysis:\n")
	fmt.Fprintf(&b, "verdict: %s\n", result.Verdict)
	if result.Summary != "" {
		fmt.Fprintf(&b, "summary: %s\n", result.Summary)
	}
	if len(result.Observations) > 0 {
		b.WriteString("observations:\n")
		for _, observation := range result.Observations {
			fmt.Fprintf(&b, "- %s\n", observation)
		}
	}
	if len(result.BlockingIssues) > 0 {
		b.WriteString("blocking_issues:\n")
		for _, issue := range result.BlockingIssues {
			fmt.Fprintf(&b, "- %s\n", issue)
		}
	}
	if result.Summary == "" && len(result.Observations) == 0 && len(result.BlockingIssues) == 0 {
		output := strings.TrimSpace(result.Output)
		if output == "" {
			output = "vision model returned no substantive image analysis"
		}
		fmt.Fprintf(&b, "raw_output: %s\n", output)
	}
	if !imageAnalysisPassed(result) {
		b.WriteString("completion_evidence: non_passing_visual_verdict\n")
		if nonPassingCount >= 2 {
			b.WriteString("guidance: repeated non-passing visual verdicts are not completion evidence; change strategy before another repair attempt, or finish partial/blocked/failed if the remaining visual defect cannot be fixed with available tools.\n")
		}
	}
	return b.String()
}

func formatImageInspectionResult(result ImageAnalysisResult) string {
	var b strings.Builder
	b.WriteString("image_inspection:\npurpose: inspect\n")
	fmt.Fprintf(&b, "summary: %s\n", strings.TrimSpace(result.Summary))
	for _, observation := range cleanStringList(result.Observations) {
		fmt.Fprintf(&b, "- %s\n", observation)
	}
	for _, limitation := range cleanStringList(result.Limitations) {
		fmt.Fprintf(&b, "limitation: %s\n", limitation)
	}
	b.WriteString("This is observation only. For acceptance evidence, run analyze_image with purpose=verify and a concrete check of the resulting artifact or behavior.\n")
	return b.String()
}

func (r *Runner) writeImageAnalysisStartedEvent(request ImageAnalysisRequest, inputTruncated bool) error {
	if r == nil || r.Session == nil {
		return nil
	}
	return r.Session.Write(session.Event{
		"type":            "image_analysis_started",
		"purpose":         request.Purpose,
		"session_id":      r.SessionID,
		"path":            request.Path,
		"comparison_path": request.ComparisonPath,
		"temporal":        strings.TrimSpace(request.ComparisonPath) != "",
		"question":        request.Question,
		"checks":          request.Checks,
		"input_truncated": inputTruncated,
	})
}

func (r *Runner) writeImageAnalysisResultEvent(request ImageAnalysisRequest, result ImageAnalysisResult) error {
	if r == nil || r.Session == nil {
		return nil
	}
	return r.Session.Write(session.Event{
		"type":            "image_analysis_result",
		"purpose":         request.Purpose,
		"session_id":      r.SessionID,
		"path":            request.Path,
		"comparison_path": request.ComparisonPath,
		"temporal":        strings.TrimSpace(request.ComparisonPath) != "",
		"question":        request.Question,
		"verdict":         result.Verdict,
		"summary":         strings.TrimSpace(result.Summary),
		"observations":    cleanStringList(result.Observations),
		"blocking_issues": cleanStringList(result.BlockingIssues),
		"limitations":     cleanStringList(result.Limitations),
		"provider":        strings.TrimSpace(result.Provider),
		"model":           strings.TrimSpace(result.Model),
		"error_kind":      strings.TrimSpace(result.ErrorKind),
		"error_retryable": result.ErrorRetryable,
		"error_status":    result.ErrorStatus,
		"output":          strings.TrimSpace(result.Output),
		"usage":           json.RawMessage(result.Usage),
		"usage_summary":   result.UsageSummary,
	})
}

func (r *Runner) writeImageAnalysisFailedEvent(request ImageAnalysisRequest, result ImageAnalysisResult, message string) error {
	if r == nil || r.Session == nil {
		return nil
	}
	return r.Session.Write(session.Event{
		"type":            "image_analysis_failed",
		"purpose":         request.Purpose,
		"session_id":      r.SessionID,
		"path":            request.Path,
		"comparison_path": request.ComparisonPath,
		"temporal":        strings.TrimSpace(request.ComparisonPath) != "",
		"question":        request.Question,
		"message":         strings.TrimSpace(message),
		"provider":        strings.TrimSpace(result.Provider),
		"model":           strings.TrimSpace(result.Model),
		"error_kind":      strings.TrimSpace(result.ErrorKind),
		"error_retryable": result.ErrorRetryable,
		"error_status":    result.ErrorStatus,
	})
}

func annotateSearchOutput(output string, headerLines ...string) string {
	var b strings.Builder
	for _, line := range headerLines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	b.WriteString(strings.TrimSpace(output))
	b.WriteByte('\n')
	return b.String()
}

func (r *Runner) writeSearchRefineEvent(args searchArgs, originalBytes, compactBytes int) error {
	if r == nil || r.Session == nil {
		return nil
	}
	return r.Session.Write(session.Event{
		"type":                  "search_refine",
		"session_id":            r.SessionID,
		"query":                 strings.TrimSpace(args.Query),
		"intent":                strings.TrimSpace(args.Intent),
		"path":                  strings.TrimSpace(args.Path),
		"file_glob":             strings.TrimSpace(args.FileGlob),
		"original_output_bytes": originalBytes,
		"compact_output_bytes":  compactBytes,
	})
}

func (r *Runner) writeSearchRefineResultEvent(success bool, message string, result SearchRefineResult) error {
	if r == nil || r.Session == nil {
		return nil
	}
	return r.Session.Write(session.Event{
		"type":         "search_refine_result",
		"session_id":   r.SessionID,
		"success":      success,
		"message":      strings.TrimSpace(message),
		"provider":     strings.TrimSpace(result.Provider),
		"model":        strings.TrimSpace(result.Model),
		"output_bytes": len(result.Output),
	})
}

func (r *Runner) writeScoutFilesEvent(args scoutFilesArgs, packBytes int, truncated bool) error {
	if r == nil || r.Session == nil {
		return nil
	}
	return r.Session.Write(session.Event{
		"type":                "scout_files",
		"session_id":          r.SessionID,
		"question":            strings.TrimSpace(args.Question),
		"path":                strings.TrimSpace(args.Path),
		"file_glob":           strings.TrimSpace(args.FileGlob),
		"max_files":           args.MaxFiles,
		"max_lines_per_file":  args.MaxLinesPerFile,
		"file_pack_bytes":     packBytes,
		"file_pack_truncated": truncated,
		"include_hidden":      args.IncludeHidden,
	})
}

func (r *Runner) writeScoutFilesResultEvent(success bool, message string, result ScoutFilesResult) error {
	if r == nil || r.Session == nil {
		return nil
	}
	return r.Session.Write(session.Event{
		"type":         "scout_files_result",
		"session_id":   r.SessionID,
		"success":      success,
		"message":      strings.TrimSpace(message),
		"provider":     strings.TrimSpace(result.Provider),
		"model":        strings.TrimSpace(result.Model),
		"output_bytes": len(result.Output),
	})
}

type utilityModelEvent interface {
	ProviderName() string
	ModelName() string
	UsagePayload() json.RawMessage
	UsageSummaryPayload() lcrmodel.LLMUsage
}

func (r SearchRefineResult) ProviderName() string { return r.Provider }
func (r SearchRefineResult) ModelName() string    { return r.Model }
func (r SearchRefineResult) UsagePayload() json.RawMessage {
	return r.Usage
}
func (r SearchRefineResult) UsageSummaryPayload() lcrmodel.LLMUsage {
	return r.UsageSummary
}
func (r ScoutFilesResult) ProviderName() string { return r.Provider }
func (r ScoutFilesResult) ModelName() string    { return r.Model }
func (r ScoutFilesResult) UsagePayload() json.RawMessage {
	return r.Usage
}
func (r ScoutFilesResult) UsageSummaryPayload() lcrmodel.LLMUsage {
	return r.UsageSummary
}

func (r *Runner) writeUtilityModelResponseEvent(phase string, result utilityModelEvent) error {
	if r == nil || r.Session == nil {
		return nil
	}
	if strings.TrimSpace(phase) == "" {
		phase = "search_refine"
	}
	event := session.Event{
		"type":          "model_response",
		"session_id":    r.SessionID,
		"phase":         phase,
		"provider":      strings.TrimSpace(result.ProviderName()),
		"model":         strings.TrimSpace(result.ModelName()),
		"usage":         result.UsagePayload(),
		"usage_summary": result.UsageSummaryPayload(),
	}
	return r.Session.Write(event)
}

func (r *Runner) FilesTouched() []string {
	if r == nil {
		return nil
	}
	return append([]string(nil), r.filesTouched...)
}

func (r *Runner) FileTouchEvents() int {
	if r == nil {
		return 0
	}
	return r.fileTouchEvents
}

func (r *Runner) HasStructuredFinalState() bool {
	if r == nil {
		return false
	}
	return r.fileTouchEvents > 0 ||
		len(r.verificationChecks) > 0 ||
		len(r.operationalActions) > 0 ||
		len(r.toolFailures) > 0 ||
		r.browserToolsUsed ||
		r.imageAnalyses > 0 ||
		r.qualityPlanUpdates > 0
}

func (r *Runner) InspectionEvidenceEvents() int {
	if r == nil {
		return 0
	}
	return r.inspectionEvidence
}

func (r *Runner) VerificationDetails() []string {
	if r == nil || len(r.verificationChecks) == 0 {
		return nil
	}
	return formatVerificationChecks(r.verificationChecks, len(r.verificationChecks))
}

func (r *Runner) VisualEvidence() ImageAnalysisEvidence {
	if r == nil {
		return ImageAnalysisEvidence{}
	}
	latestVerdict := strings.TrimSpace(r.latestImageAnalysisVerdict)
	if latestVerdict != "" {
		latestVerdict = NormalizeImageAnalysisVerdict(latestVerdict)
	}
	return ImageAnalysisEvidence{
		Analyses:             r.imageAnalyses,
		Passing:              r.passingImageAnalyses,
		NonPassing:           r.nonPassingImageAnalyses,
		Temporal:             r.temporalImageAnalyses,
		PassingTemporal:      r.passingTemporalImageAnalyses,
		LatestVerdict:        latestVerdict,
		LatestPath:           strings.TrimSpace(r.latestImageAnalysisPath),
		LatestComparisonPath: strings.TrimSpace(r.latestImageAnalysisCompare),
		LatestSummary:        strings.TrimSpace(r.latestImageAnalysisSummary),
		LatestTemporal:       strings.TrimSpace(r.latestImageAnalysisCompare) != "",
		LatestProvider:       strings.TrimSpace(r.latestImageAnalysisProvider),
		LatestModel:          strings.TrimSpace(r.latestImageAnalysisModel),
		LatestErrorKind:      strings.TrimSpace(r.latestImageAnalysisErrorKind),
	}
}

func (e ImageAnalysisEvidence) HasEvidence() bool {
	return e.Analyses > 0 || strings.TrimSpace(e.LatestVerdict) != ""
}

func (r *Runner) VisualEvidenceDetails() []string {
	evidence := r.VisualEvidence()
	if !evidence.HasEvidence() {
		return nil
	}
	detail := visualEvidenceLabel(evidence)
	if evidence.Passing > 0 || evidence.NonPassing > 0 {
		detail += fmt.Sprintf(" (%d passing, %d non-passing analyze_image verdicts)", evidence.Passing, evidence.NonPassing)
	}
	return []string{detail}
}

func (r *Runner) ChangeReviewEvidence() ChangeReviewEvidence {
	if r == nil {
		return ChangeReviewEvidence{}
	}
	evidence := ChangeReviewEvidence{
		FileTouchEvents: r.fileTouchEvents,
		FilesTouched:    r.FilesTouched(),
		PatchSummaries:  r.editSummaryCopies(),
		Verification:    append([]tools.VerificationCheck(nil), r.verificationChecks...),
		QualityPlan:     r.qualityPlanCopy(),
	}
	remainingChars := maxChangeReviewTotalChars
	for i, path := range evidence.FilesTouched {
		if i >= maxChangeReviewFiles {
			evidence.Truncated = true
			break
		}
		file := r.changeReviewFile(path, &remainingChars)
		if file.SnapshotTruncated {
			evidence.Truncated = true
		}
		evidence.Files = append(evidence.Files, file)
	}
	return evidence
}

func (r *Runner) recordEditSummary(summary *tools.PatchSummary) {
	if r == nil || summary == nil {
		return
	}
	r.editSummaries = append(r.editSummaries, copyPatchSummaryValue(*summary))
}

func (r *Runner) editSummaryCopies() []tools.PatchSummary {
	if r == nil || len(r.editSummaries) == 0 {
		return nil
	}
	out := make([]tools.PatchSummary, 0, len(r.editSummaries))
	for _, summary := range r.editSummaries {
		out = append(out, copyPatchSummaryValue(summary))
	}
	return out
}

func copyPatchSummaryValue(summary tools.PatchSummary) tools.PatchSummary {
	out := summary
	out.Files = append([]tools.FilePatchSummary(nil), summary.Files...)
	return out
}

func (r *Runner) qualityPlanCopy() *QualityPlan {
	if r == nil || r.qualityPlan == nil {
		return nil
	}
	plan := *r.qualityPlan
	plan.Phases = make([]QualityPlanPhase, len(r.qualityPlan.Phases))
	for i, phase := range r.qualityPlan.Phases {
		plan.Phases[i] = QualityPlanPhase{
			Name:       phase.Name,
			Status:     phase.Status,
			Acceptance: append([]string(nil), phase.Acceptance...),
			Evidence:   append([]string(nil), phase.Evidence...),
			Notes:      phase.Notes,
		}
	}
	return &plan
}

func (r *Runner) changeReviewFile(path string, remainingChars *int) ChangeReviewFile {
	file := ChangeReviewFile{Path: strings.TrimSpace(path)}
	if file.Path == "" {
		file.Error = "empty path"
		return file
	}
	result := r.Files.Read(file.Path, 1, maxChangeReviewLinesPerFile)
	file.Exists = result.Success
	if !result.Success {
		file.Error = strings.TrimSpace(result.Error)
		file.Binary = result.Binary
		return file
	}
	snapshot := strings.TrimSpace(result.Output)
	if remainingChars != nil {
		if *remainingChars <= 0 {
			file.SnapshotTruncated = snapshot != ""
			return file
		}
		var truncated bool
		snapshot, truncated = boundedToolText(snapshot, *remainingChars)
		file.SnapshotTruncated = truncated || result.Truncated
		*remainingChars -= len([]rune(snapshot))
	} else {
		file.SnapshotTruncated = result.Truncated
	}
	file.Snapshot = snapshot
	return file
}

func formatLoadedSkill(loaded skillcatalog.LoadedSkill) string {
	var b strings.Builder
	fmt.Fprintf(&b, "skill: %s\n", loaded.Skill.Name)
	fmt.Fprintf(&b, "source: %s\n", loaded.Skill.Source)
	fmt.Fprintf(&b, "path: %s\n", loaded.Skill.Path)
	if loaded.Skill.Description != "" {
		fmt.Fprintf(&b, "description: %s\n", loaded.Skill.Description)
	}
	b.WriteString("\n")
	b.WriteString(loaded.Body)
	if loaded.Truncated {
		b.WriteString("\n--- skill body truncated ---\n")
	}
	return b.String()
}

func (r *Runner) Final(action Action) error {
	action.FilesChanged = cleanStringList(action.FilesChanged)
	action.Verification = cleanStringList(action.Verification)
	finalOutcome := normalizeFinalResponseOutcome(action.Outcome)
	visualEvidence := r.VisualEvidence()
	requirementAudit := r.requirementEvidenceAuditForAction(action)
	verificationStatus, verificationMessage := finalVerificationStatus(action.FilesChanged, action.Verification, r.verificationChecks, visualEvidence)
	if requirementAudit.HasEvidence() {
		if err := r.WriteRequirementEvidenceAudit(requirementAudit); err != nil {
			return err
		}
	}
	if err := r.WriteFinalResponseAudit(r.finalResponseAudit(action, requirementAudit)); err != nil {
		return err
	}
	verificationEvent := session.Event{
		"type":                "verification_summary",
		"session_id":          r.SessionID,
		"status":              verificationStatus,
		"message":             verificationMessage,
		"files_changed":       action.FilesChanged,
		"verification_checks": action.Verification,
		"actual_checks":       append([]tools.VerificationCheck(nil), r.verificationChecks...),
	}
	if visualEvidence.HasEvidence() {
		verificationEvent["visual_evidence"] = visualEvidence
	}
	if requirementAudit.HasEvidence() {
		verificationEvent["requirement_evidence"] = requirementAudit
	}
	if err := r.Session.Write(verificationEvent); err != nil {
		return err
	}
	if err := r.Session.Write(session.Event{
		"type":          "assistant_message",
		"session_id":    r.SessionID,
		"message":       action.Summary,
		"final_outcome": finalOutcome,
		"files_changed": action.FilesChanged,
		"verification":  action.Verification,
	}); err != nil {
		return err
	}
	turnComplete := session.Event{
		"type":                "turn_complete",
		"session_id":          r.SessionID,
		"summary":             action.Summary,
		"final_outcome":       finalOutcome,
		"files_changed":       action.FilesChanged,
		"verification":        action.Verification,
		"verification_status": verificationStatus,
		"actual_checks":       append([]tools.VerificationCheck(nil), r.verificationChecks...),
	}
	if visualEvidence.HasEvidence() {
		turnComplete["visual_evidence"] = visualEvidence
	}
	if requirementAudit.HasEvidence() {
		turnComplete["requirement_evidence"] = requirementAudit
	}
	return r.Session.Write(turnComplete)
}

func finalResponseAuditEvent(sessionID string, audit FinalResponseAudit) session.Event {
	outcome := strings.TrimSpace(audit.Outcome)
	if outcome == "" {
		outcome = "pass"
	}
	return session.Event{
		"type":                "final_response_audit",
		"session_id":          sessionID,
		"outcome":             outcome,
		"final_outcome":       audit.FinalOutcome,
		"verification_status": strings.TrimSpace(audit.VerificationStatus),
		"code":                strings.TrimSpace(audit.Code),
		"message":             strings.TrimSpace(audit.Message),
		"blocking":            audit.Blocking,
		"tool_failures":       audit.ToolFailures,
		"operational_actions": audit.OperationalActions,
		"requirement_status":  strings.TrimSpace(audit.RequirementStatus),
		"requirement_issues":  audit.RequirementIssues,
	}
}

func verificationCheckEvent(sessionID string, check tools.VerificationCheck) session.Event {
	return session.Event{
		"type":               "verification_check",
		"session_id":         sessionID,
		"command":            check.Command,
		"argv":               check.Argv,
		"cwd":                check.CWD,
		"purpose":            check.Purpose,
		"allowed_exit_codes": check.AllowedExitCodes,
		"status":             check.Status,
		"success":            check.Success,
		"exit_code":          check.ExitCode,
		"duration":           check.Duration,
		"timed_out":          check.TimedOut,
		"denied":             check.Denied,
		"error":              check.Error,
	}
}

func verificationFeedbackEvent(sessionID string, feedback VerificationFeedback) session.Event {
	return session.Event{
		"type":       "verification_feedback",
		"session_id": sessionID,
		"status":     feedback.Status,
		"command":    feedback.Command,
		"message":    feedback.Message,
	}
}

func patchFeedbackEvent(sessionID string, feedback PatchFeedback) session.Event {
	event := session.Event{
		"type":       "patch_feedback",
		"session_id": sessionID,
		"stage":      feedback.Stage,
		"path":       feedback.Path,
		"message":    feedback.Message,
	}
	if len(feedback.SuggestedReads) > 0 {
		event["suggested_reads"] = feedback.SuggestedReads
	}
	return event
}

func finalVerificationStatus(filesChanged, verification []string, actualChecks []tools.VerificationCheck, visualEvidence ...ImageAnalysisEvidence) (string, string) {
	visual := ImageAnalysisEvidence{}
	if len(visualEvidence) > 0 {
		visual = visualEvidence[0]
	}
	status, message := commandVerificationStatus(filesChanged, verification, actualChecks)
	if visualLatestVerdictNonPassing(visual) {
		return "failed", visualFailureMessage(visual, status, message)
	}
	if visualLatestVerdictPassing(visual) && status == "verified" {
		return status, message + ". Latest visual analysis also passed: " + visualEvidenceLabel(visual)
	}
	return status, message
}

func commandVerificationStatus(filesChanged, verification []string, actualChecks []tools.VerificationCheck) (string, string) {
	if len(actualChecks) > 0 {
		finalChecks := []tools.VerificationCheck(nil)
		if len(verification) > 0 {
			finalChecks = latestVerificationOutcomes(relevantVerificationChecks(verification, actualChecks))
			if len(finalChecks) == 0 {
				finalChecks = latestVerificationOutcomes(passedVerificationChecks(actualChecks))
			}
		}
		if len(finalChecks) == 0 {
			latest := actualChecks[len(actualChecks)-1]
			finalChecks = []tools.VerificationCheck{latest}
		}
		failed := failedVerificationChecks(finalChecks)
		if len(failed) > 0 {
			return "failed", "Verification checks failed: " + strings.Join(formatVerificationChecks(failed, 3), "; ")
		}
		message := "Verification checks passed: " + strings.Join(formatVerificationChecks(finalChecks, 3), "; ")
		if len(olderFailedVerificationChecks(actualChecks, finalChecks)) > 0 {
			message += ". Earlier failed verification attempts were superseded by the latest passing check."
		}
		if len(verification) == 0 {
			message += ". final_response did not list verification details."
		}
		return "verified", message
	}
	if len(verification) > 0 {
		return "reported_only", "Verification was reported in final_response, but no purpose=verify check was recorded."
	}
	if len(filesChanged) > 0 {
		return "missing_after_changes", "No verification check was run or reported for changed files."
	}
	return "not_run", "No verification check was run."
}

func visualLatestVerdictPassing(e ImageAnalysisEvidence) bool {
	if strings.TrimSpace(e.LatestVerdict) == "" {
		return false
	}
	return NormalizeImageAnalysisVerdict(e.LatestVerdict) == ImageAnalysisVerdictPass
}

func visualLatestVerdictNonPassing(e ImageAnalysisEvidence) bool {
	if strings.TrimSpace(e.LatestVerdict) == "" {
		return false
	}
	verdict := NormalizeImageAnalysisVerdict(e.LatestVerdict)
	return e.HasEvidence() && verdict != "" && verdict != ImageAnalysisVerdictPass
}

func visualFailureMessage(e ImageAnalysisEvidence, commandStatus, commandMessage string) string {
	message := "Visual verification did not pass: " + visualEvidenceLabel(e)
	if commandStatus != "" && commandStatus != "not_run" {
		message += ". Command verification status was " + commandStatus + ": " + commandMessage
	}
	return message
}

func visualEvidenceLabel(e ImageAnalysisEvidence) string {
	verdict := NormalizeImageAnalysisVerdict(e.LatestVerdict)
	if verdict == "" {
		verdict = ImageAnalysisVerdictUncertain
	}
	parts := []string{"latest analyze_image verdict " + verdict}
	if path := strings.TrimSpace(e.LatestPath); path != "" {
		parts = append(parts, "path "+path)
	}
	if e.LatestTemporal {
		parts = append(parts, "temporal comparison")
	}
	if summary := strings.TrimSpace(e.LatestSummary); summary != "" {
		parts = append(parts, summary)
	}
	if provider := strings.TrimSpace(e.LatestProvider); provider != "" {
		parts = append(parts, "provider "+provider)
	}
	if model := strings.TrimSpace(e.LatestModel); model != "" {
		parts = append(parts, "model "+model)
	}
	if kind := strings.TrimSpace(e.LatestErrorKind); kind != "" {
		parts = append(parts, "error "+kind)
	}
	return strings.Join(parts, "; ")
}

func relevantVerificationChecks(reported []string, actual []tools.VerificationCheck) []tools.VerificationCheck {
	if len(reported) == 0 {
		return actual
	}
	relevant := make([]tools.VerificationCheck, 0, len(actual))
	seen := map[int]bool{}
	for _, item := range reported {
		index := latestReportedVerificationCheckIndex(item, actual)
		if index < 0 || seen[index] {
			continue
		}
		seen[index] = true
		relevant = append(relevant, actual[index])
	}
	return relevant
}

func latestReportedVerificationCheckIndex(item string, actual []tools.VerificationCheck) int {
	for index := len(actual) - 1; index >= 0; index-- {
		if verificationReportItemMatchesCheck(item, actual[index]) {
			return index
		}
	}
	return -1
}

func verificationReportItemMatchesCheck(item string, check tools.VerificationCheck) bool {
	item = strings.ToLower(strings.TrimSpace(item))
	if item == "" {
		return false
	}
	for _, candidate := range []string{
		verificationCheckLabel(check),
		verificationCheckDisplayLabel(check),
		normalizedVerificationCommand(verificationCheckCommand(check)),
	} {
		candidate = strings.ToLower(strings.TrimSpace(candidate))
		if candidate != "" && strings.Contains(item, candidate) {
			return true
		}
	}
	return false
}

func latestVerificationOutcomes(checks []tools.VerificationCheck) []tools.VerificationCheck {
	out := make([]tools.VerificationCheck, 0, len(checks))
	indexByLabel := map[string]int{}
	for _, check := range checks {
		label := verificationCheckIdentity(check)
		if label == "" {
			label = "verification check"
		}
		if index, ok := indexByLabel[label]; ok {
			out[index] = check
			continue
		}
		indexByLabel[label] = len(out)
		out = append(out, check)
	}
	return out
}

func failedVerificationChecks(checks []tools.VerificationCheck) []tools.VerificationCheck {
	var failed []tools.VerificationCheck
	for _, check := range checks {
		if check.Status != tools.VerificationStatusPassed {
			failed = append(failed, check)
		}
	}
	return failed
}

func passedVerificationChecks(checks []tools.VerificationCheck) []tools.VerificationCheck {
	var passed []tools.VerificationCheck
	for _, check := range checks {
		if check.Status == tools.VerificationStatusPassed {
			passed = append(passed, check)
		}
	}
	return passed
}

func olderFailedVerificationChecks(allChecks, finalChecks []tools.VerificationCheck) []tools.VerificationCheck {
	if len(allChecks) == 0 || len(finalChecks) == 0 {
		return nil
	}
	finalKeys := make(map[string]int, len(finalChecks))
	for _, check := range finalChecks {
		finalKeys[verificationCheckIdentity(check)]++
	}
	var out []tools.VerificationCheck
	for _, check := range allChecks {
		key := verificationCheckIdentity(check)
		if finalKeys[key] > 0 {
			finalKeys[key]--
			continue
		}
		if check.Status != tools.VerificationStatusPassed {
			out = append(out, check)
		}
	}
	return out
}

func formatVerificationChecks(checks []tools.VerificationCheck, limit int) []string {
	if limit <= 0 || limit > len(checks) {
		limit = len(checks)
	}
	out := make([]string, 0, limit+1)
	for _, check := range checks[:limit] {
		label := firstNonEmpty(verificationCheckDisplayLabel(check), "verification check")
		if check.Status != "" && check.Status != tools.VerificationStatusPassed {
			label += " (" + check.Status + ")"
		}
		out = append(out, label)
	}
	if len(checks) > limit {
		out = append(out, fmt.Sprintf("%d more", len(checks)-limit))
	}
	return out
}

func verificationCheckLabel(check tools.VerificationCheck) string {
	return firstNonEmpty(normalizedVerificationCommand(verificationCheckCommand(check)), verificationCheckCommand(check))
}

func verificationCheckCommand(check tools.VerificationCheck) string {
	return firstNonEmpty(check.Command, strings.Join(check.Argv, " "))
}

func verificationCheckDisplayLabel(check tools.VerificationCheck) string {
	label := verificationCheckLabel(check)
	if label == "" {
		return ""
	}
	if cwd := verificationCheckEffectiveCWD(check); cwd != "" {
		label += " in " + cwd
	}
	return label
}

func verificationCheckIdentity(check tools.VerificationCheck) string {
	label := verificationCheckLabel(check)
	if label == "" {
		return ""
	}
	if cwd := verificationCheckEffectiveCWD(check); cwd != "" {
		return label + "\x00" + filepath.Clean(cwd)
	}
	return label
}

func verificationCheckEffectiveCWD(check tools.VerificationCheck) string {
	if cwd := shellLeadingCDCWD(check.Command); cwd != "" {
		return cwd
	}
	return strings.TrimSpace(check.CWD)
}

func normalizedVerificationCommand(command string) string {
	command = strings.TrimSpace(command)
	if command == "" {
		return ""
	}
	segments := strings.Split(command, "&&")
	for index := len(segments) - 1; index >= 0; index-- {
		segment := strings.TrimSpace(segments[index])
		if segment == "" || isShellBookkeepingCommand(segment) || shellLeadingCDCWD(segment) != "" {
			continue
		}
		return segment
	}
	return command
}

func isShellBookkeepingCommand(command string) bool {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) == 0 {
		return true
	}
	switch fields[0] {
	case "pwd":
		return len(fields) == 1
	case "ls":
		return len(fields) == 1 || (len(fields) == 2 && fields[1] == "package.json")
	default:
		return false
	}
}

func shellLeadingCDCWD(command string) string {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) < 2 || fields[0] != "cd" {
		return ""
	}
	cwd := strings.Trim(fields[1], `"'`)
	if cwd == "" || cwd == "-" {
		return ""
	}
	return filepath.Clean(cwd)
}

func cleanStringList(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

func appendCleanUniqueStrings(existing []string, values ...string) []string {
	seen := map[string]bool{}
	for _, value := range existing {
		seen[value] = true
	}
	for _, value := range cleanStringList(values) {
		if seen[value] {
			continue
		}
		existing = append(existing, value)
		seen[value] = true
	}
	return existing
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func nonEmptyStrings(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			out = append(out, value)
		}
	}
	return out
}
