package sandboxsettings

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const retiredTaskBuiltinClusterID = "fusion-agent-sandbox-local"

// RuntimeCluster 是保存运行配置时可见的目录事实。Mounted 不在这里，
// 创建链路另行拒绝未装配实例。
type RuntimeCluster struct {
	ID                          string
	ProviderID                  string
	State                       string
	Capacity                    string
	ProtocolVersions            []string
	FeatureNames                []string
	ArtifactKinds               []string
	SupportsPersistentWorkspace bool
}

// RuntimeClusterCatalog 提供平台目录，供成员校验使用。读失败不能当成空目录。
type RuntimeClusterCatalog interface {
	ListRuntimeClusters(context.Context) ([]RuntimeCluster, error)
}

type Service struct {
	repository Repository
	clusters   RuntimeClusterCatalog
	now        func() time.Time
}

// SetRuntimeClusters 接入 Provider 目录。新增或调整成员必须读到这份目录；
// 未接入或读取失败都不能把新成员写成已保存配置。传入 nil 会卸下目录。
func (service *Service) SetRuntimeClusters(catalog RuntimeClusterCatalog) error {
	if service == nil {
		return ErrInvalid
	}
	service.clusters = catalog
	return nil
}

func New(ctx context.Context, repository Repository, defaults Catalog) (*Service, error) {
	hydrateManagedServices(&defaults)
	hydrateRuntimeCatalog(&defaults)
	if repository == nil || ValidateCatalog(defaults) != nil {
		return nil, ErrInvalid
	}
	service := &Service{repository: repository, now: time.Now}
	if _, err := repository.Get(ctx); errors.Is(err, ErrNotFound) {
		return service, bootstrapCatalog(ctx, service, defaults)
	} else if err != nil {
		return nil, err
	}
	if _, err := service.ResolveCatalog(ctx); err != nil {
		return nil, err
	}
	if defaults.CompanionTierSeeded {
		if err := service.seedCompanionTierIfNeeded(ctx); err != nil {
			return nil, err
		}
	}
	return service, nil
}

func bootstrapCatalog(ctx context.Context, service *Service, defaults Catalog) error {
	defaults.UpdatedBy = "bootstrap"
	defaults.UpdatedAt = service.now().UTC()
	defaults.AgentsSectionPresent = true
	hydrateManagedServices(&defaults)
	saved, saveErr := service.repository.Save(ctx, defaults, 0)
	if errors.Is(saveErr, ErrRevisionConflict) {
		saved, saveErr = service.repository.Get(ctx)
	}
	if saveErr != nil {
		return saveErr
	}
	hydrateManagedServices(&saved)
	if ValidateStoredCatalog(saved) != nil {
		return ErrCorruptCatalog
	}
	return nil
}

func (service *Service) Ready(ctx context.Context) error {
	_, err := service.ResolveCatalog(ctx)
	return err
}

func (service *Service) ResolveCatalog(ctx context.Context) (Catalog, error) {
	value, err := service.repository.Get(ctx)
	if err != nil {
		return Catalog{}, err
	}
	value = cloneCatalog(value)
	hydrateManagedServices(&value)
	hydrateRuntimeCatalog(&value)
	if historicalAgentsMissing(value) {
		return service.materializeHistoricalAgents(ctx, value)
	}
	if ValidateStoredCatalog(value) != nil {
		return Catalog{}, ErrCorruptCatalog
	}
	return value, nil
}

func cloneCatalog(value Catalog) Catalog {
	if value.Images != nil {
		value.Images = append([]RuntimeImage{}, value.Images...)
		for index := range value.Images {
			value.Images[index].Uses = append([]string{}, value.Images[index].Uses...)
		}
	}
	if value.Development.Disks != nil {
		value.Development.Disks = append([]DiskTemplate{}, value.Development.Disks...)
	}
	value.Development.Images = append([]ImageTemplate(nil), value.Development.Images...)
	value.Development.Sizes = append([]ResourceTemplate(nil), value.Development.Sizes...)
	value.Development.ManagedServices = append([]ManagedServiceDefinition(nil), value.Development.ManagedServices...)
	value.Development.ClusterIDs = append([]string(nil), value.Development.ClusterIDs...)
	value.Workflow.ClusterIDs = append([]string(nil), value.Workflow.ClusterIDs...)
	value.Agents.ClusterIDs = append([]string(nil), value.Agents.ClusterIDs...)
	if value.ClusterBootstrap != nil {
		bootstrap := *value.ClusterBootstrap
		value.ClusterBootstrap = &bootstrap
	}
	value.Serverless.Sizes = append([]ResourceTemplate(nil), value.Serverless.Sizes...)
	return value
}

