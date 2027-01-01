package sessionmodel

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"unicode"

	"lcroom/internal/config"
	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/opencodesqlite"
)

type ModelPinReader interface {
	SessionModelPin(context.Context, string, model.SessionSource, string) (model.AgentTaskModelSelection, error)
}

type SessionModelStatus struct {
	Actual, Chosen, Pin, Resolved string
	Follows, UnknownPin           bool
}

func (s SessionModelStatus) Mismatch() bool {
	return !s.UnknownPin && s.Pin == "" && s.Actual != "" && s.Chosen != "" && s.Actual != s.Chosen && s.Actual != s.Resolved
}

func (s SessionModelStatus) Label() string {
	label := s.Actual
	if label == "" {
		label = "model unknown"
	}
	switch {
	case s.UnknownPin:
		return label + " · pin unknown"
	case s.Pin != "":
		return label + " · pinned " + s.Pin
	case s.Mismatch():
		return label + " · differs from " + s.Chosen
	}
	return label
}

// Read only after project disclosure, on demand and off the UI thread.
// A desired model (including a pending pin) is never evidence of a past run.
func ReadSessionModel(ctx context.Context, pins ModelPinReader, settings config.EditableSettings, session model.SessionEvidence) SessionModelStatus {
	target := settings.EmbeddedTarget(string(session.Source))
	s := SessionModelStatus{Chosen: target.Model, Follows: target.Follow, Actual: observedSessionModel(ctx, session)}
	if pins != nil {
		pin, err := pins.SessionModelPin(ctx, session.ProjectPath, session.Source, session.ExternalID())
		s.UnknownPin = err != nil
		if err == nil {
			s.Pin = pin.Model
		}
	}
	// A provider can publish the concrete version behind a selectable alias.
	// Use only its own catalog for equivalence, never infer from a name.
	if s.Mismatch() && session.Source == model.SessionSourceClaudeCode {
		if reader, ok := pins.(interface {
			EngineerModelCatalog(context.Context, control.Provider) (control.EngineerModelCatalog, error)
		}); ok {
			if catalog, err := reader.EngineerModelCatalog(ctx, control.ProviderClaudeCode); err == nil {
				for _, option := range catalog.Models {
					if option.Model == s.Chosen {
						s.Resolved = option.ResolvedModel
						break
					}
				}
			}
		}
	}
	return s
}

func modelID(value string) string {
	if value == "<synthetic>" || len(value) > 200 || strings.IndexFunc(value, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }) >= 0 {
		return ""
	}
	return value
}

func observedSessionModel(ctx context.Context, s model.SessionEvidence) string {
	if s.SessionFile == "" || ctx.Err() != nil {
		return ""
	}
	if s.Source == model.SessionSourceOpenCode {
		path, id, ok := strings.Cut(s.SessionFile, "#session:")
		if !ok || path == "" || id == "" || id != s.ExternalID() {
			return ""
		}
		uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
		db, err := opencodesqlite.Open(uri.String())
		if err != nil {
			return ""
		}
		defer db.Close()
		var provider, name string
		err = db.QueryRowContext(ctx, `SELECT json_extract(data,'$.providerID'),json_extract(data,'$.modelID')
   FROM message WHERE session_id=? AND json_extract(data,'$.role')='assistant'
   ORDER BY time_created DESC,id DESC LIMIT 1`, id).Scan(&provider, &name)
		if err != nil || provider == "" || name == "" {
			return ""
		}
		return modelID(provider + "/" + name)
	}
	info, err := os.Lstat(s.SessionFile)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(s.SessionFile)
	if err != nil {
		return ""
	}
	defer f.Close()
	start := max(0, info.Size()-(1<<20))
	data := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(data, start); err != nil {
		return ""
	}
	lines := bytes.Split(data, []byte{'\n'})
	if start > 0 {
		lines = lines[1:]
	}
	for i := len(lines) - 1; i >= 0 && ctx.Err() == nil; i-- {
		var row struct {
			Type, Model      string
			Message, Payload struct{ Model string }
			IsSidechain      bool
			ParentToolUseID  string `json:"parent_tool_use_id"`
		}
		if json.Unmarshal(lines[i], &row) != nil {
			continue
		}
		var name string
		switch s.Source {
		case model.SessionSourceClaudeCode:
			if row.Type == "assistant" && !row.IsSidechain && row.ParentToolUseID == "" {
				name = row.Message.Model
			}
		case model.SessionSourceCodex:
			if row.Type == "turn_context" {
				name = row.Payload.Model
			}
		case model.SessionSourceLCAgent:
			if row.Type == "context_usage" || row.Type == "model_response" || row.Type == "session_meta" {
				name = row.Model
			}
		}
		if actual := modelID(name); actual != "" {
			return actual
		}
	}
	return ""
}
