package commands

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name  string
		raw   string
		check func(t *testing.T, inv Invocation)
	}{
		{
			name: "chat",
			raw:  "/chat",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindChat || inv.Canonical != "/chat" {
					t.Fatalf("chat invocation = %#v, want canonical /chat", inv)
				}
			},
		},
		{
			name: "wakeups",
			raw:  "/wakeups",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindWakeups || inv.Canonical != "/wakeups" {
					t.Fatalf("wakeups invocation = %#v, want canonical /wakeups", inv)
				}
			},
		},
		{
			name: "legacy help alias",
			raw:  "/help",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindChat || inv.Canonical != "/chat" {
					t.Fatalf("help invocation = %#v, want canonical /chat alias", inv)
				}
			},
		},
		{
			name: "ai stats",
			raw:  "/ai",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindAIStats {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindAIStats)
				}
				if inv.Canonical != "/ai" {
					t.Fatalf("canonical = %q, want /ai", inv.Canonical)
				}
			},
		},
		{
			name: "perf",
			raw:  "/perf",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindPerf {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindPerf)
				}
				if inv.Canonical != "/perf" {
					t.Fatalf("canonical = %q, want /perf", inv.Canonical)
				}
			},
		},
		{
			name: "record toggle",
			raw:  "/record",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRecord || inv.Record != RecordToggle || inv.Canonical != "/record" {
					t.Fatalf("record invocation = %#v", inv)
				}
			},
		},
		{
			name: "record start with path",
			raw:  "/record start /tmp/LCR demo.lcrdemo",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRecord || inv.Record != RecordStart || inv.RecordingPath != "/tmp/LCR demo.lcrdemo" {
					t.Fatalf("record start invocation = %#v", inv)
				}
			},
		},
		{
			name: "record stop",
			raw:  "/record stop",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRecord || inv.Record != RecordStop || inv.Canonical != "/record stop" {
					t.Fatalf("record stop invocation = %#v", inv)
				}
			},
		},
		{
			name: "record status",
			raw:  "/record status",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRecord || inv.Record != RecordStatus || inv.Canonical != "/record status" {
					t.Fatalf("record status invocation = %#v", inv)
				}
			},
		},
		{
			name: "refresh",
			raw:  "/refresh",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRefresh {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindRefresh)
				}
			},
		},
		{
			name: "clean stale worktrees",
			raw:  "/clean",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindClean || inv.Canonical != "/clean" {
					t.Fatalf("clean invocation = %#v", inv)
				}
			},
		},
		{
			name: "garbage collect Codex storage",
			raw:  "/codex-gc",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindCodexGC || inv.Canonical != "/codex-gc" {
					t.Fatalf("codex-gc invocation = %#v", inv)
				}
			},
		},
		{
			name: "repair terminal",
			raw:  "/repair-terminal",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRepairTerminal || inv.Canonical != "/repair-terminal" {
					t.Fatalf("repair-terminal invocation = %#v", inv)
				}
			},
		},
		{
			name: "update",
			raw:  "/update",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindUpdate || inv.Canonical != "/update" {
					t.Fatalf("update invocation = %#v, want canonical /update", inv)
				}
			},
		},
		{
			name: "pull",
			raw:  "/pull",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindPull {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindPull)
				}
				if inv.Canonical != "/pull" {
					t.Fatalf("canonical = %q, want /pull", inv.Canonical)
				}
			},
		},
		{
			name: "cancel pull",
			raw:  "/pull cancel",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindPull || !inv.Cancel {
					t.Fatalf("pull cancel invocation = %#v", inv)
				}
				if inv.Canonical != "/pull cancel" {
					t.Fatalf("canonical = %q, want /pull cancel", inv.Canonical)
				}
			},
		},
		{
			name: "repository integrity",
			raw:  "/integrity",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindIntegrity || inv.Canonical != "/integrity" {
					t.Fatalf("integrity invocation = %#v, want canonical /integrity", inv)
				}
			},
		},
		{
			name: "error alias",
			raw:  "/error",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindErrors {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindErrors)
				}
				if inv.Canonical != "/errors" {
					t.Fatalf("canonical = %q, want /errors", inv.Canonical)
				}
			},
		},
		{
			name: "errors",
			raw:  "/errors",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindErrors {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindErrors)
				}
				if inv.Canonical != "/errors" {
					t.Fatalf("canonical = %q, want /errors", inv.Canonical)
				}
			},
		},
		{
			name: "log alias",
			raw:  "/log",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindErrors {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindErrors)
				}
				if inv.Canonical != "/errors" {
					t.Fatalf("canonical = %q, want /errors", inv.Canonical)
				}
			},
		},
		{
			name: "sort recent",
			raw:  "/sort recent",
			check: func(t *testing.T, inv Invocation) {
				if inv.Sort != SortRecent {
					t.Fatalf("sort = %s, want %s", inv.Sort, SortRecent)
				}
			},
		},
		{
			name: "non ai folders on",
			raw:  "/non-ai-folders on",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindNonAIFolders {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindNonAIFolders)
				}
				if inv.Toggle != ToggleOn {
					t.Fatalf("toggle = %s, want %s", inv.Toggle, ToggleOn)
				}
				if inv.Canonical != "/non-ai-folders on" {
					t.Fatalf("canonical = %q, want /non-ai-folders on", inv.Canonical)
				}
			},
		},
		{
			name: "tab default toggle",
			raw:  "/tab",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindTab {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindTab)
				}
				if inv.Tab != ProjectTabToggle {
					t.Fatalf("tab = %s, want %s", inv.Tab, ProjectTabToggle)
				}
				if inv.Canonical != "/tab toggle" {
					t.Fatalf("canonical = %q, want /tab toggle", inv.Canonical)
				}
			},
		},
		{
			name: "tab archived",
			raw:  "/tab archived",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindTab {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindTab)
				}
				if inv.Tab != ProjectTabArchived {
					t.Fatalf("tab = %s, want %s", inv.Tab, ProjectTabArchived)
				}
				if inv.Canonical != "/tab archived" {
					t.Fatalf("canonical = %q, want /tab archived", inv.Canonical)
				}
			},
		},
		{
			name: "tabs active alias",
			raw:  "/tabs active",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindTab {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindTab)
				}
				if inv.Tab != ProjectTabActive {
					t.Fatalf("tab = %s, want %s", inv.Tab, ProjectTabActive)
				}
				if inv.Canonical != "/tab main" {
					t.Fatalf("canonical = %q, want /tab main", inv.Canonical)
				}
			},
		},
		{
			name: "tab custom category",
			raw:  "/tab Client Work",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindTab {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindTab)
				}
				if inv.Tab != ProjectTabCategory || inv.CategoryName != "Client Work" {
					t.Fatalf("tab/category = %s/%q, want category/Client Work", inv.Tab, inv.CategoryName)
				}
			},
		},
		{
			name: "category move",
			raw:  "/category move Client Work",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindCategory {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindCategory)
				}
				if inv.CategoryAction != CategoryActionMove || inv.CategoryName != "Client Work" {
					t.Fatalf("category action/name = %s/%q, want move/Client Work", inv.CategoryAction, inv.CategoryName)
				}
			},
		},
		{
			name: "category clear",
			raw:  "/category clear",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindCategory || inv.CategoryAction != CategoryActionClear {
					t.Fatalf("invocation = %#v, want category clear", inv)
				}
			},
		},
		{
			name: "skills",
			raw:  "/skills",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindSkills {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindSkills)
				}
				if inv.Canonical != "/skills" {
					t.Fatalf("canonical = %q, want /skills", inv.Canonical)
				}
			},
		},
		{
			name: "settings",
			raw:  "/settings",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindSettings {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindSettings)
				}
			},
		},
		{
			name: "privacy settings",
			raw:  "/privacy settings",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindPrivacySettings {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindPrivacySettings)
				}
				if inv.Canonical != "/privacy settings" {
					t.Fatalf("canonical = %q, want /privacy settings", inv.Canonical)
				}
			},
		},
		{
			name: "filter dialog",
			raw:  "/filter",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindFilter {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindFilter)
				}
				if inv.Filter != "" {
					t.Fatalf("filter = %q, want empty", inv.Filter)
				}
				if inv.Clear {
					t.Fatalf("clear = true, want false")
				}
			},
		},
		{
			name: "filter text",
			raw:  "/filter little",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindFilter {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindFilter)
				}
				if inv.Filter != "little" {
					t.Fatalf("filter = %q, want little", inv.Filter)
				}
				if inv.Canonical != "/filter little" {
					t.Fatalf("canonical = %q, want /filter little", inv.Canonical)
				}
			},
		},
		{
			name: "filter clear",
			raw:  "/filter clear",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindFilter {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindFilter)
				}
				if !inv.Clear {
					t.Fatalf("clear = false, want true")
				}
				if inv.Canonical != "/filter clear" {
					t.Fatalf("canonical = %q, want /filter clear", inv.Canonical)
				}
			},
		},
		{
			name: "new project",
			raw:  "/new-project",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindNewProject {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindNewProject)
				}
			},
		},
		{
			name: "new project with assistant",
			raw:  "/new-project --assistant opencode",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindNewProject {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindNewProject)
				}
				if inv.Assistant != "opencode" {
					t.Fatalf("assistant = %q, want opencode", inv.Assistant)
				}
				if inv.Canonical != "/new-project --assistant opencode" {
					t.Fatalf("canonical = %q, want assistant canonical", inv.Canonical)
				}
			},
		},
		{
			name: "clone project",
			raw:  "/clone-project",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindCloneProject {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindCloneProject)
				}
			},
		},
		{
			name: "clone project with assistant",
			raw:  "/clone-project --assistant claude",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindCloneProject {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindCloneProject)
				}
				if inv.Assistant != "claude_code" {
					t.Fatalf("assistant = %q, want claude_code", inv.Assistant)
				}
				if inv.Canonical != "/clone-project --assistant claude_code" {
					t.Fatalf("canonical = %q, want assistant canonical", inv.Canonical)
				}
			},
		},
		{
			name: "new task",
			raw:  "/new-task",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindNewTask {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindNewTask)
				}
			},
		},
		{
			name: "new task with request",
			raw:  "/new-task answer Sarah about API docs",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindNewTask {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindNewTask)
				}
				if inv.Prompt != "answer Sarah about API docs" {
					t.Fatalf("prompt = %q, want request text", inv.Prompt)
				}
				if inv.Canonical != "/new-task answer Sarah about API docs" {
					t.Fatalf("canonical = %q, want request canonical", inv.Canonical)
				}
			},
		},
		{
			name: "new task with assistant and request",
			raw:  "/new-task --assistant claude answer Sarah about API docs",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindNewTask {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindNewTask)
				}
				if inv.Assistant != "claude_code" {
					t.Fatalf("assistant = %q, want claude_code", inv.Assistant)
				}
				if inv.Prompt != "answer Sarah about API docs" {
					t.Fatalf("prompt = %q, want request text", inv.Prompt)
				}
				if inv.Canonical != "/new-task --assistant claude_code answer Sarah about API docs" {
					t.Fatalf("canonical = %q, want assistant canonical", inv.Canonical)
				}
			},
		},
		{
			name: "task actions",
			raw:  "/task-actions",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindTaskActions {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindTaskActions)
				}
				if inv.Canonical != "/task-actions" {
					t.Fatalf("canonical = %q, want /task-actions", inv.Canonical)
				}
			},
		},
		{
			name: "open",
			raw:  "/open",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindOpen {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindOpen)
				}
			},
		},
		{
			name: "terminal",
			raw:  "/terminal",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindTerminal {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindTerminal)
				}
				if inv.Canonical != "/terminal" {
					t.Fatalf("canonical = %q, want /terminal", inv.Canonical)
				}
			},
		},
		{
			name: "resolve",
			raw:  "/resolve",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindResolve {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindResolve)
				}
				if inv.Canonical != "/resolve" {
					t.Fatalf("canonical = %q, want /resolve", inv.Canonical)
				}
			},
		},
		{
			name: "run with explicit command",
			raw:  "/run pnpm dev",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRun {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindRun)
				}
				if inv.Command != "pnpm dev" {
					t.Fatalf("command = %q, want pnpm dev", inv.Command)
				}
			},
		},
		{
			name: "start alias with explicit command",
			raw:  "/start pnpm dev",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRun {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindRun)
				}
				if inv.Command != "pnpm dev" {
					t.Fatalf("command = %q, want pnpm dev", inv.Command)
				}
				if inv.Canonical != "/run pnpm dev" {
					t.Fatalf("canonical = %q, want /run pnpm dev", inv.Canonical)
				}
			},
		},
		{
			name: "restart runtime",
			raw:  "/restart",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRestart {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindRestart)
				}
				if inv.Canonical != "/restart" {
					t.Fatalf("canonical = %q, want /restart", inv.Canonical)
				}
			},
		},
		{
			name: "cpu",
			raw:  "/cpu",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindCPU {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindCPU)
				}
				if inv.Canonical != "/cpu" {
					t.Fatalf("canonical = %q, want /cpu", inv.Canonical)
				}
			},
		},
		{
			name: "ports",
			raw:  "/ports",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindPorts {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindPorts)
				}
				if inv.Canonical != "/ports" {
					t.Fatalf("canonical = %q, want /ports", inv.Canonical)
				}
			},
		},
		{
			name: "browsers",
			raw:  "/browsers",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindBrowsers || inv.Canonical != "/browsers" {
					t.Fatalf("invocation = %#v, want /browsers", inv)
				}
			},
		},
		{
			name: "mobile",
			raw:  "/mobile",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindMobile {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindMobile)
				}
				if inv.Canonical != "/mobile" {
					t.Fatalf("canonical = %q, want /mobile", inv.Canonical)
				}
			},
		},
		{
			name: "rename dialog",
			raw:  "/rename",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRename || inv.Message != "" || inv.Clear || inv.Canonical != "/rename" {
					t.Fatalf("unexpected invocation: %+v", inv)
				}
			},
		},
		{
			name: "rename inline",
			raw:  "/rename Air Crisis marketing",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRename || inv.Message != "Air Crisis marketing" || inv.Clear {
					t.Fatalf("unexpected invocation: %+v", inv)
				}
			},
		},
		{
			name: "rename clear",
			raw:  "/rename clear",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRename || !inv.Clear || inv.Message != "" {
					t.Fatalf("unexpected invocation: %+v", inv)
				}
			},
		},
		{
			name: "run edit",
			raw:  "/run-edit",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRunEdit {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindRunEdit)
				}
			},
		},
		{
			name: "read selected",
			raw:  "/read",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRead {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindRead)
				}
				if inv.All {
					t.Fatalf("all = true, want false")
				}
				if inv.Canonical != "/read" {
					t.Fatalf("canonical = %q, want /read", inv.Canonical)
				}
			},
		},
		{
			name: "read all",
			raw:  "/read all",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRead {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindRead)
				}
				if !inv.All {
					t.Fatalf("all = false, want true")
				}
				if inv.Canonical != "/read all" {
					t.Fatalf("canonical = %q, want /read all", inv.Canonical)
				}
			},
		},
		{
			name: "unread",
			raw:  "/unread",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindUnread {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindUnread)
				}
				if inv.Canonical != "/unread" {
					t.Fatalf("canonical = %q, want /unread", inv.Canonical)
				}
			},
		},
		{
			name: "runtime inspector",
			raw:  "/runtime",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRuntime {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindRuntime)
				}
			},
		},
		{
			name: "stop runtime",
			raw:  "/stop",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindStop {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindStop)
				}
			},
		},
		{
			name: "diff",
			raw:  "/diff",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindDiff {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindDiff)
				}
			},
		},
		{
			name: "wt restore",
			raw:  "/wt restore",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindWorktreeRestore {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindWorktreeRestore)
				}
				if inv.Canonical != "/wt restore" {
					t.Fatalf("canonical = %q, want /wt restore", inv.Canonical)
				}
			},
		},
		{
			name: "wt undelete alias",
			raw:  "/wt undelete",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindWorktreeRestore || inv.Canonical != "/wt restore" {
					t.Fatalf("invocation = %#v, want canonical worktree restore", inv)
				}
			},
		},
		{
			name: "wt update",
			raw:  "/wt update",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindWorktreeUpdate {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindWorktreeUpdate)
				}
				if inv.Canonical != "/wt update" {
					t.Fatalf("canonical = %q, want /wt update", inv.Canonical)
				}
			},
		},
		{
			name: "wt merge",
			raw:  "/wt merge",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindWorktreeMerge {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindWorktreeMerge)
				}
				if inv.Canonical != "/wt merge" {
					t.Fatalf("canonical = %q, want /wt merge", inv.Canonical)
				}
			},
		},
		{
			name: "worktree prune alias",
			raw:  "/worktree prune",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindWorktreePrune {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindWorktreePrune)
				}
				if inv.Canonical != "/wt prune" {
					t.Fatalf("canonical = %q, want /wt prune", inv.Canonical)
				}
			},
		},
		{
			name: "commit custom message",
			raw:  "/commit Improve command palette scrolling",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindCommit {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindCommit)
				}
				if inv.Message != "Improve command palette scrolling" {
					t.Fatalf("message = %q, want custom subject", inv.Message)
				}
			},
		},
		{
			name: "codex smart resume prompt",
			raw:  "/codex continue with the latest session",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindCodex {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindCodex)
				}
				if inv.Prompt != "continue with the latest session" {
					t.Fatalf("prompt = %q, want Codex prompt", inv.Prompt)
				}
			},
		},
		{
			name: "codex new alias",
			raw:  "/codex-start summarize the repo",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindCodexNew {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindCodexNew)
				}
				if inv.Prompt != "summarize the repo" {
					t.Fatalf("prompt = %q, want Codex prompt", inv.Prompt)
				}
				if inv.Canonical != "/new-codex summarize the repo" {
					t.Fatalf("canonical = %q, want canonical new-codex form", inv.Canonical)
				}
			},
		},
		{
			name: "claude smart resume prompt",
			raw:  "/claude continue with the latest session",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindClaude {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindClaude)
				}
				if inv.Prompt != "continue with the latest session" {
					t.Fatalf("prompt = %q, want Claude prompt", inv.Prompt)
				}
			},
		},
		{
			name: "claude new alias",
			raw:  "/cc-start summarize the repo",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindClaudeNew {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindClaudeNew)
				}
				if inv.Prompt != "summarize the repo" {
					t.Fatalf("prompt = %q, want Claude prompt", inv.Prompt)
				}
				if inv.Canonical != "/new-claude summarize the repo" {
					t.Fatalf("canonical = %q, want canonical new-claude form", inv.Canonical)
				}
			},
		},
		{
			name: "opencode smart resume prompt",
			raw:  "/opencode continue with the latest session",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindOpenCode {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindOpenCode)
				}
				if inv.Prompt != "continue with the latest session" {
					t.Fatalf("prompt = %q, want OpenCode prompt", inv.Prompt)
				}
			},
		},
		{
			name: "opencode new alias",
			raw:  "/oc-start summarize the repo",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindOpenCodeNew {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindOpenCodeNew)
				}
				if inv.Prompt != "summarize the repo" {
					t.Fatalf("prompt = %q, want OpenCode prompt", inv.Prompt)
				}
				if inv.Canonical != "/new-opencode summarize the repo" {
					t.Fatalf("canonical = %q, want canonical new-opencode form", inv.Canonical)
				}
			},
		},
		{
			name: "lcagent smart resume prompt",
			raw:  "/lcagent continue with the latest session",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindLCAgent {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindLCAgent)
				}
				if inv.Prompt != "continue with the latest session" {
					t.Fatalf("prompt = %q, want LCAgent prompt", inv.Prompt)
				}
			},
		},
		{
			name: "lcagent new alias",
			raw:  "/lca-start summarize the repo",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindLCAgentNew {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindLCAgentNew)
				}
				if inv.Prompt != "summarize the repo" {
					t.Fatalf("prompt = %q, want LCAgent prompt", inv.Prompt)
				}
				if inv.Canonical != "/new-lcagent summarize the repo" {
					t.Fatalf("canonical = %q, want canonical new-lcagent form", inv.Canonical)
				}
			},
		},
		{
			name: "legacy codex-new name still parses",
			raw:  "/codex-new summarize the repo",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindCodexNew {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindCodexNew)
				}
				if inv.Canonical != "/new-codex summarize the repo" {
					t.Fatalf("canonical = %q, want canonical new-codex form", inv.Canonical)
				}
			},
		},
		{
			name: "legacy claude-new name still parses",
			raw:  "/claude-new summarize the repo",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindClaudeNew {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindClaudeNew)
				}
				if inv.Canonical != "/new-claude summarize the repo" {
					t.Fatalf("canonical = %q, want canonical new-claude form", inv.Canonical)
				}
			},
		},
		{
			name: "legacy opencode-new name still parses",
			raw:  "/opencode-new summarize the repo",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindOpenCodeNew {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindOpenCodeNew)
				}
				if inv.Canonical != "/new-opencode summarize the repo" {
					t.Fatalf("canonical = %q, want canonical new-opencode form", inv.Canonical)
				}
			},
		},
		{
			name: "legacy lcagent-new name still parses",
			raw:  "/lcagent-new summarize the repo",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindLCAgentNew {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindLCAgentNew)
				}
				if inv.Canonical != "/new-lcagent summarize the repo" {
					t.Fatalf("canonical = %q, want canonical new-lcagent form", inv.Canonical)
				}
			},
		},
		{
			name: "snooze default",
			raw:  "/snooze",
			check: func(t *testing.T, inv Invocation) {
				if inv.Duration != time.Hour {
					t.Fatalf("duration = %s, want 1h", inv.Duration)
				}
			},
		},
		{
			name: "snooze one day",
			raw:  "/snooze 1d",
			check: func(t *testing.T, inv Invocation) {
				if inv.Duration != 24*time.Hour {
					t.Fatalf("duration = %s, want 24h", inv.Duration)
				}
			},
		},
		{
			name: "snooze off",
			raw:  "/snooze off",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindClearSnooze {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindClearSnooze)
				}
				if inv.Canonical != "/snooze off" {
					t.Fatalf("canonical = %q, want /snooze off", inv.Canonical)
				}
			},
		},
		{
			name: "snooze clear",
			raw:  "/snooze clear",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindClearSnooze {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindClearSnooze)
				}
				if inv.Canonical != "/snooze off" {
					t.Fatalf("canonical = %q, want /snooze off", inv.Canonical)
				}
			},
		},
		{
			name: "snooze unsnooze",
			raw:  "/snooze unsnooze",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindClearSnooze {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindClearSnooze)
				}
				if inv.Canonical != "/snooze off" {
					t.Fatalf("canonical = %q, want /snooze off", inv.Canonical)
				}
			},
		},
		{
			name: "unsnooze alias",
			raw:  "/unsnooze",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindClearSnooze {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindClearSnooze)
				}
				if inv.Canonical != "/clear-snooze" {
					t.Fatalf("canonical = %q, want /clear-snooze", inv.Canonical)
				}
			},
		},
		{
			name: "sessions default toggle",
			raw:  "/sessions",
			check: func(t *testing.T, inv Invocation) {
				if inv.Toggle != ToggleToggle {
					t.Fatalf("toggle = %s, want %s", inv.Toggle, ToggleToggle)
				}
			},
		},
		{
			name: "session picker",
			raw:  "/session",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindSession {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindSession)
				}
				if inv.Canonical != "/session" {
					t.Fatalf("canonical = %q, want /session", inv.Canonical)
				}
			},
		},
		{
			name: "ignore",
			raw:  "/ignore",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindIgnore {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindIgnore)
				}
				if inv.Canonical != "/ignore" {
					t.Fatalf("canonical = %q, want /ignore", inv.Canonical)
				}
			},
		},
		{
			name: "ignored",
			raw:  "/ignored",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindIgnored {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindIgnored)
				}
				if inv.Canonical != "/ignored" {
					t.Fatalf("canonical = %q, want /ignored", inv.Canonical)
				}
			},
		},
		{
			name: "archive",
			raw:  "/archive",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindArchive {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindArchive)
				}
				if inv.Canonical != "/archive" {
					t.Fatalf("canonical = %q, want /archive", inv.Canonical)
				}
			},
		},
		{
			name: "unarchive",
			raw:  "/unarchive",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindUnarchive {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindUnarchive)
				}
				if inv.Canonical != "/unarchive" {
					t.Fatalf("canonical = %q, want /unarchive", inv.Canonical)
				}
			},
		},
		{
			name: "restore alias",
			raw:  "/restore",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindUnarchive {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindUnarchive)
				}
				if inv.Canonical != "/unarchive" {
					t.Fatalf("canonical = %q, want /unarchive", inv.Canonical)
				}
			},
		},
		{
			name: "remove",
			raw:  "/remove",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRemove {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindRemove)
				}
				if inv.Canonical != "/remove" {
					t.Fatalf("canonical = %q, want /remove", inv.Canonical)
				}
			},
		},
		{
			name: "delete alias",
			raw:  "/delete",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRemove {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindRemove)
				}
				if inv.Canonical != "/remove" {
					t.Fatalf("canonical = %q, want /remove", inv.Canonical)
				}
			},
		},
		{
			name: "forget alias",
			raw:  "/forget",
			check: func(t *testing.T, inv Invocation) {
				if inv.Kind != KindRemove {
					t.Fatalf("kind = %s, want %s", inv.Kind, KindRemove)
				}
				if inv.Canonical != "/remove" {
					t.Fatalf("canonical = %q, want /remove", inv.Canonical)
				}
			},
		},
		{
			name: "focus detail alias",
			raw:  "/focus details",
			check: func(t *testing.T, inv Invocation) {
				if inv.Focus != FocusDetail {
					t.Fatalf("focus = %s, want %s", inv.Focus, FocusDetail)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inv, err := Parse(tt.raw)
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", tt.raw, err)
			}
			tt.check(t, inv)
		})
	}
}

