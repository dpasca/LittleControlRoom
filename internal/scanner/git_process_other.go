//go:build !unix

package scanner

import "os/exec"

func runGitRead(cmd *exec.Cmd) ([]byte, error) {
	return cmd.Output()
}
