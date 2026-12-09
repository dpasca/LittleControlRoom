package tui

import (
	"fmt"
	"sort"
	"strings"

	"lcroom/internal/service"

	"github.com/charmbracelet/lipgloss"
)

func buildCodexCleanupStorage(d *codexCleanupDialogState, width, bodyH int) codexCleanupView {
	v := codexCleanupView{}
	storage := d.Audit.Storage
	groups := d.retainedGroups()
	retained := storage.TotalBytes - d.Audit.RecoverableBytes
	v.add(commandPaletteTitleStyle.Render("Storage breakdown"), "",
		cleanupStrong(formatCodexCleanupBytes(storage.TotalBytes)+" used in "+d.Provider.Label()+" storage"),
		detailMutedStyle.Render(fmt.Sprintf("%s sessions · %s other files · logical sizes", formatCodexCleanupBytes(storage.SessionBytes), formatCodexCleanupBytes(storage.TotalBytes-storage.SessionBytes))), "")
	if d.hasOverview() {
		v.add(cleanupStrong(fmt.Sprintf("%s reclaimable · %s outside cleanup", formatCodexCleanupBytes(d.overviewBytes()), formatCodexCleanupBytes(storage.TotalBytes-d.overviewBytes()))))
		if d.Overview.InactiveSessionBytes7Days > 0 {
			v.add(detailMutedStyle.Render(cleanupCellText(fmt.Sprintf("%s inactive 7+ days · %s inactive 30+ days",
				formatCodexCleanupBytes(d.Overview.InactiveSessionBytes7Days), formatCodexCleanupBytes(d.Overview.InactiveSessionBytes30Days)), width)))
		}
		if d.Overview.UnknownSessionActivityBytes > 0 && bodyH >= 28 {
			v.add(detailMutedStyle.Render(fmt.Sprintf("%s with unknown activity", formatCodexCleanupBytes(d.Overview.UnknownSessionActivityBytes))))
		}
		v.add(renderWrappedDialogTextLines(detailMutedStyle, width, "One known session tree: codex delete <session-id> (permanent).")...)
		v.add(renderWrappedDialogTextLines(detailMutedStyle, width, "Check codex delete --help. Images and databases require separate review.")...)
	} else {
		v.add(cleanupStrong(fmt.Sprintf("%s eligible for this cleanup · %s outside it", formatCodexCleanupBytes(d.Audit.RecoverableBytes), formatCodexCleanupBytes(retained))))
		policy := d.Category.Label()
		if d.Category == service.CodexCleanupStale {
			policy += fmt.Sprintf(" · %d+ days", d.days())
		}
		v.add(detailMutedStyle.Render("Current policy: " + policy))
		v.add(renderWrappedDialogTextLines(detailMutedStyle, width, "Outside this cleanup: protected or ineligible sessions, other projects, and non-session files. This view is read-only; nothing here is selected for deletion.")...)
	}
	if storage.Partial {
		v.add(detailWarningStyle.Render("Partial inventory · some files could not be measured."))
	}
	v.addLCRStorageUsage(d.LCRStorage, width, bodyH >= 27)
	v.add("")
	nameW := max(8, width-23)
	column := "PROJECT / STORAGE"
	if d.hasOverview() && !d.RetainedByFolder {
		column = "WHY SPACE IS KEPT"
	}
	v.add(detailMutedStyle.Render(fmt.Sprintf("  %-*s  %7s  %10s", nameW, column, "FILES", "SIZE")))
	start, end := cleanupVisibleRange(d.RetainedIndex, len(groups), max(1, bodyH-4-len(v.lines)-8))
	for i := start; i < end; i++ {
		g := groups[i]
		style := commandPaletteRowStyle
		mark := "  "
		if i == d.RetainedIndex && d.Focus == cleanupFocusTable {
			style = lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Background(lipgloss.Color("24"))
			mark = "› "
		}
		v.hits = append(v.hits, codexCleanupHit{x: 0, y: len(v.lines), width: width, focus: cleanupFocusTable, row: i})
		v.add(style.Render(mark+padRight(cleanupCellText(g.Name, nameW), nameW)+fmt.Sprintf("  %7d  ", g.Files)) + style.Bold(true).Foreground(codexCleanupAccent(d)).Render(fmt.Sprintf("%10s", formatCodexCleanupBytes(g.Bytes))))
	}
	if len(groups) > 0 {
		g := groups[min(d.RetainedIndex, len(groups)-1)]
		v.add(detailMutedStyle.Render(fmt.Sprintf("Groups %d–%d of %d · largest first", start+1, end, len(groups))), "")
		if !d.hasOverview() || d.RetainedByFolder {
			detail := "Retained: " + g.Reason
			if d.hasOverview() {
				switch {
				case g.Name == "generated_images":
					detail = "Review or archive generated images from this folder."
				case strings.HasSuffix(g.Name, ".sqlite"):
					detail = "Codex-managed database; LCR has no compaction action."
				}
			}
			v.add(detailMutedStyle.Render(cleanupCellText(g.Path, width)))
			v.add(detailMutedStyle.Render(cleanupCellText(detail, width)))
		} else {
			v.add(detailMutedStyle.Render(cleanupCellText(g.Name, width)))
		}
	} else {
		v.add(detailMutedStyle.Render("No retained files in this inventory."))
	}
	v.add("")
	v.control("Back to cleanup", cleanupFocusCancel, d, true)
	if d.hasOverview() {
		v.appendText("  ")
		label := "By folder or file"
		if d.RetainedByFolder {
			label = "By reason"
		}
		v.control(label, cleanupFocusRetainedView, d, true)
	}
	v.add(detailMutedStyle.Render("↑↓ browse · Tab focus · Enter activate · Esc back"))
	return v
}

func (d *codexCleanupDialogState) retainedGroups() []service.CodexCleanupRetainedGroup {
	if d.hasOverview() && !d.RetainedByFolder {
		return d.RetainedReasons
	}
	return d.Audit.Retained
}

func (d *codexCleanupDialogState) updateRetainedReasons() {
	d.RetainedReasons = nil
	if !d.hasOverview() {
		return
	}
	reasons := make(map[string]service.CodexCleanupRetainedGroup)
	for _, group := range d.Audit.Retained {
		reason := reasons[group.Reason]
		reason.Name = group.Reason
		reason.Bytes += group.Bytes
		reason.Files += group.Files
		reasons[group.Reason] = reason
	}
	for _, reason := range reasons {
		d.RetainedReasons = append(d.RetainedReasons, reason)
	}
	sort.Slice(d.RetainedReasons, func(i, j int) bool {
		if d.RetainedReasons[i].Bytes == d.RetainedReasons[j].Bytes {
			return d.RetainedReasons[i].Name < d.RetainedReasons[j].Name
		}
		return d.RetainedReasons[i].Bytes > d.RetainedReasons[j].Bytes
	})
}
