package acpharness

import (
	"context"
	"errors"

	acp "github.com/coder/acp-go-sdk"
)

// CanResumeACP 判断持久会话能否在进程退出后恢复，兼容 load 与不重放轨迹的 resume。
func CanResumeACP(capabilities acp.AgentCapabilities) bool {
	return capabilities.LoadSession || capabilities.SessionCapabilities.Resume != nil
}

// RestoreACP 恢复原会话及完整配置；未声明恢复能力时失败，不创建替代会话。
func RestoreACP(ctx context.Context, client *acp.ClientSideConnection, capabilities acp.AgentCapabilities, sessionID, cwd string, servers []acp.McpServer, metadata ...map[string]any) (acp.NewSessionResponse, error) {
	var meta map[string]any
	if len(metadata) > 0 {
		meta = metadata[0]
	}
	result := acp.NewSessionResponse{SessionId: acp.SessionId(sessionID)}
	if capabilities.LoadSession {
		loaded, err := client.LoadSession(ctx, acp.LoadSessionRequest{SessionId: result.SessionId, Cwd: cwd, McpServers: servers, Meta: meta})
		result.ConfigOptions, result.Modes = loaded.ConfigOptions, loaded.Modes
		return result, err
	}
	if capabilities.SessionCapabilities.Resume != nil {
		resumed, err := client.ResumeSession(ctx, acp.ResumeSessionRequest{SessionId: result.SessionId, Cwd: cwd, McpServers: servers, Meta: meta})
		result.ConfigOptions, result.Modes = resumed.ConfigOptions, resumed.Modes
		return result, err
	}
	return acp.NewSessionResponse{}, errors.New("ACP runtime cannot resume the persisted session")
}
