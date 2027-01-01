package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"lcroom/internal/hostwatch"
)

const (
	IntegrationManagerRole = "integration_manager"
	IntegrationReviewTopic = "integration-review"
	// The host supplies the procedure separately from the approved duty.
	IntegrationReviewHint = "Check responsibility.lookup for integration_manager first. Use its built-in review guidance (knowledge.get topic " + IntegrationReviewTopic + ") only within the approved scope and local restrictions. For a scheduled portfolio review use integration_review to account for every flagged checkout individually. Follow up on unexplained work with the exact director where authorized. Report missing tools, blocked follow-ups and incomplete coverage."

	CapabilityManagerSchedule     CapabilityName = "responsibility.schedule"
	CapabilityManagerScheduleMove CapabilityName = "responsibility.schedule_move"
	CapabilityManagerScheduleStop CapabilityName = "responsibility.schedule_stop"
	ManagerScheduleGrace                         = 15 * time.Minute
	managerOccurrencePrefix                      = "manager-check:"
)

type ManagerScheduleInput struct {
	RequestID     string   `json:"request_id,omitempty"`
	Role          string   `json:"role"`
	ProjectPath   string   `json:"project_path"`
	Revision      int64    `json:"revision"`
	Provider      Provider `json:"provider"`
	SessionID     string   `json:"session_id"`
	Duty          string   `json:"duty"`
	LocalTime     string   `json:"local_time"`
	Timezone      string   `json:"timezone"`
	Days          int      `json:"days"`
	AutoResume    bool     `json:"auto_resume,omitempty"`
	PressureWatch string   `json:"pressure_watch,omitempty"`
}

type ManagerScheduleMoveInput struct {
	RequestID     string   `json:"request_id,omitempty"`
	ID            string   `json:"schedule_id"`
	FromSessionID string   `json:"from_session_id"`
	Provider      Provider `json:"provider"`
	SessionID     string   `json:"session_id"`
	// Bound by the host before confirmation, never supplied by the proposer.
	Review *ManagerScheduleMoveReview `json:"review,omitempty"`
}

type ManagerScheduleMoveReview struct {
	Spec         ManagerScheduleInput `json:"spec"`
	State        string               `json:"state"`
	ExpiresAt    int64                `json:"expires_at"`
	PreviousMove string               `json:"previous_move,omitempty"`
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
	Review      *IntegrationCoverage `json:"integration_review,omitempty"`
}

// Coverage measures recorded dispositions, never Git publication or approval.
type IntegrationCoverage struct {
	Total   int `json:"total"`
	Missing int `json:"missing"`
	Blocked int `json:"blocked"`
}

func (c IntegrationCoverage) Label() string {
	return fmt.Sprintf("Git follow-ups · %d/%d recorded · %d missing · %d blocked", c.Total-c.Missing, c.Total, c.Missing, c.Blocked)
}

type ManagerOverview struct {
	RoleExpires, Next, End       time.Time
	State, Watch, Outcome        string
	AutoResume                   bool
	ReviewMissing, ReviewBlocked int
}

type ManagerScheduleRun struct {
	Slot    time.Time `json:"slot"`
	Outcome string    `json:"delivery_outcome"`
}

const (
	WatchHostIncidents = "host_incidents"
	WatchHost          = "host"
	WatchHostAndRunner = "host_and_runner"
	PressureInterval   = 15 * time.Minute
)

type PressureSample struct {
	Host       *hostwatch.Snapshot
	Alert      bool
	Incomplete bool
}

func (s ManagerScheduleInput) Cadence() string {
	if s.PressureWatch != "" {
		if s.PressureWatch == WatchHostIncidents {
			return "Host every 30s · one extra wake per unmanaged process >100% CPU for 5 min (name, PID, CPU, RSS) or >20 orphan audio sessions until clear · general pressure at most once per 24h"
		}
		source := "Host"
		if s.PressureWatch == WatchHostAndRunner {
			source = "Host + runner feed"
		}
		return source + " pressure every 15 min · wake on alert only, at most once per 24h"
	}
	return "Daily " + s.LocalTime + " " + s.Timezone
}

func (s ManagerScheduleInput) WakePolicy() string {
	if s.AutoResume {
		return "Auto-resume this exact conversation in the background if offline. Stop or close pauses checks."
	}
	return "Only while this conversation is open."
}

