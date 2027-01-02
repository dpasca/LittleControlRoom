package browserctl

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lcroom/internal/model"
)

func TestVerifiedSignInPage(t *testing.T) {
	dir := t.TempDir()
	const page = "https://login.example.test/account"
	paths, err := ManagedPlaywrightPathsFor(dir, "claude_code", dir, "login", "profile", ManagedLaunchModeBackground)
	if err != nil {
		t.Fatal(err)
	}
	state := ManagedPlaywrightState{Provider: "claude_code", ProjectPath: dir, SessionKey: "login", ProfileKey: "profile", BrowserPID: os.Getpid(), MCPPID: 42, LaunchMode: ManagedLaunchModeBackground, Policy: DefaultPolicy(), Hidden: true}
	if err = WriteManagedPlaywrightState(paths, state); err != nil {
		t.Fatal(err)
	}
	const one = `[{"type":"page","id":"A123","url":"https://login.example.test/account?nonce=secret"}]`
	var listing atomic.Value
	listing.Store(one)
	var activates atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json/list":
			fmt.Fprint(w, listing.Load().(string))
		case "/json/activate/A123":
			activates.Add(1)
			fmt.Fprint(w, "Target activated")
		default:
			t.Error("unexpected request", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	runner := managedPlaywrightMacScriptRunner
	defer func() { managedPlaywrightMacScriptRunner = runner }()
	managedPlaywrightMacScriptRunner = func(args []string, timeout time.Duration) error { return errors.New("window minimized") }
	original := managedPlaywrightStateRevealer
	defer func() { managedPlaywrightStateRevealer = original }()
	visits := 0
	var saved string
	check := signInCheck{ctx: t.Context(), block: model.HumanBlock{Key: "login", Project: dir, Provider: "claude_code", URL: page, CardID: "card_test"}, port: func(string, ManagedPlaywrightState) int { return server.Listener.Addr().(*net.TCPAddr).Port }, confirm: func(fp string) error {
		visits++
		saved = fp
		return nil
	}}
	run := func() error {
		check.fingerprint = saved
		_, err := revealManagedPlaywrightSession(dir, "login", &check)
		return err
	}
	managedPlaywrightStateRevealer = func(ManagedPlaywrightState) error { return errors.New("window unavailable") }
	if run() == nil || visits != 0 {
		t.Fatal("failed reveal posted a card")
	}
	managedPlaywrightStateRevealer = func(s ManagedPlaywrightState) error {
		if s.Hidden {
			t.Fatal("still hidden")
		}
		listing.Store(strings.Replace(one, "secret", "different", 1))
		return nil
	}
	if run() == nil || visits != 0 {
		t.Fatal("navigation during reveal")
	}
	listing.Store(one)
	managedPlaywrightStateRevealer = func(ManagedPlaywrightState) error { return nil }
	if run() == nil || visits != 0 {
		t.Fatal("minimized window was accepted")
	}
	managedPlaywrightMacScriptRunner = func(args []string, timeout time.Duration) error {
		if !strings.Contains(args[3], "kCGWindowListOptionOnScreenOnly") {
			t.Fatal("no visibility verification")
		}
		return nil
	}
	if err = run(); err != nil || visits != 1 || len(saved) != 64 || strings.Contains(saved, "secret") {
		t.Fatal(visits, err)
	}
	if state, hidden, err := RequestManagedPlaywrightSessionHide(dir, "login"); err != nil || hidden || state.Hidden {
		t.Fatal("unrelated submission hid browser", err)
	}
	if err = run(); err != nil || visits != 2 {
		t.Fatal("reopen", err)
	}
	before := activates.Load()
	for _, bad := range []string{"[]", "{", strings.Replace(one, "A123", "FF", 1), strings.Replace(one, "secret", "changed", 1), strings.Replace(one, "account", "elsewhere", 1), one[:len(one)-1] + "," + one[1:]} {
		listing.Store(bad)
		if run() == nil || visits != 2 || activates.Load() != before {
			t.Fatal("accepted replaced, wrong or ambiguous tab")
		}
	}
	listing.Store(one)
	for _, change := range []func(*ManagedPlaywrightState){
		func(s *ManagedPlaywrightState) { s.LaunchMode = ManagedLaunchModeHeadless },
		func(s *ManagedPlaywrightState) { s.ProjectPath = "/wrong" },
		func(s *ManagedPlaywrightState) { s.Provider = "codex" },
		func(s *ManagedPlaywrightState) { s.BrowserPID++ },
		func(s *ManagedPlaywrightState) { s.ProfileKey = "changed" },
		func(s *ManagedPlaywrightState) { s.UpdatedAt = time.Now().Add(-time.Minute) },
	} {
		other := state.Normalize()
		other.UpdatedAt = time.Now()
		other.SignInCardID = check.block.CardID
		change(&other)
		if err := check.check(dir, other, true); err == nil {
			t.Fatal("accepted stale or wrong browser")
		}
	}
	if signInPort(dir, state) != 0 {
		t.Fatal("unverified process accepted")
	}
	other, err := ManagedPlaywrightPathsFor(dir, "claude_code", dir, "competing", "different", ManagedLaunchModeBackground)
	if err != nil {
		t.Fatal(err)
	}
	competing := state
	competing.SessionKey, competing.ProfileKey = "competing", "different"
	if err = WriteManagedPlaywrightState(other, competing); err != nil {
		t.Fatal(err)
	}
	if _, err = MarkManagedPlaywrightStateRevealed(dir, "competing"); err != nil {
		t.Fatal(err)
	}
	if run() == nil || activates.Load() != before {
		t.Fatal("stole another session's foreground")
	}
	if _, err = MarkManagedPlaywrightStateRevealed(dir, "login"); err != nil {
		t.Fatal(err)
	}
	ForgetSignIn(dir, "login", "card_older")
	if _, hidden, _ := RequestManagedPlaywrightSessionHide(dir, "login"); hidden {
		t.Fatal("wrong card cleared pin")
	}
	ForgetSignIn(dir, "login", "card_test")
	if run() == nil || activates.Load() != before {
		t.Fatal("stale click reactivated an answered card")
	}
	if _, hidden, err := RequestManagedPlaywrightSessionHide(dir, "login"); !hidden || err != nil {
		t.Fatal("settled browser did not release", err)
	}
}
