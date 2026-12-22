package application

import (
	"net/http"
	"os"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/requirement"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/maasintegration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
)

// sandboxProviderModes 是 resolveSandboxProviderModes 解析出的任务和开发环境 Sandbox Provider。
type sandboxProviderModes struct {
	task        string
	development string
}

// foundation 是第一层装配的结果：配置、运行目录、平台密钥、基础设施和身份。
// opts 是指针：openRequirementSnapshots 可能改写 RequirementSnapshotRoot，后面各层读取改写后的值。
type foundation struct {
	life                        *lifecycle
	opts                        *Options
	providers                   sandboxProviderModes
	cfg                         startupConfig
	runtimeDir                  string
	requirementSnapshots        requirement.Store
	platformKey                 []byte
	keyProvider                 *llmgateway.AESKeyProvider
	stores                      *infra
	identity                    identityModule
	oidc                        http.Handler
	maas                        *maasintegration.Service
	skybotPersonal              *skybotpersonal.Store
	localConnector              *localconnector.Service
	localConnectorInternalToken string
}

// assembleFoundation 按原来的顺序读取配置、准备运行目录、打开基础设施并创建身份服务。
// skipMigrations 为 true 时基础设施不执行迁移（一次性升级命令）。
func assembleFoundation(life *lifecycle, opts *Options, providers sandboxProviderModes, skipMigrations bool) (foundation, error) {
	f := foundation{life: life, opts: opts, providers: providers}
	var err error
	if f.cfg, err = loadConfig(opts, life); err != nil {
		return f, err
	}
	if f.runtimeDir, err = prepareRuntimeDir(life, opts.RuntimeDir); err != nil {
		return f, err
	}
	if f.requirementSnapshots, err = openRequirementSnapshotsContext(life.Context(), opts, f.runtimeDir); err != nil {
		return f, err
	}
	if f.platformKey, f.keyProvider, err = loadPlatformKey(); err != nil {
		return f, err
	}
	if f.stores, err = openInfra(life, skipMigrations, f.keyProvider); err != nil {
		return f, err
	}
	f.identity, err = buildIdentity(f.stores.identityRepository, f.stores.gitRegistry, life.Context())
	if err == nil {
		if f.stores.authorizer.RoleLoader != nil {
			if setErr := f.identity.service.SetRoleBindingLoader(f.stores.authorizer.RoleLoader); setErr != nil {
				return f, failStartup(1, "configure role binding loader", setErr)
			}
		}
		if f.stores.authorizer.InvitationAcceptedBinder != nil {
			if setErr := f.identity.service.SetInvitationAcceptedBinder(f.stores.authorizer.InvitationAcceptedBinder); setErr != nil {
				return f, failStartup(1, "configure invitation accepted binder", setErr)
			}
		}
		if f.stores.authorizer.ExternalLoginBinder != nil {
			if setErr := f.identity.service.SetExternalLoginBinder(f.stores.authorizer.ExternalLoginBinder); setErr != nil {
				return f, failStartup(1, "configure external login binder", setErr)
			}
		}
		f.stores.projectMemoryRuntime.guard = projectMemoryAccess(f.identity.service)
		f.oidc, err = buildOIDCProvider(f.stores.postgresPool, f.identity.service, f.platformKey, skipMigrations, life.Context())
	}
	if err == nil {
		err = f.configureMaaS(skipMigrations)
	}
	if err == nil {
		err = f.configureSkybotPersonal(skipMigrations)
	}
	if err == nil {
		err = f.configureLocalConnector(skipMigrations)
	}
	if err == nil {
		err = seedTrackerConnectorDefaults(f.stores.trackerRegistry, life.Context())
	}
	if err == nil {
		err = f.configureWorkspaceSettings()
	}
	return f, err
}

