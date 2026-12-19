package boss

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"lcroom/internal/control"
	"lcroom/internal/integrations"

	tea "github.com/charmbracelet/bubbletea"
)

type ControlProposal struct {
	Invocation control.Invocation
	Preview    string
}

type ControlInvocationConfirmedMsg struct {
	Invocation        control.Invocation
	OperationRecorded bool
	ChooseModel       bool
}

type ControlInvocationCanceledMsg struct {
	Invocation control.Invocation
}

type ControlInvocationResultMsg struct {
	WorktreeResult    *control.WorktreeRemoveResult
	SubmoduleAlign    *control.GitSubmoduleAlignResult
	IntegrationResult *integrations.Result
	Invocation        control.Invocation
	Status            string
	Activity          *ViewEngineerActivity
	Delivery          *control.EngineerMessageReceipt
	Err               error
	AnnounceInChat    bool
	OperationRecorded bool
	OperationPending  bool
}

type controlProposalError struct {
	err error
}

func (e controlProposalError) Error() string {
	if e.err == nil {
		return "control proposal failed"
	}
	return "control proposal failed: " + e.err.Error()
}

func (e controlProposalError) Unwrap() error {
	return e.err
}

func wrapControlProposalError(err error) error {
	if err == nil {
		return nil
	}
	return controlProposalError{err: err}
}

func validateControlProposalAgainstSnapshot(inv control.Invocation, snapshot StateSnapshot) error {
	if !snapshot.LoadedProjectRefsKnown {
		return nil
	}
	normalized, err := control.ValidateInvocation(inv)
	if err != nil {
		return err
	}
	switch normalized.Capability {
	case control.CapabilityEngineerSendPrompt:
		var input control.EngineerSendPromptInput
		if err := json.Unmarshal(normalized.Args, &input); err != nil {
			return err
		}
		return requireLoadedControlProject(snapshot.LoadedProjects, input.ProjectPath, input.ProjectName)
	case control.CapabilityTodoCreateWorktreeAndStartEngineer:
		var input control.TodoCreateWorktreeAndStartEngineerInput
		if err := json.Unmarshal(normalized.Args, &input); err != nil {
			return err
		}
		return requireLoadedControlProject(snapshot.LoadedProjects, input.ProjectPath, input.ProjectName)
	case control.CapabilityProjectCreateAndStartEngineer:
		var input control.ProjectCreateAndStartEngineerInput
		if err := json.Unmarshal(normalized.Args, &input); err != nil {
			return err
		}
		if controlProjectRefHasPath(snapshot.LoadedProjects, input.ProjectPath) {
			return fmt.Errorf("project is already loaded: %s; use %s for new work in an existing project", input.ProjectPath, control.CapabilityTodoCreateWorktreeAndStartEngineer)
		}
	case control.CapabilityProjectSetCategory:
		var input control.ProjectSetCategoryInput
		if err := json.Unmarshal(normalized.Args, &input); err != nil {
			return err
		}
		// An absolute existing path may intentionally be outside the loaded
		// project set because this control is also the registration boundary.
		if strings.TrimSpace(input.ProjectPath) == "" {
			return requireLoadedControlProject(snapshot.LoadedProjects, "", input.ProjectName)
		}
	}
	return nil
}

func requireLoadedControlProject(projects []ProjectRef, projectPath, projectName string) error {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath != "" {
		projectPath = filepath.Clean(projectPath)
		if controlProjectRefHasPath(projects, projectPath) {
			return nil
		}
		return fmt.Errorf("project is not loaded: %s; use %s when creating or registering a repository", projectPath, control.CapabilityProjectCreateAndStartEngineer)
	}
	projectName = strings.TrimSpace(projectName)
	matchedPath := ""
	for _, project := range projects {
		if !strings.EqualFold(strings.TrimSpace(project.Name), projectName) && !strings.EqualFold(filepath.Base(strings.TrimSpace(project.Path)), projectName) {
			continue
		}
		path := filepath.Clean(strings.TrimSpace(project.Path))
		if matchedPath != "" && path != matchedPath {
			return fmt.Errorf("project name is ambiguous: %s", projectName)
		}
		matchedPath = path
	}
	if matchedPath != "" {
		return nil
	}
	return fmt.Errorf("project is not loaded: %s; use %s when creating or registering a repository", projectName, control.CapabilityProjectCreateAndStartEngineer)
}

func controlProjectRefHasPath(projects []ProjectRef, projectPath string) bool {
	projectPath = filepath.Clean(strings.TrimSpace(projectPath))
	if projectPath == "" || projectPath == "." {
		return false
	}
	for _, project := range projects {
		if filepath.Clean(strings.TrimSpace(project.Path)) == projectPath {
			return true
		}
	}
	return false
}

