package browserctl

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"

	"os"
	"path/filepath"
	"strings"
	"syscall"
)

var errServiceProfileBusy = errors.New("service browser profile is already leased")

// tryServiceProfileLease is the exclusive host-process primitive for a future
// service profile broker. Its root must be host-owned private storage and its
// ID must come from the authorized registry. The broker must also reconcile
// any browser process left alive after the lease holder exits.
func tryServiceProfileLease(root, id string) (*os.File, error) {
	if !filepath.IsAbs(root) || strings.TrimSpace(id) == "" {
		return nil, errors.New("service profile lease requires a private root and registry ID")
	}
	path := filepath.Join(root, "service-profile-leases")
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, err
	}
	key := sha256.Sum256([]byte(id))
	lock, err := os.OpenFile(filepath.Join(path, hex.EncodeToString(key[:])+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errServiceProfileBusy
		}
		return nil, fmt.Errorf("acquire service profile lease: %w", err)
	}
	return lock, nil
}

// serviceProfileLeaseRequest represents a future host-verified service route.
// No managed browser launch uses this route yet.
type serviceProfileLeaseRequest struct {
	ProfileID string
	AccountID string
	Origin    string
	CallerKey string
}

type serviceProfileLeaseRule struct {
	AccountID string
	Origin    string
	Callers   map[string]struct{}
}

// tryAuthorizedServiceProfileLease combines the registry check and the
// exclusive process lease. The broker must verify the account with the
// service and enforce its origin before opening a real browser.
func tryAuthorizedServiceProfileLease(root string, rules map[string]serviceProfileLeaseRule, req serviceProfileLeaseRequest) (*os.File, error) {
	rule, named := rules[req.ProfileID]
	_, callerAllowed := rule.Callers[req.CallerKey]
	if !named || !callerAllowed || req.CallerKey == "" || req.AccountID == "" ||
		req.AccountID != rule.AccountID || req.Origin != rule.Origin || !validServiceProfileOrigin(req.Origin) {
		return nil, errors.New("service browser profile request is outside its approved account, origin, or caller")
	}
	return tryServiceProfileLease(root, req.ProfileID)
}

func validServiceProfileOrigin(value string) bool {
	u, err := url.Parse(value)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" &&
		u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "" && !u.ForceQuery && u.Opaque == ""
}
