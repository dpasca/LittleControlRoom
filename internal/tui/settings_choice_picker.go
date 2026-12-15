package tui

import (
	"fmt"
	"strings"

	"lcroom/internal/claudecli"
	"lcroom/internal/codexapp"
	"lcroom/internal/config"
	"lcroom/internal/todocapture"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type settingsChoiceOption struct {
	Value       string
	Label       string
	Summary     string
	Description string
}

type settingsChoicePickerState struct {
	FieldIndex int
	Selected   int
}

func settingsFieldUsesChoicePicker(fieldIndex int) bool {
	switch fieldIndex {
	case settingsFieldLCAgentRoutePreset,
		settingsFieldLCAgentReasoning,
		settingsFieldProjectReasoning,
		settingsFieldLCAgentAuto,
		settingsFieldLCAgentAdminWrite,
		settingsFieldMobileEnabled,
		settingsFieldAgentInstructions,
		settingsFieldMobileInputEnabled,
		settingsFieldMobileAccessMode,
		settingsFieldBossChatOllamaThinking,
		settingsFieldLCAgentToolProfile,
		settingsFieldLCAgentContextProfile,
		settingsFieldClaudePermissionMode,
		settingsFieldEngineerTodoCaptureMode,
		settingsFieldConflictResolverProvider:
		return true
	default:
		return false
	}
}

func settingsChoiceOptionsForField(fieldIndex int) []settingsChoiceOption {
	switch fieldIndex {
	case settingsFieldClaudePermissionMode:
		return []settingsChoiceOption{
			{
				Value:       string(claudecli.PermissionModeAuto),
				Label:       "Auto",
				Summary:     "Let Claude work while a classifier reviews risky actions.",
				Description: "Recommended default. Routine reads and workspace edits proceed; risky shell or network actions receive a second safety review, and explicit asks route to Little Control Room.",
			},
			{
				Value:       string(claudecli.PermissionModeBypassPermissions),
				Label:       "Bypass Permissions",
				Summary:     "Skip Claude Code's permission checks.",
				Description: "Highest-risk escape hatch for an environment you have independently sandboxed. Little Control Room's destructive-command hook still runs, but Claude's permission classifier and approval bridge do not.",
			},
			{
				Value:       string(claudecli.PermissionModeAcceptEdits),
				Label:       "Accept Edits",
				Summary:     "Allow file edits and ask about other unmatched tools.",
				Description: "Useful when edits are trusted but shell, network, and other actions should still be routed for approval.",
			},
			{
				Value:       string(claudecli.PermissionModeManual),
				Label:       "Manual",
				Summary:     "Route unmatched actions to Little Control Room.",
				Description: "Most interactive normal mode. If the callback bridge is unavailable, Little Control Room fails closed with Don't Ask instead.",
			},
			{
				Value:       string(claudecli.PermissionModeDontAsk),
				Label:       "Don't Ask",
				Summary:     "Run pre-approved actions and deny the rest.",
				Description: "Non-interactive fail-closed mode for workflows that should never pause for permission input.",
			},
			{
				Value:       string(claudecli.PermissionModePlan),
				Label:       "Plan",
				Summary:     "Keep Claude focused on inspection and planning.",
				Description: "Use when you want a plan before allowing implementation actions.",
			},
		}
	case settingsFieldLCAgentRoutePreset:
		return []settingsChoiceOption{
			{
				Value:       config.LCAgentSingleModel,
				Label:       "One Model for Everything",
				Summary:     "Choose one model; coding and helper work follow it.",
				Description: "Pick any provider and model below. Utility work uses that same model; images go directly to it when image input is known or verified. Changing the model updates every role. Separate routes are available under Custom Routing.",
			},
			{
				Value:       "",
				Label:       "Custom Routing",
				Summary:     "Choose a main model and optional secondary models.",
				Description: "Configure utility work and a fallback vision model separately. Native vision on the main model takes precedence. Permissions and context budgets remain independent.",
			},
			{
				Value:       "quality",
				Label:       "OpenAI Coding (legacy)",
				Summary:     "Fixed model: OpenAI / " + lcagentModelForRoutePreset("quality"),
				Description: "Existing Quality Coding preset with low reasoning and larger retained context. Choose One Model for Everything to select your own model.",
			},
			{
				Value:       "mimo-2.5-pro-low",
				Label:       "MiMo 2.5 Pro Low",
				Summary:     "Xiaomi MiMo-V2.5-Pro low-reasoning benchmark lane.",
				Description: "Useful as the baseline direct Xiaomi MiMo coding route.",
			},
			{
				Value:       "mimo-2.5-pro-high",
				Label:       "MiMo 2.5 Pro High",
				Summary:     "Xiaomi MiMo-V2.5-Pro high-reasoning benchmark lane.",
				Description: "Use this to test whether extra reasoning improves direct Xiaomi MiMo coding work.",
			},
			{
				Value:       "mimo-2.5-pro-max",
				Label:       "MiMo 2.5 Pro Max",
				Summary:     "Xiaomi MiMo-V2.5-Pro max-reasoning benchmark lane.",
				Description: "Use this as the deepest direct Xiaomi MiMo route while it remains price-competitive.",
			},
			{
				Value:       "cheap-scout",
				Label:       "Cheap Scout",
				Summary:     "Lower-cost read-first lane for bounded exploration.",
				Description: "Useful for quick orientation, small follow-up tasks, and low-risk summaries.",
			},
		}
	case settingsFieldLCAgentReasoning:
		return []settingsChoiceOption{
			{Value: "", Label: "Provider Default", Summary: "Omit explicit reasoning effort.", Description: "Lets the selected provider or route preset decide the reasoning behavior."},
			{Value: "low", Label: "Low", Summary: "Use light reasoning.", Description: "Good for ordinary coding turns where responsiveness matters."},
			{Value: "medium", Label: "Medium", Summary: "Use moderate reasoning.", Description: "A middle setting for more involved tasks."},
			{Value: "high", Label: "High", Summary: "Use deeper reasoning.", Description: "Best for difficult reviews, refactors, or debugging sessions."},
		}
	case settingsFieldProjectReasoning:
		return settingsProjectReasoningChoiceOptions(codexapp.LCAgentReasoningEffortOptionsForProvider(""))
	case settingsFieldLCAgentAuto:
		return []settingsChoiceOption{
			{Value: "off", Label: "Off", Summary: "Deny file edits and non-read commands.", Description: "Use when you want LCAgent to inspect and explain before changing files."},
			{Value: "low", Label: "Low", Summary: "Allow workspace edits plus read-only and verifier commands.", Description: "Default for coding: LCAgent can edit workspace files, run approved checks such as tests, lint, typecheck, or build, and asks before broader command execution."},
			{Value: "medium", Label: "Medium", Summary: "Allow workspace commands without repeated approvals.", Description: "Use for trusted local tasks that need setup, custom build commands, managed processes, or fewer repeated approvals. Writes still stay inside the workspace unless admin write is enabled."},
		}
	case settingsFieldEngineerTodoCaptureMode:
		return []settingsChoiceOption{
			{Value: string(todocapture.ModeOff), Label: "Off", Summary: "Revoke TODO writes immediately.", Description: "Runtime process tools remain available. New or reconnected sessions omit TODO tools; calls from existing external sessions are denied by the live policy."},
			{Value: string(todocapture.ModeExplicit), Label: "Explicit only", Summary: "Capture only direct user requests.", Description: "Safe default. The engineer lists current TODOs, checks semantic duplicates, then records a direct request and reports the result. Reconnect a session opened while capture was off."},
			{Value: string(todocapture.ModeExplicitAndClearDeferrals), Label: "Explicit + clear deferrals", Summary: "Also capture unambiguous decisions to postpone work.", Description: "The engineer may record a concrete deferral without a direct add-TODO command, but must ask when intent is unclear and must not capture its own suggestions. Reconnect existing sessions to expose the expanded tool schema."},
		}
	case settingsFieldConflictResolverProvider:
		return []settingsChoiceOption{
			{
				Value:       string(config.ConflictResolverProviderCodex),
				Label:       "Codex",
				Summary:     "Use Codex for /resolve conflict repair.",
				Description: "Safe default for important merge repair. This choice stays fixed regardless of the last provider used elsewhere.",
			},
			{
				Value:       string(config.ConflictResolverProviderOpenCode),
				Label:       "OpenCode",
				Summary:     "Use OpenCode for /resolve conflict repair.",
				Description: "Choose this only when OpenCode is your intentional default for resolving Git conflicts.",
			},
			{
				Value:       string(config.ConflictResolverProviderClaudeCode),
				Label:       "Claude Code",
				Summary:     "Use Claude Code for /resolve conflict repair.",
				Description: "Choose this only when Claude Code is your intentional default for resolving Git conflicts.",
			},
			{
				Value:       string(config.ConflictResolverProviderLCAgent),
				Label:       "LCAgent",
				Summary:     "Use experimental LCAgent for /resolve conflict repair.",
				Description: "Uses the configured LCAgent coding route and provider credentials.",
			},
		}
	case settingsFieldLCAgentAdminWrite:
		return []settingsChoiceOption{
			{Value: "false", Label: "Off", Summary: "Keep write tools scoped to the workspace.", Description: "Recommended for normal project work."},
			{Value: "true", Label: "On", Summary: "Allow explicit absolute-path admin edits.", Description: "Use only for system or cross-workspace maintenance where you expect LCAgent to write outside the project."},
		}
	case settingsFieldMobileEnabled:
		return []settingsChoiceOption{
			{Value: "true", Label: "Enabled", Summary: "Start the bundled mobile client with the TUI.", Description: "The saved access choice and port are used on the next Little Control Room launch."},
			{Value: "false", Label: "Disabled", Summary: "Do not start a mobile listener with the TUI.", Description: "The explicit lcroom serve command remains available when you need it."},
		}
	case settingsFieldAgentInstructions:
		return []settingsChoiceOption{
			{Value: "false", Label: "Disabled", Summary: "Skip local guidance for new conversations.", Description: "Live conversations keep their snapshot. Disabling cannot retract old instructions from provider history."},
			{Value: "true", Label: "Enabled", Summary: "Send guidance to selected models in new managed conversations, including workers.", Description: "Resumes skip injection. Private UTF-8 file, 16 KiB maximum. Guidance grants no permissions or approvals."},
		}
	case settingsFieldMobileInputEnabled:
		return []settingsChoiceOption{
			{Value: "false", Label: "Monitor only", Summary: "Keep every engineer channel read-only on phones.", Description: "Recommended until you explicitly want a paired phone to direct a live engineer session."},
			{Value: "true", Label: "Allow messages", Summary: "Let paired phones write to the current live engineer session.", Description: "Recorded sessions, approvals, interrupts, model changes, and session creation remain unavailable."},
		}
	case settingsFieldMobileAccessMode:
		return []settingsChoiceOption{
			{
				Value:       settingsMobileAccessLAN,
				Label:       "Phones on this LAN",
				Summary:     "Let paired phones on the same trusted network connect. Recommended for mobile use.",
				Description: "Little Control Room listens on the implicit IP 0.0.0.0 and shows the usable phone URL in /mobile.",
			},
			{
				Value:       settingsMobileAccessLocal,
				Label:       "This computer only",
				Summary:     "Keep the mobile web client private to this computer.",
				Description: "Little Control Room listens on the implicit IP 127.0.0.1. A phone cannot reach this address.",
			},
			{
				Value:       settingsMobileAccessCustom,
				Label:       "Custom address",
				Summary:     "Enter an explicit host and port for an advanced network setup.",
				Description: "Use this for a particular interface, hostname, IPv6 address, or another setup that should not use the ordinary defaults.",
			},
		}
	case settingsFieldBossChatOllamaThinking:
		return []settingsChoiceOption{
			{Value: "true", Label: "On", Summary: "Allow native Ollama thinking for Chat answers.", Description: "Default for deeper local Chat reasoning. Returned thinking is not included in the final answer."},
			{Value: "false", Label: "Off", Summary: "Ask Ollama Chat for final content only.", Description: "Use when you want lower latency or a simpler local model response."},
		}
	case settingsFieldLCAgentToolProfile:
		return []settingsChoiceOption{
			{Value: "balanced", Label: "Balanced", Summary: "Use conservative file-read budgets.", Description: "Good default for most projects and model sizes."},
			{Value: "generous", Label: "Generous", Summary: "Allow larger read budgets.", Description: "Useful with large-context models or broad refactors that need more surrounding code."},
		}
	case settingsFieldLCAgentContextProfile:
		return []settingsChoiceOption{
			{Value: "balanced", Label: "Balanced", Summary: "Compact provider-loop context earlier.", Description: "Good default for stable cost and latency."},
			{Value: "large", Label: "Large", Summary: "Retain more loop context before compaction.", Description: "Useful when the selected model can handle larger context windows."},
		}
	default:
		return nil
	}
}

func (m Model) settingsChoiceOptionsForField(fieldIndex int) []settingsChoiceOption {
	switch fieldIndex {
	case settingsFieldLCAgentReasoning:
		settings := m.settingsDraftForInferenceStatus()
		return settingsReasoningChoiceOptions(codexapp.LCAgentReasoningEffortOptionsForProvider(settingsLCAgentMainProvider(settings)))
	case settingsFieldProjectReasoning:
		settings := m.settingsDraftForInferenceStatus()
		provider := settingsCloudModelProviderForBackend(settings.AIBackend)
		return settingsProjectReasoningChoiceOptions(codexapp.LCAgentReasoningEffortOptionsForProvider(provider))
	default:
		return settingsChoiceOptionsForField(fieldIndex)
	}
}

func settingsReasoningChoiceOptions(efforts []codexapp.ReasoningEffortOption) []settingsChoiceOption {
	options := []settingsChoiceOption{
		{Value: "", Label: "Provider Default", Summary: "Omit explicit reasoning effort.", Description: "Lets the selected provider or route preset decide the reasoning behavior."},
	}
	for _, effort := range efforts {
		value := strings.TrimSpace(effort.ReasoningEffort)
		if value == "" {
			continue
		}
		options = append(options, settingsChoiceOption{
			Value:       value,
			Label:       strings.ToUpper(value[:1]) + value[1:],
			Summary:     strings.TrimSpace(effort.Description),
			Description: strings.TrimSpace(effort.Description),
		})
	}
	return options
}

func settingsProjectReasoningChoiceOptions(efforts []codexapp.ReasoningEffortOption) []settingsChoiceOption {
	options := settingsReasoningChoiceOptions(efforts)
	if len(options) > 0 {
		options[0] = settingsProjectReasoningDefaultChoiceOption()
	}
	return options
}

func settingsProjectReasoningDefaultChoiceOption() settingsChoiceOption {
	return settingsChoiceOption{
		Value:       "",
		Label:       "LCR Default",
		Summary:     "Use existing helper defaults.",
		Description: "Leaves this setting blank so project reports and background helpers keep their built-in reasoning defaults.",
	}
}

func (m Model) openSettingsChoicePicker(fieldIndex int) (tea.Model, tea.Cmd) {
	options := m.settingsChoiceOptionsForField(fieldIndex)
	if len(options) == 0 {
		return m, nil
	}
	m.settingsChoicePicker = &settingsChoicePickerState{
		FieldIndex: fieldIndex,
		Selected:   settingsChoicePickerSelection(options, fieldIndex, m.settingsFieldValue(fieldIndex)),
	}
	m.status = "Choose " + strings.ToLower(settingsChoiceTitle(fieldIndex)) + "."
	return m, nil
}

func (m *Model) closeSettingsChoicePicker(status string) {
	m.settingsChoicePicker = nil
	if status != "" {
		m.status = status
	}
}

func settingsChoicePickerSelection(options []settingsChoiceOption, fieldIndex int, raw string) int {
	current := settingsChoiceOptionValueForField(fieldIndex, raw)
	for i, option := range options {
		if option.Value == current {
			return i
		}
	}
	return 0
}

func (m Model) updateSettingsChoicePickerMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.settingsChoicePicker == nil {
		return m, nil
	}
	fieldIndex := m.settingsChoicePicker.FieldIndex
	options := m.settingsChoiceOptionsForField(fieldIndex)
	if len(options) == 0 {
		m.closeSettingsChoicePicker("No choices are available right now.")
		return m, nil
	}
	if m.settingsChoicePicker.Selected < 0 {
		m.settingsChoicePicker.Selected = 0
	}
	if m.settingsChoicePicker.Selected >= len(options) {
		m.settingsChoicePicker.Selected = len(options) - 1
	}

	switch msg.String() {
	case "esc":
		m.closeSettingsChoicePicker(settingsChoiceTitle(fieldIndex) + " chooser closed")
		return m, nil
	case "up", "k", "shift+tab":
		m.settingsChoicePicker.Selected = wrapIndex(m.settingsChoicePicker.Selected-1, len(options))
		return m, nil
	case "down", "j", "tab":
		m.settingsChoicePicker.Selected = wrapIndex(m.settingsChoicePicker.Selected+1, len(options))
		return m, nil
	case "enter":
		return m.applySettingsChoicePickerSelection(options[m.settingsChoicePicker.Selected])
	}
	return m, nil
}

