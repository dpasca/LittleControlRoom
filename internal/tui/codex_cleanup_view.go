package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"lcroom/internal/codexapp"
	"lcroom/internal/service"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Render and hit testing share a layout made only from the cached audit.
type codexCleanupHit struct {
	x, y, width int
	focus       codexCleanupFocus
	row         int // -1 for a control, otherwise a table row or dropdown option.
}

type codexCleanupView struct {
	lines []string
	hits  []codexCleanupHit
}

func (v codexCleanupView) text() string         { return strings.Join(v.lines, "\n") }
func (v *codexCleanupView) add(lines ...string) { v.lines = append(v.lines, lines...) }
func (v *codexCleanupView) control(label string, focus codexCleanupFocus, d *codexCleanupDialogState, enabled bool) string {
	focused := d.Focus == focus && !d.Loading
	text := codexCleanupControl(label, focused, enabled && !d.Loading, false)
	if d.cleanupLanding() && focus == cleanupFocusReview && enabled && focused {
		text = commitActionKeyStyle.Padding(0).Render("›[ " + label + " ]")
	}
	if enabled && !d.Loading {
		v.hits = append(v.hits, codexCleanupHit{x: lipgloss.Width(v.lines[len(v.lines)-1]), y: len(v.lines) - 1, width: lipgloss.Width(text), focus: focus, row: -1})
	}
	v.lines[len(v.lines)-1] += text
	return text
}
func (v *codexCleanupView) appendText(text string) { v.lines[len(v.lines)-1] += text }

func cleanupStrong(text string) string {
	return lipgloss.NewStyle().Bold(true).Foreground(codexCleanupAccent(nil)).Render(text)
}

func padRight(text string, width int) string {
	return text + strings.Repeat(" ", max(0, width-lipgloss.Width(text)))
}

func cleanupCellText(text string, width int) string {
	text = ansi.Strip(text)
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
	return ansi.Truncate(text, max(0, width), "…")
}

