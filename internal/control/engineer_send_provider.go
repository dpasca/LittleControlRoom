package control

import (
	"fmt"

	"lcroom/internal/model"
)

// RecordedEngineerProvider identifies the provider of the latest saved session.
// A preferred provider on a project without session history is not a session.
func RecordedEngineerProvider(project model.ProjectSummary) Provider {
	source, _, _ := model.NormalizeSessionIdentity(project.LatestSessionSource, project.LatestSessionFormat, project.LatestSessionID, project.LatestRawSessionID)
	return Provider(source)
}

func EngineerSendProviderConflict(requested, existing Provider) error {
	if existing == "" || requested == ProviderAuto || requested == existing {
		return nil
	}
	return fmt.Errorf("this project has a %s session. Send to that session, or start separate %s work with agent_task.create or in a dedicated worktree", existing.Label(), requested.Label())
}