func (m Model) applySettingsChoicePickerSelection(option settingsChoiceOption) (tea.Model, tea.Cmd) {
	if m.settingsChoicePicker == nil {
		return m, nil
	}
	fieldIndex := m.settingsChoicePicker.FieldIndex
	if len(m.settingsFields) > fieldIndex {
		m.settingsFields[fieldIndex].input.SetValue(option.Value)
	}
	hint := "Press ctrl+s to save."
	if m.setupMode {
		hint = "Press ctrl+s to continue."
	}
	title := settingsChoiceTitle(fieldIndex)
	m.closeSettingsChoicePicker(fmt.Sprintf("%s set to %s. %s", title, option.Label, hint))
	return m, nil
}

func (m Model) renderSettingsChoicePickerOverlay(body string, bodyW, bodyH int) string {
	panel := m.renderSettingsChoicePickerPanel(bodyW, bodyH)
	panelWidth := lipgloss.Width(panel)
	panelHeight := lipgloss.Height(panel)
	left := max(0, (bodyW-panelWidth)/2)
	top := max(0, (bodyH-panelHeight)/4)
	return overlayBlock(body, panel, bodyW, bodyH, left, top)
}

func (m Model) renderSettingsChoicePickerPanel(bodyW, bodyH int) string {
	panelWidth := min(bodyW, min(max(52, bodyW-18), 76))
	panelInnerWidth := max(28, panelWidth-4)
	return renderDialogPanel(panelWidth, panelInnerWidth, m.renderSettingsChoicePickerContent(panelInnerWidth, max(12, bodyH-2)))
}

