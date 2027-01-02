package model

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

const HumanBlockLabel = "needs action"
const HumanBlockMarker = "BLOCKED: " + HumanBlockLabel

type HumanBlock struct {
	CardID     string    `json:"-"` // A sign-in card owns this wait until answer or withdrawal.
	ID         int64     `json:"id"`
	Project    string    `json:"project"`
	SessionID  string    `json:"session_id"`
	Provider   string    `json:"provider"`
	Message    string    `json:"message"`
	URL        string    `json:"url"`
	Since      time.Time `json:"since"`
	PageURL    string    `json:"-"` // Operator-provided reopenable page; HTTP uses URL without query or fragment.
	ControlKey string    `json:"-"`
	Key        string    `json:"-"`
	Request    string    `json:"-"`
}

func (b HumanBlock) Notice() string {
	where := b.URL
	if where == "" {
		where = b.Project
	}
	return fmt.Sprintf(HumanBlockMarker+" — %s at %s, since %s", b.Message, where, b.Since.Local().Format(time.RFC3339))
}

// HandoffURL keeps the page location while discarding login tokens and credentials.
func HandoffURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	u.ForceQuery = false
	return u.String()
}
