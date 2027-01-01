package agentcontrol

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"lcroom/internal/control"
)

// errResponsibilityNotVisible is the same answer for a role that was never
// designated and one this session may not see.
var errResponsibilityNotVisible = errors.New("no responsibility with that role is visible to this session; check responsibility.lookup")

// errResponsibilityStale refuses a proposal whose expected value already
// differs from a designation this session can see.
var errResponsibilityStale = errors.New("expected does not match the current designation; run responsibility.lookup and copy its expected value")

// preflightResponsibilityDesignate refuses an unusable designation before the
// operator is asked. Every registry change still needs operator confirmation,
// and the host re-checks the projects and the expected prior designation
// atomically when it writes.
func (e *Executor) preflightResponsibilityDesignate(ctx context.Context, invocation control.Invocation) error {
	var input control.ResponsibilityDesignateInput
	if err := json.Unmarshal(invocation.Args, &input); err != nil {
		return err
	}
	if !e.responsibilityProjectVisible(ctx, input.ProjectPath) {
		return fmt.Errorf("project_path %s is not a current tracked LCR project visible to this session; create or open the manager project first", input.ProjectPath)
	}
	for _, path := range input.Audience.ProjectPaths {
		if !e.responsibilityProjectVisible(ctx, path) {
			return fmt.Errorf("audience project %s is not a current tracked LCR project visible to this session", path)
		}
	}
	current, visible, err := e.visibleResponsibility(ctx, input.Role)
	if err != nil {
		return err
	}
	switch {
	case input.Expected.State == control.ResponsibilityExpectDesignated && !visible:
		return errResponsibilityNotVisible
	case visible && !input.Expected.Matches(&current):
		return errResponsibilityStale
	}
	// A hidden designation looks absent here; the host's atomic write refuses
	// a proposal that expected it absent.
	return nil
}

// preflightResponsibilityRevoke requires a visible designation that matches
// the expected value. The revocation itself waits for operator confirmation.
func (e *Executor) preflightResponsibilityRevoke(ctx context.Context, invocation control.Invocation) error {
	var input control.ResponsibilityRevokeInput
	if err := json.Unmarshal(invocation.Args, &input); err != nil {
		return err
	}
	current, visible, err := e.visibleResponsibility(ctx, input.Role)
	if err != nil {
		return err
	}
	if !visible {
		return errResponsibilityNotVisible
	}
	if !input.Expected.Matches(&current) {
		return errResponsibilityStale
	}
	return nil
}

// visibleResponsibility applies the lookup rule: the manager project must be
// current, tracked and visible, and this session must be in the audience.
func (e *Executor) visibleResponsibility(ctx context.Context, role string) (control.Responsibility, bool, error) {
	record, err := e.store.GetResponsibility(ctx, role)
	if errors.Is(err, sql.ErrNoRows) {
		return control.Responsibility{}, false, nil
	}
	if err != nil {
		return control.Responsibility{}, false, err
	}
	if !e.responsibilityProjectVisible(ctx, record.ProjectPath) {
		return control.Responsibility{}, false, nil
	}
	if e.scope != control.AuthorityScopeHost && !record.Audience.Includes(e.originProjectPath, record.ProjectPath) {
		return control.Responsibility{}, false, nil
	}
	return record, true, nil
}

// responsibilityProjectVisible applies the embedded disclosure rule to a
// current project: tracked, in scope, not archived, forgotten or ignored, and
// not another private-category project.
func (e *Executor) responsibilityProjectVisible(ctx context.Context, path string) bool {
	project, err := e.store.GetProjectSummary(ctx, path, false)
	if err != nil {
		return false
	}
	return !project.CategoryPrivate || sameCheckoutPath(project.Path, e.originProjectPath) || e.scope == control.AuthorityScopeHost
}

func (e *Executor) preflightManagerSchedule(ctx context.Context, invocation control.Invocation) error {
	var path, role string
	var revision int64
	var create control.ManagerScheduleInput
	if invocation.Capability != control.CapabilityManagerSchedule {
		var input struct {
			ID string `json:"schedule_id"`
		}
		if err := json.Unmarshal(invocation.Args, &input); err != nil {
			return err
		}
		schedule, err := e.store.ManagerSchedule(ctx, input.ID)
		if err != nil {
			return errResponsibilityNotVisible
		}
		path, role, revision = schedule.ProjectPath, schedule.Role, schedule.Revision
	} else {
		if err := json.Unmarshal(invocation.Args, &create); err != nil {
			return err
		}
		path, role, revision = create.ProjectPath, create.Role, create.Revision
	}
	record, err := e.store.GetResponsibility(ctx, role)
	if err != nil || record.ProjectPath != path || record.Revision != revision ||
		!e.responsibilityProjectVisible(ctx, path) ||
		(e.scope != control.AuthorityScopeHost && !record.Audience.Includes(e.originProjectPath, path)) {
		return errResponsibilityNotVisible
	}
	if invocation.Capability == control.CapabilityManagerSchedule {
		return e.store.ValidateManagerScheduleTarget(ctx, create, time.Now())
	}
	return nil
}

// Freeze the exact scope shown to the operator. On an idempotent retry the
// operation store compares all caller inputs against the original proposal.
func (e *Executor) prepareManagerMove(ctx context.Context, inv *control.Invocation, prior *control.Operation) error {
	var in control.ManagerScheduleMoveInput
	if err := json.Unmarshal(inv.Args, &in); err != nil {
		return err
	}
	if in.Review != nil {
		return errors.New("only the host can supply a schedule review")
	}
	if prior != nil {
		var saved control.ManagerScheduleMoveInput
		if prior.Invocation.Capability != inv.Capability || json.Unmarshal(prior.Invocation.Args, &saved) != nil || saved.Review == nil {
			return errors.New("request ID already used for a different operation")
		}
		in.Review = saved.Review
	} else {
		if err := e.preflightManagerSchedule(ctx, *inv); err != nil {
			return err
		}
		review, err := e.store.PreviewManagerScheduleMove(ctx, in, time.Now())
		if err != nil {
			return err
		}
		in.Review = &review
	}
	inv.Args, _ = json.Marshal(in)
	return nil
}
