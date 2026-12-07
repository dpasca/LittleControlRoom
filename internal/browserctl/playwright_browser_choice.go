package browserctl

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

const playwrightBrowserExecutableEnv = "LCR_PLAYWRIGHT_BROWSER_EXECUTABLE"

type browserExecutableCandidate struct {
	Path     string
	BundleID string
}

// ManagedPlaywrightBrowser binds the executable or channel to the profile that
// it may open. Use the selected profile key for state, locking, and cleanup.
type ManagedPlaywrightBrowser struct {
	Executable string
	Channel    string
	ProfileKey string
}

const playwrightMediaBrowserEnv = "LCR_PLAYWRIGHT_MEDIA_BROWSER"

func SelectManagedPlaywrightBrowser(cfg BrowserSessionConfig) ManagedPlaywrightBrowser {
	return selectManagedPlaywrightBrowser(cfg, false)
}

func selectManagedPlaywrightBrowser(cfg BrowserSessionConfig, legacyWorker bool) ManagedPlaywrightBrowser {
	browser := ManagedPlaywrightBrowser{ProfileKey: strings.TrimSpace(cfg.ProfileKey)}
	for _, path := range []string{os.Getenv(playwrightBrowserExecutableEnv), cfg.BrowserPath} {
		if path = strings.TrimSpace(path); path != "" {
			browser.Executable = path
			return browser
		}
	}
	for _, channel := range []string{os.Getenv("LCR_PLAYWRIGHT_BROWSER_CHANNEL"), cfg.BrowserChannel} {
		if channel = strings.TrimSpace(channel); channel != "" {
			browser.Channel = channel
			return browser
		}
	}
	mode := cfg.LaunchMode.Normalize()
	if mode == ManagedLaunchModeHeadless {
		return browser
	}

	// An existing profile may contain cookies tied to the old browser's
	// encryption or be incompatible with a later downgrade. Keep existing
	// profiles on their original launch path unless the operator opts in.
	media := strings.TrimSpace(os.Getenv(playwrightMediaBrowserEnv))
	if browser.ProfileKey != "" && media != "0" {
		if candidate := findInstalledMediaBrowser(); candidate.Path != "" {
			mediaKey := browser.ProfileKey + "-" + candidate.ProfileSuffix
			if media == "1" || hasExistingPlaywrightProfile(cfg.DataDir, mediaKey) ||
				!hasExistingPlaywrightProfile(cfg.DataDir, browser.ProfileKey) {
				browser.Executable = candidate.Path
				browser.ProfileKey = mediaKey
				return browser
			}
		}
	}
	if !legacyWorker || mode == ManagedLaunchModeBackground {
		browser.Executable = legacyInteractiveBrowserExecutable()
	}
	// The worker historically tries Chrome's channel when it has no path.
	if legacyWorker && browser.Executable == "" {
		browser.Channel = "chrome"
	}
	return browser
}

func (b ManagedPlaywrightBrowser) CompatibilityExecutable(mode ManagedLaunchMode) string {
	if b.Executable != "" {
		return b.Executable
	}
	if b.Channel == "" && mode.Normalize() == ManagedLaunchModeHeadless {
		return installedPlaywrightChromiumExecutable()
	}
	return ""
}

func hasExistingPlaywrightProfile(dataDir, key string) bool {
	profile, err := os.Open(managedPlaywrightProfileDir(EffectiveDataDir(dataDir), key))
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	defer profile.Close()
	names, err := profile.Readdirnames(1)
	return len(names) != 0 || !errors.Is(err, io.EOF)
}

type mediaBrowserCandidate struct {
	Path          string
	ProfileSuffix string
}

var findInstalledMediaBrowser = func() mediaBrowserCandidate {
	return installedMediaBrowser(runtime.GOOS, func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
	})
}

func installedMediaBrowser(goos string, executableExists func(string) bool) mediaBrowserCandidate {
	var candidates []mediaBrowserCandidate
	switch goos {
	case "darwin":
		candidates = []mediaBrowserCandidate{
			{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "chrome"},
			{"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge", "edge"},
			{"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser", "brave"},
		}
	case "linux":
		candidates = []mediaBrowserCandidate{
			{"/usr/bin/google-chrome", "chrome"},
			{"/usr/bin/google-chrome-stable", "chrome"},
			{"/usr/bin/microsoft-edge", "edge"},
			{"/usr/bin/microsoft-edge-stable", "edge"},
			{"/usr/bin/brave-browser", "brave"},
		}
	}
	for _, candidate := range candidates {
		if executableExists(candidate.Path) {
			return candidate
		}
	}
	return mediaBrowserCandidate{}
}

