package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/control"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const integrationRole = "integration_manager"

const integrationDuty = "Review visible Git work and worktrees read-only. Track dirty, unmerged and unpushed changes until integrated, backed up or explicitly held with owner, reason and retry trigger. Follow up with the responsible directors via exact LCR sessions. After a missed trigger or a day without a director response, raise one actionable owner_card on /boards. Reuse existing requests. Respect privacy, approvals and holds. Record coverage and gaps in your brief."

func (r managerRow) canSchedule(now time.Time) bool {
	return r.eligible && r.role.Role == integrationRole && r.state(now) == "active"
}

// Called from the asynchronous manager load. Do not guess from an abbreviation
// or offset, which can correspond to locations with different DST rules.
func managerLocalZone() string {
	name := strings.TrimPrefix(os.Getenv("TZ"), ":")
	if name == "" {
		path, _ := filepath.EvalSymlinks("/etc/localtime")
		_, name, _ = strings.Cut(path, "/zoneinfo/")
	}
	if validManagerZone(name) {
		return name
	}
	return "UTC"
}

func validManagerZone(name string) bool {
	if name != "UTC" && !strings.Contains(name, "/") {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

func (d managersDialog) dailyInput() control.ManagerScheduleInput {
	r := d.rows[d.selected]
	in := control.ManagerScheduleInput{Role: r.role.Role, ProjectPath: r.role.ProjectPath, Revision: r.role.Revision,
		Duty: integrationDuty, LocalTime: "09:00", Timezone: d.zone, Days: 30, AutoResume: true}
	if len(r.targets) > 0 {
		ref := r.targets[d.target]
		in.Provider, in.SessionID = control.Provider(ref.Provider), ref.SessionID
	} else {
		in.Provider = control.EngineerProviderValues()[d.target]
	}
	return in
}

func (d managersDialog) dailyLines(w int) []string {
	in := d.dailyInput()
	lines := []string{renderDialogHeader("Integration Manager", "Daily Git review", "", w), ""}
	add := func(text string) {
		lines = append(lines, renderWrappedDialogTextLines(commandPaletteRowStyle, w, text)...)
	}
	add(in.ProjectPath)
	add(fmt.Sprintf("%s · 30 days or until role v%d expires", in.Cadence(), in.Revision))
	add(in.WakePolicy())
	lines = append(lines, "")
	add(in.Duty)
	lines = append(lines, "")
	if in.SessionID == "" {
		add("No bound conversation yet. Choose an engineer, send a first message, then alt+up to return here and approve the schedule.")
		add("Engineer · " + codexapp.Provider(in.Provider).Label())
		lines = append(lines, renderDialogAction("Enter", "open engineer", commitActionKeyStyle, commitActionTextStyle))
	} else {
		add(fmt.Sprintf("Conversation %d/%d · %s · %s", d.target+1, len(d.rows[d.selected].targets), in.Provider, in.SessionID))
		add("Uses the selected model. No new permissions. Pause or cancel in /wakeups.")
		lines = append(lines, renderDialogAction("ctrl+s", "enable daily review", commitActionKeyStyle, commitActionTextStyle))
	}
	lines = append(lines, renderDialogAction("↑↓", "choose", navigateActionKeyStyle, navigateActionTextStyle)+"   "+renderDialogAction("t", "time zone", navigateActionKeyStyle, navigateActionTextStyle)+"   "+renderDialogAction("Esc", "skip", cancelActionKeyStyle, cancelActionTextStyle))
	return lines
}

func (d managersDialog) dailyFits(width, height int) bool {
	w := managersInnerWidth(width)
	panel := renderDialogPanel(w+4, w, strings.Join(d.dailyLines(w), "\n"))
	return width >= 48 && lipgloss.Width(panel) <= width && lipgloss.Height(panel) <= height
}

func (m Model) updateDailyReview(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := m.managersDialog
	d.errorText = ""
	k := key.String()
	if d.step == managerZone {
		if k == "enter" {
			zone := strings.TrimSpace(d.input.Value())
			d.busy = true
			return m, func() tea.Msg {
				if !validManagerZone(zone) {
					return managersMsg{err: fmt.Errorf("enter an IANA zone such as Europe/Paris, or UTC")}
				}
				return managersMsg{zone: zone}
			}
		}
		var cmd tea.Cmd
		d.input, cmd = d.input.Update(key)
		return m, cmd
	}
	row := d.rows[d.selected]
	n := len(row.targets)
	if n == 0 {
		n = len(control.EngineerProviderValues())
	}
	switch k {
	case "up":
		d.target = max(0, d.target-1)
	case "down":
		d.target = min(n-1, d.target+1)
	case "t":
		d.step = managerZone
		d.input = newNewProjectTextInput(d.zone, 100)
		d.input.Focus()
		d.input.CursorEnd()
	case "enter", "ctrl+s":
		if !d.dailyFits(m.width, m.height) {
			return m, nil
		}
		if !row.canSchedule(m.currentTime()) {
			d.errorText = "Role or schedule changed. Refresh /managers."
			return m, nil
		}
		in := d.dailyInput()
		if in.SessionID == "" {
			if k != "enter" {
				return m, nil
			}
			p := row.project
			m.managersDialog = nil
			m.managerSetupReturn, m.managerSetupZone = p.Path, d.zone
			return m.launchEmbeddedForProject(p, codexapp.Provider(in.Provider), false, "")
		}
		if k != "ctrl+s" {
			return m, nil
		}
		d.busy, d.saving = true, true
		parent, svc := m.ctx, m.svc
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(parent, engineerMessageStoreTimeout)
			defer cancel()
			id, err := control.NewOperationID()
			if err != nil {
				return managersMsg{err: err}
			}
			in.RequestID = id
			raw, err := json.Marshal(in)
			if err != nil {
				return managersMsg{err: err}
			}
			if _, err = control.ValidateInvocation(control.Invocation{Capability: control.CapabilityManagerSchedule, RequestID: id, Args: raw}); err != nil {
				return managersMsg{err: err}
			}
			return managersMsg{err: svc.Store().CreateManagerSchedule(ctx, id, in, time.Now())}
		}
	}
	return m, nil
}
