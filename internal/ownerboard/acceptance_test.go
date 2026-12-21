package ownerboard

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOwnerHeadingsExactBinding(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/owner":
			io.WriteString(w, `{"items":[{"id":"A","active":true},{"id":"B","active":true},{"id":"C","active":true},{"id":"D","active":false}]}`)
		case "/api/state":
			io.WriteString(w, `{"items":{"A":{"choice":"Reject"}}}`)
		case "/":
			io.WriteString(w, `<div class="item" id="A" data-id="A"><h3><span class="id">A</span>Replace <em>this</em> build?</h3></div>
 <div class="item" id="B" data-id="D"><h3>Other</h3></div>
 <div class="item" id="C" data-id="C"><h3>Ambiguous</h3></div><div class="item" id="C" data-id="C"><h3>Conflict</h3></div>`)
		}
	}))
	defer server.Close()
	cards, err := ReadAcceptance(t.Context(), server.URL+"/", false)
	if err != nil || len(cards) != 3 || !cards[0].AnswerSaved || cards[0].Title != "Replace this build?" || cards[1].Title != "B" || cards[2].Title != "C" {
		t.Fatal(cards, err)
	}
}

func TestLegacyRevisionRequiresActiveIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/owner":
			io.WriteString(w, `{"view_revision":"rev3","items":[{"id":"A","active":true},{"id":"B","active":false}]}`)
		case "/api/state":
			io.WriteString(w, `{"items":{}}`)
		case "/":
			io.WriteString(w, `<h2>Needs you</h2><div class="item" id="A" data-id="A"><h3>One</h3></div><div class="item" id="B" data-id="B"><h3>Two</h3></div>`)
		}
	}))
	defer server.Close()
	cards, err := ReadAcceptance(t.Context(), server.URL+"/", true)
	if err != nil || len(cards) != 2 || cards[0].ViewRevision != "rev3" || cards[1].ViewRevision != "" {
		t.Fatal(cards, err)
	}
}
