package codexslash

import (
	"fmt"
	"strconv"
	"strings"

	"lcroom/internal/slashcmd"
)

type Kind string

const (
	KindCollab         Kind = "collab"
	KindWakeups        Kind = "wakeups"
	KindDeliveries     Kind = "deliveries"
	KindNew            Kind = "new"
	KindResume         Kind = "resume"
	KindStatus         Kind = "status"
	KindShowStatus     Kind = "show-status"
	KindModel          Kind = "model"
	KindFast           Kind = "fast"
	KindOutputStyle    Kind = "style"
	KindReconnect      Kind = "reconnect"
	KindImageReview    Kind = "image-review"
	KindHandoff        Kind = "handoff"
	KindLCAgentHandoff Kind = "lcagent-handoff"
	KindPause          Kind = "pause"
	KindCheckpoint     Kind = "checkpoint"
	KindCompact        Kind = "compact"
	KindContext        Kind = "context"
	KindReview         Kind = "review"
	KindDevLCReview    Kind = "dev-lcreview"
	KindPermissions    Kind = "permissions"
	KindChat           Kind = "chat"
	KindSkills         Kind = "skills"
	KindGoal           Kind = "goal"
	KindSettings       Kind = "settings"
	KindTerminal       Kind = "terminal"
)

type Spec = slashcmd.Spec

type Suggestion = slashcmd.Suggestion

type GoalAction string

const (
	GoalActionShow   GoalAction = "show"
	GoalActionSet    GoalAction = "set"
	GoalActionPause  GoalAction = "pause"
	GoalActionResume GoalAction = "resume"
	GoalActionClear  GoalAction = "clear"
)

type Invocation struct {
	Kind                Kind
	ImageReviewMode     string
	FastMode            string
	OutputStyle         string
	Prompt              string
	SessionID           string
	PermissionLevel     string
	PermissionMode      string
	PermissionAction    string
	PermissionRule      string
	PermissionRemove    bool
	GoalAction          GoalAction
	GoalObjective       string
	GoalTokenBudget     *int64
	CompactInstructions string
	HandoffNote         string
	Canonical           string
}

