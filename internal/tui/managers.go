package tui

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/service"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type managerRow struct {
	role     control.Responsibility
	present  bool
	brief    time.Time
	schedule *control.ManagerSchedule
}

type managerStep int

const (
	managerList managerStep = iota
	managerTemplates
	managerNew
	managerExisting
	managerReview
)

type managersDialog struct {
	step                        managerStep
	rows                        []managerRow
	projects                    []string
	selected, template, project int
	input                       textinput.Model
	plan                        service.ManagerPlan
	busy, saving                bool
	errorText, notice           string
}

type managersMsg struct {
	rows     []managerRow
	projects []string
	focus    string
	plan     service.ManagerPlan
	err      error
}

func (m *Model) openManagers(focus string) tea.Cmd {
	m.managersDialog = &managersDialog{busy: true}
	parent, svc, privacy, excluded := m.ctx, m.svc, m.privacyMode, m.excludeProjectPatterns
	return func() tea.Msg {
		if svc == nil || svc.Store() == nil {
			return managersMsg{err: errors.New("manager registry unavailable")}
		}
		ctx, cancel := context.WithTimeout(parent, tuiProjectsReloadTimeout)
		defer cancel()
		st := svc.Store()
		roles, err := st.ListResponsibilities(ctx)
		if err != nil {
			return managersMsg{err: err}
		}
		projects, err := st.ListProjects(ctx, false)
		if err != nil {
			return managersMsg{err: err}
		}
		result := managersMsg{focus: focus}
		visible := make(map[string]bool)
		for _, p := range filterProjectsByName(projects, excluded) {
			if p.WorktreePrivate || privacy && p.CategoryPrivate {
				continue
			}
			visible[p.Path] = p.PresentOnDisk
			if service.ManagerProjectEligible(p, privacy) {
				result.projects = append(result.projects, p.Path)
			}
		}
		sort.Strings(result.projects)
		paths := []string{}
		for _, role := range roles {
			if _, ok := visible[role.ProjectPath]; ok {
				paths = append(paths, role.ProjectPath)
			}
		}
		briefs, err := st.ListProjectBriefs(ctx, paths)
		if err != nil {
			return managersMsg{err: err}
		}
		for _, role := range roles {
			present, ok := visible[role.ProjectPath]
			if !ok {
				continue
			}
			row := managerRow{role: role, present: present}
			for _, b := range briefs {
				if b.CheckoutPath == role.ProjectPath {
					row.brief = b.RecordedAt
					break
				}
			}
			schedules, err := st.ListManagerSchedules(ctx, role.ProjectPath)
			if err != nil {
				return managersMsg{err: err}
			}
			for _, s := range schedules {
				if s.Role == role.Role && s.Revision == role.Revision {
					row.schedule = &s
					break
				}
			}
			result.rows = append(result.rows, row)
		}
		return result
	}
}

func (m Model) applyManagers(msg managersMsg) (tea.Model, tea.Cmd) {
	d := m.managersDialog
	if d == nil {
		return m, nil
	}
	d.busy = false
	if msg.err != nil {
		d.saving = false
		d.errorText = msg.err.Error()
		if d.step == managerReview {
			d.step = managerTemplates
		}
		return m, nil
	}
	if d.saving {
		role := d.plan.Template.Role
		cmd := m.openManagers(role)
		m.managersDialog.notice = role + " added. Open the project to choose an engineer when ready."
		return m, tea.Batch(cmd, m.requestProjectsReloadCmd())
	}
	if msg.plan.Path != "" {
		d.plan = msg.plan
		d.step = managerReview
		return m, nil
	}
	d.rows, d.projects = msg.rows, msg.projects
	for i, r := range d.rows {
		if r.role.Role == msg.focus {
			d.selected = i
		}
	}
	return m, nil
}

