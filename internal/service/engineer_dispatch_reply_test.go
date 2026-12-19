package service

import (
	"strings"
	"testing"

	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/store"
)

const (
	replyWorkerKey     = "worker-control-key"
	replyCallerThread  = "producer-thread"
	replyWorkerSession = "worker-session"
)

type replyTestEndpoint struct {
	path     string
	provider control.Provider
	key      string
	session  string
}

var (
	replyTestDirector = replyTestEndpoint{dispatchCallerPath, control.ProviderCodex, dispatchCallerKey, replyCallerThread}
	replyTestWorker   = replyTestEndpoint{dispatchWorkerPath, control.ProviderClaudeCode, replyWorkerKey, replyWorkerSession}
)

func bindReplyTestEndpoints(t *testing.T, st *store.Store) {
	t.Helper()
	for _, endpoint := range []replyTestEndpoint{replyTestDirector, replyTestWorker} {
		if err := st.BindEngineerSession(t.Context(), endpoint.path, sessionSourceFromControlProvider(endpoint.provider), endpoint.key, endpoint.session); err != nil {
			t.Fatal(err)
		}
	}
}

// sendReplyTestMessage proposes and delivers engineer.send_prompt from one
// session to another and reports whether the host classified it as a reply.
func sendReplyTestMessage(t *testing.T, st *store.Store, opID string, from, to replyTestEndpoint, prompt string) (control.EngineerMessage, bool) {
	t.Helper()
	ctx := t.Context()
	op := createDispatchTestOperation(t, st, opID, from.path, string(from.provider), from.key, control.CapabilityEngineerSendPrompt,
		map[string]any{"project_path": to.path, "provider": to.provider, "session_mode": "resume_or_new", "target_session_id": to.session, "prompt": prompt})
	message, err := st.CreateEngineerMessage(ctx, control.EngineerMessage{
		OperationID: op.ID, ProjectPath: to.path, Provider: to.provider,
		SessionMode: control.SessionModeResumeOrNew, TargetSessionID: to.session, Prompt: prompt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, claimed, err := st.ClaimEngineerMessage(ctx, message.ID, to.session); err != nil || !claimed {
		t.Fatalf("claim %s: claimed=%t err=%v", opID, claimed, err)
	}
	reply, err := st.EngineerMessageRepliesToDispatcher(ctx, message)
	if err != nil {
		t.Fatal(err)
	}
	message, err = st.RecordEngineerMessageState(ctx, message.ID, control.EngineerMessageDelivered, to.session, "delivered", nil)
	if err != nil {
		t.Fatal(err)
	}
	return message, reply
}

func replyTestCompletion(endpoint replyTestEndpoint, summary string) EngineerTurnCompletion {
	return EngineerTurnCompletion{
		ProjectPath: endpoint.path, Provider: sessionSourceFromControlProvider(endpoint.provider),
		SessionID: endpoint.session, Summary: summary,
	}
}

func TestWorkerReplyToDispatcherArmsNoReverseReport(t *testing.T) {
	svc, st := newEngineerDispatchTestService(t)
	bindReplyTestEndpoints(t, st)

	if _, reply := sendReplyTestMessage(t, st, "lcrop_request", replyTestDirector, replyTestWorker, "Render the comparison."); reply {
		t.Fatal("the director's request was classified as a reply")
	}
	if _, reply := sendReplyTestMessage(t, st, "lcrop_report", replyTestWorker, replyTestDirector, "The comparison is ready."); !reply {
		t.Fatal("the worker's report to its dispatcher was classified as a new request")
	}
	if _, routed, err := routeSingleEngineerDispatch(t, svc, replyTestCompletion(replyTestDirector, "Shown to the owner.")); err != nil || routed {
		t.Fatalf("the director's turn was reported back to its worker: routed=%t err=%v", routed, err)
	}
	dispatch, routed, err := routeSingleEngineerDispatch(t, svc, replyTestCompletion(replyTestWorker, "Comparison rendered."))
	if err != nil || !routed || dispatch.CallerSessionID != replyCallerThread {
		t.Fatalf("worker turn report = %#v, routed=%t err=%v", dispatch, routed, err)
	}

	// A later request from the director still re-arms its own exchange.
	if _, reply := sendReplyTestMessage(t, st, "lcrop_follow_up", replyTestDirector, replyTestWorker, "Add a 3 degree variant."); reply {
		t.Fatal("the director's follow-up was classified as a reply")
	}
	if _, routed, err := routeSingleEngineerDispatch(t, svc, replyTestCompletion(replyTestWorker, "Variant added.")); err != nil || !routed {
		t.Fatalf("follow-up report routed=%t err=%v", routed, err)
	}
}

func TestFirstRequestDefinesTheDispatcherOfAPair(t *testing.T) {
	svc, st := newEngineerDispatchTestService(t)
	bindReplyTestEndpoints(t, st)

	// The worker writes first, so the director answers it.
	if _, reply := sendReplyTestMessage(t, st, "lcrop_worker_first", replyTestWorker, replyTestDirector, "Can you review the clip?"); reply {
		t.Fatal("an opening request was classified as a reply")
	}
	if _, reply := sendReplyTestMessage(t, st, "lcrop_director_answer", replyTestDirector, replyTestWorker, "Reviewed; keep 5 degrees."); !reply {
		t.Fatal("the answer to an opening request armed a reverse report")
	}
	if _, routed, err := routeSingleEngineerDispatch(t, svc, replyTestCompletion(replyTestWorker, "Noted.")); err != nil || routed {
		t.Fatalf("the answered session reported back: routed=%t err=%v", routed, err)
	}
	if _, routed, err := routeSingleEngineerDispatch(t, svc, replyTestCompletion(replyTestDirector, "Review done.")); err != nil || !routed {
		t.Fatalf("the requested review was not reported: routed=%t err=%v", routed, err)
	}
}

func TestLegacyReturnAddressesInBothDirectionsReportOneWay(t *testing.T) {
	ctx := t.Context()
	svc, st := newEngineerDispatchTestService(t)
	bindReplyTestEndpoints(t, st)
	for _, row := range []model.EngineerDispatch{
		{OriginOperationID: "lcrop_legacy_forward", WorkerProjectPath: replyTestWorker.path, WorkerProvider: model.SessionSourceClaudeCode, WorkerSessionID: replyWorkerSession,
			CallerProjectPath: replyTestDirector.path, CallerProvider: model.SessionSourceCodex, CallerSessionKey: dispatchCallerKey, CallerSessionID: replyCallerThread},
		{OriginOperationID: "lcrop_legacy_reverse", WorkerProjectPath: replyTestDirector.path, WorkerProvider: model.SessionSourceCodex, WorkerSessionID: replyCallerThread,
			CallerProjectPath: replyTestWorker.path, CallerProvider: model.SessionSourceClaudeCode, CallerSessionKey: replyWorkerKey, CallerSessionID: replyWorkerSession},
	} {
		created, err := st.CreateEngineerDispatch(ctx, row)
		if err != nil {
			t.Fatal(err)
		}
		// Settle the legacy exchanges so only new deliveries can arm them.
		if _, _, err := st.MarkEngineerDispatchReplyReady(ctx, created.ID, created.ReplySeq, row.WorkerSessionID, "legacy report", "", false); err != nil {
			t.Fatal(err)
		}
		if _, err := st.RecordEngineerDispatchReplySent(ctx, created.ID, created.ReplySeq, "lcrmsg_legacy"); err != nil {
			t.Fatal(err)
		}
	}
	if _, reply := sendReplyTestMessage(t, st, "lcrop_report_again", replyTestWorker, replyTestDirector, "Another update."); !reply {
		t.Fatal("the newer legacy direction re-armed a reverse report")
	}
	if _, routed, err := routeSingleEngineerDispatch(t, svc, replyTestCompletion(replyTestDirector, "Read it.")); err != nil || routed {
		t.Fatalf("legacy reverse report routed=%t err=%v", routed, err)
	}
	if _, reply := sendReplyTestMessage(t, st, "lcrop_request_again", replyTestDirector, replyTestWorker, "Next task."); reply {
		t.Fatal("the older legacy direction stopped arming reports")
	}
	if _, routed, err := routeSingleEngineerDispatch(t, svc, replyTestCompletion(replyTestWorker, "Next task done.")); err != nil || !routed {
		t.Fatalf("legacy forward report routed=%t err=%v", routed, err)
	}
}

func TestDirectReportFoldsTheDuplicateTurnReport(t *testing.T) {
	ctx := t.Context()
	svc, st := newEngineerDispatchTestService(t)
	bindReplyTestEndpoints(t, st)
	sendReplyTestMessage(t, st, "lcrop_direct_request", replyTestDirector, replyTestWorker, "Render the comparison.")
	direct, _ := sendReplyTestMessage(t, st, "lcrop_direct_report", replyTestWorker, replyTestDirector, "The comparison is ready.")

	dispatch, routed, err := routeSingleEngineerDispatch(t, svc, replyTestCompletion(replyTestWorker, "Ready; one correction to my report."))
	if err != nil || !routed || !dispatch.RoutineCompletion || !dispatch.RoutineAfterDirectReport || dispatch.DirectReportMessageID != direct.ID {
		t.Fatalf("turn report after a direct report = %#v, routed=%t err=%v", dispatch, routed, err)
	}
	report, err := st.GetEngineerMessage(ctx, dispatch.ReplyMessageID)
	if err != nil || report.CompletionSender != "game--todo-fly-1" || report.CompletionStatus != model.EngineerActivityReportedDirectly ||
		!strings.Contains(report.Prompt, EngineerDirectReportLinePrefix+direct.ID+EngineerDirectReportLineSuffix) ||
		!strings.Contains(report.Prompt, "one correction to my report") {
		t.Fatalf("folded report = %#v, %v", report, err)
	}
	if _, claimed, err := st.ClaimEngineerMessage(ctx, report.ID, replyCallerThread); err != nil || !claimed {
		t.Fatalf("claim report: claimed=%t err=%v", claimed, err)
	}
	report.State = control.EngineerMessageDelivering
	activity, err := st.RecordCompletionTranscriptActivity(ctx, report, replyCallerThread, "item-report")
	if err != nil || activity.Label() != "game--todo-fly-1 · "+model.EngineerActivityReportedDirectly {
		t.Fatalf("folded activity = %#v (%q), %v", activity, activity.Label(), err)
	}
	if source, _, ok := ParseEngineerReport(EngineerMessagePreamble + "x\n\n" + report.Prompt); !ok || source.SessionID != replyWorkerSession {
		t.Fatalf("report header no longer parses: %#v ok=%t", source, ok)
	}

	// A new request clears the earlier direct report.
	sendReplyTestMessage(t, st, "lcrop_direct_next", replyTestDirector, replyTestWorker, "Add a variant.")
	dispatch, routed, err = routeSingleEngineerDispatch(t, svc, replyTestCompletion(replyTestWorker, "Variant added."))
	if err != nil || !routed || dispatch.RoutineCompletion || dispatch.DirectReportMessageID != "" {
		t.Fatalf("next report inherited the direct report: %#v, routed=%t err=%v", dispatch, routed, err)
	}
}

func TestDirectReportStaysExpandedWhenTheTurnNeedsAttention(t *testing.T) {
	for _, scenario := range []string{"failure", "interrupted", "claude caller"} {
		t.Run(scenario, func(t *testing.T) {
			svc, st := newEngineerDispatchTestService(t)
			director := replyTestDirector
			if scenario == "claude caller" {
				director.provider = control.ProviderClaudeCode
			}
			for _, endpoint := range []replyTestEndpoint{director, replyTestWorker} {
				if err := st.BindEngineerSession(t.Context(), endpoint.path, sessionSourceFromControlProvider(endpoint.provider), endpoint.key, endpoint.session); err != nil {
					t.Fatal(err)
				}
			}
			sendReplyTestMessage(t, st, "lcrop_attention_request", director, replyTestWorker, "Render.")
			direct, _ := sendReplyTestMessage(t, st, "lcrop_attention_report", replyTestWorker, director, "Partial result.")
			completion := replyTestCompletion(replyTestWorker, "Stopped early.")
			switch scenario {
			case "failure":
				completion.Problem = "render crashed"
			case "interrupted":
				completion.Interrupted = true
			}
			dispatch, routed, err := routeSingleEngineerDispatch(t, svc, completion)
			if err != nil || !routed || dispatch.RoutineCompletion || dispatch.DirectReportMessageID != direct.ID {
				t.Fatalf("report = %#v, routed=%t err=%v", dispatch, routed, err)
			}
		})
	}
}

func TestClaudeWorkerConfirmedCompletionIsRoutine(t *testing.T) {
	ctx := t.Context()
	svc, st := newEngineerDispatchTestService(t)
	bindReplyTestEndpoints(t, st)
	request, _ := sendReplyTestMessage(t, st, "lcrop_claude_request", replyTestDirector, replyTestWorker, "Render the comparison.")
	completion := replyTestCompletion(replyTestWorker, "Comparison rendered; nothing needs the owner.")
	completion.ConfirmedRoutineMessageID = request.ID
	dispatch, routed, err := routeSingleEngineerDispatch(t, svc, completion)
	if err != nil || !routed || !dispatch.RoutineCompletion || dispatch.RoutineAfterDirectReport {
		t.Fatalf("confirmed Claude Code report = %#v, routed=%t err=%v", dispatch, routed, err)
	}
	report, err := st.GetEngineerMessage(ctx, dispatch.ReplyMessageID)
	if err != nil || report.CompletionSender != "game--todo-fly-1" || report.CompletionStatus != "" {
		t.Fatalf("routine report = %#v, %v", report, err)
	}
}
