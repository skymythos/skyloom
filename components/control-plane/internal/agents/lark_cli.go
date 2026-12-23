package agentsservice

import (
	"context"
	"errors"
	"slices"
	"time"

	enterprise "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise/larkcli"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// prepareExecutionCLI 使用执行者当前的个人授权；旧发布节点仍遵守冻结的明确选择。
func (s *Service) prepareExecutionCLI(ctx context.Context, run automation.Run, request *automation.ExecuteRequest) (result error) {
	selected, err := selectedCLIConnections(request.Revision)
	if err != nil {
		return err
	}
	if len(selected) == 0 {
		return nil
	}
	if !s.cliDispatchReady(request) {
		return requireExplicitCLIDispatch(selected)
	}
	p, err := s.writablePrincipal(ctx, run.RunAs, run.WorkspaceID)
	if err != nil {
		return err
	}
	var closeLeases []func()
	defer func() {
		if result != nil {
			for _, closeLease := range closeLeases {
				closeLease()
			}
		}
	}()
	for node, connection := range selected {
		closeLease, err := s.openNodeCLI(run, request, node, connection, p)
		if err != nil {
			return err
		}
		closeLeases = append(closeLeases, closeLease)
	}
	return nil
}

// 未配置派发时，自动发现可以跳过，但明确选择的连接必须报错。
func requireExplicitCLIDispatch(selected map[string]string) error {
	for _, connection := range selected {
		if connection != "" {
			return ErrUnavailable
		}
	}
	return nil
}

func selectedCLIConnections(revision automation.Revision) (map[string]string, error) {
	selected := map[string]string{}
	for _, node := range revision.Definition.Graph.WorkNodes {
		id, err := automation.SelectedLarkCLIConnection(node)
		if err != nil {
			return nil, ErrInvalid
		}
		// 空 ID 由个人授权解析器发现执行者自己的可用连接。
		selected[node.ID] = id
	}
	return selected, nil
}

// openNodeCLI 的租约由服务生命周期监督，HTTP 派发请求结束不撤销仍在执行的节点。
func (s *Service) openNodeCLI(run automation.Run, request *automation.ExecuteRequest, node, connection string, p iam.Principal) (func(), error) {
	check := automation.AttemptAuthorizationCheck{RunID: run.ID, NodeID: node, Digest: run.Digest}
	token := string(request.Authorization.Token)
	authorize := func(ctx context.Context) error { return s.AuthorizeAttempt(ctx, token, check) }
	connections, closeLease, err := s.LarkCLI.OpenExecution(s.LarkCLILifetime, p, larkcli.Scope{WorkspaceID: run.WorkspaceID, ExecutionID: run.ID + ":" + node, ConnectionID: connection}, 24*time.Hour, authorize)
	if errors.Is(err, enterprise.ErrForbidden) {
		return nil, ErrForbidden
	}
	if err != nil {
		return nil, ErrUnavailable
	}
	if len(connections) == 0 {
		return closeLease, nil
	}
	index := slices.IndexFunc(request.Nodes, func(n automation.NodeMaterialization) bool { return n.NodeID == node })
	if index < 0 {
		request.Nodes = append(request.Nodes, automation.NodeMaterialization{NodeID: node})
		index = len(request.Nodes) - 1
	}
	request.Nodes[index].LarkCLI = connections
	return closeLease, nil
}

func (s *Service) cliDispatchReady(request *automation.ExecuteRequest) bool {
	return s.LarkCLI != nil && s.LarkCLILifetime != nil && s.Principals != nil && request.Authorization != nil
}