func (service *Service) Get(ctx context.Context, principal identity.Principal, workspaceID string) (Catalog, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID == "" && !principal.HasRole(identity.RoleSystemAdmin) {
		return Catalog{}, ErrForbidden
	}
	if workspaceID != "" && !principal.CanAccessWorkspace(workspaceID) && !principal.CanGovernTeam() {
		return Catalog{}, ErrForbidden
	}
	return service.ResolveWorkspaceCatalog(ctx, workspaceID)
}

// Options exposes only selectable template metadata to authenticated members.
// It intentionally omits no authorization-sensitive credentials because the
// catalog contains immutable image references and resource shapes only.
func (service *Service) Options(ctx context.Context, principal identity.Principal, workspaceID string) (Catalog, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if strings.TrimSpace(principal.SubjectID) == "" || workspaceID != "" && !principal.CanAccessWorkspace(workspaceID) && !principal.CanGovernTeam() {
		return Catalog{}, ErrForbidden
	}
	return service.ResolveWorkspaceCatalog(ctx, workspaceID)
}

func (service *Service) Save(ctx context.Context, principal identity.Principal, request SaveRequest) (Catalog, error) {
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	if request.WorkspaceID != "" || request.ResetOverride {
		if request.WorkspaceID != "" && !canManageWorkspace(principal, request.WorkspaceID) && !principal.HasRole(identity.RoleSystemAdmin) {
			return Catalog{}, ErrForbidden
		}
		if !principal.HasRole(identity.RoleSystemAdmin) && request.WorkspaceID == "" {
			return Catalog{}, ErrForbidden
		}
		// 覆盖写入和恢复继承都不再落到全局目录。历史行保留，但不再读取。
		return Catalog{}, ErrWorkspaceOverrideRetired
	}
	if !principal.HasRole(identity.RoleSystemAdmin) {
		return Catalog{}, ErrForbidden
	}
	previous, err := service.ResolveCatalog(ctx)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Catalog{}, err
	}
	if request.ExpectedRevision != previous.Revision {
		return Catalog{}, ErrRevisionConflict
	}
	value := cloneCatalog(request.Catalog)
	if value.Serverless.Sizes == nil {
		value.Serverless = previous.Serverless
	}
	if value.Development.ManagedServices == nil {
		value.Development.ManagedServices = previous.Development.ManagedServices
	}
	preserveRuntimeDirectories(previous, &value)
	hydrateRuntimeCatalog(&value)
	reconcileRuntimeImages(previous, &value)
	value.ClusterBootstrap = cloneClusterBootstrap(previous.ClusterBootstrap)
	value.CompanionTierSeeded = previous.CompanionTierSeeded || hasCompanionResource(value.Development.Sizes)
	hydrateManagedServices(&value)
	trimCatalog(&value)
	value.Revision = 0
	value.AgentsSectionPresent = false
	value.UpdatedBy = principal.SubjectID
	value.UpdatedAt = service.now().UTC()
	if ValidateCatalog(value) != nil || !validImageDirectoryEdits(previous, value) || !validNewImageReferences(previous, value) || !validResourceEdits(previous, value) || !preserveOrPinRuntimeImage(previous.Workflow.Image, value.Workflow.Image) || !preserveOrPinRuntimeImage(previous.Agents.Image, value.Agents.Image) {
		return Catalog{}, ErrInvalid
	}
	if err = service.validateMembership(ctx, previous, value); err != nil {
		return Catalog{}, err
	}
	value.AgentsSectionPresent = true
	saved, err := service.repository.Save(ctx, value, request.ExpectedRevision)
	if err != nil {
		return Catalog{}, err
	}
	if ValidateStoredCatalog(saved) != nil {
		return Catalog{}, ErrCorruptCatalog
	}
	return saved, nil
}

func canManageWorkspace(principal identity.Principal, workspaceID string) bool {
	if principal.CanGovernTeam() {
		return true
	}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == workspaceID && membership.Role == identity.WorkspaceAdmin {
			return true
		}
	}
	return false
}

