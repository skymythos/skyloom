package application

import (
	"context"
	"net"
	"net/http"
	"os"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/requirement"
	connectorbroker "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/broker"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/gitproxy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/llmproxy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/platformcli"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/secretlease"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	sandboxdiagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/userstate"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/jackc/pgx/v5/pgxpool"
)

// executionInputs 是执行域需要的前面段落的服务和选项。字段类型与 Run 中的变量相同，
// 这样接口字段收到的动态值与原来的写法一致。
type executionInputs struct {
	ctx                              context.Context
	diagnostics                      *sandboxdiagnostics.Service
	diagnosticRoot                   string
	opts                             Options
	taskProviderMode                 string
	developmentProviderMode          string
	skipMigrations                   bool
	resolvedRuntimeDir               string
	postgresPool                     *pgxpool.Pool
	keyProvider                      *llmgateway.AESKeyProvider
	secretVault                      edition.SecretVaultHandle
	sandboxCatalogService            *sandboxcatalog.Service
	sandboxRuntimeService            *sandboxsettings.Service
	toolchainService                 *toolchain.Service
	capabilityRegistry               *capabilityregistry.Registry
	capabilityBlobs                  *capabilityregistry.S3BlobStore
	stageRegistry                    *stageregistry.PostgresRepository
	knowledgeBaseService             *knowledge.Service
	enterpriseConnectorService       enterpriseconnector.Service
	identityService                  *identity.Service
	gatewayRegistry                  *llmgateway.Registry
	gitRegistry                      *gitconnector.Registry
	taskRepository                   *remotetask.PostgresRepository
	recoveryCommands                 recovery.PostgresStore
	observabilityBackend             observability.Backend
	observabilityRunService          *observabilityrun.Service
	userStateService                 *userstate.Service
	environmentConfigService         *environmentconfig.Service
	customConnectorService           customconnector.Service
	requirementSnapshots             requirement.Store
	modelPolicyService               *modelpolicy.Service
	validateFlowInputs               remotetask.FlowInputValidator
	planFlow                         remotetask.FlowPlanResolver
	planningRepository               *planningstore.PostgresRepository
	resolvePersonalMemory            remotetask.PersonalMemoryResolver
	resolveProjectMemory             remotetask.ProjectMemoryResolver
	developmentEnvironmentRepository *developmentenvironment.PostgresRepository
	projectMemoryEndpoint            string
	projectMemoryToken               func(string) (string, error)
	memoryStore                      any
	marketplaceAssetService          *assetlibrary.Service
	managedE2B                       *managedE2BRuntime
	modelProxy                       *managed.ModelProxy
	gitProxy                         *gitproxy.Proxy
}

// execution 是执行域交给后续段落的服务。
type execution struct {
	groupSandboxes                sandboxruntime.Provider
	groupTemplateRef              string
	diagnostics                   *sandboxdiagnostics.Service
	remoteManager                 *remotetask.Manager
	developmentEnvironmentService *developmentenvironment.Service
	capabilityProvisioner         *capabilityprovisioner.Provisioner
	enterpriseDocumentBroker      *connectorbroker.Broker
	platformCLISigner             *platformcli.Signer
	platformCLI                   http.Handler
	managedRoleSecretLeases       sandboxruntime.SecretLeaseBroker
	managedE2B                    *managedE2BRuntime
	e2bPreview                    http.Handler
	managedLLM                    http.Handler
	managedGit                    http.Handler
	managedLive                   http.Handler
	managedMCP                    http.Handler
	modelProxy                    *managed.ModelProxy
	gitProxy                      *gitproxy.Proxy
	managedApprovals              integrations.MCPApprovalConsumer
}

// executionEndpoints 是 Runner 访问控制面使用的集群内地址。
type executionEndpoints struct {
	internalBaseURL  string
	taskProxyAddress string
}

// remoteManagerRef 让先创建的 Connector Broker 在调用时读取之后才创建的任务管理器。
type remoteManagerRef struct {
	manager *remotetask.Manager
}

func (ref *remoteManagerRef) authorizeConnectorRead(ctx context.Context, taskID, userID, workspaceID string) error {
	if ref.manager == nil {
		return remotetask.ErrTaskNotFound
	}
	return ref.manager.AuthorizeConnectorRead(ctx, taskID, userID, workspaceID)
}

