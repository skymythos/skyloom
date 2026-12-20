package application

import (
	"encoding/base64"
	"log/slog"
	"os"
	"strings"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access"
	sandboxaccesssemantic "github.com/SkyMythos-ai/fusion-harness/contracts/sandboxaccess/v1"
)

// workerDependencies 列出 Workspace Agent Worker 装配读取的前序服务。NewWorker 在生产中
// 是 workspaceagent.NewWorker。
type workerDependencies struct {
	Worker             workspaceagent.WorkerConfig
	NewWorker          func(workspaceagent.WorkerConfig) (*workspaceagent.Worker, error)
	LocalConversations *conversationworkspace.AgentConversationClient
	Identity           *identity.Service
	SandboxRuntime     sandboxaccess.RuntimeService
	SandboxGatewayURL  string
}

// workerModule 是 Worker 装配交给后续段落的服务。
type workerModule struct {
	Worker        *workspaceagent.Worker
	SandboxAccess *sandboxaccess.Service
}

// buildWorker 装配 Workspace Agent Worker 与 Sandbox 访问服务。
func buildWorker(deps workerDependencies) (workerModule, error) {
	var module workerModule
	var err error
	if module.Worker, err = deps.NewWorker(deps.Worker); err != nil {
		return module, failStartup(2, "open Workspace Agent worker", err)
	}
	deps.LocalConversations.Capabilities = module.Worker.LocalCapabilities
	deps.LocalConversations.LocalSessionTools = module.Worker.LocalSessionTools
	deps.LocalConversations.LarkCLI = module.Worker.LocalLarkCLI
	module.SandboxAccess, err = buildSandboxAccess(deps.Identity, deps.SandboxRuntime, deps.SandboxGatewayURL)
	return module, err
}

// buildSandboxAccess 在配置了访问密钥和解析令牌时创建 Sandbox 访问服务；否则只记警告。
func buildSandboxAccess(principals *identity.Service, runtime sandboxaccess.RuntimeService, gatewayURL string) (*sandboxaccess.Service, error) {
	encodedKey, resolverToken := strings.TrimSpace(os.Getenv("FUSION_SANDBOX_ACCESS_KEY")), strings.TrimSpace(os.Getenv("FUSION_SANDBOX_GATEWAY_RESOLVER_TOKEN"))
	if encodedKey == "" || resolverToken == "" {
		slog.Warn("Sandbox Gateway integration is disabled; configure FUSION_SANDBOX_ACCESS_KEY and FUSION_SANDBOX_GATEWAY_RESOLVER_TOKEN")
		return nil, nil
	}
	key, keyErr := base64.RawURLEncoding.DecodeString(encodedKey)
	if keyErr != nil || len(key) != 32 {
		return nil, failStartup(2, "configure Sandbox access key", nil, "error", "FUSION_SANDBOX_ACCESS_KEY must be base64url encoded 32 bytes")
	}
	sealer, sealErr := sandboxaccesssemantic.NewSealer(key)
	if sealErr != nil {
		return nil, failStartup(2, "configure Sandbox access sealer", sealErr)
	}
	config := sandboxaccess.Config{Sealer: sealer, Runtime: runtime, SandboxGatewayURL: gatewayURL, ResolverToken: resolverToken}
	if principals != nil {
		config.Authorizer = sandboxaccess.WorkspaceAccessFunc(principals.ResolveActivePrincipal)
	}
	service, err := sandboxaccess.New(config)
	if err != nil {
		return nil, failStartup(2, "configure Sandbox access service", err)
	}
	return service, nil
}
