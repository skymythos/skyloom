package acpbot

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// connectionFingerprint 固定原生进程需重建的路由与模型身份，凭据只参与散列不持久化。
func connectionFingerprint(runtimeID string, model agentbotv1.Model, servers []agentbotv1.MCPServer, gitCredentials []agentbotv1.GitCredential, larkCLI ...[]agentbotv1.LarkCLIConnection) string {
	var connections []agentbotv1.LarkCLIConnection
	if len(larkCLI) > 0 {
		connections = larkCLI[0]
	}
	encoded, _ := json.Marshal(struct {
		Servers        []agentbotv1.MCPServer
		GitCredentials []agentbotv1.GitCredential
		LarkCLI        []agentbotv1.LarkCLIConnection
	}{Servers: servers, GitCredentials: gitCredentials, LarkCLI: connections})
	identity := model.Protocol + "\x00" + model.BaseURL + "\x00" + model.APIKey + "\x00"
	if model.Protocol == "local_cli" {
		identity += model.Identity + "\x00"
	}
	if model.SubscriptionRevision != "" {
		identity += model.SubscriptionRevision + "\x00" + model.ModelID + "\x00"
	}
	managedPi := runtimeID == "pi" && model.Protocol != "local_cli"
	managedQwen := runtimeID == "qwen" && model.SubscriptionRevision == "" && model.Protocol != "local_cli"
	if runtimeID == "codex" || runtimeID == "deepseek" || managedPi || managedQwen {
		// 模型目录在原生进程启动时加载，切换模型、容量或输入模态后须重启并恢复原会话。
		identity += model.ModelID + "\x00" + strconv.Itoa(model.ContextWindowTokens) + "\x00" + strings.Join(model.InputModalities, ",") + "\x00"
	}
	if runtimeID == "deepseek" || managedPi || managedQwen {
		identity += strconv.Itoa(model.MaxOutputTokens) + "\x00"
	}
	sum := sha256.Sum256(append([]byte(identity), encoded...))
	return hex.EncodeToString(sum[:])
}
