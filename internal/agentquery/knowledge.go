package agentquery

import (
	"embed"
	"encoding/json"
	"fmt"

	"lcroom/internal/control"
)

// KnowledgeInstructions stays short enough for startup context. Detailed,
// versioned guidance is loaded on demand through the shared query registry.
const KnowledgeInstructions = "LCR provides built-in operating guidance through the knowledge query domain (knowledge.list and knowledge.get). Before heavy builds or disk cleanup, read storage-cleanup. Before diagnosing submodule dirtiness or changing Git worktree configuration, read the submodule-worktrees topic. LCR can prepare submodules as nested linked worktrees with shared Git configuration; a config write through a task gitdir can affect the canonical checkout and other tasks. Inspect extensions.worktreeConfig and config origins before proposing a repair. To bring a reused submodule worktree up to the parent's pinned gitlink after a merge or pull, propose the git.submodule_align control; do not run git checkout in the shared submodule yourself. When coordinating owner approvals, release gates or other directors, or after any restart, resume or /handoff of such a session, read the director-coordination topic: the executing director owns one approval location and rereads the whole saved owner answer, including conditional notes, before acting; saved answers and pending operation IDs are reconciled before resending; explicit stops and required confirmations hold, while end_turn with a requested continuation is not a stop; and a messaging or collaboration permission is not itself authorization for external writes that the provider's own approval checks gate. Before merging an accepted worker result you will continue, read task-merge-continue. When the user wants an ongoing concern managed or watched, such as resources, read managers."

//go:embed knowledge/*.md
var knowledgeFiles embed.FS

type knowledgeTopic struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
}

func knowledgeTopics() []knowledgeTopic {
	return []knowledgeTopic{{
		ID:      "submodule-worktrees",
		Title:   "LCR submodules and shared worktree configuration",
		Summary: "Understand nested submodule worktrees, diagnose false deletions, align a reused worktree to the parent's gitlink with git.submodule_align, and preserve canonical and sibling checkouts when repairing configuration.",
	}, {
		ID:      "director-coordination",
		Title:   "Directors, owner approvals and native coordination",
		Summary: "Run owner approvals from the executor’s owner_card on /boards: click, durable wake, reread the whole saved answer and conditions, act within authority, return a receipt; reconcile saved answers and pending operation IDs after restart or handoff without duplicates; honor stops and enforced provider permission checks.",
	}, {
		ID:      "task-merge-continue",
		Title:   "Merging an accepted worker result, then continuing the same worker",
		Summary: "Commit exactly the accepted edits in the worker checkout (submodules first, then the parent on its task branch), merge the branch, and still reopen the same worker with agent_task.continue; what LCR compares and what it refuses.",
	}, {
		ID:      "storage-cleanup",
		Title:   "Disk pressure and disposable worktree outputs",
		Summary: "Measure headroom before heavy work, clean your own scratch, and use host-managed disk-pressure cleanup for approved build output in completed worktrees.",
	}, {
		ID:      "managers",
		Title:   "Managers for ongoing responsibilities",
		Summary: "When the user wants something managed or watched over time, find or set up a manager project: check responsibility.lookup, start the manager session, propose responsibility.designate for one operator approval. Worked example: a resource_manager observing disk, memory and CPU.",
	}, {
		ID:      control.IntegrationReviewTopic,
		Title:   "Integration Manager review",
		Summary: "Reconcile visible Git projects and worktrees, verify unpushed work, report incomplete coverage and follow up within the approved duty.",
	}}
}

func knowledgeCapability(name Name) Capability {
	input := objectSchema(nil, nil)
	description := "List built-in, versioned LCR operating knowledge topics. These are documentation, not live repository state."
	if name == QueryKnowledgeGet {
		input = objectSchema(map[string]any{
			"topic": stringProperty("Exact topic id returned by knowledge.list.", 1),
		}, []string{"topic"})
		description = "Read one built-in LCR operating knowledge topic before investigating or repairing managed infrastructure. No repository or transcript files are read."
	}
	c := collectionCapability(name, DomainKnowledge, ScopeProject, description, SensitivityMetadata, input)
	c.Freshness = "built_in_documentation"
	c.OutputSchema["properties"].(map[string]any)["freshness"] = map[string]any{"type": "string", "enum": []string{c.Freshness}}
	return c
}

func readKnowledge(name Name, raw json.RawMessage) (map[string]any, error) {
	if name == QueryKnowledgeList {
		var args struct{}
		if err := decodeStrict(raw, &args); err != nil {
			return nil, err
		}
		return map[string]any{"topics": knowledgeTopics()}, nil
	}
	var args struct {
		Topic string `json:"topic"`
	}
	if err := decodeStrict(raw, &args); err != nil {
		return nil, err
	}
	for _, topic := range knowledgeTopics() {
		if topic.ID == args.Topic {
			// Only registered IDs can select an embedded file.
			path := "knowledge/" + topic.ID + ".md"
			body, err := knowledgeFiles.ReadFile(path)
			if err != nil {
				return nil, err
			}
			return map[string]any{"topic": topic, "markdown": string(body), "source": "internal/agentquery/" + path}, nil
		}
	}
	return nil, fmt.Errorf("unknown knowledge topic %q; use knowledge.list", args.Topic)
}
