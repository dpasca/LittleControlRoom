package tui

import (
	"fmt"

	"lcroom/internal/codexapp"
	"lcroom/internal/service"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type codexCleanupFocus int

const (
	cleanupFocusTable codexCleanupFocus = iota
	cleanupFocusStorage
	cleanupFocusCategory
	cleanupFocusAge
	cleanupFocusSort
	cleanupFocusAll
	cleanupFocusCancel
	cleanupFocusRefresh
	cleanupFocusReview
	cleanupFocusProvider
	cleanupFocusRetainedView
	cleanupFocusCustomize
	cleanupFocusNewest
)

const codexCleanupAllEligible service.CodexCleanupCategory = "all-eligible"

var codexCleanupDays = []int{7, 14, 30, 90}
var codexCleanupOverviewCategories = [...]service.CodexCleanupCategory{
	codexCleanupAllEligible, service.CodexCleanupOrphaned, service.CodexCleanupStale, service.CodexCleanupMissing,
}

func codexCleanupAccent(_ *codexCleanupDialogState) lipgloss.Color {
	return lipgloss.Color("75")
}

func codexCleanupControl(label string, focused, enabled, danger bool) string {
	style := lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	if !enabled {
		style = detailMutedStyle
	} else if focused {
		color := codexCleanupAccent(nil)
		if danger {
			color = lipgloss.Color("203")
		}
		style = style.Bold(true).Foreground(lipgloss.Color("232")).Background(color)
	}
	marker := " "
	if focused && enabled {
		marker = "›"
	}
	return style.Render(marker + "[ " + label + " ]")
}

func (d *codexCleanupDialogState) days() int {
	return max(7, d.InactiveDays)
}

func (d *codexCleanupDialogState) focusOrder() []codexCleanupFocus {
	if d.ShowRetained {
		if d.hasOverview() {
			return []codexCleanupFocus{cleanupFocusTable, cleanupFocusRetainedView, cleanupFocusCancel}
		}
		return []codexCleanupFocus{cleanupFocusTable, cleanupFocusCancel}
	}
	if d.ErrorMessage != "" {
		return []codexCleanupFocus{cleanupFocusProvider, cleanupFocusRefresh, cleanupFocusCancel}
	}
	if d.cleanupLanding() {
		order := []codexCleanupFocus{}
		if len(d.Audit.Groups) > 0 {
			order = append(order, cleanupFocusReview)
		}
		return append(order, cleanupFocusCustomize, cleanupFocusStorage, cleanupFocusRefresh, cleanupFocusCancel)
	}
	order := []codexCleanupFocus{cleanupFocusStorage, cleanupFocusProvider, cleanupFocusCategory}
	if d.canChangeStalePolicy() {
		order = append(order, cleanupFocusAge)
		if d.hasOverview() {
			order = append(order, cleanupFocusNewest)
		}
	}
	if len(d.Audit.Groups) > 0 {
		order = append(order, cleanupFocusAll)
	}
	order = append(order, cleanupFocusSort)
	if len(d.Audit.Groups) > 0 {
		order = append(order, cleanupFocusTable)
	}
	order = append(order, cleanupFocusCancel, cleanupFocusRefresh)
	if len(selectedCodexCleanupGroups(d)) > 0 {
		order = append(order, cleanupFocusReview)
	}
	return order
}

func (d *codexCleanupDialogState) moveFocus(back bool) {
	order := d.focusOrder()
	index := 0
	for i, focus := range order {
		if focus == d.Focus {
			index = i
			break
		}
	}
	step := 1
	if back {
		step = len(order) - 1
	}
	d.Focus = order[(index+step)%len(order)]
}

func (d *codexCleanupDialogState) options() []string {
	switch d.Focus {
	case cleanupFocusProvider:
		return []string{"Codex", "Claude Code"}
	case cleanupFocusCategory:
		if d.hasOverview() {
			options := make([]string, 0, len(codexCleanupOverviewCategories))
			for _, category := range codexCleanupOverviewCategories {
				bytes := d.Overview.Audits[category].RecoverableBytes
				if category == codexCleanupAllEligible {
					bytes = d.overviewBytes()
				}
				options = append(options, fmt.Sprintf("%s · %s", codexCleanupCategoryLabel(category), formatCodexCleanupBytes(bytes)))
			}
			return options
		}
		return []string{"Orphaned worktrees", "Stale sessions"}
	case cleanupFocusAge:
		return []string{"7 days", "14 days", "30 days", "90 days"}
	case cleanupFocusSort:
		return []string{"Largest first", "Oldest first", "Name"}
	}
	return nil
}

func (d *codexCleanupDialogState) openDropdown() {
	d.Dropdown = true
	d.OptionIndex = 0
	switch d.Focus {
	case cleanupFocusProvider:
		if d.Provider.Normalized() == codexapp.ProviderClaudeCode {
			d.OptionIndex = 1
		}
	case cleanupFocusCategory:
		if d.hasOverview() {
			for i, category := range codexCleanupOverviewCategories {
				if category == d.Category {
					d.OptionIndex = i
					break
				}
			}
		} else if d.Category == service.CodexCleanupStale {
			d.OptionIndex = 1
		}
	case cleanupFocusAge:
		for i, days := range codexCleanupDays {
			if days == d.days() {
				d.OptionIndex = i
			}
		}
	case cleanupFocusSort:
		d.OptionIndex = d.SortMode
	}
}

func (m Model) refreshCodexCleanup() (tea.Model, tea.Cmd) {
	d := m.codexCleanup
	d.Loading = true
	d.ShowRetained = false
	d.ErrorMessage = ""
	d.Chosen = make(map[string]bool)
	m.status = "Auditing " + d.Provider.Label() + " storage…"
	return m, m.loadCodexCleanupAuditCmd()
}

func (m Model) updateCodexCleanupForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := m.codexCleanup
	key := msg.String()
	if d.Dropdown {
		switch key {
		case "esc":
			d.Dropdown = false
		case "tab", "shift+tab":
			d.Dropdown = false
			d.moveFocus(key == "shift+tab")
		case "up", "k":
			d.OptionIndex = max(0, d.OptionIndex-1)
		case "down", "j":
			d.OptionIndex = min(len(d.options())-1, d.OptionIndex+1)
		case "enter", " ":
			d.Dropdown = false
			switch d.Focus {
			case cleanupFocusProvider:
				provider := codexapp.ProviderCodex
				if d.OptionIndex == 1 {
					provider = codexapp.ProviderClaudeCode
				}
				if provider != d.Provider.Normalized() {
					hadOverview := d.hasOverview()
					d.Provider = provider
					if provider == codexapp.ProviderCodex {
						d.Category = codexCleanupAllEligible
					} else if hadOverview || d.Category == codexCleanupAllEligible || d.Category == service.CodexCleanupMissing {
						d.Category = service.CodexCleanupOrphaned
					}
					d.Customizing = false
					d.IncludeNewest = false
					d.Overview = service.CodexCleanupOverview{}
					return m.refreshCodexCleanup()
				}
			case cleanupFocusCategory:
				if d.hasOverview() {
					d.selectOverviewCategory(codexCleanupOverviewCategories[d.OptionIndex])
					break
				}
				category := service.CodexCleanupOrphaned
				if d.OptionIndex == 1 {
					category = service.CodexCleanupStale
				}
				if category != d.Category {
					d.Category = category
					return m.refreshCodexCleanup()
				}
			case cleanupFocusAge:
				days := codexCleanupDays[d.OptionIndex]
				if days != d.days() {
					d.InactiveDays = days
					return m.refreshCodexCleanup()
				}
			case cleanupFocusSort:
				d.SortMode = d.OptionIndex
				sortCodexCleanupGroups(d)
			}
		}
		return m, nil
	}
	if key == "tab" || key == "shift+tab" {
		d.moveFocus(key == "shift+tab")
		return m, nil
	}
	if key == "esc" {
		if d.ShowRetained {
			d.ShowRetained = false
			d.Focus = cleanupFocusStorage
		} else if d.Customizing && d.hasOverview() {
			d.showCleanupLanding()
		} else {
			m.codexCleanup = nil
			m.status = d.Provider.Label() + " cleanup closed; no sessions were deleted"
		}
		return m, nil
	}
	if key == "enter" || key == " " || (key == "down" && len(d.options()) > 0) {
		if d.ShowRetained {
			switch d.Focus {
			case cleanupFocusCancel:
				d.ShowRetained = false
				d.Focus = cleanupFocusStorage
			case cleanupFocusRetainedView:
				d.RetainedByFolder = !d.RetainedByFolder
				d.RetainedIndex = 0
				d.Focus = cleanupFocusTable
			}
			return m, nil
		}
		switch d.Focus {
		case cleanupFocusProvider, cleanupFocusCategory, cleanupFocusAge, cleanupFocusSort:
			d.openDropdown()
		case cleanupFocusCustomize:
			d.Customizing = true
			d.Focus = cleanupFocusCategory
		case cleanupFocusNewest:
			d.IncludeNewest = !d.IncludeNewest
			return m.refreshCodexCleanup()
		case cleanupFocusStorage:
			d.ShowRetained = true
			d.Focus = cleanupFocusTable
		case cleanupFocusCancel:
			if d.Customizing && d.hasOverview() {
				d.showCleanupLanding()
			} else {
				m.codexCleanup = nil
				m.status = d.Provider.Label() + " cleanup closed; no sessions were deleted"
			}
		case cleanupFocusRefresh:
			return m.refreshCodexCleanup()
		case cleanupFocusAll:
			m.toggleCodexCleanupAll()
		case cleanupFocusReview:
			m.reviewCodexCleanup()
		case cleanupFocusTable:
			if key == "enter" {
				m.reviewCodexCleanup()
			} else if len(d.Audit.Groups) > 0 {
				if d.Chosen == nil {
					d.Chosen = make(map[string]bool)
				}
				path := d.Audit.Groups[min(d.Selected, len(d.Audit.Groups)-1)].WorktreePath
				d.Chosen[path] = !d.Chosen[path]
			}
		}
		return m, nil
	}
	if d.Focus != cleanupFocusTable {
		return m, nil
	}
	index, total := &d.Selected, len(d.Audit.Groups)
	if d.ShowRetained {
		index, total = &d.RetainedIndex, len(d.retainedGroups())
	}
	switch key {
	case "up", "k":
		*index = max(0, *index-1)
	case "down", "j":
		*index = min(max(0, total-1), *index+1)
	case "pgup", "ctrl+u":
		*index = max(0, *index-5)
	case "pgdown", "ctrl+d":
		*index = min(max(0, total-1), *index+5)
	case "home", "g":
		*index = 0
	case "end", "G":
		*index = max(0, total-1)
	case "a", "A":
		if !d.ShowRetained {
			m.toggleCodexCleanupAll()
		}
	}
	return m, nil
}

