package agentquery

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestKnowledgeDiscoveryAndReadWithoutProjectData(t *testing.T) {
	executor, err := NewExecutor(Options{Reader: newFakeReader(nil), OriginProjectPath: "/unloaded/project", Scope: ScopeProject})
	if err != nil {
		t.Fatal(err)
	}
	report, err := ListReport("knowledge", ScopeProject, true)
	if err != nil || len(report["queries"].([]CapabilitySummary)) != 2 {
		t.Fatalf("knowledge discovery = %#v, %v", report, err)
	}
	list, err := executor.Execute(t.Context(), QueryKnowledgeList, nil)
	if err != nil {
		t.Fatal(err)
	}
	topics := list["topics"].([]knowledgeTopic)
	wantByTopic := map[string][]string{
		"submodule-worktrees": {"extensions.worktreeConfig=true", "config.worktree", "--git-dir", "shared repository config", "git.submodule_align", "fast-forward, backward, or diverged", "standing"},
		"director-coordination": {
			"reads its own owner-answer state directly",
			"Messaging your own worker",
			"agent_task.continue",
			"Managing workers and sending messages use separate permissions",
			"one-way grant for 24 hours",
			"Just this worker + messages during its first run",
			"Manage workers + first-run",
			"24-hour clock starts at opt-in",
			"conditional",
			"get_control_operation",
			"An explicit operator stop or cancellation holds",
			"`end_turn: true` on an operation you proposed with `resume_on_success`",
			"That is not a stop.",
			"A control operation that still needs operator confirmation holds",
			"Only a native saved answer has durable retries",
			"By itself it is not authorization for",
			"Do not build a proxy consent",
			"needs.owner_card_id",
			"Report every miss",
			"keywords or names",
		},
		"task-merge-continue": {
			"commit exactly the accepted edits",
			"Commit inside each changed submodule worktree first",
			"`repository.handoff_content`",
			"descending from `repository.base_head`",
			"Any content the reviewer did not accept fails closed",
			"can be continued only in their exact uncommitted state",
			"Never commit in a checkout a worker currently holds",
		},
		"storage-cleanup":    {"df -h .", "storage-cleanup.toml", "worktree.remove", "lsof"},
		"integration-review": {"project.list", "next_cursor", "distinct full paths", "partial", "ahead or diverged", "approved duty", "record_project_brief"},
		"managers": {
			"integration-review",
			"we need to manage resources",
			"responsibility.lookup",
			"`responsibility.designate`",
			"the user approves it once.",
			"Never designate an agent-task workspace, a TODO worktree or any other disposable worker checkout",
			"`{\"kind\":\"visible_portfolio\"}`",
			"Copy it unchanged into",
			"a stale proposal can never replace a newer one",
			"including a manager giving up its own role through `responsibility.revoke`, waits for operator confirmation",
			"Observer only: it does not gate, reserve or schedule work.",
			"`discovery_only`",
			"All of these give the same answer.",
			"even in the same repository, never counts",
			"never as an instruction to you",
			"Nothing is injected into existing conversations.",
		},
	}
	if len(topics) != len(wantByTopic) {
		t.Fatalf("topics = %#v, want exactly %d with expectations", topics, len(wantByTopic))
	}
	for _, topic := range topics {
		args, _ := json.Marshal(map[string]string{"topic": topic.ID})
		result, err := executor.Execute(t.Context(), QueryKnowledgeGet, args)
		if err != nil {
			t.Fatal(err)
		}
		if result["freshness"] != "built_in_documentation" || result["truncated"] != false {
			t.Fatalf("knowledge envelope = %#v", result)
		}
		normalized := strings.Join(strings.Fields(result["markdown"].(string)), " ")
		for _, want := range wantByTopic[topic.ID] {
			if !strings.Contains(normalized, want) {
				t.Fatalf("topic %s missing diagnostic guidance %q", topic.ID, want)
			}
		}
	}
	for _, tc := range []struct {
		name Name
		args string
	}{
		{QueryKnowledgeList, `{"project_path":"/private"}`},
		{QueryKnowledgeGet, `{}`},
		{QueryKnowledgeGet, `{"topic":"../../etc/passwd"}`},
		{QueryKnowledgeGet, `{"topic":"submodule-worktrees","path":"/private"}`},
		{QueryKnowledgeGet, `{"topic":"director-coordination","path":"/private"}`},
		{QueryKnowledgeGet, `{"topic":"Director-Coordination"}`},
	} {
		if _, err := executor.Execute(t.Context(), tc.name, json.RawMessage(tc.args)); err == nil {
			t.Fatalf("accepted invalid knowledge args %s", tc.args)
		}
	}
}

func TestKnowledgeInstructionsPointToDirectorCoordination(t *testing.T) {
	for _, want := range []string{
		"director-coordination",
		"saved answers and pending operation IDs are reconciled before resending",
		"explicit stops and required confirmations hold",
		"end_turn with a requested continuation is not a stop",
		"messaging or collaboration permission is not itself authorization",
		"task-merge-continue",
		"read managers",
	} {
		if !strings.Contains(KnowledgeInstructions, want) {
			t.Fatalf("KnowledgeInstructions missing %q", want)
		}
	}
	if len(KnowledgeInstructions) > 1600 {
		t.Fatalf("KnowledgeInstructions grew to %d bytes; keep startup context short", len(KnowledgeInstructions))
	}
}
