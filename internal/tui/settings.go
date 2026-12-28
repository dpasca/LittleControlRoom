package tui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"lcroom/internal/agentinstructions"
	"lcroom/internal/brand"
	"lcroom/internal/browserctl"
	"lcroom/internal/claudecli"
	"lcroom/internal/codexapp"
	"lcroom/internal/config"
	"lcroom/internal/lcagent/modeladapter"
	"lcroom/internal/modelcatalog"
	"lcroom/internal/todocapture"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	settingsFieldOpenAIAPIKey = iota
	settingsFieldOpenRouterAPIKey
	settingsFieldOpenRouterModel
	settingsFieldDeepSeekAPIKey
	settingsFieldDeepSeekModel
	settingsFieldMoonshotAPIKey
	settingsFieldMoonshotModel
	settingsFieldXiaomiBaseURL
	settingsFieldXiaomiAPIKey
	settingsFieldXiaomiModel
	settingsFieldZaiBaseURL
	settingsFieldZaiAPIKey
	settingsFieldZaiModel
	settingsFieldProjectReasoning
	settingsFieldBossChatBackend
	settingsFieldBossChatModel
	settingsFieldBossUtilityModel
	settingsFieldBossChatOllamaThinking
	settingsFieldMLXBaseURL
	settingsFieldMLXAPIKey
	settingsFieldMLXModel
	settingsFieldOllamaBaseURL
	settingsFieldOllamaAPIKey
	settingsFieldOllamaModel
	settingsFieldLCAgentPath
	settingsFieldLCAgentEnvFile
	settingsFieldLCAgentRoutePreset
	settingsFieldLCAgentProvider
	settingsFieldLCAgentModel
	settingsFieldLCAgentReasoning
	settingsFieldLCAgentAuto
	settingsFieldLCAgentAdminWrite
	settingsFieldLCAgentToolProfile
	settingsFieldLCAgentContextProfile
	settingsFieldLCAgentRequestTimeout
	settingsFieldLCAgentUtilityProvider
	settingsFieldLCAgentUtilityModel
	settingsFieldLCAgentVisionProvider
	settingsFieldLCAgentVisionModel
	settingsFieldLCAgentWebSearchBackend
	settingsFieldLCAgentWebSearchAPIKey
	settingsFieldLCAgentWebSearchEngineID
	settingsFieldLCAgentWebSearchURL
	settingsFieldIncludePaths
	settingsFieldExcludePaths
	settingsFieldExcludeProjectPatterns
	settingsFieldPrivacyPatterns
	settingsFieldClaudePermissionMode
	settingsFieldCodexLaunchPreset
	settingsFieldBrowserAutomation
	settingsFieldHideReasoningSections
	settingsFieldActiveThreshold
	settingsFieldStuckThreshold
	settingsFieldInterval
	settingsFieldMobileEnabled
	settingsFieldMobileInputEnabled
	settingsFieldMobileAccessMode
	settingsFieldMobilePort
	settingsFieldMobileListenAddress
	settingsFieldUserName
	settingsFieldAgentInstructions
	settingsFieldEngineerTodoCaptureMode
	settingsFieldAIBackend
	settingsFieldConflictResolverProvider
	settingsFieldBossChatReasoning
	settingsFieldBossUtilityReasoning
	settingsFieldLCAgentUtilityReasoning
	settingsFieldLCAgentVisionReasoning
	settingsFieldClaudeAuth
	settingsFieldEmbeddedCodexModel
	settingsFieldEmbeddedClaudeModel
	settingsFieldEmbeddedOpenCodeModel
	settingsFieldEmbeddedCodexReasoning
	settingsFieldEmbeddedClaudeReasoning
	settingsFieldEmbeddedOpenCodeReasoning
)

type settingsSectionID string

const (
	settingsSectionGettingStarted settingsSectionID = "getting-started"
	settingsSectionAI             settingsSectionID = "ai"
	settingsSectionLCAgent        settingsSectionID = "lcagent"
	settingsSectionScope          settingsSectionID = "scope"
	settingsSectionMobile         settingsSectionID = "mobile"
	settingsSectionBrowser        settingsSectionID = "browser"
	settingsSectionAdvanced       settingsSectionID = "advanced"
)

type settingsDrilldownID string

const (
	settingsDrilldownNone           settingsDrilldownID = ""
	settingsDrilldownProjectReports settingsDrilldownID = "project-reports"
	settingsDrilldownBossChat       settingsDrilldownID = "boss-chat"
	settingsDrilldownLCAgent        settingsDrilldownID = "lcagent"
	settingsDrilldownProjectScope   settingsDrilldownID = "project-scope"
	settingsDrilldownMobile         settingsDrilldownID = "mobile"
)

const settingsConfigIssueStatus = "LCAgent env file warning"

type settingsSection struct {
	id         settingsSectionID
	label      string
	summary    string
	hint       string
	fieldOrder []int
}

type settingsField struct {
	label     string
	hint      string
	input     textinput.Model
	sensitive bool
	section   settingsSectionID
}

type settingsPrivacyEditorState struct {
	Input textarea.Model
}

type settingsBrowserAutomationOption struct {
	Value       string
	Label       string
	Summary     string
	Description string
}

type settingsLCAgentWebSearchOption struct {
	Value       string
	Label       string
	Summary     string
	Description string
}

type settingsLCAgentProviderOption struct {
	Value       string
	Label       string
	Summary     string
	Description string
}

const settingsHintMaxLines = 2

const (
	settingsBrowserAutomationOnlyWhenNeeded = "only-when-needed"
	settingsBrowserAutomationAlwaysShow     = "always-show"
	settingsBrowserAutomationClassic        = "classic-browser-behavior"
	settingsBrowserAutomationCustom         = "use-config-file-as-is"
	settingsMobileAccessLocal               = "local"
	settingsMobileAccessLAN                 = "lan"
	settingsMobileAccessCustom              = "custom"
)

var (
	settingsClassicPlaywrightPolicy = browserctl.Policy{
		ManagementMode:     browserctl.ManagementModeLegacy,
		DefaultBrowserMode: browserctl.BrowserModeHeadless,
		LoginMode:          browserctl.LoginModeManual,
		IsolationScope:     browserctl.IsolationScopeTask,
	}
	settingsAutomaticPlaywrightPolicy = browserctl.Policy{
		ManagementMode:     browserctl.ManagementModeManaged,
		DefaultBrowserMode: browserctl.BrowserModeHeadless,
		LoginMode:          browserctl.LoginModePromote,
		IsolationScope:     browserctl.IsolationScopeTask,
	}
	settingsAlwaysShowPlaywrightPolicy = browserctl.Policy{
		ManagementMode:     browserctl.ManagementModeManaged,
		DefaultBrowserMode: browserctl.BrowserModeHeaded,
		LoginMode:          browserctl.LoginModePromote,
		IsolationScope:     browserctl.IsolationScopeTask,
	}
	settingsObservePlaywrightPolicy = browserctl.Policy{
		ManagementMode:     browserctl.ManagementModeObserve,
		DefaultBrowserMode: browserctl.BrowserModeHeadless,
		LoginMode:          browserctl.LoginModeManual,
		IsolationScope:     browserctl.IsolationScopeTask,
	}
)

// invertBoolString flips "true"→"false" and vice versa, used when the UI label
// has opposite polarity from the internal config key (e.g. "Show reasoning" vs HideReasoningSections).
func invertBoolString(s string) string {
	if strings.EqualFold(strings.TrimSpace(s), "true") {
		return "false"
	}
	return "true"
}

func settingsSections() []settingsSection {
	return []settingsSection{
		{
			id:      settingsSectionGettingStarted,
			label:   "Getting Started",
			summary: "Quick setup",
			hint:    "Start with project-report AI, then choose whether the bundled mobile client should be reachable from this computer or your LAN.",
			fieldOrder: []int{
				settingsFieldAIBackend,
				settingsFieldBossChatBackend,
				settingsFieldLCAgentRoutePreset,
				settingsFieldMobileEnabled,
			},
		},
		{
			id:      settingsSectionAI,
			label:   "Providers & Models",
			summary: "Shared provider defaults",
			hint:    "A compact inventory of shared provider connections and global model display defaults. Use Getting Started for feature setup.",
			fieldOrder: []int{
				settingsFieldEmbeddedCodexModel,
				settingsFieldEmbeddedClaudeModel,
				settingsFieldEmbeddedOpenCodeModel,
				settingsFieldClaudeAuth,
				settingsFieldClaudePermissionMode,
				settingsFieldCodexLaunchPreset,
				settingsFieldConflictResolverProvider,
				settingsFieldHideReasoningSections,
			},
		},
		{
			id:      settingsSectionLCAgent,
			label:   "LCAgent",
			summary: "Worker · Scout fallback",
			hint:    "Configure the experimental LCR-native worker. /chat Scout uses compatible Chat inference first and keeps this worker route as an availability fallback; every Scout answer reports the target, route, evidence, and trace.",
			fieldOrder: []int{
				settingsFieldLCAgentRoutePreset,
				settingsFieldLCAgentModel,
				settingsFieldLCAgentReasoning,
				settingsFieldLCAgentUtilityProvider,
				settingsFieldLCAgentUtilityModel,
				settingsFieldLCAgentVisionProvider,
				settingsFieldLCAgentVisionModel,
				settingsFieldOpenRouterAPIKey,
				settingsFieldOpenAIAPIKey,
				settingsFieldDeepSeekAPIKey,
				settingsFieldMoonshotAPIKey,
				settingsFieldXiaomiBaseURL,
				settingsFieldXiaomiAPIKey,
				settingsFieldZaiBaseURL,
				settingsFieldZaiAPIKey,
				settingsFieldLCAgentWebSearchBackend,
				settingsFieldLCAgentWebSearchAPIKey,
				settingsFieldLCAgentWebSearchEngineID,
				settingsFieldLCAgentWebSearchURL,
				settingsFieldLCAgentAuto,
				settingsFieldLCAgentAdminWrite,
				settingsFieldLCAgentToolProfile,
				settingsFieldLCAgentContextProfile,
				settingsFieldLCAgentRequestTimeout,
				settingsFieldLCAgentPath,
				settingsFieldLCAgentEnvFile,
			},
		},
		{
			id:      settingsSectionScope,
			label:   "Project Scope",
			summary: "Discovery",
			hint:    "Choose which folders stay visible. Category privacy is managed from /category.",
			fieldOrder: []int{
				settingsFieldIncludePaths,
				settingsFieldExcludePaths,
				settingsFieldExcludeProjectPatterns,
			},
		},
		{
			id:      settingsSectionMobile,
			label:   "Mobile",
			summary: "Phone access",
			hint:    "Choose who can connect and whether paired phones may message live sessions. Listener changes need a restart; the message permission applies when saved.",
			fieldOrder: []int{
				settingsFieldMobileEnabled,
				settingsFieldMobileInputEnabled,
				settingsFieldMobileAccessMode,
				settingsFieldMobilePort,
				settingsFieldMobileListenAddress,
			},
		},
		{
			id:      settingsSectionBrowser,
			label:   "Browser",
			summary: "Window behavior",
			hint:    "Keep browser work out of the way by default, or choose to always show browser windows when you prefer to watch every step.",
			fieldOrder: []int{
				settingsFieldBrowserAutomation,
			},
		},
		{
			id:      settingsSectionAdvanced,
			label:   "Advanced",
			summary: "Engineer permissions and timing",
			hint:    "Control what AI engineers may save to project TODOs, plus refresh timing and other low-level tuning.",
			fieldOrder: []int{
				settingsFieldUserName,
				settingsFieldAgentInstructions,
				settingsFieldEngineerTodoCaptureMode,
				settingsFieldActiveThreshold,
				settingsFieldStuckThreshold,
				settingsFieldInterval,
			},
		},
	}
}

func settingsSectionIndexForField(index int) int {
	for sectionIndex, section := range settingsSections() {
		for _, fieldIndex := range section.fieldOrder {
			if fieldIndex == index {
				return sectionIndex
			}
		}
	}
	return 0
}

func settingsSectionIndexByID(id settingsSectionID) int {
	for i, section := range settingsSections() {
		if section.id == id {
			return i
		}
	}
	return 0
}

func settingsBrowserAutomationValue(policy browserctl.Policy) string {
	normalized := policy.Normalize()
	switch {
	case normalized.ManagementMode == browserctl.ManagementModeLegacy:
		return settingsBrowserAutomationClassic
	case normalized == settingsAutomaticPlaywrightPolicy:
		return settingsBrowserAutomationOnlyWhenNeeded
	case normalized == settingsAlwaysShowPlaywrightPolicy:
		return settingsBrowserAutomationAlwaysShow
	default:
		return settingsBrowserAutomationCustom
	}
}

func parseSettingsBrowserAutomation(raw string, baseline browserctl.Policy) (browserctl.Policy, error) {
	normalized := normalizeSettingsChoice(raw)
	switch normalized {
	case "", settingsBrowserAutomationClassic, "compatibility", string(browserctl.ManagementModeLegacy):
		return settingsClassicPlaywrightPolicy, nil
	case settingsBrowserAutomationOnlyWhenNeeded, "automatic":
		return settingsAutomaticPlaywrightPolicy, nil
	case settingsBrowserAutomationAlwaysShow:
		return settingsAlwaysShowPlaywrightPolicy, nil
	case "observe":
		return settingsObservePlaywrightPolicy, nil
	case settingsBrowserAutomationCustom, "advanced", "custom", "current":
		return baseline.Normalize(), nil
	default:
		return browserctl.Policy{}, fmt.Errorf("browser windows must be one of: only-when-needed, always-show, classic-browser-behavior, use-config-file-as-is")
	}
}

func settingsBrowserAutomationOptions(baseline browserctl.Policy) []settingsBrowserAutomationOption {
	normalizedBaseline := baseline.Normalize()
	options := []settingsBrowserAutomationOption{
		{
			Value:       settingsBrowserAutomationOnlyWhenNeeded,
			Label:       "Only when needed",
			Summary:     "Keep browser windows hidden until a human step is actually needed.",
			Description: "This is the target low-friction experience for newly opened embedded sessions: background browsing by default, per-task isolation, and a visible browser handoff only when a login or manual step needs your eyes or hands.",
		},
		{
			Value:       settingsBrowserAutomationAlwaysShow,
			Label:       "Always show",
			Summary:     "Open browser windows up front for newly opened embedded sessions.",
			Description: "Use this when you prefer visible browser windows for the full flow instead of letting Little Control Room keep most browser activity in the background. Already-running sessions keep the browser policy they launched with until they are reopened or reconnected.",
		},
		{
			Value:       settingsBrowserAutomationClassic,
			Label:       "Classic browser behavior",
			Summary:     "Fall back to the original provider-owned Playwright behavior.",
			Description: "Use this as the recovery path for newly opened embedded sessions when you want each embedded assistant to keep handling Playwright the old way, without Little Control Room trying to shape the browser flow.",
		},
	}
	if normalizedBaseline != settingsClassicPlaywrightPolicy &&
		normalizedBaseline != settingsAutomaticPlaywrightPolicy &&
		normalizedBaseline != settingsAlwaysShowPlaywrightPolicy {
		options = append(options, settingsBrowserAutomationOption{
			Value:       settingsBrowserAutomationCustom,
			Label:       "Use config file as-is",
			Summary:     "Keep the current raw Playwright policy untouched.",
			Description: "Preserves the current raw browser policy exactly as stored in config.toml. Current raw policy: " + normalizedBaseline.Summary(),
		})
	}
	return options
}

func settingsBrowserAutomationOptionLabel(raw string, baseline browserctl.Policy) string {
	normalized := normalizeSettingsChoice(raw)
	for _, option := range settingsBrowserAutomationOptions(baseline) {
		if option.Value == normalized {
			return option.Label
		}
	}
	if normalized == "" {
		return settingsBrowserAutomationOptions(baseline)[0].Label
	}
	words := strings.Split(strings.ReplaceAll(normalized, "-", " "), " ")
	for i, word := range words {
		if word == "" {
			continue
		}
		runes := []rune(word)
		runes[0] = []rune(strings.ToUpper(string(runes[0])))[0]
		words[i] = string(runes)
	}
	return strings.Join(words, " ")
}

func settingsFieldUsesPicker(index int) bool {
	provider, _ := settingsEmbeddedModelField(index)
	return provider != "" || index == settingsFieldClaudeAuth ||
		index == settingsFieldAIBackend ||
		index == settingsFieldBossChatBackend ||
		index == settingsFieldLCAgentUtilityProvider ||
		index == settingsFieldLCAgentVisionProvider ||
		index == settingsFieldBrowserAutomation ||
		index == settingsFieldLCAgentWebSearchBackend ||
		settingsFieldUsesChoicePicker(index)
}

func normalizeSettingsChoice(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	trimmed = strings.ReplaceAll(trimmed, "_", "-")
	trimmed = strings.ReplaceAll(trimmed, " ", "-")
	return trimmed
}

func (m *Model) openSettingsMode() tea.Cmd {
	m.settingsEmbeddedProject = ""
	m.settingsEmbeddedProvider = ""
	cmd := m.openSettingsModeWithBaseline(m.currentSettingsBaseline())
	return tea.Batch(cmd, m.refreshSetupSnapshotCmd(false))
}

func (m *Model) openQuickSetupSettingsMode(refreshAvailability bool) tea.Cmd {
	cmds := []tea.Cmd{m.openSettingsModeWithBaseline(m.currentSettingsBaseline())}
	m.settingsSectionMenu = false
	m.settingsDrilldown = settingsDrilldownNone
	m.settingsSectionSelected = settingsSectionIndexByID(settingsSectionGettingStarted)
	m.status = "Setup open in Getting Started. Choose a row, press Enter to configure, or ctrl+s to save."
	cmds = append(cmds, m.setSettingsSelection(settingsFieldAIBackend))
	if refreshAvailability {
		cmds = append(cmds, m.refreshSetupSnapshotCmd(false))
	}
	return tea.Batch(cmds...)
}

func (m *Model) openEmbeddedLCAgentSettingsMode(projectPath string) tea.Cmd {
	cmd := m.openSettingsModeWithBaseline(m.currentSettingsBaseline())
	m.settingsEmbeddedProject = strings.TrimSpace(projectPath)
	m.settingsEmbeddedProvider = codexapp.ProviderLCAgent
	m.status = "LCAgent settings open. Configure web search, then press ctrl+s to save."
	return tea.Batch(cmd, m.setSettingsSelection(settingsFieldLCAgentWebSearchBackend), m.refreshSetupSnapshotCmd(false))
}

func (m *Model) openPrivacySettingsMode() tea.Cmd {
	m.categoryDialog = &categoryDialogState{
		Mode:     categoryDialogModePrivacy,
		Selected: 0,
		Input:    newCategoryNameInput(),
		Marked:   map[string]bool{},
	}
	m.commandMode = false
	m.err = nil
	if len(m.projectCategories) == 0 {
		m.categoryDialog.Mode = categoryDialogModeActions
		m.status = "Create a category before marking it private"
		return nil
	}
	m.status = "Choose a category to mark private or public"
	return nil
}

func (m *Model) openBrowserSettingsMode() tea.Cmd {
	settings := m.currentSettingsBaseline()
	m.settingsFields = newSettingsFields(settings)
	saved := cloneEditableSettings(settings)
	m.settingsBaseline = &saved
	m.settingsMode = true
	m.settingsSaving = false
	m.settingsSectionMenu = false
	m.settingsRevealPrivacy = false
	m.settingsPrivacyEditor = nil
	m.settingsDrilldown = settingsDrilldownNone
	m.settingsAIBackendPickerVisible = false
	m.settingsAIBackendPickerSelected = 0
	m.settingsLCAgentProviderVisible = false
	m.settingsLCAgentProviderSelected = 0
	m.settingsBossChatPickerVisible = false
	m.settingsBossChatPickerSelected = 0
	m.settingsBrowserPickerVisible = false
	m.settingsBrowserPickerSelected = 0
	m.settingsLCAgentSearchPickerVisible = false
	m.settingsLCAgentSearchPickerSelected = 0
	m.settingsLCAgentModelPicker = nil
	m.settingsLCAgentVisionCheckInFlight = false
	m.settingsChoicePicker = nil
	m.settingsEmbeddedProject = ""
	m.settingsEmbeddedProvider = ""
	m.localModelPickerVisible = false
	m.setupMode = false
	m.commandMode = false
	m.err = nil
	m.status = "Browser settings open. Press Enter to choose automation mode and ctrl+s to save."
	return m.setSettingsSelection(settingsFieldBrowserAutomation)
}

func (m *Model) openMobileSettingsMode() tea.Cmd {
	cmd := m.openSettingsModeWithBaseline(m.currentSettingsBaseline())
	m.settingsSectionMenu = false
	m.settingsSectionSelected = settingsSectionIndexByID(settingsSectionGettingStarted)
	m.settingsDrilldown = settingsDrilldownMobile
	m.status = "Mobile setup open. Press Enter to choose availability, Tab to reach the address, or ctrl+s to save."
	return tea.Batch(cmd, m.setSettingsSelection(settingsFieldMobileEnabled))
}

func (m *Model) openSettingsModeWithBaseline(settings config.EditableSettings) tea.Cmd {
	m.settingsFields = newSettingsFields(settings)
	saved := cloneEditableSettings(settings)
	m.settingsBaseline = &saved
	m.settingsMode = true
	m.settingsSaving = false
	m.settingsSectionMenu = true
	m.settingsSectionSelected = 0
	m.settingsRevealPrivacy = false
	m.settingsPrivacyEditor = nil
	m.settingsDrilldown = settingsDrilldownNone
	m.settingsAIBackendPickerVisible = false
	m.settingsAIBackendPickerSelected = 0
	m.settingsLCAgentProviderVisible = false
	m.settingsLCAgentProviderSelected = 0
	m.settingsBossChatPickerVisible = false
	m.settingsBossChatPickerSelected = 0
	m.settingsBrowserPickerVisible = false
	m.settingsBrowserPickerSelected = 0
	m.settingsLCAgentSearchPickerVisible = false
	m.settingsLCAgentSearchPickerSelected = 0
	m.settingsLCAgentModelPicker = nil
	m.settingsLCAgentVisionCheckInFlight = false
	m.settingsChoicePicker = nil
	m.settingsEmbeddedProject = ""
	m.settingsEmbeddedProvider = ""
	m.localModelPickerVisible = false
	m.setupMode = false
	m.commandMode = false
	m.err = nil
	m.status = "Settings open. Choose a section, then press Enter."
	if issue, ok := settingsLCAgentKnownModelProviderIssue(saved); ok {
		m.status = issue.message()
	}
	if issue, ok := settingsBossKnownModelProviderIssue(saved); ok {
		m.status = issue.message()
	}
	if issue := settingsLocalFileIssue(saved); issue != nil {
		m.appendSettingsConfigIssue(issue)
		m.status = errorStatusWithHint(settingsConfigIssueStatus)
	}
	return m.setSettingsSelection(defaultSettingsSelection())
}

func defaultSettingsSelection() int {
	sections := settingsSections()
	if len(sections) == 0 || len(sections[0].fieldOrder) == 0 {
		return 0
	}
	return sections[0].fieldOrder[0]
}

func (m *Model) closeSettingsMode(status string) {
	m.blurSettingsFields()
	m.settingsMode = false
	m.settingsSaving = false
	m.settingsSectionMenu = false
	m.settingsDrilldown = settingsDrilldownNone
	m.settingsPrivacyEditor = nil
	m.settingsAIBackendPickerVisible = false
	m.settingsAIBackendPickerSelected = 0
	m.settingsLCAgentProviderVisible = false
	m.settingsLCAgentProviderSelected = 0
	m.settingsBossChatPickerVisible = false
	m.settingsBossChatPickerSelected = 0
	m.settingsBrowserPickerVisible = false
	m.settingsBrowserPickerSelected = 0
	m.settingsLCAgentSearchPickerVisible = false
	m.settingsLCAgentSearchPickerSelected = 0
	m.settingsLCAgentModelPicker = nil
	m.settingsLCAgentVisionCheckInFlight = false
	m.settingsChoicePicker = nil
	m.localModelPickerVisible = false
	m.localModelPickerBackend = config.AIBackendUnset
	m.localModelPickerSelected = 0
	m.settingsEmbeddedProject = ""
	m.settingsEmbeddedProvider = ""
	if status != "" {
		m.status = status
	}
}

type instructionsEditedMsg struct{ err error }

var openInstructionsEditor = func(path string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", "-t", path).Run()
	}
	return externalPathOpener(path)
}

func (m Model) updateSettingsMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.settingsSaving {
		return m, nil
	}
	if m.settingsPrivacyEditor != nil {
		return m.updateSettingsPrivacyEditorMode(msg)
	}
	if m.settingsSectionMenu {
		return m.updateSettingsSectionMenuMode(msg)
	}
	switch msg.String() {
	case "esc":
		if m.settingsDrilldown != settingsDrilldownNone {
			return m.closeSettingsDrilldown("Back to Getting Started.")
		}
		return m.closeSettingsSectionDialog("Back to Settings sections.")
	case "tab", "down", "ctrl+n":
		return m, m.moveSettingsSelection(1)
	case "shift+tab", "up", "ctrl+p":
		return m, m.moveSettingsSelection(-1)
	case "ctrl+s":
		return m.saveSettingsFromFields()
	case "e":
		if m.settingsSelected == settingsFieldAgentInstructions {
			if m.settingsOpeningInstructions {
				return m, nil
			}
			m.settingsOpeningInstructions = true
			path := m.settingsConfigPath
			return m, func() tea.Msg {
				if err := agentinstructions.Ensure(path); err != nil {
					return instructionsEditedMsg{err}
				}
				if err := openInstructionsEditor(agentinstructions.Path(path)); err != nil {
					return instructionsEditedMsg{fmt.Errorf("Could not open agent-instructions.md in the host editor")}
				}
				return instructionsEditedMsg{}
			}
		}
	case "v":
		if settingsFieldCanCheckLCAgentVision(m.settingsSelected) {
			return m.checkSettingsLCAgentVision()
		}
	case "r":
		if m.activeSettingsSection().id == settingsSectionGettingStarted {
			m.status = "Refreshing AI backend availability..."
			return m, m.refreshSetupSnapshotCmd(false)
		}
		return m, nil
	case "enter":
		if m.settingsSelected == settingsFieldPrivacyPatterns {
			return m.openSettingsPrivacyEditor()
		}
		if m.activeSettingsSection().id == settingsSectionGettingStarted && m.settingsDrilldown == settingsDrilldownNone {
			if drilldown := settingsDrilldownForField(m.settingsSelected); drilldown != settingsDrilldownNone {
				return m.openSettingsDrilldown(drilldown)
			}
		}
		if settingsFieldUsesPicker(m.settingsSelected) {
			return m.openSettingsPickerForField(m.settingsSelected)
		}
		if settingsFieldUsesLocalBackendModelPicker(m.settingsSelected) {
			return m.openLocalBackendModelPicker()
		}
		if m.settingsFieldUsesUnifiedCloudModelPicker(m.settingsSelected) {
			return m.openSettingsLCAgentModelPicker()
		}
		m.status = "Press ctrl+s to save settings."
		return m, nil
	case "ctrl+r":
		if m.settingsSelected == settingsFieldPrivacyPatterns {
			m.toggleSettingsPrivacyPatternsReveal()
			return m, nil
		}
	}

	if m.settingsSelected < 0 || m.settingsSelected >= len(m.settingsFields) {
		return m, nil
	}
	if settingsFieldUsesPicker(m.settingsSelected) {
		return m, nil
	}
	if m.settingsFieldUsesUnifiedCloudModelPicker(m.settingsSelected) {
		return m, nil
	}
	input, cmd := m.settingsFields[m.settingsSelected].input.Update(msg)
	m.settingsFields[m.settingsSelected].input = input
	return m, cmd
}

func (m Model) updateSettingsSectionMenuMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.closeSettingsMode("Settings edit canceled")
		return m, nil
	case "tab", "down", "j", "ctrl+n":
		return m, m.moveSettingsSectionMenu(1)
	case "shift+tab", "up", "k", "ctrl+p":
		return m, m.moveSettingsSectionMenu(-1)
	case "ctrl+s":
		return m.saveSettingsFromFields()
	case "enter":
		return m.openSettingsSectionDialog()
	}
	return m, nil
}

func settingsDrilldownForField(fieldIndex int) settingsDrilldownID {
	switch fieldIndex {
	case settingsFieldAIBackend:
		return settingsDrilldownProjectReports
	case settingsFieldBossChatBackend:
		return settingsDrilldownBossChat
	case settingsFieldLCAgentRoutePreset:
		return settingsDrilldownLCAgent
	case settingsFieldIncludePaths:
		return settingsDrilldownProjectScope
	case settingsFieldMobileEnabled:
		return settingsDrilldownMobile
	default:
		return settingsDrilldownNone
	}
}

func (m Model) openSettingsDrilldown(drilldown settingsDrilldownID) (tea.Model, tea.Cmd) {
	if drilldown == settingsDrilldownNone {
		return m, nil
	}
	m.settingsSectionMenu = false
	m.settingsDrilldown = drilldown
	m.settingsSectionSelected = settingsSectionIndexByID(settingsSectionGettingStarted)
	fields := m.visibleSettingsDrilldownFieldOrder(drilldown)
	if len(fields) == 0 {
		m.settingsDrilldown = settingsDrilldownNone
		m.status = "No setup fields are available for this section."
		return m, nil
	}
	m.status = settingsDrilldownTitle(drilldown) + " setup open. Press Esc to go back or ctrl+s to save."
	return m, m.setSettingsSelection(fields[0])
}

func (m Model) closeSettingsDrilldown(status string) (tea.Model, tea.Cmd) {
	drilldown := m.settingsDrilldown
	m.settingsDrilldown = settingsDrilldownNone
	m.settingsSectionSelected = settingsSectionIndexByID(settingsSectionGettingStarted)
	target := settingsDrilldownTopField(drilldown)
	if target < 0 {
		target = defaultSettingsSelection()
	}
	if status != "" {
		m.status = status
	}
	return m, m.setSettingsSelection(target)
}

func (m Model) openSettingsSectionDialog() (tea.Model, tea.Cmd) {
	sections := settingsSections()
	if len(sections) == 0 {
		return m, nil
	}
	index := wrapIndex(m.settingsSectionSelected, len(sections))
	m.settingsSectionSelected = index
	m.settingsSectionMenu = false
	m.settingsDrilldown = settingsDrilldownNone
	fields := m.visibleSettingsFieldOrder(sections[index])
	if len(fields) == 0 {
		m.status = "No settings are available in this section."
		return m, nil
	}
	m.status = sections[index].label + " settings open. Press Esc to go back to sections."
	return m, m.setSettingsSelection(fields[0])
}

func (m Model) closeSettingsSectionDialog(status string) (tea.Model, tea.Cmd) {
	m.settingsSectionMenu = true
	m.settingsDrilldown = settingsDrilldownNone
	m.blurSettingsFields()
	if status != "" {
		m.status = status
	}
	return m, nil
}

func (m *Model) moveSettingsSectionMenu(delta int) tea.Cmd {
	sections := settingsSections()
	if len(sections) == 0 || delta == 0 {
		return nil
	}
	m.settingsDrilldown = settingsDrilldownNone
	m.settingsSectionSelected = wrapIndex(m.settingsSectionSelected+delta, len(sections))
	m.blurSettingsFields()
	return nil
}

func (m Model) openSettingsPickerForField(fieldIndex int) (tea.Model, tea.Cmd) {
	if fieldIndex >= 0 && fieldIndex < len(m.settingsFields) {
		m.settingsSelected = fieldIndex
	}
	if provider, _ := settingsEmbeddedModelField(fieldIndex); provider != "" {
		m.openCodexModelPickerLoadingForProvider(codexModelPickerTargetSettings, provider)
		return m, m.openPrelaunchCodexModelPickerCmd(provider, codexModelPickerTargetSettings)
	}
	switch fieldIndex {
	case settingsFieldClaudeAuth:
		return m.openClaudeAuthDialog()
	case settingsFieldAIBackend:
		return m.openSettingsAIBackendPicker()
	case settingsFieldBossChatBackend:
		return m.openSettingsBossChatBackendPicker()
	case settingsFieldLCAgentUtilityProvider:
		return m.openSettingsLCAgentProviderPicker()
	case settingsFieldLCAgentVisionProvider:
		return m.openSettingsLCAgentProviderPicker()
	case settingsFieldBrowserAutomation:
		return m.openSettingsBrowserAutomationPicker()
	case settingsFieldLCAgentWebSearchBackend:
		return m.openSettingsLCAgentWebSearchPicker()
	default:
		if settingsFieldUsesChoicePicker(fieldIndex) {
			return m.openSettingsChoicePicker(fieldIndex)
		}
		return m, nil
	}
}

func (m Model) saveSettingsFromFields() (tea.Model, tea.Cmd) {
	playwrightPolicy, err := parseSettingsBrowserAutomation(
		m.settingsFieldValue(settingsFieldBrowserAutomation),
		m.currentSettingsBaseline().PlaywrightPolicy,
	)
	if err != nil {
		m.err = nil
		m.status = err.Error()
		return m, nil
	}
	settings, err := config.ParseEditableSettings(
		config.AIBackend(m.settingsFieldValue(settingsFieldAIBackend)),
		config.AIBackend(m.settingsFieldValue(settingsFieldBossChatBackend)),
		m.settingsFieldValue(settingsFieldOpenAIAPIKey),
		m.settingsFieldValue(settingsFieldOpenRouterAPIKey),
		m.settingsFieldValue(settingsFieldDeepSeekAPIKey),
		m.settingsFieldValue(settingsFieldMoonshotAPIKey),
		m.settingsFieldValue(settingsFieldXiaomiBaseURL),
		m.settingsFieldValue(settingsFieldXiaomiAPIKey),
		m.settingsFieldValue(settingsFieldXiaomiModel),
		m.settingsFieldValue(settingsFieldBossChatModel),
		m.settingsFieldValue(settingsFieldBossUtilityModel),
		m.settingsFieldValue(settingsFieldBossChatOllamaThinking),
		m.settingsFieldValue(settingsFieldMLXBaseURL),
		m.settingsFieldValue(settingsFieldMLXAPIKey),
		m.settingsFieldValue(settingsFieldMLXModel),
		m.settingsFieldValue(settingsFieldOllamaBaseURL),
		m.settingsFieldValue(settingsFieldOllamaAPIKey),
		m.settingsFieldValue(settingsFieldOllamaModel),
		m.settingsFieldValue(settingsFieldIncludePaths),
		m.settingsFieldValue(settingsFieldExcludePaths),
		m.settingsFieldValue(settingsFieldExcludeProjectPatterns),
		m.settingsFieldValue(settingsFieldPrivacyPatterns),
		m.settingsFieldValue(settingsFieldClaudePermissionMode),
		m.settingsFieldValue(settingsFieldCodexLaunchPreset),
		string(playwrightPolicy.ManagementMode),
		string(playwrightPolicy.DefaultBrowserMode),
		string(playwrightPolicy.LoginMode),
		string(playwrightPolicy.IsolationScope),
		invertBoolString(m.settingsFieldValue(settingsFieldHideReasoningSections)),
		strconv.FormatBool(m.currentSettingsBaseline().PrivacyMode),
		m.currentSettingsBaseline().OpenCodeModelTier,
		m.settingsFieldValue(settingsFieldLCAgentPath),
		m.settingsFieldValue(settingsFieldLCAgentEnvFile),
		m.settingsFieldValue(settingsFieldLCAgentRoutePreset),
		m.settingsFieldValue(settingsFieldLCAgentProvider),
		m.settingsFieldValue(settingsFieldLCAgentAuto),
		m.settingsFieldValue(settingsFieldLCAgentAdminWrite),
		m.settingsFieldValue(settingsFieldLCAgentToolProfile),
		m.settingsFieldValue(settingsFieldLCAgentContextProfile),
		m.settingsFieldValue(settingsFieldLCAgentRequestTimeout),
		m.settingsFieldValue(settingsFieldLCAgentUtilityProvider),
		m.settingsFieldValue(settingsFieldLCAgentUtilityModel),
		m.settingsFieldValue(settingsFieldLCAgentVisionProvider),
		m.settingsFieldValue(settingsFieldLCAgentVisionModel),
		m.settingsFieldValue(settingsFieldLCAgentWebSearchBackend),
		m.settingsFieldValue(settingsFieldLCAgentWebSearchAPIKey),
		m.settingsFieldValue(settingsFieldLCAgentWebSearchEngineID),
		m.settingsFieldValue(settingsFieldLCAgentWebSearchURL),
		m.settingsFieldValue(settingsFieldActiveThreshold),
		m.settingsFieldValue(settingsFieldStuckThreshold),
		m.settingsFieldValue(settingsFieldInterval),
		m.settingsFieldValue(settingsFieldMobileEnabled),
		m.settingsFieldValue(settingsFieldMobileInputEnabled),
		m.settingsMobileListenAddressFromFields(),
	)
	if err != nil {
		m.err = nil
		m.status = err.Error()
		return m, nil
	}
	settings.ConflictResolverProvider, err = config.ParseConflictResolverProvider(m.settingsFieldValue(settingsFieldConflictResolverProvider))
	if err != nil {
		m.err = nil
		m.status = err.Error()
		return m, nil
	}
	settings.UserName = strings.TrimSpace(m.settingsFieldValue(settingsFieldUserName))
	settings.AgentInstructionsEnabled = m.settingsFieldValue(settingsFieldAgentInstructions) == "true"
	settings.EngineerTodoCaptureMode, err = todocapture.ParseCaptureMode(m.settingsFieldValue(settingsFieldEngineerTodoCaptureMode))
	if err != nil {
		m.err = nil
		m.status = err.Error()
		return m, nil
	}
	baseline := m.currentSettingsBaseline()
	settings.LCAgentMainVisionProvider = strings.TrimSpace(baseline.LCAgentMainVisionProvider)
	settings.LCAgentMainVisionModel = strings.TrimSpace(baseline.LCAgentMainVisionModel)
	settings.OpenRouterModel = strings.TrimSpace(m.settingsFieldValue(settingsFieldOpenRouterModel))
	settings.DeepSeekModel = strings.TrimSpace(m.settingsFieldValue(settingsFieldDeepSeekModel))
	settings.MoonshotModel = strings.TrimSpace(m.settingsFieldValue(settingsFieldMoonshotModel))
	settings.XiaomiBaseURL = strings.TrimSpace(m.settingsFieldValue(settingsFieldXiaomiBaseURL))
	settings.XiaomiModel = strings.TrimSpace(m.settingsFieldValue(settingsFieldXiaomiModel))
	settings.ZaiBaseURL = strings.TrimSpace(m.settingsFieldValue(settingsFieldZaiBaseURL))
	settings.ZaiAPIKey = strings.TrimSpace(m.settingsFieldValue(settingsFieldZaiAPIKey))
	settings.ZaiModel = strings.TrimSpace(m.settingsFieldValue(settingsFieldZaiModel))
	settings.ProjectReasoningEffort = strings.TrimSpace(m.settingsFieldValue(settingsFieldProjectReasoning))
	// The output style is owned by /style and has no settings field.
	settings.EmbeddedClaudeOutputStyle = strings.TrimSpace(baseline.EmbeddedClaudeOutputStyle)
	settings.EmbeddedCodexModel = m.settingsFieldValue(settingsFieldEmbeddedCodexModel)
	settings.EmbeddedCodexReasoning = m.settingsFieldValue(settingsFieldEmbeddedCodexReasoning)
	settings.EmbeddedClaudeModel = m.settingsFieldValue(settingsFieldEmbeddedClaudeModel)
	settings.EmbeddedClaudeReasoning = m.settingsFieldValue(settingsFieldEmbeddedClaudeReasoning)
	settings.EmbeddedOpenCodeModel = m.settingsFieldValue(settingsFieldEmbeddedOpenCodeModel)
	settings.EmbeddedOpenCodeReasoning = m.settingsFieldValue(settingsFieldEmbeddedOpenCodeReasoning)
	settings.EmbeddedLCAgentModel = strings.TrimSpace(m.settingsFieldValue(settingsFieldLCAgentModel))
	settings.EmbeddedLCAgentReasoning = strings.TrimSpace(m.settingsFieldValue(settingsFieldLCAgentReasoning))
	settings.BossHelmReasoning = strings.TrimSpace(m.settingsFieldValue(settingsFieldBossChatReasoning))
	settings.BossUtilityReasoning = strings.TrimSpace(m.settingsFieldValue(settingsFieldBossUtilityReasoning))
	settings.LCAgentUtilityReasoning = strings.TrimSpace(m.settingsFieldValue(settingsFieldLCAgentUtilityReasoning))
	settings.LCAgentVisionReasoning = strings.TrimSpace(m.settingsFieldValue(settingsFieldLCAgentVisionReasoning))
	if issue, ok := settingsBossKnownModelProviderIssue(settings); ok {
		m.err = nil
		m.settingsSaving = false
		m.status = issue.saveStatus()
		return m, nil
	}
	if issue, ok := settingsLCAgentKnownModelProviderIssue(settings); ok {
		m.err = nil
		m.settingsSaving = false
		m.status = issue.saveStatus()
		return m, nil
	}
	m.err = nil
	m.settingsSaving = true
	m.status = "Saving settings..."
	return m, m.saveSettingsCmd(settings)
}

func settingsLocalFileIssue(settings config.EditableSettings) error {
	envFile := strings.TrimSpace(settings.LCAgentEnvFile)
	if envFile == "" {
		return nil
	}
	info, err := os.Stat(envFile)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("LCAgent env file not found: %s", envFile)
		}
		return fmt.Errorf("LCAgent env file cannot be checked: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("LCAgent env file is a directory: %s", envFile)
	}
	return nil
}

func projectScopeSettingsChanged(previous, next config.EditableSettings) bool {
	return !stringSlicesEqual(previous.IncludePaths, next.IncludePaths) ||
		!stringSlicesEqual(previous.ExcludePaths, next.ExcludePaths)
}

func projectAttentionSettingsChanged(previous, next config.EditableSettings) bool {
	return previous.ActiveThreshold != next.ActiveThreshold ||
		previous.StuckThreshold != next.StuckThreshold
}

func mobileServerSettingsChanged(previous, next config.EditableSettings) bool {
	previous = config.NormalizeEditableSettings(previous)
	next = config.NormalizeEditableSettings(next)
	return previous.MobileEnabled != next.MobileEnabled ||
		previous.MobileListenAddress != next.MobileListenAddress
}

func (m *Model) appendSettingsConfigIssue(err error) {
	if err == nil {
		return
	}
	message := strings.TrimSpace(err.Error())
	if len(m.errorLogEntries) > 0 {
		latest := m.errorLogEntries[0]
		if latest.Status == settingsConfigIssueStatus && latest.Message == message && latest.ProjectPath == "" {
			return
		}
	}
	m.appendErrorLogEntry(settingsConfigIssueStatus, err, "")
}

func (m *Model) moveSettingsSelection(delta int) tea.Cmd {
	if len(m.settingsFields) == 0 || delta == 0 {
		return nil
	}
	fields := m.currentSettingsFieldOrder()
	if len(fields) == 0 {
		return nil
	}
	position := -1
	for i, index := range fields {
		if index == m.settingsSelected {
			position = i
			break
		}
	}
	if position < 0 {
		return m.setSettingsSelection(fields[0])
	}
	position += delta
	if position < 0 {
		position = len(fields) - 1
	}
	if position >= len(fields) {
		position = 0
	}
	return m.setSettingsSelection(fields[position])
}

func (m *Model) setSettingsSelection(index int) tea.Cmd {
	if len(m.settingsFields) == 0 {
		m.settingsSelected = 0
		return nil
	}
	if index < 0 {
		index = 0
	}
	if index >= len(m.settingsFields) {
		index = len(m.settingsFields) - 1
	}

	sections := settingsSections()
	if !m.settingsFieldVisible(index) {
		if m.settingsDrilldown != settingsDrilldownNone {
			if fields := m.visibleSettingsDrilldownFieldOrder(m.settingsDrilldown); len(fields) > 0 {
				index = fields[0]
			}
		} else {
			sectionIndex := settingsSectionIndexForField(index)
			if sectionIndex >= 0 && sectionIndex < len(sections) {
				if fields := m.visibleSettingsFieldOrder(sections[sectionIndex]); len(fields) > 0 {
					index = fields[0]
				}
			}
		}
	}

	m.settingsSelected = index
	if m.settingsSectionSelected < 0 || m.settingsSectionSelected >= len(sections) || !settingsSectionContainsField(sections[m.settingsSectionSelected], index) {
		if m.settingsDrilldown != settingsDrilldownNone {
			m.settingsSectionSelected = settingsSectionIndexByID(settingsSectionGettingStarted)
		} else {
			m.settingsSectionSelected = settingsSectionIndexForField(index)
		}
	}
	cmds := make([]tea.Cmd, 0, 1)
	for i := range m.settingsFields {
		if i == index {
			m.settingsFields[i].input.CursorEnd()
			cmds = append(cmds, m.settingsFields[i].input.Focus())
			continue
		}
		m.settingsFields[i].input.Blur()
	}
	return tea.Batch(cmds...)
}

func settingsSectionContainsField(section settingsSection, fieldIndex int) bool {
	for _, candidate := range section.fieldOrder {
		if candidate == fieldIndex {
			return true
		}
	}
	return false
}

func (m *Model) moveSettingsSection(delta int) tea.Cmd {
	sections := settingsSections()
	if len(sections) == 0 || delta == 0 {
		return nil
	}
	index := m.activeSettingsSectionIndex() + delta
	if index < 0 {
		index = len(sections) - 1
	}
	if index >= len(sections) {
		index = 0
	}
	return m.setSettingsSection(index)
}

func (m *Model) setSettingsSection(index int) tea.Cmd {
	sections := settingsSections()
	if len(sections) == 0 {
		m.settingsSectionSelected = 0
		return nil
	}
	if index < 0 {
		index = 0
	}
	if index >= len(sections) {
		index = len(sections) - 1
	}
	m.settingsDrilldown = settingsDrilldownNone
	m.settingsSectionSelected = index
	fields := m.visibleSettingsFieldOrder(sections[index])
	if len(fields) == 0 {
		return nil
	}
	for _, fieldIndex := range fields {
		if fieldIndex == m.settingsSelected {
			return m.setSettingsSelection(fieldIndex)
		}
	}
	return m.setSettingsSelection(fields[0])
}

func (m Model) activeSettingsSectionIndex() int {
	sections := settingsSections()
	if len(sections) == 0 {
		return 0
	}
	if m.settingsDrilldown != settingsDrilldownNone {
		return settingsSectionIndexByID(settingsSectionGettingStarted)
	}
	selectedSection := settingsSectionIndexForField(m.settingsSelected)
	if m.settingsSectionSelected < 0 || m.settingsSectionSelected >= len(sections) {
		return selectedSection
	}
	current := sections[m.settingsSectionSelected]
	for _, fieldIndex := range current.fieldOrder {
		if fieldIndex == m.settingsSelected {
			return m.settingsSectionSelected
		}
	}
	return selectedSection
}

func (m Model) activeSettingsSection() settingsSection {
	sections := settingsSections()
	if len(sections) == 0 {
		return settingsSection{}
	}
	return sections[m.activeSettingsSectionIndex()]
}

func (m Model) visibleSettingsFieldOrder(section settingsSection) []int {
	if len(section.fieldOrder) == 0 {
		return nil
	}
	fields := make([]int, 0, len(section.fieldOrder))
	for _, fieldIndex := range section.fieldOrder {
		if m.settingsFieldVisible(fieldIndex) {
			fields = append(fields, fieldIndex)
		}
	}
	return fields
}

func (m Model) currentSettingsFieldOrder() []int {
	if m.settingsDrilldown != settingsDrilldownNone {
		return m.visibleSettingsDrilldownFieldOrder(m.settingsDrilldown)
	}
	return m.visibleSettingsFieldOrder(m.activeSettingsSection())
}

func (m Model) settingsFieldVisible(index int) bool {
	if index >= 0 && index < len(m.settingsFields) &&
		settingsFieldIsSensitiveAPIKey(index) &&
		(index == m.settingsSelected || m.settingsSensitiveAPIKeyEdited(index)) {
		return true
	}
	settings := m.settingsDraftForInferenceStatus()
	switch index {
	case settingsFieldOpenAIAPIKey:
		if m.settingsShowingLCAgentCredentials() {
			return settingsLCAgentCredentialFieldRelevant(settings, "openai")
		}
		return settingsOpenAIKeyFieldRelevant(settings)
	case settingsFieldOpenRouterAPIKey:
		return settings.AIBackend == config.AIBackendOpenRouter ||
			settings.BossChatBackend == config.AIBackendOpenRouter ||
			settingsLCAgentCredentialFieldRelevant(settings, "openrouter") ||
			strings.TrimSpace(settings.OpenRouterAPIKey) != ""
	case settingsFieldOpenRouterModel:
		return settings.AIBackend == config.AIBackendOpenRouter ||
			strings.TrimSpace(settings.OpenRouterModel) != ""
	case settingsFieldDeepSeekAPIKey:
		return settings.AIBackend == config.AIBackendDeepSeek ||
			settings.BossChatBackend == config.AIBackendDeepSeek ||
			settingsLCAgentCredentialFieldRelevant(settings, "deepseek") ||
			strings.TrimSpace(settings.DeepSeekAPIKey) != ""
	case settingsFieldDeepSeekModel:
		return settings.AIBackend == config.AIBackendDeepSeek ||
			strings.TrimSpace(settings.DeepSeekModel) != ""
	case settingsFieldMoonshotAPIKey:
		return settings.AIBackend == config.AIBackendMoonshot ||
			settings.BossChatBackend == config.AIBackendMoonshot ||
			settingsLCAgentCredentialFieldRelevant(settings, "moonshot") ||
			strings.TrimSpace(settings.MoonshotAPIKey) != ""
	case settingsFieldMoonshotModel:
		return settings.AIBackend == config.AIBackendMoonshot ||
			strings.TrimSpace(settings.MoonshotModel) != ""
	case settingsFieldXiaomiBaseURL:
		return settings.AIBackend == config.AIBackendXiaomi ||
			settings.BossChatBackend == config.AIBackendXiaomi ||
			settingsLCAgentCredentialFieldRelevant(settings, "xiaomi") ||
			strings.TrimSpace(settings.XiaomiBaseURL) != ""
	case settingsFieldXiaomiAPIKey:
		return settings.AIBackend == config.AIBackendXiaomi ||
			settings.BossChatBackend == config.AIBackendXiaomi ||
			settingsLCAgentCredentialFieldRelevant(settings, "xiaomi") ||
			strings.TrimSpace(settings.XiaomiAPIKey) != ""
	case settingsFieldXiaomiModel:
		return settings.AIBackend == config.AIBackendXiaomi ||
			strings.TrimSpace(settings.XiaomiModel) != ""
	case settingsFieldZaiBaseURL:
		return settings.AIBackend == config.AIBackendZai ||
			settings.BossChatBackend == config.AIBackendZai ||
			settingsLCAgentCredentialFieldRelevant(settings, "zai") ||
			strings.TrimSpace(settings.ZaiBaseURL) != ""
	case settingsFieldZaiAPIKey:
		return settings.AIBackend == config.AIBackendZai ||
			settings.BossChatBackend == config.AIBackendZai ||
			settingsLCAgentCredentialFieldRelevant(settings, "zai") ||
			strings.TrimSpace(settings.ZaiAPIKey) != ""
	case settingsFieldZaiModel:
		return settings.AIBackend == config.AIBackendZai ||
			strings.TrimSpace(settings.ZaiModel) != ""
	case settingsFieldProjectReasoning:
		return settingsProjectReasoningFieldRelevant(settings)
	case settingsFieldBossChatModel, settingsFieldBossUtilityModel:
		return settingsBossModelFieldsRelevant(settings)
	case settingsFieldBossChatOllamaThinking:
		return settings.BossChatBackend == config.AIBackendOllama
	case settingsFieldLCAgentModel,
		settingsFieldLCAgentAuto, settingsFieldLCAgentToolProfile, settingsFieldLCAgentContextProfile:
		return !config.LCAgentHasBundledRoute(settings.LCAgentRoutePreset)
	case settingsFieldLCAgentProvider,
		settingsFieldLCAgentReasoning,
		settingsFieldLCAgentUtilityProvider,
		settingsFieldLCAgentVisionProvider:
		return false
	case settingsFieldMLXBaseURL, settingsFieldMLXAPIKey, settingsFieldMLXModel:
		return settingsOpenAICompatibleFieldsRelevant(settings, config.AIBackendMLX)
	case settingsFieldOllamaBaseURL, settingsFieldOllamaAPIKey, settingsFieldOllamaModel:
		return settingsOpenAICompatibleFieldsRelevant(settings, config.AIBackendOllama)
	case settingsFieldLCAgentUtilityModel, settingsFieldLCAgentVisionModel, settingsFieldLCAgentUtilityReasoning, settingsFieldLCAgentVisionReasoning:
		return !config.LCAgentUsesSingleModel(settings.LCAgentRoutePreset)
	case settingsFieldLCAgentWebSearchAPIKey:
		backend := normalizeSettingsChoice(m.settingsFieldValue(settingsFieldLCAgentWebSearchBackend))
		return backend == "exa" || backend == "google"
	case settingsFieldLCAgentWebSearchEngineID:
		return normalizeSettingsChoice(m.settingsFieldValue(settingsFieldLCAgentWebSearchBackend)) == "google"
	case settingsFieldLCAgentWebSearchURL:
		return normalizeSettingsChoice(m.settingsFieldValue(settingsFieldLCAgentWebSearchBackend)) == "searxng"
	case settingsFieldMobileAccessMode, settingsFieldMobileInputEnabled:
		return settings.MobileEnabled
	case settingsFieldMobilePort:
		return settings.MobileEnabled && settingsMobileAccessModeValue(m.settingsFieldValue(settingsFieldMobileAccessMode)) != settingsMobileAccessCustom
	case settingsFieldMobileListenAddress:
		return settings.MobileEnabled && settingsMobileAccessModeValue(m.settingsFieldValue(settingsFieldMobileAccessMode)) == settingsMobileAccessCustom
	default:
		return true
	}
}

func settingsFieldIsSensitiveAPIKey(index int) bool {
	switch index {
	case settingsFieldOpenAIAPIKey,
		settingsFieldOpenRouterAPIKey,
		settingsFieldDeepSeekAPIKey,
		settingsFieldMoonshotAPIKey,
		settingsFieldXiaomiAPIKey,
		settingsFieldZaiAPIKey,
		settingsFieldMLXAPIKey,
		settingsFieldOllamaAPIKey,
		settingsFieldLCAgentWebSearchAPIKey:
		return true
	default:
		return false
	}
}

