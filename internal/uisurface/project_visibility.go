package uisurface

import (
	"path/filepath"
	"strings"

	"lcroom/internal/config"
	"lcroom/internal/model"
)

// ProjectHidden applies the same name and checkout filters in both clients.
func ProjectHidden(p model.ProjectSummary, patterns []string) bool {
	if len(patterns) == 0 {
		return false
	}
	base := filepath.Base(filepath.Clean(p.Path))
	return config.ProjectNameExcluded(p.Name, patterns) || (!strings.EqualFold(strings.TrimSpace(base), strings.TrimSpace(p.Name)) && config.ProjectNameExcluded(base, patterns))
}

func VisibleProjects(projects []model.ProjectSummary, patterns []string, privacy bool) []model.ProjectSummary {
	if len(projects) == 0 {
		return nil
	}
	visible := make([]model.ProjectSummary, 0, len(projects))
	for _, p := range projects {
		if !(privacy && p.CategoryPrivate) && !ProjectHidden(p, patterns) {
			visible = append(visible, p)
		}
	}
	return visible
}

func CardPaths(projects []model.ProjectSummary) []string {
	var paths []string
	for _, p := range projects {
		if p.InScope && !p.Archived && !p.WorktreePrivate {
			paths = append(paths, p.Path)
		}
	}
	return paths
}
