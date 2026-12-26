package application

import (
	"context"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	connectorbroker "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/broker"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/platformcli"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// taskServices 是任务管理器创建前准备好的任务侧服务。
type taskServices struct {
	tokenKey                 []byte
	knowledgeSigner          *knowledge.TaskAccessSigner
	platformCLISigner        *platformcli.Signer
	capabilityProvisioner    *capabilityprovisioner.Provisioner
	enterpriseDocumentBroker *connectorbroker.Broker
	runtimeSnapshots         remotetask.RuntimeSnapshotCoordinator
}

// prepareTaskServices 按原来的顺序准备 Toolchain 目录、任务知识访问、能力供应器、Connector Broker 和运行时快照。
func prepareTaskServices(in executionInputs, endpoints executionEndpoints, managerRef *remoteManagerRef) (taskServices, error) {
	ctx := defaultContext(in.ctx)
	tasks := taskServices{tokenKey: []byte(os.Getenv("FUSION_SANDBOX_TOKEN_KEY"))}
	if err := bootstrapTaskToolchain(in.sandboxRuntimeService, in.toolchainService, ctx); err != nil {
		return taskServices{}, err
	}
	if err := tasks.openKnowledgeAccess(in.knowledgeBaseService); err != nil {
		return taskServices{}, err
	}
	var err error
	if tasks.capabilityProvisioner, err = newTaskCapabilityProvisioner(in, endpoints, tasks.tokenKey); err != nil {
		return taskServices{}, err
	}
	if tasks.enterpriseDocumentBroker, err = openEnterpriseDocumentBroker(in, tasks.tokenKey, managerRef); err != nil {
		return taskServices{}, err
	}
	if tasks.runtimeSnapshots, err = openRuntimeSnapshots(in.resolvedRuntimeDir, ctx); err != nil {
		return taskServices{}, err
	}
	return tasks, nil
}

// bootstrapTaskToolchain 用工作流 Sandbox 运行时的 Runner 镜像写入默认 Toolchain 目录。
func bootstrapTaskToolchain(settings *sandboxsettings.Service, toolchains *toolchain.Service, ctxArgs ...context.Context) error {
	ctx := defaultContext(firstContext(ctxArgs))
	catalog, profileErr := settings.ResolveCatalog(ctx)
	if profileErr != nil {
		return failStartup(2, "resolve Sandbox Runtime Profile for Toolchain Catalog", profileErr)
	}
	platform := "linux/" + goruntime.GOARCH
	baselineReleases, sourceProfile, baselineErr := defaultToolchainBaseline(catalog.Workflow.Image, platform)
	if baselineErr != nil {
		return failStartup(2, "configure default Toolchain Catalog", baselineErr)
	}
	if baselineErr = toolchains.Bootstrap(ctx, baselineReleases, sourceProfile); baselineErr != nil {
		return failStartup(2, "bootstrap Toolchain Catalog", baselineErr)
	}
	return nil
}

func firstContext(ctxArgs []context.Context) context.Context {
	if len(ctxArgs) > 0 {
		return ctxArgs[0]
	}
	return nil
}

// openKnowledgeAccess 创建任务知识访问签名器，以及质量报告、质量 hook 和召回三个内部处理器。
// 两个质量处理器失败时原来不记录错误，这里保持相同。
func (tasks *taskServices) openKnowledgeAccess(_ *knowledge.Service) error {
	signer, signerErr := knowledge.NewTaskAccessSigner(tasks.tokenKey)
	if signerErr != nil {
		return failStartup(2, "configure task knowledge access", signerErr)
	}
	tasks.knowledgeSigner = signer
	cliSigner, cliErr := platformcli.NewSigner(tasks.tokenKey)
	if cliErr != nil {
		return failStartup(2, "configure platform CLI token signer", cliErr)
	}
	tasks.platformCLISigner = cliSigner
	return nil
}

// newTaskCapabilityProvisioner 创建为 Task 冻结能力并签发下载令牌的供应器。
func newTaskCapabilityProvisioner(in executionInputs, endpoints executionEndpoints, tokenKey []byte) (*capabilityprovisioner.Provisioner, error) {
	budget, err := clonebudget.LoadBudget()
	if err != nil {
		return nil, failStartup(2, "configure repository clone budget", err)
	}
	provisioner, err := capabilityprovisioner.New(capabilityprovisioner.Config{
		// 下载发生在 Git 准备之后，令牌不能沿用早于克隆总预算的十分钟默认值。
		TokenTTL:  budget.BootstrapTimeout(90*time.Second) + time.Minute,
		WorkNodes: in.stageRegistry, Capabilities: in.capabilityRegistry, Blobs: in.capabilityBlobs, TokenKey: tokenKey,
		RegistryBaseURL: endpoints.internalBaseURL, EgressProxyURL: "http://" + endpoints.taskProxyAddress, MCPPolicy: in.opts.MCPPolicy,
	})
	if err != nil {
		return nil, failStartup(2, "create capability provisioner", err)
	}
	return provisioner, nil
}

// openEnterpriseDocumentBroker 在企业连接器、身份服务和 PostgreSQL 都可用时创建 Connector Broker。
// Task 读权限在调用时通过 managerRef 读取任务管理器，因为管理器在 Broker 之后创建。
func openEnterpriseDocumentBroker(in executionInputs, tokenKey []byte, managerRef *remoteManagerRef) (*connectorbroker.Broker, error) {
	if in.enterpriseConnectorService == nil || in.identityService == nil || in.postgresPool == nil {
		return nil, nil
	}
	brokerRepository, repositoryErr := connectorbroker.NewPostgresRepository(in.postgresPool)
	if repositoryErr == nil {
		repositoryErr = migrateForStartup(in.skipMigrations, brokerRepository.Migrate)
	}
	if repositoryErr != nil {
		return nil, failStartup(2, "configure Connector Broker repository", repositoryErr)
	}
	broker, err := connectorbroker.New(connectorbroker.Config{Repository: brokerRepository, Documents: in.enterpriseConnectorService, Access: in.identityService, TaskAccess: connectorTaskAccess(managerRef.authorizeConnectorRead), TokenKey: tokenKey})
	if err != nil {
		return nil, failStartup(2, "configure Connector Broker", err)
	}
	return broker, nil
}

// openRuntimeSnapshots 在配置了运行时快照 S3 端点或能力 S3 回退端点时创建快照协调器；显式置空或未配置时返回 nil 接口。
func openRuntimeSnapshots(runtimeDir string, ctxArgs ...context.Context) (remotetask.RuntimeSnapshotCoordinator, error) {
	enabled, s3Cfg := loadRuntimeSnapshotS3Config(os.LookupEnv)
	if !enabled {
		return nil, nil
	}
	store, storeErr := runtimesnapshot.NewS3Store(defaultContext(firstContext(ctxArgs)), s3Cfg)
	if storeErr != nil {
		return nil, failStartup(2, "configure Runtime Snapshot S3 store", storeErr)
	}
	service := runtimesnapshot.NewService(store, store.Catalog(), runtimesnapshot.Limits{MaxFiles: 2, MaxFileBytes: 2 << 30, MaxTotalBytes: (2 << 30) + (32 << 20)})
	coordinator, coordinatorErr := remotetask.NewServiceRuntimeSnapshotCoordinator(service, filepath.Join(runtimeDir, "control-plane", "runtime-snapshot-tmp"))
	if coordinatorErr != nil {
		return nil, failStartup(2, "configure Runtime Snapshot coordinator", coordinatorErr)
	}
	return coordinator, nil
}

func loadRuntimeSnapshotS3Config(lookup func(string) (string, bool)) (bool, runtimesnapshot.S3Config) {
	get := func(key string) string {
		value, _ := lookup(key)
		return value
	}
	rawEndpoint, explicit := lookup("FUSION_RUNTIME_SNAPSHOT_S3_ENDPOINT")
	sec := strings.TrimSpace(get("FUSION_RUNTIME_SNAPSHOT_S3_SECURE"))
	insecure := strings.EqualFold(sec, "false") || sec == "0"
	if !explicit {
		rawEndpoint = get("FUSION_CAPABILITY_S3_ENDPOINT")
		capSec := strings.TrimSpace(get("FUSION_CAPABILITY_S3_SECURE"))
		insecure = strings.EqualFold(capSec, "false") || capSec == "0"
	}
	if strings.TrimSpace(rawEndpoint) == "" {
		return false, runtimesnapshot.S3Config{}
	}
	return true, runtimesnapshot.S3Config{
		Endpoint:        normalizeS3EndpointURL(rawEndpoint, insecure),
		Bucket:          firstNonEmptyValue(get("FUSION_RUNTIME_SNAPSHOT_S3_BUCKET"), get("FUSION_CAPABILITY_S3_BUCKET")),
		Prefix:          firstNonEmptyValue(get("FUSION_RUNTIME_SNAPSHOT_S3_PREFIX"), "runtime-snapshots"),
		Region:          firstNonEmptyValue(get("FUSION_RUNTIME_SNAPSHOT_S3_REGION"), get("FUSION_CAPABILITY_S3_REGION"), "us-east-1"),
		AccessKeyID:     firstNonEmptyValue(get("FUSION_RUNTIME_SNAPSHOT_S3_ACCESS_KEY"), get("FUSION_CAPABILITY_S3_ACCESS_KEY")),
		SecretAccessKey: firstNonEmptyValue(get("FUSION_RUNTIME_SNAPSHOT_S3_SECRET_KEY"), get("FUSION_CAPABILITY_S3_SECRET_KEY")),
		SessionToken:    firstNonEmptyValue(get("FUSION_RUNTIME_SNAPSHOT_S3_SESSION_TOKEN"), get("FUSION_CAPABILITY_S3_SESSION_TOKEN")),
		UsePathStyle:    integrations.ResolveS3UsePathStyle(get("FUSION_RUNTIME_SNAPSHOT_S3_USE_PATH_STYLE"), rawEndpoint),
	}
}

// newRemoteTaskConfig 返回任务管理器的配置。解析函数由 taskRuntimeResolvers 提供。
func newRemoteTaskConfig(in executionInputs, broker sandboxruntime.SecretLeaseBroker, endpoints executionEndpoints, sandboxes executionSandboxes, tasks taskServices) remotetask.Config {
	config := remotetask.Config{
		Diagnostics: in.diagnostics,
		Provider:    sandboxes.taskAdapter, ResolveModel: in.gatewayRegistry.ResolveForUser, RunnerImage: in.opts.RunnerImage,
		PersonalProviderModels: in.gatewayRegistry,
		RunnerTokenKey:         tasks.tokenKey, ResolveGit: in.gitRegistry.ResolveForTask, ResolveGitRevision: in.gitRegistry.ResolveRevisionForTask,
		RunnerRelayEndpoint: in.opts.SandboxRunnerRelay,
		InstallationID:      sandboxruntime.InstallationID(in.opts.SandboxInstallationID), TemplateRef: sandboxes.templateRef, SecretLeases: broker,
		GitProxyAddress:             endpoints.taskProxyAddress,
		LLMProxyBaseURL:             "http://" + endpoints.taskProxyAddress,
		GitCloneDNSOverHTTPS:        in.opts.GitCloneDNSOverHTTPS,
		Repository:                  in.taskRepository,
		Recoveries:                  in.recoveryCommands,
		CapabilityMaterializerImage: in.opts.CapabilityMaterializerImage,
		TaskCLIURL:                  endpoints.internalBaseURL + "/internal/task-cli",
		KnowledgeBaseURL:            endpoints.internalBaseURL + platformcli.BasePath,
		PlatformCLIURL:              endpoints.internalBaseURL + platformcli.BasePath,
		RuntimeSnapshots:            tasks.runtimeSnapshots,
		ObservabilityBackend:        in.observabilityBackend,
		ObservabilityRuns:           in.observabilityRunService,
		OTLPExporterEndpoint:        strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")),
		OTLPExporterProtocol:        strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_PROTOCOL")),
		OTELMetricExportInterval:    strings.TrimSpace(os.Getenv("OTEL_METRIC_EXPORT_INTERVAL")),
		CaptureObservationContent:   strings.EqualFold(strings.TrimSpace(os.Getenv("FUSION_OBSERVABILITY_CAPTURE_CONTENT")), "true"),
		ResolveSandbox:              sandboxes.resolveSandbox, ReserveResources: in.sandboxCatalogService.RecordReservation, ReleaseResources: in.sandboxCatalogService.ReleaseReservation,
		ResolveTaskPersonalMemory: in.resolvePersonalMemory,
		ResolveTaskProjectMemory:  in.resolveProjectMemory,
		ResolveSelectedConnector:  in.customConnectorService.ResolveSelected,
		ResolveTaskRequirements:   remotetask.NewRequirementSnapshotResolver(in.requirementSnapshots, nil),
		ModelPolicies:             in.modelPolicyService,
		ValidateFlowInputs:        in.validateFlowInputs,
		PlanTaskFlow:              in.planFlow,
	}
	if in.managedE2B != nil {
		config.DialRunnerAccessPort = in.managedE2B.dialRunnerAccess(in)
		config.UsesInProcessRunner = usesManagedE2BRunner
	}
	newTaskRuntimeResolvers(in, sandboxes, tasks).attach(&config)
	return config
}