func TestWorkspaceInspectionCommands(t *testing.T) {
	for _, name := range []string{"trash", "workspace"} {
		inv, err := Parse("/" + name)
		if err != nil || inv.Kind != Kind(name) || inv.Canonical != "/"+name {
			t.Fatalf("/%s = %+v, %v", name, inv, err)
		}
		if _, err := Parse("/" + name + " unexpected"); err == nil {
			t.Fatalf("/%s accepted unsupported arguments", name)
		}
	}
}

func TestSuggestionsWithCategoriesCompleteCategoryMoveNames(t *testing.T) {
	suggestions := SuggestionsWithCategories("/category move Cli", []string{"Client Work", "Personal"})
	if len(suggestions) != 1 {
		t.Fatalf("suggestions = %#v, want one category suggestion", suggestions)
	}
	if suggestions[0].Insert != "/category move Client Work" {
		t.Fatalf("suggestion insert = %q, want category move completion", suggestions[0].Insert)
	}
}

func TestSuggestionsWithCategoriesOfferNamesAfterCategoryMoveAction(t *testing.T) {
	suggestions := SuggestionsWithCategories("/category move", []string{"Client Work", "Personal"})
	if len(suggestions) != 2 {
		t.Fatalf("suggestions = %#v, want category name suggestions", suggestions)
	}
	if suggestions[0].Insert != "/category move Client Work" {
		t.Fatalf("first suggestion insert = %q, want first category", suggestions[0].Insert)
	}
}