func (m Model) settingsSensitiveAPIKeyBaselineValue(index int) string {
	settings := m.currentSettingsBaseline()
	switch index {
	case settingsFieldOpenAIAPIKey:
		return strings.TrimSpace(settings.OpenAIAPIKey)
	case settingsFieldOpenRouterAPIKey:
		return strings.TrimSpace(settings.OpenRouterAPIKey)
	case settingsFieldDeepSeekAPIKey:
		return strings.TrimSpace(settings.DeepSeekAPIKey)
	case settingsFieldMoonshotAPIKey:
		return strings.TrimSpace(settings.MoonshotAPIKey)
	case settingsFieldXiaomiAPIKey:
		return strings.TrimSpace(settings.XiaomiAPIKey)
	case settingsFieldZaiAPIKey:
		return strings.TrimSpace(settings.ZaiAPIKey)
	case settingsFieldMLXAPIKey:
		return strings.TrimSpace(settings.MLXAPIKey)
	case settingsFieldOllamaAPIKey:
		return strings.TrimSpace(settings.OllamaAPIKey)
	case settingsFieldLCAgentWebSearchAPIKey:
		return strings.TrimSpace(settings.LCAgentWebSearchAPIKey)
	default:
		return ""
	}
}

func (m Model) settingsSensitiveAPIKeyEdited(index int) bool {
	if !settingsFieldIsSensitiveAPIKey(index) || len(m.settingsFields) == 0 || index < 0 || index >= len(m.settingsFields) {
		return false
	}
	return strings.TrimSpace(m.settingsFieldValue(index)) != m.settingsSensitiveAPIKeyBaselineValue(index)
}

func (m Model) settingsSensitiveAPIKeyStableSuffix(index int) string {
	if m.settingsSensitiveAPIKeyEdited(index) {
		return ""
	}
	return maskedOpenAIKeySuffix(m.settingsSensitiveAPIKeyBaselineValue(index))
}

func (m Model) settingsSensitiveAPIKeyEditHint(index int) (string, bool) {
	if !m.settingsSensitiveAPIKeyEdited(index) {
		return "", false
	}
	if strings.TrimSpace(m.settingsFieldValue(index)) == "" {
		return "Key cleared in this draft. Paste a replacement here, or press ctrl+s to save the removal.", true
	}
	return "Key is being edited and remains hidden until you save.", true
}

func (m Model) settingsAPIKeyStateHint(index int, prefix string, suffixTail string) (string, bool) {
	if editHint, edited := m.settingsSensitiveAPIKeyEditHint(index); edited {
		return prefix + " " + editHint, true
	}
	if suffix := m.settingsSensitiveAPIKeyStableSuffix(index); suffix != "" {
		return prefix + " Stored key ends with " + suffix + suffixTail, true
	}
	return "", false
}

func (m Model) settingsShowingLCAgentCredentials() bool {
	if m.settingsDrilldown == settingsDrilldownLCAgent {
		return true
	}
	return m.settingsDrilldown == settingsDrilldownNone && m.activeSettingsSection().id == settingsSectionLCAgent
}

func settingsOpenAIKeyFieldRelevant(settings config.EditableSettings) bool {
	return settings.AIBackend == config.AIBackendOpenAIAPI ||
		settings.BossChatBackend == config.AIBackendOpenAIAPI ||
		settingsLCAgentCredentialFieldRelevant(settings, "openai") ||
		strings.TrimSpace(settings.OpenAIAPIKey) != ""
}

func settingsLCAgentCredentialFieldRelevant(settings config.EditableSettings, provider string) bool {
	selected := settingsLCAgentMainProvider(settings)
	if strings.EqualFold(strings.TrimSpace(selected), strings.TrimSpace(provider)) {
		return true
	}
	if config.LCAgentUsesSingleModel(settings.LCAgentRoutePreset) {
		return false
	}
	utilityProvider := settingsLCAgentUtilityProviderValue(settings.LCAgentUtilityProvider)
	if !strings.EqualFold(utilityProvider, "off") &&
		!strings.EqualFold(utilityProvider, "main") &&
		strings.EqualFold(strings.TrimSpace(utilityProvider), strings.TrimSpace(provider)) {
		return true
	}
	visionProvider := settingsLCAgentVisionProviderValue(settings.LCAgentVisionProvider)
	return !strings.EqualFold(visionProvider, "off") &&
		!strings.EqualFold(visionProvider, "auto") &&
		!strings.EqualFold(visionProvider, "main") &&
		strings.EqualFold(strings.TrimSpace(visionProvider), strings.TrimSpace(provider))
}

func settingsBossModelFieldsRelevant(settings config.EditableSettings) bool {
	return settings.BossChatBackend == config.AIBackendOpenAIAPI ||
		settings.BossChatBackend == config.AIBackendOpenRouter ||
		settings.BossChatBackend == config.AIBackendDeepSeek ||
		settings.BossChatBackend == config.AIBackendMoonshot ||
		settings.BossChatBackend == config.AIBackendXiaomi ||
		(settings.BossChatBackend == config.AIBackendUnset && strings.TrimSpace(settings.OpenAIAPIKey) != "")
}

func settingsOpenAICompatibleFieldsRelevant(settings config.EditableSettings, backend config.AIBackend) bool {
	return settings.AIBackend == backend || settings.BossChatBackend == backend
}

func settingsProjectOpenAICompatibleFieldsRelevant(settings config.EditableSettings, backend config.AIBackend) bool {
	return settings.AIBackend == backend
}

func (m Model) focusSettingsProviderDetail(backend config.AIBackend) (tea.Model, tea.Cmd) {
	fieldIndex := settingsProviderDetailField(backend)
	if fieldIndex < 0 || len(m.settingsFields) == 0 || !m.settingsFieldVisible(fieldIndex) {
		return m, nil
	}
	cmd := m.setSettingsSelection(fieldIndex)
	return m, cmd
}

func settingsProviderDetailField(backend config.AIBackend) int {
	switch backend {
	case config.AIBackendOpenAIAPI:
		return settingsFieldOpenAIAPIKey
	case config.AIBackendOpenRouter:
		return settingsFieldOpenRouterAPIKey
	case config.AIBackendDeepSeek:
		return settingsFieldDeepSeekAPIKey
	case config.AIBackendMoonshot:
		return settingsFieldMoonshotAPIKey
	case config.AIBackendXiaomi:
		return settingsFieldXiaomiBaseURL
	case config.AIBackendZai:
		return settingsFieldZaiBaseURL
	case config.AIBackendMLX:
		return settingsFieldMLXBaseURL
	case config.AIBackendOllama:
		return settingsFieldOllamaBaseURL
	default:
		return -1
	}
}

func (m Model) visibleSettingsDrilldownFieldOrder(drilldown settingsDrilldownID) []int {
	fields := m.settingsDrilldownFieldOrder(drilldown)
	visible := make([]int, 0, len(fields))
	for _, fieldIndex := range fields {
		if m.settingsFieldVisible(fieldIndex) {
			visible = append(visible, fieldIndex)
		}
	}
	return visible
}

func (m Model) settingsDrilldownFieldOrder(drilldown settingsDrilldownID) []int {
	settings := m.settingsDraftForInferenceStatus()
	switch drilldown {
	case settingsDrilldownProjectReports:
		fields := []int{settingsFieldAIBackend}
		fields = append(fields, settingsProjectProviderConnectionFields(settings.AIBackend)...)
		return fields
	case settingsDrilldownBossChat:
		fields := []int{settingsFieldBossChatBackend}
		fields = append(fields, settingsBossProviderConnectionFields(settings.BossChatBackend)...)
		if settingsBossModelFieldsRelevant(settings) {
			fields = append(fields, settingsFieldBossChatModel, settingsFieldBossUtilityModel)
		}
		if settings.BossChatBackend == config.AIBackendOllama {
			fields = append(fields, settingsFieldBossChatOllamaThinking)
		}
		return fields
	case settingsDrilldownLCAgent:
		fields := []int{settingsFieldLCAgentRoutePreset}
		if !config.LCAgentHasBundledRoute(settings.LCAgentRoutePreset) {
			fields = append(fields,
				settingsFieldLCAgentModel,
			)
		}
		if !config.LCAgentUsesSingleModel(settings.LCAgentRoutePreset) {
			fields = append(fields,
				settingsFieldLCAgentUtilityProvider,
				settingsFieldLCAgentUtilityModel,
				settingsFieldLCAgentVisionProvider,
				settingsFieldLCAgentVisionModel,
			)
		}
		fields = append(fields, settingsLCAgentConnectionFields(settings)...)
		fields = append(fields, settingsFieldLCAgentWebSearchBackend)
		fields = append(fields, settingsLCAgentWebSearchDetailFields(settings.LCAgentWebSearchBackend)...)
		return fields
	case settingsDrilldownProjectScope:
		return []int{
			settingsFieldIncludePaths,
			settingsFieldExcludePaths,
			settingsFieldExcludeProjectPatterns,
			settingsFieldPrivacyPatterns,
		}
	case settingsDrilldownMobile:
		return []int{
			settingsFieldMobileEnabled,
			settingsFieldMobileInputEnabled,
			settingsFieldMobileAccessMode,
			settingsFieldMobilePort,
			settingsFieldMobileListenAddress,
		}
	default:
		return nil
	}
}

func settingsProviderConnectionFields(backend config.AIBackend) []int {
	return settingsProjectProviderConnectionFields(backend)
}

func settingsProjectProviderConnectionFields(backend config.AIBackend) []int {
	switch backend {
	case config.AIBackendOpenAIAPI:
		return []int{settingsFieldOpenAIAPIKey, settingsFieldProjectReasoning}
	case config.AIBackendOpenRouter:
		return []int{settingsFieldOpenRouterAPIKey, settingsFieldOpenRouterModel, settingsFieldProjectReasoning}
	case config.AIBackendDeepSeek:
		return []int{settingsFieldDeepSeekAPIKey, settingsFieldDeepSeekModel, settingsFieldProjectReasoning}
	case config.AIBackendMoonshot:
		return []int{settingsFieldMoonshotAPIKey, settingsFieldMoonshotModel}
	case config.AIBackendXiaomi:
		return []int{settingsFieldXiaomiBaseURL, settingsFieldXiaomiAPIKey, settingsFieldXiaomiModel, settingsFieldProjectReasoning}
	case config.AIBackendZai:
		return []int{settingsFieldZaiBaseURL, settingsFieldZaiAPIKey, settingsFieldZaiModel, settingsFieldProjectReasoning}
	case config.AIBackendMLX:
		return []int{settingsFieldMLXBaseURL, settingsFieldMLXAPIKey, settingsFieldMLXModel}
	case config.AIBackendOllama:
		return []int{settingsFieldOllamaBaseURL, settingsFieldOllamaAPIKey, settingsFieldOllamaModel}
	default:
		return nil
	}
}

func settingsProjectReasoningFieldRelevant(settings config.EditableSettings) bool {
	if strings.TrimSpace(settings.ProjectReasoningEffort) != "" {
		return true
	}
	switch settings.AIBackend {
	case config.AIBackendOpenAIAPI, config.AIBackendOpenRouter, config.AIBackendDeepSeek, config.AIBackendXiaomi:
		return true
	default:
		return false
	}
}

func settingsBossProviderConnectionFields(backend config.AIBackend) []int {
	switch backend {
	case config.AIBackendOpenAIAPI:
		return []int{settingsFieldOpenAIAPIKey}
	case config.AIBackendOpenRouter:
		return []int{settingsFieldOpenRouterAPIKey}
	case config.AIBackendDeepSeek:
		return []int{settingsFieldDeepSeekAPIKey}
	case config.AIBackendMoonshot:
		return []int{settingsFieldMoonshotAPIKey}
	case config.AIBackendXiaomi:
		return []int{settingsFieldXiaomiBaseURL, settingsFieldXiaomiAPIKey}
	case config.AIBackendZai:
		return []int{settingsFieldZaiBaseURL, settingsFieldZaiAPIKey}
	case config.AIBackendMLX:
		return []int{settingsFieldMLXBaseURL, settingsFieldMLXAPIKey, settingsFieldMLXModel}
	case config.AIBackendOllama:
		return []int{settingsFieldOllamaBaseURL, settingsFieldOllamaAPIKey, settingsFieldOllamaModel}
	default:
		return nil
	}
}

func settingsLCAgentCredentialField(settings config.EditableSettings) int {
	return settingsLCAgentCredentialFieldForProvider(settingsLCAgentMainProvider(settings))
}

func settingsLCAgentConnectionFields(settings config.EditableSettings) []int {
	fields := appendSettingsLCAgentConnectionFields(nil, settingsLCAgentMainProvider(settings))
	if config.LCAgentUsesSingleModel(settings.LCAgentRoutePreset) {
		return fields
	}
	utilityProvider := settingsLCAgentUtilityProviderValue(settings.LCAgentUtilityProvider)
	if !strings.EqualFold(utilityProvider, "off") && !strings.EqualFold(utilityProvider, "main") {
		fields = appendSettingsLCAgentConnectionFields(fields, utilityProvider)
	}
	visionProvider := settingsLCAgentVisionProviderValue(settings.LCAgentVisionProvider)
	if !strings.EqualFold(visionProvider, "off") && !strings.EqualFold(visionProvider, "auto") && !strings.EqualFold(visionProvider, "main") {
		fields = appendSettingsLCAgentConnectionFields(fields, visionProvider)
	}
	return fields
}

func appendSettingsLCAgentConnectionFields(fields []int, provider string) []int {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "xiaomi":
		fields = appendUniqueSettingsField(fields, settingsFieldXiaomiBaseURL)
		fields = appendUniqueSettingsField(fields, settingsFieldXiaomiAPIKey)
		return fields
	case "zai":
		fields = appendUniqueSettingsField(fields, settingsFieldZaiBaseURL)
		fields = appendUniqueSettingsField(fields, settingsFieldZaiAPIKey)
		return fields
	case "ollama":
		fields = appendUniqueSettingsField(fields, settingsFieldOllamaBaseURL)
		fields = appendUniqueSettingsField(fields, settingsFieldOllamaAPIKey)
		fields = appendUniqueSettingsField(fields, settingsFieldOllamaModel)
		return fields
	}
	if credentialField := settingsLCAgentCredentialFieldForProvider(provider); credentialField >= 0 {
		fields = appendUniqueSettingsField(fields, credentialField)
	}
	return fields
}

func appendUniqueSettingsField(fields []int, field int) []int {
	if intSliceContains(fields, field) {
		return fields
	}
	return append(fields, field)
}

func settingsLCAgentCredentialFieldForProvider(provider string) int {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai":
		return settingsFieldOpenAIAPIKey
	case "", "openrouter":
		return settingsFieldOpenRouterAPIKey
	case "deepseek":
		return settingsFieldDeepSeekAPIKey
	case "moonshot":
		return settingsFieldMoonshotAPIKey
	case "xiaomi":
		return settingsFieldXiaomiAPIKey
	case "zai":
		return settingsFieldZaiAPIKey
	case "ollama":
		return settingsFieldOllamaAPIKey
	default:
		return -1
	}
}

func settingsLCAgentWebSearchDetailFields(backend string) []int {
	switch normalizeSettingsChoice(backend) {
	case "exa":
		return []int{settingsFieldLCAgentWebSearchAPIKey}
	case "google":
		return []int{settingsFieldLCAgentWebSearchAPIKey, settingsFieldLCAgentWebSearchEngineID}
	case "searxng":
		return []int{settingsFieldLCAgentWebSearchURL}
	default:
		return nil
	}
}

func intSliceContains(values []int, want int) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func settingsDrilldownTopField(drilldown settingsDrilldownID) int {
	switch drilldown {
	case settingsDrilldownProjectReports:
		return settingsFieldAIBackend
	case settingsDrilldownBossChat:
		return settingsFieldBossChatBackend
	case settingsDrilldownLCAgent:
		return settingsFieldLCAgentRoutePreset
	case settingsDrilldownProjectScope:
		return settingsFieldIncludePaths
	case settingsDrilldownMobile:
		return settingsFieldMobileEnabled
	default:
		return -1
	}
}

func settingsDrilldownTitle(drilldown settingsDrilldownID) string {
	switch drilldown {
	case settingsDrilldownProjectReports:
		return "Project Reports"
	case settingsDrilldownBossChat:
		return "Chat"
	case settingsDrilldownLCAgent:
		return "LCAgent"
	case settingsDrilldownProjectScope:
		return "Project Roots"
	case settingsDrilldownMobile:
		return "Mobile Access"
	default:
		return "Setup"
	}
}

func (m *Model) blurSettingsFields() {
	for i := range m.settingsFields {
		m.settingsFields[i].input.Blur()
	}
}

func (m *Model) syncPrivacyPatternsReveal() {
	if len(m.settingsFields) <= settingsFieldPrivacyPatterns {
		return
	}
	field := &m.settingsFields[settingsFieldPrivacyPatterns]
	if m.settingsRevealPrivacy {
		field.input.EchoMode = textinput.EchoNormal
		field.input.EchoCharacter = ' '
	} else {
		field.input.EchoMode = textinput.EchoPassword
		field.input.EchoCharacter = '*'
	}
}

func (m *Model) toggleSettingsPrivacyPatternsReveal() {
	m.settingsRevealPrivacy = !m.settingsRevealPrivacy
	m.syncPrivacyPatternsReveal()
	if m.settingsRevealPrivacy {
		m.status = "Privacy patterns revealed"
	} else {
		m.status = "Privacy patterns hidden"
	}
}

func newSettingsPrivacyEditorInput(value string) textarea.Model {
	input := textarea.New()
	input.Prompt = ""
	input.Placeholder = "e.g., *medical*"
	input.CharLimit = 2048
	input.ShowLineNumbers = false
	styleDialogTextarea(&input)
	allowLongDialogTextarea(&input)
	input.SetWidth(72)
	input.SetHeight(8)
	input.SetValue(settingsPrivacyEditorInitialValue(value))
	input.CursorEnd()
	return input
}

func settingsPrivacyEditorInitialValue(raw string) string {
	values := splitCommaList(raw)
	if len(values) == 0 {
		return strings.TrimSpace(raw)
	}
	return strings.Join(values, "\n")
}

func normalizeSettingsPrivacyEditorValue(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	values := []string{}
	for _, line := range strings.Split(raw, "\n") {
		for _, part := range strings.Split(line, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed != "" {
				values = append(values, trimmed)
			}
		}
	}
	return strings.Join(values, ",")
}

func (m Model) openSettingsPrivacyEditor() (tea.Model, tea.Cmd) {
	input := newSettingsPrivacyEditorInput(m.settingsFieldValue(settingsFieldPrivacyPatterns))
	cmd := input.Focus()
	m.settingsPrivacyEditor = &settingsPrivacyEditorState{Input: input}
	m.settingsRevealPrivacy = true
	m.syncPrivacyPatternsReveal()
	m.status = "Privacy patterns editor open. Press ctrl+s to save or Esc to cancel."
	return m, cmd
}

func (m Model) closeSettingsPrivacyEditor(status string) (tea.Model, tea.Cmd) {
	m.settingsPrivacyEditor = nil
	if status != "" {
		m.status = status
	}
	return m, m.setSettingsSelection(settingsFieldPrivacyPatterns)
}

func (m Model) updateSettingsPrivacyEditorMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	editor := m.settingsPrivacyEditor
	if editor == nil {
		return m, nil
	}
	switch msg.String() {
	case "esc":
		return m.closeSettingsPrivacyEditor("Privacy patterns edit canceled")
	case "ctrl+s":
		value := normalizeSettingsPrivacyEditorValue(editor.Input.Value())
		m.settingsFields[settingsFieldPrivacyPatterns].input.SetValue(value)
		m.settingsPrivacyEditor = nil
		m.status = "Saving settings..."
		return m.saveSettingsFromFields()
	}
	input, cmd := editor.Input.Update(msg)
	editor.Input = input
	m.settingsPrivacyEditor = editor
	return m, cmd
}

func (m Model) saveSettingsCmd(settings config.EditableSettings) tea.Cmd {
	settings = config.NormalizeEditableSettings(settings)
	path := m.currentWritableConfigPath()
	return func() tea.Msg {
		err := config.SaveEditableSettings(path, settings)
		return settingsSavedMsg{settings: settings, path: path, err: err}
	}
}

func (m Model) applyEditableSettingsCmd(settings config.EditableSettings) tea.Cmd {
	return m.applyEditableSettingsCmdWithScan(settings, false)
}

func (m Model) applyEditableSettingsCmdWithScan(settings config.EditableSettings, scanAfter bool) tea.Cmd {
	if m.svc == nil {
		return nil
	}
	saved := cloneEditableSettings(settings)
	return func() tea.Msg {
		// Apply service-side AI client reconfiguration off the Bubble Tea update
		// path so local backend probing cannot stall the UI thread.
		err := m.svc.ApplyEditableSettings(saved)
		return editableSettingsAppliedMsg{scanAfter: scanAfter, err: err}
	}
}

func (m Model) saveEmbeddedModelPreferencesCmd() tea.Cmd {
	baseline := m.currentSettingsBaseline()
	settings := baseline
	applyEmbeddedModelPreferencesToSettings(&settings, m.embeddedModelPrefs)
	settings.RecentCodexModels = append([]string(nil), m.recentCodexModels...)
	settings.RecentClaudeModels = append([]string(nil), m.recentClaudeModels...)
	settings.RecentOpenCodeModels = append([]string(nil), m.recentOpenCodeModels...)
	settings.RecentLCAgentModels = append([]string(nil), m.recentLCAgentModels...)
	if embeddedModelSettingsEqual(baseline, settings) {
		return nil
	}
	path := m.currentWritableConfigPath()
	return func() tea.Msg {
		err := config.SaveEditableSettings(path, settings)
		return embeddedModelPreferencesSavedMsg{settings: settings, path: path, err: err}
	}
}

func (m Model) savePrivacyModeCmd(privacyMode bool) tea.Cmd {
	settings := m.currentSettingsBaseline()
	settings.PrivacyMode = privacyMode
	path := m.currentWritableConfigPath()
	return func() tea.Msg {
		err := config.SaveEditableSettings(path, settings)
		var applyErr error
		if m.svc != nil {
			applyErr = m.svc.ApplyEditableSettings(settings)
		}
		return privacyModeSavedMsg{privacyMode: privacyMode, path: path, err: err, applyErr: applyErr}
	}
}

func (m Model) currentSettingsBaseline() config.EditableSettings {
	if m.settingsBaseline != nil {
		return cloneEditableSettings(*m.settingsBaseline)
	}
	// This helper is used throughout Update and View. Never fall back to the
	// service here: its config mutex may be held by background reconfiguration.
	return config.EditableSettingsFromAppConfig(config.Default())
}

func (m Model) currentConfigPath() string {
	if path := strings.TrimSpace(m.settingsConfigPath); path != "" {
		return path
	}
	return config.Default().ConfigPath
}

func (m Model) currentWritableConfigPath() string {
	if path := strings.TrimSpace(m.settingsConfigPath); path != "" {
		return path
	}
	return ""
}

func displayPathWithHomeTilde(path, homeDir string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	home := strings.TrimSpace(homeDir)
	if home == "" {
		return path
	}
	home = filepath.Clean(home)
	path = filepath.Clean(path)
	if path == home {
		return "~"
	}
	prefix := home + string(filepath.Separator)
	if strings.HasPrefix(path, prefix) {
		return "~/" + strings.TrimPrefix(path, prefix)
	}
	return path
}

func (m Model) displayPathWithHomeTilde(path string) string {
	return displayPathWithHomeTilde(path, m.homeDir)
}

func (m Model) settingsFieldValue(index int) string {
	if index < 0 || index >= len(m.settingsFields) {
		return ""
	}
	return strings.TrimSpace(m.settingsFields[index].input.Value())
}

func settingsMobileAccessModeValue(raw string) string {
	switch normalizeSettingsChoice(raw) {
	case settingsMobileAccessLAN:
		return settingsMobileAccessLAN
	case settingsMobileAccessCustom:
		return settingsMobileAccessCustom
	default:
		return settingsMobileAccessLocal
	}
}

func settingsMobileAccessModeForAddress(address string) string {
	address = strings.TrimSpace(address)
	if address == "" {
		address = config.DefaultMobileListenAddress
	}
	host, _ := mobileListenHostPort(address)
	switch host {
	case "127.0.0.1":
		return settingsMobileAccessLocal
	case "0.0.0.0":
		return settingsMobileAccessLAN
	default:
		return settingsMobileAccessCustom
	}
}

func settingsMobilePortFromAddress(address string) string {
	_, port := mobileListenHostPort(address)
	if port != "" {
		return port
	}
	_, port = mobileListenHostPort(config.DefaultMobileListenAddress)
	return port
}

func (m Model) settingsMobileListenAddressFromFields() string {
	port := strings.TrimSpace(m.settingsFieldValue(settingsFieldMobilePort))
	if port == "" {
		port = settingsMobilePortFromAddress(config.DefaultMobileListenAddress)
	}
	switch settingsMobileAccessModeValue(m.settingsFieldValue(settingsFieldMobileAccessMode)) {
	case settingsMobileAccessLAN:
		return "0.0.0.0:" + port
	case settingsMobileAccessCustom:
		return strings.TrimSpace(m.settingsFieldValue(settingsFieldMobileListenAddress))
	default:
		return "127.0.0.1:" + port
	}
}

func settingsMobilePhoneURL(address string, lanAddresses []string) string {
	host, port := mobileListenHostPort(address)
	if port == "" || mobileLoopbackHost(host) {
		return ""
	}
	if !mobileWildcardHost(host) {
		return mobileHTTPURL(host, port)
	}
	addresses := normalizeMobileLANAddresses(lanAddresses)
	if len(addresses) == 0 {
		return ""
	}
	return mobileHTTPURL(addresses[0], port)
}

func mobileListenAddressNote(address string) string {
	address = strings.TrimSpace(address)
	host, _ := mobileListenHostPort(address)
	switch {
	case host == "127.0.0.1":
		return "Listens on " + address + ". 127.0.0.1 accepts connections only from this computer."
	case host == "0.0.0.0":
		return "Listens on " + address + ". 0.0.0.0 accepts connections through this computer's available network addresses."
	case address == "" || host == "":
		return "The custom listen address must use host:port form."
	default:
		return "Listens on the custom address " + address + "."
	}
}

