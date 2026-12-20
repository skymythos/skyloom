package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	goruntime "runtime"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/managedrunner"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// builtinGroupSandboxTemplateRef 是群沙箱使用的内置 Agent Sandbox 模板。
const builtinGroupSandboxTemplateRef = "fusion-pod-template-v1"

// executionSandboxes 是任务和开发环境使用的 Sandbox 提供方，以及它们在目录中的挂载实例。
type executionSandboxes struct {
	taskAdapter             sandboxruntime.Provider
	developmentAdapter      sandboxruntime.Provider
	templateRef             string
	taskMountedID           string
	agentsMountedID         string
	developmentMountedID    string
	extraMountedClusterIDs  []string
	extraTaskClusterMounted func(string) bool
	syncConnectionFacts     func(context.Context, *sandboxcatalog.Service) error
	resolveSandbox          remotetask.SandboxResolver
}

// openExecutionSandboxes 创建 Task（标准 E2B）与开发环境（内置 Agent Sandbox）的提供方，并把实例写入 Sandbox 目录。
// newAgentSandbox 创建一个新的内置 Agent Sandbox 适配器，用于个人云电脑与群沙箱。
func openExecutionSandboxes(life *lifecycle, in executionInputs, broker sandboxruntime.SecretLeaseBroker, newAgentSandbox func() (sandboxruntime.Provider, error)) (executionSandboxes, error) {
	sandboxes, err := openTaskSandbox(life, in, broker)
	if err != nil {
		return executionSandboxes{}, err
	}
	if in.managedE2B != nil {
		sandboxes.extraTaskClusterMounted = in.managedE2B.pool.HasCluster
		sandboxes.extraMountedClusterIDs = append(sandboxes.extraMountedClusterIDs, in.managedE2B.clusterIDs()...)
	}
	sandboxes.developmentAdapter, err = selectDevelopmentSandbox(in.developmentProviderMode, newAgentSandbox)
	if err != nil {
		return executionSandboxes{}, err
	}
	if err = bootstrapBuiltinSandboxCatalog(in, &sandboxes); err != nil {
		return executionSandboxes{}, err
	}
	if in.managedE2B != nil {
		in.managedE2B.setBaseMountedIDs(sandboxes.developmentMountedID)
		sandboxes.syncConnectionFacts = in.managedE2B.syncAllMountedFacts
	}
	if err = recordMountedSandboxClusters(life.Context(), in.sandboxCatalogService, in.sandboxRuntimeService, sandboxes); err != nil {
		return executionSandboxes{}, err
	}
	return sandboxes, nil
}

// openTaskSandbox 只创建标准 E2B Task 适配器；agent-sandbox、kubernetes 与 external 均已下线。
func openTaskSandbox(_ *lifecycle, in executionInputs, _ sandboxruntime.SecretLeaseBroker) (executionSandboxes, error) {
	if in.taskProviderMode != e2bProviderID {
		return executionSandboxes{}, failStartup(2, "unsupported Task Sandbox provider", nil, "provider", in.taskProviderMode)
	}
	if in.managedE2B == nil {
		return executionSandboxes{}, failStartup(2, "Task Sandbox provider e2b requires Managed E2B runtime", nil)
	}
	opts := []managedrunner.ProviderOption{
		managedrunner.WithPreviewBaseURL(in.managedE2B.previewBaseURL, in.managedE2B.cfg.previewDefaultPort),
	}
	if strings.TrimSpace(os.Getenv("FUSION_PREVIEW_BASE_URL")) != "" {
		opts = append(opts, managedrunner.WithIsolatedPreviewOpenPath("/api/v1/preview-sessions/open"))
	}
	provider, err := managedrunner.NewProvider(
		in.managedE2B.pool,
		in.managedE2B.cfg.taskClusterID,
		opts...,
	)
	if err != nil {
		return executionSandboxes{}, failStartup(2, "create E2B Task Sandbox adapter", err)
	}
	in.managedE2B.taskProvider.Store(provider)
	return executionSandboxes{
		taskAdapter:             provider,
		templateRef:             in.managedE2B.cfg.taskTemplateID,
		taskMountedID:           in.managedE2B.cfg.taskClusterID,
		agentsMountedID:         in.managedE2B.cfg.agentsClusterID,
		extraTaskClusterMounted: in.managedE2B.pool.HasCluster,
		resolveSandbox:          in.managedE2B.resolveSandbox(in),
	}, nil
}

// selectDevelopmentSandbox 返回开发环境（SkyBot 与群沙箱）使用的内置 Agent Sandbox 适配器。
func selectDevelopmentSandbox(developmentMode string, newAgentSandbox func() (sandboxruntime.Provider, error)) (sandboxruntime.Provider, error) {
	if developmentMode != "agent-sandbox" {
		return nil, failStartup(2, "unsupported Development Environment Sandbox provider", nil, "provider", developmentMode)
	}
	adapter, err := newAgentSandbox()
	if err != nil {
		return nil, failStartup(2, "create Development Environment Agent Sandbox adapter", err)
	}
	return adapter, nil
}