func TestSuggestionsWithCategoriesCompleteCategoryTabs(t *testing.T) {
	suggestions := SuggestionsWithCategories("/tab Cli", []string{"Client Work"})
	if len(suggestions) != 1 {
		t.Fatalf("suggestions = %#v, want one category tab suggestion", suggestions)
	}
	if suggestions[0].Insert != "/tab Client Work" {
		t.Fatalf("suggestion insert = %q, want category tab completion", suggestions[0].Insert)
	}
}

func TestParseRejectsUnknownCommand(t *testing.T) {
	if _, err := Parse("/wat"); err == nil {
		t.Fatalf("Parse(/wat) expected error")
	}
}

func TestParseRejectsRemovedFinishCommand(t *testing.T) {
	if _, err := Parse("/finish"); err == nil {
		t.Fatalf("Parse(/finish) expected error after removing the ambiguous alias")
	}
}

func TestParseRejectsRemovedPIDCommand(t *testing.T) {
	oldPIDCommand := "/" + "pids"
	for _, raw := range []string{"/pid", oldPIDCommand, "/process", "/processes"} {
		if _, err := Parse(raw); err == nil {
			t.Fatalf("Parse(%q) expected error after replacing process aliases with /cpu", raw)
		}
	}
}

func TestParseRejectsRemovedViewCommand(t *testing.T) {
	if _, err := Parse("/view all"); err == nil {
		t.Fatalf("Parse(/view all) expected error after replacing it with /non-ai-folders")
	}
}