func (m Model) settingsDraftForInferenceStatus() config.EditableSettings {
	settings := m.currentSettingsBaseline()
	if len(m.settingsFields) == 0 {
		return settings
	}
	settings.AIBackend = config.AIBackend(m.settingsFieldValue(settingsFieldAIBackend))
	settings.BossChatBackend = config.AIBackend(m.settingsFieldValue(settingsFieldBossChatBackend))
	settings.BossHelmModel = m.settingsFieldValue(settingsFieldBossChatModel)
	settings.BossHelmReasoning = m.settingsFieldValue(settingsFieldBossChatReasoning)
	settings.BossUtilityModel = m.settingsFieldValue(settingsFieldBossUtilityModel)
	settings.BossUtilityReasoning = m.settingsFieldValue(settingsFieldBossUtilityReasoning)
	settings.BossChatOllamaThinking = strings.EqualFold(settingsChoiceOptionValueForField(settingsFieldBossChatOllamaThinking, m.settingsFieldValue(settingsFieldBossChatOllamaThinking)), "true")
	settings.OpenAIAPIKey = m.settingsFieldValue(settingsFieldOpenAIAPIKey)
	settings.OpenRouterAPIKey = m.settingsFieldValue(settingsFieldOpenRouterAPIKey)
	settings.OpenRouterModel = m.settingsFieldValue(settingsFieldOpenRouterModel)
	settings.DeepSeekAPIKey = m.settingsFieldValue(settingsFieldDeepSeekAPIKey)
	settings.DeepSeekModel = m.settingsFieldValue(settingsFieldDeepSeekModel)
	settings.MoonshotAPIKey = m.settingsFieldValue(settingsFieldMoonshotAPIKey)
	settings.MoonshotModel = m.settingsFieldValue(settingsFieldMoonshotModel)
	settings.XiaomiBaseURL = m.settingsFieldValue(settingsFieldXiaomiBaseURL)
	settings.XiaomiAPIKey = m.settingsFieldValue(settingsFieldXiaomiAPIKey)
	settings.XiaomiModel = m.settingsFieldValue(settingsFieldXiaomiModel)
	settings.ZaiBaseURL = strings.TrimSpace(m.settingsFieldValue(settingsFieldZaiBaseURL))
	settings.ZaiAPIKey = strings.TrimSpace(m.settingsFieldValue(settingsFieldZaiAPIKey))
	settings.ZaiModel = strings.TrimSpace(m.settingsFieldValue(settingsFieldZaiModel))
	settings.ProjectReasoningEffort = m.settingsFieldValue(settingsFieldProjectReasoning)
	settings.MLXBaseURL = m.settingsFieldValue(settingsFieldMLXBaseURL)
	settings.MLXAPIKey = m.settingsFieldValue(settingsFieldMLXAPIKey)
	settings.MLXModel = m.settingsFieldValue(settingsFieldMLXModel)
	settings.OllamaBaseURL = m.settingsFieldValue(settingsFieldOllamaBaseURL)
	settings.OllamaAPIKey = m.settingsFieldValue(settingsFieldOllamaAPIKey)
	settings.OllamaModel = m.settingsFieldValue(settingsFieldOllamaModel)
	settings.LCAgentPath = m.settingsFieldValue(settingsFieldLCAgentPath)
	settings.LCAgentEnvFile = m.settingsFieldValue(settingsFieldLCAgentEnvFile)
	settings.LCAgentRoutePreset = m.settingsFieldValue(settingsFieldLCAgentRoutePreset)
	settings.LCAgentProvider = m.settingsFieldValue(settingsFieldLCAgentProvider)
	settings.EmbeddedLCAgentModel = m.settingsFieldValue(settingsFieldLCAgentModel)
	settings.EmbeddedLCAgentReasoning = m.settingsFieldValue(settingsFieldLCAgentReasoning)
	settings.LCAgentAuto = m.settingsFieldValue(settingsFieldLCAgentAuto)
	settings.LCAgentAdminWrite = strings.EqualFold(strings.TrimSpace(m.settingsFieldValue(settingsFieldLCAgentAdminWrite)), "true")
	settings.LCAgentToolProfile = m.settingsFieldValue(settingsFieldLCAgentToolProfile)
	settings.LCAgentContextProfile = m.settingsFieldValue(settingsFieldLCAgentContextProfile)
	settings.LCAgentUtilityProvider = m.settingsFieldValue(settingsFieldLCAgentUtilityProvider)
	settings.LCAgentUtilityModel = m.settingsFieldValue(settingsFieldLCAgentUtilityModel)
	settings.LCAgentUtilityReasoning = m.settingsFieldValue(settingsFieldLCAgentUtilityReasoning)
	settings.LCAgentVisionProvider = m.settingsFieldValue(settingsFieldLCAgentVisionProvider)
	settings.LCAgentVisionModel = m.settingsFieldValue(settingsFieldLCAgentVisionModel)
	settings.LCAgentVisionReasoning = m.settingsFieldValue(settingsFieldLCAgentVisionReasoning)
	settings.LCAgentWebSearchBackend = m.settingsFieldValue(settingsFieldLCAgentWebSearchBackend)
	settings.LCAgentWebSearchAPIKey = m.settingsFieldValue(settingsFieldLCAgentWebSearchAPIKey)
	settings.LCAgentWebSearchEngineID = m.settingsFieldValue(settingsFieldLCAgentWebSearchEngineID)
	settings.LCAgentWebSearchURL = m.settingsFieldValue(settingsFieldLCAgentWebSearchURL)
	settings.MobileEnabled = strings.EqualFold(settingsChoiceOptionValueForField(settingsFieldMobileEnabled, m.settingsFieldValue(settingsFieldMobileEnabled)), "true")
	settings.UserName = strings.TrimSpace(m.settingsFieldValue(settingsFieldUserName))
	settings.AgentInstructionsEnabled = m.settingsFieldValue(settingsFieldAgentInstructions) == "true"
	settings.MobileInputEnabled = strings.EqualFold(settingsChoiceOptionValueForField(settingsFieldMobileInputEnabled, m.settingsFieldValue(settingsFieldMobileInputEnabled)), "true")
	settings.MobileListenAddress = m.settingsMobileListenAddressFromFields()
	if settings.MobileListenAddress == "" {
		settings.MobileListenAddress = config.DefaultMobileListenAddress
	}
	if timeout, err := time.ParseDuration(m.settingsFieldValue(settingsFieldLCAgentRequestTimeout)); err == nil {
		settings.LCAgentRequestTimeout = timeout
	}
	return settings
}

func (m Model) bossModelDefaultSettings() config.EditableSettings {
	settings := m.settingsDraftForInferenceStatus()
	if m.setupMode && m.setupFocusedRole == setupRoleBossChat {
		settings.BossChatBackend = m.setupSelectedBossBackend()
	}
	return settings
}

func (m Model) renderSettingsOverlay(body string, bodyW, bodyH int) string {
	panel := m.renderSettingsPanel(bodyW, bodyH)
	panelWidth := lipgloss.Width(panel)
	panelHeight := lipgloss.Height(panel)
	left := max(0, (bodyW-panelWidth)/2)
	top := max(0, (bodyH-panelHeight)/4)
	return overlayBlock(body, panel, bodyW, bodyH, left, top)
}

func (m Model) renderSettingsPrivacyEditorOverlay(body string, bodyW, bodyH int) string {
	if m.settingsPrivacyEditor == nil {
		return body
	}
	panel := m.renderSettingsPrivacyEditorPanel(bodyW, bodyH)
	panelWidth := lipgloss.Width(panel)
	panelHeight := lipgloss.Height(panel)
	left := max(0, (bodyW-panelWidth)/2)
	top := max(0, (bodyH-panelHeight)/5)
	return overlayBlock(body, panel, bodyW, bodyH, left, top)
}

func (m Model) renderSettingsPrivacyEditorPanel(bodyW, bodyH int) string {
	panelWidth := min(bodyW, min(max(64, bodyW-12), 104))
	panelInnerWidth := max(28, panelWidth-4)
	return renderDialogPanel(panelWidth, panelInnerWidth, m.renderSettingsPrivacyEditorContent(panelInnerWidth, bodyH))
}

func (m Model) renderSettingsPrivacyEditorContent(width, bodyH int) string {
	if m.settingsPrivacyEditor == nil {
		return ""
	}
	input := m.settingsPrivacyEditor.Input
	editorHeight := min(12, max(6, bodyH-12))
	input.SetWidth(max(24, width))
	input.SetHeight(editorHeight)
	lines := []string{
		commandPaletteTitleStyle.Render("Privacy Patterns"),
		commandPaletteHintStyle.Render("One pattern per line. Commas also work."),
		input.View(),
		"",
		strings.Join([]string{
			renderDialogAction("ctrl+s", "save", commitActionKeyStyle, commitActionTextStyle),
			renderDialogAction("Enter", "newline", navigateActionKeyStyle, navigateActionTextStyle),
			renderDialogAction("Esc", "cancel", cancelActionKeyStyle, cancelActionTextStyle),
		}, "   "),
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderSettingsPanel(bodyW, bodyH int) string {
	panelWidth := min(bodyW, min(max(64, bodyW-10), 104))
	panelInnerWidth := max(28, panelWidth-4)
	maxContentHeight := min(max(10, bodyH-2), 32)
	return renderDialogPanel(panelWidth, panelInnerWidth, m.renderSettingsContent(panelInnerWidth, maxContentHeight))
}

func (m Model) renderSettingsContent(width, maxHeight int) string {
	lines := []string{
		commandPaletteTitleStyle.Render("Settings"),
		commandPaletteHintStyle.Render("Config: " + truncateText(m.displayPathWithHomeTilde(m.currentConfigPath()), max(20, width-8))),
	}
	draft := m.settingsDraftForInferenceStatus()
	if warning := settingsXiaomiTokenPlanBaseURLWarning(draft); warning != "" {
		lines = append(lines, renderWrappedDetailField("Warning", detailWarningStyle, width, warning))
	}
	if issue, ok := settingsLCAgentKnownModelProviderIssue(draft); ok {
		lines = append(lines, renderWrappedDetailField("Warning", detailWarningStyle, width, issue.message()))
	}
	if issue, ok := settingsBossKnownModelProviderIssue(draft); ok {
		lines = append(lines, renderWrappedDetailField("Warning", detailWarningStyle, width, issue.message()))
	}
	if detail := modelHealthDetail(draft.ModelMismatches()); detail != "" {
		lines = append(lines, renderWrappedDetailField("Model health", detailWarningStyle, width, detail))
	}
	lines = append(lines, m.renderCompactInferenceSetupSummary(width))
	lines = append(lines, "")
	if m.settingsSectionMenu {
		lines = append(lines, m.renderSettingsSectionMenu(width, maxHeight)...)
	} else {
		lines = append(lines, splitLines(m.renderSettingsSectionLayout(width, maxHeight))...)
	}
	if !m.settingsSectionMenu {
		if hint := m.renderSelectedSettingsHint(width); hint != "" {
			lines = append(lines, "")
			lines = append(lines, hint)
		}
	}
	lines = append(lines, "")
	lines = append(lines, m.renderSettingsActions())
	return strings.Join(lines, "\n")
}

func (m Model) renderSettingsSectionMenu(width, maxHeight int) []string {
	sections := settingsSections()
	lines := []string{
		detailSectionStyle.Render("Sections"),
		commandPaletteHintStyle.Render(lipgloss.NewStyle().Width(max(18, width)).Render("Open one area at a time. Each section gets the full dialog width, and Esc returns here.")),
	}
	limit := max(1, maxHeight-12)
	start, end := settingsSectionMenuWindow(len(sections), wrapIndex(m.settingsSectionSelected, len(sections)), limit)
	if start > 0 {
		lines = append(lines, commandPaletteHintStyle.Render(fmt.Sprintf("↑ %d above", start)))
	}
	for i := start; i < end; i++ {
		lines = append(lines, m.renderSettingsSectionMenuRow(sections[i], i == wrapIndex(m.settingsSectionSelected, len(sections)), width))
	}
	if end < len(sections) {
		lines = append(lines, commandPaletteHintStyle.Render(fmt.Sprintf("↓ %d below", len(sections)-end)))
	}
	if len(sections) > 0 {
		selected := sections[wrapIndex(m.settingsSectionSelected, len(sections))]
		lines = append(lines, "")
		lines = append(lines, renderWrappedDetailField("About", detailValueStyle, width, selected.hint))
	}
	return lines
}

func settingsSectionMenuWindow(total, selected, limit int) (int, int) {
	if total == 0 || limit <= 0 || total <= limit {
		return 0, total
	}
	if selected < 0 {
		selected = 0
	}
	if selected >= total {
		selected = total - 1
	}
	start := selected - limit/2
	if start < 0 {
		start = 0
	}
	maxStart := total - limit
	if start > maxStart {
		start = maxStart
	}
	return start, start + limit
}

func (m Model) renderSettingsSectionMenuRow(section settingsSection, selected bool, width int) string {
	marker := " "
	titleStyle := detailValueStyle.Bold(true)
	hintStyle := detailMutedStyle
	if selected {
		marker = ">"
		titleStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("230")).Bold(true)
		hintStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("230"))
	}
	titleWidth := min(24, max(12, width/3))
	hintWidth := max(8, width-titleWidth-4)
	row := marker + " " +
		titleStyle.Width(titleWidth).Render(truncateText(section.label, titleWidth)) + " " +
		hintStyle.Width(hintWidth).Render(truncateText(section.summary, hintWidth))
	row = fitFooterWidth(row, width)
	if selected {
		return dialogSelectedRowStyle.Width(width).Render(row)
	}
	return lipgloss.NewStyle().Width(width).Render(row)
}

func (m Model) renderSettingsSectionLayout(width, maxHeight int) string {
	activeSection := m.activeSettingsSection()
	contentWidth := max(18, width)

	gettingStartedGuide := activeSection.id == settingsSectionGettingStarted && m.settingsDrilldown == settingsDrilldownNone && maxHeight >= 20
	gettingStartedDrilldown := activeSection.id == settingsSectionGettingStarted && m.settingsDrilldown != settingsDrilldownNone
	mainLines := []string{
		detailSectionStyle.Render(activeSection.label),
	}
	if gettingStartedDrilldown {
		mainLines = append(mainLines, m.renderSettingsDrilldown(contentWidth, maxHeight)...)
	} else if gettingStartedGuide {
		mainLines = append(mainLines, m.renderSettingsGettingStartedGuide(contentWidth)...)
	} else {
		mainLines = append(mainLines, m.renderSettingsSectionHint(activeSection, contentWidth))
	}
	if m.settingsSaving {
		mainLines = append(mainLines, "")
		mainLines = append(mainLines, commandPaletteHintStyle.Render("Saving settings..."))
	}

	fieldIndexes := m.currentSettingsFieldOrder()
	labelWidth := m.settingsLabelWidth(contentWidth, fieldIndexes)
	inputWidth := max(10, contentWidth-labelWidth-1)
	if gettingStartedDrilldown {
		// The drilldown renderer owns its field rows so it can add shared
		// provider group labels between feature-specific controls.
	} else if gettingStartedGuide {
		// Top-level Getting Started rows are only entry points. Press Enter to
		// drill into the focused row instead of editing fields inline.
	} else {
		start, end := m.settingsVisibleWindow(fieldIndexes, m.settingsVisibleFieldCount(maxHeight))
		if start > 0 {
			mainLines = append(mainLines, commandPaletteHintStyle.Render(fmt.Sprintf("↑ %d above", start)))
		}
		for _, fieldIndex := range fieldIndexes[start:end] {
			mainLines = append(mainLines, m.renderSettingsFieldRow(fieldIndex, m.settingsFields[fieldIndex], fieldIndex == m.settingsSelected, labelWidth, inputWidth))
		}
		if end < len(fieldIndexes) {
			mainLines = append(mainLines, commandPaletteHintStyle.Render(fmt.Sprintf("↓ %d below", len(fieldIndexes)-end)))
		}
	}
	if activeSection.id == settingsSectionAI {
		mainLines = append(mainLines, "")
		mainLines = append(mainLines, m.renderProviderConnectionsStatus(contentWidth)...)
	}
	if activeSection.id == settingsSectionBrowser {
		mainLines = append(mainLines, "")
		mainLines = append(mainLines, m.renderBrowserSettingsStatus(contentWidth)...)
	}

	main := lipgloss.NewStyle().Width(contentWidth).Render(strings.Join(mainLines, "\n"))
	return main
}

func (m Model) settingsVisibleFieldCount(maxHeight int) int {
	total := len(m.currentSettingsFieldOrder())
	if total == 0 {
		return 0
	}

	// Header/summary, selected-field hint, two action rows, and the section
	// sidebar leave less room for fields than the old inline section tabs did.
	reserved := 14
	if m.activeSettingsSection().id == settingsSectionGettingStarted && maxHeight >= 28 {
		reserved += 3
	}
	visible := maxHeight - reserved
	if visible < 1 {
		visible = 1
	}
	if visible > total {
		visible = total
	}
	return visible
}

func (m Model) settingsVisibleWindow(fieldIndexes []int, limit int) (int, int) {
	total := len(fieldIndexes)
	if total == 0 || limit <= 0 || total <= limit {
		return 0, total
	}

	selectedPosition := 0
	for i, fieldIndex := range fieldIndexes {
		if fieldIndex == m.settingsSelected {
			selectedPosition = i
			break
		}
	}
	start := selectedPosition - limit/2
	if start < 0 {
		start = 0
	}
	maxStart := total - limit
	if start > maxStart {
		start = maxStart
	}
	return start, start + limit
}

func (m Model) settingsLabelWidth(width int, fieldIndexes []int) int {
	widest := 0
	for _, fieldIndex := range fieldIndexes {
		field := m.settingsFields[fieldIndex]
		widest = max(widest, lipgloss.Width(field.label)+2)
	}
	maxAllowed := max(14, width-12)
	return min(maxAllowed, max(18, widest))
}

func settingsSectionSidebarWidth(width int) int {
	sections := settingsSections()
	widest := lipgloss.Width("Sections:")
	for _, section := range sections {
		widest = max(widest, lipgloss.Width(section.label)+2)
	}
	return min(max(14, widest+2), max(14, width/3))
}

