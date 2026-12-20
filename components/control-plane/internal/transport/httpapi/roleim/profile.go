package roleimhttp

// RoleProfileSelection 只点名发布物里的 Skill 或 MCP。版本和摘要由服务器从该发布复制。
type RoleProfileSelection struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// RoleProfileCommand 是本人的配置命令。没有 owner、摘要或 Secret 字段；未知字段由解码器拒绝。
type RoleProfileCommand struct {
	EmployeeID       string                 `json:"employeeId,omitempty"`
	WorkspaceID      string                 `json:"workspaceId"`
	ProjectID        string                 `json:"projectId,omitempty"`
	AgentID          string                 `json:"agentId"`
	ReleaseID        string                 `json:"releaseId"`
	ExpectedRevision int64                  `json:"expectedRevision"`
	Selections       []RoleProfileSelection `json:"selections"`
	ConnectionRef    string                 `json:"connectionRef,omitempty"`
}

// RoleProfileRef 是服务器写进新版本的权威引用。
type RoleProfileRef struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

// RoleProfileResult 返回新版本。releaseDigest 来自已发布锁，不是请求声明。
type RoleProfileResult struct {
	ProfileDigest    string           `json:"profileDigest"`
	Revision         int64            `json:"revision"`
	ReleaseID        string           `json:"releaseId"`
	ReleaseDigest    string           `json:"releaseDigest"`
	CapabilityDigest string           `json:"capabilityDigest"`
	ConnectionRef    string           `json:"connectionRef,omitempty"`
	Selections       []RoleProfileRef `json:"selections"`
}

// RoleProfileQuery 从本人当前版本恢复编辑用的 CAS revision。
type RoleProfileQuery struct {
	EmployeeID  string
	WorkspaceID string
	ProjectID   string
	AgentID     string
}
