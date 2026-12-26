package application

import (
	"context"
	"errors"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"os"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/google/uuid"
)

// roleLateBindings 持有 Run 在后面段落才赋值的变量的地址。
// 装配时 roleAutomatic 尚未初始化；
// 方法在调用时读取启动完成后的实例，不能提前绑定 nil receiver。
type roleLateBindings struct {
	automatic **roleAutoRuntime
}

func (b roleLateBindings) prepareCoordinator(ctx context.Context, p identity.Principal, in managedruntime.StartRequest) (*managedrole.Coordinator, error) {
	return (*b.automatic).Prepare(ctx, p, in)
}

func (b roleLateBindings) prepareMemberTools(ctx context.Context, p identity.Principal, in managedruntime.StartRequest) (*managedrole.Coordinator, error) {
	return (*b.automatic).PrepareMemberTools(ctx, p, in)
}

func (b roleLateBindings) employeeMemberInstructions(ctx context.Context, p identity.Principal, in managedruntime.StartRequest) ([]workspaceagent.InstructionSource, bool, error) {
	return (*b.automatic).EmployeeMemberInstructions(ctx, p, in)
}

// managedEnvironmentReader 读取当前用户的开发环境；没有开发环境服务时返回 ErrUnavailable。
type managedEnvironmentReader struct{ development developmentEndpoints }

func (r managedEnvironmentReader) get(ctx context.Context, principal identity.Principal) (developmentenvironment.Environment, error) {
	if r.development == nil {
		return developmentenvironment.Environment{}, managedruntime.ErrUnavailable
	}
	return r.development.Get(ctx, principal)
}

// targetEndpoint 解析指定开发环境目标的会话工作区端点；没有开发环境服务时返回 unavailable。
type targetEndpoint struct {
	development developmentEndpoints
	unavailable error
}

func (e targetEndpoint) resolve(ctx context.Context, p identity.Principal, environmentID string, generation uint64) (string, uint64, error) {
	if e.development == nil {
		return "", 0, e.unavailable
	}
	return e.development.ConversationWorkspaceEndpointForTarget(ctx, p, environmentID, generation)
}

// executionBindingValidator 只接受可锁定的云端模型；旧本机 CLI 绑定明确拒绝。
type executionBindingValidator struct {
	models interface {
		LockModel(context.Context, workspaceagent.ModelRef, string) (workspaceagent.ModelLock, error)
	}
}

func (v executionBindingValidator) validate(ctx context.Context, principal identity.Principal, workspace string, b collaboration.ExecutionBinding) error {
	if b.LocalCLI != nil {
		return collaboration.ErrInvalid
	}
	ctx = llmgateway.WithWorkspaceModelScope(identity.WithPrincipal(ctx, principal), workspace)
	if _, err := v.models.LockModel(ctx, workspaceagent.ModelRef{GatewayID: b.GatewayID, Model: b.Model}, b.RuntimeID); err != nil {
		if errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
			return collaboration.ErrPersonalCredentialRequired
		}
		return collaboration.ErrInvalid
	}
	return nil
}

// conversationActionModes 读取会话当前生效的 Action 模式。
type conversationActionModes struct {
	modes interface {
		Settings(context.Context, string, string, string) (workspaceagent.ActionModeSettings, error)
	}
}

// authorize 要求会话当前生效的模式与请求的模式相同。
func (m conversationActionModes) authorize(ctx context.Context, p identity.Principal, ws, id, mode string) error {
	settings, e := m.modes.Settings(ctx, p.SubjectID, ws, id)
	if e != nil {
		return e
	}
	if string(settings.EffectiveMode) != mode {
		return workspaceagent.ErrForbidden
	}
	return nil
}

func (m conversationActionModes) effective(ctx context.Context, principal identity.Principal, ws, conv string) (string, error) {
	settings, err := m.modes.Settings(ctx, principal.SubjectID, ws, conv)
	return string(settings.EffectiveMode), err
}

// memberModelAuthorizer 授权成员模型：用户必须仍然活跃、能使用该角色会话，且会话模式与请求一致。
type memberModelAuthorizer struct {
	principals interface {
		ResolveActivePrincipal(context.Context, string) (identity.Principal, error)
	}
	chat interface {
		AuthorizeRoleAgentConversation(context.Context, identity.Principal, string, string) error
	}
	modes conversationActionModes
}