func (m Model) renderSettingsSectionSidebar(width int) string {
	sections := settingsSections()
	lines := make([]string, 0, len(sections)+1)
	lines = append(lines, detailLabelStyle.Width(width).Render("Sections:"))
	activeStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("16")).
		Background(lipgloss.Color("81")).
		Bold(true).
		Width(width)
	inactiveStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("244")).
		Width(width)
	for i, section := range sections {
		label := "  " + section.label
		if i == m.activeSettingsSectionIndex() {
			lines = append(lines, activeStyle.Render(truncateText("> "+section.label, width)))
			continue
		}
		lines = append(lines, inactiveStyle.Render(truncateText(label, width)))
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderSettingsSectionHint(section settingsSection, width int) string {
	text := fmt.Sprintf("%s section. %s", section.label, section.hint)
	return commandPaletteHintStyle.Render(lipgloss.NewStyle().Width(max(18, width)).Render(text))
}

func (m Model) renderSettingsDrilldown(width, maxHeight int) []string {
	drilldown := m.settingsDrilldown
	fields := m.visibleSettingsDrilldownFieldOrder(drilldown)
	lines := []string{
		detailSectionStyle.Render(settingsDrilldownTitle(drilldown) + " Setup"),
		commandPaletteHintStyle.Render(lipgloss.NewStyle().Width(max(18, width)).Render(settingsDrilldownSummary(drilldown))),
	}
	lines = append(lines, m.renderSettingsDrilldownStatus(width)...)
	if len(fields) == 0 {
		lines = append(lines, commandPaletteHintStyle.Render("No setup fields are available for this section."))
		return lines
	}

	labelWidth := m.settingsLabelWidth(width, fields)
	inputWidth := max(10, width-labelWidth-1)
	limit := max(1, maxHeight-10-len(lines))
	start, end := m.settingsVisibleWindow(fields, limit)
	if start > 0 {
		lines = append(lines, commandPaletteHintStyle.Render(fmt.Sprintf("↑ %d above", start)))
	}
	previousGroup := ""
	for _, fieldIndex := range fields[start:end] {
		group := settingsDrilldownGroupForField(drilldown, fieldIndex)
		if group != "" && group != previousGroup {
			lines = append(lines, "")
			lines = append(lines, detailLabelStyle.Render(group))
		}
		lines = append(lines, m.renderSettingsFieldRow(fieldIndex, m.settingsFields[fieldIndex], fieldIndex == m.settingsSelected, labelWidth, inputWidth))
		previousGroup = group
	}
	if end < len(fields) {
		lines = append(lines, commandPaletteHintStyle.Render(fmt.Sprintf("↓ %d below", len(fields)-end)))
	}
	return lines
}

func settingsDrilldownSummary(drilldown settingsDrilldownID) string {
	switch drilldown {
	case settingsDrilldownProjectReports:
		return "Choose the runner for background summaries, classification, TODO help, and commit help. Provider credentials are shared when another feature uses the same connection."
	case settingsDrilldownBossChat:
		return "Choose one provider for /chat, then choose main and utility models from that provider. Codex, OpenCode, and Claude Code are excluded because engineer sessions can be too slow for chat."
	case settingsDrilldownLCAgent:
		return "Configure the LCR-native worker essentials. /chat Scout uses compatible Chat inference first and keeps the worker route as an availability fallback. Use the LCAgent section for runtime policy and advanced launch fields."
	case settingsDrilldownProjectScope:
		return "Choose where projects are discovered and which folders or names stay hidden."
	case settingsDrilldownMobile:
		return "Choose who can connect. LAN phones pair on first use; Custom address is for advanced setups."
	default:
		return "Configure this setup area."
	}
}

func settingsXiaomiTokenPlanBaseURLWarning(settings config.EditableSettings) string {
	if !config.LooksLikeXiaomiTokenPlanAPIKey(settings.XiaomiAPIKey) ||
		!config.LooksLikeRegularXiaomiBaseURL(settings.XiaomiBaseURL) {
		return ""
	}
	return "Xiaomi Token Plan key detected, but Xiaomi base URL is still the regular API URL. Direct Xiaomi requests will fail until Xiaomi base URL is set to the regional token-plan URL from Xiaomi subscription management."
}

type settingsLCAgentModelProviderIssue struct {
	modelLabel         string
	providerLabel      string
	configuredProvider string
	resolvedProvider   string
	model              string
	normalizedModel    string
}

type settingsBossModelProviderIssue struct {
	modelLabel string
	backend    config.AIBackend
	mismatch   codexapp.LCAgentModelProviderMismatch
}

func settingsBossKnownModelProviderIssue(settings config.EditableSettings) (settingsBossModelProviderIssue, bool) {
	provider := settingsCloudModelProviderForBackend(settings.BossChatBackend)
	if provider == "" {
		return settingsBossModelProviderIssue{}, false
	}
	for _, candidate := range []struct {
		label string
		model string
	}{
		{label: "Chat main model", model: settings.BossHelmModel},
		{label: "Chat utility model", model: settings.BossUtilityModel},
	} {
		mismatch, ok := codexapp.LCAgentKnownModelProviderMismatch(provider, candidate.model)
		if ok {
			return settingsBossModelProviderIssue{
				modelLabel: candidate.label,
				backend:    settings.BossChatBackend,
				mismatch:   mismatch,
			}, true
		}
	}
	return settingsBossModelProviderIssue{}, false
}

func (i settingsBossModelProviderIssue) message() string {
	return fmt.Sprintf(
		"%s mismatch: %s belongs to %s, but the Chat provider is %s. Choose Auto in the %s picker, or change the Chat provider.",
		i.modelLabel,
		i.mismatch.Model,
		codexapp.LCAgentProviderDisplayName(i.mismatch.ResolvedProvider),
		i.backend.Label(),
		strings.ToLower(i.modelLabel),
	)
}

func (i settingsBossModelProviderIssue) saveStatus() string {
	return i.message() + " Settings were not saved."
}

func settingsLCAgentKnownModelProviderIssue(settings config.EditableSettings) (settingsLCAgentModelProviderIssue, bool) {
	if !config.LCAgentHasBundledRoute(settings.LCAgentRoutePreset) {
		if issue, ok := settingsLCAgentKnownModelProviderIssueFor("Main model", "Main model provider", settingsLCAgentMainProvider(settings), settings.EmbeddedLCAgentModel); ok {
			return issue, true
		}
	}
	if config.LCAgentUsesSingleModel(settings.LCAgentRoutePreset) {
		return settingsLCAgentModelProviderIssue{}, false
	}
	utilityProvider := settingsLCAgentUtilityProviderValue(settings.LCAgentUtilityProvider)
	if utilityProvider != "main" && utilityProvider != "off" {
		if issue, ok := settingsLCAgentKnownModelProviderIssueFor("Utility model", "Utility Model provider", utilityProvider, settings.LCAgentUtilityModel); ok {
			return issue, true
		}
	}
	visionProvider := settingsLCAgentVisionProviderValue(settings.LCAgentVisionProvider)
	if visionProvider != "main" && visionProvider != "off" && visionProvider != "auto" {
		if issue, ok := settingsLCAgentKnownModelProviderIssueFor("Vision fallback model", "Vision Model provider", visionProvider, settings.LCAgentVisionModel); ok {
			return issue, true
		}
	}
	return settingsLCAgentModelProviderIssue{}, false
}

func settingsLCAgentKnownModelProviderIssueFor(modelLabel, providerLabel, provider, model string) (settingsLCAgentModelProviderIssue, bool) {
	mismatch, ok := codexapp.LCAgentKnownModelProviderMismatch(provider, model)
	if !ok {
		return settingsLCAgentModelProviderIssue{}, false
	}
	return settingsLCAgentModelProviderIssue{
		modelLabel:         modelLabel,
		providerLabel:      providerLabel,
		configuredProvider: mismatch.ConfiguredProvider,
		resolvedProvider:   mismatch.ResolvedProvider,
		model:              mismatch.Model,
		normalizedModel:    mismatch.NormalizedModel,
	}, true
}

func (i settingsLCAgentModelProviderIssue) message() string {
	if strings.EqualFold(strings.TrimSpace(i.modelLabel), "Main model") {
		return fmt.Sprintf(
			"LCAgent %s mismatch: %s belongs to %s, but the current provider is %s. This would run as %s / %s. Choose a provider/model pair in the Main model picker or choose another %s.",
			i.modelLabel,
			i.model,
			codexapp.LCAgentProviderDisplayName(i.resolvedProvider),
			codexapp.LCAgentProviderDisplayName(i.configuredProvider),
			codexapp.LCAgentProviderDisplayName(i.resolvedProvider),
			i.normalizedModel,
			i.modelLabel,
		)
	}
	return fmt.Sprintf(
		"LCAgent %s mismatch: %s belongs to %s, but %s is %s. This would run as %s / %s. Choose %s in the provider picker or choose another %s.",
		i.modelLabel,
		i.model,
		codexapp.LCAgentProviderDisplayName(i.resolvedProvider),
		i.providerLabel,
		codexapp.LCAgentProviderDisplayName(i.configuredProvider),
		codexapp.LCAgentProviderDisplayName(i.resolvedProvider),
		i.normalizedModel,
		codexapp.LCAgentProviderDisplayName(i.resolvedProvider),
		i.modelLabel,
	)
}

func (i settingsLCAgentModelProviderIssue) saveStatus() string {
	return i.message() + " Settings were not saved."
}

func (m Model) renderSettingsDrilldownStatus(width int) []string {
	settings := m.settingsDraftForInferenceStatus()
	lines := []string{}
	if warning := settingsXiaomiTokenPlanBaseURLWarning(settings); warning != "" {
		lines = append(lines, renderWrappedDetailField("Warning", detailWarningStyle, width, warning))
	}
	switch m.settingsDrilldown {
	case settingsDrilldownProjectReports:
		choice := m.selectedSettingsProviderChoice(providerChoiceRoleProjectReports, settings.AIBackend, settings)
		lines = append(lines, renderWrappedDetailField("Current", detailValueStyle, width, firstNonEmptyTrimmed(choice.NextStep, choice.Detail)))
		return lines
	case settingsDrilldownBossChat:
		choice := m.selectedSettingsProviderChoice(providerChoiceRoleBossChat, settings.BossChatBackend, settings)
		lines = append(lines, renderWrappedDetailField("Current", detailValueStyle, width, firstNonEmptyTrimmed(choice.NextStep, choice.Detail)))
		if issue, ok := settingsBossKnownModelProviderIssue(settings); ok {
			lines = append(lines, renderWrappedDetailField("Warning", detailWarningStyle, width, issue.message()))
		}
		return lines
	case settingsDrilldownLCAgent:
		provider := settingsLCAgentMainProvider(settings)
		label := settingsLCAgentProviderOptionLabel(provider) + " connection"
		lines = append(lines, detailField(label, m.renderLCAgentCredentialSmokeLine(settings)))
		return lines
	case settingsDrilldownProjectScope:
		_, state, style, detail := m.settingsProjectRootsStepState()
		lines = append(lines, detailField("Project roots", style.Render(state)+detailMutedStyle.Render(" - "+detail)))
		return lines
	case settingsDrilldownMobile:
		preview, style := m.settingsMobileSetupPreview(settings)
		lines = append(lines, renderWrappedDetailField("Preview", style, width, preview))
		return lines
	default:
		return lines
	}
}

func settingsDrilldownGroupForField(drilldown settingsDrilldownID, fieldIndex int) string {
	switch drilldown {
	case settingsDrilldownProjectReports:
		switch fieldIndex {
		case settingsFieldAIBackend:
			return "Report Runner"
		case settingsFieldProjectReasoning:
			return "Report Runner"
		case settingsFieldOpenAIAPIKey:
			return "Shared OpenAI Connection"
		case settingsFieldOpenRouterAPIKey, settingsFieldOpenRouterModel:
			return "Shared OpenRouter Connection"
		case settingsFieldDeepSeekAPIKey, settingsFieldDeepSeekModel:
			return "Shared DeepSeek Connection"
		case settingsFieldMoonshotAPIKey, settingsFieldMoonshotModel:
			return "Shared Moonshot Connection"
		case settingsFieldMLXBaseURL, settingsFieldMLXAPIKey, settingsFieldMLXModel:
			return "Shared MLX Connection"
		case settingsFieldXiaomiBaseURL, settingsFieldXiaomiAPIKey, settingsFieldXiaomiModel:
			return "Shared Xiaomi Connection"
		case settingsFieldZaiBaseURL, settingsFieldZaiAPIKey, settingsFieldZaiModel:
			return "Shared Z.ai Connection"
		case settingsFieldOllamaBaseURL, settingsFieldOllamaAPIKey, settingsFieldOllamaModel:
			return "Shared Ollama Connection"
		}
	case settingsDrilldownBossChat:
		switch fieldIndex {
		case settingsFieldBossChatBackend:
			return "Chat Provider"
		case settingsFieldOpenAIAPIKey:
			return "Shared OpenAI Connection"
		case settingsFieldOpenRouterAPIKey:
			return "Shared OpenRouter Connection"
		case settingsFieldDeepSeekAPIKey:
			return "Shared DeepSeek Connection"
		case settingsFieldMoonshotAPIKey:
			return "Shared Moonshot Connection"
		case settingsFieldXiaomiBaseURL, settingsFieldXiaomiAPIKey:
			return "Shared Xiaomi Connection"
		case settingsFieldZaiBaseURL, settingsFieldZaiAPIKey:
			return "Shared Z.ai Connection"
		case settingsFieldMLXBaseURL, settingsFieldMLXAPIKey, settingsFieldMLXModel:
			return "Shared MLX Connection"
		case settingsFieldOllamaBaseURL, settingsFieldOllamaAPIKey, settingsFieldOllamaModel:
			return "Shared Ollama Connection"
		case settingsFieldBossChatModel, settingsFieldBossUtilityModel:
			return "Chat Models"
		case settingsFieldBossChatOllamaThinking:
			return "Ollama Thinking"
		}
	case settingsDrilldownLCAgent:
		switch fieldIndex {
		case settingsFieldLCAgentRoutePreset:
			return "Model Setup"
		case settingsFieldLCAgentModel, settingsFieldLCAgentReasoning:
			return "Main Model"
		case settingsFieldOpenAIAPIKey, settingsFieldOpenRouterAPIKey, settingsFieldDeepSeekAPIKey, settingsFieldMoonshotAPIKey, settingsFieldXiaomiBaseURL, settingsFieldXiaomiAPIKey, settingsFieldZaiBaseURL, settingsFieldZaiAPIKey:
			return "Provider Credentials"
		case settingsFieldLCAgentUtilityProvider, settingsFieldLCAgentUtilityModel:
			return "Utility Model"
		case settingsFieldLCAgentVisionProvider, settingsFieldLCAgentVisionModel:
			return "Vision Fallback"
		case settingsFieldLCAgentWebSearchBackend, settingsFieldLCAgentWebSearchAPIKey, settingsFieldLCAgentWebSearchEngineID, settingsFieldLCAgentWebSearchURL:
			return "Web Search"
		case settingsFieldLCAgentAuto, settingsFieldLCAgentAdminWrite, settingsFieldLCAgentToolProfile, settingsFieldLCAgentContextProfile, settingsFieldLCAgentRequestTimeout:
			return "Runtime Policy"
		case settingsFieldLCAgentPath:
			return "Advanced"
		}
	case settingsDrilldownProjectScope:
		switch fieldIndex {
		case settingsFieldIncludePaths:
			return "Discovery"
		case settingsFieldExcludePaths, settingsFieldExcludeProjectPatterns:
			return "Filtering"
		case settingsFieldPrivacyPatterns:
			return "Privacy"
		}
	case settingsDrilldownMobile:
		switch fieldIndex {
		case settingsFieldMobileEnabled:
			return "Availability"
		case settingsFieldMobileInputEnabled:
			return "Control"
		default:
			return "Connection"
		}
	}
	return ""
}

func (m Model) renderProviderConnectionsStatus(width int) []string {
	settings := m.settingsDraftForInferenceStatus()
	lines := []string{detailSectionStyle.Render("Provider Connections")}
	lines = append(lines, m.renderProviderConnectionLine("OpenAI API", settingsOpenAIConnectionState(settings), settingsProviderUsers(settings, config.AIBackendOpenAIAPI), width))
	lines = append(lines, m.renderProviderConnectionLine("OpenRouter", settingsCloudConnectionState(settings, config.AIBackendOpenRouter), settingsProviderUsers(settings, config.AIBackendOpenRouter), width))
	lines = append(lines, m.renderProviderConnectionLine("DeepSeek", settingsCloudConnectionState(settings, config.AIBackendDeepSeek), settingsProviderUsers(settings, config.AIBackendDeepSeek), width))
	lines = append(lines, m.renderProviderConnectionLine("Moonshot", settingsCloudConnectionState(settings, config.AIBackendMoonshot), settingsProviderUsers(settings, config.AIBackendMoonshot), width))
	lines = append(lines, m.renderProviderConnectionLine("Xiaomi MiMo", settingsCloudConnectionState(settings, config.AIBackendXiaomi), settingsProviderUsers(settings, config.AIBackendXiaomi), width))
	lines = append(lines, m.renderProviderConnectionLine("Z.ai GLM", settingsCloudConnectionState(settings, config.AIBackendZai), settingsProviderUsers(settings, config.AIBackendZai), width))
	lines = append(lines, m.renderProviderConnectionLine("MLX", settingsLocalConnectionState(settings, config.AIBackendMLX), settingsProviderUsers(settings, config.AIBackendMLX), width))
	lines = append(lines, m.renderProviderConnectionLine("Ollama", settingsLocalConnectionState(settings, config.AIBackendOllama), settingsProviderUsers(settings, config.AIBackendOllama), width))

	provider := firstNonEmptyTrimmed(lcagentProviderForRoutePreset(settings.LCAgentRoutePreset), settings.LCAgentProvider, "openrouter")
	label := "LCAgent " + settingsLCAgentProviderOptionLabel(provider)
	lines = append(lines, renderWrappedDetailField(label, detailValueStyle, width, m.renderLCAgentCredentialSmokeLine(settings)))
	return lines
}

func (m Model) renderProviderConnectionLine(label string, state string, users []string, width int) string {
	style := detailMutedStyle
	if state == "ready" {
		style = footerPrimaryLabelStyle
	} else if state == "blocked" {
		style = detailDangerStyle
	} else if state == "needed" {
		style = detailWarningStyle
	}
	detail := "not used right now"
	if len(users) > 0 {
		detail = "used by " + strings.Join(users, ", ")
	}
	if state == "blocked" && label == "Xiaomi MiMo" {
		detail = "Token Plan key needs a regional token-plan base URL"
	}
	return renderWrappedDetailField(label, detailValueStyle, width, style.Render(state)+detailMutedStyle.Render(" - "+detail))
}

func (m Model) renderLCAgentCredentialSmokeLine(settings config.EditableSettings) string {
	state, style, detail := m.lcagentCredentialSmokeCheck(settings)
	return renderLCAgentCredentialSmokeState(state, style, detail)
}

func renderLCAgentCredentialSmokeLine(settings config.EditableSettings) string {
	state, style, detail := lcagentCredentialSmokeCheck(settings)
	return renderLCAgentCredentialSmokeState(state, style, detail)
}

func renderLCAgentCredentialSmokeState(state string, style lipgloss.Style, detail string) string {
	if strings.TrimSpace(detail) == "" {
		return style.Render(state)
	}
	return style.Render(state) + detailMutedStyle.Render(" - "+detail)
}

func settingsOpenAIConnectionState(settings config.EditableSettings) string {
	if strings.TrimSpace(settings.OpenAIAPIKey) != "" {
		return "ready"
	}
	if settings.AIBackend == config.AIBackendOpenAIAPI ||
		settings.BossChatBackend == config.AIBackendOpenAIAPI ||
		settingsLCAgentCredentialFieldRelevant(settings, "openai") {
		return "needed"
	}
	return "optional"
}

func settingsCloudConnectionState(settings config.EditableSettings, backend config.AIBackend) string {
	relevant := settings.AIBackend == backend || settings.BossChatBackend == backend
	switch backend {
	case config.AIBackendOpenRouter:
		relevant = relevant || settingsLCAgentCredentialFieldRelevant(settings, "openrouter")
	case config.AIBackendDeepSeek:
		relevant = relevant || settingsLCAgentCredentialFieldRelevant(settings, "deepseek")
	case config.AIBackendMoonshot:
		relevant = relevant || settingsLCAgentCredentialFieldRelevant(settings, "moonshot")
	case config.AIBackendXiaomi:
		relevant = relevant || settingsLCAgentCredentialFieldRelevant(settings, "xiaomi")
	case config.AIBackendZai:
		relevant = relevant || settingsLCAgentCredentialFieldRelevant(settings, "zai")
	}
	if backend == config.AIBackendXiaomi &&
		config.LooksLikeXiaomiTokenPlanAPIKey(settings.XiaomiAPIKey) &&
		config.LooksLikeRegularXiaomiBaseURL(settings.XiaomiBaseURL) {
		if !relevant {
			return "optional"
		}
		return "blocked"
	}
	if cloudBackendAPIKeySaved(settings, backend) {
		return "ready"
	}
	if relevant {
		return "needed"
	}
	return "optional"
}

func settingsLocalConnectionState(settings config.EditableSettings, backend config.AIBackend) string {
	if settings.AIBackend == backend || settings.BossChatBackend == backend {
		return "selected"
	}
	switch backend {
	case config.AIBackendMLX:
		if strings.TrimSpace(settings.MLXBaseURL) != "" || strings.TrimSpace(settings.MLXModel) != "" {
			return "configured"
		}
	case config.AIBackendOllama:
		if strings.TrimSpace(settings.OllamaBaseURL) != "" || strings.TrimSpace(settings.OllamaModel) != "" {
			return "configured"
		}
	}
	return "optional"
}

func settingsProviderUsers(settings config.EditableSettings, backend config.AIBackend) []string {
	users := []string{}
	if settings.AIBackend == backend {
		users = append(users, "Project reports")
	}
	if settings.BossChatBackend == backend {
		users = append(users, "Chat")
	}
	if backend == config.AIBackendOpenAIAPI && settingsLCAgentCredentialFieldRelevant(settings, "openai") {
		users = append(users, "LCAgent")
	}
	if backend == config.AIBackendOpenRouter && settingsLCAgentCredentialFieldRelevant(settings, "openrouter") {
		users = append(users, "LCAgent")
	}
	if backend == config.AIBackendDeepSeek && settingsLCAgentCredentialFieldRelevant(settings, "deepseek") {
		users = append(users, "LCAgent")
	}
	if backend == config.AIBackendMoonshot && settingsLCAgentCredentialFieldRelevant(settings, "moonshot") {
		users = append(users, "LCAgent")
	}
	if backend == config.AIBackendXiaomi && settingsLCAgentCredentialFieldRelevant(settings, "xiaomi") {
		users = append(users, "LCAgent")
	}
	if backend == config.AIBackendZai && settingsLCAgentCredentialFieldRelevant(settings, "zai") {
		users = append(users, "LCAgent")
	}
	return users
}

func (m Model) renderSettingsGettingStartedGuide(width int) []string {
	lines := []string{
		detailSectionStyle.Render("Setup Guide"),
	}
	for _, step := range m.settingsGettingStartedSteps() {
		lines = append(lines, m.renderSettingsGettingStartedStep(step, width))
	}
	return append(lines, detailMutedStyle.Render(truncateText("Optional · Use /managers after setup for resource or Git reviews.", width)))
}

func (m Model) settingsGettingStartedSteps() []settingsGettingStartedStep {
	settings := m.settingsDraftForInferenceStatus()
	projectChoice := m.selectedSettingsProviderChoice(providerChoiceRoleProjectReports, settings.AIBackend, settings)
	bossChoice := m.selectedSettingsProviderChoice(providerChoiceRoleBossChat, settings.BossChatBackend, settings)
	projectValue := settingsProjectReportsOverviewValue(settings, projectChoice)
	bossValue := settingsBossChatOverviewValue(settings, bossChoice)
	lcagentValue, lcagentState, lcagentStyle, lcagentDetail := m.settingsLCAgentStepState(settings)
	mobileValue, mobileState, mobileStyle, mobileDetail := m.settingsMobileStepState(settings)
	return []settingsGettingStartedStep{
		{
			Number:     "1",
			Title:      "Project reports",
			Value:      projectValue,
			State:      firstNonEmptyTrimmed(projectChoice.State, "needs setup"),
			StateStyle: projectChoice.StateStyle,
			Detail:     firstNonEmptyTrimmed(projectChoice.NextStep, projectChoice.Detail),
			FieldIndex: settingsFieldAIBackend,
		},
		{
			Number:     "2",
			Title:      "Chat",
			Value:      bossValue,
			State:      firstNonEmptyTrimmed(bossChoice.State, "needs setup"),
			StateStyle: bossChoice.StateStyle,
			Detail:     firstNonEmptyTrimmed(bossChoice.NextStep, bossChoice.Detail),
			FieldIndex: settingsFieldBossChatBackend,
		},
		{
			Number:     "3",
			Title:      "LCAgent",
			Value:      lcagentValue,
			State:      lcagentState,
			StateStyle: lcagentStyle,
			Detail:     lcagentDetail,
			FieldIndex: settingsFieldLCAgentRoutePreset,
		},
		{
			Number:     "4",
			Title:      "Mobile access",
			Value:      mobileValue,
			State:      mobileState,
			StateStyle: mobileStyle,
			Detail:     mobileDetail,
			FieldIndex: settingsFieldMobileEnabled,
		},
	}
}

func settingsMobileStepState(settings config.EditableSettings) (string, string, lipgloss.Style, string) {
	return settingsMobileStepStateForLAN(settings, nil)
}

func (m Model) settingsMobileStepState(settings config.EditableSettings) (string, string, lipgloss.Style, string) {
	return settingsMobileStepStateForLAN(settings, m.mobileServerStatus.LANAddresses)
}

func settingsMobileStepStateForLAN(settings config.EditableSettings, lanAddresses []string) (string, string, lipgloss.Style, string) {
	address := strings.TrimSpace(settings.MobileListenAddress)
	if address == "" {
		address = config.DefaultMobileListenAddress
	}
	if !settings.MobileEnabled {
		return "Disabled", "off", detailMutedStyle, "The TUI will not start the mobile client; lcroom serve remains available."
	}
	if config.MobileListenAddressIsLoopback(address) {
		return "This computer only", "phone setup needed", detailWarningStyle, "Press Enter and choose Phones on this LAN to connect from a phone."
	}
	if phoneURL := settingsMobilePhoneURL(address, lanAddresses); phoneURL != "" {
		return phoneURL, "LAN ready", footerPrimaryLabelStyle, "Phones on the same trusted network can connect after pairing."
	}
	return "Phones on this LAN", "LAN ready", footerPrimaryLabelStyle, "Save and restart, then run /mobile to see the phone URL and pairing code."
}

func (m Model) settingsMobileSetupPreview(settings config.EditableSettings) (string, lipgloss.Style) {
	if !settings.MobileEnabled {
		return "Off. The TUI will not start the mobile client.", detailMutedStyle
	}
	address := strings.TrimSpace(settings.MobileListenAddress)
	if address == "" {
		address = config.DefaultMobileListenAddress
	}
	mode := settingsMobileAccessModeForAddress(address)
	bindLabel := "Implicit bind: " + address + "."
	if mode == settingsMobileAccessCustom {
		bindLabel = "Custom bind: " + address + "."
	}
	if config.MobileListenAddressIsLoopback(address) {
		return "This computer only. " + bindLabel, detailWarningStyle
	}
	if phoneURL := settingsMobilePhoneURL(address, m.mobileServerStatus.LANAddresses); phoneURL != "" {
		return "Phone: " + phoneURL + ". " + bindLabel, footerPrimaryLabelStyle
	}
	return "Phones on this LAN. " + bindLabel + " Run /mobile after restart for the phone URL.", detailWarningStyle
}

func settingsProjectReportsOverviewValue(settings config.EditableSettings, choice providerChoice) string {
	label := firstNonEmptyTrimmed(choice.Label, "Not configured")
	switch settings.AIBackend {
	case config.AIBackendUnset, config.AIBackendDisabled:
		return label
	default:
		modelName := strings.TrimSpace(settings.OpenAICompatibleModel(settings.AIBackend))
		if modelName == "" {
			return label
		}
		return label + " / " + modelName
	}
}

func settingsBossChatOverviewValue(settings config.EditableSettings, choice providerChoice) string {
	label := firstNonEmptyTrimmed(choice.Label, "Auto")
	switch settings.BossChatBackend {
	case config.AIBackendUnset, config.AIBackendDisabled:
		return label
	default:
		if modelName := settingsBossHelmOverviewModel(settings); modelName != "" {
			return label + " / " + modelName
		}
		return label
	}
}

func settingsBossHelmOverviewModel(settings config.EditableSettings) string {
	if modelName := strings.TrimSpace(os.Getenv(brand.BossAssistantModelEnvVar)); modelName != "" {
		return modelName
	}
	if modelName := strings.TrimSpace(settings.BossHelmModel); modelName != "" {
		return modelName
	}
	if modelName := strings.TrimSpace(settings.BossChatModel); modelName != "" {
		return modelName
	}
	switch settings.BossChatBackend {
	case config.AIBackendOpenRouter, config.AIBackendDeepSeek, config.AIBackendMoonshot, config.AIBackendXiaomi, config.AIBackendZai:
		return settings.BossChatBackend.DefaultBossHelmModel()
	case config.AIBackendMLX, config.AIBackendOllama:
		return strings.TrimSpace(settings.OpenAICompatibleModel(settings.BossChatBackend))
	default:
		return config.DefaultBossHelmModel
	}
}

func (m Model) selectedSettingsProviderChoice(role providerChoiceRole, backend config.AIBackend, settings config.EditableSettings) providerChoice {
	choices := m.providerChoices(role, settings)
	if len(choices) == 0 {
		return providerChoice{}
	}
	return choices[providerChoiceSelection(choices, backend)]
}

func settingsLCAgentStepState(settings config.EditableSettings) (string, string, lipgloss.Style, string) {
	return settingsLCAgentStepStateWithCredentialCheck(settings, lcagentCredentialSmokeCheck)
}

func (m Model) settingsLCAgentStepState(settings config.EditableSettings) (string, string, lipgloss.Style, string) {
	return settingsLCAgentStepStateWithCredentialCheck(settings, m.lcagentCredentialSmokeCheck)
}

func settingsLCAgentStepStateWithCredentialCheck(settings config.EditableSettings, credentialCheck func(config.EditableSettings) (string, lipgloss.Style, string)) (string, string, lipgloss.Style, string) {
	if preset := strings.TrimSpace(settings.LCAgentRoutePreset); config.LCAgentHasBundledRoute(preset) {
		state, style, detail := credentialCheck(settings)
		return settingsChoiceOptionLabelForField(settingsFieldLCAgentRoutePreset, preset), state, style, detail
	}
	provider := settingsLCAgentMainProvider(settings)
	providerLabel := settingsLCAgentProviderOptionLabel(provider)
	model := settingsLCAgentMainModel(settings)
	state, style, detail := credentialCheck(settings)
	value := providerLabel + " / " + model
	if config.LCAgentUsesSingleModel(settings.LCAgentRoutePreset) {
		value = "One Model · " + value
	}
	if state == "optional" {
		value = providerLabel
	}
	return value, state, style, detail
}

func (m Model) lcagentCredentialSmokeCheck(settings config.EditableSettings) (string, lipgloss.Style, string) {
	if state, style, detail, ok := m.settingsEditedLCAgentCredentialState(settings); ok {
		return state, style, detail
	}
	return lcagentCredentialSmokeCheck(settings)
}

func (m Model) settingsEditedLCAgentCredentialState(settings config.EditableSettings) (string, lipgloss.Style, string, bool) {
	provider := settingsLCAgentMainProvider(settings)
	field := settingsLCAgentCredentialFieldForProvider(provider)
	if field < 0 || !m.settingsSensitiveAPIKeyEdited(field) {
		return "", lipgloss.Style{}, "", false
	}
	label := lcagentProviderSavedKeyLabel(provider)
	if strings.TrimSpace(m.settingsFieldValue(field)) == "" {
		return "needed", detailWarningStyle, label + " cleared in this draft; paste a replacement here or press ctrl+s to save the removal.", true
	}
	return "editing", detailWarningStyle, label + " is being edited and remains hidden until saved.", true
}

func lcagentCredentialSmokeCheck(settings config.EditableSettings) (string, lipgloss.Style, string) {
	provider := settingsLCAgentMainProvider(settings)
	if strings.EqualFold(provider, "ollama") {
		endpoint := strings.TrimSpace(settings.OllamaBaseURL)
		if endpoint == "" {
			endpoint = config.AIBackendOllama.DefaultOpenAICompatibleBaseURL()
		}
		if model := strings.TrimSpace(settings.EmbeddedLCAgentModel); model != "" {
			return "ready", footerPrimaryLabelStyle, "Ollama endpoint " + endpoint + " with LCAgent model " + model + "."
		}
		if model := strings.TrimSpace(settings.OllamaModel); model != "" {
			return "ready", footerPrimaryLabelStyle, "Ollama endpoint " + endpoint + " with shared model " + model + "."
		}
		return "optional", detailWarningStyle, "Ollama will use " + endpoint + " and auto-pick the first local /v1/models result."
	}
	keyName := lcagentProviderAPIKeyName(provider)
	if keyName == "" {
		return "unknown", detailWarningStyle, "Unknown LCAgent provider " + provider + "."
	}
	if value := lcagentProviderSavedAPIKey(settings, provider); value != "" {
		if strings.EqualFold(strings.TrimSpace(provider), "xiaomi") &&
			config.LooksLikeXiaomiTokenPlanAPIKey(value) &&
			config.LooksLikeRegularXiaomiBaseURL(settings.XiaomiBaseURL) {
			return "blocked", detailDangerStyle, "Token Plan key needs the regional Xiaomi token-plan base URL."
		}
		return "ready", footerPrimaryLabelStyle, lcagentProviderSavedKeyLabel(provider) + " saved " + maskedOpenAIKeySuffix(value) + "."
	}
	envFile := strings.TrimSpace(settings.LCAgentEnvFile)
	if envFile != "" {
		value, found, err := readEnvFileKey(envFile, keyName)
		if err != nil {
			return "blocked", detailDangerStyle, err.Error()
		}
		if found && strings.TrimSpace(value) != "" {
			return "ready", footerPrimaryLabelStyle, keyName + " found in env file " + maskedOpenAIKeySuffix(value) + "."
		}
		return "needed", detailWarningStyle, keyName + " was not found in the selected LCAgent env file."
	}
	if value := strings.TrimSpace(os.Getenv(keyName)); value != "" {
		return "ready", footerPrimaryLabelStyle, keyName + " found in process environment " + maskedOpenAIKeySuffix(value) + "."
	}
	return "needed", detailWarningStyle, keyName + " is not configured; paste the provider key here or use an advanced env file."
}

func lcagentProviderSavedAPIKey(settings config.EditableSettings, provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai":
		return strings.TrimSpace(settings.OpenAIAPIKey)
	case "", "openrouter":
		return strings.TrimSpace(settings.OpenRouterAPIKey)
	case "deepseek":
		return strings.TrimSpace(settings.DeepSeekAPIKey)
	case "moonshot":
		return strings.TrimSpace(settings.MoonshotAPIKey)
	case "xiaomi":
		return strings.TrimSpace(settings.XiaomiAPIKey)
	case "zai":
		return strings.TrimSpace(settings.ZaiAPIKey)
	case "ollama":
		return strings.TrimSpace(settings.OllamaAPIKey)
	default:
		return ""
	}
}

func lcagentProviderSavedKeyLabel(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai":
		return "OpenAI API key"
	case "", "openrouter":
		return "OpenRouter API key"
	case "deepseek":
		return "DeepSeek API key"
	case "moonshot":
		return "Moonshot API key"
	case "xiaomi":
		return "Xiaomi API key"
	case "zai":
		return "Z.ai API key"
	case "ollama":
		return "Ollama API key"
	default:
		return "Provider key"
	}
}

func lcagentProviderForRoutePreset(preset string) string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "quality":
		return "openai"
	case "mimo-2.5-pro", "mimo-2.5-pro-low", "mimo-2.5-pro-high", "mimo-2.5-pro-max", "mimo", "mimo-pro", "mimo25pro", "mimo-25-pro", "xiaomi", "xiaomi-mimo":
		return "xiaomi"
	case "glm", "glm-5", "glm51", "glm-5.1", "zai", "zai-glm":
		return "zai"
	case "balanced", "cheap-scout", "cheap", "scout":
		return "deepseek"
	default:
		return ""
	}
}

func lcagentModelForRoutePreset(preset string) string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "quality":
		return config.DefaultBossHelmModel
	case "balanced":
		return "deepseek-v4-pro"
	case "mimo-2.5-pro", "mimo-2.5-pro-low", "mimo-2.5-pro-high", "mimo-2.5-pro-max", "mimo", "mimo-pro", "mimo25pro", "mimo-25-pro", "xiaomi", "xiaomi-mimo":
		return "mimo-v2.5-pro"
	case "glm", "glm-5", "glm51", "glm-5.1", "zai", "zai-glm":
		return config.DefaultZaiModel
	case "cheap-scout", "cheap", "scout":
		return "deepseek-v4-flash"
	default:
		return ""
	}
}

func lcagentProviderAPIKeyName(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "", "openrouter":
		return "OPENROUTER_API_KEY"
	case "openai":
		return "OPENAI_API_KEY"
	case "deepseek":
		return "DEEPSEEK_API_KEY"
	case "moonshot":
		return "MOONSHOT_API_KEY"
	case "xiaomi":
		return "XIAOMI_API_KEY"
	case "zai":
		return "ZAI_API_KEY"
	case "ollama":
		return "OLLAMA_API_KEY"
	default:
		return ""
	}
}

