package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

const TaskSteeringGrant = "task_steering"

// TaskSteering checks the concrete destination before requesting confirmation.
// A grant covers only immediate input to the existing worker.
func (s *Store) TaskSteering(ctx context.Context, op control.Operation) (model.AgentTask, bool, error) {
	if op.Capability != control.CapabilityEngineerSendPrompt {
		return model.AgentTask{}, false, nil
	}
	var input control.EngineerSendPromptInput
	if err := json.Unmarshal(op.Invocation.Args, &input); err != nil {
		return model.AgentTask{}, false, err
	}
	path := input.ProjectPath
	if input.TodoID > 0 && input.DestinationPath != "" {
		path = input.DestinationPath
	}
	if path == "" {
		return model.AgentTask{}, false, nil
	}
	task, found, err := s.AgentTaskForWorkspace(ctx, path)
	if err != nil {
		return task, false, err
	}
	leases, err := s.AgentTaskRepositoryLeases(ctx)
	if err != nil {
		return task, false, err
	}
	exact := found && task.Status == model.AgentTaskStatusActive && task.SessionID != "" &&
		input.TargetSessionID == task.SessionID && (input.Provider == control.ProviderAuto || string(input.Provider) == string(task.Provider)) &&
		!input.Scheduled() && input.TodoID == 0 && input.EngineerModelSelection == (control.EngineerModelSelection{}) &&
		(!task.Workflow.Enabled || task.Workflow.Phase == "working")
	for _, lease := range leases {
		if RepositoryPathsOverlap(path, lease.Root) || lease.TaskID == task.ID {
			if !exact || lease.TaskID != task.ID {
				return task, false, errors.New("repository owned by a task; target its running worker by exact workspace and session ID")
			}
		}
	}
	if !exact {
		wrongTarget := found && task.Status == model.AgentTaskStatusActive && input.TargetSessionID != "" &&
			(task.SessionID != input.TargetSessionID || input.Provider != control.ProviderAuto && string(input.Provider) != string(task.Provider))
		if op.ConfirmationBy == TaskSteeringGrant || wrongTarget {
			return task, false, errors.New("task worker changed; inspect the current task before sending")
		}

		if found && task.Workflow.Enabled && task.Workflow.Result != nil && task.Workflow.Review == nil {
			return task, false, errors.New("worker submitted a result; review it before continuing")
		}
		return task, false, nil
	}
	if task.Repository.Write && task.Repository.State != "held" {
		return task, false, errors.New("worker no longer holds its checkout; use agent_task.continue")
	}
	actor := model.AgentTaskActor{ProjectPath: op.ProjectPath, Provider: model.SessionSource(op.Provider), SessionKey: op.SessionKey}
	if !s.taskCallerAuthorized(ctx, task, actor) {
		return task, false, errors.New("only the originating caller or operator may steer this worker")
	}
	return task, true, nil
}

// BoundTaskWorker verifies a reconnect against host-recorded provider identity.
func (s *Store) BoundTaskWorker(ctx context.Context, task model.AgentTask, key string) bool {
	if task.SessionID == "" || key == "" {
		return false
	}
	id, err := s.ResolveEngineerSession(ctx, task.WorkspacePath, task.Provider, key)
	return err == nil && id == task.SessionID
}

func CanonicalRepositoryPath(path string) string {
	if path == "" {
		return ""
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	// Resolve the existing ancestor too: a not-yet-created child of a symlinked
	// checkout must not bypass ownership (including macOS /var -> /private/var).
	ancestor := absolute
	var suffix []string
	for {
		if resolved, err := filepath.EvalSymlinks(ancestor); err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return resolved
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return absolute
		}
		suffix = append(suffix, filepath.Base(ancestor))
		ancestor = parent
	}
}

func RepositoryPathsOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = CanonicalRepositoryPath(a), CanonicalRepositoryPath(b)
	return a == b || strings.HasPrefix(a, b+string(os.PathSeparator)) || strings.HasPrefix(b, a+string(os.PathSeparator))
}
