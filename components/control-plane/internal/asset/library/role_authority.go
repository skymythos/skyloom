package assetlibrary

import (
	"context"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// AgentAuthority 是 Agent 资产对下游模块暴露的“归属与可读性”窄投影。
//
// 原因：全局角色 IM Bot 的管理权来自资产权威（作者、维护 Workspace、执行形态），
// 而不是页面当前 Workspace 或调用方声明。让下游拿整份 Asset（含草稿与全部 Release
// 正文）既过宽，也会诱使它复制一份可见性规则；这里只交出决策所需字段，并把读取
// 规则封装在 ReadableBy 内，保证与 Get 使用同一份 ACL。
//
// 边界：本类型不含授权结论。ReadableBy 只回答“该主体能否读到这个资产”，是否有权
// 管理由调用方叠加自己的规则；MaintainerUserIDs 不会被投影，因此不会自动授予管理权。
type AgentAuthority struct {
	AssetID     string
	Kind        Kind
	Name        string
	DisplayName string
	Scope       Scope
	Status      Status
	// AuthorUserID 是创建者；OwningWorkspaceID 是维护该资产的工作区。
	AuthorUserID      string
	OwningWorkspaceID string
	// Revision 供调用方在事务内核对“资产在校验后未被改动”。
	Revision uint64
	// ExecutionKind 取最新 Release 内容，尚无 Release 时取草稿；无法解析为空。
	ExecutionKind AgentExecutionKind

	reader Asset
}

// ManagedRole 报告该资产是否为 Fusion 托管角色；外部 A2A Agent 与非 Agent 资产为 false。
func (a AgentAuthority) ManagedRole() bool {
	return a.Kind == KindAgent && a.ExecutionKind == AgentExecutionManagedRole
}

// ReadableBy 复用资产域的读取与可见性规则：Workspace 需成员，
// Public 需存在公开发布或本人可维护；已删除资产对任何人不可读。
func (a AgentAuthority) ReadableBy(principal identity.Principal) bool {
	return a.Status != StatusDeleted && canRead(principal, a.reader) && visibleToReader(principal, a.reader)
}

// ResolveAgentAuthority 按 ID 读取资产权威并投影为 AgentAuthority，不做调用者授权。
//
// 原因：Platform Admin 需要跨作用域、跨组织解析角色归属，而 Get 只对可读者放行；
// 调用方必须自己完成授权，并用 ReadableBy 决定是否向普通读者泄露存在性。
// 已删除资产原样返回（Status=deleted），让“收束类”操作仍能定位遗留连接；其余操作
// 应把它当作不存在。
//
// 输入：assetID。输出：投影；不存在返回 ErrNotFound。
// 示例：workspace-a 创建并发布的托管角色 → OwningWorkspaceID=workspace-a、
// ManagedRole()=true；消费方 workspace-b 的管理员对它的 ReadableBy 可能为 true，
// 但 OwningWorkspaceID 仍是 workspace-a，管理归属不会随消费方变化。
func (s *Service) ResolveAgentAuthority(ctx context.Context, assetID string) (AgentAuthority, error) {
	value, err := s.loadAsset(ctx, strings.TrimSpace(assetID))
	if err != nil {
		return AgentAuthority{}, err
	}
	return value.agentAuthority(), nil
}

func (a Asset) agentAuthority() AgentAuthority {
	authority := AgentAuthority{AssetID: a.ID, Kind: a.Kind, Name: a.Name, DisplayName: a.DisplayName, Scope: a.Scope, Status: a.Status, AuthorUserID: a.AuthorUserID, OwningWorkspaceID: a.MaintenanceWorkspaceID, Revision: a.Revision}
	if a.Kind == KindAgent {
		authority.ExecutionKind = a.currentExecutionKind()
	}
	// 读取规则只需要作者、作用域、Workspace 与 Release 的作用域，丢弃全部正文。
	stripped := a
	stripped.Draft = nil
	stripped.Releases = make([]Release, len(a.Releases))
	for index, release := range a.Releases {
		release.Content = nil
		stripped.Releases[index] = release
	}
	stripped.MaintainerUserIDs = append([]string(nil), a.MaintainerUserIDs...)
	authority.reader = stripped
	return authority
}

func (a Asset) currentExecutionKind() AgentExecutionKind {
	var content []byte
	for _, release := range a.Releases {
		if release.Version == a.LatestVersion {
			content = release.Content
			break
		}
	}
	if content == nil && a.Draft != nil {
		content = a.Draft.Content
	}
	parsed, err := ParseAgentContent(content)
	if err != nil {
		return ""
	}
	return parsed.ExecutionKind
}
