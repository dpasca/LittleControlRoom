package ownerboard

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMediaBoundary(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "out/review"), 0700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(root, "secret.txt")
	if err := os.WriteFile(secret, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "out/review/preview.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "out/review/fake.png"), []byte("not an image"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"out/review/preview.txt", "out/review/fake.png", "secret.txt", secret, "out/review/../../secret.txt", "out/review/.env", "https://example.org/file.mp4"} {
		if f, _, err := (Attachment{Path: p}).Open(root); err == nil {
			f.Close()
			t.Fatalf("accepted %q", p)
		}
	}
}