func buildCodexCleanupView(d *codexCleanupDialogState, width, bodyH, spinnerFrame int, now time.Time) codexCleanupView {
	if d.Confirming {
		return buildCodexCleanupReview(d, width, bodyH)
	}
	if d.ShowRetained && !d.Loading && d.ErrorMessage == "" {
		return buildCodexCleanupStorage(d, width, bodyH)
	}
	if d.cleanupLanding() && !d.Loading && d.ErrorMessage == "" {
		return buildCodexCleanupLanding(d, width)
	}
	v := codexCleanupView{}
	compact := bodyH < 30
	gap := func() {
		if !compact {
			v.add("")
		}
	}
	v.add(commandPaletteTitleStyle.Render("Clean up " + d.Provider.Label() + " storage"))
	gap()
	overview := d.hasOverview() && !d.Loading && d.ErrorMessage == ""
	used := formatCodexCleanupBytes(d.Audit.Storage.TotalBytes) + " total"
	if overview {
		used = formatCodexCleanupBytes(d.overviewBytes()) + " reclaimable"
	}
	if d.Audit.Storage.Partial {
		used += " · partial inventory"
	}
	if d.Loading {
		used = "Measuring storage…"
	}
	v.add(cleanupStrong(used))
	storageLabel := "Storage breakdown ›"
	space := max(1, width-lipgloss.Width(v.lines[len(v.lines)-1])-len(storageLabel)-6)
	v.appendText(strings.Repeat(" ", space))
	v.control(storageLabel, cleanupFocusStorage, d, d.ErrorMessage == "")
	if !d.Loading && d.ErrorMessage == "" && !(compact && d.Dropdown) {
		if overview {
			v.add(detailMutedStyle.Render(fmt.Sprintf("%s total · %s outside cleanup",
				formatCodexCleanupBytes(d.Audit.Storage.TotalBytes),
				formatCodexCleanupBytes(d.Audit.Storage.TotalBytes-d.overviewBytes()))))
		} else {
			v.add(detailMutedStyle.Render(fmt.Sprintf("%s eligible · %s retained (%s non-session)",
				formatCodexCleanupBytes(d.Audit.RecoverableBytes),
				formatCodexCleanupBytes(d.Audit.Storage.TotalBytes-d.Audit.RecoverableBytes),
				formatCodexCleanupBytes(d.Audit.Storage.TotalBytes-d.Audit.Storage.SessionBytes))))
		}
	}
	gap()
	v.add("Provider ")
	v.control(d.Provider.Label()+" ▾", cleanupFocusProvider, d, true)
	if d.Dropdown && d.Focus == cleanupFocusProvider {
		v.menu(d, width)
	}
	if overview && !(d.Dropdown && d.Focus == cleanupFocusProvider) {
		v.appendText("   View ")
	} else {
		v.add("Clean up ")
	}
	v.control(codexCleanupCategoryLabel(d.Category)+" ▾", cleanupFocusCategory, d, d.ErrorMessage == "")
	if d.canChangeStalePolicy() && (!overview || !compact || !d.Dropdown || d.Focus == cleanupFocusAge) {
		ageText := fmt.Sprintf("%d days ▾", d.days())
		if lipgloss.Width(v.lines[len(v.lines)-1])+len(ageText)+21 > width {
			v.add("Inactive for ")
		} else {
			v.appendText("   Inactive for ")
		}
		v.control(ageText, cleanupFocusAge, d, d.ErrorMessage == "")
		if overview && !(compact && d.Dropdown) {
			keep := "Include old newest · off"
			if d.IncludeNewest {
				keep = "Include old newest · on"
			}
			if lipgloss.Width(v.lines[len(v.lines)-1])+len(keep)+6 > width {
				v.add("")
			} else {
				v.appendText("   ")
			}
			v.control(keep, cleanupFocusNewest, d, true)
		}
	}
	if d.Dropdown && d.Focus != cleanupFocusSort && d.Focus != cleanupFocusProvider {
		v.menu(d, width)
	}
	gap()
	if d.Loading {
		v.add(detailMutedStyle.Render("Read-only audit · checking activity, pins and session trees."), "",
			cleanupStrong(spinnerFrames[spinnerFrame%len(spinnerFrames)]+" Scanning… no sessions are being deleted."), "",
			detailMutedStyle.Render("Esc cancel scan"))
		return v
	}
	if d.ErrorMessage != "" {
		v.add(detailDangerStyle.Render("Could not audit " + d.Provider.Label() + " storage"))
		v.add(renderWrappedDialogTextLines(detailMutedStyle, width, d.ErrorMessage)...)
		v.addLCRStorageUsage(d.LCRStorage, width, false)
		v.add("")
		v.control("Retry audit", cleanupFocusRefresh, d, true)
		v.appendText("  ")
		v.control("Cancel", cleanupFocusCancel, d, true)
		return v
	}
	description := "Safest cleanup: conversations from LCR-deleted worktrees, missing and inactive for 7+ days."
	protection := "Pinned, loaded and uncertain trees are kept. Project files are never removed."
	if d.Category == service.CodexCleanupStale {
		description = fmt.Sprintf("Existing projects · no session activity in the past %d days.", d.days())
		protection = "Newest per folder, pinned, loaded and uncertain trees are kept. Project files stay untouched."
	}
	if compact {
		description = "LCR-deleted worktrees · missing and inactive for 7+ days."
		protection = "Pinned, loaded and uncertain trees are kept."
		if d.Category == service.CodexCleanupStale {
			description = fmt.Sprintf("Existing projects · inactive for %d+ days.", d.days())
			protection = "Newest per folder, pinned, loaded & uncertain trees are kept."
		}
	}
	if d.Category == service.CodexCleanupMissing {
		description = fmt.Sprintf("Unrecorded local folders · sessions inactive for %d+ days.", service.CodexCleanupMissingDays)
		protection = "Pinned, loaded and unverified trees are kept."
	}
	if d.Category == codexCleanupAllEligible {
		description = fmt.Sprintf("%s eligible across all filters.", formatCodexCleanupBytes(d.Audit.RecoverableBytes))
	}
	if !(overview && compact && d.Dropdown) {
		v.add(renderWrappedDialogTextLines(detailMutedStyle, width, description)...)
		if !(overview && compact) {
			v.add(renderWrappedDialogTextLines(detailMutedStyle, width, protection)...)
		}
	}
	gap()
	v.add("")
	v.control(codexCleanupSelectAllLabel(d), cleanupFocusAll, d, len(d.Audit.Groups) > 0)
	v.appendText("   Sort: ")
	v.control(codexCleanupSortLabel(d.SortMode)+" ▾", cleanupFocusSort, d, true)
	if d.Dropdown && d.Focus == cleanupFocusSort {
		v.menu(d, width)
	}
	gap()
	nameW := max(6, width-32)
	v.add(detailMutedStyle.Render(fmt.Sprintf("    %-*s  %6s  %6s  %10s", nameW, "PROJECT / FOLDER", "REMOVE", "KEEP", "FREE UP")))
	// Reserve a fixed footer so navigation and the primary action never scroll away.
	available := max(1, bodyH-4-len(v.lines)-8)
	groups := d.Audit.Groups
	start, end := cleanupVisibleRange(d.Selected, len(groups), available)
	for i := start; i < end; i++ {
		g := groups[i]
		mark := "[ ]"
		if d.Chosen[g.WorktreePath] {
			mark = "[x]"
		}
		name := firstNonEmptyString(g.WorktreeName, filepath.Base(g.WorktreePath))
		remove, keep := cleanupSessionCounts(g)
		style := commandPaletteRowStyle
		cursor := " "
		if i == d.Selected && d.Focus == cleanupFocusTable && !d.Dropdown {
			style = lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Background(lipgloss.Color("24"))
			cursor = "›"
		}
		row := style.Render(cursor+mark+" "+padRight(cleanupCellText(name, nameW-1), nameW-1)+fmt.Sprintf("  %6d  %6d  ", remove, keep)) +
			style.Bold(true).Foreground(codexCleanupAccent(d)).Render(fmt.Sprintf("%10s", formatCodexCleanupBytes(g.RecoverableBytes)))
		v.hits = append(v.hits, codexCleanupHit{x: 0, y: len(v.lines), width: width, focus: cleanupFocusTable, row: i})
		v.add(row)
	}
	if len(groups) == 0 {
		v.add(detailMutedStyle.Render("No eligible sessions for this cleanup."))
		v.add(cleanupCellText(cleanupExclusionSummary(d.Audit.Excluded), width))
	} else {
		v.add(detailMutedStyle.Render(fmt.Sprintf("Projects %d–%d of %d · counts include spawned sessions", start+1, end, len(groups))))
		g := groups[min(d.Selected, len(groups)-1)]
		remove, keep := cleanupSessionCounts(g)
		v.add(detailMutedStyle.Render(cleanupCellText(g.WorktreePath, width)))
		v.add(detailMutedStyle.Render(fmt.Sprintf("Remove %d of %d · keep %d · last activity %s", remove, max(g.TotalThreadCount, remove), keep, formatCleanupAge(now, g.LastActivity))))
	}
	selected := selectedCodexCleanupGroups(d)
	bytes, roots, children := codexCleanupGroupTotals(selected)
	summary := "Nothing selected · choose project rows to clean up"
	if len(selected) > 0 {
		summary = fmt.Sprintf("%d project%s selected · %d sessions · %s to free up", len(selected), pluralSuffix(len(selected)), roots+children, formatCodexCleanupBytes(bytes))
	}
	v.add("", cleanupStrong(summary), "")
	cancel := "Cancel"
	if overview {
		cancel = "Back"
	}
	v.control(cancel, cleanupFocusCancel, d, true)
	v.appendText("  ")
	v.control("Rescan", cleanupFocusRefresh, d, true)
	v.appendText(strings.Repeat(" ", max(1, width-lipgloss.Width(v.lines[len(v.lines)-1])-25)))
	v.control("Review cleanup →", cleanupFocusReview, d, len(selected) > 0)
	hint := "Tab focus · ↑↓ move · Space select · Enter activate · Esc back"
	if d.Dropdown {
		hint = "↑↓ choose option · Enter apply · Esc cancel"
	}
	v.add(detailMutedStyle.Render(hint))
	return v
}