func (m Model) renderSettingsChoicePickerContent(width, bodyH int) string {
	if m.settingsChoicePicker == nil {
		return ""
	}
	fieldIndex := m.settingsChoicePicker.FieldIndex
	options := m.settingsChoiceOptionsForField(fieldIndex)
	if len(options) == 0 {
		return ""
	}
	selectedIndex := m.settingsChoicePicker.Selected
	if selectedIndex < 0 || selectedIndex >= len(options) {
		selectedIndex = 0
	}
	title := settingsChoiceTitle(fieldIndex)
	lines := []string{
		commandPaletteTitleStyle.Render(title),
		renderDialogAction("Up/Down", "move", navigateActionKeyStyle, navigateActionTextStyle) + "   " +
			renderDialogAction("Enter", "choose", commitActionKeyStyle, commitActionTextStyle) + "   " +
			renderDialogAction("Esc", "close", cancelActionKeyStyle, cancelActionTextStyle),
	}
	currentValue := settingsChoiceOptionValueForField(fieldIndex, m.settingsFieldValue(fieldIndex))
	currentLabel := m.settingsChoiceOptionLabelForField(fieldIndex, m.settingsFieldValue(fieldIndex))
	lines = append(lines, detailField("Current", detailValueStyle.Render(currentLabel)), "")
	for i, option := range options {
		lines = append(lines, renderSettingsChoicePickerRow(option, i == selectedIndex, option.Value == currentValue, width))
	}
	selected := options[selectedIndex]
	lines = append(lines, "", detailSectionStyle.Render("About"))
	if strings.TrimSpace(selected.Summary) != "" {
		lines = append(lines, renderWrappedDialogTextLines(detailValueStyle, max(18, width), selected.Summary)...)
	}
	if strings.TrimSpace(selected.Description) != "" {
		lines = append(lines, renderWrappedDialogTextLines(detailMutedStyle, max(18, width), selected.Description)...)
	}
	lines = append(lines, detailField("Selected", detailValueStyle.Render(selected.Label)))
	if len(lines) > bodyH {
		lines = lines[:bodyH]
		lines[len(lines)-1] = detailField("Selected", detailValueStyle.Render(selected.Label))
	}
	return strings.Join(lines, "\n")
}