// ResolveWorkspaceCatalog 返回平台目录。Workspace 覆盖记录可以留在库里，
// 但不再改变 Workflow、Serverless 或 Agents 的有效值。
func (service *Service) ResolveWorkspaceCatalog(ctx context.Context, workspaceID string) (Catalog, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	global, err := service.ResolveCatalog(ctx)
	if err != nil || workspaceID == "" {
		return global, err
	}
	global.WorkspaceID = workspaceID
	global.Overridden = false
	global.OverrideRevision = 0
	return global, nil
}

func hydrateManagedServices(value *Catalog) {
	if value != nil && len(value.Development.ManagedServices) == 0 {
		value.Development.ManagedServices = DefaultManagedServices()
	}
}

// historicalAgentsMissing 只识别持久化结果里没有 agents 段的旧记录。
// 调用方把镜像留空不是缺段；已保存的镜像即使没有标记，也不再向 Serverless 取值。
func historicalAgentsMissing(value Catalog) bool {
	return !value.AgentsSectionPresent && strings.TrimSpace(value.Agents.Image) == ""
}

// materializeHistoricalAgents 把迁移当时的 Serverless 规格复制成独立 Agents 配置并经 CAS 写回。
// 之后修改 Serverless 不会再次进入这里。
func (service *Service) materializeHistoricalAgents(ctx context.Context, value Catalog) (Catalog, error) {
	agents, ok := agentsSnapshotFromServerless(value)
	if !ok {
		return Catalog{}, ErrCorruptCatalog
	}
	value.Agents = agents
	if value.Images != nil && value.Agents.ImageID == "" {
		value.Agents.ImageID = appendRuntimeImage(&value, "agents", value.Agents.Image, "agents")
	}
	value.AgentsSectionPresent = true
	value.UpdatedBy = "agents-migration"
	value.UpdatedAt = service.now().UTC()
	if ValidateCatalog(value) != nil {
		return Catalog{}, ErrCorruptCatalog
	}
	saved, err := service.repository.Save(ctx, value, value.Revision)
	if errors.Is(err, ErrRevisionConflict) {
		current, getErr := service.repository.Get(ctx)
		if getErr != nil {
			return Catalog{}, getErr
		}
		current = cloneCatalog(current)
		hydrateManagedServices(&current)
		if historicalAgentsMissing(current) {
			return Catalog{}, ErrRevisionConflict
		}
		if ValidateStoredCatalog(current) != nil {
			return Catalog{}, ErrCorruptCatalog
		}
		return current, nil
	}
	if err != nil {
		return Catalog{}, err
	}
	hydrateManagedServices(&saved)
	if ValidateStoredCatalog(saved) != nil {
		return Catalog{}, ErrCorruptCatalog
	}
	return saved, nil
}

// seedCompanionTierIfNeeded 为存量部署一次性无损补齐轻量云电脑规格，并记录标记以免覆盖管理员后续删除。
func (service *Service) seedCompanionTierIfNeeded(ctx context.Context) error {
	current, err := service.ResolveCatalog(ctx)
	if err != nil || current.CompanionTierSeeded {
		return err
	}
	next := cloneCatalog(current)
	companion := CompanionTemplate()
	if canInsertCompanionTemplate(next.Development.Sizes, companion) {
		next.Development.Sizes = append([]ResourceTemplate{companion}, next.Development.Sizes...)
	}
	next.CompanionTierSeeded = true
	next.AgentsSectionPresent = true
	next.UpdatedBy = "companion-tier-migration"
	next.UpdatedAt = service.now().UTC()
	saved, saveErr := service.repository.Save(ctx, next, current.Revision)
	if errors.Is(saveErr, ErrRevisionConflict) {
		reread, getErr := service.repository.Get(ctx)
		if getErr != nil {
			return getErr
		}
		if reread.CompanionTierSeeded {
			return nil
		}
		return ErrRevisionConflict
	}
	if saveErr != nil {
		return saveErr
	}
	hydrateManagedServices(&saved)
	if ValidateStoredCatalog(saved) != nil {
		return ErrCorruptCatalog
	}
	return nil
}

// MountedClusterSeed 是本次进程实际装配成功的集群。空字符串表示该运行时没有可证明的装配目标。
type MountedClusterSeed struct {
	Development string
	Workflow    string
	Agents      string
}