func controlProposalFromBossAction(action bossAction) (control.Invocation, string, error) {
	capability := control.CapabilityName(strings.TrimSpace(action.ControlCapability))
	if capability == "" {
		return control.Invocation{}, "", errors.New("control proposal needs a capability")
	}
	var payload any
	switch capability {
	case control.CapabilityEngineerSendPrompt:
		payload = control.EngineerSendPromptInput{
			EngineerModelSelection: action.EngineerModelSelection,
			RequestID:              strings.TrimSpace(action.RequestID),
			ProjectPath:            strings.TrimSpace(action.ProjectPath),
			ProjectName:            strings.TrimSpace(action.ProjectName),
			Provider:               control.Provider(strings.TrimSpace(action.EngineerProvider)),
			SessionMode:            control.SessionMode(strings.TrimSpace(action.SessionMode)),
			Prompt:                 bossLosslessControlPrompt(action),
			TodoID:                 action.TodoID,
			TodoLabel:              strings.TrimSpace(action.TodoLabel),
			TodoText:               strings.TrimSpace(action.TodoText),
			Reveal:                 action.Reveal,
		}
	case control.CapabilityAgentTaskCreate:
		payload = control.AgentTaskCreateInput{
			StructuredResults:      action.StructuredResults,
			RepositoryWrite:        action.RepositoryWrite,
			EngineerModelSelection: action.EngineerModelSelection,
			RequestID:              strings.TrimSpace(action.RequestID),
			Title:                  strings.TrimSpace(action.TaskTitle),
			Kind:                   control.AgentTaskKind(strings.TrimSpace(action.TaskKind)),
			ParentTaskID:           strings.TrimSpace(action.ParentTaskID),
			Prompt:                 bossLosslessControlPrompt(action),
			Provider:               control.Provider(strings.TrimSpace(action.EngineerProvider)),
			Reveal:                 action.Reveal,
			Capabilities:           append([]string(nil), action.Capabilities...),
			Resources:              append([]control.ResourceRef(nil), action.Resources...),
		}
	case control.CapabilityAgentTaskContinue:
		payload = control.AgentTaskContinueInput{
			EngineerModelSelection: action.EngineerModelSelection,
			RequestID:              strings.TrimSpace(action.RequestID),
			TaskID:                 strings.TrimSpace(action.TaskID),
			Provider:               control.Provider(strings.TrimSpace(action.EngineerProvider)),
			SessionMode:            control.SessionMode(strings.TrimSpace(action.SessionMode)),
			Prompt:                 bossLosslessControlPrompt(action),
			Reveal:                 action.Reveal,
		}
	case control.CapabilityAgentTaskClose:
		payload = control.AgentTaskCloseInput{
			RequestID:    strings.TrimSpace(action.RequestID),
			TaskID:       strings.TrimSpace(action.TaskID),
			Status:       control.AgentTaskCloseStatus(strings.TrimSpace(action.TaskCloseStatus)),
			Summary:      strings.TrimSpace(action.TaskSummary),
			CloseSession: action.CloseSession,
		}
	case control.CapabilityProjectCreateAndStartEngineer:
		payload = control.ProjectCreateAndStartEngineerInput{
			EngineerModelSelection: action.EngineerModelSelection,
			RequestID:              strings.TrimSpace(action.RequestID),
			ParentPath:             strings.TrimSpace(action.ProjectParentPath),
			ProjectName:            strings.TrimSpace(action.ProjectName),
			TodoText:               strings.TrimSpace(action.TodoText),
			Prompt:                 bossLosslessControlPrompt(action),
			Provider:               control.Provider(strings.TrimSpace(action.EngineerProvider)),
			Reveal:                 action.Reveal,
		}
	case control.CapabilityProjectSetCategory:
		payload = control.ProjectSetCategoryInput{
			RequestID:    strings.TrimSpace(action.RequestID),
			ProjectPath:  strings.TrimSpace(action.ProjectPath),
			ProjectName:  strings.TrimSpace(action.ProjectName),
			CategoryName: strings.TrimSpace(action.ProjectCategoryName),
		}
	case control.CapabilityProjectArchive:
		payload = control.ProjectArchiveInput{
			RequestID:   strings.TrimSpace(action.RequestID),
			ProjectPath: strings.TrimSpace(action.ProjectPath),
			ProjectName: strings.TrimSpace(action.ProjectName),
			Action:      control.ProjectArchiveAction(strings.TrimSpace(action.ProjectArchiveAction)),
			Resources:   append([]control.ResourceRef(nil), action.Resources...),
		}
	case control.CapabilityScratchTaskArchive:
		payload = control.ScratchTaskArchiveInput{
			RequestID:   strings.TrimSpace(action.RequestID),
			ProjectPath: strings.TrimSpace(action.ProjectPath),
			ProjectName: strings.TrimSpace(action.ProjectName),
		}
	case control.CapabilityTodoAdd:
		text := strings.TrimSpace(action.TodoText)
		if text == "" {
			text = strings.TrimSpace(action.Prompt)
		}
		payload = control.TodoAddInput{
			RequestID:   strings.TrimSpace(action.RequestID),
			ProjectPath: strings.TrimSpace(action.ProjectPath),
			ProjectName: strings.TrimSpace(action.ProjectName),
			Text:        text,
		}
	case control.CapabilityTodoCreateWorktreeAndStartEngineer:
		todoText := strings.TrimSpace(action.TodoText)
		prompt := bossLosslessControlPrompt(action)
		if todoText == "" {
			todoText = strings.TrimSpace(action.Prompt)
		}
		payload = control.TodoCreateWorktreeAndStartEngineerInput{
			EngineerModelSelection: action.EngineerModelSelection,
			RequestID:              strings.TrimSpace(action.RequestID),
			ProjectPath:            strings.TrimSpace(action.ProjectPath),
			ProjectName:            strings.TrimSpace(action.ProjectName),
			TodoText:               todoText,
			Prompt:                 prompt,
			Provider:               control.Provider(strings.TrimSpace(action.EngineerProvider)),
			Reveal:                 action.Reveal,
		}
	case control.CapabilityTodoComplete:
		payload = control.TodoCompleteInput{
			RequestID:   strings.TrimSpace(action.RequestID),
			ProjectPath: strings.TrimSpace(action.ProjectPath),
			ProjectName: strings.TrimSpace(action.ProjectName),
			TodoID:      action.TodoID,
			TodoLabel:   strings.TrimSpace(action.TodoLabel),
			TodoText:    strings.TrimSpace(action.TodoText),
			Evidence:    strings.TrimSpace(action.TodoEvidence),
		}
	case control.CapabilitySettingsUpdate:
		payload = control.SettingsUpdateInput{
			RequestID: strings.TrimSpace(action.RequestID),
			Changes:   append([]control.SettingsChange(nil), action.SettingsChanges...),
		}
	case control.CapabilityGitPrepareCommit:
		payload = control.GitPrepareCommitInput{
			RequestID:       strings.TrimSpace(action.RequestID),
			ProjectPath:     strings.TrimSpace(action.ProjectPath),
			ProjectName:     strings.TrimSpace(action.ProjectName),
			Message:         strings.TrimSpace(action.CommitMessage),
			PushAfterCommit: action.PushAfterCommit,
		}
	default:
		return control.Invocation{}, "", fmt.Errorf("unsupported control capability: %s", capability)
	}
	args, err := json.Marshal(payload)
	if err != nil {
		return control.Invocation{}, "", err
	}
	inv := control.Invocation{
		RequestID:  strings.TrimSpace(action.RequestID),
		Capability: capability,
		Args:       args,
	}
	normalized, err := control.ValidateInvocation(inv)
	if err != nil {
		return control.Invocation{}, "", err
	}
	content, err := controlConfirmationContent(normalized)
	if err != nil {
		return control.Invocation{}, "", err
	}
	return normalized, proposalContentWithScopeNote(action.Answer, content), nil
}