func buildCodexCleanupLanding(d *codexCleanupDialogState, width int) codexCleanupView {
	v := codexCleanupView{}
	bytes, roots, children := d.Audit.RecoverableBytes, d.Audit.EligibleRootThreads, d.Audit.EligibleDescendants
	v.add(commandPaletteTitleStyle.Render("Clean up Codex storage"), "")
	if len(d.Audit.Groups) == 0 {
		v.add(cleanupStrong("No orphaned sessions ready for cleanup"))
	} else {
		v.add(cleanupStrong(fmt.Sprintf("%s ready to reclaim", formatCodexCleanupBytes(bytes))))
		v.add(detailMutedStyle.Render(fmt.Sprintf("%d session%s across %d folder%s",
			roots+children, pluralSuffix(roots+children), len(d.Audit.Groups), pluralSuffix(len(d.Audit.Groups)))))
	}
	v.add(renderWrappedDialogTextLines(detailMutedStyle, width, "Only conversations from worktrees LCR recorded as removed at least 7 days ago. Existing worktrees are excluded.")...)
	usage := fmt.Sprintf("%s measured in Codex · %s kept", formatCodexCleanupBytes(d.Audit.Storage.TotalBytes),
		formatCodexCleanupBytes(d.Audit.Storage.TotalBytes-bytes))
	v.add(detailMutedStyle.Render(usage))
	if d.Audit.Storage.Partial {
		v.add(detailWarningStyle.Render("Partial inventory"))
	}
	v.addLCRStorageUsage(d.LCRStorage, width, false)
	v.add("")
	v.control(fmt.Sprintf("Review %s ›", formatCodexCleanupBytes(bytes)), cleanupFocusReview, d, len(d.Audit.Groups) > 0)
	v.appendText("  ")
	v.control("Customize", cleanupFocusCustomize, d, true)
	if lipgloss.Width(v.lines[len(v.lines)-1])+25 > width {
		v.add("")
	} else {
		v.appendText("  ")
	}
	v.control("Storage breakdown ›", cleanupFocusStorage, d, true)
	v.add("")
	v.control("Rescan", cleanupFocusRefresh, d, true)
	v.appendText("  ")
	v.control("Close", cleanupFocusCancel, d, true)
	v.add(detailMutedStyle.Render("Tab focus · Enter activate · Esc close"))
	return v
}

