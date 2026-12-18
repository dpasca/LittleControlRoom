package tui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"lcroom/internal/codexcli"
)

// Resolve the saved mode before starting background sessions or restoring turns.
func ChooseCodexReview(ctx context.Context) (codexcli.Preset, error) {
	model, err := tea.NewProgram(codexReviewPrompt{}, tea.WithContext(ctx), tea.WithAltScreen()).Run()
	if err != nil {
		return "", err
	}
	return model.(codexReviewPrompt).choice, nil
}

type codexReviewPrompt struct {
	width, height int
	choice        codexcli.Preset
}

func (m codexReviewPrompt) Init() tea.Cmd { return nil }

func (m codexReviewPrompt) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = v.Width, v.Height
	case tea.KeyMsg:
		if v.Paste || m.choice != "" {
			return m, nil
		}
		switch v.String() {
		case "a":
			m.choice = codexcli.PresetApproveForMe
		case "Y":
			m.choice = codexcli.PresetYolo
		case "ctrl+c":
			return m, tea.Quit
		default:
			return m, nil
		}
		return m, tea.Quit
	}
	return m, nil
}

func (m codexReviewPrompt) View() string {
	accent := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("42"))
	warning := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("214"))
	body := warning.Render("Codex is set to YOLO") + "\n\n" +
		"YOLO skips approvals and gives Codex unrestricted file access.\n\n" +
		"The new default limits writes to the workspace and lets Codex automatically review requests for more access.\n\n" +
		accent.Render("a  Switch to Approve for me (recommended)") + "\n" +
		warning.Render("Y  Keep YOLO (shift+y)") + "\n\n" +
		"LCR remembers your choice. Change it later in Settings.\nctrl+c quits without saving."
	if m.height < 18 || m.width < 64 {
		body = warning.Render("Codex YOLO skips approvals.") + "\n" +
			accent.Render("a  Switch to Approve for me") + "\n" +
			"   Recommended, automatic review\nY  Keep YOLO (shift+y)\nctrl+c quits without saving."
		if m.height < 10 || m.width < 42 {
			return body
		}
	}
	panel := lipgloss.NewStyle().Width(min(62, max(10, m.width-6))).Padding(1, 2).Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("214")).Render(body)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, panel)
}
