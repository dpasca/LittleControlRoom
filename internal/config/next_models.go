package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// AdoptNextStartModels is a one-time upgrade from launch-only defaults. A
// previous host can rewrite config.toml without preserving the new scope key.
// Call only from the exclusive TUI host before constructing any sessions.
func (cfg *AppConfig) AdoptNextStartModels(known func(provider, model string) bool) error {
	user := Default()
	if cfg.AllowMultipleInstances || cfg.ConfigPath != user.ConfigPath || cfg.DBPath != user.DBPath {
		return nil
	}
	path := filepath.Join(user.DataDir, "next-start-models.toml")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 4096 {
		return fmt.Errorf("expected a private, regular next-start-models.toml of at most 4 KiB")
	}
	dir, err := os.Lstat(user.DataDir)
	if err != nil || !dir.IsDir() || dir.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("model handoff requires a user-controlled config directory")
	}
	// Claim before writing. A crash or conflict leaves a diagnostic file,
	// never a lingering override of a subsequent choice in Settings.
	held := path + ".held"
	if _, err := os.Lstat(held); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("previous model handoff remains on hold")
	}
	if err := os.Rename(path, held); err != nil {
		return err
	}
	data, err := os.ReadFile(held)
	if err != nil {
		return err
	}
	if current, err := os.Lstat(held); err != nil || !os.SameFile(info, current) {
		return fmt.Errorf("model handoff changed during startup")
	}
	type change struct {
		From string `toml:"from"`
		To   string `toml:"to"`
	}
	var plan struct {
		Codex  *change `toml:"codex"`
		Claude *change `toml:"claude_code"`
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&plan); err != nil {
		return fmt.Errorf("invalid model handoff")
	}
	configInfo, err := os.Lstat(cfg.ConfigPath)
	if err != nil || !configInfo.Mode().IsRegular() {
		return fmt.Errorf("expected a regular user config")
	}
	raw, err := os.ReadFile(cfg.ConfigPath)
	if err != nil {
		return err
	}
	var before fileConfig
	if toml.Unmarshal(raw, &before) != nil || before.EmbeddedFollowModels != nil || len(cfg.EmbeddedFollowModels) != 0 {
		return fmt.Errorf("model scope already set or config unreadable")
	}

	// Only fill missing defaults. Never replace a different model, effort,
	// comment, or another setting with a value from the staging file.
	extra := make(map[string]any)
	var keys []string
	for _, item := range []struct {
		source, key string
		choice      *change
		saved       *string
		current     string
	}{
		{"codex", "embedded_codex_model", plan.Codex, before.EmbeddedCodexModel, cfg.EmbeddedCodexModel},
		{"claude_code", "embedded_claude_model", plan.Claude, before.EmbeddedClaudeModel, cfg.EmbeddedClaudeModel},
	} {
		if item.choice == nil {
			continue
		}
		from, to := item.choice.From, item.choice.To
		if to == "" || strings.TrimSpace(to) != to || !known(item.source, to) {
			return fmt.Errorf("unavailable %s model in handoff", item.source)
		}
		switch {
		case item.current != from:
			return fmt.Errorf("%s launch model changed", item.source)
		case item.saved == nil && from == "":
			extra[item.key] = to
		case item.saved == nil || *item.saved != from || from != to:
			return fmt.Errorf("%s launch model conflicts with the handoff", item.source)
		}
		keys = append(keys, EmbeddedModelTarget{Model: to}.Key(item.source))
	}
	if len(keys) == 0 {
		return fmt.Errorf("empty model handoff")
	}
	extra["embedded_follow_models"] = keys
	prefix, err := toml.Marshal(extra)
	if err != nil {
		return err
	}
	content := append(prefix, raw...)
	var check fileConfig
	if toml.Unmarshal(content, &check) != nil {
		return fmt.Errorf("cannot safely merge the staged defaults")
	}
	if latest, err := os.ReadFile(cfg.ConfigPath); err != nil || !bytes.Equal(raw, latest) {
		return fmt.Errorf("config changed during model handoff")
	}
	if err := installSettings(cfg.ConfigPath, string(content)); err != nil {
		return err
	}
	if plan.Codex != nil {
		cfg.EmbeddedCodexModel = plan.Codex.To
	}
	if plan.Claude != nil {
		cfg.EmbeddedClaudeModel = plan.Claude.To
	}
	cfg.EmbeddedFollowModels = keys
	if current, err := os.Lstat(held); err != nil || !os.SameFile(info, current) {
		return fmt.Errorf("defaults applied but the handoff receipt changed")
	}
	return os.Remove(held)
}
