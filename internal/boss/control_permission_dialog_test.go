package boss

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"lcroom/internal/control"
)

func TestPermissionChoicesRemainVisibleWithLongPrompts(t *testing.T) {
	args, _ := json.Marshal(control.EngineerSendPromptInput{ProjectPath: "/target", Provider: control.ProviderCodex, TargetSessionID: "worker", SessionMode: control.SessionModeResumeOrNew, Prompt: strings.Repeat("Review and continue. ", 300)})
	op := control.Operation{Capability: control.CapabilityEngineerSendPrompt, ProjectPath: "/caller", Provider: "codex", SessionKey: "key", ResumeOnSuccess: true, Invocation: control.Invocation{RequestID: "op", Capability: control.CapabilityEngineerSendPrompt, Args: args}}
	for _, height := range []int{18, 24, 40} {
		view, _, err := RenderPermissionConfirmationDialog(op, PermissionConfirmationOptions{}, 80, height)
		if err != nil {
			t.Fatal(err)
		}
		plain := strings.Join(strings.Fields(ansi.Strip(view)), " ")
		for _, want := range []string{"1 Just this once", "2 24 hours", "3 This sender session", "4 Always both ways · caller ↔ target", "Enter confirm", "Esc deny"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("height %d missing %q: %s", height, want, plain)
			}
		}
		if strings.Contains(plain, "Always, from any") {
			t.Fatalf("height %d offers two kinds of always: %s", height, plain)
		}
	}
}

func TestPermissionDetailsCanBeReadOnShortScreens(t *testing.T) {
	args, _ := json.Marshal(control.EngineerSendPromptInput{ProjectPath: "/target", Provider: control.ProviderCodex, TargetSessionID: "worker", SessionMode: control.SessionModeResumeOrNew, Prompt: strings.Repeat("Review and continue.\n", 60) + "Last prompt line"})
	op := control.Operation{Capability: control.CapabilityEngineerSendPrompt, ProjectPath: "/caller", Provider: "codex", SessionKey: "key", Invocation: control.Invocation{Capability: control.CapabilityEngineerSendPrompt, Args: args}}
	summary, _, err := RenderPermissionConfirmationDialog(op, PermissionConfirmationOptions{}, 80, 60)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(summary, "Full request details") || strings.Contains(summary, `"prompt":`) {
		t.Fatal("raw JSON is visible by default")
	}
	expanded, _, err := RenderPermissionConfirmationDialog(op, PermissionConfirmationOptions{ShowDetails: true}, 80, 60)
	if err != nil || lipgloss.Height(summary) >= lipgloss.Height(expanded) {
		t.Fatal("hiding JSON did not shrink the dialog", err)
	}
	_, limit, err := RenderPermissionConfirmationDialog(op, PermissionConfirmationOptions{ShowDetails: true}, 80, 18)
	if err != nil || limit == 0 {
		t.Fatalf("missing scrollable content: %d %v", limit, err)
	}
	readable := ""
	for offset := 0; offset <= limit; offset++ {
		view, _, err := RenderPermissionConfirmationDialog(op, PermissionConfirmationOptions{ScrollOffset: offset, ShowDetails: true}, 80, 18)
		if err != nil {
			t.Fatal(err)
		}
		plain := strings.Join(strings.Fields(ansi.Strip(view)), " ")
		readable += plain + "\n"
		if !strings.Contains(plain, "1 Just this once") {
			t.Fatal("scrolling hid permission choices")
		}
	}
	for _, want := range []string{"Recipient's session model", "worker", "Last prompt line"} {
		if !strings.Contains(readable, want) {
			t.Fatalf("cannot review %q on a short screen", want)
		}
	}
}

func TestPermissionChoicesExplainTheHighlightedScope(t *testing.T) {
	args, _ := json.Marshal(control.TodoAddInput{ProjectPath: "/projects/webshop", Text: "Track progress"})
	op := control.Operation{Capability: control.CapabilityTodoAdd, ProjectPath: "/projects/webshop", Provider: "codex", SessionKey: "key", Invocation: control.Invocation{Capability: control.CapabilityTodoAdd, Args: args}}
	if got := PermissionChoices(op, "", false, false); len(got) != 3 || got[2] != PermissionAllowAlways {
		t.Fatalf("choices = %v", got)
	}
	if got := PermissionChoices(op, "needs a fetch", false, false); len(got) != 1 {
		t.Fatalf("unavailable standing permission still offered: %v", got)
	}
	for selected, want := range []string{"asks again next time", "from this Codex session run without asking", "future Codex sessions in this project"} {
		view, _, err := RenderPermissionConfirmationDialog(op, PermissionConfirmationOptions{Selected: selected}, 100, 40)
		if err != nil {
			t.Fatal(err)
		}
		plain := strings.Join(strings.Fields(ansi.Strip(view)), " ")
		if !strings.Contains(plain, "3 Always, from any Codex session in webshop") || !strings.Contains(plain, want) {
			t.Fatalf("selection %d missing %q: %s", selected, want, plain)
		}
	}
}

