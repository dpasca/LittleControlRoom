package codexapp

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
)

// CodexLaunchDefault describes what Codex will use when no model override is sent.
type CodexLaunchDefault struct {
	Model           string
	ReasoningEffort string
	ConfiguredModel bool
}

// ResolveCodexLaunchDefault reads Codex's layered config and its recommended
// model for the selected provider without creating a thread.
func ResolveCodexLaunchDefault(ctx context.Context, codexHome, cwd string) (CodexLaunchDefault, error) {
	codexHome, err := effectiveCodexHome(codexHome)
	if err != nil {
		return CodexLaunchDefault{}, err
	}
	client, err := startAppServerClient(ctx, codexHome, cwd)
	if err != nil {
		return CodexLaunchDefault{}, err
	}
	defer client.close()

	params := map[string]any{"includeLayers": false}
	if cwd != "" {
		params["cwd"] = cwd
	}
	raw, err := client.call(ctx, "config/read", params)
	if err != nil {
		return CodexLaunchDefault{}, err
	}
	var response struct {
		Config struct {
			Model           string `json:"model"`
			ReasoningEffort string `json:"model_reasoning_effort"`
		} `json:"config"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return CodexLaunchDefault{}, err
	}
	result := CodexLaunchDefault{
		Model:           strings.TrimSpace(response.Config.Model),
		ReasoningEffort: strings.TrimSpace(response.Config.ReasoningEffort),
	}
	if result.Model != "" {
		result.ConfiguredModel = true
		return result, nil
	}

	list := modelListParams{}
	for {
		raw, err := client.call(ctx, "model/list", list)
		if err != nil {
			return result, err
		}
		var page modelListResponse
		if err := json.Unmarshal(raw, &page); err != nil {
			return result, err
		}
		for _, model := range page.Data {
			if model.IsDefault && strings.TrimSpace(model.Model) != "" {
				result.Model = strings.TrimSpace(model.Model)
				return result, nil
			}
		}
		if page.NextCursor == nil || stringValue(page.NextCursor) == stringValue(list.Cursor) || stringValue(page.NextCursor) == "" {
			return result, errors.New("Codex did not report a recommended model")
		}
		list.Cursor = page.NextCursor
	}
}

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