// agentSandboxFactory 用 Secret Lease broker 创建 Agent Sandbox 适配器。生产环境使用 newInClusterAgentSandbox。
type agentSandboxFactory func(Options, *secretlease.PostgresBroker) (sandboxruntime.Provider, error)

// buildExecution 装配 Kubernetes 执行驱动：Secret Lease、Sandbox 提供方、能力供应器、任务管理器和开发环境服务。
// 它只按顺序连接各步骤；需要真实集群的 Agent Sandbox 适配器由 newAgentSandbox 创建。
func buildExecution(life *lifecycle, in executionInputs, newAgentSandbox agentSandboxFactory) (*execution, error) {
	if in.ctx == nil && life != nil {
		in.ctx = life.Context()
	}
	if err := requireKubernetesDriver(in.opts.DriverMode); err != nil {
		return nil, err
	}
	broker, err := openSecretLeaseBroker(in.postgresPool, in.keyProvider, in.skipMigrations)
	if err != nil {
		return nil, err
	}
	endpoints := resolveExecutionEndpoints(in.opts)
	proxyRefs := &struct {
		dev   *developmentenvironment.Service
		tasks *remotetask.Manager
	}{}
	in.modelProxy = managed.NewModelProxy(managed.ModelProxyConfig{
		InternalBaseURL: endpoints.internalBaseURL,
		ResolveDynamic: llmproxy.NewDynamicResolver(llmproxy.ResolverConfig{
			TokenKey: []byte(os.Getenv("FUSION_SANDBOX_TOKEN_KEY")),
			Gateways: in.gatewayRegistry,
			DevEnvs:  dynamicDevChecker{ref: &proxyRefs.dev},
			ResolveTask: func(ctx context.Context, claims llmproxy.Claims) (managed.ModelLeaseSpec, error) {
				if proxyRefs.tasks == nil {
					return managed.ModelLeaseSpec{}, llmproxy.ErrUnavailable
				}
				return proxyRefs.tasks.ResolveTaskModelProxy(ctx, claims)
			},
		}),
	})
	in.gitProxy = gitproxy.New(gitproxy.Config{InternalBaseURL: "http://" + endpoints.taskProxyAddress, Policy: in.opts.MCPPolicy})
	managedE2B, err := openManagedE2BRuntime(life, in)
	if err != nil {
		return nil, err
	}
	in.managedE2B = managedE2B
	sandboxes, err := openExecutionSandboxes(life, in, broker, func() (sandboxruntime.Provider, error) { return newAgentSandbox(in.opts, broker) })
	if err != nil {
		return nil, err
	}
	built, err := buildExecutionServices(in, broker, endpoints, sandboxes)
	if err != nil {
		return nil, err
	}
	proxyRefs.dev = built.developmentEnvironmentService
	proxyRefs.tasks = built.remoteManager
	built.modelProxy, built.managedLLM = in.modelProxy, in.modelProxy
	built.gitProxy, built.managedGit = in.gitProxy, in.gitProxy
	built.managedE2B = in.managedE2B
	if in.managedE2B != nil {
		built.e2bPreview = in.managedE2B.previewProxy
		built.managedLive = in.managedE2B.managedLive
		built.managedMCP = in.managedE2B.managedMCP
		built.managedApprovals = in.managedE2B.store
		if in.managedE2B.taskDispatcher != nil {
			in.managedE2B.taskDispatcher.bind(built.remoteManager)
		}
	}
	return built, nil
}

type dynamicDevChecker struct {
	ref **developmentenvironment.Service
}

func (c dynamicDevChecker) OwnsSandbox(ctx context.Context, userID, sandboxID string) (bool, error) {
	if c.ref == nil || *c.ref == nil {
		return false, nil
	}
	return (*c.ref).OwnsSandbox(ctx, userID, sandboxID)
}