func proposalContentWithScopeNote(scopeNote, content string) string {
	scopeNote = strings.TrimSpace(scopeNote)
	content = strings.TrimSpace(content)
	switch {
	case scopeNote == "":
		return content
	case content == "":
		return scopeNote
	default:
		return scopeNote + "\n\n" + content
	}
}

func bossLosslessControlPrompt(action bossAction) string {
	task := strings.TrimSpace(action.Prompt)
	if task == "" || !bossActionHasLosslessPacket(action) {
		return task
	}
	excerpt := strings.TrimSpace(action.IntentExcerpt)
	preserved := strings.TrimSpace(action.PreservedMeaning)
	if preserved == "" {
		preserved = "Preserve the source, metric, timeframe, scope, negations, and explicit exclusions in the user wording above."
	}
	success := strings.TrimSpace(action.SuccessCondition)
	if success == "" {
		success = "Answer the user's original request directly. If available evidence answers a different source, metric, timeframe, or scope, report that mismatch instead of substituting it."
	}

	lines := []string{"Chat lossless task packet:"}
	if excerpt != "" {
		lines = append(lines, "", "Original user wording to preserve:", excerpt)
	}
	lines = append(lines,
		"",
		"Reframed executable task:",
		task,
		"",
		"Preserved meaning:",
		preserved,
		"",
		"Success condition:",
		success,
		"",
		"Report contract:",
		"- Keep source names, metric names, timeframes, and exclusions explicit.",
		"- If the requested evidence is unavailable or a different source was checked, say that plainly and name what was checked instead.",
	)
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func bossActionHasLosslessPacket(action bossAction) bool {
	return strings.TrimSpace(action.IntentExcerpt) != "" ||
		strings.TrimSpace(action.PreservedMeaning) != "" ||
		strings.TrimSpace(action.SuccessCondition) != ""
}

func agentTaskCorrectionGrantLabel(maxCorrections int) string {
	if maxCorrections < 1 {
		return "Correction rounds without asking again: none, every correction is confirmed"
	}
	return fmt.Sprintf("Correction rounds without asking again: %d, for this caller reopening this task with its saved model", maxCorrections)
}

const agentTaskBrowserPreflight = "If browser sign-in is needed, continue in the authorized signed-in session when suitable. An isolated worker checkout uses a separate managed browser profile and may need its own sign-in."

func controlConfirmationContent(inv control.Invocation) (string, error) {
	if inv.Capability == control.CapabilityIntegrationsManage {
		var input control.IntegrationsManageInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		return integrations.Preview(input.Change), nil
	}
	switch inv.Capability {
	case control.CapabilityWorktreeRemove:
		var input control.WorktreeRemoveInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		return strings.Join([]string{
			"Permanently delete linked worktree?",
			input.WorktreePath,
			"All contents, including uncommitted files and build output, will be deleted without a recovery archive.",
			"Git registrations and LCR work state will be cleaned up. Branches, conversation history, and TODO completion state are preserved.",
			"Idle embedded sessions will close. Active engineers and runtimes are not stopped and may recreate files.",
			"Enter deletes; Esc cancels.",
		}, "\n"), nil
	case control.CapabilityEngineerSendPrompt:
		var input control.EngineerSendPromptInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		provider := input.Provider.Label()
		if input.Provider == control.ProviderAuto {
			provider = "the preferred engineer session"
		}
		target := firstNonEmpty(input.ProjectName, input.ProjectPath)
		if target == "" {
			target = "the selected project"
		}
		mode := "resume or open the"
		if input.SessionMode == control.SessionModeNew {
			mode = "start a fresh"
		}
		visibility := "keep it in the background"
		if input.Reveal {
			visibility = "show it afterward"
		}
		lines := []string{fmt.Sprintf("Send this to %s for %s.", provider, target)}
		if input.TodoID > 0 {
			lines = append(lines, "", "Tracked TODO: "+controlTodoLabel(input.TodoID, input.TodoLabel, input.TodoText))
		}
		lines = append(lines,
			"",
			strings.TrimSpace(input.Prompt),
			"",
			fmt.Sprintf("I will %s session and %s. Enter sends; Esc cancels.", mode, visibility),
		)
		return strings.TrimSpace(strings.Join(lines, "\n")), nil
	case control.CapabilityAgentTaskReviewResult:
		var input control.AgentTaskReviewResultInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		return fmt.Sprintf("Review task %s revision %d: %s\n\n%s\n\nEnter records this review; Esc cancels.", input.TaskID, input.Revision, input.Decision, input.Summary), nil
	case control.CapabilityAgentTaskCreate:
		var input control.AgentTaskCreateInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		provider := input.Provider.Label()
		if input.Provider == control.ProviderAuto {
			provider = "the preferred engineer session"
		}
		lines := []string{
			fmt.Sprintf("Create agent task %q and use %s?", input.Title, provider),
			fmt.Sprintf("Exclusive repository write ownership: %t", input.RepositoryWrite),
			fmt.Sprintf("Structured worker results and caller review: %t", input.StructuredResults),
			agentTaskCorrectionGrantLabel(input.MaxCorrections),
			"Model / effort: " + engineerModelSelectionLabel(input.EngineerModelSelection),
			agentTaskBrowserPreflight,
			"",
			strings.TrimSpace(input.Prompt),
			"",
			fmt.Sprintf("Capabilities: %s", strings.Join(input.Capabilities, ", ")),
			fmt.Sprintf("Resources: %s", controlResourceSummary(input.Resources)),
			"Enter runs; Esc cancels.",
		}
		if input.AfterTaskStopped != "" {
			lines = append([]string{"Requires stopped predecessor: " + input.AfterTaskStopped}, lines...)
		}
		return strings.TrimSpace(strings.Join(lines, "\n")), nil
	case control.CapabilityAgentTaskContinue:
		var input control.AgentTaskContinueInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		mode := "resume or open"
		if input.SessionMode == control.SessionModeNew {
			mode = "start fresh"
		}
		lines := []string{
			fmt.Sprintf("Continue agent task %s.", input.TaskID),
			"Model / effort: " + taskContinuationModelLabel(input.EngineerModelSelection),
			"",
			strings.TrimSpace(input.Prompt),
			"",
			fmt.Sprintf("I will %s the task's engineer session. Enter sends; Esc cancels.", mode),
		}
		return strings.TrimSpace(strings.Join(lines, "\n")), nil
	case control.CapabilityAgentTaskClose:
		var input control.AgentTaskCloseInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		title := fmt.Sprintf("Mark agent task %s as %s?", input.TaskID, input.Status)
		detail := ""
		if input.Status == control.AgentTaskCloseArchived {
			title = fmt.Sprintf("Move agent task %s to Trash?", input.TaskID)
			detail = "Its task record and workspace will be deleted automatically after 7 days."
		}
		if input.StopSession {
			title = fmt.Sprintf("Stop agent task %s?", input.TaskID)
			detail = "Interrupt and close its worker, stop its managed runtimes, and release repository ownership. Checkout files are preserved."
		}
		lines := []string{title}
		if detail != "" {
			lines = append(lines, "", detail)
		}
		lines = append(lines,
			"",
			strings.TrimSpace(input.Summary),
			"",
			"Enter confirms; Esc cancels.",
		)
		return strings.TrimSpace(strings.Join(lines, "\n")), nil
	case control.CapabilityScratchTaskArchive:
		var input control.ScratchTaskArchiveInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		target := firstNonEmpty(input.ProjectName, input.ProjectPath)
		lines := []string{
			fmt.Sprintf("Archive scratch task %s?", target),
			"",
			"This moves the task into the scratch-task archive and removes it from the active dashboard.",
			"",
			"Enter confirms; Esc cancels.",
		}
		return strings.TrimSpace(strings.Join(lines, "\n")), nil
	case control.CapabilityProjectArchive:
		var input control.ProjectArchiveInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		verb := "Archive"
		destination := "Archived"
		if input.Action == control.ProjectArchiveActionUnarchive {
			verb = "Unarchive"
			destination = "Active"
		}
		if len(input.Resources) > 0 {
			targets := controlResourceSummary(input.Resources)
			lines := []string{
				fmt.Sprintf("%s %d projects?", verb, len(input.Resources)),
				"",
				fmt.Sprintf("Targets: %s", targets),
				fmt.Sprintf("This moves the projects to the %s tab without changing files on disk.", destination),
				"",
				"Enter confirms; Esc cancels.",
			}
			return strings.TrimSpace(strings.Join(lines, "\n")), nil
		}
		target := firstNonEmpty(input.ProjectName, input.ProjectPath)
		lines := []string{
			fmt.Sprintf("%s project %s?", verb, target),
			"",
			fmt.Sprintf("This moves the project to the %s tab without changing files on disk.", destination),
			"",
			"Enter confirms; Esc cancels.",
		}
		return strings.TrimSpace(strings.Join(lines, "\n")), nil
	case control.CapabilityTodoAdd:
		var input control.TodoAddInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		target := firstNonEmpty(input.ProjectName, input.ProjectPath)
		if target == "" {
			target = "the selected project"
		}
		lines := []string{
			fmt.Sprintf("Add this TODO to %s?", target),
			"",
			strings.TrimSpace(input.Text),
			"",
			"Enter confirms; Esc cancels.",
		}
		return strings.TrimSpace(strings.Join(lines, "\n")), nil
	case control.CapabilityProjectCreateAndStartEngineer:
		var input control.ProjectCreateAndStartEngineerInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		provider := input.Provider.Label()
		if input.Provider == control.ProviderAuto {
			provider = "the preferred engineer"
		}
		lines := []string{
			fmt.Sprintf("Set up Git repository %s and start tracked work with %s?", input.ProjectPath, provider),
			"",
			strings.TrimSpace(input.TodoText),
			"",
			"I will register an existing Git repository at that path, or create one if the path is unused, then add a project TODO, prepare a dedicated worktree, and launch a fresh engineer session there.",
			"Enter sets up and starts; Esc cancels.",
		}
		return strings.TrimSpace(strings.Join(lines, "\n")), nil
	case control.CapabilityProjectSetCategory:
		var input control.ProjectSetCategoryInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		target := firstNonEmpty(input.ProjectName, input.ProjectPath, "the project")
		lines := []string{
			fmt.Sprintf("Place %s in the %s project category?", target, input.CategoryName),
			"",
		}
		if input.ProjectPath != "" {
			lines = append(lines, "Existing folder: "+input.ProjectPath, "")
		}
		lines = append(lines,
			"If the folder is not loaded yet, I will register that existing folder first.",
			"This changes only Little Control Room organization: no project files, TODO, worktree, or engineer session will be created.",
			"",
			"Enter confirms; Esc cancels.",
		)
		return strings.TrimSpace(strings.Join(lines, "\n")), nil
	case control.CapabilityTodoCreateWorktreeAndStartEngineer:
		var input control.TodoCreateWorktreeAndStartEngineerInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		provider := input.Provider.Label()
		if input.Provider == control.ProviderAuto {
			provider = "the preferred engineer"
		}
		target := firstNonEmpty(input.ProjectName, input.ProjectPath, "the selected project")
		lines := []string{
			fmt.Sprintf("Start tracked work for %s with %s?", target, provider),
			"",
			strings.TrimSpace(input.TodoText),
			"",
			"I will create a project TODO, prepare a dedicated worktree, and launch a fresh engineer session there.",
			"Enter starts in a worktree; q adds the TODO without starting; Esc cancels.",
		}
		return strings.TrimSpace(strings.Join(lines, "\n")), nil
	case control.CapabilityTodoComplete:
		var input control.TodoCompleteInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		target := firstNonEmpty(input.ProjectName, input.ProjectPath)
		if target == "" {
			target = "the TODO's project"
		}
		lines := []string{
			fmt.Sprintf("Mark %s complete in %s?", controlTodoLabel(input.TodoID, input.TodoLabel, input.TodoText), target),
		}
		if evidence := strings.TrimSpace(input.Evidence); evidence != "" {
			lines = append(lines, "", evidence)
		}
		lines = append(lines, "", "Enter confirms; Esc cancels.")
		return strings.TrimSpace(strings.Join(lines, "\n")), nil
	case control.CapabilitySettingsUpdate:
		var input control.SettingsUpdateInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		lines := []string{"Update Little Control Room settings?"}
		for _, change := range input.Changes {
			lines = append(lines, "- "+controlSettingsChangeSummary(change))
		}
		lines = append(lines, "", "Enter saves these settings; Esc cancels.")
		return strings.TrimSpace(strings.Join(lines, "\n")), nil
	case control.CapabilityGitPrepareCommit:
		var input control.GitPrepareCommitInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			return "", err
		}
		target := firstNonEmpty(input.ProjectName, input.ProjectPath)
		if target == "" {
			target = "the selected project"
		}
		action := "commit preview"
		confirm := "The normal commit dialog will still require Enter before committing."
		if input.PushAfterCommit {
			action = "commit & push preview"
			confirm = "The normal commit dialog will still require Alt+Enter before committing and pushing."
		}
		lines := []string{
			fmt.Sprintf("Open the %s for %s?", action, target),
		}
		if message := strings.TrimSpace(input.Message); message != "" {
			lines = append(lines, "", "Message seed: "+message)
		}
		lines = append(lines,
			"",
			confirm,
			"Enter opens the preview; Esc cancels.",
		)
		return strings.TrimSpace(strings.Join(lines, "\n")), nil
	default:
		return "", fmt.Errorf("unsupported control capability: %s", inv.Capability)
	}
}

