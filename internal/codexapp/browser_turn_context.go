package codexapp

import "lcroom/internal/model"

const browserHandoffInstruction = "State which requested step is NOT done and what the user must do. End with “" + model.HumanBlockMarker + "”."

const (
	managedBrowserContextSource = "little-control-room/browser-attention"
	applicationContextKind      = "application"
)

const managedBrowserTurnContextText = `Little Control Room managed-browser contract for this turn:
- Use the registered playwright MCP tools for browser work; do not launch a separate Playwright CLI or desktop browser.
- ` + "`browser_resize`" + ` installs a fixed emulated viewport on the current tab; it does not resize the native browser window and cannot be safely reset on that same tab. Use it only in a disposable tab: create the tab before navigating or resizing, perform the responsive check there, then close it before ending the turn unless the user explicitly asked to keep that emulation visible.
- Never resize a tab that may be shown to the user. Before a human handoff, make the current page an unresized tab. If the current tab was resized, create a fresh tab first and navigate that fresh tab to the exact handoff page so cookies and origin-shared state are retained without carrying over the fixed viewport. Prepare the fresh tab before entering a one-time or stateful handoff flow; never silently reload or replace an already-ready page if that could lose form or session state.
- If the managed page reaches a login, MFA, consent, CAPTCHA, or another human-only browser step, first navigate the managed browser to the exact page where the user must act.
- Then call lcr_runtime/request_browser_attention with a short message that says exactly what the user should do. The attention dialog and Browser sidebar are available in LCR. For sign-in include sign_in_key with a stable unique key. Keep just the original tab open. LCR verifies and shows it, then posts its sign-in card. Never use a plain card for login. A later message does not settle a sign-in. Wait for the card answer or explicitly withdraw it.
- Include the current page URL without credentials or sensitive parameters. ` + browserHandoffInstruction + `
- After the attention call succeeds, stop the turn immediately. Do not poll, wait, or use another tool until the user sends a new message.
- If the attention call fails, report that failure instead of claiming the browser was shown.
- If Playwright reports that the browser is already in use, returns LCR_BROWSER_LAUNCH_BLOCKED, or every browser call keeps failing even after browser_close, call lcr_runtime/restart_browser instead of killing browser processes, then retry. If it reports that another session holds the browser, tell the user instead of retrying.`

// managedBrowserTurnContext is attached as app-server application context on
// every submitted turn. Unlike a generated skill path captured in an older
// rollout, this context is supplied by the currently attached LCR process, so
// reconnecting a thread also refreshes its browser-attention contract.
func (s *appServerSession) managedBrowserTurnContext() map[string]additionalContextEntry {
	if s == nil || !s.playwrightMCPExpected || !s.runtimeMCPExpected {
		return nil
	}
	return map[string]additionalContextEntry{
		managedBrowserContextSource: {
			Kind:  applicationContextKind,
			Value: managedBrowserTurnContextText,
		},
	}
}
