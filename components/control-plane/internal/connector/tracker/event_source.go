package trackerconnector

import (
	"context"
	"errors"
	"sort"
)

// EventSource 是事件触发器选择器可读的 tracker Connector 安全投影：只含标识、
// 名称、provider 与启用状态，不含站点地址、凭据或 revision。
type EventSource struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Provider Provider `json:"provider"`
	Enabled  bool     `json:"enabled"`
}

// ListEventSources 返回全部部署级 tracker Connector（含 disabled）的安全投影。
//
// 与 ListAvailable 不同，它不隐藏禁用项；与 ListAdmin 不同，它不要求管理员，
// 也不返回 BaseURL/APIBaseURL。调用方仍然必须是已认证用户，并且由 transport
// 层校验目标工作区的访问权限。
// 输入：无；输出：按 ID 排序的安全投影，可能为空。
// 边界：仓储错误原样返回，由调用方映射为 503；不修改任何状态。
func (r *Registry) ListEventSources(ctx context.Context) ([]EventSource, error) {
	if r == nil {
		return nil, nil
	}
	if _, err := currentUser(ctx); err != nil {
		return nil, err
	}
	connectors, err := r.repository.ListConnectors(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]EventSource, 0, len(connectors))
	for _, connector := range connectors {
		out = append(out, EventSource{ID: connector.ID, Name: connector.Name, Provider: connector.Provider, Enabled: connector.Enabled})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// DescribeEnabled 只读返回部署级 tracker Connector 的 provider 与启用状态，
// 供 Connector 事件入口按 connector id 选择事件适配器。
//
// 原因：internal/agents 与 transport 不能 import connector/tracker，装配层需要一个
// 只暴露 provider/enabled 的窄端口；地址、凭据与 revision 都留在本包内。
// 输入：connectorID（小写 ID）；输出：provider（如 "linear"/"jira"）、Enabled。
// 未知/非法 ID 返回 ("", false, nil)；仓储错误原样返回，由调用方按不可用处理。
func (r *Registry) DescribeEnabled(ctx context.Context, connectorID string) (Provider, bool, error) {
	if r == nil || !idPattern.MatchString(connectorID) {
		return "", false, nil
	}
	connector, err := r.repository.GetConnector(ctx, connectorID)
	if errors.Is(err, ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return connector.Provider, connector.Enabled, nil
}
