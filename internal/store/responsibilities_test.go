package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"lcroom/internal/control"
)

func TestResponsibilityWritesAreBoundToTheExpectedPriorDesignation(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "responsibilities.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	absent := control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent}
	at := func(path string, revision int64) control.ResponsibilityExpected {
		return control.ResponsibilityExpected{State: control.ResponsibilityExpectDesignated, ProjectPath: path, Revision: revision}
	}
	portfolio := control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceVisiblePortfolio}
	now := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	record := func(path string) control.Responsibility {
		return control.Responsibility{Role: "resource_manager", ProjectPath: path, Scope: "Observes disk.", Audience: portfolio, DesignatedAt: now, ExpiresAt: now.AddDate(0, 0, 90)}
	}
	unchanged := func(want control.Responsibility) {
		t.Helper()
		got, err := st.GetResponsibility(ctx, "resource_manager")
		if err != nil || got.ProjectPath != want.ProjectPath || got.Revision != want.Revision || !got.RevokedAt.Equal(want.RevokedAt) {
			t.Fatalf("registry changed: %#v, %v; want %#v", got, err, want)
		}
	}

	if list, err := st.ListResponsibilities(ctx); err != nil || len(list) != 0 {
		t.Fatalf("default list = %#v, %v", list, err)
	}
	if _, err := st.GetResponsibility(ctx, "resource_manager"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing get err = %v", err)
	}
	if _, err := st.RevokeResponsibility(ctx, "resource_manager", at("/work/ops", 1), now); !errors.Is(err, control.ErrResponsibilityChanged) {
		t.Fatalf("revoking an absent role: %v", err)
	}
	if _, err := st.DesignateResponsibility(ctx, record("/work/ops"), at("/work/ops", 1)); !errors.Is(err, control.ErrResponsibilityChanged) {
		t.Fatalf("designation bound to a record that does not exist: %v", err)
	}

	first, err := st.DesignateResponsibility(ctx, record("/work/ops"), absent)
	if err != nil || first.Revision != 1 || first.Audience.Kind != control.ResponsibilityAudienceVisiblePortfolio || !first.RevokedAt.IsZero() {
		t.Fatalf("designate = %#v, %v", first, err)
	}
	// Two proposals were both queued against "absent"; only the first applies.
	if _, err := st.DesignateResponsibility(ctx, record("/work/other"), absent); !errors.Is(err, control.ErrResponsibilityChanged) {
		t.Fatalf("second absent-bound designation: %v", err)
	}
	unchanged(first)

	// Moving the role makes every older proposal stale.
	moved := record("/work/fleet")
	moved.Audience = control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceProjects, ProjectPaths: []string{"/work/b", "/work/a"}}
	second, err := st.DesignateResponsibility(ctx, moved, control.ExpectedFor(first))
	if err != nil || second.Revision != 2 || second.ProjectPath != "/work/fleet" || len(second.Audience.ProjectPaths) != 2 || second.Audience.ProjectPaths[0] != "/work/a" {
		t.Fatalf("move = %#v, %v", second, err)
	}
	if _, err := st.RevokeResponsibility(ctx, "resource_manager", control.ExpectedFor(first), now); !errors.Is(err, control.ErrResponsibilityChanged) {
		t.Fatalf("stale revoke of the old manager: %v", err)
	}
	if _, err := st.DesignateResponsibility(ctx, record("/work/ops"), control.ExpectedFor(first)); !errors.Is(err, control.ErrResponsibilityChanged) {
		t.Fatalf("stale re-designation: %v", err)
	}
	if _, err := st.RevokeResponsibility(ctx, "resource_manager", at("/work/ops", second.Revision), now); !errors.Is(err, control.ErrResponsibilityChanged) {
		t.Fatalf("revoke with the right revision but the wrong project: %v", err)
	}
	unchanged(second)

	revokedAt := now.Add(time.Hour)
	revoked, err := st.RevokeResponsibility(ctx, "resource_manager", control.ExpectedFor(second), revokedAt)
	if err != nil || revoked.Revision != 3 || !revoked.RevokedAt.Equal(revokedAt) {
		t.Fatalf("revoke = %#v, %v", revoked, err)
	}
	if _, err := st.RevokeResponsibility(ctx, "resource_manager", control.ExpectedFor(revoked), revokedAt.Add(time.Hour)); !errors.Is(err, control.ErrResponsibilityChanged) {
		t.Fatalf("revoking an already revoked role: %v", err)
	}
	unchanged(revoked)

	renewed, err := st.DesignateResponsibility(ctx, record("/work/ops"), control.ExpectedFor(revoked))
	if err != nil || renewed.Revision != 4 || !renewed.RevokedAt.IsZero() || renewed.ProjectPath != "/work/ops" {
		t.Fatalf("re-designate after revoke = %#v, %v", renewed, err)
	}

	invalid := []control.Responsibility{
		{Role: "Bad", ProjectPath: "/x", Scope: "s", Audience: portfolio, DesignatedAt: now, ExpiresAt: now.Add(time.Hour)},
		{Role: "ok", ProjectPath: "/x", Scope: "", Audience: portfolio, DesignatedAt: now, ExpiresAt: now.Add(time.Hour)},
		{Role: "ok", ProjectPath: "/x", Scope: "s", DesignatedAt: now, ExpiresAt: now.Add(time.Hour)},
		{Role: "ok", ProjectPath: "/x", Scope: "s", Audience: portfolio, DesignatedAt: now, ExpiresAt: now},
	}
	for _, r := range invalid {
		if _, err := st.DesignateResponsibility(ctx, r, absent); err == nil {
			t.Errorf("invalid designation accepted: %#v", r)
		}
	}
	if list, _ := st.ListResponsibilities(ctx); len(list) != 1 {
		t.Fatalf("list = %#v", list)
	}
}
