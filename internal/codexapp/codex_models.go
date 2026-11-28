package codexapp

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
)

// CodexModelCatalog lists models from the installed CLI without starting a thread.
func CodexModelCatalog(ctx context.Context, codexHome string) ([]ModelOption, error) {
	cmd := exec.CommandContext(ctx, "codex", "debug", "models")
	if home := strings.TrimSpace(codexHome); home != "" {
		cmd.Env = append(cmd.Environ(), "CODEX_HOME="+home)
	}
	raw, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var catalog struct {
		Models []struct {
			Slug                  string `json:"slug"`
			DisplayName           string `json:"display_name"`
			Description           string `json:"description"`
			Visibility            string `json:"visibility"`
			DefaultReasoningLevel string `json:"default_reasoning_level"`
			ReasoningLevels       []struct {
				Effort      string `json:"effort"`
				Description string `json:"description"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return nil, err
	}
	var options []ModelOption
	for _, entry := range catalog.Models {
		if entry.Visibility != "list" || entry.Slug == "" {
			continue
		}
		option := ModelOption{
			ID: entry.Slug, Model: entry.Slug, DisplayName: entry.DisplayName,
			Description: entry.Description, DefaultReasoningEffort: entry.DefaultReasoningLevel,
		}
		for _, level := range entry.ReasoningLevels {
			option.SupportedReasoningEfforts = append(option.SupportedReasoningEfforts, ReasoningEffortOption{
				ReasoningEffort: level.Effort, Description: level.Description,
			})
		}
		options = append(options, option)
	}
	return options, nil
}