func (d *managersDialog) matches() []string {
	filter := strings.ToLower(strings.TrimSpace(d.input.Value()))
	if filter == "" {
		return d.projects
	}
	var paths []string
	for _, p := range d.projects {
		if strings.Contains(strings.ToLower(p), filter) {
			paths = append(paths, p)
		}
	}
	return paths
}

func (d managersDialog) templateRow() int {
	role := service.ManagerTemplates()[d.template].Role
	for i, r := range d.rows {
		if r.role.Role == role {
			return i
		}
	}
	return -1
}

func (d *managersDialog) location(existing bool) {
	d.step = managerNew
	path := "~/LCR/managers/" + service.ManagerTemplates()[d.template].Role
	if existing {
		d.step = managerExisting
		path = ""
	}
	d.project = 0
	d.input = newNewProjectTextInput(path, 1024)
	d.input.Placeholder = "Filter tracked projects"
	d.input.Focus()
	d.input.CursorEnd()
}

func (m Model) updateManagers(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := m.managersDialog
	if d.busy {
		return m, nil
	}
	k := key.String()
	if k == "esc" {
		d.errorText = ""
		switch d.step {
		case managerList:
			m.managersDialog = nil
		case managerTemplates:
			d.step = managerList
		case managerReview:
			d.step = managerNew
			if d.plan.Existing {
				d.step = managerExisting
			}
		default:
			d.step = managerTemplates
		}
		return m, nil
	}
	move := func(i *int, n int) {
		switch k {
		case "up":
			*i = max(0, *i-1)
		case "down":
			*i = min(max(0, n-1), *i+1)
		}
	}
	switch d.step {
	case managerList:
		move(&d.selected, len(d.rows))
		switch k {
		case "r":
			role := ""
			if len(d.rows) > 0 {
				role = d.rows[d.selected].role.Role
			}
			return m, m.openManagers(role)
		case "a":
			if d.errorText == "" {
				d.step = managerTemplates
				d.notice = ""
			}
		case "w", "enter":
			if len(d.rows) == 0 {
				break
			}
			path := d.rows[d.selected].role.ProjectPath
			m.managersDialog = nil
			if k == "w" {
				return m, m.openWakeups(path)
			}
			m.archiveMode, m.selectedCategoryID, m.projectFilter = projectArchiveMain, "", ""
			m.rebuildProjectList(path)
			if m.indexByPath(path) < 0 {
				m.status = "Project unavailable in Main"
				return m, nil
			}
			return m, m.focusProjectPath(path)
		}
	case managerTemplates:
		d.errorText = ""
		move(&d.template, len(service.ManagerTemplates()))
		if k == "enter" {
			if i := d.templateRow(); i >= 0 {
				d.step, d.selected = managerList, i
			} else {
				d.location(false)
			}
		}
	case managerNew, managerExisting:
		d.errorText = ""
		existing := d.step == managerExisting
		if k == "tab" {
			d.location(!existing)
			break
		}
		if existing && (k == "up" || k == "down") {
			move(&d.project, len(d.matches()))
			break
		}
		if k != "enter" {
			d.input.Width = managersInnerWidth(m.width) - 4
			var cmd tea.Cmd
			d.input, cmd = d.input.Update(key)
			d.project = 0
			return m, cmd
		}
		path := d.input.Value()
		if existing {
			matches := d.matches()
			if d.project >= len(matches) {
				break
			}
			path = matches[d.project]
		}
		role := service.ManagerTemplates()[d.template].Role
		d.busy = true
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(m.ctx, tuiProjectsReloadTimeout)
			defer cancel()
			plan, err := m.svc.PreviewManager(ctx, role, path, existing, m.privacyMode)
			return managersMsg{plan: plan, err: err}
		}
	case managerReview:
		if k == "y" && d.reviewFits(m.width, m.height) {
			d.busy, d.saving = true, true
			plan := d.plan
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(m.ctx, tuiProjectStatusRefreshTimeout)
				defer cancel()
				return managersMsg{err: m.svc.AddManager(ctx, plan, m.privacyMode)}
			}
		}
	}
	return m, nil
}