func TestParseRejectsIncompleteWorktreeCommand(t *testing.T) {
	if _, err := Parse("/wt"); err == nil {
		t.Fatalf("Parse(/wt) expected usage error")
	}
}

func TestSuggestionsCommandNames(t *testing.T) {
	got := Suggestions("/s")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/s) returned none")
	}
	if got[0].Insert != "/sort" {
		t.Fatalf("first suggestion = %q, want /sort", got[0].Insert)
	}
}

func TestSuggestionsCommandArguments(t *testing.T) {
	got := Suggestions("/sort r")
	if len(got) != 1 {
		t.Fatalf("Suggestions(/sort r) len = %d, want 1", len(got))
	}
	if got[0].Insert != "/sort recent" {
		t.Fatalf("suggestion = %q, want /sort recent", got[0].Insert)
	}
}

func TestSuggestionsRecordArguments(t *testing.T) {
	got := Suggestions("/record st")
	if len(got) != 3 {
		t.Fatalf("Suggestions(/record st) len = %d, want 3: %#v", len(got), got)
	}
	if got[0].Insert != "/record start" || got[1].Insert != "/record stop" || got[2].Insert != "/record status" {
		t.Fatalf("Suggestions(/record st) = %#v", got)
	}
}

func TestSuggestionsTabArguments(t *testing.T) {
	got := Suggestions("/tab m")
	if len(got) != 1 {
		t.Fatalf("Suggestions(/tab m) len = %d, want 1", len(got))
	}
	if got[0].Insert != "/tab main" {
		t.Fatalf("suggestions = %#v, want main tab suggestion", got)
	}
}

