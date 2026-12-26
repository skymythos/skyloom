package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	developmentagentcli "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development/agentcli"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development/internal/devspec"
	sandboxdiagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/sandboxtoken"
)

const (
	defaultWorkspaceSizeGiB       = 50
	defaultIdleTimeoutMinutes     = 60
	minimumIdleTimeoutMinutes     = 15
	maximumIdleTimeoutMinutes     = 24 * 60
	defaultDeletionRecovery       = 7 * 24 * time.Hour
	DesiredRunning                = "running"
	DesiredStopped                = "stopped"
	StatusCreating                = "creating"
	statusReservationPending      = "reservation_pending"
	StatusStarting                = "starting"
	StatusStopping                = "stopping"
	StatusStopped                 = "stopped"
	StatusHibernating             = "hibernating"
	StatusHibernated              = "hibernated"
	StatusUpgrading               = "upgrading"
	StatusResizing                = "resizing"
	StatusDeleted                 = "deleted"
	statusRestoring               = "restoring"
	statusPurging                 = "purging"
	StatusRecoveryFailed          = "recovery_failed"
	StatusLegacyUnrecoverable     = "legacy_unrecoverable"
	BackupDisabled                = "disabled"
	LegacyMigrationNotApplicable  = "not_applicable"
	artifactConfigurationLeaseTTL = 2 * time.Hour
)

var (
	ErrInvalid           = errors.New("invalid development environment request")
	ErrForbidden         = errors.New("development environment access is forbidden")
	ErrNotFound          = errors.New("development environment not found")
	ErrLimit             = errors.New("personal development environment already exists")
	ErrLifecycle         = errors.New("development environment lifecycle control is unavailable")
	ErrBusy              = errors.New("development environment is busy")
	errWorkspaceReplaced = errors.New("personal development workspace identity changed")
	// ErrRuntimeUpgradePlanChanged means the owner must refresh the platform
	// catalog plan and explicitly confirm its currently managed target again.
	ErrRuntimeUpgradePlanChanged = errors.New("development environment runtime upgrade plan changed")
)

type Config struct {
	Diagnostics                  *sandboxdiagnostics.Service
	DaemonTokenKey               []byte
	ProjectMemoryEndpoint        string
	ProjectMemoryToken           func(string) (string, error)
	Provider                     sandbox.Provider
	EnvironmentRepository        PersonalEnvironmentRepository
	SecretLeases                 sandbox.SecretLeaseBroker
	AgentCLIProvisioner          developmentagentcli.Provisioner
	ManagedServiceProber         ManagedServiceProber
	RuntimeActivity              RuntimeActivityObserver
	PostRestoreNotifier          PostRestoreNotifier
	ManagedServiceObserver       func(ManagedServiceHealthEvent)
	InstallationID               sandbox.InstallationID
	Image                        string
	ResolveDevelopment           func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error)
	ResolveResourceCatalog       func(context.Context) (sandboxsettings.Catalog, error)
	MountedInstanceID            string
	ReserveResources             func(context.Context, string, string, int64, int64) error
	ReleaseResources             func(context.Context, string, string) error
	OnSandboxPaused              func(context.Context, string)
	ResolveArtifactConfiguration func(context.Context, identity.Principal, string, string, *artifactruntime.Selection) (artifactruntime.Payload, error)
	ResolveArtifactInstallation  func(context.Context, identity.Principal, string, string, *artifactruntime.Selection) (artifactruntime.Payload, error)
	DefaultIdleTimeoutMinutes    int
	MinimumIdleTimeoutMinutes    int
	MaximumIdleTimeoutMinutes    int
	Now                          func() time.Time
}

