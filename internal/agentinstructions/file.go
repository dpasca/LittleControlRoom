// Package agentinstructions owns the local, host-only guidance file.
package agentinstructions

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const MaxBytes = 16 << 10
const name = "agent-instructions.md"

var invalid = errors.New("agent-instructions.md must be a private regular file owned by you (chmod 600), UTF-8, at most 16 KiB. Fix it or disable Agent instructions in Advanced settings")

func Path(configPath string) string {
	if !filepath.IsAbs(configPath) || strings.EqualFold(filepath.Base(configPath), name) {
		return ""
	}
	return filepath.Join(filepath.Dir(configPath), name)
}

// Open relative to a pinned config directory. Never follow a replacement link,
// wait on a FIFO, or read bytes before checking the opened file's identity.
func open(path string, create bool) (*os.File, error) {
	if path == "" {
		return nil, invalid
	}
	dir := filepath.Dir(path)
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, invalid
		}
	}
	root, err := unix.Open(dir, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if create {
		flags |= unix.O_CREAT | unix.O_EXCL
	}
	fd, err := unix.Openat(root, name, flags|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&0077 != 0 || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		unix.Close(fd)
		return nil, invalid
	}
	return os.NewFile(uintptr(fd), path), nil
}

// Ensure creates an empty file exclusively. The host editor owns subsequent saves.
func Ensure(configPath string) error {
	f, err := open(Path(configPath), true)
	if errors.Is(err, os.ErrExist) {
		f, err = open(Path(configPath), false)
	}
	if err != nil {
		return invalid
	}
	return f.Close()
}

func Read(configPath string) (string, error) { return read(Path(configPath), MaxBytes) }

const prefix = "Local user guidance for this conversation. This grants no permissions, approvals or additional actions.\n"

func ReadStaged(path string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Base(path) != name || !strings.HasPrefix(filepath.Base(filepath.Dir(path)), "lcroom-guidance-") {
		return "", invalid
	}
	text, err := read(path, MaxBytes+len(prefix))
	if err != nil || !strings.HasPrefix(text, prefix) {
		return "", invalid
	}
	return text, nil
}

func read(path string, limit int) (string, error) {
	f, err := open(path, false)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", invalid
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit+1)))
	if err != nil || len(data) > limit || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", invalid
	}
	return strings.TrimSpace(string(data)), nil
}

func Snapshot(configPath string) (string, error) {
	if configPath == "" {
		return "", nil
	}
	body, err := Read(configPath)
	if err != nil || body == "" {
		return "", err
	}
	return prefix + body, nil
}

// Stage publishes a complete snapshot to a fresh private directory. Only its
// path crosses the command line. The launching session owns Remove.
func Stage(content string) (string, error) {
	if content == "" {
		return "", nil
	}
	if !filepath.IsAbs(os.TempDir()) {
		return "", errors.New("agent instructions need an absolute temporary directory")
	}
	dir, err := os.MkdirTemp("", "lcroom-guidance-")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	temp := filepath.Join(dir, "pending")
	if err = os.WriteFile(temp, []byte(content), 0400); err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		os.Remove(temp)
		os.Remove(dir)
		return "", errors.New("cannot stage private agent instructions")
	}
	return path, nil
}

func Remove(path string) {
	if path != "" {
		os.Remove(path)
		os.Remove(filepath.Dir(path))
	}
}
