package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
)

// Only an operator-owned file beside the database can opt a host into
// contacting the adapter. Check source visibility before issuing any GET.
func deskFollowups(ctx context.Context, dir string, projects []model.ProjectSummary) *ownerboard.Followups {
	if dir == "" {
		return nil
	}
	path := filepath.Join(dir, "owner-desk-source.json")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	invalid := &ownerboard.Followups{State: "invalid"}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 || info.Mode().Perm()&0077 != 0 {
		return invalid
	}
	body, err := os.ReadFile(path)
	var source struct {
		Project string `json:"project_path"`
		URL     string `json:"url"`
	}
	if err != nil || json.Unmarshal(body, &source) != nil || !filepath.IsAbs(source.Project) || filepath.Clean(source.Project) != source.Project {
		return invalid
	}
	visible := map[string]bool{}
	for _, p := range projects {
		if p.InScope && p.PresentOnDisk && !p.Archived && !p.WorktreePrivate {
			visible[p.Path] = true
		}
	}
	if !visible[source.Project] {
		return nil
	}
	out := ownerboard.ReadFollowups(ctx, source.URL, visible)
	return &out
}
