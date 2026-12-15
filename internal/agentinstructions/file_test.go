package agentinstructions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentInstructionsFile(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "other.toml")
	path := Path(cfg)
	if got, err := Snapshot(""); err != nil || got != "" {
		t.Fatal("disabled")
	}
	if _, err := Snapshot("config.toml"); err == nil {
		t.Fatal("accepted cwd")
	}
	if got, err := Snapshot(cfg); err != nil || got != "" {
		t.Fatal("missing")
	}
	if err := Ensure(cfg); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("creation mode")
	}
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{" \n\t", true}, {strings.Repeat("x", MaxBytes), true}, {strings.Repeat("x", MaxBytes+1), false}, {"private-sentinel\xff", false}, {"private-sentinel\x00", false}, {"テスト", true},
	} {
		if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := Snapshot(cfg)
		if (err == nil) != tc.valid || err != nil && (got != "" || strings.Contains(err.Error(), "private-sentinel")) {
			t.Fatalf("validation length %d: %v", len(tc.body), err)
		}
		if tc.valid && (strings.TrimSpace(tc.body) == "") != (got == "") {
			t.Fatal("blank handling")
		}
	}
	if err := Ensure(cfg); err != nil {
		t.Fatal(err)
	}
	if body, _ := Read(cfg); body != "テスト" {
		t.Fatal("editor truncated file")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(cfg); err == nil {
		t.Fatal("public file")
	}
}
func TestAgentInstructionsRejectLinks(t *testing.T) {
	for _, kind := range []string{"outside", "relative", "hard", "directory"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			cfg := filepath.Join(dir, "config.toml")
			target := filepath.Join(dir, "other")
			if kind == "outside" {
				target = filepath.Join(t.TempDir(), "other")
			}
			if err := os.WriteFile(target, []byte("private-sentinel"), 0600); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "relative":
				err = os.Symlink("other", Path(cfg))
			case "outside":
				err = os.Symlink(target, Path(cfg))
			case "hard":
				err = os.Link(target, Path(cfg))
			default:
				err = os.Mkdir(Path(cfg), 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			if body, err := Read(cfg); err == nil || body != "" {
				t.Error("unsafe read")
			}
			if Ensure(cfg) == nil {
				t.Error("unsafe edit")
			}
		})
	}
}

func TestAgentInstructionsStage(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(Path(cfg), []byte(strings.Repeat("a", MaxBytes)), 0600); err != nil {
		t.Fatal(err)
	}
	body, err := Snapshot(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path, err := Stage(body)
	if err != nil {
		t.Fatal(err)
	}
	defer Remove(path)
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0400 {
		t.Fatal("snapshot permissions")
	}
	if info, err := os.Stat(filepath.Dir(path)); err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("directory permissions")
	}
	if got, err := ReadStaged(path); err != nil || got != body {
		t.Fatal("snapshot truncated", err)
	}
	if _, err := Snapshot(Path(cfg)); err == nil {
		t.Fatal("must not send host config")
	}
}
