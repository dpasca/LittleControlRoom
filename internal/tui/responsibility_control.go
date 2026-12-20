package tui

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"

	tea "github.com/charmbracelet/bubbletea"
)

// responsibilityControlMsg reports an operator-confirmed responsibility
// designation or revocation.
type responsibilityControlMsg struct {
	status             string
	err                error
	designationChanged bool
}

// executeResponsibilityControl runs responsibility.designate or
// responsibility.revoke after operator confirmation. The store applies the
// change only if the role is still the expected prior designation. Database reads and writes
// run in a tea.Cmd, never on the UI thread.
func (m Model) executeResponsibilityControl(inv control.Invocation) controlInvocationOutcome {
	svc, parent := m.svc, m.ctx
	if parent == nil {
		parent = context.Background()
	}
	switch inv.Capability {
	case control.CapabilityResponsibilityDesignate:
		var input control.ResponsibilityDesignateInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			m.status = "Control request invalid: " + err.Error()
			return controlInvocationOutcome{model: m, err: err}
		}
		return controlInvocationOutcome{model: m, cmd: func() tea.Msg {
			fail := func(err error) tea.Msg {
				return responsibilityControlMsg{status: input.Role + " was not designated: " + err.Error(), err: err}
			}
			if svc == nil || svc.Store() == nil {
				return fail(errors.New("store unavailable"))
			}
			ctx, cancel := context.WithTimeout(parent, engineerMessageStoreTimeout)
			defer cancel()
			// The manager and every audience project must still be current
			// tracked projects when the operator's confirmation executes.
			var project model.ProjectSummary
			for i, path := range append([]string{input.ProjectPath}, input.Audience.ProjectPaths...) {
				summary, err := svc.Store().GetProjectSummary(ctx, path, false)
				if errors.Is(err, sql.ErrNoRows) {
					return fail(fmt.Errorf("%s is not a current tracked LCR project", path))
				}
				if err != nil {
					return fail(err)
				}
				if i == 0 {
					project = summary
				}
			}
			record, err := svc.Store().DesignateResponsibility(ctx, input.NewResponsibility(time.Now()), input.Expected)
			if err != nil {
				return fail(err)
			}
			return responsibilityControlMsg{designationChanged: true, status: fmt.Sprintf("%s now covers %s until %s. Sessions find it with responsibility.lookup.",
				firstNonEmptyTrimmed(project.Name, record.ProjectPath), record.Role, record.ExpiresAt.Local().Format("2006-01-02"))}
		}}
	case control.CapabilityResponsibilityRevoke:
		var input control.ResponsibilityRevokeInput
		if err := json.Unmarshal(inv.Args, &input); err != nil {
			m.status = "Control request invalid: " + err.Error()
			return controlInvocationOutcome{model: m, err: err}
		}
		return controlInvocationOutcome{model: m, cmd: func() tea.Msg {
			fail := func(err error) tea.Msg {
				return responsibilityControlMsg{status: input.Role + " was not revoked: " + err.Error(), err: err}
			}
			if svc == nil || svc.Store() == nil {
				return fail(errors.New("store unavailable"))
			}
			ctx, cancel := context.WithTimeout(parent, engineerMessageStoreTimeout)
			defer cancel()
			if _, err := svc.Store().RevokeResponsibility(ctx, input.Role, input.Expected, time.Now()); err != nil {
				return fail(err)
			}
			return responsibilityControlMsg{designationChanged: true, status: input.Role + " revoked; responsibility.lookup now reports it as revoked."}
		}}
	}
	err := fmt.Errorf("unsupported responsibility capability %q", inv.Capability)
	return controlInvocationOutcome{model: m, err: err}
}

func (m Model) applyResponsibilityControl(msg responsibilityControlMsg) (tea.Model, tea.Cmd) {
	m.status = msg.status
	if msg.err != nil {
		m.reportError("Responsibility change failed", msg.err, "")
	}
	if msg.designationChanged {
		return m, m.requestProjectsReloadCmd()
	}
	return m, nil
}
