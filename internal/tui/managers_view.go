package tui

import (
	"fmt"
	"strings"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/service"

	"github.com/charmbracelet/lipgloss"
)

func (r managerRow) state(now time.Time) string {
	switch {
	case !r.role.RevokedAt.IsZero():
		return "revoked"
	case !now.Before(r.role.ExpiresAt):
		return "expired"
	case !r.present:
		return "folder missing"
	default:
		return "active"
	}
}

func (r managerRow) report(now time.Time) string {
	if r.brief.IsZero() {
		return "no brief yet"
	}
	status := "current"
	if now.Sub(r.brief) > 24*time.Hour {
		status = "stale"
	}
	return status + " brief · " + r.brief.Local().Format("2 Jan 15:04")
}

func (r managerRow) scheduleLabel(now time.Time) string {
	s := r.schedule
	if s == nil {
		return "No schedule"
	}
	status, _ := managerScheduleLabel(control.ManagerOverview{State: s.State, Next: s.Next, End: s.Expires, Watch: s.PressureWatch, AutoResume: s.AutoResume, Outcome: s.LastOutcome}, now)
	return status
}

func managersInnerWidth(width int) int { return max(20, min(90, width-10)) }

func (d managersDialog) reviewLines(w int) []string {
	p := d.plan
	effect := "Create and track a local Git repository. Commit README.md and AGENTS.md. No remote or backup."
	if p.Existing {
		effect = "Use this tracked project as it is. No file or Git changes."
	}
	next := "No engineer starts. No schedule or permissions are added."
	if p.Template.Role == integrationRole {
		next = "Next, choose a conversation and approve or skip daily Git reviews at 09:00. No engineer starts yet."
	}
	lines := []string{renderDialogHeader("Review manager", p.Template.Role, "", w), ""}
	for _, s := range []string{p.Path, effect, p.Template.Scope,
		fmt.Sprintf("Visible to sessions that can see this project for %d days.", control.ResponsibilityDefaultDays),
		next} {
		lines = append(lines, renderWrappedDialogTextLines(commandPaletteRowStyle, w, s)...)
		lines = append(lines, "")
	}
	lines = append(lines, renderDialogAction("y", "confirm", commitActionKeyStyle, commitActionTextStyle)+"   "+renderDialogAction("Esc", "back", cancelActionKeyStyle, cancelActionTextStyle))
	return lines
}

func (d managersDialog) reviewFits(width, height int) bool {
	if width < 48 {
		return false
	}
	w := managersInnerWidth(width)
	panel := renderDialogPanel(w+4, w, strings.Join(d.reviewLines(w), "\n"))
	return lipgloss.Height(panel) <= height && lipgloss.Width(panel) <= width
}