func renderSettingsChoicePickerRow(option settingsChoiceOption, selected, current bool, width int) string {
	labelStyle := detailValueStyle
	if selected {
		labelStyle = commandPalettePickStyle
	}
	markerStyle := commandPaletteHintStyle
	if selected {
		markerStyle = commandPalettePickStyle
	}
	marker := markerStyle.Render(" ")
	if selected {
		marker = markerStyle.Render(">")
	}
	label := truncateText(option.Label, max(10, width-4))
	row := marker + " " + labelStyle.Render(label)
	if current {
		row += "  " + detailMutedStyle.Render("(current)")
	}
	row = fitFooterWidth(row, width)
	if selected {
		return dialogSelectedRowStyle.Width(width).Render(row)
	}
	return lipgloss.NewStyle().Width(width).Render(row)
}

func settingsChoiceOptionValueForField(fieldIndex int, raw string) string {
	normalized := normalizeSettingsChoice(raw)
	switch fieldIndex {
	case settingsFieldLCAgentRoutePreset:
		switch normalized {
		case "scout", "cheap", "cheapscout":
			return "cheap-scout"
		case "mimo", "mimo-pro", "mimo25pro", "mimo-25-pro", "mimo-2.5-pro", "xiaomi", "xiaomi-mimo":
			return "mimo-2.5-pro-low"
		}
		return normalized
	case settingsFieldLCAgentAdminWrite:
		if normalized == "true" || normalized == "yes" || normalized == "on" || normalized == "1" {
			return "true"
		}
		return "false"
	case settingsFieldMobileEnabled, settingsFieldBossChatOllamaThinking:
		if normalized == "" {
			return "true"
		}
		if normalized == "true" || normalized == "yes" || normalized == "on" || normalized == "1" {
			return "true"
		}
		return "false"
	case settingsFieldAgentInstructions, settingsFieldMobileInputEnabled:
		if normalized == "true" || normalized == "yes" || normalized == "on" || normalized == "1" {
			return "true"
		}
		return "false"
	case settingsFieldMobileAccessMode:
		return settingsMobileAccessModeValue(normalized)
	case settingsFieldLCAgentAuto:
		if normalized == "" {
			return "low"
		}
		return normalized
	case settingsFieldLCAgentToolProfile, settingsFieldLCAgentContextProfile:
		if normalized == "" {
			return "balanced"
		}
		return normalized
	case settingsFieldEngineerTodoCaptureMode:
		switch normalized {
		case "off":
			return string(todocapture.ModeOff)
		case "explicit-and-clear-deferrals":
			return string(todocapture.ModeExplicitAndClearDeferrals)
		default:
			return string(todocapture.ModeExplicit)
		}
	case settingsFieldConflictResolverProvider:
		provider, err := config.ParseConflictResolverProvider(raw)
		if err == nil {
			return string(provider)
		}
		return normalized
	default:
		return normalized
	}
}