func TestSuggestionsSnoozeArgumentOff(t *testing.T) {
	got := Suggestions("/snooze o")
	if len(got) != 1 {
		t.Fatalf("Suggestions(/snooze o) len = %d, want 1", len(got))
	}
	if got[0].Insert != "/snooze off" {
		t.Fatalf("suggestion = %q, want /snooze off", got[0].Insert)
	}
}

func TestSuggestionsReadArgumentAll(t *testing.T) {
	got := Suggestions("/read a")
	if len(got) != 1 {
		t.Fatalf("Suggestions(/read a) len = %d, want 1", len(got))
	}
	if got[0].Insert != "/read all" {
		t.Fatalf("suggestion = %q, want /read all", got[0].Insert)
	}
}

func TestSuggestionsIncludeCommitWorkflowCommands(t *testing.T) {
	got := Suggestions("/f")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/f) returned none")
	}
	if got[0].Insert != "/filter" {
		t.Fatalf("first /f suggestion = %q, want /filter", got[0].Insert)
	}
}

func TestSuggestionsIncludeAICommand(t *testing.T) {
	got := Suggestions("/a")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/a) returned none")
	}
	if got[0].Insert != "/ai" {
		t.Fatalf("first /a suggestion = %q, want /ai", got[0].Insert)
	}
}