type Service struct {
	diagnostics                  *sandboxdiagnostics.Service
	daemonTokenKey               []byte
	creationMu                   sync.Mutex
	projectMemoryEndpoint        string
	projectMemoryToken           func(string) (string, error)
	artifactInstallationClient   *http.Client
	provider                     sandbox.Provider
	workspaces                   sandbox.PersistentWorkspaceProvider
	repository                   PersonalEnvironmentRepository
	secretLeases                 sandbox.SecretLeaseBroker
	agentCLIProvisioner          developmentagentcli.Provisioner
	managedServiceProber         ManagedServiceProber
	runtimeActivity              RuntimeActivityObserver
	postRestoreNotifier          PostRestoreNotifier
	managedServiceObserver       func(ManagedServiceHealthEvent)
	stateObserverMu              sync.RWMutex
	stateObserver                func(context.Context, Environment) error
	managedServiceHealth         *managedServiceHealthMonitor
	installationID               sandbox.InstallationID
	image                        string
	resolveDevelopment           func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error)
	resolveResourceCatalog       func(context.Context) (sandboxsettings.Catalog, error)
	mountedInstanceID            string
	reserveResources             func(context.Context, string, string, int64, int64) error
	releaseResources             func(context.Context, string, string) error
	onSandboxPaused              func(context.Context, string)
	resolveArtifactConfiguration func(context.Context, identity.Principal, string, string, *artifactruntime.Selection) (artifactruntime.Payload, error)
	resolveArtifactInstallation  func(context.Context, identity.Principal, string, string, *artifactruntime.Selection) (artifactruntime.Payload, error)
	defaultIdleMinutes           int
	minimumIdleMinutes           int
	maximumIdleMinutes           int
	now                          func() time.Time
	convergeNotify               chan struct{}
	convergeUsersMu              sync.Mutex
	convergeUsers                map[string]struct{}
	observedNodesMu              sync.RWMutex
	observedNodes                map[string]string
	restoreMu                    sync.Mutex
	restoreEpochs                map[string]uint64
	pendingPostRestore           map[string]uint64
	storageCacheMu               sync.RWMutex
	storageCache                 map[string]cachedStorageSample
	connectorDisabler            CompanionConnectorDisabler
}

type CreateRequest struct {
	ActionID                 string                     `json:"actionId,omitempty"`
	Name                     string                     `json:"name"`
	Size                     string                     `json:"size"`
	Tier                     string                     `json:"tier,omitempty"`
	ImageTemplateID          string                     `json:"imageTemplateId"`
	IdleTimeoutMinutes       *int                       `json:"idleTimeoutMinutes,omitempty"`
	NeverStop                bool                       `json:"neverStop,omitempty"`
	ConfigurationWorkspaceID string                     `json:"configurationWorkspaceId,omitempty"`
	ArtifactConfiguration    *artifactruntime.Selection `json:"artifactConfiguration,omitempty"`
}

type PurgeRequest struct {
	ID           string `json:"id"`
	Confirmation string `json:"confirmation"`
}

type Environment struct {
	ID                    string                       `json:"id"`
	OwnerID               string                       `json:"ownerId"`
	Name                  string                       `json:"name"`
	Size                  string                       `json:"size"`
	Tier                  string                       `json:"tier"`
	ImageTemplateID       string                       `json:"imageTemplateId"`
	OperatingSystem       string                       `json:"operatingSystem"`
	CPUMillis             int                          `json:"cpuMillis"`
	MemoryMiB             int                          `json:"memoryMiB"`
	CPULimitMillis        int                          `json:"cpuLimitMillis,omitempty"`
	MemoryLimitMiB        int                          `json:"memoryLimitMiB,omitempty"`
	StorageGiB            int                          `json:"storageGiB"`
	WorkspaceReference    string                       `json:"pvcName"`
	StorageProfile        string                       `json:"storageClassName"`
	Status                string                       `json:"status"`
	Hibernated            bool                         `json:"hibernated,omitempty"`
	Ready                 bool                         `json:"ready"`
	PodIP                 string                       `json:"-"`
	NodeName              string                       `json:"nodeName,omitempty"`
	Terminal              *sandbox.AccessEndpoint      `json:"terminal,omitempty"`
	CreatedAt             time.Time                    `json:"createdAt"`
	UpdatedAt             time.Time                    `json:"updatedAt"`
	Generation            uint64                       `json:"generation"`
	DesiredState          string                       `json:"desiredState"`
	IdleTimeoutMinutes    *int                         `json:"idleTimeoutMinutes"`
	LastActivityAt        time.Time                    `json:"lastActivityAt"`
	DeletedAt             *time.Time                   `json:"deletedAt,omitempty"`
	PurgeAfter            *time.Time                   `json:"purgeAfter,omitempty"`
	BackupStatus          string                       `json:"backupStatus"`
	LegacyMigrationStatus string                       `json:"legacyMigrationStatus"`
	AgentCLIProvisioning  string                       `json:"agentCliProvisioning"`
	AgentCLIs             []developmentagentcli.Status `json:"agentClis,omitempty"`
	ManagedServices       []ManagedService             `json:"managedServices"`
}