func lcagentDefaultModelForProvider(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai":
		return config.DefaultBossHelmModel
	case "deepseek":
		return modeladapter.DefaultDeepSeekModel
	case "moonshot":
		return config.DefaultMoonshotModel
	case "xiaomi":
		return "mimo-v2.5-pro"
	case "zai":
		return config.DefaultZaiModel
	case "ollama":
		return "first local Ollama model"
	default:
		return "deepseek/deepseek-v4-pro"
	}
}

func lcagentDefaultUtilityModelForProvider(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "xiaomi":
		return "mimo-v2.5"
	case "zai":
		return modeladapter.DefaultZaiUtilityModel
	case "ollama":
		return "first local Ollama model"
	default:
		return lcagentDefaultModelForProvider(provider)
	}
}

func settingsLCAgentMainProvider(settings config.EditableSettings) string {
	return firstNonEmptyTrimmed(lcagentProviderForRoutePreset(settings.LCAgentRoutePreset), settings.LCAgentProvider, "openrouter")
}

func settingsLCAgentMainModel(settings config.EditableSettings) string {
	if !config.LCAgentHasBundledRoute(settings.LCAgentRoutePreset) {
		if model := strings.TrimSpace(settings.EmbeddedLCAgentModel); model != "" {
			return model
		}
	}
	if strings.EqualFold(settingsLCAgentMainProvider(settings), "ollama") {
		return firstNonEmptyTrimmed(strings.TrimSpace(settings.OllamaModel), "first local Ollama model")
	}
	return firstNonEmptyTrimmed(lcagentModelForRoutePreset(settings.LCAgentRoutePreset), lcagentDefaultModelForProvider(settingsLCAgentMainProvider(settings)))
}

func settingsLCAgentUtilityDefaultLabel(settings config.EditableSettings) string {
	return settingsLCAgentUtilityDefaultLabelForProvider(settings, settingsLCAgentUtilityProviderValue(settings.LCAgentUtilityProvider))
}

func settingsLCAgentUtilityDefaultLabelForProvider(settings config.EditableSettings, provider string) string {
	provider = settingsLCAgentUtilityProviderValue(provider)
	if provider == "off" {
		return "off"
	}
	if provider == "main" {
		mainProvider := settingsLCAgentProviderOptionLabel(settingsLCAgentMainProvider(settings))
		if strings.EqualFold(settingsLCAgentMainProvider(settings), "xiaomi") {
			return "same provider utility default (" + mainProvider + " / " + lcagentDefaultUtilityModelForProvider("xiaomi") + ")"
		}
		if strings.EqualFold(settingsLCAgentMainProvider(settings), "zai") {
			return "same provider utility default (" + mainProvider + " / " + lcagentDefaultUtilityModelForProvider("zai") + ")"
		}
		return "same as Main Model (" + mainProvider + " / " + settingsLCAgentMainModel(settings) + ")"
	}
	return lcagentDefaultUtilityModelForProvider(provider)
}

func settingsLCAgentUtilityProviderValue(raw string) string {
	normalized := normalizeSettingsChoice(raw)
	switch normalized {
	case "", "main", "same", "same-as-main":
		return "main"
	case "off", "openrouter", "openai", "deepseek", "moonshot", "xiaomi", "zai", "ollama":
		return normalized
	default:
		return normalized
	}
}

func settingsLCAgentVisionDefaultLabel(settings config.EditableSettings) string {
	return settingsLCAgentVisionDefaultLabelForProvider(settings, settingsLCAgentVisionProviderValue(settings.LCAgentVisionProvider))
}

func settingsLCAgentVisionDefaultLabelForProvider(settings config.EditableSettings, provider string) string {
	provider = settingsLCAgentVisionProviderValue(provider)
	if provider == "auto" {
		return settingsLCAgentVisionAutoLabel(settings)
	}
	if provider == "off" {
		return "off"
	}
	if provider == "main" {
		mainProvider := settingsLCAgentProviderOptionLabel(settingsLCAgentMainProvider(settings))
		return "same as Main Model (" + mainProvider + " / " + settingsLCAgentMainModel(settings) + ")"
	}
	return lcagentDefaultModelForProvider(provider)
}

func settingsLCAgentVisionProviderValue(raw string) string {
	normalized := normalizeSettingsChoice(raw)
	switch normalized {
	case "", "auto":
		return "auto"
	case "off":
		return "off"
	case "main", "same", "same-as-main":
		return "main"
	default:
		return normalized
	}
}

func settingsLCAgentMainVisionVerified(settings config.EditableSettings) bool {
	provider := strings.TrimSpace(settingsLCAgentMainProvider(settings))
	model := strings.TrimSpace(settingsLCAgentMainModel(settings))
	return provider != "" &&
		model != "" &&
		strings.EqualFold(strings.TrimSpace(settings.LCAgentMainVisionProvider), provider) &&
		strings.EqualFold(strings.TrimSpace(settings.LCAgentMainVisionModel), model)
}

func settingsLCAgentVisionRoute(settings config.EditableSettings) (string, string) {
	provider := settingsLCAgentVisionProviderValue(settings.LCAgentVisionProvider)
	model := strings.TrimSpace(settings.LCAgentVisionModel)
	if config.LCAgentUsesSingleModel(settings.LCAgentRoutePreset) {
		provider, model = "auto", ""
	}
	return modelcatalog.ResolveVisionRoute(settingsLCAgentMainProvider(settings), settingsLCAgentMainModel(settings), provider, model, settingsLCAgentMainVisionVerified(settings))
}

func settingsLCAgentVisionProviderForLaunch(settings config.EditableSettings) string {
	provider, _ := settingsLCAgentVisionRoute(settings)
	return provider
}

func settingsLCAgentVisionModelForLaunch(settings config.EditableSettings) string {
	_, model := settingsLCAgentVisionRoute(settings)
	return model
}

func settingsLCAgentProviderForExplicitVisionModel(model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return ""
	}
	for _, provider := range []string{"openai", "deepseek", "moonshot", "xiaomi", "zai"} {
		normalized := modeladapter.NormalizeModelForProvider(provider, model)
		if modeladapter.ModelIsKnownForProvider(provider, normalized) {
			return provider
		}
	}
	return ""
}

func settingsLCAgentVisionAutoLabel(settings config.EditableSettings) string {
	provider, model := settingsLCAgentVisionRoute(settings)
	if provider == "main" {
		return "native: " + settingsLCAgentProviderOptionLabel(settingsLCAgentMainProvider(settings)) + " / " + settingsLCAgentMainModel(settings)
	}
	if provider != "off" {
		return "fallback: " + settingsLCAgentModelPickerProviderLabel(provider) + " / " + model
	}
	return "off: press v to verify Main Model image input"
}

func settingsBossHelmDefaultLabel(settings config.EditableSettings) string {
	if modelName := strings.TrimSpace(os.Getenv(brand.BossAssistantModelEnvVar)); modelName != "" {
		return modelName + " from " + brand.BossAssistantModelEnvVar
	}
	switch settings.BossChatBackend {
	case config.AIBackendOpenRouter, config.AIBackendDeepSeek, config.AIBackendMoonshot, config.AIBackendXiaomi, config.AIBackendZai:
		return settings.BossChatBackend.DefaultBossHelmModel() + " from " + settings.BossChatBackend.Label()
	case config.AIBackendMLX, config.AIBackendOllama:
		if modelName := settingsOpenAICompatibleModel(settings, settings.BossChatBackend); modelName != "" {
			return modelName + " from " + settings.BossChatBackend.Label()
		}
		return "the first discovered " + settings.BossChatBackend.Label() + " model"
	default:
		return config.DefaultBossHelmModel
	}
}

func settingsBossUtilityDefaultLabel(settings config.EditableSettings) string {
	if modelName := strings.TrimSpace(os.Getenv(brand.BossAssistantModelEnvVar)); modelName != "" {
		return modelName + " from " + brand.BossAssistantModelEnvVar
	}
	switch settings.BossChatBackend {
	case config.AIBackendOpenRouter, config.AIBackendDeepSeek, config.AIBackendMoonshot, config.AIBackendXiaomi, config.AIBackendZai:
		return settings.BossChatBackend.DefaultBossUtilityModel() + " from " + settings.BossChatBackend.Label()
	case config.AIBackendMLX, config.AIBackendOllama:
		if modelName := settingsOpenAICompatibleModel(settings, settings.BossChatBackend); modelName != "" {
			return modelName + " from " + settings.BossChatBackend.Label()
		}
		return "the first discovered " + settings.BossChatBackend.Label() + " model"
	default:
		return config.DefaultBossUtilityModel
	}
}

func settingsOpenAICompatibleModel(settings config.EditableSettings, backend config.AIBackend) string {
	switch backend {
	case config.AIBackendOpenRouter:
		return strings.TrimSpace(settings.OpenRouterModel)
	case config.AIBackendDeepSeek:
		return strings.TrimSpace(settings.DeepSeekModel)
	case config.AIBackendMoonshot:
		return strings.TrimSpace(settings.MoonshotModel)
	case config.AIBackendXiaomi:
		return strings.TrimSpace(settings.XiaomiModel)
	case config.AIBackendZai:
		return strings.TrimSpace(settings.ZaiModel)
	case config.AIBackendMLX:
		return strings.TrimSpace(settings.MLXModel)
	case config.AIBackendOllama:
		return strings.TrimSpace(settings.OllamaModel)
	default:
		return ""
	}
}

func readEnvFileKey(path, key string) (string, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false, fmt.Errorf("LCAgent env file cannot be read: %w", err)
	}
	key = strings.TrimSpace(key)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(name) != key {
			continue
		}
		return strings.Trim(strings.TrimSpace(value), `"'`), true, nil
	}
	return "", false, nil
}

func (m Model) settingsProjectRootsStepState() (string, string, lipgloss.Style, string) {
	paths := splitCommaList(m.settingsFieldValue(settingsFieldIncludePaths))
	if len(paths) == 0 {
		return "none", "optional", detailMutedStyle, "Leave blank to scan the default roots."
	}
	if len(paths) == 1 {
		return displayPathWithHomeTilde(paths[0], m.homeDir), "ready", footerPrimaryLabelStyle, "This is where projects are discovered."
	}
	return fmt.Sprintf("%d roots", len(paths)), "ready", footerPrimaryLabelStyle, "These folders are scanned for projects."
}

func splitCommaList(raw string) []string {
	parts := strings.Split(raw, ",")
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			values = append(values, trimmed)
		}
	}
	return values
}

func (m Model) renderSettingsGettingStartedStep(step settingsGettingStartedStep, width int) string {
	selected := step.FieldIndex == m.settingsSelected
	numberStyle := detailSectionStyle.Width(3)
	titleStyle := detailValueStyle.Bold(true)
	valueStyle := detailValueStyle
	if selected {
		numberStyle = commandPalettePickStyle.Width(3)
		titleStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("230")).Bold(true)
		valueStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("230")).Bold(true)
	}
	fixedWidth := 8
	availableWidth := max(1, width-fixedWidth)
	stateWidth := min(10, max(7, availableWidth/4))
	remainingWidth := max(1, availableWidth-stateWidth)
	titleWidth := min(28, max(10, remainingWidth*56/100))
	if valueRoom := remainingWidth - titleWidth; valueRoom < 8 {
		titleWidth = max(6, remainingWidth-8)
	}
	valueWidth := max(1, remainingWidth-titleWidth)
	marker := " "
	if selected {
		marker = ">"
	}
	row := marker + " " +
		numberStyle.Render(step.Number) + " " +
		titleStyle.Width(titleWidth).Render(truncateText(step.Title, titleWidth)) + " " +
		valueStyle.Width(valueWidth).Render(truncateText(step.Value, valueWidth)) + " " +
		step.StateStyle.Width(stateWidth).Render(truncateText(step.State, stateWidth))
	row = fitFooterWidth(row, width)
	if selected {
		return dialogSelectedRowStyle.Width(width).Render(row)
	}
	return lipgloss.NewStyle().Width(width).Render(row)
}

func (m Model) renderSettingsGettingStartedFocusedEditor(width, labelWidth, inputWidth int) string {
	if m.settingsSelected < 0 || m.settingsSelected >= len(m.settingsFields) || settingsFieldUsesPicker(m.settingsSelected) {
		return ""
	}
	label := "Edit"
	if m.settingsSelected == settingsFieldOpenAIAPIKey {
		label = "Paste key"
	}
	if m.settingsSelected == settingsFieldMLXBaseURL || m.settingsSelected == settingsFieldOllamaBaseURL {
		label = "Endpoint"
	}
	if m.settingsSelected == settingsFieldMLXModel || m.settingsSelected == settingsFieldOllamaModel {
		label = "Model"
	}
	if m.settingsSelected == settingsFieldIncludePaths {
		label = "Project roots"
	}
	field := m.settingsFields[m.settingsSelected]
	row := m.renderSettingsFieldRow(m.settingsSelected, field, true, min(labelWidth, max(12, width/3)), max(12, inputWidth))
	return detailSectionStyle.Render(label) + "\n" + row
}

type settingsBrowserProviderCapability struct {
	provider codexapp.Provider
	summary  string
	style    lipgloss.Style
}

type settingsBrowserLiveActivity struct {
	provider    codexapp.Provider
	projectPath string
	activity    browserctl.SessionActivity
}

type settingsGettingStartedStep struct {
	Number     string
	Title      string
	Value      string
	State      string
	StateStyle lipgloss.Style
	Detail     string
	FieldIndex int
}

func browserProviderCapabilities() []settingsBrowserProviderCapability {
	return []settingsBrowserProviderCapability{
		{
			provider: codexapp.ProviderCodex,
			summary:  "Launch policy plus approval, tool input, and elicitation replies.",
			style:    detailValueStyle,
		},
		{
			provider: codexapp.ProviderOpenCode,
			summary:  "Launch policy plus approval and tool input. Embedded elicitation replies are still missing.",
			style:    detailWarningStyle,
		},
		{
			provider: codexapp.ProviderClaudeCode,
			summary:  "Managed Playwright plus browser handoff. General approval, tool input, and elicitation replies are not wired yet.",
			style:    detailWarningStyle,
		},
	}
}

func (m Model) browserLiveActivities() []settingsBrowserLiveActivity {
	if len(m.codexSnapshots) == 0 {
		return nil
	}
	activities := make([]settingsBrowserLiveActivity, 0, len(m.codexSnapshots))
	for projectPath, snapshot := range m.codexSnapshots {
		if snapshot.Closed {
			continue
		}
		activity := snapshot.BrowserActivity.Normalize()
		if !activity.Live() {
			continue
		}
		activities = append(activities, settingsBrowserLiveActivity{
			provider:    snapshot.Provider,
			projectPath: projectPath,
			activity:    activity,
		})
	}
	sort.Slice(activities, func(i, j int) bool {
		if activities[i].provider != activities[j].provider {
			return activities[i].provider < activities[j].provider
		}
		return activities[i].projectPath < activities[j].projectPath
	})
	return activities
}

func (m Model) renderBrowserSettingsStatus(width int) []string {
	policy := m.currentSettingsBaseline().PlaywrightPolicy.Normalize()
	lines := []string{
		detailField("Effective", detailValueStyle.Render(policy.Summary())),
	}
	if owner := m.currentInteractiveBrowserLeaseOwner(); owner != nil {
		lines = append(lines, detailField("Ownership", detailWarningStyle.Render("Interactive browser reserved by "+m.describeManagedBrowserLease(*owner))))
	} else {
		lines = append(lines, detailField("Ownership", detailValueStyle.Render("Interactive browser is free.")))
	}
	if waiting := len(m.browserLeaseSnapshot.Waiting); waiting > 0 {
		label := fmt.Sprintf("%d managed login flow(s) waiting", waiting)
		lines = append(lines, detailField("Lease queue", detailMutedStyle.Render(label)))
		for _, lease := range m.browserLeaseSnapshot.Waiting {
			lines = append(lines, renderWrappedDialogTextLines(
				detailMutedStyle,
				max(18, width-2),
				m.describeManagedBrowserLease(lease)+" is waiting to open a browser login flow.",
			)...)
		}
	} else {
		lines = append(lines, detailField("Lease queue", detailMutedStyle.Render("No managed login flows are queued.")))
	}
	lines = append(lines, detailLabelStyle.Render("Live activity:"))
	liveActivities := m.browserLiveActivities()
	if len(liveActivities) == 0 {
		lines = append(lines, renderWrappedDialogTextLines(
			detailMutedStyle,
			max(18, width-2),
			"No cached embedded session is currently reporting Playwright activity.",
		)...)
	} else {
		for _, activity := range liveActivities {
			projectLabel := filepath.Base(strings.TrimSpace(activity.projectPath))
			if projectLabel == "" {
				projectLabel = activity.projectPath
			}
			text := fmt.Sprintf("%s / %s: %s", activity.provider.Label(), projectLabel, activity.activity.Summary())
			style := detailValueStyle
			if activity.activity.Normalize().State == browserctl.SessionActivityStateWaitingForUser {
				style = detailWarningStyle
			}
			lines = append(lines, renderWrappedDialogTextLines(style, max(18, width-2), text)...)
		}
	}
	lines = append(lines, detailLabelStyle.Render("Provider support:"))
	for _, capability := range browserProviderCapabilities() {
		text := fmt.Sprintf("%s: %s", capability.provider.Label(), capability.summary)
		lines = append(lines, renderWrappedDialogTextLines(capability.style, max(18, width-2), text)...)
	}
	return lines
}

func (m Model) renderSettingsFieldRow(fieldIndex int, field settingsField, selected bool, labelWidth, inputWidth int) string {
	label := "  " + field.label
	labelStyle := detailLabelStyle
	if selected {
		label = "> " + field.label
		labelStyle = commandPalettePickStyle
	}
	label = truncateText(label, labelWidth)

	if settingsFieldUsesPicker(fieldIndex) {
		var row string
		switch fieldIndex {
		case settingsFieldAIBackend:
			row = labelStyle.Width(labelWidth).Render(label) + " " + m.renderSettingsAIBackendValue(selected, inputWidth)
		case settingsFieldClaudeAuth:
			state := "Claude login · Enter to connect"
			if claudecli.HasSubscriptionToken() {
				state = "Subscription token · Enter to manage"
			}
			if claudecli.SubscriptionTokens().Info().Error != "" {
				state = "Token unavailable · Enter to reconnect"
			}
			row = labelStyle.Width(labelWidth).Render(label) + " " + truncateText(state, inputWidth)
		case settingsFieldBossChatBackend:
			row = labelStyle.Width(labelWidth).Render(label) + " " + m.renderSettingsBossChatBackendValue(selected, inputWidth)
		case settingsFieldLCAgentUtilityProvider, settingsFieldLCAgentVisionProvider:
			row = labelStyle.Width(labelWidth).Render(label) + " " + m.renderSettingsLCAgentProviderValue(fieldIndex, selected, inputWidth)
		case settingsFieldBrowserAutomation:
			row = labelStyle.Width(labelWidth).Render(label) + " " + m.renderSettingsBrowserAutomationValue(selected, inputWidth)
		case settingsFieldLCAgentWebSearchBackend:
			row = labelStyle.Width(labelWidth).Render(label) + " " + m.renderSettingsLCAgentWebSearchValue(selected, inputWidth)
		default:
			if provider, effortField := settingsEmbeddedModelField(fieldIndex); provider != "" {
				value := firstNonEmptyTrimmed(embeddedModelDisplayLabel(provider, field.input.Value(), ""), "Provider default")
				if effort := m.settingsFieldValue(effortField); effort != "" {
					value += " / " + effort
				}
				row = labelStyle.Width(labelWidth).Render(label) + " " + truncateText(value, inputWidth)
			} else if settingsFieldUsesChoicePicker(fieldIndex) {
				row = labelStyle.Width(labelWidth).Render(label) + " " + m.renderSettingsChoiceValue(fieldIndex, selected, inputWidth)
			}
		}
		if selected {
			return dialogSelectedRowStyle.Width(labelWidth + inputWidth + 1).Render(fitFooterWidth(row, labelWidth+inputWidth+1))
		}
		return row
	}
	if m.settingsFieldUsesUnifiedCloudModelPicker(fieldIndex) {
		row := labelStyle.Width(labelWidth).Render(label) + " " + m.renderSettingsLCAgentModelValue(fieldIndex, selected, inputWidth)
		if selected {
			return dialogSelectedRowStyle.Width(labelWidth + inputWidth + 1).Render(fitFooterWidth(row, labelWidth+inputWidth+1))
		}
		return row
	}

	input := field.input
	if placeholder := m.settingsFieldPlaceholder(fieldIndex); placeholder != "" {
		input.Placeholder = placeholder
	}
	input.Width = inputWidth
	row := labelStyle.Width(labelWidth).Render(label) + " " + input.View()
	if selected {
		return dialogSelectedRowStyle.Width(labelWidth + inputWidth + 1).Render(fitFooterWidth(row, labelWidth+inputWidth+1))
	}
	return row
}

func (m Model) settingsFieldPlaceholder(fieldIndex int) string {
	settings := m.settingsDraftForInferenceStatus()
	switch fieldIndex {
	case settingsFieldBossChatModel:
		return "Default: " + settingsBossHelmDefaultLabel(m.bossModelDefaultSettings())
	case settingsFieldBossUtilityModel:
		return "Default: " + settingsBossUtilityDefaultLabel(m.bossModelDefaultSettings())
	case settingsFieldOpenRouterModel:
		return "Default: " + config.DefaultOpenRouterModel
	case settingsFieldDeepSeekModel:
		return "Default: " + config.DefaultDeepSeekModel
	case settingsFieldMoonshotModel:
		return "Default: " + config.DefaultMoonshotModel
	case settingsFieldXiaomiModel:
		return "Default: " + config.DefaultXiaomiModel
	case settingsFieldZaiModel:
		return "Default: " + config.DefaultZaiModel
	case settingsFieldLCAgentModel:
		return "Default: " + settingsLCAgentMainModel(settings)
	case settingsFieldLCAgentUtilityModel:
		return "Default: " + settingsLCAgentUtilityDefaultLabel(settings)
	case settingsFieldLCAgentVisionModel:
		return "Default: " + settingsLCAgentVisionDefaultLabel(settings)
	default:
		return ""
	}
}

