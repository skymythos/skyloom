package agentsservice

import (
	"context"
	"slices"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// prepareExecutionGit 复用个人 Git 凭据唯一来源，只在当前执行者可写工作区时派发。
func (s *Service) prepareExecutionGit(ctx context.Context, run automation.Run, request *automation.ExecuteRequest) error {
	if s.GitCredentials == nil {
		return nil
	}
	principal, err := s.writablePrincipal(ctx, run.RunAs, run.WorkspaceID)
	if err != nil {
		return err
	}
	credentials, err := s.GitCredentials(ctx, principal)
	if err != nil {
		return err
	}
	for _, node := range request.Revision.Definition.Graph.WorkNodes {
		index := slices.IndexFunc(request.Nodes, func(n automation.NodeMaterialization) bool { return n.NodeID == node.ID })
		if index < 0 {
			request.Nodes = append(request.Nodes, automation.NodeMaterialization{NodeID: node.ID})
			index = len(request.Nodes) - 1
		}
		request.Nodes[index].GitCredentials = slices.Clone(credentials)
	}
	return nil
}