func (m Model) renderManagers(body string) string {
	d := *m.managersDialog
	w, h := managersInnerWidth(m.width), m.height
	now := m.currentTime()
	header := func(title, subtitle string) []string { return []string{renderDialogHeader(title, subtitle, "", w), ""} }
	lines := header("Managers", "")
	add := func(s string) { lines = append(lines, renderWrappedDialogTextLines(detailMutedStyle, w, s)...) }
	choose := func(count, index, limit int, label func(int) string) {
		start := max(0, index-limit+1)
		for i := start; i < min(count, start+limit); i++ {
			style, marker := commandPaletteRowStyle, "  "
			if i == index {
				style, marker = commandPaletteSelectStyle, "> "
			}
			lines = append(lines, style.Width(w).Render(marker+truncateText(label(i), w-2)))
		}
	}
	hints := func(actions ...string) {
		lines = append(lines, "")
		row := ""
		for i := 0; i < len(actions); i += 2 {
			key, label := actions[i], actions[i+1]
			ks, ts := navigateActionKeyStyle, navigateActionTextStyle
			if key == "Esc" {
				ks, ts = cancelActionKeyStyle, cancelActionTextStyle
			} else if i == 0 {
				ks, ts = commitActionKeyStyle, commitActionTextStyle
			}
			hint := renderDialogAction(key, label, ks, ts)
			if row != "" && lipgloss.Width(row)+lipgloss.Width(hint)+3 > w {
				lines = append(lines, row)
				row = ""
			}
			if row != "" {
				row += "   "
			}
			row += hint
		}
		lines = append(lines, row)
	}
	switch {
	case d.busy:
		if d.saving {
			if d.step == managerDaily {
				add("Enabling daily review…")
			} else {
				add("Adding manager…")
			}
		} else {
			add("Loading…")
		}
	case d.step == managerList:
		if d.notice != "" {
			add(d.notice)
		}
		if len(d.rows) == 0 {
			if d.errorText == "" {
				add("No managers here yet. Give a project an ongoing responsibility so other sessions can find it.")
				hints("a", "Add manager", "r", "refresh", "Esc", "close")
			} else {
				hints("r", "retry", "Esc", "close")
			}
			break
		}
		choose(len(d.rows), d.selected, max(1, h-17), func(i int) string {
			row := d.rows[i]
			return row.role.Role + "  ·  " + row.state(now) + "  ·  " + row.scheduleLabel(now)
		})
		row := d.rows[d.selected]
		lines = append(lines, "", detailSectionStyle.Render(row.role.Role))
		add(row.role.Scope)
		add(row.role.ProjectPath)
		add("Role " + row.state(now) + " · " + row.report(now))
		if row.role.RevokedAt.IsZero() {
			add("Role expiry " + row.role.ExpiresAt.Local().Format("2 Jan 2006"))
		}
		if s := row.schedule; s != nil {
			add(s.Cadence())
			add(fmt.Sprintf("%s · last %s · %d missed · %d failed", row.scheduleLabel(now), firstNonEmptyTrimmed(s.LastOutcome, "pending"), s.Missed, s.Failed))
			if s.Review != nil {
				add(s.Review.Label())
			}
		} else if row.state(now) == "active" && row.role.Role != integrationRole {
			add("On demand. Ask an engineer to propose a recurring check.")
		}
		actions := []string{"a", "Add manager", "↑↓", "choose", "Enter", "project", "w", "wakeups", "r", "refresh", "Esc", "close"}
		if row.canSchedule(now) {
			actions = append([]string{"s", "daily review"}, actions...)
		}
		hints(actions...)
	case d.step == managerTemplates:
		lines = header("Add manager", "Choose a duty")
		templates := service.ManagerTemplates()
		choose(len(templates), d.template, len(templates), func(i int) string {
			for _, r := range d.rows {
				if r.role.Role == templates[i].Role {
					return templates[i].Name + " · " + r.state(now)
				}
			}
			return templates[i].Name
		})
		lines = append(lines, "")
		add(templates[d.template].Scope)
		if d.templateRow() >= 0 {
			add("Already registered. Use Help Chat to review or renew this role.")
			hints("Enter", "view manager", "↑↓", "choose", "Esc", "back")
		} else {
			hints("Enter", "location", "↑↓", "choose", "Esc", "back")
		}
	case d.step == managerNew || d.step == managerExisting:
		title := service.ManagerTemplates()[d.template].Name
		d.input.Width = w - 4
		if d.step == managerNew {
			lines = header(title, "New local repository")
			add("Choose an unused project folder. Missing parent folders will be created.")
			lines = append(lines, "", "> "+d.input.View())
			hints("Enter", "review", "Tab", "use existing", "Esc", "back")
		} else {
			lines = header(title, "Existing project")
			lines = append(lines, "> "+d.input.View(), "")
			matches := d.matches()
			choose(len(matches), d.project, max(1, h-12), func(i int) string { return matches[i] })
			if len(matches) == 0 {
				add("No matching tracked project. Add the folder to LCR first.")
			}
			hints("Enter", "review", "↑↓", "choose", "Tab", "new repository", "Esc", "back")
		}
	case d.step == managerDaily:
		if d.dailyFits(m.width, h) {
			lines = d.dailyLines(w)
		} else {
			add("Enlarge the terminal to review the schedule, or press Esc to skip.")
		}
	case d.step == managerZone:
		lines = header("Daily Git review", "Time zone")
		add("Enter an IANA time zone such as America/New_York or UTC.")
		d.input.Width = w - 4
		lines = append(lines, "> "+d.input.View())
		hints("Enter", "review", "Esc", "back")
	case d.step == managerReview:
		if d.reviewFits(m.width, h) {
			lines = d.reviewLines(w)
		} else {
			add("Enlarge the terminal to review this manager, or press Esc to go back.")
		}
	}
	if d.errorText != "" {
		lines = append(lines, renderWrappedDialogTextLines(detailWarningStyle, w, d.errorText)...)
	}
	panel := renderDialogPanel(w+4, w, strings.Join(lines, "\n"))
	return overlayBlock(body, panel, m.width, h, max(0, (m.width-lipgloss.Width(panel))/2), max(0, (h-lipgloss.Height(panel))/3))
}