func (m *Model) toggleCodexCleanupAll() {
	d := m.codexCleanup
	if allCodexCleanupGroupsSelected(d) {
		d.Chosen = make(map[string]bool)
		m.status = "Cleared all " + d.Provider.Label() + " cleanup selections"
		return
	}
	d.Chosen = make(map[string]bool, len(d.Audit.Groups))
	for _, group := range d.Audit.Groups {
		d.Chosen[group.WorktreePath] = true
	}
}

func (m *Model) reviewCodexCleanup() {
	d := m.codexCleanup
	groups := reviewedCodexCleanupGroups(d)
	if len(groups) == 0 {
		m.status = "Select one or more project rows with Space; nothing was deleted"
		return
	}
	d.Confirming = true
	d.ReviewDelete = false
	m.status = fmt.Sprintf("Review %d selected project groups before permanent deletion", len(groups))
}

func (d *codexCleanupDialogState) hasOverview() bool {
	return len(d.Overview.Audits) > 0
}

func (d *codexCleanupDialogState) cleanupLanding() bool {
	return d.hasOverview() && !d.Customizing
}

func (d *codexCleanupDialogState) canChangeStalePolicy() bool {
	return d.Category == service.CodexCleanupStale || (d.hasOverview() && d.Category == codexCleanupAllEligible)
}

