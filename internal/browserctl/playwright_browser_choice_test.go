package browserctl

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPlaywrightChromiumExecutableCandidatesPreferNewestRevision(t *testing.T) {
	home := t.TempDir()
	older := fakePlaywrightChromiumExecutable(t, home, "darwin", "1194")
	newer := fakePlaywrightChromiumExecutable(t, home, "darwin", "1201")

	got := playwrightChromiumExecutableCandidates(home, "darwin")
	if len(got) < 2 {
		t.Fatalf("candidates = %#v, want at least two", got)
	}
	if got[0] != newer || got[1] != older {
		t.Fatalf("candidates = %#v, want newest first then older", got)
	}
}

func TestManagedPlaywrightBrowserProtectsLegacyProfile(t *testing.T) {
	dataDir := t.TempDir()
	home := t.TempDir()
	chromium := fakePlaywrightChromiumExecutable(t, home, runtime.GOOS, "1201")
	if chromium == "" {
		t.Skipf("no Playwright Chromium candidate path for %s", runtime.GOOS)
	}
	t.Setenv("HOME", home)
	t.Setenv(playwrightBrowserExecutableEnv, "")
	t.Setenv("LCR_PLAYWRIGHT_BROWSER_CHANNEL", "")
	t.Setenv(playwrightMediaBrowserEnv, "")
	stubInstalledMediaBrowser(t, mediaBrowserCandidate{"/test/chrome", "chrome"})
	cfg := BrowserSessionConfig{DataDir: dataDir, ProfileKey: "project", LaunchMode: ManagedLaunchModeBackground}
	media := ManagedPlaywrightBrowser{Executable: "/test/chrome", ProfileKey: "project-chrome"}
	legacy := ManagedPlaywrightBrowser{Executable: chromium, ProfileKey: "project"}

	if got := SelectManagedPlaywrightBrowser(cfg); got != media {
		t.Fatalf("new background browser = %+v, want %+v", got, media)
	}
	cfg.LaunchMode = ManagedLaunchModeHeaded
	if got := SelectManagedPlaywrightBrowser(cfg); got != media {
		t.Fatalf("new headed browser = %+v, want %+v", got, media)
	}
	profile := writeProfileMarker(t, dataDir, "project")
	if got := SelectManagedPlaywrightBrowser(cfg); got != legacy {
		t.Fatalf("existing headed browser = %+v, want %+v", got, legacy)
	}
	t.Setenv(playwrightMediaBrowserEnv, "1")
	if got := SelectManagedPlaywrightBrowser(cfg); got != media {
		t.Fatalf("opt-in browser = %+v, want %+v", got, media)
	}
	writeProfileMarker(t, dataDir, "project-chrome")
	t.Setenv(playwrightMediaBrowserEnv, "")
	if got := SelectManagedPlaywrightBrowser(cfg); got != media {
		t.Fatalf("returning media browser = %+v, want %+v", got, media)
	}
	t.Setenv(playwrightMediaBrowserEnv, "0")
	if got := SelectManagedPlaywrightBrowser(cfg); got != legacy {
		t.Fatalf("legacy opt-out browser = %+v, want %+v", got, legacy)
	}
	if raw, err := os.ReadFile(profile); err != nil || string(raw) != "legacy data" {
		t.Fatalf("legacy profile marker = %q, %v", raw, err)
	}
	t.Setenv(playwrightMediaBrowserEnv, "1")
	cfg.LaunchMode = ManagedLaunchModeHeadless
	got := SelectManagedPlaywrightBrowser(cfg)
	if got != (ManagedPlaywrightBrowser{ProfileKey: "project"}) ||
		got.CompatibilityExecutable(cfg.LaunchMode) != chromium {
		t.Fatalf("headless browser = %+v, compatibility executable = %q", got, got.CompatibilityExecutable(cfg.LaunchMode))
	}
	cfg.LaunchMode = ManagedLaunchModeBackground
	stubInstalledMediaBrowser(t, mediaBrowserCandidate{})
	if got := SelectManagedPlaywrightBrowser(cfg); got != legacy {
		t.Fatalf("browser without media executable = %+v, want %+v", got, legacy)
	}
}

