package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Responsibilities name the managed project that covers one ongoing concern
// for an operator-selected audience, such as a resource_manager that watches
// disk, memory and CPU headroom. Only an operator-confirmed designation
// creates, moves or ends a role, and each change is bound to the exact prior
// designation it was proposed against. The manager's own project brief
// supplies its status. A role grants no gate, reservation, approval or
// scheduling authority.

const (
	ResponsibilityDefaultDays         = 90
	ResponsibilityMaxDays             = 365
	ResponsibilityMaxScope            = 320
	ResponsibilityMaxAudienceProjects = 20
)

var responsibilityRolePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// ErrResponsibilityChanged means the stored designation no longer matches the
// one a proposal was bound to, so the change was not applied.
var ErrResponsibilityChanged = errors.New("the responsibility changed after this proposal; run responsibility.lookup and propose again with its current expected value")

// ValidResponsibilityRole reports whether role is 1 to 63 lowercase letters,
// digits or underscores starting with a letter.
func ValidResponsibilityRole(role string) bool {
	return responsibilityRolePattern.MatchString(role)
}

type ResponsibilityAudienceKind string

const (
	// ResponsibilityAudienceVisiblePortfolio is the explicit choice that every
	// session allowed to see the manager project may find the role.
	ResponsibilityAudienceVisiblePortfolio ResponsibilityAudienceKind = "visible_portfolio"
	// ResponsibilityAudienceProjects limits the role to sessions whose project
	// is exactly one of ProjectPaths. Linked worktrees are separate projects.
	ResponsibilityAudienceProjects ResponsibilityAudienceKind = "projects"
)

// ResponsibilityAudience is who may find a role. It narrows, and never
// widens, the ordinary project disclosure rules.
type ResponsibilityAudience struct {
	Kind         ResponsibilityAudienceKind `json:"kind"`
	ProjectPaths []string                   `json:"project_paths,omitempty"`
}

// Includes reports whether an embedded session whose project is origin is in
// the audience. The manager project's own sessions always are.
func (a ResponsibilityAudience) Includes(origin, manager string) bool {
	origin = filepath.Clean(strings.TrimSpace(origin))
	if origin == "." || origin == "" {
		return false
	}
	if origin == filepath.Clean(manager) || a.Kind == ResponsibilityAudienceVisiblePortfolio {
		return true
	}
	if a.Kind != ResponsibilityAudienceProjects {
		return false
	}
	for _, path := range a.ProjectPaths {
		if filepath.Clean(path) == origin {
			return true
		}
	}
	return false
}

type ResponsibilityExpectedState string

const (
	ResponsibilityExpectAbsent     ResponsibilityExpectedState = "absent"
	ResponsibilityExpectDesignated ResponsibilityExpectedState = "designated"
)

// ResponsibilityExpected is the prior designation a change is bound to:
// absent, or the exact manager project and revision from
// responsibility.lookup.
type ResponsibilityExpected struct {
	State       ResponsibilityExpectedState `json:"state"`
	ProjectPath string                      `json:"project_path,omitempty"`
	Revision    int64                       `json:"revision,omitempty"`
}

// ExpectedFor returns the value a change to current must be bound to.
func ExpectedFor(current Responsibility) ResponsibilityExpected {
	return ResponsibilityExpected{State: ResponsibilityExpectDesignated, ProjectPath: current.ProjectPath, Revision: current.Revision}
}

// Matches reports whether current (nil when no record exists) is exactly the
// expected prior designation.
func (x ResponsibilityExpected) Matches(current *Responsibility) bool {
	if current == nil {
		return x.State == ResponsibilityExpectAbsent
	}
	return x.State == ResponsibilityExpectDesignated && x.ProjectPath == current.ProjectPath && x.Revision == current.Revision
}

// Responsibility is one stored designation. Revision increases with every
// designation or revocation of the role. RevokedAt is zero while active.
type Responsibility struct {
	Role         string                 `json:"role"`
	ProjectPath  string                 `json:"project_path"`
	Scope        string                 `json:"scope"`
	Audience     ResponsibilityAudience `json:"audience"`
	Revision     int64                  `json:"revision"`
	DesignatedAt time.Time              `json:"designated_at"`
	ExpiresAt    time.Time              `json:"expires_at"`
	RevokedAt    time.Time              `json:"revoked_at,omitempty"`
}

