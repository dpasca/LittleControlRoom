package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
	"lcroom/internal/codexcli"
)

// SaveCodexReviewChoice patches the saved preset without persisting runtime
// overrides, reformatting comments, or rewriting unrelated settings.
func SaveCodexReviewChoice(path string, choice codexcli.Preset) error {
	if choice != codexcli.PresetYolo && choice != codexcli.PresetApproveForMe {
		return fmt.Errorf("invalid launch choice %q", choice)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var saved fileConfig
	if err := toml.Unmarshal(raw, &saved); err != nil {
		return err
	}
	preset, err := codexcli.ParsePreset(saved.CodexLaunchPreset)
	if err != nil || preset != codexcli.PresetYolo || saved.CodexReviewChosen {
		return fmt.Errorf("Codex settings changed during startup, please restart")
	}
	var updated strings.Builder
	var offset uint32
	foundPreset, foundMarker := false, false
	var parser unstable.Parser
	parser.Reset(raw)
	for parser.NextExpression() {
		node := parser.Expression()
		if node.Kind != unstable.KeyValue {
			break
		}
		key := node.Key()
		if !key.Next() || !key.IsLast() {
			continue
		}
		var value string
		switch string(key.Node().Data) {
		case "codex_launch_preset":
			foundPreset = true
			value = strconv.Quote(string(choice))
		case "codex_review_chosen":
			foundMarker = true
			value = "true"
		default:
			continue
		}
		span := node.Value().Raw
		if node.Value().Kind == unstable.Bool {
			span = parser.Range(node.Value().Data)
		}
		updated.Write(raw[offset:span.Offset])
		updated.WriteString(value)
		offset = span.Offset + span.Length
	}
	if !foundPreset {
		return fmt.Errorf("could not locate saved Codex launch preset")
	}
	updated.Write(raw[offset:])
	content := updated.String()
	if !foundMarker {
		content = "codex_review_chosen = true\n" + content
	}
	var check fileConfig
	if err := toml.Unmarshal([]byte(content), &check); err != nil || !check.CodexReviewChosen || check.CodexLaunchPreset != string(choice) {
		return fmt.Errorf("could not verify updated Codex settings")
	}
	return installSettings(path, content)
}