var specs = []Spec{
	{Name: "new", Usage: "/new [prompt]", Summary: "Start a fresh embedded session for this project"},
	{Name: "resume", Usage: "/resume [session-id]", Summary: "Resume a different embedded session for this project, or pick one when no session ID is given"},
	{Name: "sessions", Usage: "/sessions [session-id]", Summary: "Pick from this project's saved embedded sessions"},
	{Name: "session", Usage: "/session [session-id]", Summary: "Alias for /resume", Hidden: true},
	{Name: "model", Usage: "/model", Summary: "Pick the model and reasoning for this session. Configure fresh-session defaults in Settings"},
	{Name: "status", Usage: "/status", Summary: "Show embedded session config, limits, and token usage"},
	{Name: "show-status", Usage: "/show-status", Summary: "Show embedded session config, limits, and token usage", Hidden: true},
	{Name: "dev-show-status", Usage: "/dev-show-status", Summary: "Show embedded session config, limits, and token usage", Hidden: true},
	{Name: "reconnect", Usage: "/reconnect", Summary: "Restart the embedded provider helper and reconnect to the current session"},
	{Name: "handoff", Usage: "/handoff [note]", Summary: "Choose an agent, model, and reasoning effort, then continue from a host-generated continuation brief"},
	{Name: "lcagent-handoff", Usage: "/lcagent-handoff [note]", Summary: "Choose an LCAgent model and reasoning effort for a fresh session with a host-generated continuation brief"},
	{Name: "pause", Usage: "/pause", Summary: "Interrupt the active turn locally without sending another model request"},
	{Name: "checkpoint", Usage: "/checkpoint [note]", Summary: "Interrupt Claude Code's active tools and request a progress and job-ownership report"},
	{Name: "suspend", Usage: "/suspend", Summary: "Alias for /pause", Hidden: true},
	{Name: "compact", Usage: "/compact [instructions]", Summary: "Compact conversation history, optionally preserving a specific focus"},
	{Name: "context", Usage: "/context", Summary: "Show current context use and the model context window"},
	{Name: "review", Usage: "/review", Summary: "Ask embedded Codex to review uncommitted changes"},
	{Name: "dev-lcreview", Usage: "/dev-lcreview", Summary: "Add an LCAgent trace-quality review TODO to the Little Control Room project", Hidden: true},
	{Name: "permissions", Usage: "/permissions [off|low|medium]", Summary: "Show or change LCAgent permission level for this session"},
	{Name: "chat", Usage: "/chat", Summary: "Open Chat over the main dashboard"},
	{Name: "help", Usage: "/help", Summary: "Alias for /chat", Hidden: true},
	{Name: "skills", Usage: "/skills", Summary: "Manage agent skills, MCP connections, and native plugins"},
	{Name: "integrations", Usage: "/integrations", Summary: "Manage agent skills, MCP connections, and native plugins"},
	{Name: "goal", Usage: "/goal [status|pause|resume|clear|stop|objective] [--budget N]", Summary: "Show, set, pause, resume, or clear the embedded Codex goal"},
	{Name: "collab", Usage: "/collab", Summary: "View or revoke LCR permissions and message collaboration"},
	{Name: "wakeups", Usage: "/wakeups", Summary: "View or cancel this project's scheduled wakeups"},
	{Name: "deliveries", Usage: "/deliveries", Summary: "View engineer delivery approvals, queued messages and recent outcomes"},
	{Name: "settings", Usage: "/settings", Summary: "Open app settings for this embedded provider"},
	{Name: "terminal", Usage: "/terminal", Summary: "Open a system terminal in this project's folder"},
	{Name: "image-review", Usage: "/image-review [on|off]", Summary: "Explicitly enable or disable external API image review for this Codex session only"},
	{Name: "fast", Usage: "/fast [on|off|status]", Summary: "Inspect or change shared Codex fast mode (higher usage, two-hour limit)"},
	{Name: "style", Usage: "/style [name|default]", Summary: "Show or change the Claude Code output style used from the next prompt"},
	{Name: "output-style", Usage: "/output-style [name|default]", Summary: "Alias for /style", Hidden: true},
}

// OutputStyleSuggestionsForInput returns style-name completions when input is
// a /style command with discovered names to offer. The false return means the
// caller should keep the generic suggestions, so a non-Claude pane and an
// unrelated command are both left untouched.
func OutputStyleSuggestionsForInput(input string, styles []slashcmd.Choice) ([]Suggestion, bool) {
	if len(styles) == 0 {
		return nil, false
	}
	trimmed := strings.TrimLeft(input, " \t\r\n")
	if !strings.HasPrefix(trimmed, "/") {
		return nil, false
	}
	body := strings.TrimSpace(strings.TrimPrefix(trimmed, "/"))
	if body == "" {
		return nil, false
	}
	name, rawArgs := slashcmd.SplitCommandBody(body)
	switch strings.ToLower(name) {
	case "style", "output-style":
	default:
		return nil, false
	}
	return OutputStyleSuggestions(rawArgs, styles), true
}

