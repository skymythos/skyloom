package agentbotv1

// MCPToolIdentity 仅由 Runner 将原生工具事件与本轮已授权服务器清单匹配后写入。
type MCPToolIdentity struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	ReleaseVersion string `json:"releaseVersion"`
	Server         string `json:"server"`
	Tool           string `json:"tool"`
}