func TestSuggestionsIncludeArchiveCommand(t *testing.T) {
	got := Suggestions("/arch")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/arch) returned none")
	}
	if got[0].Insert != "/archive" {
		t.Fatalf("first /arch suggestion = %q, want /archive", got[0].Insert)
	}
}

func TestBossCommandWasRemoved(t *testing.T) {
	if _, err := Parse("/boss"); err == nil {
		t.Fatalf("Parse(/boss) error = nil, want retired command rejection")
	}
}

func TestSuggestionsFilterClearArgument(t *testing.T) {
	got := Suggestions("/filter c")
	if len(got) != 1 {
		t.Fatalf("Suggestions(/filter c) len = %d, want 1", len(got))
	}
	if got[0].Insert != "/filter clear" {
		t.Fatalf("suggestion = %q, want /filter clear", got[0].Insert)
	}
}

func TestSuggestionsWorktreeArguments(t *testing.T) {
	got := Suggestions("/wt m")
	if len(got) != 1 {
		t.Fatalf("Suggestions(/wt m) len = %d, want 1", len(got))
	}
	if got[0].Insert != "/wt merge" {
		t.Fatalf("suggestion = %q, want /wt merge", got[0].Insert)
	}
}

func TestSuggestionsWorktreeUpdateArgument(t *testing.T) {
	got := Suggestions("/wt u")
	if len(got) != 1 {
		t.Fatalf("Suggestions(/wt u) len = %d, want 1", len(got))
	}
	if got[0].Insert != "/wt update" {
		t.Fatalf("suggestion = %q, want /wt update", got[0].Insert)
	}
}

