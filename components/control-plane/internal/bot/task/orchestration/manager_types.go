package remotetask

import (
	"context"
	"crypto/sha256"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/requirement"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxmodel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/model"
	sandboxdiagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type CapabilityResolution struct {
	Lock              sandbox.CapabilityLock
	DownloadToken     string
	DownloadExpiresAt time.Time
	// MCPSecrets are issued directly to their sidecar/proxy recipient. They are
	// never persisted in the task record or exposed to the Runner process.
	MCPSecrets map[string]sandbox.SecretMaterial
}

type CapabilityResolver func(context.Context, CreateRequest, string) (CapabilityResolution, error)

type FrozenCapabilityResolver func(context.Context, CreateRequest, string, sandbox.CapabilityLock) (CapabilityResolution, error)

type KnowledgeResolution struct {
	ProjectID        string
	SnapshotID       string
	SnapshotSHA256   string
	AccessToken      string
	OrganizationID   string
	KnowledgeBaseIDs []string
	QualityPolicyRaw []byte
}

type KnowledgeResolver func(context.Context, CreateRequest, string) (KnowledgeResolution, error)

// KnowledgeQualityHookResolver returns the effective platform policy for one
// Workspace. The returned Hooks are frozen into the executable Flow.
type KnowledgeQualityHookResolver func(context.Context, string) ([]executionmanifest.RuntimeHook, error)
type RequirementSnapshotResolver func(context.Context, CreateRequest, string) (requirement.Snapshot, error)
type PersonalMemoryResolver func(context.Context, CreateRequest, string) (PersonalMemorySnapshot, error)
type ProjectMemoryResolver func(context.Context, CreateRequest, string) (ProjectMemorySnapshot, error)
type FlowPlanResolver func(context.Context, CreateRequest, string) (flowplanner.Snapshot, error)
type FlowPlanAuthorizer func(context.Context, flowplanner.Snapshot) (bool, error)
type FlowInputValidator func(context.Context, CreateRequest) error

var errRunnerNotPublished = errors.New("task runner route is not published")

type GitResolver func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error)
type GitRevisionResolver func(context.Context, gitconnector.ResolvedCredential, string, string) (string, error)
type RuntimeResolver func(context.Context) (RuntimeSelection, error)
type RequestRuntimeResolver func(context.Context, CreateRequest) (RuntimeSelection, error)
type SandboxResolver func(context.Context, sandboxcatalog.MatchRequest, RuntimeSelection) (sandboxcatalog.Selection, error)
type ToolchainResolver func(context.Context, CreateRequest, gitconnector.ResolvedCredential, string, string, RuntimeSelection) (toolchain.Lock, error)
type ConnectorSecretResolver func(context.Context, string, string, string) (customconnector.SelectedConnection, sandbox.SecretMaterial, error)

type FrozenSandboxRuntime = taskcontract.FrozenRuntime

type CaptureRuntimeRequest struct {
	SnapshotID          string
	TaskID              string
	WorkspaceID         string
	Sandbox             sandbox.Handle
	Runner              runnerport.Client
	RuntimeGeneration   int
	ExecutionGeneration int
	CreatedAt           time.Time
}

// RuntimeSnapshotCoordinator exports provider-owned runtime state into the
// provider-neutral content-addressed snapshot service and verifies Ready points
// before a live Runtime can be destroyed.
type RuntimeSnapshotCoordinator interface {
	Capture(context.Context, CaptureRuntimeRequest) (runtimesnapshot.SnapshotRecord, error)
	VerifyReady(context.Context, string) (runtimesnapshot.SnapshotRecord, error)
	ListReady(context.Context, string, string) ([]runtimesnapshot.SnapshotRecord, error)
	Restore(context.Context, RestoreRuntimeMaterialRequest) error
}

type RestoreRuntimeMaterialRequest struct {
	WorkspaceID       string
	TaskID            string
	SnapshotID        string
	RuntimeGeneration int
	Sandbox           sandbox.Handle
	Runner            runnerport.Client
	Snapshot          runtimesnapshot.SnapshotRecord
}

type RestoreTaskRequest = taskcontract.RestoreRequest

