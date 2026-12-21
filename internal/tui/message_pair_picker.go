package tui

import (
	"context"
	"fmt"
	"sort"

	"lcroom/internal/store"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type messagePairPicker struct {
	paths  []string
	marked map[string]bool
	cursor int
	review []string
}

func (m Model) newMessagePairPicker(d projectCollaborationDialog) *messagePairPicker {
	p := &messagePairPicker{marked: map[string]bool{}}
	skip := map[string]bool{d.project: true}
	for _, pair := range d.pairs {
		skip[pair.ProjectA], skip[pair.ProjectB] = true, true
	}
	eligible := false
	for _, project := range m.allProjects {
		if !store.MessagePairCandidate(project) {
			continue
		}
		if project.Path == d.project {
			eligible = true
		}
		if !skip[project.Path] {
			p.paths = append(p.paths, project.Path)
		}
	}
	if !eligible {
		p.paths = nil
	}
	sort.Strings(p.paths)
	return p
}

func (m Model) updateMessagePairPicker(d projectCollaborationDialog, key tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := d.picker
	if key.String() == "esc" || key.String() == "q" {
		if p.review != nil {
			p.review = nil
		} else {
			d.picker = nil
		}
	} else if p.review != nil {
		if key.String() == "y" && p.reviewFits(d.project, m.width-8, m.height) {
			d.busy = true
			d.picker = nil
			m.projectCollaborationDialog = &d
			reload := m.projectCollaborationsCmd(d.project, nil)
			return m, func() tea.Msg {
				ctx := m.ctx
				if ctx == nil {
					ctx = context.Background()
				}
				if err := m.svc.Store().SaveMessagePairs(ctx, d.project, p.review); err != nil {
					return projectCollaborationsLoadedMsg{project: d.project, err: err}
				}
				return reload()
			}
		}
	} else if len(p.paths) > 0 {
		switch key.String() {
		case "up", "k":
			p.cursor = max(0, p.cursor-1)
		case "down", "j":
			p.cursor = min(len(p.paths)-1, p.cursor+1)
		case " ":
			path := p.paths[p.cursor]
			if p.marked[path] {
				delete(p.marked, path)
			} else if len(p.marked) < 12 {
				p.marked[path] = true
			}
		case "enter":
			for _, path := range p.paths {
				if p.marked[path] {
					p.review = append(p.review, path)
				}
			}
		}
	}
	m.projectCollaborationDialog = &d
	return m, nil
}

// Never approve an elided path or an off-screen row.
func (p *messagePairPicker) reviewFits(project string, width, height int) bool {
	if len(p.review) == 0 || width < 66 || height < len(p.review)+13 || lipgloss.Width(project) > width {
		return false
	}
	for _, path := range p.review {
		if lipgloss.Width(path)+4 > width {
			return false
		}
	}
	return true
}

func (p *messagePairPicker) lines(project string, width, height int) []string {
	lines := []string{"Always allow messages in both directions", project, ""}
	if len(p.paths) == 0 {
		return append(lines, "No available public project pairs.", "Esc back")
	}
	if p.review != nil {
		if !p.reviewFits(project, width, height) {
			return []string{"Review needs more room. Enlarge the window or select fewer peers.", "Esc back"}
		}
		lines = append(lines, "Any session here ↔ any session at each exact checkout below.")
		for _, path := range p.review {
			lines = append(lines, "  ↔ "+path)
		}
		return append(lines, "", "No peer-to-peer grants, fresh launches or model changes.", "Until revoked in /collab. Existing sessions may resume.", "y save message pairs   Esc back")
	}
	lines = append(lines, fmt.Sprintf("Space select (%d/12)   ↑↓ move   Enter review   Esc back", len(p.marked)))
	visible := max(1, height-11)
	start := max(0, p.cursor-visible+1)
	for i := start; i < min(len(p.paths), start+visible); i++ {
		marker := "  "
		if i == p.cursor {
			marker = "> "
		}
		check := "[ ] "
		if p.marked[p.paths[i]] {
			check = "[x] "
		}
		lines = append(lines, marker+check+p.paths[i])
	}
	return lines
}