func TestSuggestionsWorktreeAliasArguments(t *testing.T) {
	got := Suggestions("/worktree ")
	if len(got) != 8 {
		t.Fatalf("Suggestions(/worktree ) len = %d, want 8", len(got))
	}
	if got[0].Insert != "/wt update" {
		t.Fatalf("first suggestion = %q, want /wt update", got[0].Insert)
	}
}

func TestSuggestionsPrivacySettingsArgument(t *testing.T) {
	got := Suggestions("/privacy s")
	if len(got) != 1 {
		t.Fatalf("Suggestions(/privacy s) len = %d, want 1", len(got))
	}
	if got[0].Insert != "/privacy settings" {
		t.Fatalf("suggestion = %q, want /privacy settings", got[0].Insert)
	}
}

func TestSuggestionsIncludeSettingsCommand(t *testing.T) {
	got := Suggestions("/set")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/set) returned none")
	}
	if got[0].Insert != "/settings" {
		t.Fatalf("first /set suggestion = %q, want /settings", got[0].Insert)
	}
}

func TestSuggestionsIncludeSkillsCommand(t *testing.T) {
	got := Suggestions("/ski")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/ski) returned none")
	}
	if got[0].Insert != "/skills" {
		t.Fatalf("first /ski suggestion = %q, want /skills", got[0].Insert)
	}
}