// OutputStyleSuggestions completes an output style name. Matching is
// case-insensitive for typing convenience while the inserted value keeps the
// style's exact name, which is what Claude Code requires: it matches style
// names case-sensitively and silently applies nothing for a wrong-case name.
func OutputStyleSuggestions(argPrefix string, styles []slashcmd.Choice) []Suggestion {
	argPrefix = strings.TrimSpace(argPrefix)
	lowered := strings.ToLower(argPrefix)
	// Once the typed argument is itself a complete style name, stop filtering.
	// Otherwise the list collapses to that one entry and Tab can only cycle
	// between it and the bare command, making every other style unreachable.
	for _, style := range styles {
		if strings.EqualFold(strings.TrimSpace(style.Value), lowered) {
			lowered = ""
			break
		}
	}
	out := []Suggestion{}
	seen := map[string]struct{}{}
	for _, style := range styles {
		name := strings.TrimSpace(style.Value)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		if lowered != "" && !strings.HasPrefix(strings.ToLower(name), lowered) {
			continue
		}
		summary := strings.TrimSpace(style.Summary)
		if summary == "" {
			summary = "Use the " + name + " output style from the next prompt"
		}
		out = append(out, Suggestion{
			Insert:  "/style " + name,
			Display: "/style " + name,
			Summary: summary,
		})
	}
	if len(out) > 0 {
		// Keep the bare command reachable so the status form stays available
		// once Tab starts cycling through concrete style names.
		return append(out, Suggestion{
			Insert:  "/style",
			Display: "/style",
			Summary: "Show the current output style and the styles found on disk",
		})
	}
	// With no discovered names, or nothing matching what was typed, keep the
	// command itself discoverable rather than showing an empty list.
	if _, ok := seen["default"]; !ok && (lowered == "" || strings.HasPrefix("default", lowered)) {
		out = append(out, Suggestion{
			Insert:  "/style default",
			Display: "/style default",
			Summary: "Return to Claude Code's standard responses from the next prompt",
		})
	}
	return append(out, Suggestion{
		Insert:  "/style",
		Display: "/style [name|default]",
		Summary: "Show the current Claude Code output style and the styles found on disk",
	})
}

func Specs() []Spec {
	out := make([]Spec, len(specs))
	copy(out, specs)
	return out
}

func Suggestions(input string) []Suggestion {
	trimmed := strings.TrimLeft(input, " \t\r\n")
	if trimmed == "" {
		trimmed = "/"
	}
	if !strings.HasPrefix(trimmed, "/") {
		return nil
	}

	body := strings.TrimSpace(strings.TrimPrefix(trimmed, "/"))
	if body == "" {
		return slashcmd.NameSuggestions(specs, "")
	}

	fields := strings.Fields(body)
	if len(fields) <= 1 && !strings.HasSuffix(trimmed, " ") {
		return slashcmd.NameSuggestions(specs, strings.ToLower(fields[0]))
	}

	switch strings.ToLower(fields[0]) {
	case "new":
		return []Suggestion{{
			Insert:  "/new",
			Display: "/new [prompt]",
			Summary: "Start a fresh embedded session; optional inline prompt opens the new session with that prompt",
		}}
	case "resume":
		return []Suggestion{resumeSuggestion("/resume")}
	case "sessions":
		return []Suggestion{resumeSuggestion("/sessions")}
	case "session":
		return []Suggestion{resumeSuggestion("/session")}
	case "fast":
		return []Suggestion{
			{Insert: "/fast status", Display: "/fast status", Summary: "Show shared Codex fast mode"},
			{Insert: "/fast on", Display: "/fast on", Summary: "Enable fast mode for two hours across Codex engineers; increases usage"},
			{Insert: "/fast off", Display: "/fast off", Summary: "Disable fast mode across Codex engineers"},
		}
	case "model":
		return []Suggestion{{
			Insert:  "/model",
			Display: "/model",
			Summary: "Choose the model and reasoning for this embedded session",
		}}
	case "style", "output-style":
		argPrefix := ""
		if len(fields) > 1 {
			argPrefix = fields[len(fields)-1]
		}
		return OutputStyleSuggestions(argPrefix, nil)
	case "status":
		return []Suggestion{{
			Insert:  "/status",
			Display: "/status",
			Summary: "Show embedded session config, limits, and token usage",
		}}
	case "show-status", "dev-show-status":
		return []Suggestion{{
			Insert:  "/show-status",
			Display: "/show-status",
			Summary: "Show embedded session config, limits, and token usage",
		}}
	case "image-review":
		return []Suggestion{
			{Insert: "/image-review on", Display: "/image-review on", Summary: "Enable external API image review for this Codex session only"},
			{Insert: "/image-review off", Display: "/image-review off", Summary: "Disable external image review and reconnect"},
		}
	case "reconnect":
		return []Suggestion{{
			Insert:  "/reconnect",
			Display: "/reconnect",
			Summary: "Restart the embedded provider helper and reconnect to the current session",
		}}
	case "handoff":
		return []Suggestion{{
			Insert:  "/handoff",
			Display: "/handoff [note]",
			Summary: "Choose an agent, model, and reasoning effort, then continue from a host-generated continuation brief",
		}}
	case "lcagent-handoff":
		return []Suggestion{{
			Insert:  "/lcagent-handoff",
			Display: "/lcagent-handoff [note]",
			Summary: "Choose a model and reasoning effort, then continue in a fresh LCAgent session",
		}}
	case "pause", "suspend":
		return []Suggestion{{
			Insert:  "/pause",
			Display: "/pause",
			Summary: "Interrupt the active turn locally without sending another model request",
		}}
	case "checkpoint":
		return []Suggestion{{Insert: "/checkpoint", Display: "/checkpoint [note]", Summary: "Interrupt Claude Code's active tools and request a progress and job-ownership report"}}
	case "compact":
		return []Suggestion{{
			Insert:  "/compact",
			Display: "/compact [instructions]",
			Summary: "Compact conversation history, optionally preserving a specific focus",
		}}
	case "context":
		return []Suggestion{{
			Insert:  "/context",
			Display: "/context",
			Summary: "Show current context use and the model context window",
		}}
	case "review":
		return []Suggestion{{
			Insert:  "/review",
			Display: "/review",
			Summary: "Ask embedded Codex to review uncommitted changes",
		}}
	case "dev-lcreview":
		return []Suggestion{{
			Insert:  "/dev-lcreview",
			Display: "/dev-lcreview",
			Summary: "Add an LCAgent trace-quality review TODO to the Little Control Room project",
		}}
	case "permissions", "permission", "perms":
		argPrefix := ""
		if len(fields) > 1 {
			argPrefix = strings.ToLower(fields[len(fields)-1])
		}
		return permissionSuggestions(argPrefix)
	case "chat", "help":
		return []Suggestion{{
			Insert:  "/chat",
			Display: "/chat",
			Summary: "Open Chat over the main dashboard",
		}}
	case "skills", "integrations":
		return []Suggestion{{
			Insert:  "/skills",
			Display: "/skills",
			Summary: "Manage agent skills, MCP connections, and native plugins",
		}}
	case "settings":
		return []Suggestion{{
			Insert:  "/settings",
			Display: "/settings",
			Summary: "Open app settings for this embedded provider",
		}}
	case "terminal":
		return []Suggestion{{
			Insert:  "/terminal",
			Display: "/terminal",
			Summary: "Open a system terminal in this project's folder",
		}}
	case "goal":
		argPrefix := ""
		if len(fields) > 1 {
			argPrefix = strings.ToLower(fields[len(fields)-1])
		}
		return goalSuggestions(argPrefix)
	default:
		return slashcmd.NameSuggestions(specs, strings.ToLower(fields[0]))
	}
}

