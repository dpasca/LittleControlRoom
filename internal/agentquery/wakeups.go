package agentquery

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"lcroom/internal/control"
)

const wakeupScanLimit = 200

func engineerWakeupListCapability() Capability {
	return collectionCapability(QueryEngineerWakeupList, DomainEngineer, ScopeProject,
		"List undelivered one-off wakeups for one visible project, plus visible recurring manager schedules with their next run and delivery outcomes. Use engineer.cancel_wakeup for a one-off and responsibility.schedule_stop for a recurring schedule. To move future checks to another conversation use responsibility.schedule_move with the existing schedule and session IDs.",
		SensitivityContent,
		pagedSchema(map[string]any{
			"project_path": stringProperty("Exact project path. Defaults to the originating project.", 1),
		}, nil))
}

func (e *Executor) engineerWakeupList(ctx context.Context, raw json.RawMessage) (map[string]any, error) {
	var args struct {
		ProjectPath string `json:"project_path"`
		Limit       int    `json:"limit"`
		Cursor      string `json:"cursor"`
	}
	if err := decodeStrict(raw, &args); err != nil {
		return nil, err
	}
	path, project, err := e.resolveProject(ctx, args.ProjectPath)
	if err != nil {
		return nil, err
	}
	reader, ok := e.reader.(interface {
		ListScheduledEngineerMessages(context.Context, int) ([]control.EngineerMessage, error)
	})
	if !ok {
		return nil, fmt.Errorf("scheduled wakeups are not connected")
	}
	messages, err := reader.ListScheduledEngineerMessages(ctx, wakeupScanLimit)
	if err != nil {
		return nil, err
	}
	now := e.nowFn()
	records := make([]map[string]any, 0, len(messages))
	for _, message := range messages {
		if cleanPath(message.ProjectPath) != path {
			continue
		}
		records = append(records, wakeupRecord(message, now))
	}
	result, err := pageResult("wakeups", records, args.Cursor, args.Limit)
	if err != nil {
		return nil, err
	}
	result["project"] = projectReference(project)
	if reader, ok := e.reader.(interface {
		ListManagerSchedules(context.Context, string) ([]control.ManagerSchedule, error)
	}); ok {
		schedules, err := reader.ListManagerSchedules(ctx, path)
		if err != nil {
			return nil, err
		}
		visible := make([]control.ManagerSchedule, 0, len(schedules))
		if e.originProjectPath == "" && e.disclosure == DisclosureHost || e.originProjectPath == path {
			visible = schedules
		} else if registry, ok := e.reader.(responsibilityReader); ok && len(schedules) != 0 {
			roles, err := registry.ListResponsibilities(ctx)
			if err != nil {
				return nil, err
			}
			for _, schedule := range schedules {
				for _, role := range roles {
					if role.Role == schedule.Role && role.ProjectPath == path && role.Revision == schedule.Revision &&
						role.RevokedAt.IsZero() && role.ExpiresAt.After(now) && role.Audience.Includes(e.originProjectPath, path) {
						visible = append(visible, schedule)
						break
					}
				}
			}
		}
		// Portfolio counts belong to the operator. The bound manager sees
		// current, visibility-filtered findings through integration_review.
		if e.originProjectPath != "" || e.disclosure != DisclosureHost {
			for i := range visible {
				visible[i].Review = nil
			}
		}
		result["manager_schedules"] = visible
	}
	return result, nil
}

func wakeupRecord(message control.EngineerMessage, now time.Time) map[string]any {
	grant := control.UnattendedGrant{}
	if message.Unattended != nil {
		grant = *message.Unattended
	}
	state := "scheduled"
	switch {
	case message.State == control.EngineerMessageDelivering:
		state = "delivering"
	case !message.DeliverAt.After(now):
		state = "due_waiting_for_session"
	}
	record := map[string]any{
		"wakeup_id":         message.ID,
		"project_path":      message.ProjectPath,
		"provider":          message.Provider,
		"target_session_id": message.TargetSessionID,
		"deliver_at":        formatTime(message.DeliverAt),
		"expires_at":        formatTime(message.ExpiresAt),
		"state":             state,
		"unattended":        grant,
		"authority":         grant.Summary(),
		"prompt":            message.Prompt,
	}
	if message.OperationID != "" {
		record["operation_id"] = message.OperationID
	}
	if message.LastError != "" {
		record["last_error"] = message.LastError
	}
	return record
}
