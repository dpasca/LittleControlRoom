package tui

import (
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"lcroom/internal/codexapp"
	"lcroom/internal/control"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
	"lcroom/internal/service"
	"lcroom/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use the actual mailbox, cold launch and submission path, replacing only the
// provider process with a deterministic director that records a local effect.
func TestDeskActionThroughMailbox(t *testing.T) {
	for _, mode := range []string{"stopped", "busy", "handoff", "restart"} {
		t.Run(mode, func(t *testing.T) {
			m, st := wakeupsTestModel(t)
			ctx, path := t.Context(), t.TempDir()
			const source = model.SessionSourceClaudeCode
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			check(st.UpsertProjectState(ctx, model.ProjectState{Path: path, Name: "Fixture", PresentOnDisk: true, InScope: true}))
			check(st.BindEngineerSession(ctx, path, source, "key", "saved"))
			spec := ownerboard.Spec{Title: "Choose", Kind: "decision", Detail: "Only a synthetic marker", Key: "synthetic", Questions: []ownerboard.Question{{Text: "Which?", Options: []string{"A", "B"}}}}
			post, err := st.ManageOwnerCard(ctx, path, source, "key", ownerboard.Request{Action: "post", Card: &spec}, false)
			check(err)
			id := post["id"].(string)
			m.mobileServerStatus.DeskURL = "http://127.0.0.1:1234/boards"
			m.allProjects = []model.ProjectSummary{{Path: path, Name: "Fixture", PresentOnDisk: true, InScope: true, LatestSessionSource: source}}
			poll := func(want int) {
				t.Helper()
				loaded := m.pollHumanBlocks()().(humanBlocksLoaded)
				if loaded.err != nil || loaded.decisions != want {
					t.Fatal("desk count", loaded)
				}
				next, _ := m.update(loaded)
				m = next.(Model)
				if strings.Contains(m.attentionLine(160), "alt+d · Decisions (1)") != (want == 1) {
					t.Fatal(m.attentionLine(160))
				}
			}
			poll(1)
			m.privacyMode = true
			m.allProjects[0].CategoryPrivate = true
			poll(0)
			m.allProjects[0].CategoryPrivate = false
			poll(1)
			check(st.CommentOwnerCard(ctx, id, "use fixture only", 1))
			notes, err := st.ListQueuedEngineerMessages(ctx, 5)
			check(err)
			if len(notes) != 1 || notes[0].ExpiresAt.IsZero() {
				t.Fatal("note should retain normal expiry")
			}
			_, err = st.RecordEngineerMessageState(ctx, notes[0].ID, control.EngineerMessageDelivered, "saved", "ok", nil)
			check(err)
			if mode == "restart" {
				cfg := m.svc.Config()
				check(st.Close())
				st, err = store.Open(cfg.DBPath)
				check(err)
				defer st.Close()
				m.svc = service.New(cfg, st, events.NewBus(), nil)
			}
			answer := ownerboard.Answer{Choices: []string{"B"}, NotesSeen: 1, Comment: "Only with note"}
			check(st.AnswerOwnerCard(ctx, id, answer))
			poll(0)
			check(st.AnswerOwnerCard(ctx, id, answer))
			if err = st.AnswerOwnerCard(ctx, id, ownerboard.Answer{Choices: []string{"A"}, NotesSeen: 1}); err == nil {
				t.Fatal("second answer replaced the first")
			}
			target, key := "saved", "key"
			if mode == "handoff" {
				target, key = "successor", "next"
				check(st.BindEngineerSession(ctx, path, source, key, target))
				_, err = st.RecordEngineerSessionSuccession(ctx, store.EngineerSessionSuccession{ProjectPath: path, Provider: source, SessionID: "saved", SessionKey: "key", SuccessorProvider: source, SuccessorSessionID: target, SuccessorSessionKey: key})
				check(err)
			}
			expired, err := st.ExpireOverdueEngineerMessages(ctx, time.Now().Add(72*time.Hour))
			check(err)
			if len(expired) > 0 {
				t.Fatal("lost while asleep")
			}
			live := &fakeCodexSession{projectPath: path, snapshot: codexapp.Snapshot{Provider: codexapp.ProviderClaudeCode, ThreadID: target, Started: true, Phase: codexapp.SessionPhaseIdle}}
			m.claudeAPIKeyWarningAcknowledged = true
			m.codexManager = codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, _ func()) (codexapp.Session, error) {
				if mode != "busy" && (req.ResumeID != target || req.Prompt != "" || !req.RequireResumeID || !req.RequireExactIdleThread || req.ForceNew) {
					t.Fatal("unverified cold resume", req.ResumeID)
				}
				return live, nil
			})
			loaded := m.loadEngineerMessagesCmd(true)().(engineerMessagesLoadedMsg)
			check(loaded.err)
			if len(loaded.messages) != 1 || loaded.messages[0].TargetSessionID != target {
				t.Fatal("wrong message", loaded.messages)
			}
			if mode == "busy" {
				live.snapshot.Busy = true
				live.snapshot.Phase = codexapp.SessionPhaseRunning
				_, _, err = m.codexManager.Open(codexapp.LaunchRequest{ProjectPath: path, Provider: codexapp.ProviderClaudeCode})
				check(err)
				if d := m.engineerMessageDisposition(loaded.messages[0]); !d.wait || d.waitReason != "recipient-busy" {
					t.Fatal("busy recipient interrupted", d.waitReason)
				}
				live.snapshot.Busy = false
				live.snapshot.Phase = codexapp.SessionPhaseIdle
			}
			next, claim := m.applyEngineerMessagesLoaded(loaded)
			if claim == nil {
				t.Fatal("not claimed")
			}
			m = next.(Model)
			claimed := claim().(engineerMessageClaimedMsg)
			_, deliver := m.applyEngineerMessageClaimed(claimed)
			if deliver == nil {
				t.Fatal("no delivery")
			}
			deliver()
			receipt, err := st.GetEngineerMessage(ctx, claimed.message.ID)
			check(err)
			if receipt.State != control.EngineerMessageDelivered || len(live.submitted) != 1 || !strings.Contains(live.submitted[0], id) {
				t.Fatalf("delivery %s %s submitted %d", receipt.State, receipt.LastError, len(live.submitted))
			}
			ref := store.EngineerSessionRef{ProjectPath: path, Provider: source, SessionID: target}
			checks, err := st.DeskChecks(ctx, ref)
			check(err)
			if len(checks) != 1 || !strings.Contains(checks[0], id) {
				t.Fatal("missing outstanding outcome", checks)
			}
			got, err := st.ManageOwnerCard(ctx, path, source, key, ownerboard.Request{Action: "get", ID: id}, false)
			check(err)
			card := got["card"].(ownerboard.Entry)
			if len(card.Notes) != 1 || card.Notes[0].Comment != "use fixture only" || card.Answer.Comment != answer.Comment || card.Answer.Choices[0] != "B" {
				t.Fatal("wrong conditions")
			}
			check(os.WriteFile(filepath.Join(path, "marker"), []byte(card.Answer.Choices[0]), 0600))
			effect, err := os.ReadFile(filepath.Join(path, "marker"))
			check(err)
			_, err = st.ManageOwnerCard(ctx, path, source, key, ownerboard.Request{Action: "close", ID: id, Outcome: "Verified marker " + string(effect)}, false)
			check(err)
			checks, err = st.DeskChecks(ctx, ref)
			check(err)
			if len(checks) != 0 {
				t.Fatal("resolved answer flagged", checks)
			}
			if replay := m.loadEngineerMessagesCmd(true)().(engineerMessagesLoadedMsg); replay.err != nil || len(replay.messages) != 0 {
				t.Fatal("replayed", replay.err)
			}
		})
	}
}