func (a memberModelAuthorizer) authorize(ctx context.Context, userID, ws, conv, mode string) error {
	principal, err := a.principals.ResolveActivePrincipal(ctx, userID)
	if err != nil {
		return err
	}
	if err = a.chat.AuthorizeRoleAgentConversation(ctx, principal, ws, conv); err != nil {
		return err
	}
	settings, err := a.modes.modes.Settings(ctx, userID, ws, conv)
	if err != nil {
		return err
	}
	if string(settings.EffectiveMode) != mode {
		return collaboration.ErrForbidden
	}
	return nil
}

// managedRoleCapabilityPreparation 为托管角色准备能力，再为 Remote MCP 准备出口。
type managedRoleCapabilityPreparation struct {
	assets          appenv.CapabilityCatalog
	configurations  installationRuntimeResolver
	provisioner     *capabilityprovisioner.Provisioner
	development     *developmentenvironment.Service
	proxy           *remotetask.Manager
	gitProxyAddress string
	connectors      customconnector.Service
	leases          sandboxruntime.SecretLeaseBroker
	mcpPolicy       mcpendpoint.Policy
}

func (p managedRoleCapabilityPreparation) prepare(ctx context.Context, principal identity.Principal, input managedruntime.StartRequest) (capabilityprovisioner.Result, error) {
	result, prepareErr := prepareManagedRoleCapabilities(ctx, principal, p.provisioner, input, managedRoleAssetDependencies{catalog: p.assets, configurations: p.configurations})
	if prepareErr != nil {
		return capabilityprovisioner.Result{}, prepareErr
	}
	return prepareManagedRoleEgress(ctx, principal, input, result, p.development, p.proxy, os.Getenv("FUSION_POD_IP"), p.gitProxyAddress, ownerConnectorLease{resolve: p.connectors.ResolveSelected, broker: p.leases, mcpPolicy: p.mcpPolicy})
}

// finishRoles 连接本地会话授权、托管角色执行、角色记忆文件和工作区会话端口。
func finishRoles(module *roleModule, deps roleDeps) error {
	conversations := deps.workspace.conversations
	application := deps.workspace.application
	module.agents.local.Transport = conversations.client
	conversations.client.Authorize = conversationActionModes{modes: deps.workspace.actionModes}.authorize
	err := runStartupSteps(
		startupStep{failStartup(2, "bind Workspace Agent Conversation Workspace", nil), func() error {
			return application.SetConversationWorkspace(conversations.service)
		}},
		startupStep{failStartup(2, "bind native Agent Session side chat", nil), func() error {
			return application.SetAgentSessionSidecar(conversations.service)
		}},
	)
	if err != nil {
		return err
	}
	if module.managedTargets, err = newManagedRoleExecution(deps, module.agents, module.sessions.cli); err != nil {
		return err
	}
	if deps.remoteManager != nil {
		if err = deps.remoteManager.SetSessionMembersResolver(&taskMemberBridge{scope: deps.remoteManager, conversations: application, roles: module.agents.service, bridge: module.sessions.bridge, principals: deps.identities}); err != nil {
			return err
		}
	}
	if err = bindRoleMemoryFiles(deps, &module.agents); err != nil {
		return err
	}
	module.cloneWorker, err = bindWorkspaceSessions(deps)
	return err
}

func newManagedRoleExecution(deps roleDeps, agents roleAgents, cli *clibroker.Registry) (managedRoleExecutionClient, error) {
	conversations := deps.workspace.conversations
	modes := conversationActionModes{modes: deps.workspace.actionModes}
	managedPreparer := managedRoleRuntimePreparer{
		coordinator: deps.late.prepareCoordinator, memberTools: deps.late.prepareMemberTools, employeeInstructions: deps.late.employeeMemberInstructions,
		instructions: conversations.local, actionMode: modes.effective, models: deps.models.Personal(),
		capabilities: managedRoleCapabilityPreparation{provisioner: deps.provisioner, assets: deps.marketplace, configurations: deps.environments, development: deps.development, proxy: deps.remoteManager, gitProxyAddress: deps.gitProxyAddress, connectors: deps.customConnectors, leases: deps.secretLeases, mcpPolicy: deps.mcpPolicy}.prepare,
	}
	memberModels := newMemberModelGrants(conversations.sessionModels)
	memberModels.authorize = memberModelAuthorizer{principals: deps.identities, chat: deps.workspace.application, modes: modes}.authorize
	var daemonToken func(context.Context, identity.Principal, uint64) string
	if tokens, ok := developmentEndpointsOf(deps.development).(interface {
		DaemonBearerToken(context.Context, identity.Principal, uint64) string
	}); ok {
		daemonToken = tokens.DaemonBearerToken
	}
	managedTargets := managedRoleExecutionClient{memberModels: memberModels, gitCredentials: integrations.AgentGitCredentials(deps.git), prepare: managedPreparer.Prepare, endpoint: targetEndpoint{development: developmentEndpointsOf(deps.development), unavailable: managedruntime.ErrUnavailable}.resolve, daemonToken: daemonToken}
	managedInvoker, err := managedruntime.New(managedruntime.Config{Workspaces: managedConversationWorkspaces{service: conversations.service}, Executions: managedTargets})
	if err != nil {
		return managedRoleExecutionClient{}, failStartup(2, "configure Fusion managed Role execution", err)
	}
	if err = agents.service.SetInvoker(roleAgentExecutionRouter{external: agents.invoker, managed: managedInvoker}); err != nil {
		return managedRoleExecutionClient{}, failStartup(2, "bind Role Agent execution routes", err)
	}
	return managedTargets, nil
}