func controlSettingsChangeSummary(change control.SettingsChange) string {
	field := strings.ReplaceAll(string(change.Field), "_", " ")
	switch change.Operation {
	case control.SettingsUpdateAppendUnique:
		return fmt.Sprintf("Add %s to %s", strings.Join(change.Values, ", "), field)
	case control.SettingsUpdateRemove:
		return fmt.Sprintf("Remove %s from %s", strings.Join(change.Values, ", "), field)
	case control.SettingsUpdateSet:
		if controlSettingsChangeUsesBool(change.Field) {
			return fmt.Sprintf("Set %s to %t", field, change.BoolValue)
		}
		if len(change.Values) > 0 {
			return fmt.Sprintf("Set %s to %s", field, strings.Join(change.Values, ", "))
		}
		return fmt.Sprintf("Set %s to %s", field, change.Value)
	default:
		return fmt.Sprintf("Update %s", field)
	}
}

func controlSettingsChangeUsesBool(field control.SettingsField) bool {
	switch field {
	case control.SettingsFieldPrivacyMode, control.SettingsFieldHideReasoningSections:
		return true
	default:
		return false
	}
}

func controlTodoLabel(id int64, shortLabel, text string) string {
	label := fmt.Sprintf("TODO #%d", id)
	display := strings.TrimSpace(shortLabel)
	if display == "" {
		display = clipText(strings.Join(strings.Fields(strings.TrimSpace(text)), " "), 72)
	}
	if display != "" {
		label += " " + display
	}
	return label
}