func permissionSuggestions(argPrefix string) []Suggestion {
	choices := []struct {
		value   string
		insert  string
		display string
		summary string
	}{
		{value: "", insert: "/permissions", display: "/permissions", summary: "Show what Off, Low, and Medium allow in LCAgent"},
		{value: "off", insert: "/permissions off", display: "/permissions off", summary: "Deny file edits and allow only read-only commands"},
		{value: "low", insert: "/permissions low", display: "/permissions low", summary: "Allow project-local edits plus read-only and approved verification commands"},
		{value: "medium", insert: "/permissions medium", display: "/permissions medium", summary: "Allow workspace-contained commands without repeated approvals"},
	}
	out := make([]Suggestion, 0, len(choices))
	for _, choice := range choices {
		if argPrefix != "" && (choice.value == "" || !strings.HasPrefix(choice.value, argPrefix)) {
			continue
		}
		out = append(out, Suggestion{
			Insert:  choice.insert,
			Display: choice.display,
			Summary: choice.summary,
		})
	}
	return out
}

func goalSuggestions(argPrefix string) []Suggestion {
	choices := []struct {
		value   string
		insert  string
		display string
		summary string
	}{
		{
			value:   "",
			insert:  "/goal",
			display: "/goal",
			summary: "Show the current embedded Codex goal",
		},
		{
			value:   "status",
			insert:  "/goal status",
			display: "/goal status",
			summary: "Show the current embedded Codex goal",
		},
		{
			value:   "pause",
			insert:  "/goal pause",
			display: "/goal pause",
			summary: "Pause the current embedded Codex goal",
		},
		{
			value:   "resume",
			insert:  "/goal resume",
			display: "/goal resume",
			summary: "Resume the current paused embedded Codex goal",
		},
		{
			value:   "clear",
			insert:  "/goal clear",
			display: "/goal clear",
			summary: "Clear the current embedded Codex goal",
		},
		{
			value:   "stop",
			insert:  "/goal stop",
			display: "/goal stop",
			summary: "Interrupt the active goal turn and clear the embedded Codex goal",
		},
		{
			value:   "--budget",
			insert:  "/goal --budget ",
			display: "/goal --budget N objective",
			summary: "Set a goal with a token budget",
		},
	}
	out := make([]Suggestion, 0, len(choices))
	for _, choice := range choices {
		if argPrefix != "" && (choice.value == "" || !strings.HasPrefix(choice.value, argPrefix)) {
			continue
		}
		out = append(out, Suggestion{
			Insert:  choice.insert,
			Display: choice.display,
			Summary: choice.summary,
		})
	}
	return out
}

