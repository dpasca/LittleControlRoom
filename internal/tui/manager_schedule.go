package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"lcroom/internal/control"

	tea "github.com/charmbracelet/bubbletea"
)

func (m Model) executeManagerSchedule(inv control.Invocation) controlInvocationOutcome {
	svc, parent := m.svc, m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return controlInvocationOutcome{model: m, cmd: func() tea.Msg {
		result := responsibilityControlMsg{}
		if svc == nil || svc.Store() == nil {
			result.err = errors.New("store unavailable")
			return result
		}
		ctx, cancel := context.WithTimeout(parent, engineerMessageStoreTimeout)
		defer cancel()
		if inv.Capability == control.CapabilityManagerScheduleStop {
			var input control.ManagerScheduleStopInput
			if err := json.Unmarshal(inv.Args, &input); err != nil {
				result.err = err
				return result
			}
			result.err = svc.Store().StopManagerSchedule(ctx, input.ID, input.Action)
			result.status = "Recurring check " + input.Action + " recorded."
		} else {
			var input control.ManagerScheduleInput
			if err := json.Unmarshal(inv.Args, &input); err != nil {
				result.err = err
				return result
			}
			result.err = svc.Store().CreateManagerSchedule(ctx, inv.RequestID, input, time.Now())
			result.status = fmt.Sprintf("Recurring check %s approved. Review /wakeups for next run and delivery outcomes.", inv.RequestID)
		}
		if result.err != nil {
			result.status = result.err.Error()
		}
		return result
	}}
}
