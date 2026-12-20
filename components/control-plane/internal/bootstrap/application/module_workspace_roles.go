package application

import (
	"context"
	"log/slog"
	"os"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmcp"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	roleagenta2a "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/a2aclient"
	roleagentruntime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/runtimebridge"
	botgovernance "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/governance"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/jackc/pgx/v5/pgxpool"
)

// roleDeps 是 buildRoles 用到的前面段落的服务。
type roleDeps struct {
	life             *lifecycle
	pool             *pgxpool.Pool
	upgrade          bool
	memory           *projectMemoryRuntime
	workspace        workspaceModule
	late             roleLateBindings
	roleRepository   *collaboration.PostgresRepository
	identities       *identity.Service
	users            *identity.PostgresRepository
	marketplace      *assetlibrary.Service
	groups           *groupchat.Service
	development      *developmentenvironment.Service
	models           *workspaceagent.PlatformModelResolver
	capabilities     *capabilityregistry.Registry
	environments     *environmentconfig.Service
	keyProvider      *llmgateway.AESKeyProvider
	organizationIM   enterpriseconnector.Service
	observability    *observabilityrun.Service
	git              *gitconnector.Registry
	distiller        *personalmemory.StoreEngine
	personalMemory   personalmemory.Service
	flowDesign       workspaceFlowDesign
	repository       *workspaceagent.PostgresRepository
	provisioner      *capabilityprovisioner.Provisioner
	remoteManager    *remotetask.Manager
	customConnectors customconnector.Service
	secretLeases     sandboxruntime.SecretLeaseBroker
	mcpPolicy        mcpendpoint.Policy
	gitProxyAddress  string
}

// roleModule 是角色装配出的、后面段落要用的服务。
type roleModule struct {
	agents         roleAgents
	governance     *botgovernance.Service
	tools          *roleagentruntime.Resolver
	sessions       sessionCapabilities
	managedTargets managedRoleExecutionClient
	cloneWorker    *workspaceagent.RepositoryCloneWorker
}

// buildRoles 装配角色记忆、角色 Agent、会话允许列表、MCP 和托管角色执行。
func buildRoles(deps roleDeps) (roleModule, error) {
	agents, err := newRoleAgents(deps)
	if err != nil {
		return roleModule{}, err
	}
	module := roleModule{agents: agents}
	if module.governance, err = newChatAllowlist(deps.pool); err != nil {
		return roleModule{}, err
	}
	if module.tools, err = roleagentruntime.New(agents.service); err != nil {
		return roleModule{}, failStartup(2, "configure AgentBot Role Agent tools", err)
	}
	module.sessions = newSessionCapabilities(deps.gitProxyAddress)
	if err = finishRoles(&module, deps); err != nil {
		return roleModule{}, err
	}
	return module, nil
}

// roleAgents 是角色 Agent 服务及其存储、记忆和执行环境绑定。
type roleAgents struct {
	local               *collaboration.LocalRepository
	memory              roleMemoryRuntime
	managedEnvironments cloneEnvironmentReaderFunc
	environmentRouter   *executionenvironment.Router
	service             *collaboration.Service
	invoker             *roleagenta2a.Client
}