func controlResourceSummary(resources []control.ResourceRef) string {
	if len(resources) == 0 {
		return "none"
	}
	parts := make([]string, 0, minInt(len(resources), 5))
	for _, resource := range resources {
		label := strings.TrimSpace(resource.Label)
		switch resource.Kind {
		case control.ResourceProcess:
			if resource.PID > 0 {
				label = strings.TrimSpace(fmt.Sprintf("pid %d %s", resource.PID, label))
			}
		case control.ResourcePort:
			if resource.Port > 0 {
				label = strings.TrimSpace(fmt.Sprintf("port %d %s", resource.Port, label))
			}
		case control.ResourceProject:
			label = firstNonEmpty(resource.ProjectPath, resource.Path, label)
		case control.ResourceFile:
			label = firstNonEmpty(resource.Path, label)
		case control.ResourceAgentTask:
			label = firstNonEmpty(resource.ID, label)
		case control.ResourceEngineerSession:
			label = firstNonEmpty(resource.SessionID, label)
		}
		if label == "" {
			label = string(resource.Kind)
		}
		parts = append(parts, label)
		if len(parts) >= 5 {
			break
		}
	}
	return strings.Join(parts, ", ")
}

func controlResultContent(msg ControlInvocationResultMsg) string {
	status := strings.TrimSpace(msg.Status)
	if msg.Err != nil {
		errText := strings.TrimSpace(msg.Err.Error())
		switch {
		case status == "":
			status = errText
		case errText != "" && status != errText && !strings.Contains(status, errText):
			status += ": " + errText
		}
		return "I could not complete that control action: " + status
	}
	if status == "" {
		status = "Control action completed."
	}
	if result := msg.IntegrationResult; result != nil {
		status += "\n\n" + result.Activation
		for _, path := range result.ChangedPaths {
			status += "\nChanged: " + path
		}
		for _, path := range result.BackupPaths {
			status += "\nRecovery: " + path
		}
		if result.Check != nil && len(result.Check.Tools) > 0 {
			status += "\nDiscovered tools: " + strings.Join(result.Check.Tools, ", ")
		}
	}
	return status
}

