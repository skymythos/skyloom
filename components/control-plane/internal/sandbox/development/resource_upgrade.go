package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

var ErrResourceUpgradePlanChanged = errors.New("development environment resource upgrade plan changed")

// ResourceUpgradePlan 只提供 CPU/MEM 不降低的受管规格；未完成操作只提供冻结目标。
type ResourceUpgradePlan struct {
	EnvironmentID         string                             `json:"environmentId"`
	CurrentSize           string                             `json:"currentSize"`
	CurrentCPUMillis      int                                `json:"currentCpuMillis"`
	CurrentMemoryMiB      int                                `json:"currentMemoryMiB"`
	CurrentCPULimitMillis int                                `json:"currentCpuLimitMillis"`
	CurrentMemoryLimitMiB int                                `json:"currentMemoryLimitMiB"`
	CatalogRevision       uint64                             `json:"catalogRevision"`
	Sizes                 []sandboxsettings.ResourceTemplate `json:"sizes"`
	RequiresStop          bool                               `json:"requiresStop"`
	UpgradeInProgress     bool                               `json:"upgradeInProgress"`
	TargetSize            string                             `json:"targetSize,omitempty"`
}

type ResourceUpgradeRequest struct {
	ID               string `json:"id"`
	Size             string `json:"size"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type resourceUpgradeJournal struct {
	From               sandbox.DevelopmentResourceSnapshot `json:"from"`
	To                 sandboxsettings.ResourceTemplate    `json:"to"`
	CatalogRevision    uint64                              `json:"catalogRevision"`
	WorkspaceReference string                              `json:"pvcName"`
	WorkspaceIdentity  string                              `json:"pvcUid"`
}

func resourceUpgradeActive(record PersonalEnvironment) bool {
	return record.ObservedState == StatusResizing || len(record.ResourceUpgradeJSON) > 0 && string(record.ResourceUpgradeJSON) != "null"
}

func maintenanceActive(record PersonalEnvironment) bool {
	return runtimeUpgradeActive(record) || resourceUpgradeActive(record)
}

// PlanResourceUpgrade 从实际资源筛选目标；例如 2C/4Gi → 4C/8Gi 可选，4C/2Gi 被排除。
// 读取失败不以数据库旧规格代替；journal 存在时返回原目标，目录变化不改变恢复操作。
func (service *Service) PlanResourceUpgrade(ctx context.Context, principal identity.Principal, id string) (ResourceUpgradePlan, error) {
	record, err := service.owned(ctx, principal, id)
	if err != nil {
		return ResourceUpgradePlan{}, err
	}
	if !runtimeUpgradeEligible(record) || runtimeUpgradeActive(record) {
		return ResourceUpgradePlan{}, ErrBusy
	}
	plan := ResourceUpgradePlan{EnvironmentID: record.ID, CurrentSize: record.Size, CurrentCPUMillis: record.CPUMillis, CurrentMemoryMiB: record.MemoryMiB, RequiresStop: !stoppedRuntime(record), Sizes: []sandboxsettings.ResourceTemplate{}}
	if resourceUpgradeActive(record) {
		journal, err := readResourceUpgradeJournal(record)
		if err != nil {
			return ResourceUpgradePlan{}, err
		}
		if err := setCurrentResourceLimits(&plan, journal.From.Resources); err != nil {
			return ResourceUpgradePlan{}, err
		}
		plan.CatalogRevision, plan.TargetSize, plan.UpgradeInProgress = journal.CatalogRevision, journal.To.ID, true
		plan.RequiresStop, plan.Sizes = false, []sandboxsettings.ResourceTemplate{journal.To}
		return plan, nil
	}
	from, err := service.inspectResourceUpgrade(ctx, record)
	if err != nil {
		return ResourceUpgradePlan{}, err
	}
	if err := setCurrentResourceLimits(&plan, from.Resources); err != nil {
		return ResourceUpgradePlan{}, err
	}
	catalog, err := service.resourceCatalog(ctx)
	if err != nil {
		return ResourceUpgradePlan{}, err
	}
	plan.CatalogRevision = catalog.Revision
	for _, size := range catalog.Development.Sizes {
		if resourceUpgradeAllowed(from.Resources, size) {
			plan.Sizes = append(plan.Sizes, size)
		}
	}
	return plan, nil
}

// resolvedResourceLimits 读取容器实际 CPU/内存上限；历史快照缺少某项上限时沿用对应请求量。
func resolvedResourceLimits(resources sandbox.ResourceRequirements) (int, int, error) {
	limits := maps.Clone(resources.Requests)
	if limits == nil {
		limits = map[string]string{}
	}
	for _, name := range []string{"cpu", "memory"} {
		if value := strings.TrimSpace(resources.Limits[name]); value != "" {
			limits[name] = value
		}
	}
	cpu, memory, err := sandbox.ConfirmedAllocation(sandbox.ResourceRequirements{Requests: limits})
	if err != nil {
		return 0, 0, fmt.Errorf("read current development resource limits: %w", err)
	}
	return int(cpu), int(memory), nil
}

// setCurrentResourceLimits 保留实际上限；历史快照缺少某项上限时沿用该项请求量。
func setCurrentResourceLimits(plan *ResourceUpgradePlan, resources sandbox.ResourceRequirements) error {
	cpu, memory, err := resolvedResourceLimits(resources)
	if err != nil {
		return err
	}
	plan.CurrentCPULimitMillis, plan.CurrentMemoryLimitMiB = cpu, memory
	return nil
}

// UpgradeResources 在同用户生命周期锁内登记意图、修改停止的运行时、最后提交新规格。
// PATCH/数据库提交结果未知 → 保留 journal、拒绝启动；相同 size/revision 重试接续原目标。
func (service *Service) UpgradeResources(ctx context.Context, principal identity.Principal, request ResourceUpgradeRequest) (Environment, error) {
	return service.withLifecycle(ctx, principal, func(ctx context.Context) (Environment, error) {
		return service.upgradeResourcesOwned(ctx, principal, request)
	})
}

func (service *Service) upgradeResourcesOwned(ctx context.Context, principal identity.Principal, request ResourceUpgradeRequest) (Environment, error) {
	record, err := service.owned(ctx, principal, request.ID)
	if err != nil {
		return Environment{}, err
	}
	if err = validateResourceUpgradeRequest(record, request); err != nil {
		return Environment{}, err
	}
	if resourceUpgradeCompleted(record, request) {
		return service.describe(ctx, record)
	}
	if err = service.verifyRecoverableWorkspace(ctx, record); err != nil {
		return Environment{}, err
	}
	if !resourceUpgradeActive(record) {
		record, err = service.beginResourceUpgrade(ctx, record, request)
		if err != nil {
			return Environment{}, err
		}
	}
	journal, err := readResourceUpgradeJournal(record)
	if err != nil {
		return Environment{}, err
	}
	if request.Size != journal.To.ID || request.ExpectedRevision != journal.CatalogRevision {
		return Environment{}, ErrResourceUpgradePlanChanged
	}
	return service.finishResourceUpgrade(ctx, record, journal)
}

func (service *Service) beginResourceUpgrade(ctx context.Context, record PersonalEnvironment, request ResourceUpgradeRequest) (PersonalEnvironment, error) {
	if !stoppedRuntime(record) {
		return record, ErrBusy
	}
	catalog, err := service.resourceCatalog(ctx)
	if err != nil {
		return record, err
	}
	if request.ExpectedRevision != catalog.Revision {
		return record, ErrResourceUpgradePlanChanged
	}
	from, err := service.inspectResourceUpgrade(ctx, record)
	if err != nil {
		return record, err
	}
	target, err := findResourceUpgradeTarget(catalog.Development.Sizes, request.Size, from.Resources)
	if err != nil {
		return record, err
	}
	journal := resourceUpgradeJournal{From: from, To: target, CatalogRevision: catalog.Revision, WorkspaceReference: record.WorkspaceReference, WorkspaceIdentity: record.WorkspaceIdentity}
	record.ResourceUpgradeJSON, err = json.Marshal(journal)
	if err != nil {
		return record, err
	}
	record.ObservedState, record.UpdatedAt = StatusResizing, service.now().UTC()
	return service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
}

func (service *Service) finishResourceUpgrade(ctx context.Context, record PersonalEnvironment, journal resourceUpgradeJournal) (Environment, error) {
	resizer, ok := service.provider.(sandbox.DevelopmentResourceResizer)
	if !ok {
		return Environment{}, ErrLifecycle
	}
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return Environment{}, err
	}
	if err = resizer.ResizeDevelopmentResources(ctx, handle, journal.From, resourceUpgradeRequirements(journal.From.Resources, journal.To)); err != nil {
		return Environment{}, err
	}
	targetTier := sandboxsettings.NormalizeTier(journal.To.Tier)
	if sandboxsettings.NormalizeTier(record.Tier) == TierCompanion && targetTier == TierWorkstation && service.connectorDisabler != nil {
		if err = service.connectorDisabler.DisableForWorkstation(ctx, record.UserID, "upgraded_to_workstation"); err != nil {
			return Environment{}, fmt.Errorf("disable local connector for workstation upgrade: %w", err)
		}
	}
	record.Size, record.Tier, record.CPUMillis, record.MemoryMiB = journal.To.ID, targetTier, journal.To.CPURequestMillis, journal.To.MemoryRequestMiB
	record.CPULimitMillis, record.MemoryLimitMiB = journal.To.CPULimitMillis, journal.To.MemoryLimitMiB
	record.TemplateRef = fmt.Sprintf("development-environment/%s/%s@%d", record.ImageTemplateID, journal.To.ID, journal.CatalogRevision)
	record.ResourceUpgradeReceiptJSON = record.ResourceUpgradeJSON
	record.ResourceUpgradeJSON, record.ObservedState, record.UpdatedAt = json.RawMessage("null"), StatusStopped, service.now().UTC()
	record, err = service.repository.SavePersonalEnvironmentResourceUpgrade(ctx, record, record.Revision)
	if err != nil {
		return Environment{}, err
	}
	return service.describe(ctx, record)
}

func (service *Service) inspectResourceUpgrade(ctx context.Context, record PersonalEnvironment) (sandbox.DevelopmentResourceSnapshot, error) {
	resizer, ok := service.provider.(sandbox.DevelopmentResourceResizer)
	if !ok {
		return sandbox.DevelopmentResourceSnapshot{}, ErrLifecycle
	}
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return sandbox.DevelopmentResourceSnapshot{}, err
	}
	from, err := resizer.InspectDevelopmentResources(ctx, handle)
	if err != nil {
		return from, err
	}
	if !resourceSnapshotMatches(record, from) {
		return from, fmt.Errorf("%w: runtime resources do not match the authoritative record", ErrResourceUpgradePlanChanged)
	}
	return from, nil
}

func (service *Service) resourceCatalog(ctx context.Context) (sandboxsettings.Catalog, error) {
	if service.resolveResourceCatalog == nil {
		return sandboxsettings.Catalog{}, ErrLifecycle
	}
	return service.resolveResourceCatalog(ctx)
}

func findResourceUpgradeTarget(sizes []sandboxsettings.ResourceTemplate, id string, from sandbox.ResourceRequirements) (sandboxsettings.ResourceTemplate, error) {
	for _, target := range sizes {
		if target.ID == id {
			if !resourceUpgradeAllowed(from, target) {
				return target, fmt.Errorf("%w: CPU and memory must not decrease and at least one must increase", ErrInvalid)
			}
			return target, nil
		}
	}
	return sandboxsettings.ResourceTemplate{}, ErrResourceUpgradePlanChanged
}

func validateResourceUpgradeRequest(record PersonalEnvironment, request ResourceUpgradeRequest) error {
	if !runtimeUpgradeEligible(record) || runtimeUpgradeActive(record) || record.DesiredState != DesiredStopped {
		return ErrBusy
	}
	if strings.TrimSpace(request.Size) == "" || request.ExpectedRevision == 0 {
		return ErrInvalid
	}
	return nil
}

func resourceSnapshotMatches(record PersonalEnvironment, from sandbox.DevelopmentResourceSnapshot) bool {
	cpu, memory, err := sandbox.ConfirmedAllocation(from.Resources)
	return err == nil && cpu == int64(record.CPUMillis) && memory == int64(record.MemoryMiB) &&
		from.ResourceUID != "" && from.ResourceVersion != "" && from.WorkspaceReference == record.WorkspaceReference &&
		from.WorkspaceIdentity == record.WorkspaceIdentity && from.Runtime.RunnerImage == record.Image
}

func resourceUpgradeAllowed(from sandbox.ResourceRequirements, target sandboxsettings.ResourceTemplate) bool {
	cpu, memory, err := sandbox.ConfirmedAllocation(from)
	limitCPU, limitMemory, limitErr := sandbox.ConfirmedAllocation(sandbox.ResourceRequirements{Requests: from.Limits})
	if err != nil || limitErr != nil || !validResourceUpgradeTarget(target) {
		return false
	}
	return resourcesAtLeast(target, cpu, memory, limitCPU, limitMemory) &&
		(int64(target.CPURequestMillis) > cpu || int64(target.MemoryRequestMiB) > memory ||
			int64(target.CPULimitMillis) > limitCPU || int64(target.MemoryLimitMiB) > limitMemory)
}

func validResourceUpgradeTarget(target sandboxsettings.ResourceTemplate) bool {
	return target.ID != "" && target.Name != "" && target.CPURequestMillis > 0 && target.MemoryRequestMiB > 0 &&
		target.CPULimitMillis >= target.CPURequestMillis && target.MemoryLimitMiB >= target.MemoryRequestMiB
}

func resourcesAtLeast(target sandboxsettings.ResourceTemplate, cpu, memory, limitCPU, limitMemory int64) bool {
	return int64(target.CPURequestMillis) >= cpu && int64(target.MemoryRequestMiB) >= memory &&
		int64(target.CPULimitMillis) >= limitCPU && int64(target.MemoryLimitMiB) >= limitMemory
}

func readResourceUpgradeJournal(record PersonalEnvironment) (resourceUpgradeJournal, error) {
	var journal resourceUpgradeJournal
	if err := json.Unmarshal(record.ResourceUpgradeJSON, &journal); err != nil {
		return journal, fmt.Errorf("decode resource upgrade journal: %w", err)
	}
	if !validResourceUpgradeJournal(record, journal) {
		return journal, errors.New("invalid resource upgrade journal or identity fence")
	}
	return journal, nil
}

func validResourceUpgradeJournal(record PersonalEnvironment, journal resourceUpgradeJournal) bool {
	return journal.WorkspaceReference == record.WorkspaceReference && journal.WorkspaceIdentity == record.WorkspaceIdentity &&
		journal.CatalogRevision > 0 && record.DesiredState == DesiredStopped &&
		resourceSnapshotMatches(record, journal.From) && resourceUpgradeAllowed(journal.From.Resources, journal.To)
}

// resourceUpgradeRequirements 仅替换 CPU/MEM，保留 ephemeral-storage 等原有资源约束。
func resourceUpgradeRequirements(from sandbox.ResourceRequirements, target sandboxsettings.ResourceTemplate) sandbox.ResourceRequirements {
	result := sandbox.ResourceRequirements{Requests: maps.Clone(from.Requests), Limits: maps.Clone(from.Limits)}
	result.Requests["cpu"], result.Requests["memory"] = fmt.Sprintf("%dm", target.CPURequestMillis), fmt.Sprintf("%dMi", target.MemoryRequestMiB)
	result.Limits["cpu"], result.Limits["memory"] = fmt.Sprintf("%dm", target.CPULimitMillis), fmt.Sprintf("%dMi", target.MemoryLimitMiB)
	return result
}

// resourceUpgradeCompleted 辨认最终提交已生效但响应丢失的同目标重试。
// 凭证只随 CPU/MEM 最终提交更新；之后的新规格会使旧凭证失效，不能回退配置。
func resourceUpgradeCompleted(record PersonalEnvironment, request ResourceUpgradeRequest) bool {
	if resourceUpgradeActive(record) {
		return false
	}
	var receipt resourceUpgradeJournal
	if json.Unmarshal(record.ResourceUpgradeReceiptJSON, &receipt) != nil {
		return false
	}
	return receipt.To.ID == request.Size && receipt.CatalogRevision == request.ExpectedRevision &&
		record.Size == receipt.To.ID && sandboxsettings.NormalizeTier(record.Tier) == sandboxsettings.NormalizeTier(receipt.To.Tier) &&
		record.CPUMillis == receipt.To.CPURequestMillis &&
		record.MemoryMiB == receipt.To.MemoryRequestMiB &&
		(record.CPULimitMillis == 0 || record.CPULimitMillis == receipt.To.CPULimitMillis) &&
		(record.MemoryLimitMiB == 0 || record.MemoryLimitMiB == receipt.To.MemoryLimitMiB) &&
		record.WorkspaceReference == receipt.WorkspaceReference && record.WorkspaceIdentity == receipt.WorkspaceIdentity
}

func maintenanceStatus(record PersonalEnvironment) string {
	if resourceUpgradeActive(record) {
		return StatusResizing
	}
	return StatusUpgrading
}
