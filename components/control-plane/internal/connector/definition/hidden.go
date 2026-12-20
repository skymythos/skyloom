package connectordefinition

import (
	"context"
	"sort"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// HiddenConnectorIDs 返回当前工作区被显式隐藏的内置 Git、LLM、tracker 策略
// 标识，不公开名称或授权地址。只允许活跃的人类账户读取其可访问工作区；
// 无覆盖定义时返回空数组，仓库失败不伪装为空。
func (s *Service) HiddenConnectorIDs(ctx context.Context, principal identity.Principal, workspaceID string) ([]string, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if !canReadHiddenConnectorIDs(principal, workspaceID) {
		return nil, ErrForbidden
	}
	definitions, err := s.repository.ListConnectorDefinitions(ctx, workspaceID, true)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, definition := range definitions {
		if !definition.Exposed && !definition.Custom && onboardingConnectorID(definition.ID) {
			ids = append(ids, definition.ID)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

func canReadHiddenConnectorIDs(principal identity.Principal, workspaceID string) bool {
	return allowed(principal, workspaceID) && workspaceID != "" && principal.CanAccessWorkspace(workspaceID) &&
		principal.Status == identity.UserActive && !principal.IsService()
}

// onboardingConnectorID 只把内置目录（Git 站点、LLM 网关、tracker connector）
// 视为 onboarding 可隐藏对象；custom/workspace 自定义 connector 的隐藏语义
// 仍由 exposed 单独决定，不在本函数扩展。
func onboardingConnectorID(id string) bool {
	return strings.HasPrefix(id, "git-") || strings.HasPrefix(id, "llm-") || strings.HasPrefix(id, "tracker-")
}