// bindRoleMemoryFiles 装配角色记忆的贡献文件与旧记忆迁移，并把贡献绑定到角色 Agent 服务。
// 这三处失败只记阶段，不记原因，与原来的日志相同。
func bindRoleMemoryFiles(deps roleDeps, agents *roleAgents) error {
	memory := &agents.memory
	var err error
	memory.contributions, err = rolememory.NewContributions(rolememory.ContributionConfig{Enabled: deps.distiller.Enabled, Store: memory.store, Sources: agents.service, Principals: deps.identities, Distiller: deps.distiller, Learning: roleContributionLearning{memory: deps.personalMemory}})
	if err != nil {
		return failStartup(2, "configure role contribution files", nil)
	}
	if err = agents.service.SetContributions(memory.contributions); err != nil {
		return failStartup(2, "bind role contributions", nil)
	}
	return nil
}

// bindWorkspaceSessions 绑定仓库克隆凭据与任务、创建项目克隆 worker，再绑定会话解析、Design Session 授权和 Action 模式。
func bindWorkspaceSessions(deps roleDeps) (*workspaceagent.RepositoryCloneWorker, error) {
	application := deps.workspace.application
	local := deps.workspace.conversations.local
	err := runStartupSteps(
		startupStep{failStartup(2, "bind Workspace Agent repository clone credentials", nil), func() error {
			return application.SetRepositoryCloneCredentialResolver(repositoryCloneCredentialResolver{registry: deps.git})
		}},
		startupStep{failStartup(2, "bind Workspace Agent repository clone jobs", nil), func() error {
			var cloneRepository workspaceagent.RepositoryCloneJobRepository = local
			local.SetCloneDispatcher(application, deps.identities)
			return application.SetRepositoryCloneJobs(cloneRepository)
		}},
		startupStep{failStartup(2, "bind Workspace Agent clone profile reader", nil), func() error {
			if deps.identities == nil {
				return workspaceagent.ErrInvalid
			}
			return application.SetCloneProfileReader(deps.identities)
		}},
	)
	if err != nil {
		return nil, err
	}
	// 复用旧 worker 的监督生命周期，仅把历史 PG 任务幂等转交 Sandbox；所有 Git 均由本地队列准入。
	projectCloneWorker, err := workspaceagent.NewRepositoryCloneWorker(workspaceagent.RepositoryCloneWorkerConfig{
		Repository: workspaceagent.LegacyProjectRepositoryCloneTransfer{LocalConversationRepository: local, Principals: deps.identities}, Application: application, Principals: deps.identities,
		WorkerID: "control-plane-clone-handoff-" + uuid.NewString(), Concurrency: 1,
	})
	if err != nil {
		return nil, failStartup(2, "configure Project repository clone worker", err)
	}
	err = runStartupSteps(
		startupStep{failStartup(2, "bind Workspace Agent session resolver", nil), func() error {
			return application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
		}},
		startupStep{failStartup(2, "bind Workspace Agent Design Session authorizer", nil), func() error {
			return application.SetDesignSessionAuthorizer(deps.flowDesign)
		}},
		startupStep{failStartup(2, "bind Workspace Agent action mode service", nil), func() error {
			return application.SetActionModeService(deps.workspace.actionModes)
		}},
	)
	if err != nil {
		return nil, err
	}
	return projectCloneWorker, nil
}
