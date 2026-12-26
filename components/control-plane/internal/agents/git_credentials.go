package agentsservice

import (
	"context"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func (s *Service) prepareExecutionGit(_ context.Context, _ automation.Run, request *automation.ExecuteRequest) error {
	for i := range request.Nodes {
		request.Nodes[i].GitCredentials = nil
	}
	return nil
}
