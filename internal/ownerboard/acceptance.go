// Package ownerboard reads the owner-facing state of registered boards.
package ownerboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"lcroom/internal/control"

	"golang.org/x/net/html"
)

const maxBoardResponseBytes = 2 << 20
const maxOwnerCards = 256

type Card struct {
	ViewRevision string `json:"view_revision,omitempty"`
	ID           string `json:"id"`
	Title        string `json:"title"`
	Kind         string `json:"kind"`
	URL          string `json:"url"`
	AnswerSaved  bool   `json:"answer_saved"`
}

// The host config validates the base URL. The reader makes fixed GETs and
// connects directly to that host even when proxy variables are configured.
var boardClient = newBoardClient(2 * time.Second)

func newBoardClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func ReadAcceptance(ctx context.Context, baseURL string, legacy bool) ([]Card, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	var cards []Card
	var err error
	if legacy {
		cards, err = readLegacyCards(ctx, baseURL)
	} else {
		cards, err = readOwnerItems(ctx, baseURL)
	}
	if err != nil {
		return nil, err
	}

	state := struct {
		Items map[string]struct {
			Choice string `json:"choice"`
		} `json:"items"`
	}{}
	if err := readJSON(ctx, baseURL+"api/state", &state); err != nil {
		return nil, err
	}
	if state.Items == nil {
		return nil, fmt.Errorf("board state has no items map")
	}
	// Some legacy boards also publish the structured revision. Their
	// HTML remains authoritative for membership. Never guess a revision.
	if legacy && len(cards) > 0 {
		var feed ownerFeed
		if readJSON(ctx, baseURL+"api/owner", &feed) == nil && control.ValidBoardIdentifier(feed.ViewRevision) {
			active := map[string]int{}
			for _, item := range feed.Items {
				if item.Active != nil && *item.Active {
					active[item.ID]++
				}
			}
			for i := range cards {
				if active[cards[i].ID] == 1 {
					cards[i].ViewRevision = feed.ViewRevision
				}
			}
		}
	}
	for i := range cards {
		card := &cards[i]
		card.URL = CardURL(baseURL, card.ID)
		card.AnswerSaved = strings.TrimSpace(state.Items[card.ID].Choice) != ""
	}
	return cards, nil
}

func CardURL(baseURL, id string) string {
	return baseURL + "#" + url.PathEscape(id)
}

type ownerFeed struct {
	ViewRevision string `json:"view_revision"`
	Items        []struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Active *bool  `json:"active"`
	} `json:"items"`
}

func readOwnerItems(ctx context.Context, baseURL string) ([]Card, error) {
	var owner ownerFeed
	if err := readJSON(ctx, baseURL+"api/owner", &owner); err != nil {
		return nil, err
	}
	if !control.ValidBoardIdentifier(owner.ViewRevision) {
		owner.ViewRevision = ""
	}
	if owner.Items == nil {
		return nil, fmt.Errorf("owner endpoint has no items list")
	}
	cards := make([]Card, 0, len(owner.Items))
	seen := make(map[string]bool)
	for _, item := range owner.Items {
		if item.Active == nil {
			return nil, fmt.Errorf("owner endpoint omitted active state")
		}
		if !*item.Active {
			continue
		}
		if len(cards) == maxOwnerCards {
			return nil, fmt.Errorf("board has more than %d owner cards", maxOwnerCards)
		}
		if !control.ValidBoardIdentifier(item.ID) || seen[item.ID] {
			return nil, fmt.Errorf("owner endpoint returned an invalid or duplicate card ID")
		}
		seen[item.ID] = true
		cards = append(cards, Card{ID: item.ID, ViewRevision: owner.ViewRevision, Title: cardTitle(item.Title, item.ID), Kind: "owner_action"})
	}
	// Some board feeds expose only IDs. Use the same explicit HTML identity
	// as legacy boards. Never let display enrichment decide membership.
	for _, c := range cards {
		if c.Title == c.ID {
			enrichHeadings(ctx, baseURL, cards)
			break
		}
	}
	return cards, nil
}