func (v *codexCleanupView) addLCRStorageUsage(storage *service.LCRStorageUsage, width int, details bool) {
	if storage == nil {
		return
	}
	if !storage.Available {
		v.add(detailWarningStyle.Render("LCR data directory could not be measured"))
		return
	}
	total := formatCodexCleanupBytes(storage.TotalBytes)
	if storage.Partial {
		total = "at least " + total
	}
	line := fmt.Sprintf("LCR data · %s · %s diagnostics", total, formatCodexCleanupBytes(storage.DiagnosticsBytes))
	v.add(detailMutedStyle.Render(cleanupCellText(line, width)))
	if details {
		line = fmt.Sprintf("Workspaces %s · Recovery %s · Stall captures expire after %d days",
			formatCodexCleanupBytes(storage.WorkspaceBytes), formatCodexCleanupBytes(storage.RecoveryBytes), service.LCRStallCaptureDays)
		v.add(renderWrappedDialogTextLines(detailMutedStyle, width, line)...)
	}
}

func (v *codexCleanupView) menu(d *codexCleanupDialogState, width int) {
	menuW, left := 18, 0
	for _, option := range d.options() {
		menuW = max(menuW, lipgloss.Width(option)+5)
	}
	menuW = min(width, menuW)
	for _, hit := range v.hits {
		if hit.focus == d.Focus && hit.row == -1 {
			left = min(hit.x, width-menuW)
		}
	}
	for i, option := range d.options() {
		label := "   " + option
		style := lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Background(lipgloss.Color("236"))
		if i == d.OptionIndex {
			label = " › " + option
			style = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("232")).Background(codexCleanupAccent(d))
		}
		v.hits = append(v.hits, codexCleanupHit{x: left, y: len(v.lines), width: menuW, focus: d.Focus, row: i})
		v.add(strings.Repeat(" ", left) + style.Render(padRight(label, menuW)))
	}
}

func cleanupVisibleRange(selected, total, visible int) (int, int) {
	visible = max(1, visible)
	start := max(0, min(selected-visible/2, total-visible))
	return start, min(total, start+visible)
}

func cleanupSessionCounts(g service.CodexCleanupWorktreeGroup) (int, int) {
	remove := g.RootThreadCount + g.DescendantCount
	return remove, max(0, g.TotalThreadCount-remove)
}