func Parse(input string) (Invocation, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return Invocation{}, fmt.Errorf("slash command required")
	}
	if !strings.HasPrefix(trimmed, "/") {
		return Invocation{}, fmt.Errorf("slash command must start with /")
	}

	body := strings.TrimSpace(strings.TrimPrefix(trimmed, "/"))
	if body == "" {
		return Invocation{}, fmt.Errorf("slash command required")
	}

	name, rawArgs := slashcmd.SplitCommandBody(body)
	switch strings.ToLower(name) {
	case "new":
		return Invocation{
			Kind:      KindNew,
			Prompt:    strings.TrimSpace(rawArgs),
			Canonical: slashcmd.CanonicalCommand("new", rawArgs),
		}, nil
	case "resume", "sessions", "session":
		sessionID := strings.TrimSpace(rawArgs)
		if len(strings.Fields(sessionID)) > 1 {
			return Invocation{}, fmt.Errorf("usage: /%s [session-id]", strings.ToLower(name))
		}
		return Invocation{
			Kind:      KindResume,
			SessionID: sessionID,
			Canonical: slashcmd.CanonicalCommand("resume", rawArgs),
		}, nil
	case "fast":
		mode := strings.ToLower(strings.TrimSpace(rawArgs))
		if mode == "" {
			mode = "status"
		}
		if mode != "on" && mode != "off" && mode != "status" {
			return Invocation{}, fmt.Errorf("usage: /fast [on|off|status]")
		}
		return Invocation{Kind: KindFast, FastMode: mode, Canonical: "/fast " + mode}, nil
	case "model":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /model")
		}
		return Invocation{
			Kind:      KindModel,
			Canonical: "/model",
		}, nil
	case "status":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /status")
		}
		return Invocation{
			Kind:      KindStatus,
			Canonical: "/status",
		}, nil
	case "show-status", "dev-show-status":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /show-status")
		}
		return Invocation{
			Kind:      KindShowStatus,
			Canonical: "/show-status",
		}, nil
	case "image-review":
		mode := strings.ToLower(strings.TrimSpace(rawArgs))
		if mode != "" && mode != "on" && mode != "off" {
			return Invocation{}, fmt.Errorf("usage: /image-review [on|off]")
		}
		return Invocation{Kind: KindImageReview, ImageReviewMode: mode, Canonical: slashcmd.CanonicalCommand("image-review", mode)}, nil
	case "reconnect":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /reconnect")
		}
		return Invocation{
			Kind:      KindReconnect,
			Canonical: "/reconnect",
		}, nil
	case "handoff":
		note := strings.TrimSpace(rawArgs)
		return Invocation{
			Kind:        KindHandoff,
			HandoffNote: note,
			Canonical:   slashcmd.CanonicalCommand("handoff", note),
		}, nil
	case "lcagent-handoff":
		note := strings.TrimSpace(rawArgs)
		return Invocation{
			Kind:        KindLCAgentHandoff,
			HandoffNote: note,
			Canonical:   slashcmd.CanonicalCommand("lcagent-handoff", note),
		}, nil
	case "pause", "suspend":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /%s", strings.ToLower(name))
		}
		return Invocation{
			Kind:      KindPause,
			Canonical: "/pause",
		}, nil
	case "compact":
		instructions := strings.TrimSpace(rawArgs)
		return Invocation{
			Kind:                KindCompact,
			CompactInstructions: instructions,
			Canonical:           slashcmd.CanonicalCommand("compact", instructions),
		}, nil
	case "checkpoint":
		note := strings.TrimSpace(rawArgs)
		return Invocation{Kind: KindCheckpoint, Prompt: note, Canonical: slashcmd.CanonicalCommand("checkpoint", note)}, nil
	case "context":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /context")
		}
		return Invocation{
			Kind:      KindContext,
			Canonical: "/context",
		}, nil
	case "review":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /review")
		}
		return Invocation{
			Kind:      KindReview,
			Canonical: "/review",
		}, nil
	case "dev-lcreview":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /dev-lcreview")
		}
		return Invocation{
			Kind:      KindDevLCReview,
			Canonical: "/dev-lcreview",
		}, nil
	case "permissions", "permission", "perms":
		level := strings.ToLower(strings.TrimSpace(rawArgs))
		if len(strings.Fields(level)) > 1 {
			return Invocation{}, fmt.Errorf("usage: /permissions [off|low|medium]")
		}
		switch level {
		case "", "off", "low", "medium":
		default:
			return Invocation{}, fmt.Errorf("usage: /permissions [off|low|medium]")
		}
		canonical := "/permissions"
		if level != "" {
			canonical += " " + level
		}
		return Invocation{
			Kind:            KindPermissions,
			PermissionLevel: level,
			Canonical:       canonical,
		}, nil
	case "chat", "help":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /chat")
		}
		return Invocation{
			Kind:      KindChat,
			Canonical: "/chat",
		}, nil
	case "skills", "integrations":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /skills")
		}
		return Invocation{
			Kind:      KindSkills,
			Canonical: "/skills",
		}, nil
	case "collab":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /collab")
		}
		return Invocation{Kind: KindCollab, Canonical: "/collab"}, nil
	case "wakeups":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /wakeups")
		}
		return Invocation{Kind: KindWakeups, Canonical: "/wakeups"}, nil
	case "deliveries":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /deliveries")
		}
		return Invocation{Kind: KindDeliveries, Canonical: "/deliveries"}, nil
	case "settings":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /settings")
		}
		return Invocation{
			Kind:      KindSettings,
			Canonical: "/settings",
		}, nil
	case "terminal":
		if strings.TrimSpace(rawArgs) != "" {
			return Invocation{}, fmt.Errorf("usage: /terminal")
		}
		return Invocation{
			Kind:      KindTerminal,
			Canonical: "/terminal",
		}, nil
	case "style", "output-style":
		return Invocation{
			Kind:        KindOutputStyle,
			OutputStyle: strings.TrimSpace(rawArgs),
			Canonical:   slashcmd.CanonicalCommand("style", rawArgs),
		}, nil
	case "goal":
		return parseGoalInvocation(rawArgs)
	default:
		return Invocation{}, fmt.Errorf("unsupported embedded slash command: /%s", name)
	}
}