func TestWorkerDelegationChoiceExplainsScopeOnShortScreens(t *testing.T) {
	args := json.RawMessage(`{"title":"Implement a worker task","prompt":"Implement","provider":"codex","model":"worker-model"}`)
	op := control.Operation{ProjectPath: "/projects/organizer", Provider: "claude_code", SessionKey: "key", Invocation: control.Invocation{Capability: control.CapabilityAgentTaskCreate, Args: args}}
	if choices := PermissionChoices(op, "", false, false); len(choices) != 3 {
		t.Fatalf("unverified parent ownership offers worker management: %v", choices)
	}
	choices := PermissionChoices(op, "", true, false)
	if len(choices) != 4 || choices[3] != PermissionAllowSessionWorkers {
		t.Fatalf("worker choices = %v", choices)
	}
	if choices := PermissionChoices(op, "unavailable", true, false); len(choices) != 1 {
		t.Fatalf("unavailable worker permission offered: %v", choices)
	}
	for _, height := range []int{18, 24, 40} {
		view, _, err := RenderPermissionConfirmationDialog(op, PermissionConfirmationOptions{Selected: 3, WorkerDelegationEligible: true}, 80, height)
		if err != nil {
			t.Fatal(err)
		}
		plain := strings.Join(strings.Fields(ansi.Strip(view)), " ")
		for _, want := range []string{"1 Just this once", "4 Manage workers for this Claude Code session", "unlimited workers", "choose their models", "No worker inherits", "/collab.", "Enter confirm", "Esc deny"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("height %d missing %q: %s", height, want, plain)
			}
		}
		if lipgloss.Height(view) > height {
			t.Fatalf("dialog exceeds %d rows: %d", height, lipgloss.Height(view))
		}
	}
}

func TestWorkerRunMessagesPreviewIsSeparateAndOffByDefault(t *testing.T) {
	op := control.Operation{ID: "lcrop_one", ProjectPath: "/checkout", Provider: "codex", SessionKey: "caller",
		Capability: control.CapabilityAgentTaskCreate, Invocation: control.Invocation{Capability: control.CapabilityAgentTaskCreate,
			Args: json.RawMessage(`{"title":"Build","prompt":"Compile","structured_results":true,"provider":"claude_code","model":"fixture"}`)}}
	opts := PermissionConfirmationOptions{WorkerDelegationEligible: true}
	choices := opts.Choices(op)
	if len(choices) != 6 || choices[0] != PermissionAllowOnce || choices[3] != PermissionAllowSessionWorkers ||
		choices[4] != PermissionAllowWorkerRunMessages || choices[5] != PermissionAllowDirectorMessages {
		t.Fatal(choices)
	}
	for _, selected := range []int{4, 5} {
		opts.Selected = selected
		for _, height := range []int{18, 30} {
			view, _, err := RenderPermissionConfirmationDialog(op, opts, 86, height)
			plain := strings.Join(strings.Fields(ansi.Strip(view)), " ")
			if err != nil || !strings.Contains(plain, "Just this worker") || !strings.Contains(plain, "24 hours") ||
				selected == 5 && (!strings.Contains(plain, "unlimited workers") || !strings.Contains(plain, "future structured")) ||
				!strings.Contains(plain, "/collab") || lipgloss.Height(view) > height {
				t.Fatal(view, err)
			}
		}
	}
}

func TestWorkerCleanupChoiceNeedsHostOwnershipAndExplainsDeletion(t *testing.T) {
	op := control.Operation{ProjectPath: "/projects/organizer", Provider: "claude_code", SessionKey: "key",
		Invocation: control.Invocation{Capability: control.CapabilityWorktreeRemove, Args: json.RawMessage(`{"worktree_path":"/workers/one"}`)}}
	if choices := PermissionChoices(op, "", false, false); len(choices) != 1 {
		t.Fatal("unverified ownership offers cleanup permission", choices)
	}
	if choices := PermissionChoices(op, "", false, true); len(choices) != 2 || choices[1] != PermissionAllowSessionWorkerCleanup {
		t.Fatal(choices)
	}
	for _, height := range []int{18, 24, 40} {
		view, _, err := RenderPermissionConfirmationDialog(op, PermissionConfirmationOptions{Selected: 1, WorkerCleanupEligible: true}, 80, height)
		if err != nil {
			t.Fatal(err)
		}
		plain := strings.Join(strings.Fields(ansi.Strip(view)), " ")
		for _, want := range []string{"1 Just this once", "2 Delete worker worktrees for this Claude Code session", "this exact session", "uncommitted and untracked files", "No recovery archive", "Other worktrees still need approval", "/collab", "Enter confirm", "Esc deny"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("height %d missing %q: %s", height, want, plain)
			}
		}
		if lipgloss.Height(view) > height {
			t.Fatalf("dialog exceeds %d rows: %d", height, lipgloss.Height(view))
		}
		if strings.Contains(plain, "Always,") {
			t.Fatal("cross-session deletion offered")
		}
	}
}

