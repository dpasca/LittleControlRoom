package sessionmodel

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lcroom/internal/config"
	"lcroom/internal/control"
	"lcroom/internal/model"
)

type testCatalog struct{}

func (testCatalog) SessionModelPin(context.Context, string, model.SessionSource, string) (model.AgentTaskModelSelection, error) {
	return model.AgentTaskModelSelection{}, nil
}
func (testCatalog) EngineerModelCatalog(context.Context, control.Provider) (control.EngineerModelCatalog, error) {
	return control.EngineerModelCatalog{Models: []control.EngineerModel{{Model: "alias", ResolvedModel: "reported"}}}, nil
}

func TestObservedModelStructuredOnly(t *testing.T) {
	for _, test := range []struct {
		source model.SessionSource
		lines  string
	}{
		{model.SessionSourceCodex, `{"type":"turn_context","payload":{"model":"reported"}}`},
		{model.SessionSourceClaudeCode, `{"type":"assistant","message":{"model":"reported"}}
{"type":"assistant","isSidechain":true,"message":{"model":"nested"}}`},
		{model.SessionSourceLCAgent, `{"type":"session_meta","model":"initial"}
{"type":"model_response","model":"reported"}`},
	} {
		file := filepath.Join(t.TempDir(), "history.jsonl")
		text := strings.Repeat("x", 1<<20) + "\n" + test.lines + "\n" + `{"type":"user","model":"untrusted","message":{"model":"untrusted"}}
{"type":"partial"`
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		s := ReadSessionModel(t.Context(), testCatalog{}, config.EditableSettings{EmbeddedClaudeModel: "alias"}, model.SessionEvidence{Source: test.source, SessionFile: file})
		if s.Actual != "reported" || s.Mismatch() {
			t.Fatalf("%s: %+v", test.source, s)
		}
	}
}
func TestObservedModelOpenCodeExactAssistant(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE message (id TEXT, time_created INTEGER, session_id TEXT, data TEXT);
 INSERT INTO message VALUES ('a',1,'mine','{"role":"assistant","providerID":"one","modelID":"chosen"}'),
 ('b',2,'mine','{"role":"user","providerID":"one","modelID":"bad"}'),
 ('c',3,'other','{"role":"assistant","providerID":"two","modelID":"other"}');`); err != nil {
		t.Fatal(err)
	}
	ev := model.SessionEvidence{Source: model.SessionSourceOpenCode, RawSessionID: "mine", SessionFile: path + "#session:mine"}
	if got := observedSessionModel(t.Context(), ev); got != "one/chosen" {
		t.Fatalf("got %q", got)
	}
	ev.SessionFile = path + "#session:other"
	if got := observedSessionModel(t.Context(), ev); got != "" {
		t.Fatalf("cross-session %q", got)
	}
}
