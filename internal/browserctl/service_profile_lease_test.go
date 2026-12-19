package browserctl

import (
	"errors"
	"testing"
)

func TestServiceProfileLeaseExcludesAnotherHolder(t *testing.T) {
	root := t.TempDir()
	a, err := tryServiceProfileLease(root, "mesh-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	if second, err := tryServiceProfileLease(root, "mesh-test"); !errors.Is(err, errServiceProfileBusy) {
		if second != nil {
			_ = second.Close()
		}
		t.Fatalf("second holder: %v", err)
	}
	other, err := tryServiceProfileLease(root, "mail-test")
	if err != nil {
		t.Fatal(err)
	}
	_ = other.Close()
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := tryServiceProfileLease(root, "mesh-test")
	if err != nil {
		t.Fatal(err)
	}
	_ = again.Close()
}