func TestTaskCreationShowsBrowserAndCorrectionScopeBeforeDispatch(t *testing.T) {
	inv := validatedControlInvocationForTest(t, control.CapabilityAgentTaskCreate, control.AgentTaskCreateInput{
		Title: "Browser work", Prompt: "Use the browser", Kind: control.AgentTaskKindAgent,
		Provider: control.ProviderCodex, StructuredResults: true, MaxCorrections: 2,
	})
	view, _, err := RenderPermissionConfirmationDialog(control.Operation{Capability: inv.Capability, Invocation: inv}, PermissionConfirmationOptions{}, 96, 50)
	if err != nil {
		t.Fatal(err)
	}
	plain := strings.Join(strings.Fields(ansi.Strip(view)), " ")
	for _, want := range []string{"Correction rounds without asking again: 2", "authorized signed-in session", "separate managed browser profile"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("approval preview missing %q: %s", want, plain)
		}
	}
}

func TestExactMessageScopeAppearsOnlyForAnExplicitRecipient(t *testing.T) {
	input := control.EngineerSendPromptInput{ProjectPath: "/target", Provider: control.ProviderClaudeCode,
		TargetSessionID: "recipient-id", SessionMode: control.SessionModeResumeOrNew, Prompt: "Report progress"}
	for _, current := range []bool{false, true} {
		input.FollowCurrentSession = current
		if current {
			input.TargetSessionID = ""
		}
		inv := validatedControlInvocationForTest(t, control.CapabilityEngineerSendPrompt, input)
		op := control.Operation{Capability: inv.Capability, Invocation: inv, ProjectPath: "/caller", Provider: "codex", SessionKey: "caller-key"}
		choices := PermissionChoices(op, "", false, false)
		if current {
			for _, choice := range choices {
				if choice == PermissionAllowExactMessage {
					t.Fatal("exact-session permission offered for follow-current routing")
				}
			}
			continue
		}
		view, _, err := RenderPermissionConfirmationDialog(op, PermissionConfirmationOptions{Selected: 1}, 100, 50)
		if err != nil {
			t.Fatal(err)
		}
		plain := strings.Join(strings.Fields(ansi.Strip(view)), " ")
		for _, want := range []string{"24 hours", "caller-key", "recipient-id", "/target", "/collab"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("exact permission review lacks %q: %s", want, plain)
			}
		}
	}
}

func TestReviewedCorrectionChoiceShowsVerifiedScope(t *testing.T) {
	inv := validatedControlInvocationForTest(t, control.CapabilityAgentTaskContinue, control.AgentTaskContinueInput{
		TaskID: "agt_fixture", Provider: control.ProviderCodex, SessionMode: control.SessionModeResumeOrNew, Prompt: "Fix review findings",
	})
	op := control.Operation{Capability: inv.Capability, Invocation: inv}
	if choices := PermissionChoices(op, "", false, false); len(choices) != 1 {
		t.Fatalf("host had not verified a correction: %+v", choices)
	}
	view, _, err := RenderPermissionConfirmationDialog(op, PermissionConfirmationOptions{
		Selected: 1, ReviewedCorrectionPreview: "Exact worker fixture-session, model fixture-model, revision 1.",
	}, 92, 40)
	if err != nil {
		t.Fatal(err)
	}
	plain := strings.Join(strings.Fields(ansi.Strip(view)), " ")
	for _, want := range []string{"fixture-session", "fixture-model", "two reviewed corrections", "24 hours", "Revoke in task actions"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("review missing %q: %s", want, plain)
		}
	}
}

func TestManagerScheduleConfirmationKeepsLastLine(t *testing.T) {
	for _, tc := range []struct {
		capability control.CapabilityName
		input      any
		last       string
	}{
		{control.CapabilityManagerSchedule, control.ManagerScheduleInput{ProjectPath: "/example", Role: "daily_manager", Revision: 1, Provider: control.ProviderCodex, SessionID: "thread", Duty: "Read only\nKeep this condition", Timezone: "UTC", LocalTime: "09:00", Days: 7}, "Keep this condition"},
		{control.CapabilityManagerScheduleStop, control.ManagerScheduleStopInput{ID: "daily", Action: "cancel"}, "cancel"},
	} {
		raw, _ := json.Marshal(tc.input)
		inv := control.Invocation{RequestID: "proposal", Capability: tc.capability, Args: raw}
		view, _, err := RenderPermissionConfirmationDialog(control.Operation{Invocation: inv, Capability: tc.capability}, PermissionConfirmationOptions{}, 120, 48)
		if err != nil || !strings.Contains(view, tc.last) {
			t.Fatalf("missing %q in %s, %v", tc.last, view, err)
		}
	}
}
