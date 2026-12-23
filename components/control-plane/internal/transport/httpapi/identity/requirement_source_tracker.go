package identityhttp

import (
	"context"
	"log/slog"
	"strings"
)

// TrackerRequirementSources 是 tracker Connector 目录的窄端口：返回当前部署已启用、
// 可作为任务需求来源的 provider id（如 linear，P5 后 jira）。
//
// 原因：identity 包不能依赖 tracker/connector 域；bootstrap 用
// trackerconnector.Registry.ListAvailable 适配这个端口，只把 provider id 投影出来。
// 输入：带已认证 principal 的请求 context；输出：provider id 列表（未知/禁用 Connector
// 不出现）。错误表示目录不可用；handler 只降级为不追加并记录日志，不让基础列表 500。
type TrackerRequirementSources interface {
	AvailableRequirementProviders(ctx context.Context) ([]string, error)
}

// trackerRequirementSources 查询 tracker 目录并投影成需求来源。
//
// 失败处理：tracker 是增量来源，目录/数据库故障不应让 markdown、git-issue 等基础来源
// 也不可用，因此这里记录日志后返回 nil；未注入端口时同样返回 nil。返回顺序沿用目录顺序，
// 去重与合法性在 AvailableRequirementSources 中统一处理。
func (h *Handler) trackerRequirementSources(ctx context.Context) []RequirementSource {
	if h.trackerSources == nil {
		return nil
	}
	providers, err := h.trackerSources.AvailableRequirementProviders(ctx)
	if err != nil {
		slog.Error("Fusion requirement sources tracker lookup failed", "error", err)
		return nil
	}
	sources := make([]RequirementSource, 0, len(providers))
	for _, raw := range providers {
		if id := strings.ToLower(strings.TrimSpace(raw)); id != "" {
			sources = append(sources, RequirementSource{ID: id})
		}
	}
	return sources
}