type Config struct {
	Diagnostics *sandboxdiagnostics.Service
	// AuthorizeCreation 重建实时身份和组织授权；ModelPolicies 是所有创建入口共同的模型策略来源。
	ModelPolicies                taskpolicy.PolicyLister
	Provider                     sandbox.Provider
	PortableProvider             sandboxmodel.Provider
	ResolveModel                 ModelResolver
	PersonalProviderModels       PersonalProviderModelStore
	RunnerImage                  string
	TaskCLIURL                   string
	LLMProxyBaseURL              string
	RunnerTokenKey               []byte
	Repository                   recordRepository
	Recoveries                   recovery.Store
	ResolveGit                   GitResolver
	ResolveGitRevision           GitRevisionResolver
	GitProxyAddress              string
	GitCloneDNSOverHTTPS         string
	InstallationID               sandbox.InstallationID
	TemplateRef                  string
	SecretLeases                 sandbox.SecretLeaseBroker
	SecretLeaseTTL               time.Duration
	ReadyTimeout                 time.Duration
	DialRunnerPort               RunnerDialer
	DialRunnerAccessPort         RunnerAccessDialer
	ResolveTaskCapabilities      CapabilityResolver
	RefreshTaskCapabilities      FrozenCapabilityResolver
	CapabilityMaterializerImage  string
	ResolveTaskKnowledge         KnowledgeResolver
	ResolveKnowledgeQualityHooks KnowledgeQualityHookResolver
	ResolveTaskRequirements      RequirementSnapshotResolver
	ResolveTaskPersonalMemory    PersonalMemoryResolver
	ResolveTaskProjectMemory     ProjectMemoryResolver
	ValidateFlowInputs           FlowInputValidator
	PlanTaskFlow                 FlowPlanResolver
	AuthorizeTaskFlow            FlowPlanAuthorizer
	KnowledgeBaseURL             string
	PlatformCLIURL               string
	SignPlatformCLIToken         func(context.Context, CreateRequest, string, int, KnowledgeResolution) (string, error)
	ResolveTaskRuntime           RuntimeResolver
	ResolveTaskRuntimeForRequest RequestRuntimeResolver
	ResolveSandbox               SandboxResolver
	ReserveResources             func(context.Context, string, string, int64, int64) error
	ReleaseResources             func(context.Context, string, string) error
	ResolveTaskToolchain         ToolchainResolver
	ResolveSelectedConnector     ConnectorSecretResolver
	ResolveArtifactConfiguration ArtifactConfigurationResolver
	RetentionSweepInterval       time.Duration
	ObservabilityBackend         observability.Backend
	ObservabilityRuns            *observabilityrun.Service
	OTLPExporterEndpoint         string
	OTLPExporterProtocol         string
	OTELMetricExportInterval     string
	CaptureObservationContent    bool
	Now                          func() time.Time
	RuntimeSnapshots             RuntimeSnapshotCoordinator
	AuthorizeCreation            func(context.Context, CreateRequest) (context.Context, error)
	CreationWorkerID             string
	CreationLeaseTTL             time.Duration
	CreationPollInterval         time.Duration
	RunnerRelayEndpoint          string
	UsesInProcessRunner          func(sandbox.Handle, sandbox.RunnerAccess) bool
	NotifyTaskTerminal           func(context.Context, TaskTerminalNotification) error
}

type TaskTerminalNotification struct {
	SourceKey   string
	WorkspaceID string
	TaskID      string
	OwnerUserID string
	Title       string
	Status      TaskStatus
}

func (e TaskTerminalNotification) NotificationLabels() (string, string) {
	switch e.Status {
	case TaskFailed:
		return "task-failed", "失败"
	case TaskCanceled:
		return "task-canceled", "已取消"
	case TaskCompleted:
		return "task-completed", "已完成"
	default:
		return "task-updated", "状态已更新"
	}
}

