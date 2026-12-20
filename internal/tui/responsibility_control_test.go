package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func TestConfirmedResponsibilityChangesApplyOnlyToTheExpectedDesignation(t *testing.T) {
	ctx := context.Background()
	m, st := wakeupsTestModel(t)
	project, _ := boardWatchTestProject(t, m)
	other := t.TempDir()
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: other, Name: "fleet", PresentOnDisk: true, InScope: true}); err != nil {
		t.Fatal(err)
	}
	absent := control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent}
	portfolio := control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceVisiblePortfolio}
	designate := func(path string, audience control.ResponsibilityAudience, expected control.ResponsibilityExpected) control.Invocation {
		return boardWatchInvocation(t, control.CapabilityResponsibilityDesignate, control.ResponsibilityDesignateInput{
			Role: "resource_manager", ProjectPath: path, Scope: "Observes disk, memory and CPU headroom.", Audience: audience, Expected: expected, ExpiresInDays: 30})
	}
	revoke := func(expected control.ResponsibilityExpected) control.Invocation {
		return boardWatchInvocation(t, control.CapabilityResponsibilityRevoke, control.ResponsibilityRevokeInput{Role: "resource_manager", Expected: expected})
	}
	run := func(inv control.Invocation) (string, error) {
		return bossControlExecutionStatus(inv, m.executeResponsibilityControl(inv).cmd().(responsibilityControlMsg))
	}

	first := designate(project, portfolio, absent)
	status, err := run(first)
	if err != nil || !strings.HasPrefix(status, "tracker now covers resource_manager until ") || !strings.Contains(status, "responsibility.lookup") {
		t.Fatalf("designate status = %q, %v", status, err)
	}
	record, err := st.GetResponsibility(ctx, "resource_manager")
	if err != nil || record.ProjectPath != project || record.Revision != 1 || record.ExpiresAt.Sub(record.DesignatedAt).Hours() != 30*24 {
		t.Fatalf("stored = %#v, %v", record, err)
	}

	// Both of these were queued against revision 1; the move is confirmed first.
	queuedRevoke := revoke(control.ExpectedFor(record))
	if _, err := run(designate(other, portfolio, control.ExpectedFor(record))); err != nil {
		t.Fatal(err)
	}
	status, err = run(queuedRevoke)
	if err == nil || !strings.Contains(status, "changed after this proposal") {
		t.Fatalf("stale revoke status = %q, %v", status, err)
	}
	if status, err = run(first); err == nil || !strings.Contains(status, "changed after this proposal") {
		t.Fatalf("replayed absent-bound designation = %q, %v", status, err)
	}
	moved, _ := st.GetResponsibility(ctx, "resource_manager")
	if moved.ProjectPath != other || moved.Revision != 2 || !moved.RevokedAt.IsZero() {
		t.Fatalf("stale operations affected the replacement: %#v", moved)
	}

	if status, err := run(revoke(control.ExpectedFor(moved))); err != nil || status != "resource_manager revoked; responsibility.lookup now reports it as revoked." {
		t.Fatalf("revoke status = %q, %v", status, err)
	}
	if record, _ := st.GetResponsibility(ctx, "resource_manager"); record.RevokedAt.IsZero() || record.Revision != 3 {
		t.Fatalf("revocation was not stored: %#v", record)
	}

	// Projects are re-checked when the confirmation executes.
	msg := m.executeResponsibilityControl(designate(filepath.Join(project, "gone"), portfolio, absent)).cmd().(responsibilityControlMsg)
	if msg.err == nil || !strings.Contains(msg.status, "not a current tracked LCR project") {
		t.Fatalf("untracked manager = %#v", msg)
	}
	audience := control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceProjects, ProjectPaths: []string{filepath.Join(project, "gone")}}
	msg = m.executeResponsibilityControl(designate(project, audience, control.ExpectedFor(moved))).cmd().(responsibilityControlMsg)
	if msg.err == nil || !strings.Contains(msg.status, "not a current tracked LCR project") {
		t.Fatalf("untracked audience project = %#v", msg)
	}
	updated, _ := m.applyResponsibilityControl(msg)
	if got := normalizeUpdateModel(updated).status; !strings.HasPrefix(got, "Responsibility change failed") {
		t.Fatalf("applied status = %q", got)
	}
}