type ResponsibilityDesignateInput struct {
	RequestID     string                 `json:"request_id,omitempty"`
	Role          string                 `json:"role"`
	ProjectPath   string                 `json:"project_path"`
	Scope         string                 `json:"scope"`
	Audience      ResponsibilityAudience `json:"audience"`
	Expected      ResponsibilityExpected `json:"expected"`
	ExpiresInDays int                    `json:"expires_in_days,omitempty"`
}

type ResponsibilityRevokeInput struct {
	RequestID string                 `json:"request_id,omitempty"`
	Role      string                 `json:"role"`
	Expected  ResponsibilityExpected `json:"expected"`
}

func ResponsibilityDesignateCapability() Capability {
	return Capability{
		Name:         CapabilityResponsibilityDesignate,
		Description:  "Make one stable tracked LCR project the manager of an ongoing responsibility, such as resource_manager (watches disk, memory and CPU headroom), release_manager or dependency_watcher. Run the responsibility.lookup query first and copy its expected value: {\"state\":\"absent\"} for a new role, or the current project_path and revision to move or renew one. Choose the audience explicitly: visible_portfolio for every session that may see the manager project, or the exact project_paths that may find it. The operator confirms the role, project, one-line scope, audience and expires_in_days (default 90, at most 365); a proposal whose expected value is stale when confirmed changes nothing. Other sessions find the manager with responsibility.lookup, and the manager reports status only through its own record_project_brief. Start or brief the manager session separately. A role is discovery only: it grants no gate, reservation, approval or scheduling authority. Read the managers knowledge topic for the full setup.",
		InputSchema:  responsibilityDesignateInputSchema(),
		OutputSchema: map[string]any{"type": "object"},
		Risk:         RiskWrite,
		Confirmation: ConfirmationRequired,
	}
}

func ResponsibilityRevokeCapability() Capability {
	return Capability{
		Name:         CapabilityResponsibilityRevoke,
		Description:  "End one responsibility designation after operator confirmation; responsibility.lookup then reports it as revoked. Copy expected (project_path and revision) from responsibility.lookup; if the role was moved, renewed or revoked before confirmation, nothing changes.",
		InputSchema:  responsibilityRevokeInputSchema(),
		OutputSchema: map[string]any{"type": "object"},
		Risk:         RiskWrite,
		Confirmation: ConfirmationRequired,
	}
}

func responsibilityExpectedSchema(description string, states ...ResponsibilityExpectedState) map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"description":          description,
		"properties": map[string]any{
			"state":        map[string]any{"type": "string", "enum": states},
			"project_path": map[string]any{"type": "string", "description": "Current manager project_path from responsibility.lookup; omit when state is absent."},
			"revision":     map[string]any{"type": "integer", "minimum": 1, "description": "Current revision from responsibility.lookup; omit when state is absent."},
		},
		"required": []string{"state"},
	}
}

func responsibilityDesignateInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"request_id":   map[string]any{"type": "string", "description": "Optional stable idempotency key for this request."},
			"role":         map[string]any{"type": "string", "pattern": "^[a-z][a-z0-9_]{0,62}$", "description": "Responsibility name in lowercase letters, digits and underscores, such as resource_manager."},
			"project_path": map[string]any{"type": "string", "description": "Exact absolute path of the stable tracked LCR project whose sessions cover the role, normally a repository's main checkout and never a disposable task or TODO worktree. Its own project brief is the role's status."},
			"scope":        map[string]any{"type": "string", "maxLength": ResponsibilityMaxScope, "description": "One line saying what the manager covers and what it does not do."},
			"audience": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"description":          "Who may find the role, on top of the ordinary project privacy rules. The manager project always may.",
				"properties": map[string]any{
					"kind":          map[string]any{"type": "string", "enum": []ResponsibilityAudienceKind{ResponsibilityAudienceVisiblePortfolio, ResponsibilityAudienceProjects}},
					"project_paths": map[string]any{"type": "array", "minItems": 1, "maxItems": ResponsibilityMaxAudienceProjects, "items": map[string]any{"type": "string"}, "description": "Exact absolute paths of tracked projects, only with kind projects. Linked worktrees are separate projects."},
				},
				"required": []string{"kind"},
			},
			"expected":        responsibilityExpectedSchema("The prior designation this change is bound to, copied from responsibility.lookup.", ResponsibilityExpectAbsent, ResponsibilityExpectDesignated),
			"expires_in_days": map[string]any{"type": "integer", "minimum": 1, "maximum": ResponsibilityMaxDays, "description": "Days until the role expires unless designated again. Defaults to 90."},
		},
		"required": []string{"role", "project_path", "scope", "audience", "expected"},
	}
}

func responsibilityRevokeInputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"request_id": map[string]any{"type": "string", "description": "Optional stable idempotency key for this request."},
			"role":       map[string]any{"type": "string", "pattern": "^[a-z][a-z0-9_]{0,62}$", "description": "Exact responsibility role to revoke."},
			"expected":   responsibilityExpectedSchema("The current designation to revoke, copied from responsibility.lookup.", ResponsibilityExpectDesignated),
		},
		"required": []string{"role", "expected"},
	}
}

func cleanAbsolutePath(path string) (string, bool) {
	path = strings.TrimSpace(path)
	if path == "" || !filepath.IsAbs(path) {
		return "", false
	}
	return filepath.Clean(path), true
}

// NormalizeResponsibilityAudience requires an explicit kind. Project paths are
// cleaned, deduplicated and sorted.
func NormalizeResponsibilityAudience(audience ResponsibilityAudience) (ResponsibilityAudience, error) {
	switch audience.Kind {
	case ResponsibilityAudienceVisiblePortfolio:
		if len(audience.ProjectPaths) != 0 {
			return audience, errors.New("audience project_paths are allowed only with kind projects")
		}
		audience.ProjectPaths = nil
		return audience, nil
	case ResponsibilityAudienceProjects:
		if len(audience.ProjectPaths) == 0 || len(audience.ProjectPaths) > ResponsibilityMaxAudienceProjects {
			return audience, fmt.Errorf("audience kind projects needs 1 to %d project_paths", ResponsibilityMaxAudienceProjects)
		}
		seen := map[string]bool{}
		paths := make([]string, 0, len(audience.ProjectPaths))
		for _, raw := range audience.ProjectPaths {
			path, ok := cleanAbsolutePath(raw)
			if !ok {
				return audience, errors.New("audience project_paths must be absolute paths")
			}
			if !seen[path] {
				seen[path] = true
				paths = append(paths, path)
			}
		}
		sort.Strings(paths)
		audience.ProjectPaths = paths
		return audience, nil
	default:
		return audience, errors.New("audience kind must be visible_portfolio or projects")
	}
}

// NormalizeResponsibilityExpected validates the prior designation a change is
// bound to.
func NormalizeResponsibilityExpected(expected ResponsibilityExpected, allowAbsent bool) (ResponsibilityExpected, error) {
	switch expected.State {
	case ResponsibilityExpectAbsent:
		if !allowAbsent {
			return expected, errors.New("expected state must be designated, with the project_path and revision from responsibility.lookup")
		}
		if expected.ProjectPath != "" || expected.Revision != 0 {
			return expected, errors.New("expected state absent takes no project_path or revision")
		}
		return expected, nil
	case ResponsibilityExpectDesignated:
		path, ok := cleanAbsolutePath(expected.ProjectPath)
		if !ok || expected.Revision < 1 {
			return expected, errors.New("expected state designated needs the absolute project_path and revision from responsibility.lookup")
		}
		expected.ProjectPath = path
		return expected, nil
	default:
		return expected, errors.New("expected state must be absent or designated; copy it from responsibility.lookup")
	}
}