func parseGoalInvocation(rawArgs string) (Invocation, error) {
	trimmed := strings.TrimSpace(rawArgs)
	if trimmed == "" || strings.EqualFold(trimmed, "status") || strings.EqualFold(trimmed, "show") {
		return Invocation{
			Kind:       KindGoal,
			GoalAction: GoalActionShow,
			Canonical:  "/goal",
		}, nil
	}
	if strings.EqualFold(trimmed, "clear") || strings.EqualFold(trimmed, "reset") || strings.EqualFold(trimmed, "stop") || strings.EqualFold(trimmed, "cancel") {
		return Invocation{
			Kind:       KindGoal,
			GoalAction: GoalActionClear,
			Canonical:  "/goal clear",
		}, nil
	}
	if strings.EqualFold(trimmed, "pause") || strings.EqualFold(trimmed, "suspend") {
		return Invocation{
			Kind:       KindGoal,
			GoalAction: GoalActionPause,
			Canonical:  "/goal pause",
		}, nil
	}
	if strings.EqualFold(trimmed, "resume") || strings.EqualFold(trimmed, "continue") {
		return Invocation{
			Kind:       KindGoal,
			GoalAction: GoalActionResume,
			Canonical:  "/goal resume",
		}, nil
	}
	if ambiguous, suggestion := ambiguousGoalActionPrefix(trimmed); ambiguous {
		return Invocation{}, fmt.Errorf("unknown goal action %q; did you mean %s?", trimmed, suggestion)
	}

	objective, tokenBudget, err := parseGoalSetArgs(trimmed)
	if err != nil {
		return Invocation{}, err
	}
	canonical := "/goal " + objective
	if tokenBudget != nil {
		canonical += fmt.Sprintf(" --budget %d", *tokenBudget)
	}
	return Invocation{
		Kind:            KindGoal,
		GoalAction:      GoalActionSet,
		GoalObjective:   objective,
		GoalTokenBudget: tokenBudget,
		Canonical:       canonical,
	}, nil
}

