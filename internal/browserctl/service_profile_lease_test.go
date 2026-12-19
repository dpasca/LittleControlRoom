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

func TestFakeServiceRegistryAuthorizesOnlyNamedAccountOriginAndCaller(t *testing.T) {
	root := t.TempDir()
	rules := map[string]serviceProfileLeaseRule{
		"fixture": {AccountID: "work-account", Origin: "https://mesh.example.test", Callers: map[string]struct{}{"caller-a": {}, "caller-b": {}}},
	}
	valid := serviceProfileLeaseRequest{ProfileID: "fixture", AccountID: "work-account", Origin: "https://mesh.example.test", CallerKey: "caller-a"}
	a, err := tryAuthorizedServiceProfileLease(root, rules, valid)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	second := valid
	second.CallerKey = "caller-b"
	if _, err := tryAuthorizedServiceProfileLease(root, rules, second); !errors.Is(err, errServiceProfileBusy) {
		t.Fatalf("second eligible caller bypassed lease: %v", err)
	}
	for _, req := range []serviceProfileLeaseRequest{
		{ProfileID: "unknown", AccountID: valid.AccountID, Origin: valid.Origin, CallerKey: valid.CallerKey},
		{ProfileID: valid.ProfileID, AccountID: "other-account", Origin: valid.Origin, CallerKey: valid.CallerKey},
		{ProfileID: valid.ProfileID, AccountID: valid.AccountID, Origin: "https://mesh.example.test.evil.test", CallerKey: valid.CallerKey},
		{ProfileID: valid.ProfileID, AccountID: valid.AccountID, Origin: valid.Origin, CallerKey: "other-caller"},
	} {
		if _, err := tryAuthorizedServiceProfileLease(root, rules, req); err == nil || errors.Is(err, errServiceProfileBusy) {
			t.Fatalf("unauthorized request reached the lease: %v", err)
		}
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := tryAuthorizedServiceProfileLease(root, rules, second)
	if err != nil {
		t.Fatal(err)
	}
	_ = b.Close()
}
