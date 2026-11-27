package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"lcroom/internal/browserctl"
)

var (
	managedBrowserStateReader                = browserctl.ReadManagedPlaywrightState
	managedBrowserSessionRevealer            = browserctl.RevealManagedPlaywrightSession
	managedBrowserLister                     = browserctl.ListManagedBrowsers
	managedBrowserCloser                     = browserctl.CloseManagedBrowser
	managedBrowserSessionRestarter           = browserctl.RestartManagedPlaywrightSessionBrowser
	browserStdout                  io.Writer = os.Stdout
	browserStderr                  io.Writer = os.Stderr
)

func runBrowser(args []string) int {
	if len(args) == 0 {
		printBrowserUsage()
		return 2
	}

	action := strings.TrimSpace(strings.ToLower(args[0]))
	switch action {
	case "status", "reveal", "list", "close", "restart":
	default:
		fmt.Fprintf(browserStderr, "browser command error: unknown action %q\n", action)
		printBrowserUsage()
		return 2
	}

	fs := flag.NewFlagSet("browser "+action, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dataDir := fs.String("data-dir", browserctl.DefaultDataDir(), "LCR data dir")
	sessionKey := fs.String("session-key", "", "managed browser session key")
	pid := fs.Int("pid", 0, "managed browser process id")
	if err := fs.Parse(args[1:]); err != nil {
		fmt.Fprintf(browserStderr, "browser command error: %v\n", err)
		return 2
	}
	switch action {
	case "list":
		browsers, err := managedBrowserLister(*dataDir)
		if err != nil {
			fmt.Fprintf(browserStderr, "browser list failed: %v\n", err)
			return 1
		}
		if browsers == nil {
			browsers = []browserctl.ManagedBrowserInstance{}
		}
		return writeBrowserJSON("browser list", browsers)
	case "close":
		if *pid <= 0 {
			fmt.Fprintln(browserStderr, "browser command error: --pid is required")
			return 2
		}
		result, err := managedBrowserCloser(*dataDir, *pid)
		if err != nil {
			fmt.Fprintf(browserStderr, "browser close failed: %v\n", err)
			return 1
		}
		return writeBrowserJSON("browser close", result)
	}
	if strings.TrimSpace(*sessionKey) == "" {
		fmt.Fprintln(browserStderr, "browser command error: --session-key is required")
		return 2
	}

	switch action {
	case "restart":
		result, err := managedBrowserSessionRestarter(*dataDir, *sessionKey)
		if err != nil {
			fmt.Fprintf(browserStderr, "browser restart failed: %v\n", err)
			return 1
		}
		return writeBrowserJSON("browser restart", result)
	case "status":
		state, err := managedBrowserStateReader(*dataDir, *sessionKey)
		if err != nil {
			fmt.Fprintf(browserStderr, "browser status failed: %v\n", err)
			return 1
		}
		payload, err := json.MarshalIndent(state.Normalize(), "", "  ")
		if err != nil {
			fmt.Fprintf(browserStderr, "browser status failed: %v\n", err)
			return 1
		}
		var out bytes.Buffer
		out.Write(payload)
		out.WriteByte('\n')
		_, _ = browserStdout.Write(out.Bytes())
		return 0
	case "reveal":
		if _, err := managedBrowserSessionRevealer(*dataDir, *sessionKey); err != nil {
			fmt.Fprintf(browserStderr, "browser reveal failed: %v\n", err)
			return 1
		}
		fmt.Fprintf(browserStdout, "revealed managed browser session %s\n", strings.TrimSpace(*sessionKey))
		return 0
	default:
		printBrowserUsage()
		return 2
	}
}

func writeBrowserJSON(label string, value any) int {
	payload, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		fmt.Fprintf(browserStderr, "%s failed: %v\n", label, err)
		return 1
	}
	_, _ = browserStdout.Write(append(payload, '\n'))
	return 0
}

func printBrowserUsage() {
	fmt.Fprintln(browserStderr, "Usage: lcroom browser <status|reveal|restart> --session-key <key> [--data-dir <dir>]")
	fmt.Fprintln(browserStderr, "       lcroom browser list [--data-dir <dir>]")
	fmt.Fprintln(browserStderr, "       lcroom browser close --pid <pid> [--data-dir <dir>]")
}
