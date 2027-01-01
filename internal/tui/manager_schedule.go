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
		result := responsibilityControlMsg{designationChanged: true}
		if svc == nil || svc.Store() == nil {
			result.err = errors.New("store unavailable")
			return result
		}
		ctx, cancel := context.WithTimeout(parent, engineerMessageStoreTimeout)
		defer cancel()
		switch inv.Capability {
		case control.CapabilityManagerScheduleMove:
			var input control.ManagerScheduleMoveInput
			if err := json.Unmarshal(inv.Args, &input); err != nil {
				result.err = err
				return result
			}
			result.err = svc.Store().MoveManagerSchedule(ctx, input, time.Now())
			result.status = "Recurring check " + input.ID + " moved for future runs. History and expiry unchanged. Review /wakeups."
		case control.CapabilityManagerScheduleStop:
			var input control.ManagerScheduleStopInput
			if err := json.Unmarshal(inv.Args, &input); err != nil {
				result.err = err
				return result
			}
			result.err = svc.Store().StopManagerSchedule(ctx, input.ID, input.Action)
			result.status = "Recurring check " + input.Action + " recorded."
		default:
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

func managerScheduleLabel(item control.ManagerOverview, now time.Time) (string, bool) {
	if item.State == "" {
		return "No schedule", false
	}
	if item.State != "active" {
		return "Checks " + item.State, item.State == "invalidated"
	}
	if !item.End.After(now) {
		return "Checks expired", true
	}
	switch item.Outcome {
	case "failed", "missed", "incomplete", "invalidated":
		return "Last check " + item.Outcome + " · /wakeups", true
	case "queued", "delivering":
		return "Wake " + item.Outcome, false
	case "incident_active":
		return "Host alert active · /cpu", true
	case "pressure_limited":
		return "Pressure · wake limited", true
	}
	if item.ReviewMissing+item.ReviewBlocked > 0 {
		return fmt.Sprintf("Git review incomplete · %d missing · %d blocked · /wakeups", item.ReviewMissing, item.ReviewBlocked), true
	}
	if !item.Next.Before(item.End) {
		return "Last wake " + item.Outcome, false
	}
	if now.After(item.Next.Add(control.ManagerScheduleGrace)) {
		return "Check overdue · /wakeups", true
	}
	next := item.Next.Local().Format("Mon 15:04")
	if item.Watch != "" {
		return "Monitoring · next " + next, false
	}
	if item.AutoResume {
		return "Auto-wake " + next, false
	}
	return "Scheduled " + next + " · needs open session", false
}