// bootstrapBuiltinSandboxCatalog 在使用内置提供方时为开发环境写入目录基线，并记录开发机挂载实例 ID。
// Runner 镜像没有固定摘要时只记警告。
func bootstrapBuiltinSandboxCatalog(in executionInputs, sandboxes *executionSandboxes) error {
	if in.developmentProviderMode != "agent-sandbox" {
		return nil
	}
	ctx := defaultContext(in.ctx)
	catalog, profileErr := in.sandboxRuntimeService.ResolveCatalog(ctx)
	if profileErr != nil {
		return failStartup(2, "resolve Sandbox Runtime Profile for catalog", profileErr)
	}
	reference, digest, pinned := digestPinnedRunnerImage(catalog.Workflow.Image)
	if !pinned {
		slog.Warn("Sandbox Provider V2 Development catalog bootstrap skipped because the configured runner image is not digest-pinned", "runner_image", catalog.Workflow.Image)
		return nil
	}
	platform := "linux/" + goruntime.GOARCH
	definition, instance, template := builtinSandboxCatalogBaseline(reference, digest, platform)
	if bootstrapErr := in.sandboxCatalogService.Bootstrap(ctx, definition, instance, template, nil); bootstrapErr != nil {
		return failStartup(2, "bootstrap Sandbox Provider catalog", bootstrapErr)
	}
	sandboxes.developmentMountedID = instance.ID
	return nil
}

type allocationSource interface {
	ListActiveAllocations(context.Context) ([]sandboxcatalog.ActiveAllocation, error)
}

// runtimeAllocationWitness 同时要求任务和开发环境两侧都能列出冻结实例。
// 任一侧缺失或失败时，目录水位保持 unknown，不能把另一侧的局部账本当成完整用量。
type runtimeAllocationWitness struct {
	tasks        *remotetask.Manager
	environments *developmentenvironment.Service
}

func (witness runtimeAllocationWitness) ListActiveAllocations(ctx context.Context) ([]sandboxcatalog.ActiveAllocation, error) {
	if witness.tasks == nil || witness.environments == nil {
		return nil, errors.New("allocation witness is incomplete")
	}
	tasks, err := witness.tasks.ActiveResourceAllocations(ctx)
	if err != nil {
		return nil, err
	}
	environments, err := witness.environments.ActiveResourceAllocations(ctx)
	if err != nil {
		return nil, err
	}
	return append(tasks, environments...), nil
}

var _ allocationSource = runtimeAllocationWitness{}

// recordMountedSandboxClusters 记录挂载的 Sandbox 集群，并初始化开发环境、工作流和智能体的集群绑定。
func recordMountedSandboxClusters(ctx context.Context, catalog *sandboxcatalog.Service, settings *sandboxsettings.Service, sandboxes executionSandboxes) error {
	mountedIDs := collectMountedClusterIDs(sandboxes)
	if len(mountedIDs) == 0 {
		return nil
	}
	if sandboxes.syncConnectionFacts != nil {
		if factErr := sandboxes.syncConnectionFacts(ctx, catalog); factErr != nil {
			return failStartup(2, "record mounted Sandbox clusters", factErr)
		}
	} else if factErr := catalog.NoteConnectionFacts(ctx, mountedIDs); factErr != nil {
		return failStartup(2, "record mounted Sandbox clusters", factErr)
	}
	agentsID := sandboxes.agentsMountedID
	if agentsID == "" {
		agentsID = sandboxes.taskMountedID
	}
	seed := sandboxsettings.MountedClusterSeed{Development: sandboxes.developmentMountedID, Workflow: sandboxes.taskMountedID, Agents: agentsID}
	if _, migrateErr := settings.MaterializeMountedClusters(ctx, seed); migrateErr != nil {
		return failStartup(2, "initialize mounted Sandbox cluster bindings", migrateErr)
	}
	return nil
}

func builtinSandboxTemplateVersion(reference, digest, platform string) string {
	digestSuffix := strings.TrimPrefix(digest, "sha256:")
	if len(digestSuffix) > 12 {
		digestSuffix = digestSuffix[:12]
	}
	identity := sha256.Sum256([]byte(reference + "\x00" + digest + "\x00" + platform))
	return "1.0.0-" + digestSuffix + "-" + hex.EncodeToString(identity[:])[:12]
}

func collectMountedClusterIDs(sandboxes executionSandboxes) []string {
	mountedIDs := make([]string, 0, 3+len(sandboxes.extraMountedClusterIDs))
	for _, id := range append([]string{sandboxes.developmentMountedID, sandboxes.taskMountedID, sandboxes.agentsMountedID}, sandboxes.extraMountedClusterIDs...) {
		if id != "" && !slices.Contains(mountedIDs, id) {
			mountedIDs = append(mountedIDs, id)
		}
	}
	return mountedIDs
}

// digestPinnedRunnerImage 拆分按 sha256 摘要固定的 Runner 镜像；镜像没有固定摘要时 pinned 为 false。
func digestPinnedRunnerImage(image string) (reference, digest string, pinned bool) {
	reference, digest, err := splitDigestPinnedImage(image)
	return reference, digest, err == nil
}
