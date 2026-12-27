package application

import (
	"context"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	botgovernance "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/governance"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	httpplatformconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/platformconfig"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

// larkDependencies 列出 Lark 长连接装配读取的前序服务。
type larkDependencies struct {
	Pool            *pgxpool.Pool
	ConsoleBase     func(context.Context) (string, error)
	Upgrade         bool
	Connectors      enterpriseconnector.Service
	Identity        *identity.Service
	Runtime         agentruntime.Runtime
	Models          *workspaceagent.PlatformModelResolver
	Interactions    *chatbridge.LarkInteractionBridge
	WorkspaceAgent  *workspaceagent.Application
	RoleAgents      *collaboration.Service
	Capabilities    *capabilityregistry.Registry
	Tasks           taskcontract.Application
	Development     *developmentenvironment.Service
	Knowledge       *knowledge.Service
	Git             *gitconnector.Registry
	Gateways        *llmgateway.Registry
	ModelPolicies   *modelpolicy.Service
	Flows           *flowregistry.PostgresRepository
	GroupChats      *groupchat.Service
	Governance      *botgovernance.Service
	RuntimeSettings workspaceagent.TurnTimeoutProvider
	MCPPolicy       mcpendpoint.Policy
}

// larkModule 是 Lark 长连接装配交给后续段落的服务。没有企业连接器或数据库时，
// Controller、MessageChannels、SharedGroups 和 ChatBindingReader 保持 nil。
type larkModule struct {
	GroupPurges       groupChannelPurgeStore
	Hostname          string
	Controller        *imgateway.Controller
	MessageChannels   httpplatformconfig.MessageChannels
	SharedGroups      *groupChatIM
	ChatBindingReader conversation.Repository
	// FlowDeliveries 投影编排 Run 的群消息投递状态；没有 Lark 时为 nil。
	FlowDeliveries agentsservice.RunDeliveries
	// AgentRuns 同样后绑定：Cowork 服务在 HTTP 段落装配，控制器启动前写入。
	AgentRuns *larkAgentRunBridge
	// Operations 在 HTTP 装配后绑定同一业务路由，仅服务当前用户的进程内代理请求。
	Operations            *platformOperationBridge
	HTTP                  larkChannelHTTP
	PlatformNotifications *platformIMNotifications
	PlatformChannel       *larkPlatformChannel
	PlatformAssistant     *larkPlatformAssistant
}

// buildLark 装配 Lark 长连接。连接由已保存的提供方配置（MessageEnabled）驱动：
// 进程内控制器在启动时读取数据库，Console 保存配置时重启或停止。一个副本持有连接；
// 多副本部署需要先加领导者锁，才能在每个 Pod 上启用。
func buildLark(deps larkDependencies) (larkModule, error) {
	module := larkModule{Hostname: controlPlaneHostname(os.Hostname), AgentRuns: &larkAgentRunBridge{}, Operations: newPlatformOperationBridge()}
	if deps.Connectors == nil || deps.Pool == nil {
		return module, nil
	}
	larkRepository, botStore, err := openLarkStores(deps.Pool, deps.Upgrade)
	if err != nil {
		return module, err
	}
	module.GroupPurges = botStore
	platformAssistant, assistantErr := newLarkPlatformAssistant(deps.Runtime, deps.Models, deps.Identity, module.Operations)
	if assistantErr != nil {
		return module, failStartup(2, "configure platform Bot assistant", assistantErr)
	}
	platformAssistant.runtimeSettings = deps.RuntimeSettings
	platformAssistant.selectedMCP, platformAssistant.mcpPolicy, platformAssistant.consoleBase = deps.WorkspaceAgent, deps.MCPPolicy, deps.ConsoleBase
	botNames := newLarkBotNameResolver()
	platformChannel := newLarkPlatformChannelFor(deps, botStore, platformAssistant, module.AgentRuns, botNames)
	platformChannel.slackWebhook = &chatbridge.SlackPlatformWebhookBridge{}
	module.PlatformChannel = platformChannel
	module.PlatformAssistant = platformAssistant
	larkSource := larkChannelSource{service: deps.Connectors, organizationID: identity.DefaultOrganizationID}
	module.SharedGroups = newGroupChatIM(deps.GroupChats, deps.Identity, chatbridge.LarkChatAllowlist(deps.Governance))
	module.SharedGroups.threadPolicies = botStore
	module.SharedGroups.botNames = botNames
	platformChannel.groupChats = module.SharedGroups
	controller, controllerErr := imgateway.NewController(larkSource, managedLarkFactory(larkRepository, larkRepository, larkRepository, deps.Identity, deps.WorkspaceAgent, chatbridge.LarkChatAllowlist(deps.Governance), module.Hostname, "", deps.WorkspaceAgent, platformChannel))
	if controllerErr != nil {
		return module, failStartup(2, "configure Lark channel controller", controllerErr)
	}
	module.Controller = controller
	module.MessageChannels = larkMessageStatus{controller: controller, organizationID: identity.DefaultOrganizationID}
	module.HTTP = larkChannelHTTP{repository: larkRepository, agent: deps.WorkspaceAgent, governance: deps.Governance, scope: larkChannelScope{source: larkSource}, names: larkDeliveryNames{identity: deps.Identity, source: larkSource}}
	module.PlatformNotifications = &platformIMNotifications{source: larkSource, identity: deps.Identity}
	module.HTTP.platformNotifications = module.PlatformNotifications
	module.ChatBindingReader = larkRepository
	module.FlowDeliveries = integrations.LarkFlowDeliveries{Outbox: larkRepository}
	return module, nil
}

// controlPlaneHostname 返回本机名；读取失败或为空时使用 "control-plane"。
func controlPlaneHostname(lookup func() (string, error)) string {
	hostname, err := lookup()
	if err != nil || strings.TrimSpace(hostname) == "" {
		return "control-plane"
	}
	return hostname
}

// openLarkStores 打开 Lark 会话仓库和平台 Bot 仓库，并按启动模式执行迁移。
func openLarkStores(pool *pgxpool.Pool, upgrade bool) (*conversation.PostgresRepository, *botchannel.PostgresStore, error) {
	larkRepository, err := conversation.NewPostgresRepository(pool)
	if err != nil {
		return nil, nil, failStartup(2, "open Lark channel repository", err)
	}
	if err = migrateForStartup(upgrade, larkRepository.Migrate); err != nil {
		return nil, nil, failStartup(2, "migrate Lark channel repository", err)
	}
	botStore := botchannel.NewPostgresStore(pool)
	if err = migrateForStartup(upgrade, botStore.Migrate); err != nil {
		return nil, nil, failStartup(2, "migrate platform Bot repository", err)
	}
	return larkRepository, botStore, nil
}

// newLarkPlatformChannelFor 创建平台 Bot 渠道。后端在渠道启动时才用 bootstrap 构造。
func newLarkPlatformChannelFor(deps larkDependencies, botStore *botchannel.PostgresStore, platformAssistant *larkPlatformAssistant, agentRuns *larkAgentRunBridge, botNames *larkBotNameResolver) *larkPlatformChannel {
	var channel *larkPlatformChannel
	channel = &larkPlatformChannel{store: botStore, consoleBase: deps.ConsoleBase, interactions: deps.Interactions, agentRuns: agentRuns, botNames: botNames, backend: func(bootstrap larkChannelBootstrap) (botchannel.Backend, error) {
		return newLarkPlatformBackend(larkPlatformBackendDependencies{
			GroupChats: channel.groupChats, ResolveConsoleBase: deps.ConsoleBase,
			ResolveBotName: func(ctx context.Context) string { return channel.botNames.Resolve(ctx, bootstrap) },
			Identity:       deps.Identity, External: larkIdentityResolver{identity: deps.Identity, config: bootstrap},
			WorkspaceAgent: deps.WorkspaceAgent, RoleAgents: deps.RoleAgents, Projects: deps.WorkspaceAgent, Capabilities: deps.Capabilities,
			Tasks: deps.Tasks.Tasks, TaskControl: deps.Tasks.TaskControl, Assistant: platformAssistant, Development: deps.Development,
			TaskCatalog: larkTaskDraftSources{Knowledge: deps.Knowledge, Git: deps.Git, Gateways: deps.Gateways, ModelPolicy: taskpolicy.ModelAuthorizer{Policies: deps.ModelPolicies, Runs: deps.Tasks.ObservabilityRuns}, FlowRegistry: deps.Flows},
			TaskCreator: deps.Tasks.Tasks, AgentRuns: agentRuns, AutomationSource: agentRuns,
		})
	}}
	return channel
}
