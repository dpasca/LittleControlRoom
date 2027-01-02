package browserctl

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"lcroom/internal/model"
)

// ShowSignIn only brings forward an existing managed Chromium page. No URL,
// port or tab id supplied by the desk is ever used to navigate or launch.
// A new card is committed while the same visibility and session locks are held.
func ShowSignIn(ctx context.Context, dir string, b model.HumanBlock, fingerprint string, confirm func(string) error) error {
	if !localComponent(b.Key) || b.CardID == "" || confirm == nil {
		return errPage
	}
	check := signInCheck{ctx: ctx, block: b, fingerprint: fingerprint, confirm: confirm, port: signInPort}
	_, err := revealManagedPlaywrightSession(dir, b.Key, &check)
	return err
}

var errPage = errors.New("unable to verify the exact managed sign-in page. Keep one sign-in tab open in the original browser and retry")

type signInCheck struct {
	ctx         context.Context
	block       model.HumanBlock
	fingerprint string
	confirm     func(string) error
	port        func(string, ManagedPlaywrightState) int
}

func localComponent(s string) bool { return filepath.IsLocal(s) && s != "." && filepath.Base(s) == s }

// Do not trust a stale pid, a process name or a port in a request.
func signInPort(dir string, s ManagedPlaywrightState) int {
	profile := managedPlaywrightProfileDir(dir, s.ProfileKey)
	owner, ok := readManagedBrowserLaunchRecord(profile)
	if !ok || !matchesGuardedProcess(owner) || owner.SessionKey != s.SessionKey || owner.LocalOrigin == "" || owner.LocalOrigin != localLaunchOrigin(profile) {
		return 0
	}
	p, live, err := readManagedProcess(s.BrowserPID)
	if err != nil || !live || !matchesSessionBrowser(p, s, owner, profile) || strings.Count(p.Args, " --remote-debugging-port=") != 1 {
		return 0
	}
	return managedBrowserDebugPort(p.Args)
}

// Require a single page. An ambiguous window, even a second tab at the same
// URL, must not take the user to the wrong account. Token-bearing query and
// fragment stay inside this check. Persist just a fingerprint of that target.
func (v *signInCheck) check(dir string, s ManagedPlaywrightState, activate bool) error {
	b := v.block
	age := time.Since(s.UpdatedAt)
	if s.SessionKey != b.Key || s.Provider != b.Provider || s.ProjectPath != b.Project || !localComponent(s.ProfileKey) ||
		s.LaunchMode == ManagedLaunchModeHeadless || s.Policy.ManagementMode != ManagementModeManaged || !s.RevealSupported ||
		s.BrowserPID <= 1 || s.MCPPID <= 1 || age < 0 || age > 5*time.Second || s.SignInCardID != "" && s.SignInCardID != b.CardID {
		return errPage
	}
	// A desk click queued before the answer must not revive a released pin.
	if activate && v.fingerprint != "" && s.SignInCardID != b.CardID {
		return errPage
	}
	port := v.port(dir, s)
	if port <= 0 || port > 65535 {
		return errPage
	}
	data, err := chromiumRequest(v.ctx, port, "/json/list")
	var targets []struct{ Type, ID, URL string }
	if err != nil || json.Unmarshal(data, &targets) != nil {
		return errPage
	}
	var id, raw string
	for _, t := range targets {
		if t.Type != "page" {
			continue
		}
		u, err := url.Parse(t.URL)
		if id != "" || err != nil || u.User != nil || model.HandoffURL(t.URL) != b.URL || b.URL == "" || t.ID == "" || strings.Trim(t.ID, "0123456789abcdefABCDEF") != "" {
			return errPage
		}
		id, raw = t.ID, t.URL
	}
	if id == "" {
		return errPage
	}
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q %q %d %d %d %q %q", b.Key, s.ProfileKey, s.BrowserPID, s.MCPPID, port, id, raw))))
	if v.fingerprint != "" && v.fingerprint != sum {
		return errPage
	}
	v.fingerprint = sum
	if !activate {
		return verifySignInWindow(s.BrowserPID)
	}
	if _, err := chromiumRequest(v.ctx, port, "/json/activate/"+id); err != nil {
		return errPage
	}
	return nil
}

// AX activation can succeed with every window minimized. Require an actual
// on-screen window on the exact active application. Never read window titles
// or pixels and never request an Accessibility or screen capture grant.
func verifySignInWindow(pid int) error {
	script := fmt.Sprintf(`
ObjC.import("AppKit");
ObjC.import("CoreGraphics");
const pid = %d;
const app = $.NSRunningApplication.runningApplicationWithProcessIdentifier(pid);
if (!app || app.terminated || app.hidden || !app.active) throw Error("not active");
const windows = ObjC.deepUnwrap($.CGWindowListCopyWindowInfo(Number($.kCGWindowListOptionOnScreenOnly), 0));
if (!windows.some(w => w.kCGWindowOwnerPID === pid && w.kCGWindowLayer === 0 &&
    w.kCGWindowAlpha > 0 && w.kCGWindowBounds.Width > 1 && w.kCGWindowBounds.Height > 1)) throw Error("not visible");`, pid)
	if err := managedPlaywrightMacScriptRunner([]string{"-l", "JavaScript", "-e", script}, managedPlaywrightMacScriptTimeout); err != nil {
		return errPage
	}
	return nil
}

// Fixed loopback destination, no proxy, cookies, redirect, remote script,
// arbitrary CDP commands or raw browser errors in the response.
func chromiumRequest(ctx context.Context, port int, path string) ([]byte, error) {
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 1500 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://127.0.0.1:%d%s", port, path), nil)
	if err != nil {
		return nil, errPage
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, errPage
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errPage
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil || len(data) >= 1<<20 {
		return nil, errPage
	}
	return data, nil
}

// ForgetSignIn tolerates a browser that has already exited. A late answer
// must never release the pin on a newer request.
func ForgetSignIn(dir, key, id string) {
	if !localComponent(key) || id == "" {
		return
	}
	_ = WithManagedPlaywrightStateLock(dir, key, func() error {
		s, err := ReadManagedPlaywrightState(dir, key)
		if err != nil || s.SignInCardID != id {
			return err
		}
		s.SignInCardID = ""
		return writeManagedPlaywrightStateFor(dir, key, s)
	})
}