func copyControlInvocation(inv control.Invocation) control.Invocation {
	out := inv
	if inv.Args != nil {
		out.Args = append([]byte(nil), inv.Args...)
	}
	return out
}

func controlProposalIsEngineerHandoff(inv control.Invocation) bool {
	switch inv.Capability {
	case control.CapabilityEngineerSendPrompt, control.CapabilityProjectCreateAndStartEngineer, control.CapabilityTodoCreateWorktreeAndStartEngineer, control.CapabilityAgentTaskCreate, control.CapabilityAgentTaskContinue:
		return true
	default:
		return false
	}
}

func controlProposalStatus(inv control.Invocation) string {
	switch inv.Capability {
	case control.CapabilityEngineerSendPrompt:
		return "Ready to send to engineer with Enter, or Esc to cancel"
	case control.CapabilityProjectCreateAndStartEngineer:
		return "Ready to set up the repository and start tracked work with Enter, or cancel with Esc"
	case control.CapabilityTodoCreateWorktreeAndStartEngineer:
		return "Ready to start tracked work with Enter, add TODO only with q, or cancel with Esc"
	case control.CapabilityAgentTaskCreate, control.CapabilityAgentTaskContinue:
		return "Ready to run engineer task with Enter, or Esc to cancel"
	case control.CapabilityGitPrepareCommit:
		return "Ready to open commit preview with Enter, or Esc to cancel"
	default:
		return "Confirm control action with Enter, or Esc to cancel"
	}
}