// MaterializeMountedClusters 在尚未初始化时把空成员列表写成实际装配的集群；
// 若存量目录的 Workflow 或 Agents 仍绑定已下线的 fusion-agent-sandbox-local，则在提供有效 E2B 集群时幂等迁移。
// 已有其他 E2B 成员保持不变；无变更时不改 revision。
func (service *Service) MaterializeMountedClusters(ctx context.Context, seed MountedClusterSeed) (Catalog, error) {
	value, err := service.repository.Get(ctx)
	if err != nil {
		return Catalog{}, err
	}
	value = cloneCatalog(value)
	hydrateManagedServices(&value)
	seed = trimMountedClusterSeed(seed)
	changed := false
	if value.ClusterBootstrap == nil {
		if seed.Development == "" && seed.Workflow == "" && seed.Agents == "" {
			return value, nil
		}
		fillEmptyCluster(&value.Development.ClusterIDs, &value.Development.ClusterID, seed.Development)
		fillEmptyCluster(&value.Workflow.ClusterIDs, &value.Workflow.ClusterID, seed.Workflow)
		fillEmptyCluster(&value.Agents.ClusterIDs, &value.Agents.ClusterID, seed.Agents)
		value.ClusterBootstrap = &ClusterBootstrap{Development: seed.Development, Workflow: seed.Workflow, Agents: seed.Agents}
		changed = true
	} else {
		changed = migrateRetiredTaskClusters(&value, seed)
	}
	if !changed {
		return value, nil
	}
	return service.saveMountedClusterMigration(ctx, value)
}

func trimMountedClusterSeed(seed MountedClusterSeed) MountedClusterSeed {
	return MountedClusterSeed{
		Development: strings.TrimSpace(seed.Development),
		Workflow:    strings.TrimSpace(seed.Workflow),
		Agents:      strings.TrimSpace(seed.Agents),
	}
}

func migrateRetiredTaskClusters(value *Catalog, seed MountedClusterSeed) bool {
	wfChanged := retireBuiltinTaskCluster(&value.Workflow.ClusterIDs, &value.Workflow.ClusterID, seed.Workflow)
	agChanged := retireBuiltinTaskCluster(&value.Agents.ClusterIDs, &value.Agents.ClusterID, seed.Agents)
	if !wfChanged && !agChanged {
		return false
	}
	if seed.Workflow != "" && seed.Workflow != retiredTaskBuiltinClusterID {
		value.ClusterBootstrap.Workflow = seed.Workflow
	}
	if seed.Agents != "" && seed.Agents != retiredTaskBuiltinClusterID {
		value.ClusterBootstrap.Agents = seed.Agents
	}
	return true
}

func retireBuiltinTaskCluster(ids *[]string, defaultID *string, replacementID string) bool {
	if replacementID == "" || replacementID == retiredTaskBuiltinClusterID {
		return false
	}
	hadRetiredDefault := strings.TrimSpace(*defaultID) == retiredTaskBuiltinClusterID
	if !slices.Contains(*ids, retiredTaskBuiltinClusterID) && !hadRetiredDefault {
		return false
	}
	filtered := withoutRetiredClusterID(*ids)
	if len(filtered) == 0 || hadRetiredDefault {
		filtered = appendUniqueClusterID(filtered, replacementID)
	}
	*ids = filtered
	if strings.TrimSpace(*defaultID) == "" || hadRetiredDefault || !slices.Contains(filtered, *defaultID) {
		*defaultID = replacementID
	}
	return true
}

func withoutRetiredClusterID(ids []string) []string {
	filtered := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != retiredTaskBuiltinClusterID {
			filtered = append(filtered, id)
		}
	}
	return filtered
}

func appendUniqueClusterID(ids []string, target string) []string {
	if slices.Contains(ids, target) {
		return ids
	}
	return append(ids, target)
}

func (service *Service) saveMountedClusterMigration(ctx context.Context, value Catalog) (Catalog, error) {
	value.UpdatedBy = "mounted-cluster-migration"
	value.UpdatedAt = service.now().UTC()
	saved, err := service.repository.Save(ctx, value, value.Revision)
	if errors.Is(err, ErrRevisionConflict) {
		current, getErr := service.repository.Get(ctx)
		if getErr != nil {
			return Catalog{}, getErr
		}
		current = cloneCatalog(current)
		hydrateManagedServices(&current)
		if current.ClusterBootstrap == nil {
			return Catalog{}, ErrRevisionConflict
		}
		return current, nil
	}
	if err != nil {
		return Catalog{}, err
	}
	hydrateManagedServices(&saved)
	return saved, nil
}

