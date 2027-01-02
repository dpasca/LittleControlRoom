package ownerboard

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

const ToolName = "owner_card"
const ToolDescription = "Post a decision, review or upcoming item to /boards. Use one stable key per project and version. Link another director's card by ID instead of duplicating their question. Set blocks and impact for prioritization. Read all notes and the full answer with get. Notes are feedback only, never approval. Act without waiting for another prompt. Close with verified evidence or an explicit blocker. If a comment or note asks a question, answer it in the outcome and set reply=true on close to keep it on the desk until read. Use withdraw for an unanswered review. Only the originating conversation or its handoff can read replies or close. No action permissions."

type Request struct {
	Action  string `json:"action"`
	ID      string `json:"id,omitempty"`
	Card    *Spec  `json:"card,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	Reply   bool   `json:"reply,omitempty"`
}

type Spec struct {
	BrowserSignIn bool         `json:"browser_sign_in,omitempty"` // Set only by the verified browser handoff.
	Key           string       `json:"key"`
	Kind          string       `json:"kind"`
	Title         string       `json:"title"`
	Detail        string       `json:"detail"`
	Due           string       `json:"due,omitempty"`
	Blocks        string       `json:"blocks,omitempty"`
	Impact        string       `json:"impact,omitempty"`
	DependsOn     string       `json:"depends_on,omitempty"`
	Questions     []Question   `json:"questions,omitempty"`
	Attachments   []Attachment `json:"attachments,omitempty"`
}

type Question struct {
	Text        string   `json:"text"`
	Options     []string `json:"options"`
	Recommended string   `json:"recommended,omitempty"`
}

type Attachment struct {
	Path    string `json:"path"`
	Caption string `json:"caption"`
}

type Media struct {
	Type   string `json:"type"`
	Digest string `json:"digest"`
}

type Answer struct {
	NotesSeen int      `json:"notes_seen,omitempty"`
	Choices   []string `json:"choices"`
	Comment   string   `json:"comment"`
}

type Note struct {
	Comment  string `json:"comment"`
	Created  int64  `json:"created"`
	Delivery string `json:"delivery"`
}

type Entry struct {
	AuthorProvider  model.SessionSource `json:"-"`
	AuthorSessionID string              `json:"-"`

	Notes []Note `json:"notes,omitempty"`

	ID      string `json:"id"`
	Project string `json:"project"`
	Spec
	Media       []Media   `json:"media,omitempty"`
	Created     time.Time `json:"created"`
	Answered    time.Time `json:"answered,omitzero"`
	Answer      *Answer   `json:"answer,omitempty"`
	Delivery    string    `json:"delivery,omitempty"`
	Delivered   time.Time `json:"delivered,omitzero"`
	Closed      time.Time `json:"closed,omitzero"`
	Outcome     string    `json:"outcome,omitempty"`
	Reply       bool      `json:"reply,omitempty"`
	UnreadReply bool      `json:"-"`
}

func (e Entry) State() string {
	switch {
	case !e.Closed.IsZero():
		return "closed"
	case e.Answer != nil:
		return "answered"
	default:
		return "open"
	}
}

func valid(s string, limit int) bool {
	return s == strings.TrimSpace(s) && s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit
}

func (s Spec) Validate() error {
	if !control.ValidBoardIdentifier(s.Key) || !valid(s.Title, 140) || !valid(s.Detail, 4000) {
		return errors.New("provide a stable key, title (140 characters) and detail (4000 characters)")
	}
	if s.Blocks != "" && !valid(s.Blocks, 220) || s.Impact != "" && (!slices.Contains([]string{"release", "store", "post"}, s.Impact) || s.Blocks == "") {
		return errors.New("provide what this blocks (up to 220 characters) for release, store or post impact")
	}
	if s.DependsOn != "" && !control.ValidBoardIdentifier(s.DependsOn) {
		return errors.New("invalid dependency id")
	}
	if s.Due != "" {
		if _, err := time.Parse(time.RFC3339, s.Due); err != nil {
			return errors.New("due must include time and time zone (RFC 3339)")
		}
	}
	switch s.Kind {
	case "decision":
		if len(s.Questions) == 0 {
			return errors.New("a decision needs questions")
		}
	case "review":
	case "upcoming":
		if s.Due == "" || len(s.Questions) > 0 {
			return errors.New("upcoming items need a date and cannot ask questions")
		}
	default:
		return errors.New("choose decision, review or upcoming")
	}
	if len(s.Questions) > 6 || len(s.Attachments) > 6 {
		return errors.New("at most six questions and six attachments")
	}
	for _, q := range s.Questions {
		if !valid(q.Text, 320) || len(q.Options) < 2 || len(q.Options) > 8 || q.Recommended != "" && !slices.Contains(q.Options, q.Recommended) {
			return errors.New("each question needs 2–8 options and any recommendation must match one")
		}
		for i, o := range q.Options {
			if !valid(o, 160) || slices.Contains(q.Options[:i], o) {
				return errors.New("provide distinct, nonempty options")
			}
		}
	}
	for _, a := range s.Attachments {
		if !valid(a.Caption, 180) || !valid(a.Path, 512) {
			return errors.New("each attachment needs a path and caption")
		}
	}
	return nil
}

func (s Spec) ValidateAnswer(a Answer) error {
	if s.Kind == "upcoming" || len(a.Choices) != len(s.Questions) || utf8.RuneCountInString(a.Comment) > 4000 || len(a.Choices) == 0 && strings.TrimSpace(a.Comment) == "" {
		return errors.New("complete each question or leave review feedback")
	}
	for i, q := range s.Questions {
		if !slices.Contains(q.Options, a.Choices[i]) {
			return errors.New("choose a listed option for each question")
		}
	}
	return nil
}

// Pin the reviewed bytes, without copying large assets into SQLite. Reopen
// through the same confined directory for playback and at first submission.
func (a Attachment) Open(project string) (*os.File, Media, error) {
	fail := errors.New("use a regular PNG, JPEG, WebP, MP4, WebM, TXT or Markdown file under out/review/ (up to 128 MiB)")
	if !fs.ValidPath(a.Path) || !strings.HasPrefix(a.Path, "out/review/") || strings.Contains(a.Path, "\\") {
		return nil, Media{}, fail
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		return nil, Media{}, fail
	}
	defer root.Close()
	part := ""
	var info fs.FileInfo
	for _, segment := range strings.Split(a.Path, "/") {
		if strings.HasPrefix(segment, ".") {
			return nil, Media{}, fail
		}
		part = path.Join(part, segment)
		info, err = root.Lstat(part)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return nil, Media{}, fail
		}
	}
	const limit = 128 << 20
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, Media{}, fail
	}
	f, err := root.Open(a.Path)
	if err != nil {
		return nil, Media{}, fail
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
		}
	}()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, Media{}, fail
	}
	types := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".mp4": "video/mp4", ".webm": "video/webm", ".txt": "text/plain; charset=utf-8", ".md": "text/plain; charset=utf-8"}
	mime := types[strings.ToLower(path.Ext(a.Path))]
	buf := make([]byte, 512)
	n, err := f.Read(buf)
	if err != nil || mime == "" || http.DetectContentType(buf[:n]) != mime || strings.HasPrefix(mime, "text/") && info.Size() > 256<<10 {
		return nil, Media{}, fail
	}
	h := sha256.New()
	h.Write(buf[:n])
	total, err := io.Copy(h, io.LimitReader(f, limit+1))
	if err != nil || total+int64(n) != info.Size() {
		return nil, Media{}, fail
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, Media{}, fail
	}
	ok = true
	return f, Media{Type: mime, Digest: fmt.Sprintf("%x", h.Sum(nil))}, nil
}

func (s Spec) Inspect(project string) ([]Media, error) {
	var result []Media
	for _, a := range s.Attachments {
		f, m, err := a.Open(project)
		if err != nil {
			return nil, err
		}
		f.Close()
		result = append(result, m)
	}
	return result, nil
}

func ToolSchema() map[string]any {
	type obj = map[string]any
	text := obj{"type": "string"}
	object := func(keys []string, p obj) obj {
		return obj{"type": "object", "required": keys, "properties": p, "additionalProperties": false}
	}
	list := func(item obj) obj { return obj{"type": "array", "items": item} }
	question := object([]string{"text", "options"}, obj{"text": text, "options": list(text), "recommended": text})
	attachment := object([]string{"path", "caption"}, obj{"path": obj{"type": "string", "description": "Project-relative out/review/ path. PNG, JPEG, WebP, MP4, WebM, plain text or Markdown. Keep the file unchanged."}, "caption": text})
	card := object([]string{"key", "kind", "title", "detail"}, obj{
		"key": text, "kind": obj{"type": "string", "enum": []string{"decision", "review", "upcoming"}, "description": "For sign-in use request_browser_attention with sign_in_key. Never post a plain card asking the user to find or sign in to a browser."}, "title": text, "detail": text,
		"due": obj{"type": "string", "description": "RFC 3339 with time zone. Required for upcoming."}, "depends_on": text,
		"blocks":    obj{"type": "string", "description": "What is waiting on this decision, in plain words. Required with impact."},
		"impact":    obj{"type": "string", "enum": []string{"release", "store", "post"}},
		"questions": list(question), "attachments": list(attachment),
	})
	return object([]string{"action"}, obj{"action": obj{"type": "string", "enum": []string{"post", "get", "close", "withdraw"}}, "id": text, "card": card, "outcome": text,
		"reply": obj{"type": "boolean", "description": "On close only. Set true when the outcome answers a question in the user's comment or notes. It stays on the desk until marked read and asks for no decision."},
	})
}