func TestDeskDividerPreservesHeaderAndGeometry(t *testing.T) {
	m, _ := wakeupsTestModel(t)
	m.width, m.height = 120, 36
	header := m.renderTopStatusLine(m.width)
	pane := m.renderFramedPane("Project row", m.width, 7, true)
	if m.withAttentionBorder(pane, m.width) != pane {
		t.Fatal("idle divider changed")
	}
	m.deskDecisions = 3
	m.humanBlocks = []model.HumanBlock{{ID: 1, Project: "/fixture", Message: "Confirm device"}}
	m.externalControlConfirmation = &externalControlConfirmationState{}
	if got := m.renderTopStatusLine(m.width); got != header {
		t.Fatalf("alerts displaced header: %q", got)
	}
	for _, width := range []int{32, 72, 120} {
		for _, original := range []string{m.renderFramedPane("Project row", width, 7, true), m.renderHFramedPane("Transcript", width, 7, true)} {
			shown := m.withAttentionBorder(original, width)
			first, rest, _ := strings.Cut(shown, "\n")
			_, want, _ := strings.Cut(original, "\n")
			if lipgloss.Width(first) != width || rest != want {
				t.Fatalf("pane resized or overwritten %d %q", width, shown)
			}
			for _, key := range []string{"alt+d", "ctrl+g", "alt+w"} {
				if !strings.Contains(ansi.Strip(first), key) {
					t.Fatalf("missing %s at width %d in %q", key, width, first)
				}
			}
		}
	}
	m.humanBlocks[0].Request = "control:" + m.externalControlConfirmation.operation.ID
	if line := m.attentionLine(120); strings.Contains(line, "alt+w") || !strings.Contains(line, "ctrl+g") {
		t.Fatalf("double warning %q", line)
	}
}
