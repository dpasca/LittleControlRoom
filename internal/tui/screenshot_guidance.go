package tui

import (
	"sort"
	"strings"

	"lcroom/internal/agentinstructions"
	"lcroom/internal/config"
	"lcroom/internal/model"
)

func screenshotGuidanceRedactorForConfig(cfg config.AppConfig) (*strings.Replacer, error) {
	// Disabling future injection leaves any literal echoes in existing
	// project summaries. Keep redacting the current file in those exports.
	body, err := agentinstructions.Read(cfg.ConfigPath)
	if err != nil && cfg.AgentInstructionsEnabled {
		return nil, err
	}
	return screenshotGuidanceRedactor(body), nil
}

// Filter literal echoes before wrapping, path sanitization or HTML encoding.
// The body is never part of Settings, the dashboard model or the export.
func screenshotGuidanceRedactor(body string) *strings.Replacer {
	var pairs []string
	lines := strings.Split(body, "\n")
	// Prefer the full line if another instruction is its prefix.
	sort.SliceStable(lines, func(i, j int) bool { return len(strings.TrimSpace(lines[i])) > len(strings.TrimSpace(lines[j])) })
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" {
			pairs = append(pairs, line, "[private guidance]")
		}
	}
	if len(pairs) == 0 {
		return nil
	}
	return strings.NewReplacer(pairs...)
}

func redactScreenshotGuidance(d *model.ProjectDetail, r *strings.Replacer) {
	clean := func(fields ...*string) {
		for _, f := range fields {
			*f = r.Replace(*f)
		}
	}
	s := &d.Summary
	clean(&s.Name, &s.DisplayName, &s.CategoryName, &s.LatestSessionSummary, &s.LatestCompletedSessionSummary, &s.RunCommand)
	if b := s.Brief; b != nil {
		clean(&b.Goal, &b.Now, &b.Next, &b.Answer)
		if n := b.Needs; n != nil {
			clean(&n.Question, &n.Recommendation, &n.Default, &n.Deadline)
			for i := range n.Options {
				clean(&n.Options[i])
			}
		}
	}
	for i := range d.Reasons {
		clean(&d.Reasons[i].Text)
	}
	for i := range d.Artifacts {
		clean(&d.Artifacts[i].Note)
	}
	for i := range d.Todos {
		clean(&d.Todos[i].Text)
	}
	for i := range d.RecentEvents {
		clean(&d.RecentEvents[i].Payload)
	}
	if c := d.LatestSessionClassification; c != nil {
		clean(&c.Summary, &c.LastError)
	}
}
