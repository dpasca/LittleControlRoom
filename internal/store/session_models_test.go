package store

import (
	"path/filepath"
	"testing"

	"lcroom/internal/model"
)

func TestSessionModelPinSurvivesRestartAndNeverCrossesSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.sqlite")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pin := model.AgentTaskModelSelection{Provider: model.SessionSourceClaudeCode, Model: "chosen", ReasoningEffort: "medium"}
	if err := st.SaveSessionModelPin(t.Context(), "/a", pin.Provider, "one", pin); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	check := func(project string, source model.SessionSource, id string, want model.AgentTaskModelSelection) {
		t.Helper()
		got, err := st.SessionModelPin(t.Context(), project, source, id)
		if err != nil || got != want {
			t.Fatalf("pin=%+v err=%v want=%+v", got, err, want)
		}
	}
	var empty model.AgentTaskModelSelection
	check("/a", pin.Provider, "one", pin)
	check("/a", pin.Provider, "two", empty)
	check("/b", pin.Provider, "one", empty)
	check("/a", model.SessionSourceCodex, "one", empty)
	if err := st.SaveSessionModelPin(t.Context(), "/a", pin.Provider, "one", empty); err != nil {
		t.Fatal(err)
	}
	check("/a", pin.Provider, "one", empty)
}
