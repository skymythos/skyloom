package agentsession

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// runConnectionFingerprint 把协调角色加入进程复用身份。
// 旧主会话进入协调角色时必须重启并 LoadSession，不能沿用已加载的宽工具集。
func runConnectionFingerprint(driver port.Driver, input native.RunRequest) string {
	base := driver.Fingerprint(input.RuntimeID, input.Model, input.MCPServers, input.GitCredentials, input.LarkCLI)
	if !input.ProjectCoordinator {
		return base
	}
	sum := sha256.Sum256([]byte(base + "\x00project-coordinator"))
	return hex.EncodeToString(sum[:])
}