func settingsChoiceOptionLabelForField(fieldIndex int, raw string) string {
	return settingsChoiceOptionLabelFromOptions(settingsChoiceOptionsForField(fieldIndex), fieldIndex, raw)
}

func (m Model) settingsChoiceOptionLabelForField(fieldIndex int, raw string) string {
	return settingsChoiceOptionLabelFromOptions(m.settingsChoiceOptionsForField(fieldIndex), fieldIndex, raw)
}

func settingsChoiceOptionLabelFromOptions(options []settingsChoiceOption, fieldIndex int, raw string) string {
	value := settingsChoiceOptionValueForField(fieldIndex, raw)
	for _, option := range options {
		if option.Value == value {
			return option.Label
		}
	}
	if strings.TrimSpace(raw) != "" {
		return strings.TrimSpace(raw)
	}
	return "Default"
}

func settingsChoiceTitle(fieldIndex int) string {
	switch fieldIndex {
	case settingsFieldLCAgentRoutePreset:
		return "LCAgent Model Setup"
	case settingsFieldLCAgentReasoning:
		return "LCAgent Reasoning"
	case settingsFieldProjectReasoning:
		return "Project Reasoning"
	case settingsFieldLCAgentAuto:
		return "LCAgent Permissions"
	case settingsFieldLCAgentAdminWrite:
		return "LCAgent Admin Write"
	case settingsFieldMobileEnabled:
		return "Mobile Interface"
	case settingsFieldAgentInstructions:
		return "Agent instructions"
	case settingsFieldMobileInputEnabled:
		return "Mobile Session Messages"
	case settingsFieldMobileAccessMode:
		return "Mobile Access"
	case settingsFieldBossChatOllamaThinking:
		return "Chat Ollama Thinking"
	case settingsFieldLCAgentToolProfile:
		return "LCAgent Tool Profile"
	case settingsFieldLCAgentContextProfile:
		return "LCAgent Context Profile"
	case settingsFieldEngineerTodoCaptureMode:
		return "Engineer TODO Capture"
	case settingsFieldConflictResolverProvider:
		return "Conflict Resolver"
	default:
		return "Setting"
	}
}

func (m Model) renderSettingsChoiceValue(fieldIndex int, selected bool, inputWidth int) string {
	label := m.settingsChoiceOptionLabelForField(fieldIndex, m.settingsFieldValue(fieldIndex))
	value := detailValueStyle.Bold(true).Render(label + " ▼")
	if selected {
		value = projectListSelectedRowStyle.Render(label + " ▼")
		prompt := commandPaletteHintStyle.Render("Enter to choose")
		return fitFooterWidth(lipgloss.JoinHorizontal(lipgloss.Top, value, "  ", prompt), inputWidth)
	}
	return fitFooterWidth(value, inputWidth)
}