// prepareRuntimeDir 返回运行目录。dir 为空时创建临时目录，并登记关闭时删除它；否则创建 dir。
// 关闭函数在目录准备成功后登记，与原来的顺序相同。
func prepareRuntimeDir(life *lifecycle, dir string) (string, error) {
	cleanup := func() {}
	if dir == "" {
		created, err := os.MkdirTemp("", "fusion-local-")
		if err != nil {
			return "", failStartup(1, "create temporary runtime directory", err)
		}
		dir = created
		cleanup = func() { _ = os.RemoveAll(created) }
	} else if err := os.MkdirAll(dir, runtimeDirMode); err != nil {
		return "", failStartup(1, "create runtime directory", err)
	}
	life.OnStop(cleanup)
	return dir, nil
}

// services 是第二层装配的结果：知识、连接器、记忆、Agent 运行时、市场和流程规划。
type services struct {
	knowledge    knowledgeModule
	connectors   connectorsModule
	memory       memoryModule
	agentRuntime agentruntime.Runtime
	marketplace  marketplaceServices
	planning     planningServices
}

// assembleServices 按原来的顺序创建不依赖 Kubernetes 的平台服务。
func assembleServices(life *lifecycle, f foundation, skipMigrations bool) (services, error) {
	var s services
	var err error
	if s.knowledge, err = buildKnowledge(life.Context(), newKnowledgeDeps(f, skipMigrations)); err != nil {
		return s, err
	}
	if s.connectors, err = buildConnectors(newConnectorsDeps(life, f, s, skipMigrations)); err != nil {
		return s, err
	}
	if s.memory, err = buildMemory(life, newMemoryDeps(f)); err != nil {
		return s, err
	}
	if s.agentRuntime, err = buildWorkspaceAgentRuntime(life, f.opts.AgentBotEndpoint, f.opts.AgentBotCAFile, f.opts.AllowInsecureAgentBot); err != nil {
		return s, err
	}
	if s.marketplace, err = buildMarketplace(life, skipMigrations, newMarketplaceDependencies(f, s)); err != nil {
		return s, err
	}
	s.planning, err = buildPlanning(skipMigrations, newPlanningDependencies(f, s))
	return s, err
}

func newKnowledgeDeps(f foundation, skipMigrations bool) knowledgeDeps {
	return knowledgeDeps{memory: f.stores.projectMemoryRuntime.store,
		pool: f.stores.postgresPool, projectRepo: f.stores.projectKnowledgeRepository, baseRepo: f.stores.knowledgeBaseRepository,
		keyProvider: f.keyProvider, gatewayRegistry: f.stores.gatewayRegistry, identity: f.identity.service, skipMigrations: skipMigrations,
	}
}

func newConnectorsDeps(life *lifecycle, f foundation, s services, skipMigrations bool) connectorsDeps {
	return connectorsDeps{
		ctx: life.Context(), pool: f.stores.postgresPool, identity: f.identity.service, enterpriseRepo: f.stores.enterpriseConnectorRepository,
		git: f.stores.gitRegistry, definitions: f.stores.connectorDefinitionService, workspaces: f.stores.identityRepository,
		customRepo: f.stores.customConnectorRepository, keyProvider: f.keyProvider, projects: s.knowledge.projects,
		knowledgeBase: s.knowledge.base, consoleBaseURL: f.stores.webhookConfig.ConsolePublicBaseURL, skipMigrations: skipMigrations,
	}
}

func newMemoryDeps(f foundation) memoryDeps {
	return memoryDeps{identities: f.identity.service,
		pool: f.stores.postgresPool, repository: f.stores.memoryRepository, projectMemory: f.stores.projectMemoryRuntime,
		taskRepository: f.stores.taskRepository, workspaceAgentRepo: f.stores.workspaceAgentRepository, gatewayRegistry: f.stores.gatewayRegistry,
	}
}