func ambiguousGoalActionPrefix(rawArgs string) (bool, string) {
	fields := strings.Fields(strings.TrimSpace(rawArgs))
	if len(fields) != 1 {
		return false, ""
	}
	prefix := strings.ToLower(fields[0])
	if prefix == "" {
		return false, ""
	}
	actions := []struct {
		value      string
		suggestion string
	}{
		{"status", "/goal status"},
		{"show", "/goal status"},
		{"clear", "/goal clear"},
		{"reset", "/goal clear"},
		{"stop", "/goal stop"},
		{"cancel", "/goal clear"},
		{"pause", "/goal pause"},
		{"suspend", "/goal pause"},
		{"resume", "/goal resume"},
		{"continue", "/goal resume"},
	}
	for _, action := range actions {
		if prefix != action.value && strings.HasPrefix(action.value, prefix) {
			return true, action.suggestion
		}
	}
	return false, ""
}

func parseGoalSetArgs(rawArgs string) (string, *int64, error) {
	fields := strings.Fields(rawArgs)
	objectiveFields := make([]string, 0, len(fields))
	var tokenBudget *int64
	for i := 0; i < len(fields); i++ {
		field := fields[i]
		switch {
		case field == "--budget" || field == "--tokens":
			if i+1 >= len(fields) {
				return "", nil, fmt.Errorf("usage: /goal [status|clear|stop|objective] [--budget N]")
			}
			i++
			parsed, err := parseGoalTokenBudget(fields[i])
			if err != nil {
				return "", nil, err
			}
			tokenBudget = &parsed
		case strings.HasPrefix(field, "--budget="):
			parsed, err := parseGoalTokenBudget(strings.TrimPrefix(field, "--budget="))
			if err != nil {
				return "", nil, err
			}
			tokenBudget = &parsed
		case strings.HasPrefix(field, "--tokens="):
			parsed, err := parseGoalTokenBudget(strings.TrimPrefix(field, "--tokens="))
			if err != nil {
				return "", nil, err
			}
			tokenBudget = &parsed
		default:
			objectiveFields = append(objectiveFields, field)
		}
	}
	objective := strings.TrimSpace(strings.Join(objectiveFields, " "))
	if objective == "" {
		return "", nil, fmt.Errorf("goal objective required")
	}
	return objective, tokenBudget, nil
}

func parseGoalTokenBudget(raw string) (int64, error) {
	parsed, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("goal token budget must be a positive integer")
	}
	return parsed, nil
}

func resumeSuggestion(insert string) Suggestion {
	return Suggestion{
		Insert:  insert,
		Display: insert + " [session-id]",
		Summary: "Resume another embedded session for this project, or open a picker when no session ID is given",
	}
}
