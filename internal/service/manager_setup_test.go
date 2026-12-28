package service

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lcroom/internal/appfs"
	"lcroom/internal/control"
	"lcroom/internal/model"
)

func TestManagerSetupNewLocalHistory(t *testing.T) {
	s, st := newEngineerDispatchTestService(t)
	ctx := t.Context()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_DIR", filepath.Join(home, "other.git"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(home, "other-index"))
	role := "resource_manager"
	plan, err := s.PreviewManager(ctx, role, "~/LCR/managers/"+role, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plan.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview wrote a directory")
	}
	if err := s.AddManager(ctx, plan, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"other.git", "other-index"} {
		if _, err := os.Stat(filepath.Join(home, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("modified inherited Git state")
		}
	}
	os.Unsetenv("GIT_DIR")
	os.Unsetenv("GIT_INDEX_FILE")
	if got := repositoryGitOutput(t, plan.Path, "ls-tree", "--name-only", "HEAD"); got != "AGENTS.md\nREADME.md\n" {
		t.Fatalf("tree: %q", got)
	}
	if got := repositoryGitOutput(t, plan.Path, "remote"); got != "" {
		t.Fatalf("remote: %s", got)
	}
	if got := repositoryGitOutput(t, plan.Path, "status", "--porcelain"); got != "" {
		t.Fatalf("dirty: %s", got)
	}
	r, err := st.GetResponsibility(ctx, role)
	// NewResponsibility adds calendar days in UTC, even across a local DST change.
	if err != nil || r.ProjectPath != plan.Path || r.Revision != 1 || r.Audience.Kind != control.ResponsibilityAudienceVisiblePortfolio || !r.ExpiresAt.Equal(r.DesignatedAt.UTC().AddDate(0, 0, 90)) {
		t.Fatalf("role %+v, %v", r, err)
	}
	p, err := st.GetProjectSummary(ctx, plan.Path, false)
	if err != nil || !p.ManuallyAdded || p.LatestSessionID != "" {
		t.Fatalf("project %+v, %v", p, err)
	}
	if schedules, err := st.ListManagerSchedules(ctx, plan.Path); err != nil || len(schedules) != 0 {
		t.Fatalf("unexpected schedule %v %v", schedules, err)
	}
	if err := s.AddManager(ctx, plan, true); err == nil {
		t.Fatal("duplicate accepted")
	}
}

func TestManagerSetupExistingAndStale(t *testing.T) {
	s, st := newEngineerDispatchTestService(t)
	ctx := t.Context()
	role := "integration_manager"
	dir := t.TempDir()
	file := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(file, []byte("retain"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{ParentPath: dir, RequireExisting: true}); err != nil {
		t.Fatal(err)
	}
	stale, err := s.PreviewManager(ctx, role, filepath.Join(t.TempDir(), "new"), false, true)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.PreviewManager(ctx, role, dir, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.AddManager(ctx, plan, true); err == nil {
		t.Fatal("adopted replacement folder")
	}
	if err := os.Rename(dir, filepath.Join(dir+"-old", "unused")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir+"-old", dir); err != nil {
		t.Fatal(err)
	}
	if err := s.AddManager(ctx, plan, true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "retain" {
		t.Fatal("overwrote project instructions")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("initialized existing project")
	}
	if err := s.AddManager(ctx, stale, true); err == nil {
		t.Fatal("stale role accepted")
	}
	if _, err := os.Stat(stale.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale preview wrote a directory")
	}
	if r, err := st.GetResponsibility(ctx, role); err != nil || r.ProjectPath != dir {
		t.Fatal(r, err)
	}
}

func TestManagerSetupRejectsCollisionsAndTransientLocations(t *testing.T) {
	s, st := newEngineerDispatchTestService(t)
	ctx := t.Context()
	dir := t.TempDir()
	workspace := appfs.InternalWorkspaceRoot(s.Config().DataDir)
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "alias")
	if err := os.Symlink(workspace, link); err != nil {
		t.Fatal(err)
	}
	role := "resource_manager"
	plan, err := s.PreviewManager(ctx, role, filepath.Join(dir, "taken"), false, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(plan.Path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.AddManager(ctx, plan, true); err == nil {
		t.Fatal("claimed existing folder")
	}
	if entries, err := os.ReadDir(plan.Path); err != nil || len(entries) > 0 {
		t.Fatal("wrote into occupied folder")
	}
	for _, path := range []string{dir, filepath.Join(link, "new"), "relative", "/", dir + "/bad\nname"} {
		if _, err := s.PreviewManager(ctx, role, path, false, true); err == nil {
			t.Fatalf("accepted %q", path)
		}
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: dir, Name: "worker", WorktreeKind: model.WorktreeKindLinked, InScope: true, PresentOnDisk: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewManager(ctx, role, dir, true, true); err == nil {
		t.Fatal("adopted linked worktree")
	}
	if err := st.SetIgnoredProjectName(ctx, "ignored", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewManager(ctx, role, filepath.Join(dir, "ignored"), false, true); err == nil {
		t.Fatal("accepted ignored project")
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewManager(ctx, role, filepath.Join(dir, "new"), false, true); err == nil || !strings.Contains(err.Error(), "standalone") {
		t.Fatalf("nested git: %v", err)
	}
}