func managerScheduleCapability(name CapabilityName) Capability {
	desc := "Approve a bounded daily read-only check or pressure watch for one exact existing manager session and active role revision. An optional auto_resume reopens only that exact conversation. No new session, tool approvals or write permission. Delivery is limited to fifteen minutes after each local-time slot. List schedules in engineer.wakeup_list or /wakeups."
	fields := map[string]string{
		"role": "Exact responsibility role", "project_path": "Exact designated manager checkout", "revision": "Active responsibility revision", "provider": "Exact existing session provider", "session_id": "Exact existing session ID", "duty": "Read-only duty to report on", "local_time": "Daily time in 24-hour HH:MM. Omit for pressure_watch.", "timezone": "IANA timezone or UTC", "days": "Approval lifetime, 1 to 30 calendar days",
	}
	switch name {
	case CapabilityManagerScheduleMove:
		desc = "Move one existing manager check to another exact conversation of the same provider on the same checkout with one operator confirmation. Preserves the role revision, duty, cadence, wake policy and end date. No replay. Use engineer.wakeup_list first."
		fields = map[string]string{"schedule_id": "Existing schedule ID", "from_session_id": "Currently scheduled session ID", "provider": "Existing provider", "session_id": "Exact replacement conversation ID"}
	case CapabilityManagerScheduleStop:
		desc = "Pause or cancel an exact recurring manager schedule. This does not interrupt work previously delivered."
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
		if field != "local_time" {
			required = append(required, field)
		}
	}
	if name == CapabilityManagerSchedule {
		properties["pressure_watch"] = map[string]any{"type": "string", "enum": []string{WatchHost, WatchHostAndRunner, WatchHostIncidents}, "description": "Instead of daily, check host resources every 15 min, optionally with the operator-supplied runner feed. Send the duty only on pressure, at most once per 24 hours. Omit local_time. For resource_manager only, host_incidents samples the host every 30 seconds and additionally wakes once per runaway process (name, PID, CPU and RSS) or orphan audio incident until clear."}
		properties["auto_resume"] = map[string]any{"type": "boolean", "description": "With explicit operator approval, reopen the same saved conversation in the background if offline. Default false. Closing or stopping the session pauses its schedule."}
	}
	sort.Strings(required)
	return Capability{Name: name, Description: desc, InputSchema: map[string]any{"type": "object", "additionalProperties": false, "properties": properties, "required": required},
		OutputSchema: map[string]any{"type": "object"}, Risk: RiskWrite, Confirmation: ConfirmationRequired, RequiresHost: true}
}

func validateManagerScheduleInvocation(inv Invocation) (Invocation, error) {
	if inv.Capability == CapabilityManagerScheduleMove {
		var input ManagerScheduleMoveInput
		if err := decodeInvocationArgs(inv.Args, &input); err != nil {
			return Invocation{}, err
		}
		valid := func(id string) bool {
			return id != "" && len(id) <= 250 && id == strings.TrimSpace(id) && strings.IndexFunc(id, func(r rune) bool { return !unicode.IsPrint(r) }) == -1
		}
		if !valid(input.ID) || len(input.ID) > 150 || !valid(input.FromSessionID) || !valid(input.SessionID) || input.FromSessionID == input.SessionID ||
			input.Provider == "" || input.Provider == ProviderAuto || NormalizeProvider(string(input.Provider)) != input.Provider {
			return Invocation{}, errors.New("exact schedule_id, provider and distinct from_session_id and session_id required")
		}
		if input.RequestID != "" && input.RequestID != inv.RequestID {
			return Invocation{}, errors.New("request_id mismatch")
		}
		input.RequestID = inv.RequestID
		inv.Args, _ = json.Marshal(input)
		return inv, nil
	}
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
	if input.PressureWatch != "" {
		if input.LocalTime != "" || (input.PressureWatch != WatchHost && input.PressureWatch != WatchHostAndRunner && !(input.PressureWatch == WatchHostIncidents && input.Role == "resource_manager")) {
			return Invocation{}, errors.New("pressure_watch must be host, host_and_runner or (resource_manager only) host_incidents, without local_time")
		}
	} else if err != nil || clock.Format("15:04") != input.LocalTime {
		return Invocation{}, errors.New("local_time must be HH:MM")
	}
	inv.Args, _ = json.Marshal(input)
	return inv, nil
}

// NextManagerSlot returns the first legal wall-time slot after the given instant.
// A skipped DST minute has no slot. A repeated minute uses Go's single
// time.Date interpretation and can only be selected once per calendar day.
func NextManagerSlot(input ManagerScheduleInput, after time.Time) time.Time {
	if input.PressureWatch != "" {
		if input.PressureWatch == WatchHostIncidents {
			return after.UTC().Truncate(time.Second).Add(hostwatch.Interval)
		}
		return after.UTC().Truncate(time.Second).Add(PressureInterval)
	}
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
