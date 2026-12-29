package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"lcroom/internal/appfs"
	"lcroom/internal/config"
	"lcroom/internal/control"
	"lcroom/internal/model"
)

// Templates are starting points for the local operator, not a restriction on
// the roles that can be designated through the ordinary control surface.
type ManagerTemplate struct {
	Role, Name, Scope string
}

func ManagerTemplates() []ManagerTemplate {
	return []ManagerTemplate{
		{"resource_manager", "Resource Manager", "Observe local disk, memory and CPU pressure. Report risks without deleting files or stopping processes."},
		{control.IntegrationManagerRole, "Integration Manager", "Review all visible Git projects and worktrees read-only. Report uncommitted, unmerged and unpushed work and any gaps in coverage."},
	}
}

func ManagerProjectEligible(p model.ProjectSummary, privacy bool) bool {
	return p.PresentOnDisk && model.NormalizeProjectKind(p.Kind) == model.ProjectKindProject &&
		p.WorktreeKind != model.WorktreeKindLinked && p.WorktreeOriginTodoID == 0 &&
		!p.WorktreePrivate && !(privacy && p.CategoryPrivate) && !unsafeManagerPath(p.Path)
}

// ManagerPlan is produced by a read-only preview. Keep the original directory
// identity so a replacement between preview and confirmation fails closed.
type ManagerPlan struct {
	Template ManagerTemplate
	Path     string
	Existing bool
	dir      os.FileInfo
}

func unsafeManagerPath(path string) bool {
	// The operator must be able to read the exact path in the review.
	return strings.IndexFunc(path, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0
}

func (s *Service) PreviewManager(ctx context.Context, role, path string, existing, privacy bool) (ManagerPlan, error) {
	var plan ManagerPlan
	for _, t := range ManagerTemplates() {
		if t.Role == role {
			plan.Template = t
		}
	}
	if plan.Template.Role == "" {
		return plan, errors.New("unknown manager template")
	}
	if _, err := s.store.GetResponsibility(ctx, role); !errors.Is(err, sql.ErrNoRows) {
		if err != nil {
			return plan, err
		}
		return plan, errors.New("role unavailable for new setup. Use Help Chat to review an existing designation")
	}
	path = expandUserHomePath(path)
	if !filepath.IsAbs(path) || unsafeManagerPath(path) {
		return plan, errors.New("use an absolute project folder or a path starting with ~/")
	}
	path = filepath.Clean(path)
	if !validProjectFolderName(filepath.Base(path)) || filepath.Dir(path) == path || strings.TrimSpace(filepath.Base(path)) != filepath.Base(path) {
		return plan, errors.New("choose a project folder")
	}
	if !existing {
		path = filepath.Join(canonicalRepositoryPath(filepath.Dir(path)), filepath.Base(path))
	}
	if unsafeManagerPath(path) {
		return plan, errors.New("choose a folder with a printable path")
	}
	plan.Path, plan.Existing = path, existing
	cfg := s.Config()
	if config.ProjectNameExcluded(filepath.Base(path), cfg.ExcludeProjectPatterns) {
		return plan, errors.New("choose a project name included in the dashboard")
	}
	root := canonicalRepositoryPath(appfs.InternalWorkspaceRoot(cfg.DataDir))
	for p := canonicalRepositoryPath(path); ; p = filepath.Dir(p) {
		if strings.EqualFold(filepath.Base(p), ".git") || appfs.IsManagedInternalPath(p, []string{root}) {
			return plan, errors.New("choose a permanent project outside managed workspaces")
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	if existing {
		p, err := s.store.GetProjectSummary(ctx, path, false)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !ManagerProjectEligible(p, privacy) {
			return plan, errors.New("choose a visible, tracked, permanent project")
		}
		if err != nil {
			return plan, err
		}
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return plan, errors.New("project directory missing or replaced")
		}
		plan.dir = info
	} else {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return plan, errors.New("destination already exists or is inaccessible. Choose another folder or use an existing project")
		}
		ignored, err := s.store.ListIgnoredProjects(ctx)
		if err != nil {
			return plan, err
		}
		for _, i := range ignored {
			if i.Path == path || i.Scope == model.ProjectIgnoreScopeName && strings.EqualFold(i.Name, filepath.Base(path)) {
				return plan, errors.New("destination is ignored by LCR. Choose a different project folder")
			}
		}
		if _, err := s.store.GetTrackedProjectSummary(ctx, path); !errors.Is(err, sql.ErrNoRows) {
			if err != nil {
				return plan, err
			}
			return plan, errors.New("destination already tracked. Choose another folder")
		}
	}
	// Avoid nesting a fresh repository or adopting a disposable worktree
	// (including one whose persisted Git metadata is out of date).
	for p := canonicalRepositoryPath(path); ; p = filepath.Dir(p) {
		info, err := os.Lstat(filepath.Join(p, ".git"))
		if err == nil {
			if !existing || !info.IsDir() {
				return plan, errors.New("choose a standalone project outside linked worktrees and other repositories")
			}
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return plan, err
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	return plan, nil
}

// AddManager runs only after the operator has reviewed this exact plan. No
// existing project files, sessions, schedules or permissions are modified.
func (s *Service) AddManager(ctx context.Context, plan ManagerPlan, privacy bool) error {
	check, err := s.PreviewManager(ctx, plan.Template.Role, plan.Path, plan.Existing, privacy)
	if err != nil {
		return err
	}
	if check.Path != plan.Path || check.Template != plan.Template ||
		(plan.Existing && (plan.dir == nil || !os.SameFile(plan.dir, check.dir))) {
		return errors.New("project changed. Review the location again")
	}
	input, err := control.NormalizeResponsibilityDesignateInput(control.ResponsibilityDesignateInput{
		Role: plan.Template.Role, ProjectPath: plan.Path, Scope: plan.Template.Scope,
		Expected: control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent},
		Audience: control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceVisiblePortfolio},
	})
	if err != nil {
		return err
	}
	if !plan.Existing {
		if err := os.MkdirAll(filepath.Dir(plan.Path), 0700); err != nil {
			return err
		}
		if canonicalRepositoryPath(plan.Path) != plan.Path {
			return errors.New("destination changed. Review again")
		}
		if err := os.Mkdir(plan.Path, 0700); err != nil {
			return err
		}
		if err := initManagerRepository(ctx, plan); err != nil {
			return fmt.Errorf("setup incomplete. Inspect the new folder at %s before retrying: %w", plan.Path, err)
		}
		if _, err := s.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{ParentPath: plan.Path, RequireExisting: true}); err != nil {
			return fmt.Errorf("repository created at %s. Registration failed: %w", plan.Path, err)
		}
	}
	p, err := s.store.GetProjectSummary(ctx, plan.Path, false)
	if err != nil || !ManagerProjectEligible(p, privacy) {
		return fmt.Errorf("project retained at %s but unavailable for designation. Check project visibility and ignored paths", plan.Path)
	}
	if _, err := s.store.DesignateResponsibility(ctx, input.NewResponsibility(time.Now()), input.Expected); err != nil {
		return fmt.Errorf("project retained at %s, role not assigned: %w", plan.Path, err)
	}
	return nil
}