func legacyInteractiveBrowserExecutable() string {
	if path := installedPlaywrightChromiumExecutable(); path != "" {
		return path
	}
	for _, path := range defaultInteractiveBrowserExecutables() {
		if fileExists(path) {
			return path
		}
	}
	return ""
}

func installedPlaywrightChromiumExecutable() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	for _, path := range playwrightChromiumExecutableCandidates(home, runtime.GOOS) {
		if fileExists(path) {
			return path
		}
	}
	return ""
}

func playwrightChromiumExecutableCandidates(home, goos string) []string {
	home = strings.TrimSpace(home)
	if home == "" {
		return nil
	}
	var pattern string
	switch goos {
	case "darwin":
		pattern = filepath.Join(home, "Library", "Caches", "ms-playwright", "chromium-*", "chrome-mac", "Chromium.app", "Contents", "MacOS", "Chromium")
	case "linux":
		pattern = filepath.Join(home, ".cache", "ms-playwright", "chromium-*", "chrome-linux", "chrome")
	case "windows":
		pattern = filepath.Join(home, "AppData", "Local", "ms-playwright", "chromium-*", "chrome-win", "chrome.exe")
	default:
		return nil
	}
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		return nil
	}
	sort.Slice(matches, func(i, j int) bool {
		left := playwrightChromiumRevision(matches[i])
		right := playwrightChromiumRevision(matches[j])
		if left != right {
			return left > right
		}
		return matches[i] > matches[j]
	})
	return matches
}

func playwrightChromiumRevision(path string) int {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if !strings.HasPrefix(part, "chromium-") {
			continue
		}
		revision, err := strconv.Atoi(strings.TrimPrefix(part, "chromium-"))
		if err == nil {
			return revision
		}
	}
	return 0
}

func defaultInteractiveBrowserExecutables() []string {
	candidates := defaultInteractiveBrowserCandidates(runtime.GOOS)
	if runtime.GOOS == "darwin" {
		candidates = prioritizeNonDefaultBrowser(candidates, detectMacDefaultBrowserBundleID())
	}
	paths := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		paths = append(paths, candidate.Path)
	}
	return paths
}

func defaultInteractiveBrowserCandidates(goos string) []browserExecutableCandidate {
	if goos == "darwin" {
		return []browserExecutableCandidate{
			{Path: "/Applications/Chromium.app/Contents/MacOS/Chromium", BundleID: "org.chromium.Chromium"},
			{Path: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", BundleID: "com.google.Chrome"},
			{Path: "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser", BundleID: "com.brave.browser"},
		}
	}
	return nil
}

func prioritizeNonDefaultBrowser(candidates []browserExecutableCandidate, defaultBundleID string) []browserExecutableCandidate {
	defaultBundleID = strings.TrimSpace(strings.ToLower(defaultBundleID))
	if defaultBundleID == "" || len(candidates) < 2 {
		return candidates
	}
	var nonDefault []browserExecutableCandidate
	var defaults []browserExecutableCandidate
	for _, candidate := range candidates {
		if strings.ToLower(strings.TrimSpace(candidate.BundleID)) == defaultBundleID {
			defaults = append(defaults, candidate)
		} else {
			nonDefault = append(nonDefault, candidate)
		}
	}
	return append(nonDefault, defaults...)
}

var detectMacDefaultBrowserBundleID = func() string {
	output, err := exec.Command("defaults", "read", "com.apple.LaunchServices/com.apple.launchservices.secure", "LSHandlers").Output()
	if err != nil {
		return ""
	}
	return parseMacDefaultBrowserBundleID(string(output))
}

func parseMacDefaultBrowserBundleID(output string) string {
	blocks := strings.Split(output, "},")
	for _, scheme := range []string{"https", "http"} {
		for _, block := range blocks {
			if !strings.Contains(block, "LSHandlerURLScheme = "+scheme+";") {
				continue
			}
			for _, line := range strings.Split(block, "\n") {
				line = strings.TrimSpace(line)
				if !strings.HasPrefix(line, "LSHandlerRoleAll = ") {
					continue
				}
				value := strings.TrimSpace(strings.TrimPrefix(line, "LSHandlerRoleAll = "))
				value = strings.Trim(value, `";`)
				if value != "" {
					return value
				}
			}
		}
	}
	return ""
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