func (m Model) renderSelectedSettingsHint(width int) string {
	if m.settingsSelected < 0 || m.settingsSelected >= len(m.settingsFields) {
		return ""
	}
	if m.activeSettingsSection().id == settingsSectionGettingStarted &&
		m.settingsDrilldown == settingsDrilldownNone &&
		settingsDrilldownForField(m.settingsSelected) != settingsDrilldownNone {
		return m.renderSettingsGettingStartedNextAction(width)
	}

	hintWidth := max(18, width)
	wrapped := lipgloss.NewStyle().Width(hintWidth).Render("Hint: " + m.settingsFieldHint(m.settingsSelected))
	lines := strings.Split(wrapped, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	if len(lines) > settingsHintMaxLines {
		lines = lines[:settingsHintMaxLines]
		lines[len(lines)-1] = truncateText(strings.TrimSpace(lines[len(lines)-1]), hintWidth-1)
	}
	return commandPaletteHintStyle.Render(strings.Join(lines, "\n"))
}

func (m Model) renderSettingsGettingStartedNextAction(width int) string {
	step := m.selectedSettingsGettingStartedStep()
	action := "Press Enter to open this setup panel, Tab to move, or ctrl+s to save."
	switch m.settingsSelected {
	case settingsFieldAIBackend, settingsFieldBossChatBackend:
		action = "Next: press Enter to open the focused setup panel."
	case settingsFieldLCAgentRoutePreset:
		action = "Next: press Enter to choose one model for everything or configure custom routing."
	case settingsFieldOpenAIAPIKey:
		if editHint, edited := m.settingsSensitiveAPIKeyEditHint(m.settingsSelected); edited {
			action = editHint
		} else if suffix := m.settingsSensitiveAPIKeyStableSuffix(m.settingsSelected); suffix != "" {
			action = "Stored key ends with " + suffix + ". Replace it here only if you want to change API keys."
		} else {
			action = "Next: paste a key here for the selected OpenAI API path, or go back and choose a local/off provider."
		}
	case settingsFieldOpenRouterAPIKey, settingsFieldDeepSeekAPIKey, settingsFieldMoonshotAPIKey, settingsFieldXiaomiAPIKey, settingsFieldZaiAPIKey:
		if editHint, edited := m.settingsSensitiveAPIKeyEditHint(m.settingsSelected); edited {
			action = editHint
		} else if suffix := m.settingsSensitiveAPIKeyStableSuffix(m.settingsSelected); suffix != "" {
			action = "Stored key ends with " + suffix + ". Replace it here only if you want to change this provider key."
		} else {
			action = "Next: paste the selected LCAgent model provider key, or go back and choose a different provider."
		}
	case settingsFieldMLXBaseURL, settingsFieldMLXAPIKey, settingsFieldMLXModel:
		action = "Next: adjust MLX only if your local endpoint or model is not the default, then save."
	case settingsFieldOllamaBaseURL, settingsFieldOllamaAPIKey, settingsFieldOllamaModel:
		action = "Next: adjust Ollama only if your local endpoint or model is not the default, then save."
	case settingsFieldIncludePaths:
		action = "Next: enter comma-separated project roots, or leave the default and save."
	}
	lines := []string{}
	if detail := strings.TrimSpace(step.Detail); detail != "" {
		lines = append(lines, renderWrappedDetailField("About", detailValueStyle, width, detail))
	}
	lines = append(lines, detailSectionStyle.Render(lipgloss.NewStyle().Width(max(18, width)).Render(action)))
	return strings.Join(lines, "\n")
}

func (m Model) selectedSettingsGettingStartedStep() settingsGettingStartedStep {
	for _, step := range m.settingsGettingStartedSteps() {
		if step.FieldIndex == m.settingsSelected {
			return step
		}
	}
	return settingsGettingStartedStep{}
}

func (m Model) renderSettingsActions() string {
	if m.settingsSectionMenu {
		return strings.Join([]string{
			strings.Join([]string{
				renderDialogAction("Enter", "open", navigateActionKeyStyle, navigateActionTextStyle),
				renderDialogAction("Up/Down", "section", pushActionKeyStyle, pushActionTextStyle),
				renderDialogAction("ctrl+s", "save", commitActionKeyStyle, commitActionTextStyle),
				renderDialogAction("Esc", "cancel", cancelActionKeyStyle, cancelActionTextStyle),
			}, "   "),
		}, "\n")
	}
	actions := []string{
		renderDialogAction("ctrl+s", "save", commitActionKeyStyle, commitActionTextStyle),
		renderDialogAction("Tab", "next", navigateActionKeyStyle, navigateActionTextStyle),
		renderDialogAction("Up/Down", "move", pushActionKeyStyle, pushActionTextStyle),
		renderDialogAction("Esc", "sections", cancelActionKeyStyle, cancelActionTextStyle),
	}
	if m.settingsDrilldown != settingsDrilldownNone {
		actions[len(actions)-1] = renderDialogAction("Esc", "back", cancelActionKeyStyle, cancelActionTextStyle)
	}
	if m.activeSettingsSection().id == settingsSectionGettingStarted &&
		m.settingsDrilldown == settingsDrilldownNone &&
		settingsDrilldownForField(m.settingsSelected) != settingsDrilldownNone {
		actions = append([]string{
			renderDialogAction("Enter", "setup", navigateActionKeyStyle, navigateActionTextStyle),
		}, actions...)
		if !m.settingsSaving {
			actions = append(actions, renderDialogAction("r", "refresh", navigateActionKeyStyle, navigateActionTextStyle))
		}
	} else if m.settingsSelected == settingsFieldPrivacyPatterns {
		actions = append([]string{
			renderDialogAction("Enter", "edit", navigateActionKeyStyle, navigateActionTextStyle),
		}, actions...)
		label := "reveal"
		if m.settingsRevealPrivacy {
			label = "hide"
		}
		actions = append(actions, renderDialogAction("ctrl+r", label, navigateActionKeyStyle, navigateActionTextStyle))
	} else if settingsFieldUsesPicker(m.settingsSelected) {
		actions = append([]string{
			renderDialogAction("Enter", "choose", navigateActionKeyStyle, navigateActionTextStyle),
		}, actions...)
	} else if settingsFieldUsesLocalBackendModelPicker(m.settingsSelected) || m.settingsFieldUsesUnifiedCloudModelPicker(m.settingsSelected) {
		actions = append([]string{
			renderDialogAction("Enter", "choose", navigateActionKeyStyle, navigateActionTextStyle),
		}, actions...)
	}
	if settingsFieldCanCheckLCAgentVision(m.settingsSelected) {
		checkAction := renderDialogAction("v", "check", navigateActionKeyStyle, navigateActionTextStyle)
		if len(actions) > 0 {
			actions = append(actions[:1], append([]string{checkAction}, actions[1:]...)...)
		} else {
			actions = []string{checkAction}
		}
	}
	return strings.Join([]string{
		strings.Join(actions, "   "),
		renderDialogAction("Esc", "returns to section list", pushActionKeyStyle, pushActionTextStyle),
	}, "\n")
}

func newSettingsFields(settings config.EditableSettings) []settingsField {
	return []settingsField{
		newSensitiveSettingsField(
			"OpenAI API key",
			"Shared by Project reports, Chat, and LCAgent when they use direct OpenAI API.",
			settings.OpenAIAPIKey,
			512,
			settingsSectionGettingStarted,
		),
		newSensitiveSettingsFieldWithPlaceholder(
			"OpenRouter API key",
			"Shared by Project reports, Chat, and LCAgent when they use OpenRouter.",
			settings.OpenRouterAPIKey,
			512,
			"Paste OpenRouter API key",
			settingsSectionLCAgent,
		),
		newSettingsFieldWithPlaceholder(
			"OpenRouter project model",
			"Model ID used by OpenRouter for project reports, summaries, classification, commit messages, and TODO suggestions. Chat has separate model fields.",
			settings.OpenRouterModel,
			128,
			"Default: "+config.DefaultOpenRouterModel,
			settingsSectionAI,
		),
		newSensitiveSettingsFieldWithPlaceholder(
			"DeepSeek API key",
			"Shared by Project reports, Chat, and LCAgent when they use direct DeepSeek.",
			settings.DeepSeekAPIKey,
			512,
			"Paste DeepSeek API key",
			settingsSectionLCAgent,
		),
		newSettingsFieldWithPlaceholder(
			"DeepSeek project model",
			"Model ID used by direct DeepSeek for project reports, summaries, classification, commit messages, and TODO suggestions. Chat has separate model fields.",
			settings.DeepSeekModel,
			128,
			"Default: "+config.DefaultDeepSeekModel,
			settingsSectionAI,
		),
		newSensitiveSettingsFieldWithPlaceholder(
			"Moonshot API key",
			"Shared by Project reports, Chat, and LCAgent when they use direct Moonshot/Kimi.",
			settings.MoonshotAPIKey,
			512,
			"Paste Moonshot API key",
			settingsSectionLCAgent,
		),
		newSettingsFieldWithPlaceholder(
			"Moonshot project model",
			"Model ID used by Moonshot for project reports, summaries, classification, commit messages, and TODO suggestions. Chat has separate model fields.",
			settings.MoonshotModel,
			128,
			"Default: "+config.DefaultMoonshotModel,
			settingsSectionAI,
		),
		newSettingsFieldWithPlaceholder(
			"Xiaomi base URL",
			"OpenAI-compatible Xiaomi endpoint. Token Plan keys use the regional base URL from Xiaomi subscription management, for example https://token-plan-sgp.xiaomimimo.com/v1",
			settings.XiaomiBaseURL,
			512,
			"Default: "+config.AIBackendXiaomi.DefaultOpenAICompatibleBaseURL(),
			settingsSectionLCAgent,
		),
		newSensitiveSettingsFieldWithPlaceholder(
			"Xiaomi API key",
			"Shared by Project reports, Chat, and LCAgent when they use direct Xiaomi MiMo.",
			settings.XiaomiAPIKey,
			512,
			"Paste Xiaomi API key",
			settingsSectionLCAgent,
		),
		newSettingsFieldWithPlaceholder(
			"Xiaomi project model",
			"Model ID used by Xiaomi MiMo for project reports, summaries, classification, commit messages, and TODO suggestions. Chat has separate model fields.",
			settings.XiaomiModel,
			128,
			"Default: "+config.DefaultXiaomiModel,
			settingsSectionAI,
		),
		newSettingsFieldWithPlaceholder(
			"Z.ai base URL",
			"OpenAI-compatible Z.ai endpoint. Pay-as-you-go keys use the default https://api.z.ai/api/paas/v4; GLM Coding Plan subscriptions use https://api.z.ai/api/coding/paas/v4",
			settings.ZaiBaseURL,
			512,
			"Default: "+config.AIBackendZai.DefaultOpenAICompatibleBaseURL(),
			settingsSectionLCAgent,
		),
		newSensitiveSettingsFieldWithPlaceholder(
			"Z.ai API key",
			"Shared by Project reports, Chat, and LCAgent when they use direct Z.ai GLM.",
			settings.ZaiAPIKey,
			512,
			"Paste Z.ai API key",
			settingsSectionLCAgent,
		),
		newSettingsFieldWithPlaceholder(
			"Z.ai project model",
			"Model ID used by Z.ai GLM for project reports, summaries, classification, commit messages, and TODO suggestions. Chat has separate model fields.",
			settings.ZaiModel,
			128,
			"Default: "+config.DefaultZaiModel,
			settingsSectionAI,
		),
		newSettingsField(
			"Project reasoning",
			"Press Enter to choose the reasoning effort requested by project reports and background helpers. Blank keeps Little Control Room's current helper defaults.",
			settings.ProjectReasoningEffort,
			32,
			settingsSectionAI,
		),
		newSettingsField(
			"Chat provider",
			"Press Enter to choose the single provider used by Chat. Changing it resets both Chat model overrides to that provider's defaults.",
			string(settings.BossChatBackend),
			32,
			settingsSectionGettingStarted,
		),
		newSettingsFieldWithPlaceholder(
			"Chat main model",
			"High-grade Chat model for interactive answers, planning, risky choices, and control proposals. Leave blank for the displayed default or set LCROOM_BOSS_MODEL as an environment override.",
			settings.BossHelmModel,
			128,
			"Default: "+settingsBossHelmDefaultLabel(settings),
			settingsSectionAI,
		),
		newSettingsFieldWithPlaceholder(
			"Chat utility model",
			"Lower-cost Chat model for routine read-only query routing. Leave blank for the displayed utility default.",
			settings.BossUtilityModel,
			128,
			"Default: "+settingsBossUtilityDefaultLabel(settings),
			settingsSectionAI,
		),
		newSettingsField(
			"Chat Ollama thinking",
			"Press Enter to choose whether Ollama Chat answers request native thinking. Default on gives Chat deeper local reasoning; structured tasks still keep thinking off.",
			strconv.FormatBool(settings.BossChatOllamaThinking),
			8,
			settingsSectionAI,
		),
		newSettingsField(
			"MLX base URL",
			"Used when Project reports or Chat uses MLX. Leave blank to use the default local OpenAI-compatible URL: http://127.0.0.1:8080/v1",
			settings.MLXBaseURL,
			512,
			settingsSectionAI,
		),
		newSensitiveSettingsFieldWithPlaceholder(
			"MLX API key",
			"Optional API key for the MLX OpenAI-compatible endpoint. Leave blank to use the default value: mlx",
			settings.MLXAPIKey,
			512,
			"Leave blank for mlx",
			settingsSectionAI,
		),
		newSettingsField(
			"MLX model",
			"Optional exact model ID for the MLX backend. Leave blank to auto-use the first model returned by /v1/models.",
			settings.MLXModel,
			512,
			settingsSectionAI,
		),
		newSettingsField(
			"Ollama base URL",
			"Used when Project reports or Chat uses Ollama. Leave blank to use the default OpenAI-compatible URL: http://127.0.0.1:11434/v1",
			settings.OllamaBaseURL,
			512,
			settingsSectionAI,
		),
		newSensitiveSettingsFieldWithPlaceholder(
			"Ollama API key",
			"Optional API key for the Ollama OpenAI-compatible endpoint. Leave blank to use the default value: ollama",
			settings.OllamaAPIKey,
			512,
			"Leave blank for ollama",
			settingsSectionAI,
		),
		newSettingsField(
			"Ollama model",
			"Optional exact model ID for the Ollama backend. Leave blank to auto-use the first model returned by /v1/models.",
			settings.OllamaModel,
			512,
			settingsSectionAI,
		),
		newSettingsField(
			"LCAgent executable",
			"Optional path to the lcagent binary. Leave blank to use the bundled sibling binary, PATH lookup, or source-checkout go run fallback.",
			settings.LCAgentPath,
			512,
			settingsSectionLCAgent,
		),
		newSettingsField(
			"LCAgent env file",
			"Advanced fallback: optional dotenv file for LCAgent provider credentials. Saved provider keys above are used first.",
			settings.LCAgentEnvFile,
			1024,
			settingsSectionLCAgent,
		),
		newSettingsField(
			"LCAgent model setup",
			"Choose One Model for Everything, Custom Routing, or an existing fixed model preset. The main model stays your choice.",
			settings.LCAgentRoutePreset,
			32,
			settingsSectionLCAgent,
		),
		newSettingsField(
			"Main model provider",
			"Internal provider value set by the Main model picker.",
			settings.LCAgentProvider,
			32,
			settingsSectionLCAgent,
		),
		newSettingsFieldWithPlaceholder(
			"Main model",
			"Press Enter to choose provider, model, and reasoning effort for experimental LCAgent runs. Choose Auto model to use the selected provider default.",
			settings.EmbeddedLCAgentModel,
			256,
			"Default: "+lcagentDefaultModelForProvider(firstNonEmptyTrimmed(lcagentProviderForRoutePreset(settings.LCAgentRoutePreset), settings.LCAgentProvider, "openrouter")),
			settingsSectionLCAgent,
		),
		newSettingsField(
			"Main reasoning",
			"Press Enter to choose reasoning effort, or use Provider Default to omit provider-specific effort controls.",
			settings.EmbeddedLCAgentReasoning,
			32,
			settingsSectionLCAgent,
		),
		newSettingsField(
			"LCAgent permissions",
			"Press Enter to choose the LCAgent permission level. Low allows workspace edits plus approved verification commands; Medium runs workspace commands without repeated approvals.",
			settings.LCAgentAuto,
			16,
			settingsSectionLCAgent,
		),
		newSettingsField(
			"LCAgent admin write",
			"Press Enter to choose whether LCAgent may use --admin-write for explicit absolute-path edits outside the project.",
			strconv.FormatBool(settings.LCAgentAdminWrite),
			8,
			settingsSectionLCAgent,
		),
		newSettingsField(
			"LCAgent tool profile",
			"Press Enter to choose file-tool read budgets. Balanced is conservative; generous is useful for large-context model experiments.",
			settings.LCAgentToolProfile,
			32,
			settingsSectionLCAgent,
		),
		newSettingsField(
			"LCAgent context profile",
			"Press Enter to choose provider-loop context handling. Large delays compaction when the selected model/provider can use bigger context.",
			settings.LCAgentContextProfile,
			32,
			settingsSectionLCAgent,
		),
		newSettingsField(
			"LCAgent timeout",
			"Provider HTTP request timeout for experimental LCAgent runs, for example 60m.",
			formatSettingsDuration(settings.LCAgentRequestTimeout),
			32,
			settingsSectionLCAgent,
		),
		newSettingsField(
			"Utility model provider",
			"Press Enter to choose the provider for helper-model work, use the Main Model, or turn utility refinement off.",
			settings.LCAgentUtilityProvider,
			32,
			settingsSectionLCAgent,
		),
		newSettingsFieldWithPlaceholder(
			"Utility model",
			"Press Enter to choose the provider and model for helper work such as condensing oversized search results. Choose Auto model to use the selected provider default.",
			settings.LCAgentUtilityModel,
			256,
			"Default: "+settingsLCAgentUtilityDefaultLabel(settings),
			settingsSectionLCAgent,
		),
		newSettingsField(
			"Vision fallback provider",
			"Secondary route used when the main model lacks known or verified image input. Native vision takes precedence; Off disables all image input.",
			settings.LCAgentVisionProvider,
			32,
			settingsSectionLCAgent,
		),
		newSettingsFieldWithPlaceholder(
			"Vision fallback model",
			"Choose an optional fallback for a main model without image input. Native vision on the main model takes precedence.",
			settings.LCAgentVisionModel,
			256,
			"Default: "+settingsLCAgentVisionDefaultLabel(settings),
			settingsSectionLCAgent,
		),
		newSettingsField(
			"LCAgent web search",
			"Press Enter to choose Off, Exa, Google, SearXNG, or Browser.",
			settings.LCAgentWebSearchBackend,
			32,
			settingsSectionLCAgent,
		),
		newSensitiveSettingsFieldWithPlaceholder(
			"LCAgent search key",
			"Optional Exa or Google search API key for LCAgent web_search.",
			settings.LCAgentWebSearchAPIKey,
			256,
			"Paste Exa or Google search API key",
			settingsSectionLCAgent,
		),
		newSettingsField(
			"LCAgent search engine",
			"Optional Google Programmable Search engine ID for LCAgent web_search.",
			settings.LCAgentWebSearchEngineID,
			128,
			settingsSectionLCAgent,
		),
		newSettingsField(
			"LCAgent SearXNG URL",
			"Optional SearXNG base URL for LCAgent web_search, for example http://127.0.0.1:8888.",
			settings.LCAgentWebSearchURL,
			512,
			settingsSectionLCAgent,
		),
		newSettingsField(
			"Include paths",
			"Optional comma-separated path prefixes to keep in scope. Leave blank for all detected paths.",
			strings.Join(settings.IncludePaths, ","),
			2048,
			settingsSectionScope,
		),
		newSettingsField(
			"Exclude paths",
			"Optional comma-separated path prefixes to hide. Example: /Users/alice/tmp,/Users/alice/archive",
			strings.Join(settings.ExcludePaths, ","),
			2048,
			settingsSectionScope,
		),
		newSettingsField(
			"Exclude project names",
			"Optional comma-separated name patterns to hide. Supports '*' wildcards. Example: client-*,secret-demo",
			strings.Join(settings.ExcludeProjectPatterns, ","),
			2048,
			settingsSectionScope,
		),
		newPrivacyPatternsField(
			"Privacy patterns",
			"Comma-separated patterns to hide in demo mode. Supports '*' wildcards. Example: *medical*,*personal*",
			strings.Join(settings.PrivacyPatterns, ","),
			2048,
			settingsSectionScope,
		),
		newSettingsField(
			"Claude permissions",
			"Press Enter to choose Claude Code's permission mode. Auto is the default and uses Claude's background safety classifier; explicit asks still route to Little Control Room.",
			string(settings.ClaudePermissionMode),
			24,
			settingsSectionAI,
		),
		newSettingsField(
			"Codex launch mode",
			"approve-for-me (default) uses Codex automatic review and workspace-write. OpenCode keeps YOLO with this preset. Other options: full-auto, safe, yolo.",
			string(settings.CodexLaunchPreset),
			24,
			settingsSectionAI,
		),
		newSettingsField(
			"Browser windows",
			"Press Enter to choose when newly opened embedded sessions should show browser windows. Existing sessions keep the policy they launched with until reopened or reconnected.",
			settingsBrowserAutomationValue(settings.PlaywrightPolicy),
			24,
			settingsSectionBrowser,
		),
		newSettingsField(
			"Show reasoning",
			"Accepted values: true, false. When true, shows model reasoning/thinking sections in the embedded transcript. Default: false.",
			strconv.FormatBool(!settings.HideReasoningSections),
			8,
			settingsSectionAI,
		),
		newSettingsField(
			"Active threshold",
			"Projects newer than this count as active. Example: 20m",
			formatSettingsDuration(settings.ActiveThreshold),
			24,
			settingsSectionAdvanced,
		),
		newSettingsField(
			"Stuck threshold",
			"Must be greater than active threshold. Example: 4h",
			formatSettingsDuration(settings.StuckThreshold),
			24,
			settingsSectionAdvanced,
		),
		newSettingsField(
			"Scan interval",
			"Background refresh interval. Example: 60s",
			formatSettingsDuration(settings.ScanInterval),
			24,
			settingsSectionAdvanced,
		),
		newSettingsField(
			"Mobile interface",
			"Press Enter to choose whether the bundled mobile client starts with the TUI. Restart Little Control Room after changing this setting.",
			strconv.FormatBool(settings.MobileEnabled),
			8,
			settingsSectionMobile,
		),
		newSettingsField(
			"Session messages",
			"Press Enter to allow or deny messages from paired phones to the currently live engineer session.",
			strconv.FormatBool(settings.MobileInputEnabled),
			8,
			settingsSectionMobile,
		),
		newSettingsField(
			"Who can connect?",
			"Press Enter to choose this computer, paired phones on the same LAN, or a custom listen address.",
			settingsMobileAccessModeForAddress(settings.MobileListenAddress),
			16,
			settingsSectionMobile,
		),
		newSettingsField(
			"Port",
			"TCP port for the mobile web client. The default is 7777. Restart Little Control Room after changing it.",
			settingsMobilePortFromAddress(settings.MobileListenAddress),
			5,
			settingsSectionMobile,
		),
		newSettingsFieldWithPlaceholder(
			"Custom host:port",
			"Advanced listen address in host:port form. Ordinary local and LAN setups derive this automatically.",
			settings.MobileListenAddress,
			128,
			"192.168.1.20:7777",
			settingsSectionMobile,
		),
		newSettingsField("User name", "Optional name for the desk and newly opened sessions. Empty uses user.", settings.UserName, 80, settingsSectionAdvanced),
		newSettingsField(
			"Agent instructions", "", strconv.FormatBool(settings.AgentInstructionsEnabled), 8, settingsSectionAdvanced,
		),
		newSettingsField(
			"Engineer TODO capture",
			"Press Enter to choose whether embedded Codex, OpenCode, Claude Code, and LCAgent sessions may add repository-scoped LCR TODOs. Restrictions apply immediately; reconnect an existing session to expose newly enabled tools.",
			string(settings.EngineerTodoCaptureMode),
			40,
			settingsSectionAdvanced,
		),
		newSettingsField(
			"Project reports",
			"Press Enter to choose the helper for summaries, classification, TODO help, and commit help.",
			string(settings.AIBackend),
			32,
			settingsSectionGettingStarted,
		),
		newSettingsField(
			"Conflict resolver",
			"Press Enter to choose the provider used by /resolve. This is independent of the last agent or the selected project's session history.",
			string(config.NormalizeConflictResolverProvider(settings.ConflictResolverProvider)),
			32,
			settingsSectionAI,
		),
		newSettingsField(
			"Chat main reasoning",
			"Internal value managed by the Chat main model picker.",
			settings.BossHelmReasoning,
			32,
			settingsSectionAI,
		),
		newSettingsField(
			"Chat utility reasoning",
			"Internal value managed by the Chat utility model picker.",
			settings.BossUtilityReasoning,
			32,
			settingsSectionAI,
		),
		newSettingsField(
			"LCAgent utility reasoning",
			"Internal value managed by the LCAgent utility model picker.",
			settings.LCAgentUtilityReasoning,
			32,
			settingsSectionLCAgent,
		),
		newSettingsField(
			"LCAgent vision reasoning",
			"Internal value managed by the LCAgent vision model picker.",
			settings.LCAgentVisionReasoning,
			32,
			settingsSectionLCAgent,
		),
		newSettingsField(
			"Claude connection",
			"Press Enter to connect or replace a one-year subscription token. Stored separately from settings; supports macOS Keychain and private Linux token files.",
			"",
			0,
			settingsSectionAI,
		),
		newSettingsField("Codex launch model", settingsEmbeddedModelHint, settings.EmbeddedCodexModel, 128, settingsSectionAI),
		newSettingsField("Claude launch model", settingsEmbeddedModelHint, settings.EmbeddedClaudeModel, 128, settingsSectionAI),
		newSettingsField("OpenCode launch model", settingsEmbeddedModelHint, settings.EmbeddedOpenCodeModel, 128, settingsSectionAI),
		newSettingsField("Codex launch reasoning", "", settings.EmbeddedCodexReasoning, 32, settingsSectionAI),
		newSettingsField("Claude launch reasoning", "", settings.EmbeddedClaudeReasoning, 32, settingsSectionAI),
		newSettingsField("OpenCode launch reasoning", "", settings.EmbeddedOpenCodeReasoning, 32, settingsSectionAI),
	}
}

const settingsEmbeddedModelHint = "Press Enter to choose the model and reasoning for fresh sessions. Choose Provider default to clear the saved override."

func settingsEmbeddedModelField(field int) (codexapp.Provider, int) {
	switch field {
	case settingsFieldEmbeddedCodexModel:
		return codexapp.ProviderCodex, settingsFieldEmbeddedCodexReasoning
	case settingsFieldEmbeddedClaudeModel:
		return codexapp.ProviderClaudeCode, settingsFieldEmbeddedClaudeReasoning
	case settingsFieldEmbeddedOpenCodeModel:
		return codexapp.ProviderOpenCode, settingsFieldEmbeddedOpenCodeReasoning
	default:
		return "", -1
	}
}

func newSettingsField(label, hint, value string, charLimit int, section settingsSectionID) settingsField {
	input := textinput.New()
	input.Prompt = ""
	input.SetValue(value)
	input.CharLimit = charLimit
	return settingsField{
		label:   label,
		hint:    hint,
		input:   input,
		section: section,
	}
}

func newSettingsFieldWithPlaceholder(label, hint, value string, charLimit int, placeholder string, section settingsSectionID) settingsField {
	field := newSettingsField(label, hint, value, charLimit, section)
	field.input.Placeholder = placeholder
	return field
}

func newSensitiveSettingsField(label, hint, value string, charLimit int, section settingsSectionID) settingsField {
	return newSensitiveSettingsFieldWithPlaceholder(label, hint, value, charLimit, "Paste OpenAI API key", section)
}

func newSensitiveSettingsFieldWithPlaceholder(label, hint, value string, charLimit int, placeholder string, section settingsSectionID) settingsField {
	field := newSettingsField(label, hint, value, charLimit, section)
	field.input.EchoMode = textinput.EchoPassword
	field.input.EchoCharacter = '*'
	field.input.Placeholder = placeholder
	field.sensitive = true
	return field
}

func newPrivacyPatternsField(label, hint, value string, charLimit int, section settingsSectionID) settingsField {
	field := newSettingsField(label, hint, value, charLimit, section)
	field.input.EchoMode = textinput.EchoPassword
	field.input.EchoCharacter = '*'
	field.input.Placeholder = "e.g., *medical*,*personal*"
	field.sensitive = true
	return field
}

func cloneEditableSettings(settings config.EditableSettings) config.EditableSettings {
	settings.AIBackend = config.ResolveAIBackend(settings.AIBackend, settings.OpenAIAPIKey)
	settings.BossChatBackend = config.ResolveBossChatBackend(settings.BossChatBackend, settings.OpenAIAPIKey)
	settings.BossChatModel = strings.TrimSpace(settings.BossChatModel)
	settings.BossHelmModel = strings.TrimSpace(settings.BossHelmModel)
	settings.BossHelmReasoning = strings.TrimSpace(settings.BossHelmReasoning)
	settings.BossUtilityModel = strings.TrimSpace(settings.BossUtilityModel)
	settings.BossUtilityReasoning = strings.TrimSpace(settings.BossUtilityReasoning)
	settings.OpenAIAPIKey = strings.TrimSpace(settings.OpenAIAPIKey)
	settings.OpenRouterAPIKey = strings.TrimSpace(settings.OpenRouterAPIKey)
	settings.OpenRouterModel = strings.TrimSpace(settings.OpenRouterModel)
	settings.DeepSeekAPIKey = strings.TrimSpace(settings.DeepSeekAPIKey)
	settings.DeepSeekModel = strings.TrimSpace(settings.DeepSeekModel)
	settings.MoonshotAPIKey = strings.TrimSpace(settings.MoonshotAPIKey)
	settings.MoonshotModel = strings.TrimSpace(settings.MoonshotModel)
	settings.XiaomiBaseURL = strings.TrimSpace(settings.XiaomiBaseURL)
	settings.XiaomiAPIKey = strings.TrimSpace(settings.XiaomiAPIKey)
	settings.XiaomiModel = strings.TrimSpace(settings.XiaomiModel)
	settings.ZaiBaseURL = strings.TrimSpace(settings.ZaiBaseURL)
	settings.ZaiAPIKey = strings.TrimSpace(settings.ZaiAPIKey)
	settings.ZaiModel = strings.TrimSpace(settings.ZaiModel)
	settings.ProjectReasoningEffort = strings.TrimSpace(settings.ProjectReasoningEffort)
	settings.MLXBaseURL = strings.TrimSpace(settings.MLXBaseURL)
	settings.MLXAPIKey = strings.TrimSpace(settings.MLXAPIKey)
	settings.MLXModel = strings.TrimSpace(settings.MLXModel)
	settings.OllamaBaseURL = strings.TrimSpace(settings.OllamaBaseURL)
	settings.OllamaAPIKey = strings.TrimSpace(settings.OllamaAPIKey)
	settings.OllamaModel = strings.TrimSpace(settings.OllamaModel)
	settings.EmbeddedLCAgentModel = strings.TrimSpace(settings.EmbeddedLCAgentModel)
	settings.EmbeddedLCAgentReasoning = strings.TrimSpace(settings.EmbeddedLCAgentReasoning)
	settings.LCAgentPath = strings.TrimSpace(settings.LCAgentPath)
	settings.LCAgentEnvFile = strings.TrimSpace(settings.LCAgentEnvFile)
	settings.LCAgentRoutePreset = settingsChoiceOptionValueForField(settingsFieldLCAgentRoutePreset, settings.LCAgentRoutePreset)
	settings.LCAgentProvider = strings.TrimSpace(settings.LCAgentProvider)
	settings.LCAgentAuto = strings.TrimSpace(settings.LCAgentAuto)
	settings.LCAgentToolProfile = strings.TrimSpace(settings.LCAgentToolProfile)
	settings.LCAgentContextProfile = strings.TrimSpace(settings.LCAgentContextProfile)
	settings.LCAgentUtilityProvider = strings.TrimSpace(settings.LCAgentUtilityProvider)
	settings.LCAgentUtilityModel = strings.TrimSpace(settings.LCAgentUtilityModel)
	settings.LCAgentUtilityReasoning = strings.TrimSpace(settings.LCAgentUtilityReasoning)
	settings.LCAgentVisionProvider = strings.TrimSpace(settings.LCAgentVisionProvider)
	settings.LCAgentVisionModel = strings.TrimSpace(settings.LCAgentVisionModel)
	settings.LCAgentVisionReasoning = strings.TrimSpace(settings.LCAgentVisionReasoning)
	settings.LCAgentWebSearchBackend = strings.TrimSpace(settings.LCAgentWebSearchBackend)
	settings.LCAgentWebSearchAPIKey = strings.TrimSpace(settings.LCAgentWebSearchAPIKey)
	settings.LCAgentWebSearchEngineID = strings.TrimSpace(settings.LCAgentWebSearchEngineID)
	settings.LCAgentWebSearchURL = strings.TrimSpace(settings.LCAgentWebSearchURL)
	settings.ConflictResolverProvider = config.NormalizeConflictResolverProvider(settings.ConflictResolverProvider)
	settings.IncludePaths = append([]string(nil), settings.IncludePaths...)
	settings.ExcludePaths = append([]string(nil), settings.ExcludePaths...)
	settings.ExcludeProjectPatterns = append([]string(nil), settings.ExcludeProjectPatterns...)
	settings.PrivacyPatterns = append([]string(nil), settings.PrivacyPatterns...)
	settings.PlaywrightPolicy = settings.PlaywrightPolicy.Normalize()
	settings.EngineerTodoCaptureMode = todocapture.NormalizeCaptureMode(settings.EngineerTodoCaptureMode)
	settings.RecentCodexModels = append([]string(nil), settings.RecentCodexModels...)
	settings.RecentClaudeModels = append([]string(nil), settings.RecentClaudeModels...)
	settings.RecentOpenCodeModels = append([]string(nil), settings.RecentOpenCodeModels...)
	settings.RecentLCAgentModels = append([]string(nil), settings.RecentLCAgentModels...)
	settings.RecentLCAgentSelections = append([]config.LCAgentModelSelection(nil), settings.RecentLCAgentSelections...)
	return settings
}

func (m Model) settingsFieldHint(index int) string {
	if index < 0 || index >= len(m.settingsFields) {
		return ""
	}
	field := m.settingsFields[index]
	switch index {
	case settingsFieldMobileEnabled:
		if strings.EqualFold(settingsChoiceOptionValueForField(settingsFieldMobileEnabled, field.input.Value()), "true") {
			return "The mobile client will start with the TUI after Little Control Room restarts. Choose who can connect below."
		}
		return "The TUI will stop auto-starting the mobile client after restart. lcroom serve remains available for explicit runs."
	case settingsFieldMobileInputEnabled:
		if strings.EqualFold(settingsChoiceOptionValueForField(settingsFieldMobileInputEnabled, field.input.Value()), "true") {
			return "Paired phones may send messages only to the current live engineer session. Recorded sessions and approval controls remain read-only."
		}
		return "The phone can monitor engineer sessions but cannot send messages. This is the default."
	case settingsFieldMobileAccessMode:
		switch settingsMobileAccessModeValue(field.input.Value()) {
		case settingsMobileAccessLAN:
			return "Recommended for phones. The implicit listen IP is 0.0.0.0; paired devices on the same trusted LAN can connect."
		case settingsMobileAccessCustom:
			return "Advanced mode. Enter the complete listen address below; it remains visible in the saved configuration."
		default:
			return "The implicit listen IP is 127.0.0.1, so only this computer can connect. Choose Phones on this LAN for phone access."
		}
	case settingsFieldMobilePort:
		return "The selected access mode currently resolves to " + m.settingsMobileListenAddressFromFields() + ". Restart Little Control Room after saving."
	case settingsFieldMobileListenAddress:
		address := strings.TrimSpace(field.input.Value())
		if err := config.ValidateMobileListenAddress(address); err != nil {
			return err.Error() + ". Example: 192.168.1.20:7777."
		}
		if config.MobileListenAddressIsLoopback(address) {
			return "This custom address is still local only. Choose Phones on this LAN for automatic LAN access."
		}
		return "Phones that can reach " + address + " may connect after pairing. Restart Little Control Room to apply it."
	case settingsFieldAgentInstructions:
		return "e edit · New engineer conversations and workers send guidance to selected models.\n" + m.displayPathWithHomeTilde(agentinstructions.Path(m.settingsConfigPath))
	case settingsFieldEngineerTodoCaptureMode:
		switch settingsChoiceOptionValueForField(index, field.input.Value()) {
		case string(todocapture.ModeOff):
			return "TODO writes are revoked immediately. New or reconnected sessions omit the capture tools; runtime process tools remain available."
		case string(todocapture.ModeExplicitAndClearDeferrals):
			return "Also captures unambiguous user decisions to defer concrete work. Reconnect existing sessions to expose the expanded schema."
		default:
			return "Captures only direct user requests; agents must list TODOs first. Reconnect a session opened while capture was off."
		}
	case settingsFieldAIBackend:
		backend := config.AIBackend(strings.TrimSpace(field.input.Value()))
		switch backend {
		case config.AIBackendUnset:
			return "Choose a backend to enable summaries, classification, and commit help."
		case config.AIBackendDisabled:
			return "AI features are disabled. Project reports and commit help stay off."
		case config.AIBackendOpenAIAPI:
			if strings.TrimSpace(m.settingsFieldValue(settingsFieldOpenAIAPIKey)) == "" {
				return "OpenAI API backend selected. Paste an OpenAI API key in the detail field that appears for this path."
			}
			return "OpenAI API backend selected. Uses the saved API key for summaries and commit help."
		default:
			return backend.Label() + " backend selected. Project reports and commit help will use this provider."
		}
	case settingsFieldOpenAIAPIKey:
		if hint, ok := m.settingsAPIKeyStateHint(index, "Used for OpenAI API backed features.", "."); ok {
			return hint
		}
		settings := m.settingsDraftForInferenceStatus()
		if settings.AIBackend == config.AIBackendOpenAIAPI || settings.BossChatBackend == config.AIBackendOpenAIAPI || settingsLCAgentCredentialFieldRelevant(settings, "openai") {
			return field.hint + " The selected OpenAI API path still needs a saved key."
		}
		return field.hint
	case settingsFieldOpenRouterAPIKey:
		if hint, ok := m.settingsAPIKeyStateHint(index, "Used for OpenRouter-backed features.", "."); ok {
			return hint
		}
		settings := m.settingsDraftForInferenceStatus()
		if settings.AIBackend == config.AIBackendOpenRouter || settings.BossChatBackend == config.AIBackendOpenRouter || settingsLCAgentCredentialFieldRelevant(settings, "openrouter") {
			return field.hint + " The selected OpenRouter path still needs a saved key."
		}
		return field.hint
	case settingsFieldDeepSeekAPIKey:
		if hint, ok := m.settingsAPIKeyStateHint(index, "Used for DeepSeek-backed features.", "."); ok {
			return hint
		}
		settings := m.settingsDraftForInferenceStatus()
		if settings.AIBackend == config.AIBackendDeepSeek || settings.BossChatBackend == config.AIBackendDeepSeek || settingsLCAgentCredentialFieldRelevant(settings, "deepseek") {
			return field.hint + " The selected DeepSeek path still needs a saved key."
		}
		return field.hint
	case settingsFieldMoonshotAPIKey:
		if hint, ok := m.settingsAPIKeyStateHint(index, "Used for Moonshot-backed features.", "."); ok {
			return hint
		}
		settings := m.settingsDraftForInferenceStatus()
		if settings.AIBackend == config.AIBackendMoonshot || settings.BossChatBackend == config.AIBackendMoonshot || settingsLCAgentCredentialFieldRelevant(settings, "moonshot") {
			return field.hint + " The selected Moonshot path still needs a saved key."
		}
		return field.hint
	case settingsFieldXiaomiBaseURL:
		settings := m.settingsDraftForInferenceStatus()
		if config.LooksLikeXiaomiTokenPlanAPIKey(settings.XiaomiAPIKey) &&
			config.LooksLikeRegularXiaomiBaseURL(settings.XiaomiBaseURL) {
			return "BLOCKED: Token Plan key detected, but this is still the regular Xiaomi API URL. " + config.XiaomiTokenPlanBaseURLHint()
		}
		if url := strings.TrimSpace(field.input.Value()); url != "" {
			return "Xiaomi requests will use " + url + ". Token Plan keys usually need the regional token-plan base URL from Xiaomi."
		}
		return "Blank uses " + config.AIBackendXiaomi.DefaultOpenAICompatibleBaseURL() + ". Token Plan keys may need a regional token-plan URL."
	case settingsFieldXiaomiAPIKey:
		settings := m.settingsDraftForInferenceStatus()
		if editHint, edited := m.settingsSensitiveAPIKeyEditHint(index); edited {
			if config.LooksLikeXiaomiTokenPlanAPIKey(settings.XiaomiAPIKey) &&
				config.LooksLikeRegularXiaomiBaseURL(settings.XiaomiBaseURL) {
				return "BLOCKED: Token Plan key detected; set Xiaomi base URL to the regional Token Plan URL. " + editHint
			}
			return "Used for Xiaomi-backed features. " + editHint
		}
		if suffix := m.settingsSensitiveAPIKeyStableSuffix(index); suffix != "" {
			if config.LooksLikeXiaomiTokenPlanAPIKey(settings.XiaomiAPIKey) &&
				config.LooksLikeRegularXiaomiBaseURL(settings.XiaomiBaseURL) {
				return "BLOCKED: Token Plan key detected; set Xiaomi base URL to the regional Token Plan URL. Stored key ends with " + suffix + "."
			}
			return "Used for Xiaomi-backed features. Stored key ends with " + suffix + "."
		}
		if settings.AIBackend == config.AIBackendXiaomi || settings.BossChatBackend == config.AIBackendXiaomi || settingsLCAgentCredentialFieldRelevant(settings, "xiaomi") {
			return field.hint + " The selected Xiaomi path still needs a saved key."
		}
		return field.hint
	case settingsFieldZaiBaseURL:
		if url := strings.TrimSpace(field.input.Value()); url != "" {
			return "Z.ai requests will use " + url + ". GLM Coding Plan subscriptions use " + config.ZaiCodingPlanBaseURL + "."
		}
		return "Blank uses " + config.AIBackendZai.DefaultOpenAICompatibleBaseURL() + ". GLM Coding Plan subscriptions use " + config.ZaiCodingPlanBaseURL + "."
	case settingsFieldZaiAPIKey:
		if hint, ok := m.settingsAPIKeyStateHint(index, "Used for Z.ai-backed features.", "."); ok {
			return hint
		}
		settings := m.settingsDraftForInferenceStatus()
		if settings.AIBackend == config.AIBackendZai || settings.BossChatBackend == config.AIBackendZai || settingsLCAgentCredentialFieldRelevant(settings, "zai") {
			return field.hint + " The selected Z.ai path still needs a saved key."
		}
		return field.hint
	case settingsFieldOpenRouterModel:
		if model := strings.TrimSpace(field.input.Value()); model != "" {
			return "Project reports and background helpers will request OpenRouter model " + model + ". Chat model fields remain separate."
		}
		return "Blank uses " + config.DefaultOpenRouterModel + " for project reports and background helpers."
	case settingsFieldDeepSeekModel:
		if model := strings.TrimSpace(field.input.Value()); model != "" {
			return "Project reports and background helpers will request DeepSeek model " + model + ". Chat model fields remain separate."
		}
		return "Blank uses " + config.DefaultDeepSeekModel + " for project reports and background helpers."
	case settingsFieldMoonshotModel:
		if model := strings.TrimSpace(field.input.Value()); model != "" {
			return "Project reports and background helpers will request Moonshot model " + model + ". Chat model fields remain separate."
		}
		return "Blank uses " + config.DefaultMoonshotModel + " for project reports and background helpers."
	case settingsFieldXiaomiModel:
		if model := strings.TrimSpace(field.input.Value()); model != "" {
			return "Project reports and background helpers will request Xiaomi MiMo model " + model + ". Chat model fields remain separate."
		}
		return "Blank uses " + config.DefaultXiaomiModel + " for project reports and background helpers."
	case settingsFieldProjectReasoning:
		if effort := strings.TrimSpace(field.input.Value()); effort != "" {
			return "Project reports and background helpers will request reasoning effort " + effort + " when the selected provider supports it."
		}
		return "Blank keeps Little Control Room's existing project-helper reasoning defaults."
	case settingsFieldBossChatBackend:
		switch config.AIBackend(strings.TrimSpace(field.input.Value())) {
		case config.AIBackendOpenAIAPI:
			return "Chat will use direct OpenAI API inference even if project analysis uses another backend."
		case config.AIBackendOpenRouter, config.AIBackendDeepSeek, config.AIBackendMoonshot, config.AIBackendXiaomi:
			return "Chat will use direct " + config.AIBackend(strings.TrimSpace(field.input.Value())).Label() + " API inference even if project analysis uses another backend."
		case config.AIBackendMLX:
			return "Chat will use the MLX OpenAI-compatible endpoint and model fields below."
		case config.AIBackendOllama:
			return "Chat will use the Ollama OpenAI-compatible endpoint and model fields below."
		case config.AIBackendDisabled:
			return "Chat will stay offline, while project analysis keeps using its own configured backend."
		case config.AIBackendUnset:
			return "Leave blank to auto-use openai_api when an OpenAI API key is saved; choose any listed API backend explicitly for Chat."
		default:
			return field.hint
		}
	case settingsFieldBossChatModel:
		if model := strings.TrimSpace(field.input.Value()); model != "" {
			return "Chat main calls will request model " + model + ". LCROOM_BOSS_MODEL still wins if set in the environment."
		}
		return "Blank uses " + settingsBossHelmDefaultLabel(m.bossModelDefaultSettings()) + ". " + brand.BossAssistantModelEnvVar + " still wins if set in the environment."
	case settingsFieldBossUtilityModel:
		if model := strings.TrimSpace(field.input.Value()); model != "" {
			return "Routine Chat utility calls will request model " + model + ". LCROOM_BOSS_MODEL still overrides all Chat model choices if set."
		}
		return "Blank uses " + settingsBossUtilityDefaultLabel(m.bossModelDefaultSettings()) + ". " + brand.BossAssistantModelEnvVar + " still overrides all Chat model choices if set."
	case settingsFieldBossChatOllamaThinking:
		if strings.EqualFold(settingsChoiceOptionValueForField(settingsFieldBossChatOllamaThinking, field.input.Value()), "true") {
			return "Default on: Ollama Chat answers request native thinking. Final content is used; returned thinking is kept out of the answer."
		}
		return "Disabled: Ollama Chat asks for final content only, which is faster and more predictable."
	case settingsFieldMLXBaseURL:
		return field.hint
	case settingsFieldMLXAPIKey:
		if hint, ok := m.settingsAPIKeyStateHint(index, "Used for the MLX backend.", ". Leave blank to use mlx."); ok {
			return hint
		}
		return field.hint
	case settingsFieldMLXModel:
		if model := strings.TrimSpace(field.input.Value()); model != "" {
			return "MLX will prefer model " + model + ". Leave blank to auto-use the first /v1/models result."
		}
		return field.hint
	case settingsFieldOllamaBaseURL:
		return field.hint
	case settingsFieldOllamaAPIKey:
		if hint, ok := m.settingsAPIKeyStateHint(index, "Used for the Ollama backend.", ". Leave blank to use ollama."); ok {
			return hint
		}
		return field.hint
	case settingsFieldOllamaModel:
		if model := strings.TrimSpace(field.input.Value()); model != "" {
			return "Ollama will prefer model " + model + ". Leave blank to auto-use the first /v1/models result."
		}
		return field.hint
	case settingsFieldLCAgentPath:
		if path := strings.TrimSpace(field.input.Value()); path != "" {
			return "LCAgent launches will use " + path + "."
		}
		return field.hint
	case settingsFieldLCAgentEnvFile:
		if path := strings.TrimSpace(field.input.Value()); path != "" {
			return "LCAgent launches will load provider credentials from " + path + "."
		}
		return field.hint
	case settingsFieldLCAgentRoutePreset:
		switch strings.ToLower(strings.TrimSpace(field.input.Value())) {
		case "single-model":
			return "Pick one main model for coding and helper work. Native vision is enabled when documented or verified; press v on Main model to check a new model. Custom Routing exposes optional secondary models."
		case "":
			return "Choose a main model and optional utility/vision fallbacks. Native vision takes precedence. One Model for Everything follows your main selection for every role."
		case "balanced":
			return "Balanced uses direct DeepSeek V4 Pro with conservative coding budgets."
		case "quality":
			return "Legacy preset: OpenAI / " + lcagentModelForRoutePreset("quality") + " with low reasoning and larger retained context."
		case "mimo-2.5-pro", "mimo", "mimo-pro", "mimo25pro", "mimo-25-pro", "xiaomi", "xiaomi-mimo":
			return "MiMo 2.5 Pro low uses direct Xiaomi MiMo-V2.5-Pro with larger retained context."
		case "mimo-2.5-pro-low":
			return "MiMo 2.5 Pro low uses direct Xiaomi MiMo-V2.5-Pro with larger retained context."
		case "mimo-2.5-pro-high":
			return "MiMo 2.5 Pro high uses direct Xiaomi MiMo-V2.5-Pro with larger retained context."
		case "mimo-2.5-pro-max":
			return "MiMo 2.5 Pro max uses direct Xiaomi MiMo-V2.5-Pro with xhigh reasoning and larger retained context."
		case "cheap-scout", "cheap", "scout":
			return "Cheap scout uses direct DeepSeek V4 Flash for bounded read-first work."
		default:
			return field.hint
		}
	case settingsFieldLCAgentProvider:
		switch strings.ToLower(strings.TrimSpace(field.input.Value())) {
		case "", "openrouter":
			return "The Main Model will use OpenRouter-compatible tool calls and model IDs such as deepseek/deepseek-v4-pro."
		case "deepseek":
			return "The Main Model will call DeepSeek directly and use direct DeepSeek model IDs."
		case "moonshot":
			return "The Main Model will call Moonshot directly and use Kimi model IDs."
		case "zai":
			return "The Main Model will call Z.ai directly and use GLM model IDs."
		case "xiaomi":
			return "The Main Model will call Xiaomi directly and use MiMo model IDs."
		case "ollama":
			return "The Main Model will call the shared local Ollama OpenAI-compatible endpoint."
		case "openai":
			return "The Main Model will call the OpenAI Responses API directly."
		default:
			return field.hint
		}
	case settingsFieldLCAgentModel:
		if model := strings.TrimSpace(field.input.Value()); model != "" {
			settings := m.settingsDraftForInferenceStatus()
			return "The Main Model will request " + settingsLCAgentProviderOptionLabel(settingsLCAgentMainProvider(settings)) + " / " + model + ". Press Enter to choose provider, model, and reasoning."
		}
		settings := m.settingsDraftForInferenceStatus()
		return "Auto uses the Main Model default: " + settingsLCAgentProviderOptionLabel(settingsLCAgentMainProvider(settings)) + " / " + settingsLCAgentMainModel(settings) + ". Press Enter to choose provider, model, and reasoning."
	case settingsFieldLCAgentReasoning:
		if effort := strings.TrimSpace(field.input.Value()); effort != "" {
			return "The Main Model will request reasoning effort " + effort + " when the selected provider supports it."
		}
		return field.hint
	case settingsFieldLCAgentUtilityProvider:
		switch settingsLCAgentUtilityProviderValue(field.input.Value()) {
		case "main":
			return "The Utility Model will use the same provider and model as the Main Model."
		case "off":
			return "Oversized search results will not use a utility model; deterministic compact search still works when requested."
		case "openrouter":
			return "The Utility Model will use OpenRouter. Leave the model blank for the OpenRouter Main Model default."
		case "deepseek":
			return "The Utility Model will use direct DeepSeek. Leave the model blank for the DeepSeek Main Model default."
		case "openai":
			return "The Utility Model will use direct OpenAI. Leave the model blank for the OpenAI Main Model default."
		case "moonshot":
			return "The Utility Model will use direct Moonshot/Kimi."
		case "zai":
			return "The Utility Model will use direct Z.ai GLM."
		case "xiaomi":
			return "The Utility Model will use direct Xiaomi MiMo."
		case "ollama":
			return "The Utility Model will use local Ollama. Pick a model here unless Same as Main already uses an Ollama model."
		default:
			return field.hint
		}
	case settingsFieldLCAgentUtilityModel:
		if model := strings.TrimSpace(field.input.Value()); model != "" {
			return "The Utility Model will request " + model + ". Press Enter to choose provider and model."
		}
		settings := m.settingsDraftForInferenceStatus()
		return "Auto uses " + settingsLCAgentUtilityDefaultLabel(settings) + ". Press Enter to choose provider and model."
	case settingsFieldLCAgentVisionProvider:
		switch settingsLCAgentVisionProviderValue(field.input.Value()) {
		case "auto":
			settings := m.settingsDraftForInferenceStatus()
			return settingsLCAgentVisionAutoLabel(settings) + ". Press v to check the Main Model."
		case "off":
			return "Image analysis is off; screenshots and image files remain paths only unless another tool inspects them."
		case "main":
			return "analyze_image will use the same provider and model as the Main Model. Press v to send a small image-input check."
		case "openrouter":
			return "analyze_image will use OpenRouter. Pick a model that supports image input; press v to check the selected route."
		case "deepseek":
			return "analyze_image will use direct DeepSeek. Pick a model that supports image input; press v to check the selected route."
		case "openai":
			return "analyze_image will use direct OpenAI. Pick a model that supports image input; press v to check the selected route."
		case "moonshot":
			return "analyze_image will use direct Moonshot/Kimi. Pick a model that supports image input; press v to check the selected route."
		case "zai":
			return "analyze_image will use direct Z.ai GLM. Pick a model that supports image input; press v to check the selected route."
		case "xiaomi":
			return "analyze_image will use direct Xiaomi MiMo. Pick a model that supports image input; press v to check the selected route."
		case "ollama":
			return "analyze_image will use local Ollama. Pick a vision-capable model; press v to check the selected route."
		default:
			return field.hint
		}
	case settingsFieldLCAgentVisionModel:
		settings := m.settingsDraftForInferenceStatus()
		if settingsLCAgentVisionProviderValue(settings.LCAgentVisionProvider) == "auto" {
			return settingsLCAgentVisionAutoLabel(settings) + ". Choose a specific provider to use a separate vision model."
		}
		if model := strings.TrimSpace(field.input.Value()); model != "" {
			return "analyze_image will request " + model + ". Press Enter to choose provider and model, or v to send a small image-input check."
		}
		return "Auto uses " + settingsLCAgentVisionDefaultLabel(settings) + ". Press v to check image input after choosing a provider."
	case settingsFieldLCAgentAuto:
		switch strings.ToLower(strings.TrimSpace(field.input.Value())) {
		case "off":
			return "Off denies file edits and non-read commands. Use it for inspect-and-explain runs."
		case "", "low":
			return "Low allows workspace file edits, read-only commands, and approved verifier commands such as tests, lint, typecheck, or build. Broader commands ask for approval."
		case "medium":
			return "Medium allows workspace-contained commands without repeated approvals. Writes outside the workspace still require admin write."
		default:
			return field.hint
		}
	case settingsFieldLCAgentAdminWrite:
		if strings.EqualFold(strings.TrimSpace(field.input.Value()), "true") {
			return "LCAgent will pass --admin-write, allowing write tools to edit absolute paths outside the workspace when a task explicitly needs that."
		}
		return "Default false: absolute writes outside the workspace are denied; absolute project paths that resolve inside the workspace still work."
	case settingsFieldLCAgentToolProfile:
		switch strings.ToLower(strings.TrimSpace(field.input.Value())) {
		case "", "balanced":
			return "Balanced is the conservative default read budget for early experimental runs."
		case "generous":
			return "Generous allows more file-reading context and works best with larger-context providers."
		default:
			return field.hint
		}
	case settingsFieldLCAgentContextProfile:
		switch strings.ToLower(strings.TrimSpace(field.input.Value())) {
		case "", "balanced":
			return "Balanced uses model-aware packing when the selected model window is known, with conservative fallback budgets."
		case "large":
			return "Large retains more packed transcript detail; known large-window models still cap live context around their useful range."
		default:
			return field.hint
		}
	case settingsFieldLCAgentRequestTimeout:
		if value := strings.TrimSpace(field.input.Value()); value != "" {
			return "LCAgent provider requests will wait up to " + value + " before timing out."
		}
		return field.hint
	case settingsFieldLCAgentWebSearchBackend:
		switch strings.ToLower(strings.TrimSpace(field.input.Value())) {
		case "exa":
			return "LCAgent will expose web_search using Exa when an Exa API key is saved."
		case "google":
			return "LCAgent will expose web_search using Google Programmable Search when the key and search engine ID are saved."
		case "searxng":
			return "LCAgent will expose web_search using the configured SearXNG base URL."
		case "browser":
			return "LCAgent will expose web_search using managed browser automation as a no-API-key fallback."
		case "", "off":
			return "LCAgent web_search will be unavailable, and new sessions will show a setup warning."
		default:
			return field.hint
		}
	case settingsFieldLCAgentWebSearchAPIKey:
		if hint, ok := m.settingsAPIKeyStateHint(index, "Used for Exa or Google backed LCAgent web_search.", "."); ok {
			return hint
		}
		return field.hint
	case settingsFieldLCAgentWebSearchEngineID:
		if value := strings.TrimSpace(field.input.Value()); value != "" {
			return "Google-backed LCAgent web_search will use search engine " + value + "."
		}
		return field.hint
	case settingsFieldLCAgentWebSearchURL:
		if value := strings.TrimSpace(field.input.Value()); value != "" {
			return "SearXNG-backed LCAgent web_search will use " + value + "."
		}
		return field.hint
	case settingsFieldPrivacyPatterns:
		hint := field.hint
		if m.settingsRevealPrivacy {
			hint += " (revealed - press ctrl+r to hide)"
		} else {
			hint += " (hidden - press ctrl+r to reveal)"
		}
		return hint
	case settingsFieldBrowserAutomation:
		playwrightPolicy, err := parseSettingsBrowserAutomation(field.input.Value(), m.currentSettingsBaseline().PlaywrightPolicy)
		if err != nil {
			return field.hint
		}
		switch normalizeSettingsChoice(field.input.Value()) {
		case "", settingsBrowserAutomationClassic, "compatibility", string(browserctl.ManagementModeLegacy):
			return "Classic browser behavior keeps each provider in charge of Playwright. Use this when you want the familiar fallback path or need to get out of Little Control Room's managed flow quickly."
		case settingsBrowserAutomationOnlyWhenNeeded, "automatic":
			return "Only when needed is the target low-friction path for newly opened embedded sessions: background browsing by default, with a visible browser handoff only when a login or manual step needs you. Current raw policy: " + playwrightPolicy.Summary()
		case settingsBrowserAutomationAlwaysShow:
			return "Always show keeps browser windows visible from the start for newly opened embedded sessions, so you can follow the whole flow in real time. Current raw policy: " + playwrightPolicy.Summary()
		case settingsBrowserAutomationCustom, "observe", "advanced", "custom", "current":
			return "Use config file as-is preserves the raw Playwright policy already stored in config.toml. Use this when you want to keep a custom provider/browser/login combination while the simplified UI stays out of the way."
		default:
			return field.hint
		}
	default:
		return field.hint
	}
}

func maskedOpenAIKeySuffix(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	if len(runes) > 5 {
		runes = runes[len(runes)-5:]
	}
	return "..." + string(runes)
}

func formatSettingsDuration(d time.Duration) string {
	switch {
	case d == 0:
		return "0s"
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d%time.Second == 0:
		return fmt.Sprintf("%ds", int(d/time.Second))
	default:
		return d.String()
	}
}
