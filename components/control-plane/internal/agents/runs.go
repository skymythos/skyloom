package agentsservice

import (
	"context"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// ListRuns 列出 Workspace 最近的 MaxRunPage 个 Run，新的在前。列表项不带节点和输入；
// 需要节点结果时用 GetRun 读取单个 Run。需要过滤或翻页时用 QueryRuns。
func (s *Service) ListRuns(ctx context.Context, p iam.Principal, workspace string) ([]automation.Run, error) {
	page, err := s.QueryRuns(ctx, p, RunQuery{WorkspaceID: workspace})
	if err != nil {
		return nil, err
	}
	runs := make([]automation.Run, len(page.Runs))
	for i, item := range page.Runs {
		runs[i] = item.Run
	}
	return runs, nil
}

// GetRun 读取 Workspace 中的一个 Run。其他 Workspace 的 Run 按不存在处理。
func (s *Service) GetRun(ctx context.Context, p iam.Principal, workspace, id string) (automation.Run, error) {
	if !allowed(p, workspace, false) {
		return automation.Run{}, ErrForbidden
	}
	if strings.TrimSpace(id) == "" {
		return automation.Run{}, ErrInvalid
	}
	if s.Store == nil {
		return automation.Run{}, ErrUnavailable
	}
	run, err := s.Store.GetRun(ctx, workspace, id)
	if err != nil {
		return automation.Run{}, err
	}
	if run.WorkspaceID != workspace {
		return automation.Run{}, ErrNotFound
	}
	if s.Facts != nil {
		values, err := s.Facts.Read(ctx, workspace, []string{id})
		if err != nil {
			return automation.Run{}, err
		}
		applyRunFacts(&run, values[id])
		if reader, ok := s.Facts.(interface {
			ReadNodes(context.Context, string, string) (map[string]observability.FactSummary, error)
		}); ok {
			nodes, err := reader.ReadNodes(ctx, workspace, id)
			if err != nil {
				return automation.Run{}, err
			}
			for i := range run.Nodes {
				if usage := automationUsage(nodes[run.Nodes[i].ID]); usage != nil {
					run.Nodes[i].Usage = usage
				}
			}
		}
	}
	run.Observations = nil
	return run, nil
}