// buildExecutionServices 按原来的顺序创建任务侧服务、任务管理器和开发环境服务。
func buildExecutionServices(in executionInputs, broker *secretlease.PostgresBroker, endpoints executionEndpoints, sandboxes executionSandboxes) (*execution, error) {
	var err error
	root := in.diagnosticRoot
	if root == "" {
		root = in.resolvedRuntimeDir
	}
	in.diagnostics, err = sandboxdiagnostics.New(root)
	if err != nil {
		return nil, failStartup(2, "configure Sandbox diagnostic authority", err)
	}
	managerRef := &remoteManagerRef{}
	tasks, err := prepareTaskServices(in, endpoints, managerRef)
	if err != nil {
		return nil, err
	}
	remoteManager, err := remotetask.New(defaultContext(in.ctx), newRemoteTaskConfig(in, broker, endpoints, sandboxes, tasks))
	if err != nil {
		return nil, failStartup(2, "create remote task manager", err)
	}
	managerRef.manager = remoteManager
	developmentEnvironmentService, err := openDevelopmentEnvironment(in, broker, sandboxes)
	if err != nil {
		return nil, err
	}
	if err = in.sandboxCatalogService.SetAllocationWitness(runtimeAllocationWitness{tasks: remoteManager, environments: developmentEnvironmentService}); err != nil {
		return nil, failStartup(2, "configure Sandbox allocation witness", err)
	}
	return &execution{
		groupSandboxes: sandboxes.developmentAdapter, groupTemplateRef: builtinGroupSandboxTemplateRef,
		diagnostics:   in.diagnostics,
		remoteManager: remoteManager, developmentEnvironmentService: developmentEnvironmentService,
		capabilityProvisioner: tasks.capabilityProvisioner, enterpriseDocumentBroker: tasks.enterpriseDocumentBroker,
		platformCLISigner:       tasks.platformCLISigner,
		managedRoleSecretLeases: broker,
	}, nil
}

// requireKubernetesDriver 只接受 kubernetes 执行驱动。这里不去掉空白，与原来的 switch 相同。
func requireKubernetesDriver(mode string) error {
	if mode != "kubernetes" {
		return failStartup(2, "unsupported execution mode; local fake/opencode modes were removed, use kubernetes Runner V1", nil, "mode", mode)
	}
	return nil
}

// openSecretLeaseBroker 创建 PostgreSQL Secret Lease broker，并在非升级命令时执行迁移。
func openSecretLeaseBroker(pool *pgxpool.Pool, keyProvider *llmgateway.AESKeyProvider, skipMigrations bool) (*secretlease.PostgresBroker, error) {
	broker, err := secretlease.NewPostgresBroker(pool, keyProvider)
	if err != nil {
		return nil, failStartup(1, "configure PostgreSQL Secret Lease broker", err)
	}
	if err = migrateForStartup(skipMigrations, broker.Migrate); err != nil {
		return nil, failStartup(1, "migrate PostgreSQL Secret Lease broker", err)
	}
	return broker, nil
}

// resolveExecutionEndpoints 返回 Runner 使用的控制面地址；未配置时使用 Sandbox 命名空间内的服务地址。
// 当启用 FUSION_EXCLUDE_PUBLIC_INTERNAL_ROUTES=true 且配置了独立内部端口（如 :8086）时，
// 默认内部地址自动指向该内部端口，避免沙箱回调公网 :8080 命中 404。
func resolveExecutionEndpoints(opts Options) executionEndpoints {
	return resolveExecutionEndpointsWithEnv(opts, os.LookupEnv)
}

func resolveExecutionEndpointsWithEnv(opts Options, lookup func(string) (string, bool)) executionEndpoints {
	internalBaseURL := strings.TrimRight(strings.TrimSpace(opts.SandboxInternalBaseURL), "/")
	if internalBaseURL == "" {
		port := defaultInternalGatewayPort(lookup)
		internalBaseURL = "http://fusion-control-plane." + opts.SandboxNamespace + ".svc.cluster.local:" + port
	}
	taskProxyAddress := strings.TrimSpace(opts.SandboxTaskProxyAddress)
	if taskProxyAddress == "" {
		taskProxyAddress = "fusion-control-plane." + opts.SandboxNamespace + ".svc.cluster.local:8082"
	}
	return executionEndpoints{internalBaseURL: internalBaseURL, taskProxyAddress: taskProxyAddress}
}

func defaultInternalGatewayPort(lookup func(string) (string, bool)) string {
	if !excludePublicInternalRoutes(lookup) {
		return "8080"
	}
	raw, ok := lookup("FUSION_INTERNAL_GATEWAY_LISTEN")
	if !ok {
		return "8080"
	}
	if parsedPort := listenAddrPort(raw); parsedPort != "" {
		return parsedPort
	}
	return "8080"
}

func listenAddrPort(addr string) string {
	trimmed := strings.TrimSpace(addr)
	if trimmed == "" {
		return ""
	}
	if _, port, err := net.SplitHostPort(trimmed); err == nil {
		return strings.TrimSpace(port)
	}
	return ""
}