func fillEmptyCluster(ids *[]string, defaultID *string, mountedID string) {
	if mountedID == "" || len(*ids) != 0 || strings.TrimSpace(*defaultID) != "" {
		return
	}
	*ids = []string{mountedID}
	*defaultID = mountedID
}

func cloneClusterBootstrap(value *ClusterBootstrap) *ClusterBootstrap {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func agentsSnapshotFromServerless(value Catalog) (FixedRuntimeTemplate, bool) {
	resource, ok := findResource(value.Serverless.Sizes, value.Serverless.DefaultSizeID)
	if !ok || strings.TrimSpace(value.Serverless.Image) == "" {
		return FixedRuntimeTemplate{}, false
	}
	return FixedRuntimeTemplate{Image: value.Serverless.Image, Resources: resource, MaxRetentionSeconds: value.Serverless.MaxRetentionSeconds}, true
}

func (service *Service) ResolveWorkflow(ctx context.Context, workspaceID string) (Profile, error) {
	catalog, err := service.ResolveCatalog(ctx)
	if err != nil {
		return Profile{}, err
	}
	_ = workspaceID
	if !imageUsable(catalog.Images, catalog.Workflow.ImageID, "workflow") {
		return Profile{}, ErrInvalid
	}
	return profileFrom(catalog.Revision, catalog.Workflow.Image, catalog.Workflow.Resources, catalog.Workflow.MaxRetentionSeconds, catalog.Workflow.ClusterID), nil
}

func (service *Service) ResolveServerless(ctx context.Context, workspaceID, sizeID string) (Profile, error) {
	catalog, err := service.ResolveCatalog(ctx)
	if err != nil {
		return Profile{}, err
	}
	_ = workspaceID
	resource, ok := findResource(catalog.Serverless.Sizes, choose(sizeID, catalog.Serverless.DefaultSizeID))
	if !ok {
		return Profile{}, ErrInvalid
	}
	return profileFrom(catalog.Revision, catalog.Serverless.Image, resource, catalog.Serverless.MaxRetentionSeconds, ""), nil
}

// ResolveAgents 读取 Fusion Agents 的平台配置。它不读取 Development，
// 也不读取 Workspace 覆盖。托管 Role Agent 复用个人环境的路径不调用本方法。
func (service *Service) ResolveAgents(ctx context.Context, workspaceID string) (Profile, error) {
	catalog, err := service.ResolveCatalog(ctx)
	if err != nil {
		return Profile{}, err
	}
	_ = workspaceID
	if !imageUsable(catalog.Images, catalog.Agents.ImageID, "agents") {
		return Profile{}, ErrInvalid
	}
	return profileFrom(catalog.Revision, catalog.Agents.Image, catalog.Agents.Resources, catalog.Agents.MaxRetentionSeconds, catalog.Agents.ClusterID), nil
}

func (service *Service) ResolveDevelopment(ctx context.Context, imageID, sizeID string) (DevelopmentSelection, error) {
	catalog, err := service.ResolveCatalog(ctx)
	if err != nil {
		return DevelopmentSelection{}, err
	}
	selectedImage, imageFound := findImage(catalog.Development.Images, choose(imageID, catalog.Development.DefaultImageID))
	resource, resourceFound := findResource(catalog.Development.Sizes, choose(sizeID, catalog.Development.DefaultSizeID))
	disk, diskFound := findDisk(catalog.Development.Disks, catalog.Development.DefaultDiskID)
	if !imageFound || !resourceFound || !diskFound || !imageUsable(catalog.Images, selectedImage.ID, "development") {
		return DevelopmentSelection{}, ErrInvalid
	}
	directoryImage, _ := findRuntimeImage(catalog.Images, selectedImage.ID)
	selectedImage.Image = directoryImage.Image
	if NormalizeTier(resource.Tier) != TierCompanion || resource.DiskGiB <= 0 {
		resource.DiskGiB = disk.CapacityGiB
	}
	return DevelopmentSelection{Revision: catalog.Revision, Image: selectedImage, Resources: resource, ManagedServices: append([]ManagedServiceDefinition(nil), catalog.Development.ManagedServices...), DefaultClusterID: catalog.Development.ClusterID}, nil
}

func trimCatalog(value *Catalog) {
	for index := range value.Images {
		item := &value.Images[index]
		item.ID, item.Name, item.Image = strings.TrimSpace(item.ID), strings.TrimSpace(item.Name), strings.TrimSpace(item.Image)
	}
	for index := range value.Development.Disks {
		item := &value.Development.Disks[index]
		item.ID, item.Name = strings.TrimSpace(item.ID), strings.TrimSpace(item.Name)
	}
	for index := range value.Development.Sizes {
		value.Development.Sizes[index].Tier = strings.TrimSpace(value.Development.Sizes[index].Tier)
	}
	value.Workflow.Image, value.Serverless.Image, value.Agents.Image = strings.TrimSpace(value.Workflow.Image), strings.TrimSpace(value.Serverless.Image), strings.TrimSpace(value.Agents.Image)
	for index := range value.Development.Images {
		item := &value.Development.Images[index]
		item.ID, item.Name, item.OperatingSystem, item.Image = strings.TrimSpace(item.ID), strings.TrimSpace(item.Name), strings.TrimSpace(item.OperatingSystem), strings.TrimSpace(item.Image)
	}
}

func choose(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return strings.TrimSpace(value)
}
func findImage(values []ImageTemplate, id string) (ImageTemplate, bool) {
	for _, value := range values {
		if value.ID == id {
			return value, true
		}
	}
	return ImageTemplate{}, false
}
func findResource(values []ResourceTemplate, id string) (ResourceTemplate, bool) {
	for _, value := range values {
		if value.ID == id {
			return value, true
		}
	}
	return ResourceTemplate{}, false
}
func profileFrom(revision uint64, image string, resource ResourceTemplate, retention int64, clusterID string) Profile {
	return Profile{Revision: revision, RunnerImage: image, CPURequestMillis: resource.CPURequestMillis, MemoryRequestMiB: resource.MemoryRequestMiB, CPULimitMillis: resource.CPULimitMillis, MemoryLimitMiB: resource.MemoryLimitMiB, MaxRetentionSeconds: retention, ProviderInstanceID: strings.TrimSpace(clusterID)}
}

func (service *Service) validateMembership(ctx context.Context, previous, next Catalog) error {
	if !clusterBindingChanged(previous, next) {
		return nil
	}
	if service == nil || service.clusters == nil {
		return ErrInvalid
	}
	facts, err := service.clusters.ListRuntimeClusters(ctx)
	if err != nil {
		return err
	}
	byID := map[string]RuntimeCluster{}
	for _, fact := range facts {
		byID[fact.ID] = fact
	}
	if err = checkMembership(previous.Development.ClusterIDs, previous.Development.ClusterID, next.Development.ClusterIDs, next.Development.ClusterID, byID, true); err != nil {
		return err
	}
	if err = checkMembership(previous.Workflow.ClusterIDs, previous.Workflow.ClusterID, next.Workflow.ClusterIDs, next.Workflow.ClusterID, byID, false); err != nil {
		return err
	}
	return checkMembership(previous.Agents.ClusterIDs, previous.Agents.ClusterID, next.Agents.ClusterIDs, next.Agents.ClusterID, byID, false)
}

func clusterBindingChanged(previous, next Catalog) bool {
	return bindingChanged(previous.Development.ClusterIDs, previous.Development.ClusterID, next.Development.ClusterIDs, next.Development.ClusterID) ||
		bindingChanged(previous.Workflow.ClusterIDs, previous.Workflow.ClusterID, next.Workflow.ClusterIDs, next.Workflow.ClusterID) ||
		bindingChanged(previous.Agents.ClusterIDs, previous.Agents.ClusterID, next.Agents.ClusterIDs, next.Agents.ClusterID)
}

func bindingChanged(previousIDs []string, previousDefault string, nextIDs []string, nextDefault string) bool {
	if previousDefault != nextDefault || len(previousIDs) != len(nextIDs) {
		return true
	}
	for index := range previousIDs {
		if previousIDs[index] != nextIDs[index] {
			return true
		}
	}
	return false
}

func checkMembership(previousIDs []string, previousDefault string, nextIDs []string, nextDefault string, facts map[string]RuntimeCluster, development bool) error {
	previousSet := map[string]struct{}{}
	for _, id := range previousIDs {
		previousSet[id] = struct{}{}
	}
	for _, id := range nextIDs {
		if _, exists := previousSet[id]; exists {
			continue
		}
		fact, ok := facts[id]
		if !ok || membershipBlocked(fact, development) {
			return ErrInvalid
		}
	}
	if nextDefault != previousDefault && nextDefault != "" {
		fact, ok := facts[nextDefault]
		if !ok || membershipBlocked(fact, development) {
			return ErrInvalid
		}
	}
	return nil
}

func membershipBlocked(fact RuntimeCluster, development bool) bool {
	if development {
		return DevelopmentClusterBlocked(fact)
	}
	return TaskClusterBlocked(fact)
}

func baseClusterBlocked(fact RuntimeCluster) bool {
	if !containsString(fact.ProtocolVersions, "fusion.provider/v1") || !containsString(fact.ArtifactKinds, "oci-image") {
		return true
	}
	for _, name := range requiredTaskFeatures(fact.ProviderID) {
		if !containsString(fact.FeatureNames, name) {
			return true
		}
	}
	return fact.State != "enabled" || fact.Capacity == "exhausted"
}

// DevelopmentClusterBlocked 判断当前目录事实能否承接个人云电脑（SkyBot）创建。
// 要求集群支持持久工作区（SupportsPersistentWorkspace）且状态可用。
func DevelopmentClusterBlocked(fact RuntimeCluster) bool {
	return !fact.SupportsPersistentWorkspace || baseClusterBlocked(fact)
}

// TaskClusterBlocked 判断当前目录事实能否承接 Tasks 或 Agents 创建。
// Tasks 与 Automations 仅支持标准 e2b Provider（拒绝 fusion-agent-sandbox 等非 E2B 集群）；
// 输入是进程内目录读到的 RuntimeCluster，没有 connectionStatus。
// state 不是 enabled（包括 disabled 和 draining）、capacity 为 exhausted、
// 协议不含 fusion.provider/v1、制品不是 oci-image，或缺少 e2b 必需能力（bootstrap、lifecycle、runner-access）时返回 true。
func TaskClusterBlocked(fact RuntimeCluster) bool {
	return strings.TrimSpace(fact.ProviderID) != "e2b" || baseClusterBlocked(fact)
}

func requiredTaskFeatures(providerID string) []string {
	if strings.TrimSpace(providerID) == "e2b" {
		return []string{"bootstrap", "lifecycle", "runner-access"}
	}
	return []string{"bootstrap", "lifecycle", "runner-access", "secret-lease"}
}

// RequireRunnableTaskCluster 在创建 Tasks 或 Agents 时读取该实例的当前目录事实。
// 目录未接入、读取失败、找不到该 ID，或 TaskClusterBlocked 为 true 时返回错误，不创建沙箱。
// 输入 e2b-cluster-a 且目录里该实例仍是 enabled 时返回 nil；管理员把它改成 disabled 后返回 ErrInvalid。
// 不要求 SupportsPersistentWorkspace。
func (service *Service) RequireRunnableTaskCluster(ctx context.Context, instanceID string) error {
	return service.requireRunnableCluster(ctx, instanceID, false)
}

// RequireRunnableDevelopmentCluster 在新建 Fusion Bot 时读取同一份目录事实。
// 除基础检查外，SupportsPersistentWorkspace 必须为 true。
// 输入 fusion-agent-sandbox-local 且该事实为 true、状态仍可用时返回 nil；
// 装配后被改成 disabled，或持久工作区事实被撤销时返回 ErrInvalid。不读取 connectionStatus。
func (service *Service) RequireRunnableDevelopmentCluster(ctx context.Context, instanceID string) error {
	return service.requireRunnableCluster(ctx, instanceID, true)
}

func (service *Service) requireRunnableCluster(ctx context.Context, instanceID string, development bool) error {
	instanceID = strings.TrimSpace(instanceID)
	if service == nil || service.clusters == nil || instanceID == "" {
		return ErrInvalid
	}
	facts, err := service.clusters.ListRuntimeClusters(ctx)
	if err != nil {
		return err
	}
	for _, fact := range facts {
		if fact.ID != instanceID {
			continue
		}
		if membershipBlocked(fact, development) {
			return ErrInvalid
		}
		return nil
	}
	return ErrInvalid
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
