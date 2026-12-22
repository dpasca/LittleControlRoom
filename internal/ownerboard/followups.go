package ownerboard

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"time"

	"lcroom/internal/control"
)

// The adapter may consult the host for a fresh visibility snapshot.
var followupClient = newBoardClient(8 * time.Second)

type Followup struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Project string    `json:"project_path"`
	Since   time.Time `json:"since,omitzero"`
	Due     time.Time `json:"due,omitzero"`
	URL     string    `json:"url"`
}

type Followups struct {
	State string     `json:"state"`
	URL   string     `json:"url,omitempty"`
	Items []Followup `json:"items,omitempty"`
}

// ReadFollowups reuses the bounded, direct board client. The optional adapter
// supplies text only. It cannot choose an origin, a route or a review action.
func ReadFollowups(ctx context.Context, origin string, visible map[string]bool) Followups {
	u, err := url.Parse(origin)
	if err != nil || !ValidOwnerBoardURL(u) {
		return Followups{State: "invalid"}
	}
	u.Path = "/"
	base := u.String()
	out := Followups{State: "offline", URL: base + "#today"}
	var feed struct {
		Version  int        `json:"version"`
		AsOf     time.Time  `json:"as_of"`
		Complete bool       `json:"complete"`
		Items    []Followup `json:"items"`
	}
	data, err := readBoardWithClient(ctx, followupClient, base+"api/owner-followups")
	if err != nil || json.Unmarshal(data, &feed) != nil {
		return out
	}
	if feed.Version != 1 || feed.Items == nil || len(feed.Items) > maxOwnerCards {
		out.State = "invalid"
		return out
	}
	if age := time.Since(feed.AsOf); age > 2*time.Minute || age < -30*time.Second {
		out.State = "stale"
		return out
	}
	out.State = "partial"
	if feed.Complete {
		out.State = "current"
	}
	seen := map[string]bool{}
	for _, item := range feed.Items {
		if !filepath.IsAbs(item.Project) || filepath.Clean(item.Project) != item.Project {
			out.State = "partial"
			continue
		}
		if !visible[item.Project] {
			continue
		}
		if !control.ValidBoardIdentifier(item.ID) || !valid(item.Title, 2000) || item.URL != "/#today" {
			out.State = "partial"
			continue
		}
		if seen[item.ID] {
			// Conflicting copies have no authoritative winner.
			return Followups{State: "invalid", URL: out.URL}
		}
		seen[item.ID] = true
		item.URL = out.URL
		out.Items = append(out.Items, item)
	}
	return out
}

// ValidOwnerBoardURL permits a fixed numeric loopback origin only.
func ValidOwnerBoardURL(u *url.URL) bool {
	if u == nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	port, err := strconv.Atoi(u.Port())
	return ip != nil && ip.IsLoopback() && err == nil && port > 0 && port <= 65535
}