func controlProposalFooterHint(inv control.Invocation) string {
	if controlProposalIsEngineerHandoff(inv) {
		if inv.Capability == control.CapabilityTodoCreateWorktreeAndStartEngineer {
			return "Enter starts in worktree | q adds TODO only | Esc cancels"
		}
		if inv.Capability == control.CapabilityProjectCreateAndStartEngineer {
			return "Enter sets up repository and starts | Esc cancels"
		}
		return "Enter sends to engineer | Esc cancels"
	}
	if inv.Capability == control.CapabilityGitPrepareCommit {
		return "Enter opens commit preview | Esc cancels"
	}
	return "Enter confirms action | Esc cancels"
}

func ControlProposalSubmittingStatus(inv control.Invocation) string {
	switch inv.Capability {
	case control.CapabilityWorktreeRemove:
		return "Removing linked worktree..."
	case control.CapabilityEngineerSendPrompt:
		return "Sending request to engineer session..."
	case control.CapabilityProjectCreateAndStartEngineer:
		return "Setting up Git repository and tracked worktree..."
	case control.CapabilityTodoCreateWorktreeAndStartEngineer:
		return "Creating tracked TODO and dedicated worktree..."
	case control.CapabilityAgentTaskCreate, control.CapabilityAgentTaskContinue:
		return "Sending request to engineer task..."
	case control.CapabilityGitPrepareCommit:
		return "Opening commit preview..."
	case control.CapabilityGitSubmoduleAlign:
		return "Aligning submodule worktree..."
	default:
		return "Running control action..."
	}
}

func (m Model) ControlConfirmationActive() bool {
	return m.pendingControl != nil || m.pendingGoal != nil
}

func (m Model) TodoOnlyConfirmationActive() bool {
	return m.pendingControl != nil && m.pendingControl.Invocation.Capability == control.CapabilityTodoCreateWorktreeAndStartEngineer
}

func (m Model) updateControlConfirmation(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.pendingControl == nil {
		return m, nil
	}
	switch msg.String() {
	case "pgup", "pgdown", "home", "end":
		_, maxScroll, err := RenderPermissionConfirmationDialog(control.Operation{Source: "chat", Invocation: m.pendingControl.Invocation}, PermissionConfirmationOptions{Preview: m.pendingControl.Preview, ScrollOffset: m.controlScrollOffset}, m.width, m.height)
		if err != nil {
			return m, nil
		}
		switch msg.String() {
		case "pgup":
			m.controlScrollOffset -= maxInt(1, m.height/2)
		case "pgdown":
			m.controlScrollOffset += maxInt(1, m.height/2)
		case "home":
			m.controlScrollOffset = 0
		case "end":
			m.controlScrollOffset = maxScroll
		}
		m.controlScrollOffset = maxInt(0, minInt(m.controlScrollOffset, maxScroll))
		return m, nil
	case "enter", "m":
		chooseModel := msg.String() == "m"
		if chooseModel && !canChooseEngineerHandoffModel(m.pendingControl.Invocation) {
			return m, nil
		}
		if !m.embedded {
			m.status = "Control actions need the main TUI host"
			return m, nil
		}
		inv := copyControlInvocation(m.pendingControl.Invocation)
		m.pendingControl = nil
		m.status = ControlProposalSubmittingStatus(inv)
		if chooseModel {
			m.status = "Choose the model for this engineer handoff"
		}
		return m, func() tea.Msg {
			return ControlInvocationConfirmedMsg{Invocation: inv, ChooseModel: chooseModel}
		}
	case "esc", "ctrl+c":
		inv := copyControlInvocation(m.pendingControl.Invocation)
		m.pendingControl = nil
		m.status = "Control action canceled"
		m = m.recordOperationalNotice("control_canceled", "notice", "The user canceled a pending control action.")
		m.appendDeskEvent("control", "cancel", "The pending control action was canceled.")
		m.syncLayout(false)
		if control.IsExternalOperationID(inv.RequestID) {
			return m, func() tea.Msg { return ControlInvocationCanceledMsg{Invocation: inv} }
		}
		return m, nil
	case "q":
		if m.pendingControl.Invocation.Capability != control.CapabilityTodoCreateWorktreeAndStartEngineer {
			m.status = controlProposalStatus(m.pendingControl.Invocation)
			return m, nil
		}
		if control.IsExternalOperationID(m.pendingControl.Invocation.RequestID) {
			m.status = "Use Enter or Esc for an externally proposed tracked-work operation"
			return m, nil
		}
		if !m.embedded {
			m.status = "Control actions need the main TUI host"
			return m, nil
		}
		var input control.TodoCreateWorktreeAndStartEngineerInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err != nil {
			m.status = "Could not prepare TODO-only action: " + err.Error()
			return m, nil
		}
		if input.TodoID > 0 {
			m.status = "This request uses an existing TODO; Esc keeps it without launching."
			return m, nil
		}
		if input.TodoOwnerPath != "" {
			input.ProjectPath = input.TodoOwnerPath
		}
		args, err := json.Marshal(control.TodoAddInput{
			RequestID:   strings.TrimSpace(input.RequestID),
			ProjectPath: strings.TrimSpace(input.ProjectPath),
			ProjectName: strings.TrimSpace(input.ProjectName),
			Text:        strings.TrimSpace(input.TodoText),
		})
		if err != nil {
			m.status = "Could not prepare TODO-only action: " + err.Error()
			return m, nil
		}
		inv, err := control.ValidateInvocation(control.Invocation{
			RequestID:  strings.TrimSpace(input.RequestID),
			Capability: control.CapabilityTodoAdd,
			Args:       args,
		})
		if err != nil {
			m.status = "Could not prepare TODO-only action: " + err.Error()
			return m, nil
		}
		m.pendingControl = nil
		m.status = "Adding project TODO without starting work..."
		return m, func() tea.Msg { return ControlInvocationConfirmedMsg{Invocation: inv} }
	default:
		m.status = controlProposalStatus(m.pendingControl.Invocation)
		return m, nil
	}
}