func NormalizeResponsibilityDesignateInput(input ResponsibilityDesignateInput) (ResponsibilityDesignateInput, error) {
	input.RequestID = strings.TrimSpace(input.RequestID)
	input.Role = strings.TrimSpace(input.Role)
	if !ValidResponsibilityRole(input.Role) {
		return input, errors.New("role must be 1 to 63 lowercase letters, digits or underscores, starting with a letter")
	}
	path, ok := cleanAbsolutePath(input.ProjectPath)
	if !ok {
		return input, errors.New("project_path must be an absolute path")
	}
	input.ProjectPath = path
	input.Scope = strings.TrimSpace(input.Scope)
	if input.Scope == "" || utf8.RuneCountInString(input.Scope) > ResponsibilityMaxScope || strings.ContainsAny(input.Scope, "\r\n") {
		return input, fmt.Errorf("scope must be one line of 1 to %d characters", ResponsibilityMaxScope)
	}
	var err error
	if input.Audience, err = NormalizeResponsibilityAudience(input.Audience); err != nil {
		return input, err
	}
	if input.Expected, err = NormalizeResponsibilityExpected(input.Expected, true); err != nil {
		return input, err
	}
	if input.ExpiresInDays == 0 {
		input.ExpiresInDays = ResponsibilityDefaultDays
	}
	if input.ExpiresInDays < 1 || input.ExpiresInDays > ResponsibilityMaxDays {
		return input, fmt.Errorf("expires_in_days must be between 1 and %d", ResponsibilityMaxDays)
	}
	return input, nil
}

// NewResponsibility builds the record a confirmed designation stores. The
// store assigns the revision.
func (input ResponsibilityDesignateInput) NewResponsibility(now time.Time) Responsibility {
	now = now.UTC().Truncate(time.Second)
	return Responsibility{
		Role: input.Role, ProjectPath: input.ProjectPath, Scope: input.Scope, Audience: input.Audience,
		DesignatedAt: now, ExpiresAt: now.AddDate(0, 0, input.ExpiresInDays),
	}
}

func validateResponsibilityDesignateInvocation(inv Invocation) (Invocation, error) {
	var input ResponsibilityDesignateInput
	if err := decodeResponsibilityInvocation(inv, &input, &input.RequestID); err != nil {
		return Invocation{}, err
	}
	normalized, err := NormalizeResponsibilityDesignateInput(input)
	if err != nil {
		return Invocation{}, err
	}
	return encodeResponsibilityInvocation(inv, normalized, normalized.RequestID)
}

func validateResponsibilityRevokeInvocation(inv Invocation) (Invocation, error) {
	var input ResponsibilityRevokeInput
	if err := decodeResponsibilityInvocation(inv, &input, &input.RequestID); err != nil {
		return Invocation{}, err
	}
	input.Role = strings.TrimSpace(input.Role)
	if !ValidResponsibilityRole(input.Role) {
		return Invocation{}, errors.New("role must be 1 to 63 lowercase letters, digits or underscores, starting with a letter")
	}
	expected, err := NormalizeResponsibilityExpected(input.Expected, false)
	if err != nil {
		return Invocation{}, err
	}
	input.Expected = expected
	return encodeResponsibilityInvocation(inv, input, input.RequestID)
}

func decodeResponsibilityInvocation(inv Invocation, input any, requestID *string) error {
	if len(inv.Args) == 0 {
		return fmt.Errorf("%s args are required", inv.Capability)
	}
	if err := decodeInvocationArgs(inv.Args, input); err != nil {
		return fmt.Errorf("decode %s args: %w", inv.Capability, err)
	}
	*requestID = strings.TrimSpace(*requestID)
	if inv.RequestID != "" && *requestID != "" && inv.RequestID != *requestID {
		return fmt.Errorf("request_id mismatch between invocation and %s args", inv.Capability)
	}
	if *requestID == "" {
		*requestID = inv.RequestID
	}
	return nil
}

func encodeResponsibilityInvocation(inv Invocation, input any, requestID string) (Invocation, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return Invocation{}, err
	}
	inv.RequestID = requestID
	inv.Args = payload
	return inv, nil
}
