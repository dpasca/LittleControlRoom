package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the source launcher in a scratch directory. The stand-ins record
// the selected subcommand without creating a runtime or a launchd job.
func TestMakeTUILaunchMode(t *testing.T) {
	makePath, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make unavailable")
	}
	makefile, err := filepath.Abs("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, system, target, want string
		failed, recovery           bool
	}{
		{"mac default", "Darwin", "tui", "tui-separate", false, false},
		{"mac fallback", "Darwin", "tui-direct", "tui", false, false},
		{"linux default", "Linux", "tui", "tui", false, false},
		{"explicit separate", "Darwin", "tui-separate", "tui-separate", false, false},
		{"no silent retry", "Darwin", "tui", "tui-separate", true, false},
		{"failed platform check", "", "tui", "", true, false},
		{"ordinary recovery", "Darwin", "tui", "recovery", false, true},
		{"preserve recovery", "Darwin", "tui-direct", "", true, true},
		{"separate respects recovery", "Darwin", "tui-separate", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, contents string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write("uname", "#!/bin/sh\ntest -n \""+tc.system+"\" || exit 1\necho "+tc.system+"\n")
			write("go", "#!/bin/sh\necho \"$3\" >> calls\nexit \"$RESULT\"\n")
			write("calls", "")
			if tc.recovery {
				if err := os.MkdirAll(filepath.Join(dir, "dist/tui-recovery"), 0700); err != nil {
					t.Fatal(err)
				}
				write("dist/tui-recovery/profile.json", "{}")
				if tc.target == "tui" {
					if _, err := os.Stat("/usr/bin/python3"); err != nil {
						t.Skip("recovery requires /usr/bin/python3")
					}
					if err := os.Mkdir(filepath.Join(dir, "scripts"), 0700); err != nil {
						t.Fatal(err)
					}
					write("scripts/tui_recovery.py", "open('calls', 'a').write('recovery\\n')")
				}
			}
			cmd := exec.Command(makePath, "-f", makefile, tc.target)
			cmd.Dir = dir
			result := "0"
			if tc.failed && !tc.recovery {
				result = "1"
			}
			cmd.Env = []string{"HOME=" + dir, "PATH=" + dir + ":/usr/bin:/bin", "RESULT=" + result}
			output, err := cmd.CombinedOutput()
			if (err != nil) != tc.failed {
				t.Fatalf("make %s: %v\n%s", tc.target, err, output)
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil || strings.TrimSpace(string(calls)) != tc.want {
				t.Fatalf("go calls %q, want %q (%v)\n%s", calls, tc.want, err, output)
			}
		})
	}
}