func TestSelectManagedPlaywrightBrowserHonorsOverrides(t *testing.T) {
	stubInstalledMediaBrowser(t, mediaBrowserCandidate{"/test/chrome", "chrome"})
	t.Setenv(playwrightMediaBrowserEnv, "1")
	t.Setenv(playwrightBrowserExecutableEnv, "/test/env-browser")
	t.Setenv("LCR_PLAYWRIGHT_BROWSER_CHANNEL", "msedge")
	cfg := BrowserSessionConfig{
		DataDir: t.TempDir(), ProfileKey: "project", LaunchMode: ManagedLaunchModeBackground,
		BrowserPath: "/test/config-browser", BrowserChannel: "chrome",
	}
	for _, want := range []ManagedPlaywrightBrowser{
		{Executable: "/test/env-browser", ProfileKey: "project"},
		{Executable: "/test/config-browser", ProfileKey: "project"},
		{Channel: "msedge", ProfileKey: "project"},
		{Channel: "chrome", ProfileKey: "project"},
	} {
		if got := SelectManagedPlaywrightBrowser(cfg); got != want {
			t.Fatalf("overridden browser = %+v, want %+v", got, want)
		}
		switch want.Executable {
		case "/test/env-browser":
			t.Setenv(playwrightBrowserExecutableEnv, "")
		case "/test/config-browser":
			cfg.BrowserPath = ""
		default:
			t.Setenv("LCR_PLAYWRIGHT_BROWSER_CHANNEL", "")
		}
	}
}

func TestInstalledMediaBrowserPrefersChromeThenEdgeThenBrave(t *testing.T) {
	candidates := []mediaBrowserCandidate{
		{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "chrome"},
		{"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge", "edge"},
		{"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser", "brave"},
	}
	exists := map[string]bool{
		candidates[0].Path: true,
		candidates[1].Path: true,
		candidates[2].Path: true,
	}
	for _, want := range candidates {
		got := installedMediaBrowser("darwin", func(path string) bool { return exists[path] })
		if got != want {
			t.Fatalf("installed browser = %+v, want %+v", got, want)
		}
		delete(exists, want.Path)
	}
}

func stubInstalledMediaBrowser(t *testing.T, candidate mediaBrowserCandidate) {
	t.Helper()
	old := findInstalledMediaBrowser
	findInstalledMediaBrowser = func() mediaBrowserCandidate { return candidate }
	t.Cleanup(func() { findInstalledMediaBrowser = old })
}

func writeProfileMarker(t *testing.T, dataDir, key string) string {
	t.Helper()
	dir := managedPlaywrightProfileDir(dataDir, key)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "Local State")
	if err := os.WriteFile(path, []byte("legacy data"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPrioritizeNonDefaultBrowserMovesDefaultToEnd(t *testing.T) {
	candidates := []browserExecutableCandidate{
		{Path: "chromium", BundleID: "org.chromium.Chromium"},
		{Path: "chrome", BundleID: "com.google.Chrome"},
		{Path: "brave", BundleID: "com.brave.browser"},
	}

	got := prioritizeNonDefaultBrowser(candidates, "com.google.Chrome")
	if got[0].Path != "chromium" || got[1].Path != "brave" || got[2].Path != "chrome" {
		t.Fatalf("prioritized candidates = %#v, want default Chrome moved to end", got)
	}
}

func TestParseMacDefaultBrowserBundleIDPrefersHTTPS(t *testing.T) {
	output := `
(
    {
        LSHandlerRoleAll = "com.example.http";
        LSHandlerURLScheme = http;
    },
    {
        LSHandlerRoleAll = "com.brave.browser";
        LSHandlerURLScheme = https;
    }
)
`
	got := parseMacDefaultBrowserBundleID(output)
	if got != "com.brave.browser" {
		t.Fatalf("parseMacDefaultBrowserBundleID() = %q, want Brave bundle id", got)
	}
}

func fakePlaywrightChromiumExecutable(t *testing.T, home, goos, revision string) string {
	t.Helper()
	var path string
	switch goos {
	case "darwin":
		path = filepath.Join(home, "Library", "Caches", "ms-playwright", "chromium-"+revision, "chrome-mac", "Chromium.app", "Contents", "MacOS", "Chromium")
	case "linux":
		path = filepath.Join(home, ".cache", "ms-playwright", "chromium-"+revision, "chrome-linux", "chrome")
	case "windows":
		path = filepath.Join(home, "AppData", "Local", "ms-playwright", "chromium-"+revision, "chrome-win", "chrome.exe")
	default:
		return ""
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