func newMarketplaceDependencies(f foundation, s services) marketplaceDependencies {
	return marketplaceDependencies{
		postgresPool: f.stores.postgresPool, sandboxRuntimeRepository: f.stores.sandboxRuntimeRepository, sandboxCatalogRepository: f.stores.sandboxCatalogRepository,
		toolchainRepository: f.stores.toolchainRepository, capabilityMetadata: f.stores.capabilityMetadata, skillWorkspaceRepository: f.stores.skillWorkspaceRepository,
		skillSyncRepository: f.stores.skillSyncRepository, gitCredentials: f.stores.gitRegistry, marketplaceAssets: f.stores.marketplaceAssetService,
		workspaceAgentModels: s.memory.models, keyProvider: f.keyProvider, secretVault: f.stores.secretVault, mcpPolicy: f.opts.MCPPolicy,
		runnerImage: f.opts.RunnerImage, developmentEnvironmentImage: f.opts.DevelopmentEnvironmentImage,
	}
}

func newPlanningDependencies(f foundation, s services) planningDependencies {
	return planningDependencies{
		statistics:   f.stores.observabilityRunService,
		postgresPool: f.stores.postgresPool, capabilityRegistry: s.marketplace.CapabilityRegistry, marketplaceAssets: f.stores.marketplaceAssetService,
		workspaceAgentModels: s.memory.models, workspaceAgentRuntime: s.agentRuntime, workflowMemory: s.memory.workflowBridge,
		otel: f.cfg.otelRuntime, captureObservationContent: f.cfg.captureObservationContent, plannerCandidateTools: f.opts.PlannerCandidateTools,
	}
}

// newExecutionInputs 把前两层的结果映射为执行域的输入。opts 取改写后的值，与原来按值传入的 opts 相同。
func newExecutionInputs(f foundation, s services, skipMigrations bool) executionInputs {
	return executionInputs{
		diagnosticRoot: f.stores.diagnosticRoot,
		opts:           *f.opts, taskProviderMode: f.providers.task, developmentProviderMode: f.providers.development, skipMigrations: skipMigrations, resolvedRuntimeDir: f.runtimeDir,
		postgresPool: f.stores.postgresPool, keyProvider: f.keyProvider, secretVault: f.stores.secretVault, sandboxCatalogService: s.marketplace.SandboxCatalog, sandboxRuntimeService: s.marketplace.SandboxRuntime, toolchainService: s.marketplace.Toolchain,
		capabilityRegistry: s.marketplace.CapabilityRegistry, capabilityBlobs: s.marketplace.CapabilityBlobs, stageRegistry: s.planning.StageRegistry, knowledgeBaseService: s.knowledge.base,
		enterpriseConnectorService: s.connectors.enterprise, identityService: f.identity.service, gatewayRegistry: f.stores.gatewayRegistry, gitRegistry: f.stores.gitRegistry,
		taskRepository: f.stores.taskRepository, recoveryCommands: f.stores.recoveryCommands, observabilityBackend: f.cfg.observabilityBackend, observabilityRunService: f.stores.observabilityRunService, userStateService: f.stores.userStateService,
		environmentConfigService: s.marketplace.EnvironmentConfig, customConnectorService: s.connectors.custom, requirementSnapshots: f.requirementSnapshots, modelPolicyService: f.stores.modelPolicyService,
		validateFlowInputs: s.planning.ValidateFlowInputs, planFlow: s.planning.PlanFlow, planningRepository: s.planning.PlanningRepository, resolvePersonalMemory: s.planning.ResolvePersonalMemory, resolveProjectMemory: s.planning.ResolveProjectMemory,
		developmentEnvironmentRepository: f.stores.developmentEnvironmentRepository, projectMemoryEndpoint: f.stores.projectMemoryRuntime.endpoint, projectMemoryToken: f.stores.projectMemoryRuntime.tokenForUser, memoryStore: f.stores.projectMemoryRuntime.store, marketplaceAssetService: f.stores.marketplaceAssetService,
	}
}
