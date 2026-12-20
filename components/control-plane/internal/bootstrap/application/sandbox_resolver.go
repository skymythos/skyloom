package application

import (
	"context"
	"errors"
	"strings"

	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
)

var errTaskClusterNotMounted = errors.New("runtime cluster is not mounted in this process")

// resolveRequestedTaskRuntimeWithClusters 把平台目录里的 Tasks 或 Agents 规格收成创建冻结值。
// runtimeClass 为 serverless 时读取 Agents，其他值读取 Workflow。两条路径共用后面的 guard。
// mountedID 是本进程启动时 adapter 实际装配的实例 ID。外部模式没有 catalog.Match，
// 所以 ID 相符后仍要读取当前目录事实，拒绝 disabled、draining、capacity exhausted
// 以及协议或 required features 不符。不读取 connectionStatus。
// guard 由设置服务提供；未接入或读取失败时返回该错误，不创建沙箱。
// 例如 mountedID 与所选 ID 都是 e2b-cluster-a 且目录仍可用时返回该规格；
// 同一 ID 被改成 disabled，或 mountedID 为空时返回错误。
func resolveRequestedTaskRuntimeWithClusters(ctx context.Context, request remotetask.CreateRequest, mountedID string, resolveWorkflow, resolveAgents func(context.Context, string) (sandboxsettings.Profile, error), guard func(context.Context, string) error, extraMounted func(string) bool) (remotetask.RuntimeSelection, error) {
	var profile sandboxsettings.Profile
	var err error
	if request.RuntimeClass == "serverless" {
		profile, err = resolveAgents(ctx, request.WorkspaceID)
	} else {
		profile, err = resolveWorkflow(ctx, request.WorkspaceID)
	}
	if err != nil {
		return remotetask.RuntimeSelection{}, err
	}
	if err = requireMountedCluster(profile.ProviderInstanceID, mountedID, extraMounted); err != nil {
		return remotetask.RuntimeSelection{}, err
	}
	if guard == nil {
		return remotetask.RuntimeSelection{}, errors.New("runtime cluster catalog is unavailable")
	}
	if err = guard(ctx, profile.ProviderInstanceID); err != nil {
		return remotetask.RuntimeSelection{}, err
	}
	if _, _, imageErr := splitDigestPinnedImage(profile.RunnerImage); imageErr != nil {
		return remotetask.RuntimeSelection{}, imageErr
	}
	return remotetask.RuntimeSelection{Revision: profile.Revision, RunnerImage: profile.RunnerImage, CPURequestMillis: profile.CPURequestMillis, MemoryRequestMiB: profile.MemoryRequestMiB, CPULimitMillis: profile.CPULimitMillis, MemoryLimitMiB: profile.MemoryLimitMiB, MaxRetentionSeconds: profile.MaxRetentionSeconds, ProviderInstanceID: profile.ProviderInstanceID}, nil
}

// resolveDevelopmentCatalog 把 Development 目录收成新建 Fusion Bot 的规格。
// mountedID 是本进程 development adapter 实际装配的实例 ID。
// 所选 DefaultClusterID 必须与它相同，并且目录事实要通过 Development guard：
// SupportsPersistentWorkspace 为 true，且不是 disabled、draining、exhausted 或能力已被撤销。
// 停止、启动和恢复不调用本函数，已保存 handle 不会因新的默认集群被改写。
// 例如 mountedID 与默认集群都是 fusion-agent-sandbox-local 且事实仍可用时返回该规格；
// 同一实例被改成 disabled，或默认集群改成其他 ID 时返回错误，不创建环境。
func resolveDevelopmentCatalog(ctx context.Context, imageID, sizeID, mountedID string, resolve func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error), guard func(context.Context, string) error) (sandboxsettings.DevelopmentSelection, error) {
	selection, err := resolve(ctx, imageID, sizeID)
	if err != nil {
		return sandboxsettings.DevelopmentSelection{}, err
	}
	if err = requireMountedTaskCluster(selection.DefaultClusterID, mountedID); err != nil {
		return sandboxsettings.DevelopmentSelection{}, err
	}
	if guard == nil {
		return sandboxsettings.DevelopmentSelection{}, errors.New("runtime cluster catalog is unavailable")
	}
	if err = guard(ctx, selection.DefaultClusterID); err != nil {
		return sandboxsettings.DevelopmentSelection{}, err
	}
	return selection, nil
}

func requireMountedTaskCluster(selectedID, mountedID string) error {
	return requireMountedCluster(selectedID, mountedID, nil)
}

func requireMountedCluster(selectedID, mountedID string, extraMounted func(string) bool) error {
	selectedID = strings.TrimSpace(selectedID)
	mountedID = strings.TrimSpace(mountedID)
	if selectedID == "" {
		return errors.New("runtime cluster is not configured")
	}
	if (mountedID != "" && selectedID == mountedID) || (extraMounted != nil && extraMounted(selectedID)) {
		return nil
	}
	return errTaskClusterNotMounted
}

type runtimeClusterSource struct {
	catalog *sandboxcatalog.Service
}

func (source runtimeClusterSource) ListRuntimeClusters(ctx context.Context) ([]sandboxsettings.RuntimeCluster, error) {
	if source.catalog == nil {
		return nil, sandboxcatalog.ErrInvalid
	}
	instances, err := source.catalog.ListInstancesInternal(ctx)
	if err != nil {
		return nil, err
	}
	values := make([]sandboxsettings.RuntimeCluster, 0, len(instances))
	for _, instance := range instances {
		features := make([]string, 0, len(instance.Features))
		for _, feature := range instance.Features {
			features = append(features, feature.Name)
		}
		kinds := make([]string, 0, len(instance.ArtifactKinds))
		for _, kind := range instance.ArtifactKinds {
			kinds = append(kinds, string(kind))
		}
		values = append(values, sandboxsettings.RuntimeCluster{ID: instance.ID, ProviderID: instance.ProviderID, State: string(instance.State), Capacity: string(instance.Capacity), ProtocolVersions: append([]string(nil), instance.ProtocolVersions...), FeatureNames: features, ArtifactKinds: kinds, SupportsPersistentWorkspace: instance.SupportsPersistentWorkspace})
	}
	return values, nil
}