func TestSuggestionsIncludeStartCommand(t *testing.T) {
	got := Suggestions("/sta")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/sta) returned none")
	}
	if got[0].Insert != "/start" {
		t.Fatalf("first /sta suggestion = %q, want /start", got[0].Insert)
	}
}

func TestSuggestionsIncludeNewProjectCommand(t *testing.T) {
	got := Suggestions("/new")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/new) returned none")
	}
	if got[0].Insert != "/new-project" {
		t.Fatalf("first /new suggestion = %q, want /new-project", got[0].Insert)
	}
}

func TestSuggestionsIncludeDiffCommand(t *testing.T) {
	got := Suggestions("/di")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/di) returned none")
	}
	if got[0].Insert != "/diff" {
		t.Fatalf("first /di suggestion = %q, want /diff", got[0].Insert)
	}
}

func TestSuggestionsIncludeResolveCommand(t *testing.T) {
	got := Suggestions("/reso")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/reso) returned none")
	}
	if got[0].Insert != "/resolve" {
		t.Fatalf("first /reso suggestion = %q, want /resolve", got[0].Insert)
	}
}

func TestSuggestionsIncludeCodexCommands(t *testing.T) {
	got := Suggestions("/cod")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/cod) returned none")
	}
	if got[0].Insert != "/codex" {
		t.Fatalf("first /cod suggestion = %q, want /codex", got[0].Insert)
	}
}

func TestSuggestionsIncludeClaudeCommands(t *testing.T) {
	got := Suggestions("/cla")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/cla) returned none")
	}
	if got[0].Insert != "/claude" {
		t.Fatalf("first /cla suggestion = %q, want /claude", got[0].Insert)
	}
}

func TestSuggestionsIncludeOpenCodeCommands(t *testing.T) {
	got := Suggestions("/open")
	if len(got) < 2 {
		t.Fatalf("Suggestions(/open) len = %d, want at least 2", len(got))
	}
	if got[0].Insert != "/open" {
		t.Fatalf("first /open suggestion = %q, want /open", got[0].Insert)
	}
	if got[1].Insert != "/opencode" {
		t.Fatalf("second /open suggestion = %q, want /opencode", got[1].Insert)
	}
}

// The /new- prefix is the discovery path for every "start something fresh"
// command, including the provider sessions renamed from the old *-new form.
func TestSuggestionsGroupNewCommands(t *testing.T) {
	got := Suggestions("/new-")
	inserts := make(map[string]bool, len(got))
	for _, s := range got {
		inserts[s.Insert] = true
	}
	for _, want := range []string{
		"/new-project",
		"/new-task",
		"/new-codex",
		"/new-claude",
		"/new-opencode",
		"/new-lcagent",
	} {
		if !inserts[want] {
			t.Fatalf("Suggestions(/new-) missing %q, got %v", want, inserts)
		}
	}
}

func TestSuggestionsIncludeTerminalCommand(t *testing.T) {
	got := Suggestions("/ter")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/ter) returned none")
	}
	if got[0].Insert != "/terminal" {
		t.Fatalf("first /ter suggestion = %q, want /terminal", got[0].Insert)
	}
}

func TestSuggestionsIncludeLCAgentCommands(t *testing.T) {
	got := Suggestions("/lca")
	if len(got) == 0 {
		t.Fatalf("Suggestions(/lca) returned none")
	}
	if got[0].Insert != "/lcagent" {
		t.Fatalf("first /lca suggestion = %q, want /lcagent", got[0].Insert)
	}
}

func TestSuggestionsIncludeRuntimeCommand(t *testing.T) {
	got := Suggestions("/run")
	if len(got) < 3 {
		t.Fatalf("Suggestions(/run) len = %d, want at least 3", len(got))
	}
	if got[0].Insert != "/run" {
		t.Fatalf("first /run suggestion = %q, want /run", got[0].Insert)
	}
	if got[1].Insert != "/run-edit" {
		t.Fatalf("second /run suggestion = %q, want /run-edit", got[1].Insert)
	}
	if got[2].Insert != "/runtime" {
		t.Fatalf("third /run suggestion = %q, want /runtime", got[2].Insert)
	}
}

func TestWorktreeSettings(t *testing.T) {
	for _, cmd := range []string{"/wt private", "/wt normal", "/wt owner auto", "/wt owner claude_code:AbC"} {
		inv, err := Parse(cmd)
		if err != nil || inv.Kind != KindWorktreeSetting || inv.Canonical != cmd {
			t.Fatalf("%s: %#v %v", cmd, inv, err)
		}
	}
	for _, cmd := range []string{"/wt owner", "/wt owner a b", "/wt private extra"} {
		if _, err := Parse(cmd); err == nil {
			t.Fatalf("accepted %s", cmd)
		}
	}
}
