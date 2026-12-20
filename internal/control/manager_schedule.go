package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	CapabilityManagerSchedule     CapabilityName = "responsibility.schedule"
	CapabilityManagerScheduleStop CapabilityName = "responsibility.schedule_stop"
	ManagerScheduleGrace                         = 15 * time.Minute
	managerOccurrencePrefix                      = "manager-check:"
)

type ManagerScheduleInput struct {
	RequestID   string   `json:"request_id,omitempty"`
	Role        string   `json:"role"`
	ProjectPath string   `json:"project_path"`
	Revision    int64    `json:"revision"`
	Provider    Provider `json:"provider"`
	SessionID   string   `json:"session_id"`
	Duty        string   `json:"duty"`
	LocalTime   string   `json:"local_time"`
	Timezone    string   `json:"timezone"`
	Days        int      `json:"days"`
}

type ManagerScheduleStopInput struct {
	RequestID string `json:"request_id,omitempty"`
	ID        string `json:"schedule_id"`
	Action    string `json:"action"`
}

type ManagerSchedule struct {
	ManagerScheduleInput
	ID          string               `json:"schedule_id"`
	State       string               `json:"state"`
	Next        time.Time            `json:"next_run,omitzero"`
	Expires     time.Time            `json:"expires_at"`
	LastAt      time.Time            `json:"last_run,omitzero"`
	LastOutcome string               `json:"last_outcome,omitempty"`
	Missed      int                  `json:"missed_runs"`
	Failed      int                  `json:"failed_runs"`
	RecentRuns  []ManagerScheduleRun `json:"recent_runs,omitempty"`
}

type ManagerScheduleRun struct {
	Slot    time.Time `json:"slot"`
	Outcome string    `json:"delivery_outcome"`
}

func ManagerScheduleCapability(stop bool) Capability {
	name := CapabilityManagerSchedule
	desc := "Approve a bounded daily read-only check for one exact existing manager session and active role revision. The duty grants no unattended approval, write permission or session launch. Delivery is limited to fifteen minutes after each local-time slot. List schedules in engineer.wakeup_list or /wakeups."
	fields := map[string]string{
		"role": "Exact responsibility role", "project_path": "Exact designated manager checkout", "revision": "Active responsibility revision", "provider": "Exact existing session provider", "session_id": "Exact existing session ID", "duty": "Read-only duty to report on", "local_time": "Local time in 24-hour HH:MM", "timezone": "IANA timezone or UTC", "days": "Approval lifetime, 1 to 30 calendar days",
	}
	if stop {
		name, desc = CapabilityManagerScheduleStop, "Pause or cancel an exact recurring manager schedule. This does not interrupt work previously delivered."
		fields = map[string]string{"schedule_id": "Exact schedule ID", "action": "pause or cancel"}
	}
	properties := map[string]any{}
	required := make([]string, 0, len(fields))
	for field, label := range fields {
		kind := "string"
		if field == "days" || field == "revision" {
			kind = "integer"
		}
		properties[field] = map[string]any{"type": kind, "description": label}
		required = append(required, field)
	}
	sort.Strings(required)
	return Capability{Name: name, Description: desc, InputSchema: map[string]any{"type": "object", "additionalProperties": false, "properties": properties, "required": required},
		OutputSchema: map[string]any{"type": "object"}, Risk: RiskWrite, Confirmation: ConfirmationRequired, RequiresHost: true}
}

func validateManagerScheduleInvocation(inv Invocation) (Invocation, error) {
	if inv.Capability == CapabilityManagerScheduleStop {
		var input ManagerScheduleStopInput
		if err := decodeInvocationArgs(inv.Args, &input); err != nil {
			return Invocation{}, err
		}
		if input.ID == "" || len(input.ID) > 150 || (input.Action != "pause" && input.Action != "cancel") {
			return Invocation{}, errors.New("exact schedule_id and pause or cancel are required")
		}
		if input.RequestID != "" && inv.RequestID != "" && input.RequestID != inv.RequestID {
			return Invocation{}, errors.New("request_id mismatch")
		}
		input.RequestID = inv.RequestID
		inv.Args, _ = json.Marshal(input)
		return inv, nil
	}
	var input ManagerScheduleInput
	if err := decodeInvocationArgs(inv.Args, &input); err != nil {
		return Invocation{}, err
	}
	if input.RequestID != "" && inv.RequestID != "" && input.RequestID != inv.RequestID {
		return Invocation{}, errors.New("request_id mismatch")
	}
	input.RequestID = inv.RequestID
	input.Duty = strings.TrimSpace(input.Duty)
	input.SessionID = strings.TrimSpace(input.SessionID)
	if !ValidResponsibilityRole(input.Role) || !filepath.IsAbs(input.ProjectPath) || filepath.Clean(input.ProjectPath) != input.ProjectPath ||
		input.Revision < 1 || input.SessionID == "" || len(input.SessionID) > 250 || input.Duty == "" || len(input.Duty) > 4000 ||
		input.Days < 1 || input.Days > 30 || input.Provider == ProviderAuto || input.Provider == "" || NormalizeProvider(string(input.Provider)) != input.Provider {
		return Invocation{}, errors.New("exact role, checkout, revision, provider, session and read-only duty are required; days must be 1–30")
	}
	if !strings.Contains(input.Timezone, "/") && input.Timezone != "UTC" {
		return Invocation{}, errors.New("set an explicit IANA timezone or UTC")
	}
	if _, err := time.LoadLocation(input.Timezone); err != nil {
		return Invocation{}, fmt.Errorf("invalid timezone: %w", err)
	}
	clock, err := time.Parse("15:04", input.LocalTime)
	if err != nil || clock.Format("15:04") != input.LocalTime {
		return Invocation{}, errors.New("local_time must be HH:MM")
	}
	inv.Args, _ = json.Marshal(input)
	return inv, nil
}

// NextManagerSlot returns the first legal wall-time slot after the given instant.
// A skipped DST minute has no slot. A repeated minute uses Go's single
// time.Date interpretation and can only be selected once per calendar day.
func NextManagerSlot(input ManagerScheduleInput, after time.Time) time.Time {
	loc, err := time.LoadLocation(input.Timezone)
	if err != nil {
		return time.Time{}
	}
	clock, err := time.Parse("15:04", input.LocalTime)
	if err != nil {
		return time.Time{}
	}
	day := after.In(loc)
	for i := 0; i < 8; i++ {
		y, m, d := day.Date()
		slot := time.Date(y, m, d, clock.Hour(), clock.Minute(), 0, 0, loc)
		if slot.Day() == d && slot.Format("15:04") == input.LocalTime && slot.After(after) {
			return slot.UTC()
		}
		day = time.Date(y, m, d+1, 12, 0, 0, 0, loc)
	}
	return time.Time{}
}

func IsManagerOccurrence(operationID string) bool {
	return strings.HasPrefix(operationID, managerOccurrencePrefix)
}

func ManagerOccurrenceOperation(scheduleID string, slot time.Time) string {
	return fmt.Sprintf("%s%s:%d", managerOccurrencePrefix, scheduleID, slot.Unix())
}