func (m Model) applyControlInvocationResult(msg ControlInvocationResultMsg) (tea.Model, tea.Cmd) {
	m.pendingControl = nil
	content := controlResultContent(msg)
	var cmds []tea.Cmd
	if msg.Err != nil {
		m.status = operationalStatusLine(content, "Control action failed")
		m = m.recordOperationalNotice("control_failed", "error", content)
		m.appendDeskEvent("control", "failed", content)
	} else {
		fallback := "Control action completed"
		noticeKind := "control_completed"
		eventState := "done"
		if msg.OperationPending {
			fallback = "Control action queued"
			noticeKind = "control_queued"
			eventState = "queued"
		}
		m.status = operationalStatusLine(content, fallback)
		m = m.recordOperationalNotice(noticeKind, "notice", content)
		if msg.Activity != nil {
			m = m.recordTransientEngineerActivity(*msg.Activity)
			m.appendDeskEvent("engineer", "start", bossDeskActivityEventSummary(*msg.Activity, content))
		} else {
			m.appendDeskEvent("control", eventState, content)
		}
	}
	if msg.AnnounceInChat {
		var saved ChatMessage
		var ok bool
		if m.helpChat && (controlResultIsEngineerEvent(msg) || msg.Invocation.Capability == control.CapabilityWorktreeRemove) {
			saved, ok = m.appendAssistantEventMessage(content)
		} else {
			saved, ok = m.appendAssistantChatMessage(content)
		}
		if ok {
			cmds = append(cmds, m.saveBossChatMessageCmd(saved))
		}
	}
	m.syncLayout(msg.AnnounceInChat)
	if m.svc != nil {
		cmds = append(cmds, m.loadStateCmd())
	}
	return m, tea.Batch(cmds...)
}

func (m Model) applyHostNotice(msg HostNoticeMsg) (tea.Model, tea.Cmd) {
	content := strings.TrimSpace(msg.Content)
	if content == "" {
		return m, nil
	}
	m = m.recordOperationalNotice("host_update", "notice", content)
	m.appendDeskEvent("host", "update", content)
	var cmds []tea.Cmd
	if msg.AnnounceInChat {
		if saved, ok := m.appendAssistantEventMessage(content, msg.Handoff); ok {
			cmds = append(cmds, m.saveBossChatMessageCmd(saved))
		}
	}
	m.status = operationalStatusLine(content, "Host update")
	m.syncLayout(msg.AnnounceInChat)
	return m, tea.Batch(cmds...)
}

func controlResultIsEngineerEvent(msg ControlInvocationResultMsg) bool {
	if msg.Activity != nil {
		return true
	}
	switch msg.Invocation.Capability {
	case control.CapabilityEngineerSendPrompt,
		control.CapabilityAgentTaskCreate,
		control.CapabilityAgentTaskContinue,
		control.CapabilityAgentTaskClose,
		control.CapabilityProjectCreateAndStartEngineer,
		control.CapabilityTodoCreateWorktreeAndStartEngineer:
		return true
	default:
		return false
	}
}

func operationalStatusLine(content, fallback string) string {
	line := strings.Join(strings.Fields(content), " ")
	if line == "" {
		line = fallback
	}
	return clipText(line, 160)
}