func enrichHeadings(ctx context.Context, base string, cards []Card) {
	body, err := readBoard(ctx, base)
	if err != nil {
		return
	}
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return
	}
	titles := map[string]string{}
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode || !hasClass(n, "item") {
			continue
		}
		id := attribute(n, "data-id")
		if id == "" || attribute(n, "id") != id {
			continue
		}
		if _, duplicate := titles[id]; duplicate {
			titles[id] = ""
			continue
		}
		titles[id] = itemTitle(n)
	}
	for i, c := range cards {
		if c.Title == c.ID {
			cards[i].Title = cardTitle(titles[c.ID], c.ID)
		}
	}
}

func itemTitle(n *html.Node) string {
	for child := range n.ChildNodes() {
		if child.Type == html.ElementNode && child.Data == "h3" {
			return plainText(child, true)
		}
	}
	return ""
}

// Legacy acceptance boards have no owner JSON view. Their HTML groups owner
// actions under two explicit headings, and carries the same IDs as /api/state.
func readLegacyCards(ctx context.Context, baseURL string) ([]Card, error) {
	body, err := readBoard(ctx, baseURL)
	if err != nil {
		return nil, err
	}
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("read acceptance board page: %w", err)
	}
	cards := make([]Card, 0)
	seen := make(map[string]bool)
	group := ""
	recognized := false
	for node := range doc.Descendants() {
		if node.Type != html.ElementNode {
			continue
		}
		if node.Data == "h2" {
			group = ""
			switch plainText(node, false) {
			case "Needs you":
				group, recognized = "decision", true
			case "Ready for you to check":
				group, recognized = "check", true
			case "Now", "Being worked on", "Waiting on someone else", "Other running work":
				recognized = true
			}
			continue
		}
		if group == "" || node.Data != "div" || !hasClass(node, "item") {
			continue
		}
		if len(cards) == maxOwnerCards {
			return nil, fmt.Errorf("board has more than %d owner cards", maxOwnerCards)
		}
		id := attribute(node, "data-id")
		if !control.ValidBoardIdentifier(id) || attribute(node, "id") != id || seen[id] {
			return nil, fmt.Errorf("acceptance board page has an invalid or duplicate card ID")
		}
		seen[id] = true
		cards = append(cards, Card{ID: id, Title: cardTitle(itemTitle(node), id), Kind: group})
	}
	if !recognized {
		return nil, fmt.Errorf("page has no recognized acceptance board sections")
	}
	return cards, nil
}

func plainText(node *html.Node, skipID bool) string {
	var text strings.Builder
	for child := range node.ChildNodes() {
		switch {
		case child.Type == html.TextNode:
			text.WriteString(child.Data)
		case child.Type == html.ElementNode && child.Data != "script" && child.Data != "style":
			if !skipID || !hasClass(child, "id") {
				text.WriteString(plainText(child, skipID))
			}
		}
	}
	return strings.Join(strings.Fields(text.String()), " ")
}

func attribute(node *html.Node, name string) string {
	for _, attribute := range node.Attr {
		if attribute.Key == name {
			return attribute.Val
		}
	}
	return ""
}

func hasClass(node *html.Node, name string) bool {
	for class := range strings.FieldsSeq(attribute(node, "class")) {
		if class == name {
			return true
		}
	}
	return false
}

func cardTitle(title, id string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return id
	}
	const titleLimit = 240
	for i := range title {
		if i >= titleLimit {
			return title[:i] + "…"
		}
	}
	return title
}

func readJSON(ctx context.Context, endpoint string, value any) error {
	data, err := readBoard(ctx, endpoint)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, value); err != nil {
		return fmt.Errorf("invalid board response at %s: %w", endpoint, err)
	}
	return nil
}

func readBoard(ctx context.Context, endpoint string) ([]byte, error) {
	return readBoardWithClient(ctx, boardClient, endpoint)
}

func readBoardWithClient(ctx context.Context, client *http.Client, endpoint string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("board returned HTTP %d at %s", response.StatusCode, request.URL.Path)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBoardResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBoardResponseBytes {
		return nil, fmt.Errorf("board response exceeds %d bytes", maxBoardResponseBytes)
	}
	return data, nil
}