func buildCodexCleanupReview(d *codexCleanupDialogState, width, bodyH int) codexCleanupView {
	groups := reviewedCodexCleanupGroups(d)
	bytes, roots, children := codexCleanupGroupTotals(groups)
	keep := 0
	minimumDays, missingDays := 0, 0
	var newestActivity time.Time
	for _, g := range groups {
		_, n := cleanupSessionCounts(g)
		keep += n
		if g.InactiveDays > 0 && (minimumDays == 0 || g.InactiveDays < minimumDays) {
			minimumDays = g.InactiveDays
		}
		if g.Category == service.CodexCleanupMissing {
			missingDays = g.InactiveDays
		}
		if g.LastActivity.After(newestActivity) {
			newestActivity = g.LastActivity
		}
	}
	v := codexCleanupView{}
	v.add(commandPaletteTitleStyle.Render("Review cleanup"), "", detailDangerStyle.Render("Permanent deletion · this cannot be undone"), "")
	policy := d.Provider.Label() + " · " + codexCleanupCategoryLabel(d.Category)
	if d.Provider.Normalized() == codexapp.ProviderClaudeCode && d.Category == service.CodexCleanupStale {
		policy += fmt.Sprintf(" · inactive for %d+ days", d.days())
	}
	if d.IncludeNewest && d.canChangeStalePolicy() {
		policy += " · includes old final sessions"
	}
	v.add(detailMutedStyle.Render(cleanupCellText(policy, width)))
	if d.cleanupLanding() {
		v.add(cleanupStrong(fmt.Sprintf("Reclaim %s from %d session%s in %d folder%s",
			formatCodexCleanupBytes(bytes), roots+children, pluralSuffix(roots+children), len(groups), pluralSuffix(len(groups)))))
		v.add(detailMutedStyle.Render(fmt.Sprintf("%s stays on disk", formatCodexCleanupBytes(d.Audit.Storage.TotalBytes-bytes))))
	} else {
		v.add(cleanupStrong(fmt.Sprintf("Remove %d sessions · keep %d · free up %s", roots+children, keep, formatCodexCleanupBytes(bytes))))
	}
	if d.Provider.Normalized() == codexapp.ProviderCodex {
		if minimumDays > 0 {
			age := fmt.Sprintf("Minimum inactivity · %d days", minimumDays)
			if missingDays > minimumDays {
				age += fmt.Sprintf(" (%d days for Missing folders)", missingDays)
			}
			v.add(renderWrappedDialogTextLines(detailMutedStyle, width, age)...)
		}
		if !newestActivity.IsZero() {
			activity := "Newest activity in this batch · " + newestActivity.Local().Format("Jan 2, 2006 15:04 MST")
			v.add(renderWrappedDialogTextLines(detailMutedStyle, width, activity)...)
		}
	}
	if !d.cleanupLanding() {
		v.add("")
		nameW := max(8, width-32)
		v.add(detailMutedStyle.Render(fmt.Sprintf("%-*s  %6s  %6s  %10s", nameW, "PROJECT / FOLDER", "REMOVE", "KEEP", "FREE UP")))
		shown := min(len(groups), max(1, min(6, bodyH-22)))
		for _, g := range groups[:shown] {
			remove, kept := cleanupSessionCounts(g)
			v.add(fmt.Sprintf("%s  %6d  %6d  %10s", padRight(cleanupCellText(firstNonEmptyString(g.WorktreeName, filepath.Base(g.WorktreePath)), nameW), nameW), remove, kept, formatCodexCleanupBytes(g.RecoverableBytes)))
		}
		if shown < len(groups) {
			v.add(detailMutedStyle.Render(fmt.Sprintf("… and %d more selected project groups", len(groups)-shown)))
		}
	}
	v.add("")
	v.add(renderWrappedDialogTextLines(detailMutedStyle, width, "Only conversation history is deleted, including spawned sessions. Project files are untouched.")...)
	deletion := "LCR rechecks for activity before each Codex app-server deletion."
	if d.Provider.Normalized() == codexapp.ProviderClaudeCode {
		deletion = "LCR removes audited transcripts and associated subagent and tool-result files after a fresh safety audit; changed previews are rejected."
	}
	v.add(renderWrappedDialogTextLines(detailMutedStyle, width, deletion)...)
	v.add("")
	back := codexCleanupControl("Back", !d.ReviewDelete, true, false)
	deleteButton := codexCleanupControl(fmt.Sprintf("Delete %d sessions permanently", roots+children), d.ReviewDelete, true, true)
	v.hits = append(v.hits, codexCleanupHit{x: 0, y: len(v.lines), width: lipgloss.Width(back), focus: cleanupFocusCancel, row: -1})
	v.add(back)
	if lipgloss.Width(back)+lipgloss.Width(deleteButton)+3 > width {
		v.add("")
	} else {
		v.appendText("   ")
	}
	v.hits = append(v.hits, codexCleanupHit{x: lipgloss.Width(v.lines[len(v.lines)-1]), y: len(v.lines) - 1, width: lipgloss.Width(deleteButton), focus: cleanupFocusReview, row: -1})
	v.appendText(deleteButton)
	v.add(detailMutedStyle.Render("Tab / ←→ choose · Enter activate · Esc back"))
	return v
}

func (d *codexCleanupDialogState) overviewBytes() int64 {
	var bytes int64
	for _, audit := range d.Overview.Audits {
		bytes += audit.RecoverableBytes
	}
	return bytes
}
