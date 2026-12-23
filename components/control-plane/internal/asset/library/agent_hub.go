package assetlibrary

import "encoding/json"

// IsManagedRoleContent 判断内容是否为有效的 Fusion 托管角色；历史 A2A 解析合同仍保留。
func IsManagedRoleContent(content json.RawMessage) bool {
	parsed, err := ParseAgentContent(content)
	return err == nil && parsed.ExecutionKind == AgentExecutionManagedRole
}

// IsManagedRoleAsset 按当前发布版本识别 Hub 角色，未发布时读取草稿。
// 发布版本缺失时不回退到草稿，避免草稿将历史 A2A Release 伪装为可用角色。
func IsManagedRoleAsset(asset Asset) bool {
	if asset.Kind != KindAgent {
		return false
	}
	if asset.LatestVersion != "" {
		for _, release := range asset.Releases {
			if release.Version == asset.LatestVersion {
				return IsManagedRoleContent(release.Content)
			}
		}
		return false
	}
	return asset.Draft != nil && IsManagedRoleContent(asset.Draft.Content)
}