func (d *codexCleanupDialogState) focusCleanupLanding() {
	d.Focus = cleanupFocusReview
	if len(d.Audit.Groups) == 0 {
		d.Focus = cleanupFocusStorage
	}
}

func (d *codexCleanupDialogState) showCleanupLanding() {
	d.Customizing = false
	d.selectOverviewCategory(codexCleanupAllEligible)
	d.focusCleanupLanding()
}

func codexCleanupCategoryLabel(category service.CodexCleanupCategory) string {
	if category == codexCleanupAllEligible {
		return "All eligible"
	}
	return category.Label()
}

func (d *codexCleanupDialogState) selectOverviewCategory(category service.CodexCleanupCategory) {
	if d.Category == category {
		return
	}
	audit := codexCleanupAuditForCategory(d.Overview, category)
	audit.Groups = append([]service.CodexCleanupWorktreeGroup(nil), audit.Groups...)
	d.Audit = audit
	d.Category = category
	d.Selected = 0
	d.Chosen = make(map[string]bool)
	sortCodexCleanupGroups(d)
}

func codexCleanupAuditForCategory(overview service.CodexCleanupOverview, category service.CodexCleanupCategory) service.CodexCleanupAudit {
	audit := overview.Audits[category]
	audit.Retained = overview.Retained
	if category != codexCleanupAllEligible {
		return audit
	}
	audit.Category = category
	// All modes partition the storage snapshot by working directory.
	for _, mode := range codexCleanupOverviewCategories[1:] {
		part, ok := overview.Audits[mode]
		if !ok {
			continue
		}
		audit.Storage = part.Storage
		audit.Groups = append(audit.Groups, part.Groups...)
	}
	audit.RecoverableBytes, audit.EligibleRootThreads, audit.EligibleDescendants = codexCleanupGroupTotals(audit.Groups)
	return audit
}