func initManagerRepository(ctx context.Context, plan ManagerPlan) error {
	// Never inherit a caller's Git directory, index or author identity.
	git := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = plan.Path
		for _, v := range os.Environ() {
			if !strings.HasPrefix(v, "GIT_") || strings.HasPrefix(v, "GIT_CONFIG_GLOBAL=") || strings.HasPrefix(v, "GIT_CONFIG_SYSTEM=") {
				cmd.Env = append(cmd.Env, v)
			}
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %w %s", args[0], err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	if err := git("init", "--quiet", "--template="); err != nil {
		return err
	}
	t := plan.Template
	check := "Before each check, use responsibility.lookup to verify that " + t.Role + " is active and assigned to this checkout."
	if t.Role == control.IntegrationManagerRole {
		check = control.IntegrationReviewHint
	}
	files := []struct{ name, body string }{
		{"README.md", "# " + t.Name + "\n\n" + t.Scope + "\n\nKeep durable findings and decisions here. Never store secrets or raw session logs. Local Git history needs a separate backup. LCR manages role assignments, permissions and schedules separately.\n"},
		{"AGENTS.md", "# " + t.Name + "\n\n" + check + " Stop if it is unavailable or has changed.\n\n" + t.Scope + "\n\nUse read-only checks. Report unknowns and record a dated status with record_project_brief. Respect project visibility. This role grants no permissions. Do not contact external services, schedule work or take corrective actions without separate authorization.\n"},
	}
	for _, file := range files {
		f, err := os.OpenFile(filepath.Join(plan.Path, file.name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = f.WriteString(file.body)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	if err := git("add", "--", "README.md", "AGENTS.md"); err != nil {
		return err
	}
	return git("-c", "user.name=Little Control Room", "-c", "user.email=lcroom@localhost", "commit", "--quiet", "-m", "Initialize "+t.Name, "--", "README.md", "AGENTS.md")
}
