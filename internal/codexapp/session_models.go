package codexapp

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lcroom/internal/config"
	"lcroom/internal/model"
	"lcroom/internal/sessionmodel"
)

func (s Snapshot) SessionModelStatus(settings config.EditableSettings) sessionmodel.SessionModelStatus {
	p := s.Provider.Normalized()
	target := settings.EmbeddedTarget(string(p))
	status := sessionmodel.SessionModelStatus{Chosen: target.Model, Follows: target.Follow, Actual: s.ReportedModel, Pin: s.PinnedModel}
	if p != ProviderClaudeCode && status.Actual == "" {
		status.Actual = s.Model
	}
	return status
}

type SessionPinStore interface {
	SessionModelPin(context.Context, string, model.SessionSource, string) (model.AgentTaskModelSelection, error)
	SaveSessionModelPin(context.Context, string, model.SessionSource, string, model.AgentTaskModelSelection) error
}

type modelDefaults map[Provider]config.EmbeddedModelTarget

// The manager publishes only the selected models. No config, database or
// provider calls run on the TUI thread or under a session's snapshot lock.
type sessionModels struct {
	defaults atomic.Pointer[modelDefaults]
	store    SessionPinStore
}

func (m *Manager) ConfigureSessionModels(store SessionPinStore, s config.EditableSettings) {
	m.models.store = store
	m.UpdateSessionModels(s)
}

func (m *Manager) UpdateSessionModels(s config.EditableSettings) {
	if m == nil {
		return
	}
	next := modelDefaults{}
	for _, p := range []Provider{ProviderCodex, ProviderClaudeCode, ProviderOpenCode, ProviderLCAgent} {
		next[p] = s.EmbeddedTarget(string(p))
	}
	m.models.defaults.Store(&next)
}

type sessionModelBinding struct {
	models  *sessionModels
	path    string
	source  model.SessionSource
	pin     atomic.Pointer[model.AgentTaskModelSelection]
	writes  sync.Mutex
	unsaved bool
}

func (m *Manager) bindSessionModel(req *LaunchRequest) {
	if m.models.defaults.Load() == nil {
		return
	}
	b := &sessionModelBinding{models: &m.models, path: req.ProjectPath, source: model.SessionSource(req.Provider.Normalized())}
	if req.PinModel && req.PendingModel != "" {
		b.pin.Store(req.modelPin())
		b.unsaved = true
	}
	req.binding = b
}

// Claude and LCAgent can discover a saved session even without a ResumeID.
// Discard fresh-launch settings on that path so the replay's effort survives.
func (r LaunchRequest) useSavedEffort() bool {
	name, _, _ := r.binding.selection()
	return name != "" && !r.PinModel
}

func (r LaunchRequest) modelPin() *model.AgentTaskModelSelection {
	p := r.Provider.Normalized()
	v := &model.AgentTaskModelSelection{Provider: model.SessionSource(p), Model: strings.TrimSpace(r.PendingModel), ReasoningEffort: strings.TrimSpace(r.PendingReasoning)}
	if p == ProviderLCAgent {
		v.ModelProvider = strings.TrimSpace(r.LCAgentProvider)
	}
	return v
}

// Resolve the provider's actual ID, including an implicit latest-session open.
// Never apply a pin from a failed resume to its replacement.
func (b *sessionModelBinding) restore(id string) error {
	if b == nil || id == "" || b.models.store == nil {
		return nil
	}
	if b.pinned() {
		return b.saveNewID(id)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pin, err := b.models.store.SessionModelPin(ctx, b.path, b.source, id)
	if err != nil {
		return fmt.Errorf("read session model pin: %w", err)
	}
	if pin.Model != "" {
		b.pin.Store(&pin)
	}
	return nil
}

// Some providers only assign an ID after the first prompt.
func (b *sessionModelBinding) saveNewID(id string) error {
	if b == nil || id == "" || !b.pinned() {
		return nil
	}
	b.writes.Lock()
	defer b.writes.Unlock()
	if !b.unsaved {
		return nil
	}
	return b.saveLocked(id, b.pin.Load())
}

func (b *sessionModelBinding) saveLocked(id string, pin *model.AgentTaskModelSelection) error {
	var value model.AgentTaskModelSelection
	if pin != nil {
		value = *pin
	}
	if id != "" && b.models.store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := b.models.store.SaveSessionModelPin(ctx, b.path, b.source, id, value); err != nil {
			return fmt.Errorf("save session model pin: %w", err)
		}
	}
	b.pin.Store(pin)
	b.unsaved = id == "" && pin != nil
	return nil
}

func (b *sessionModelBinding) pinnedModel() string {
	if b != nil {
		if p := b.pin.Load(); p != nil {
			return p.Model
		}
	}
	return ""
}
func (b *sessionModelBinding) pinned() bool                       { return b != nil && b.pin.Load() != nil }
func (b *sessionModelBinding) modelBinding() *sessionModelBinding { return b }

// A nil choice releases a user pin. Worker selections remain governed by
// the task, including its scope and continuation checks.
func SetSessionModelPin(session Session, pin *model.AgentTaskModelSelection) error {
	bound, ok := session.(interface{ modelBinding() *sessionModelBinding })
	if !ok {
		return nil
	}
	b := bound.modelBinding()
	if b == nil {
		return nil
	}
	if pin != nil && (pin.Model == "" || pin.Provider != b.source) {
		return fmt.Errorf("invalid session model pin")
	}
	b.writes.Lock()
	defer b.writes.Unlock()
	return b.saveLocked(sessionStateSnapshot(session).ThreadID, pin)
}

// Called only at fresh turn boundaries. Never inject model selection into an
// in-flight steer or consume a staged effort from another session.
func (b *sessionModelBinding) selection() (name, route, effort string) {
	if b == nil {
		return
	}
	if p := b.pin.Load(); p != nil {
		return p.Model, p.ModelProvider, p.ReasoningEffort
	}
	if defaults := b.models.defaults.Load(); defaults != nil {
		t := (*defaults)[Provider(b.source)]
		if t.Follow {
			return t.Model, t.Route, ""
		}
	}
	return
}