func newRoleAgents(deps roleDeps) (roleAgents, error) {
	application := deps.workspace.application
	localRoleRepository := &collaboration.LocalRepository{Repository: deps.roleRepository}
	var roleStorage collaboration.Repository = localRoleRepository
	// managed 角色私有记忆：同一 CP 单写根下的 roles/，缺任一真实权威即启动失败。
	roleMemory, err := newRoleMemoryRuntime(deps.memory, roleMemoryDependencies{sessions: roleStorage, principals: deps.identities, users: deps.users, workspaces: deps.identities, marketplace: deps.marketplace, chat: application, groups: deps.groups})
	if err != nil {
		return roleAgents{}, failStartup(1, "configure role memory", err)
	}
	// 云执行环境权威：既用于首次 Start 前固定原目标，也用于之后 Start 重试/Get/Cancel/对账逐次核对同一环境。
	managedEnvironments := cloneEnvironmentReaderFunc(managedEnvironmentReader{development: developmentEndpointsOf(deps.development)}.get)
	roleEnvironmentStore := &executionenvironment.PostgresStore{Pool: deps.pool}
	if err = migrateForStartup(deps.upgrade, roleEnvironmentStore.Migrate); err != nil {
		return roleAgents{}, failStartup(2, "configure role execution bindings", err)
	}
	roleEnvironmentRouter := &executionenvironment.Router{Store: roleEnvironmentStore}
	service, err := collaboration.New(collaboration.Config{DirectInstructions: application, ResolveDirectActionMode: directActionModeResolver(deps.workspace.actionModes), ValidateExecutionBinding: executionBindingValidator{models: deps.models}.validate, ResolveModelExecutionBinding: roleModelExecutionBinding{models: deps.models}.resolve, ManagedCapabilities: managedRoleCapabilities{registry: deps.capabilities, assets: deps.marketplace}, ConfigurationResolver: deps.environments, Repository: roleStorage, Marketplace: deps.marketplace, Conversations: roleAgentConversationGate{chat: application}, RoleMemory: roleMemory.store, ConversationScopes: roleMemory.scopes, RoleOutput: roleMemory.output, ExecutionTargets: managedExecutionTargets{environments: managedEnvironments, bindings: roleEnvironmentRouter}, Cipher: deps.keyProvider})
	if err != nil {
		return roleAgents{}, failStartup(2, "open Role Agent service", err)
	}
	invoker, err := roleagenta2a.New(nil, roleagenta2a.ManagedCredentialResolver{Service: service})
	if err != nil {
		return roleAgents{}, failStartup(2, "configure A2A Role Agent client", err)
	}
	return roleAgents{local: localRoleRepository, memory: roleMemory, managedEnvironments: managedEnvironments, environmentRouter: roleEnvironmentRouter, service: service, invoker: invoker}, nil
}

func directActionModeResolver(modes *workspaceagent.ActionModeService) func(context.Context, identity.Principal, string, string) (string, error) {
	if modes == nil {
		return nil
	}
	return func(ctx context.Context, principal identity.Principal, workspaceID, requested string) (string, error) {
		settings, err := modes.Settings(ctx, principal.SubjectID, workspaceID, "")
		if err != nil {
			return "", err
		}
		return string(workspaceagent.EffectiveActionMode(workspaceagent.ActionMode(requested), settings.WorkspaceMaximum.Mode)), nil
	}
}

// newChatAllowlist 在有 PostgreSQL 时装配只读的会话允许列表。没有数据库时返回 nil，
// 渠道因此按“无法证明许可”拒绝会话。
func newChatAllowlist(pool *pgxpool.Pool) (*botgovernance.Service, error) {
	if pool == nil {
		return nil, nil
	}
	repository, err := botgovernance.NewPostgresRepository(pool)
	if err != nil {
		return nil, failStartup(2, "configure PostgreSQL chat allowlist store", err)
	}
	service, err := botgovernance.New(repository)
	if err != nil {
		return nil, failStartup(2, "configure chat allowlist service", err)
	}
	return service, nil
}

// sessionCapabilities 持有云端 Agent Session 的平台 MCP 注册表及能力桥。
type sessionCapabilities struct {
	bridge workspaceagent.AgentSessionCapabilityBridge
	cloud  *sessionmcp.Registry
	cli    *clibroker.Registry
}

func newSessionCapabilities(gitProxyAddress string) sessionCapabilities {
	sessionMCP, err := newAgentSessionMCP(os.Getenv("FUSION_POD_IP"), gitProxyAddress)
	if err != nil {
		slog.Warn("AgentBot platform capabilities unavailable", "error", err)
		return sessionCapabilities{}
	}
	cli, err := newAgentSessionCLI(os.Getenv("FUSION_POD_IP"), gitProxyAddress)
	if err != nil {
		slog.Warn("Agent CLI capabilities unavailable", "error", err)
		return sessionCapabilities{}
	}
	return sessionCapabilities{bridge: cloudCapabilityBridge{registry: sessionMCP}, cloud: sessionMCP, cli: cli}
}