type Manager struct {
	personalExecutor             PersonalTaskExecutor
	diagnostics                  *sandboxdiagnostics.Service
	sessionComposer              taskcontract.SessionComposerResolver
	sessionMembers               taskcontract.SessionMembersResolver
	modelPolicies                taskpolicy.PolicyLister
	provider                     sandbox.Provider
	resolveModel                 ModelResolver
	personalProviderModels       PersonalProviderModelStore
	runnerImage                  string
	tokenKey                     []byte
	repository                   recordRepository
	resolveGit                   GitResolver
	resolveGitRevision           GitRevisionResolver
	gitProxyAddress              string
	installationID               sandbox.InstallationID
	templateRef                  string
	secretLeases                 sandbox.SecretLeaseBroker
	secretLeaseTTL               time.Duration
	readyTimeout                 time.Duration
	cloneBudget                  clonebudget.Budget
	dialRunnerAccess             RunnerAccessDialer
	resolveCapabilities          CapabilityResolver
	refreshCapabilities          FrozenCapabilityResolver
	capabilityMaterializerImage  string
	resolveKnowledge             KnowledgeResolver
	resolveKnowledgeQualityHooks KnowledgeQualityHookResolver
	resolveRequirements          RequirementSnapshotResolver
	resolvePersonalMemory        PersonalMemoryResolver
	resolveProjectMemory         ProjectMemoryResolver
	validateFlowInputs           FlowInputValidator
	planFlow                     FlowPlanResolver
	authorizeFlow                FlowPlanAuthorizer
	taskCLIURL                   string
	llmProxyBaseURL              string
	knowledgeBaseURL             string
	platformCLIURL               string
	signPlatformCLIToken         func(context.Context, CreateRequest, string, int, KnowledgeResolution) (string, error)
	resolveRuntime               RuntimeResolver
	resolveRuntimeForRequest     RequestRuntimeResolver
	resolveSandbox               SandboxResolver
	reserveResources             func(context.Context, string, string, int64, int64) error
	releaseResources             func(context.Context, string, string) error
	resolveToolchain             ToolchainResolver
	resolveSelectedConnector     ConnectorSecretResolver
	resolveArtifactConfiguration ArtifactConfigurationResolver
	portableProvider             sandboxmodel.Provider
	retentionSweepInterval       time.Duration
	observabilityBackend         observability.Backend
	observabilityRuns            *observabilityrun.Service
	observabilityRepair          sync.Map
	activeObservationCursor      string
	summaryWorkerActive          atomic.Bool
	otlpExporterEndpoint         string
	otlpExporterProtocol         string
	otelMetricExportInterval     string
	captureObservationContent    bool
	now                          func() time.Time
	runtimeSnapshots             RuntimeSnapshotCoordinator
	creationRepository           creationRepository
	recoveries                   recovery.Store
	runnerRelayEndpoint          string
	usesInProcessRunner          func(sandbox.Handle, sandbox.RunnerAccess) bool
	notifyTaskTerminal           func(context.Context, TaskTerminalNotification) error
	onTaskDeleted                func(context.Context, string, string) error
	authorizeCreation            func(context.Context, CreateRequest) (context.Context, error)
	creationWorkerID             string
	creationLeaseTTL             time.Duration
	creationPollInterval         time.Duration
	creationWake                 chan struct{}
	ctx                          context.Context
	cancel                       context.CancelFunc
	wg                           sync.WaitGroup

	mu        sync.RWMutex
	routes    map[string]*route
	records   map[string]persistedRecord
	taskOrder []string

	cloneLeasesMu       sync.RWMutex
	cloneLeases         map[[sha256.Size]byte]*conversationCloneEgressLease
	cloneResolveIPs     func(context.Context, string) ([]net.IP, error)
	cloneDialContext    func(context.Context, string, string) (net.Conn, error)
	cloneLeaseTTL       time.Duration
	managedRoleLeaseTTL time.Duration
}

type route struct {
	mu              sync.RWMutex
	lifecycleMu     sync.Mutex
	workspaceID     string
	sandbox         sandbox.Handle
	runner          runnerport.Client
	last            TaskSnapshot
	lost            bool
	archived        bool
	deleting        bool
	repositoryHost  string
	gatewayHost     string
	dependencyHosts map[string]struct{}
	publicFallback  bool
}

// publicOpenSourceAuthorities is the deployment-owned default dependency
// allow-list for common language ecosystems. Sandboxes still reach these
// authorities only through the task-authenticated CONNECT proxy; they never
// receive unrestricted Internet egress.
var publicOpenSourceAuthorities = []string{
	"repo.maven.apache.org:443",
	"plugins.gradle.org:443",
	"services.gradle.org:443",
	"downloads.gradle.org:443",
	"proxy.golang.org:443",
	"sum.golang.org:443",
	"storage.googleapis.com:443",
	"crates.io:443",
	"index.crates.io:443",
	"static.crates.io:443",
	"pypi.org:443",
	"files.pythonhosted.org:443",
	"registry.npmjs.org:443",
	"github.com:443",
	"objects.githubusercontent.com:443",
	"release-assets.githubusercontent.com:443",
}
