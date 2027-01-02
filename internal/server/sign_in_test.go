package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
	"lcroom/internal/store"
)

func TestDeskBrowserSignIn(t *testing.T) {
	st, h, p := reviewFixture(t)
	ctx := t.Context()
	const base = "http://127.0.0.1:7777"
	b := model.HumanBlock{Project: p, Provider: "claude_code", ControlKey: "caller", Key: "managed", SessionID: "director", URL: "https://login.example.test/account", Message: "Sign in on the requested page"}
	spec := ownerboard.Spec{BrowserSignIn: true, Kind: "review", Title: "Test", Key: "test", Detail: "Test"}
	manage := func(r ownerboard.Request) error {
		_, err := st.ManageOwnerCard(ctx, p, "claude_code", "caller", r, true)
		return err
	}
	if err := manage(ownerboard.Request{Action: "post", Card: &spec}); err == nil {
		t.Fatal("unverified sign-in")
	}
	failed := func(string, func(string) error) error { return errors.New("window hidden") }
	if _, _, err := st.PostBrowserSignIn(ctx, b, "test", failed); err == nil {
		t.Fatal("failed reveal created card")
	}
	if cards, err := st.OwnerCards(ctx, []string{p}); err != nil || len(cards) != 0 {
		t.Fatal("card despite failure", err)
	}
	visits := 0
	ok := func(id string, save func(string) error) error { visits++; return save("exact-fingerprint") }
	id, shown, err := st.PostBrowserSignIn(ctx, b, "test", ok)
	if err != nil || !shown {
		t.Fatal(err)
	}
	if repeat, shown, err := st.PostBrowserSignIn(ctx, b, "test", ok); err != nil || repeat != id || shown || visits != 1 {
		t.Fatal("replayed post", err)
	}
	if _, _, err := st.PostBrowserSignIn(ctx, b, "more", ok); err == nil {
		t.Fatal("overlapping card")
	}
	endpoint := "/api/owner-cards/" + id + "/open-browser"
	request := func(url, body, origin string, want int) string {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, base+url, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-LCR-Board", "1")
		r.RemoteAddr = "127.0.0.1:3123"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d want %d %s", url, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	inbox := request("/api/owner-cards?inbox=1", "", base, 200)
	var v struct {
		Cards    []ownerboard.Entry
		Controls []deskControl
	}
	if json.Unmarshal([]byte(inbox), &v) != nil || len(v.Cards) != 1 || !v.Cards[0].BrowserSignIn || len(v.Controls) != 0 || strings.Contains(inbox, b.URL) || strings.Contains(inbox, "exact-fingerprint") {
		t.Fatal(inbox)
	}
	blocks, err := st.HumanBlocks(ctx)
	if err != nil || len(blocks) != 1 || blocks[0].CardID != id {
		t.Fatal(blocks, err)
	}
	if err := st.ResolveHumanBlock(ctx, blocks[0].ID); err == nil {
		t.Fatal("manual settlement")
	}
	spoof := b
	spoof.Request = "browser:" + b.Message
	spoof.URL = "https://elsewhere.invalid"
	if err = st.RequestHumanBlock(ctx, spoof); err == nil {
		t.Fatal("overwrote verified handoff")
	}
	old := showSignIn
	defer func() { showSignIn = old }()
	opened := 0
	showSignIn = func(ctx context.Context, dir string, block model.HumanBlock, fp string, confirm func(string) error) error {
		opened++
		if block.CardID != id || fp != "exact-fingerprint" || block.Key != b.Key || block.SessionID != b.SessionID || block.URL != b.URL {
			t.Fatal("wrong destination")
		}
		if opened == 1 {
			return confirm("changed")
		}
		return confirm(fp)
	}
	request(endpoint, "{}", "https://elsewhere.invalid", 403)
	request(endpoint, `{"url":"https://elsewhere.invalid"}`, base, 400)
	if err = st.SetForgotten(ctx, p, true); err != nil {
		t.Fatal(err)
	}
	request(endpoint, "{}", base, 404)
	if err = st.SetForgotten(ctx, p, false); err != nil {
		t.Fatal(err)
	}
	request(endpoint, "{}", base, 409)
	request(endpoint, "{}", base, 200)
	if opened != 2 {
		t.Fatal(opened)
	}
	if err = st.CommentOwnerCard(ctx, id, "Still working", 1); err != nil {
		t.Fatal(err)
	}
	if _, err = st.BrowserSignIn(ctx, id); err != nil {
		t.Fatal("open or note cleared sign-in", err)
	}
	request("/api/owner-cards/"+id+"/answer", `{"choices":["Signed in"],"notes_seen":1}`, base, 200)
	request(endpoint, "{}", base, 409)
	if opened != 2 || st.SettledSignInKey(ctx, id) != b.Key {
		t.Fatal("stale open or wrong release")
	}
	if _, _, err = st.PostBrowserSignIn(ctx, b, "test", ok); err == nil {
		t.Fatal("reopened answered card")
	}
	next, _, err := st.PostBrowserSignIn(ctx, b, "another", ok)
	if err != nil {
		t.Fatal(err)
	}
	if err = manage(ownerboard.Request{Action: "withdraw", ID: next, Outcome: "No longer needed"}); err != nil {
		t.Fatal(err)
	}
	if blocks, err = st.HumanBlocks(ctx); err != nil || len(blocks) != 0 {
		t.Fatal(blocks, err)
	}
	if _, err = st.BrowserSignIn(ctx, next); !errors.Is(err, store.ErrReviewConflict) {
		t.Fatal(err)
	}
}