const ManagedServiceHealthUnknown = devspec.ManagedServiceHealthUnknown

type (
	ManagedServiceHealth = devspec.ManagedServiceHealth
	ManagedService       = devspec.ManagedService
)

func New(config Config) (*Service, error) {
	image := strings.TrimSpace(config.Image)
	workspaces, ok := config.Provider.(sandbox.PersistentWorkspaceProvider)
	if config.Provider == nil || !ok || config.EnvironmentRepository == nil || config.InstallationID.Validate() != nil || image == "" && config.ResolveDevelopment == nil || (config.AgentCLIProvisioner != nil || config.ResolveArtifactConfiguration != nil || config.ProjectMemoryToken != nil || config.Diagnostics != nil) && config.SecretLeases == nil || (config.ProjectMemoryToken == nil) != (strings.TrimSpace(config.ProjectMemoryEndpoint) == "") {
		return nil, ErrInvalid
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	defaultIdle, minimumIdle, maximumIdle := config.DefaultIdleTimeoutMinutes, config.MinimumIdleTimeoutMinutes, config.MaximumIdleTimeoutMinutes
	if defaultIdle == 0 {
		defaultIdle = defaultIdleTimeoutMinutes
	}
	if minimumIdle == 0 {
		minimumIdle = minimumIdleTimeoutMinutes
	}
	if maximumIdle == 0 {
		maximumIdle = maximumIdleTimeoutMinutes
	}
	if minimumIdle < minimumIdleTimeoutMinutes || maximumIdle > maximumIdleTimeoutMinutes || minimumIdle > maximumIdle || defaultIdle < minimumIdle || defaultIdle > maximumIdle {
		return nil, fmt.Errorf("%w: idle policy bounds", ErrInvalid)
	}
	prober := config.ManagedServiceProber
	if prober == nil {
		prober = newNetworkManagedServiceProber()
	}
	activity := config.RuntimeActivity
	if activity == nil {
		keyCopy := append([]byte(nil), config.DaemonTokenKey...)
		activity = newHTTPRuntimeActivityObserver(func(sbID string, gen uint64) string {
			return sandboxtoken.DeriveDaemonToken(keyCopy, "development", sbID, 1)
		})
	}
	postRestore := config.PostRestoreNotifier
	if postRestore == nil {
		postRestore = newHTTPPostRestoreNotifier()
	}
	return &Service{diagnostics: config.Diagnostics, daemonTokenKey: append([]byte(nil), config.DaemonTokenKey...), projectMemoryEndpoint: config.ProjectMemoryEndpoint, projectMemoryToken: config.ProjectMemoryToken, runtimeActivity: activity, postRestoreNotifier: postRestore, provider: config.Provider, workspaces: workspaces, repository: config.EnvironmentRepository, secretLeases: config.SecretLeases, agentCLIProvisioner: config.AgentCLIProvisioner, managedServiceProber: prober, managedServiceObserver: config.ManagedServiceObserver, managedServiceHealth: newManagedServiceHealthMonitor(), installationID: config.InstallationID, image: image, resolveDevelopment: config.ResolveDevelopment, resolveResourceCatalog: config.ResolveResourceCatalog, mountedInstanceID: strings.TrimSpace(config.MountedInstanceID), reserveResources: config.ReserveResources, releaseResources: config.ReleaseResources, onSandboxPaused: config.OnSandboxPaused, resolveArtifactConfiguration: config.ResolveArtifactConfiguration, resolveArtifactInstallation: config.ResolveArtifactInstallation, defaultIdleMinutes: defaultIdle, minimumIdleMinutes: minimumIdle, maximumIdleMinutes: maximumIdle, now: now, convergeNotify: make(chan struct{}, 1), convergeUsers: map[string]struct{}{}, observedNodes: map[string]string{}, restoreEpochs: map[string]uint64{}, pendingPostRestore: map[string]uint64{}}, nil
}

func (service *Service) create(ctx context.Context, principal identity.Principal, request CreateRequest) (Environment, error) {
	name := strings.TrimSpace(request.Name)
	if !validEnvironmentDisplayName(name) {
		return Environment{}, fmt.Errorf("%w: name", ErrInvalid)
	}
	if existing, err := service.repository.GetPersonalEnvironment(ctx, principal.SubjectID); err == nil && existing.ID != "" {
		if existing.ObservedState == statusReservationPending && existing.DeletedAt == nil && existing.DesiredState == DesiredRunning {
			return service.finishReservation(ctx, existing)
		}
		return Environment{}, ErrLimit
	} else if err != nil && !errors.Is(err, ErrPersonalEnvironmentNotFound) {
		return Environment{}, err
	}
	workspaceSizeGiB := defaultWorkspaceSizeGiB
	requestedSize := defaultSizeForCreate(request)
	resources, size, ok := resourcesFor(requestedSize)
	resolvedSizeTier := ""
	if size == "companion-slim" {
		resolvedSizeTier = TierCompanion
	}
	image, imageTemplateID, operatingSystem, runtimeRevision, templateRef := service.image, "default", "linux", uint64(1), "development-environment@1"
	managedServices := sandboxsettings.DefaultManagedServices()
	cpuMillis, memoryMiB := computeAmounts(size)
	if service.resolveDevelopment != nil {
		selection, resolveErr := service.resolveDevelopment(ctx, request.ImageTemplateID, requestedSize)
		if resolveErr != nil {
			return Environment{}, fmt.Errorf("resolve development runtime template: %w", resolveErr)
		}
		size, image, imageTemplateID, operatingSystem, runtimeRevision = selection.Resources.ID, selection.Image.Image, selection.Image.ID, selection.Image.OperatingSystem, selection.Revision
		resolvedSizeTier = sandboxsettings.NormalizeTier(selection.Resources.Tier)
		resources = resourcesFromTemplate(selection.Resources)
		if selection.Resources.DiskGiB > 0 {
			workspaceSizeGiB = selection.Resources.DiskGiB
		}
		cpuMillis, memoryMiB = selection.Resources.CPURequestMillis, selection.Resources.MemoryRequestMiB
		templateRef = fmt.Sprintf("development-environment/%s/%s@%d", imageTemplateID, size, runtimeRevision)
		managedServices = selection.ManagedServices
		if service.mountedInstanceID != "" && selection.DefaultClusterID != service.mountedInstanceID {
			return Environment{}, errors.New("development cluster is not mounted")
		}
		if service.mountedInstanceID != "" && strings.TrimSpace(selection.DefaultClusterID) == "" {
			return Environment{}, errors.New("development cluster is not configured")
		}
		ok = true
	}
	if !ok {
		return Environment{}, fmt.Errorf("%w: size", ErrInvalid)
	}
	tier, tierErr := resolveTierForCreate(request.Tier, resolvedSizeTier)
	if tierErr != nil {
		return Environment{}, tierErr
	}
	idleTimeout, workspaceSizeGiB, err := resolveCreateIdleAndDisk(service, tier, request, workspaceSizeGiB)
	if err != nil {
		return Environment{}, err
	}
	cpuMillis, memoryMiB, cpuLimitMillis, memoryLimitMiB, allocErr := confirmDevelopmentResources(resources)
	if allocErr != nil {
		return Environment{}, allocErr
	}
	if !sandbox.DigestPinnedImage(image) {
		return Environment{}, errors.New("development environment image must be digest-pinned")
	}

	id, err := developmentEnvironmentID(principal.SubjectID, request.ActionID)
	if err != nil {
		return Environment{}, err
	}
	sandboxID := "dev-" + id
	workspace := sandbox.PersistentWorkspace{SizeGiB: workspaceSizeGiB, BootstrapOwnerID: principal.SubjectID, BootstrapEnvironmentID: id}
	workspaceStatus, err := service.workspaces.EnsurePersistentWorkspace(ctx, workspace)
	if err != nil {
		return Environment{}, fmt.Errorf("ensure personal development workspace: %w", err)
	}
	if strings.TrimSpace(workspaceStatus.Reference) == "" || strings.TrimSpace(workspaceStatus.Identity) == "" || workspaceStatus.SizeGiB != workspaceSizeGiB {
		return Environment{}, fmt.Errorf("personal development workspace allocation does not match the requested %dGi storage contract", workspaceSizeGiB)
	}
	workspace.Reference, workspace.Identity = workspaceStatus.Reference, workspaceStatus.Identity
	if err = bindWorkspaceSource(&workspace, workspaceStatus); err != nil {
		return Environment{}, err
	}
	cleanupWorkspace := workspaceStatus.Created
	defer func() {
		if cleanupWorkspace {
			_ = service.workspaces.DeletePersistentWorkspace(context.WithoutCancel(ctx), workspace.Reference, workspaceStatus.Identity)
		}
	}()

	provisioning := developmentagentcli.Provisioning{Plan: agentcli.Plan{Version: agentcli.SchemaV1}}
	if service.agentCLIProvisioner != nil {
		provisioning, err = service.agentCLIProvisioner.Provision(identity.WithPrincipal(ctx, principal), principal.SubjectID, sandboxID)
		if err != nil {
			return Environment{}, fmt.Errorf("provision Development Agent CLIs: %w", err)
		}
	}
	planJSON, err := provisioning.Plan.MarshalJSON()
	if err != nil {
		service.revokeLeases(ctx, provisioning.SecretLeases)
		return Environment{}, fmt.Errorf("encode Development Agent CLI plan: %w", err)
	}
	statusesJSON, err := json.Marshal(provisioning.Statuses)
	if err != nil {
		service.revokeLeases(ctx, provisioning.SecretLeases)
		return Environment{}, fmt.Errorf("encode Development Agent CLI status: %w", err)
	}
	artifactSelectionJSON, artifactPayload, err := service.resolveArtifactConfigurationForUse(identity.WithPrincipal(ctx, principal), principal, strings.TrimSpace(request.ConfigurationWorkspaceID), "personal-env:"+id, request.ArtifactConfiguration)
	if err != nil {
		service.revokeLeases(ctx, provisioning.SecretLeases)
		return Environment{}, err
	}
	secretLeases := append([]sandbox.SecretLeaseRef(nil), provisioning.SecretLeases...)
	if len(artifactPayload.Configurations) > 0 {
		encoded, encodeErr := artifactruntime.Encode(artifactPayload)
		if encodeErr != nil {
			service.revokeLeases(ctx, secretLeases)
			return Environment{}, fmt.Errorf("encode artifact configuration runtime payload: %w", encodeErr)
		}
		lease, issueErr := service.secretLeases.Issue(ctx, "runner:"+sandboxID+":artifact-configuration", artifactConfigurationLeaseTTL, true, sandbox.SecretMaterial{artifactruntime.SecretEnvironment: encoded})
		if issueErr != nil {
			service.revokeLeases(ctx, secretLeases)
			return Environment{}, fmt.Errorf("issue artifact configuration secret lease: %w", issueErr)
		}
		secretLeases = append(secretLeases, lease)
	}
	// 仅通过一次性 SecretLease 下发该用户的派生凭据；spec 与数据库不保存明文。
	if service.projectMemoryToken != nil {
		token, tokenErr := service.projectMemoryToken(principal.SubjectID)
		if tokenErr != nil {
			service.revokeLeases(ctx, secretLeases)
			return Environment{}, tokenErr
		}
		lease, leaseErr := service.secretLeases.Issue(ctx, "runner:"+sandboxID+":project-memory", artifactConfigurationLeaseTTL, true, sandbox.SecretMaterial{"FUSION_PROJECT_MEMORY_TOKEN": []byte(token)})
		if leaseErr != nil {
			service.revokeLeases(ctx, secretLeases)
			return Environment{}, leaseErr
		}
		secretLeases = append(secretLeases, lease)
	}
	runtimeEnvironment := []sandbox.EnvVar{{Name: "FUSION_DEVELOPMENT_USER_ID", Value: principal.SubjectID}, {Name: "FUSION_DEVELOPMENT_ENVIRONMENT_ID", Value: id}, {Name: "FUSION_DEVELOPMENT_CPU_MILLIS", Value: strconv.Itoa(cpuMillis)}, {Name: "FUSION_DEVELOPMENT_STORAGE_GIB", Value: strconv.Itoa(workspaceSizeGiB)}, {Name: "FUSION_WORKSPACE_API_PORT", Value: strconv.Itoa(int(managedServicePort(managedServices, "workspace-api")))}, {Name: "FUSION_TERMINAL_PORT", Value: strconv.Itoa(int(managedServicePort(managedServices, "terminal")))}, {Name: agentcli.PlanEnvironment, Value: string(planJSON)}}
	// Built-in personal-environment providers create one immutable runtime
	// specification with generation 1. A provider replacing this runtime must
	// inject its matching generation instead of trusting request headers.
	runtimeEnvironment = append(runtimeEnvironment, sandbox.EnvVar{Name: "FUSION_RUNTIME_GENERATION", Value: "1"})
	runtimeEnvironment = appendTierEnvVar(runtimeEnvironment, tier)
	if service.projectMemoryToken != nil {
		runtimeEnvironment = append(runtimeEnvironment, sandbox.EnvVar{Name: "FUSION_PROJECT_MEMORY_URL", Value: service.projectMemoryEndpoint})
	}
	accessPorts := managedServiceAccessPorts(managedServices)
	if service.diagnostics != nil {
		env, material, bootstrapErr := service.diagnostics.Bootstrap(sandboxidentity.Identity{Kind: "development", ID: id, Generation: 1})
		if bootstrapErr != nil {
			service.revokeLeases(ctx, secretLeases)
			return Environment{}, bootstrapErr
		}
		lease, issueErr := service.secretLeases.Issue(ctx, "runner:"+sandboxID+":diagnostic-identity", artifactConfigurationLeaseTTL, true, material)
		if issueErr != nil {
			service.revokeLeases(ctx, secretLeases)
			return Environment{}, issueErr
		}
		secretLeases = append(secretLeases, lease)
		runtimeEnvironment = append(runtimeEnvironment, env...)
		accessPorts = append(accessPorts, sandbox.AccessPort{Name: "diagnostics", Port: 17690, Exposure: sandbox.AccessInternal})
	}
	if tok := service.daemonToken(sandboxID, 1); tok != "" && service.secretLeases != nil {
		lease, leaseErr := service.secretLeases.Issue(ctx, "runner:"+sandboxID+":daemon-auth", artifactConfigurationLeaseTTL, true, sandbox.SecretMaterial{sandboxtoken.DaemonTokenEnv: []byte(tok)})
		if leaseErr != nil {
			service.revokeLeases(ctx, secretLeases)
			return Environment{}, leaseErr
		}
		secretLeases = append(secretLeases, lease)
	}
	managedServicesJSON, err := json.Marshal(managedServices)
	if err != nil {
		return Environment{}, fmt.Errorf("encode managed service manifest: %w", err)
	}
	spec := sandbox.SandboxSpec{
		Purpose: sandbox.PurposeDevelopment, InstallationID: service.installationID, SandboxID: sandboxID, TaskID: sandboxID, OwnerID: principal.SubjectID,
		RuntimeRevision: runtimeRevision, TemplateRef: templateRef, PreferredNodeName: service.observedNode(principal.SubjectID), PersistentWorkspace: &workspace, Resources: resources,
		Bootstrap:        sandbox.BootstrapPlan{Runtime: sandbox.RuntimePlan{Image: image, Command: []string{"/app/fusion-harness", "sandbox"}, Env: runtimeEnvironment}, Network: sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowAll}, Readiness: sandbox.Readiness{HTTPPath: "/healthz", Port: managedServicePort(managedServices, "workspace-api"), Timeout: time.Minute}, AccessPorts: accessPorts, SecretLeases: secretLeases},
		RequiredFeatures: []sandbox.Feature{sandbox.FeatureLifecycle, sandbox.FeatureBootstrap},
	}
	if len(secretLeases) > 0 {
		spec.RequiredFeatures = append(spec.RequiredFeatures, sandbox.FeatureSecretLease)
	}
	// Create 可能已启动运行时；错误响应或后续持久化失败都不能证明卷仍为空。
	cleanupWorkspace = false
	handle, err := service.provider.Create(ctx, spec)
	if err != nil {
		service.revokeLeases(ctx, secretLeases)
		return Environment{}, fmt.Errorf("create development Sandbox (persistent workspace retained): %w", err)
	}
	if handle.ProviderInstanceID == "" && service.mountedInstanceID != "" {
		handle.ProviderInstanceID = service.mountedInstanceID
	}
	cleanupRuntime := true
	defer func() {
		if cleanupRuntime {
			_ = service.provider.Delete(context.WithoutCancel(ctx), handle)
		}
	}()
	handleJSON, err := json.Marshal(handle)
	if err != nil {
		return Environment{}, err
	}
	now := service.now().UTC()
	record, err := service.repository.CreatePersonalEnvironment(ctx, PersonalEnvironment{ID: id, UserID: principal.SubjectID, Handle: string(handleJSON), Name: name, Size: size, Tier: tier, Image: image, ImageTemplateID: imageTemplateID, OperatingSystem: operatingSystem, CPUMillis: cpuMillis, MemoryMiB: memoryMiB, CPULimitMillis: cpuLimitMillis, MemoryLimitMiB: memoryLimitMiB, RuntimeRevision: strconv.FormatUint(runtimeRevision, 10), TemplateRef: templateRef, ManagedServicesJSON: managedServicesJSON, AgentCLIPlanJSON: append(json.RawMessage(nil), planJSON...), AgentCLIStatusesJSON: append(json.RawMessage(nil), statusesJSON...), ArtifactConfigurationJSON: artifactSelectionJSON, WorkspaceReference: workspace.Reference, WorkspaceIdentity: workspaceStatus.Identity, WorkspaceSizeGiB: workspaceStatus.SizeGiB, StorageProfile: workspaceStatus.StorageProfile, DesiredState: DesiredRunning, ObservedState: statusReservationPending, IdleTimeoutSeconds: idleTimeout, LastActivityAt: now, BackupStatus: BackupDisabled, LegacyMigrationStatus: LegacyMigrationNotApplicable, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		if errors.Is(err, ErrPersonalEnvironmentExists) {
			return Environment{}, ErrLimit
		}
		return Environment{}, err
	}
	cleanupRuntime, cleanupWorkspace = false, false
	return service.finishReservation(ctx, record)
}

func validEnvironmentDisplayName(name string) bool {
	return devspec.ValidEnvironmentDisplayName(name)
}

func applyFallbackLimit(persisted, request, inspected int) int {
	return devspec.ApplyFallbackLimit(persisted, request, inspected)
}

func confirmDevelopmentResources(resources sandbox.ResourceRequirements) (int, int, int, int, error) {
	return devspec.ConfirmDevelopmentResources(resources, resolvedResourceLimits, ErrInvalid)
}

func managedServicesFromJSON(encoded json.RawMessage) []ManagedService {
	return devspec.ManagedServicesFromJSON(encoded)
}
func managedServiceAccessPorts(definitions []sandboxsettings.ManagedServiceDefinition) []sandbox.AccessPort {
	return devspec.ManagedServiceAccessPorts(definitions)
}
func managedServicePort(definitions []sandboxsettings.ManagedServiceDefinition, id string) int32 {
	return devspec.ManagedServicePort(definitions, id)
}
func resourcesFor(value string) (sandbox.ResourceRequirements, string, bool) {
	return devspec.ResourcesFor(value)
}
func resourcesFromTemplate(value sandboxsettings.ResourceTemplate) sandbox.ResourceRequirements {
	return devspec.ResourcesFromTemplate(value)
}
func computeAmounts(size string) (int, int) { return devspec.ComputeAmounts(size) }
func developmentEnvironmentID(userID, actionID string) (string, error) {
	return devspec.DevelopmentEnvironmentID(userID, actionID, ErrInvalid)
}
func decodeHandle(value string) (sandbox.Handle, error) { return devspec.DecodeHandle(value) }
func minutesFromSeconds(seconds *int64) *int            { return devspec.MinutesFromSeconds(seconds) }
