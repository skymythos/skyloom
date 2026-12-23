package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxsettingstest"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type resourceUpgradeProvider struct {
	*personalFakeProvider
	snapshot    sandbox.DevelopmentResourceSnapshot
	inspectErr  error
	resizeErr   error
	afterResize func()
	resizeCount int
}

type resourceCommitResponseLost struct{ PersonalEnvironmentRepository }

func (r resourceCommitResponseLost) SavePersonalEnvironmentResourceUpgrade(ctx context.Context, value PersonalEnvironment, expected uint64) (PersonalEnvironment, error) {
	_, err := r.PersonalEnvironmentRepository.SavePersonalEnvironmentResourceUpgrade(ctx, value, expected)
	if err != nil {
		return PersonalEnvironment{}, err
	}
	return PersonalEnvironment{}, errors.New("commit response lost")
}

func (p *resourceUpgradeProvider) InspectDevelopmentResources(context.Context, sandbox.Handle) (sandbox.DevelopmentResourceSnapshot, error) {
	return p.snapshot, p.inspectErr
}

func (p *resourceUpgradeProvider) ResizeDevelopmentResources(_ context.Context, _ sandbox.Handle, _ sandbox.DevelopmentResourceSnapshot, target sandbox.ResourceRequirements) error {
	p.resizeCount++
	if p.resizeErr != nil {
		return p.resizeErr
	}
	p.snapshot.Resources = target
	if p.afterResize != nil {
		p.afterResize()
	}
	return nil
}

func resourceUpgradeFixture(t *testing.T) (*Service, *memoryPersonalEnvironmentRepository, *resourceUpgradeProvider, identity.Principal, Environment) {
	t.Helper()
	now := time.Now().UTC()
	repository := newMemoryPersonalEnvironmentRepository()
	p := &resourceUpgradeProvider{personalFakeProvider: &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}}
	service := newPersonalService(t, repository, p.personalFakeProvider, &now)
	service.provider = p
	owner := identity.Principal{SubjectID: "user-a"}
	environment, err := service.Create(t.Context(), owner, CreateRequest{Name: "machine", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	p.snapshot = sandbox.DevelopmentResourceSnapshot{Resources: p.created.Resources, ResourceUID: "sandbox-uid", ResourceVersion: "1", WorkspaceReference: environment.WorkspaceReference, WorkspaceIdentity: p.workspaceStatus.Identity, Runtime: sandbox.DevelopmentRuntimeImages{RunnerImage: p.created.Bootstrap.Runtime.Image}}
	service.resolveResourceCatalog = func(context.Context) (sandboxsettings.Catalog, error) {
		var catalog sandboxsettings.Catalog
		catalog.Revision = 5
		catalog.Development.Sizes = []sandboxsettings.ResourceTemplate{
			{ID: "enhanced", Name: "增强型", CPURequestMillis: 4000, MemoryRequestMiB: 8192, CPULimitMillis: 4000, MemoryLimitMiB: 8192},
			{ID: "cpu-only", Name: "CPU", CPURequestMillis: 4000, MemoryRequestMiB: 4096, CPULimitMillis: 4000, MemoryLimitMiB: 4096},
			{ID: "memory-only", Name: "MEM", CPURequestMillis: 2000, MemoryRequestMiB: 8192, CPULimitMillis: 2000, MemoryLimitMiB: 8192},
			{ID: "memory-down", Name: "降内存", CPURequestMillis: 4000, MemoryRequestMiB: 2048, CPULimitMillis: 4000, MemoryLimitMiB: 2048},
			{ID: "standard", Name: "标准型", CPURequestMillis: 2000, MemoryRequestMiB: 4096, CPULimitMillis: 2000, MemoryLimitMiB: 4096},
		}
		return catalog, nil
	}
	return service, repository, p, owner, environment
}

func upgradeRequest(environment Environment) ResourceUpgradeRequest {
	return ResourceUpgradeRequest{ID: environment.ID, Size: "enhanced", ExpectedRevision: 5}
}

// 运行中可看计划，但只接受四维不降配且实际增加 CPU/MEM 的候选。
func TestResourceUpgradePlanUsesActualResourcesAndAllowsIndependentIncreases(t *testing.T) {
	service, _, provider, owner, environment := resourceUpgradeFixture(t)
	plan, err := service.PlanResourceUpgrade(t.Context(), owner, environment.ID)
	if err != nil || !plan.RequiresStop || plan.UpgradeInProgress || plan.CatalogRevision != 5 || len(plan.Sizes) != 3 {
		t.Fatalf("plan=%+v err=%v", plan, err)
	}
	provider.snapshot.Resources.Limits["cpu"] = "6"
	plan, err = service.PlanResourceUpgrade(t.Context(), owner, environment.ID)
	if err != nil || len(plan.Sizes) != 0 {
		t.Fatalf("lower limits offered: %+v %v", plan, err)
	}
}

func TestResourceUpgradePlanDisplaysLimitsAndPreservesRequestFields(t *testing.T) {
	for _, scenario := range []struct {
		name   string
		limits map[string]string
		cpu    int
		memory int
	}{
		{"actual-limits", map[string]string{"cpu": "3", "memory": "6Gi"}, 3000, 6144},
		{"historical-no-limits", nil, 2000, 4096},
		{"historical-partial-limits", map[string]string{"memory": "6Gi"}, 2000, 6144},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			service, _, provider, owner, environment := resourceUpgradeFixture(t)
			provider.snapshot.Resources.Limits = scenario.limits
			service.resolveResourceCatalog = func(context.Context) (sandboxsettings.Catalog, error) {
				catalog := sandboxsettings.DefaultCatalog("runner:v1", "dev:v1")
				catalog.Revision = 5
				return catalog, nil
			}
			plan, err := service.PlanResourceUpgrade(t.Context(), owner, environment.ID)
			if err != nil || plan.CurrentCPULimitMillis != scenario.cpu || plan.CurrentMemoryLimitMiB != scenario.memory || plan.CurrentCPUMillis != 2000 || plan.CurrentMemoryMiB != 4096 {
				t.Fatalf("plan=%+v err=%v", plan, err)
			}
			if scenario.name == "actual-limits" && (len(plan.Sizes) != 1 || plan.Sizes[0].CPURequestMillis != 2000 || plan.Sizes[0].CPULimitMillis != 4000 || plan.Sizes[0].MemoryLimitMiB != 8192) {
				t.Fatalf("same-request upgrade target=%+v", plan.Sizes)
			}
		})
	}
}

func TestResourceUpgradePreservesIdentityAndUsesNewAllocationOnStart(t *testing.T) {
	service, repository, provider, owner, environment := resourceUpgradeFixture(t)
	if _, err := service.Stop(t.Context(), owner, environment.ID); err != nil {
		t.Fatal(err)
	}
	before, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	value, err := service.UpgradeResources(t.Context(), owner, upgradeRequest(environment))
	if err != nil || value.Size != "enhanced" || value.CPUMillis != 4000 || value.MemoryMiB != 8192 || value.DesiredState != DesiredStopped || value.Status != StatusStopped || value.Ready {
		t.Fatalf("upgraded=%+v err=%v", value, err)
	}
	after, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if after.WorkspaceIdentity != before.WorkspaceIdentity || after.WorkspaceReference != before.WorkspaceReference || after.WorkspaceSizeGiB != before.WorkspaceSizeGiB || after.Handle != before.Handle || after.Image != before.Image || after.RuntimeRevision != before.RuntimeRevision || !reflect.DeepEqual(after.AgentCLIPlanJSON, before.AgentCLIPlanJSON) || provider.createCount != 1 || provider.deleteWorkspaceCount != 0 {
		t.Fatal("resource upgrade changed identity, image, data or runtime configuration")
	}
	if provider.snapshot.Resources.Requests["ephemeral-storage"] != "8Gi" {
		t.Fatal("ephemeral storage changed")
	}
	handle, _ := decodeHandle(after.Handle)
	handle.ProviderInstanceID = "test-cluster"
	encoded, _ := json.Marshal(handle)
	after.Handle = string(encoded)
	repository.values[owner.SubjectID] = after
	service.reserveResources = func(_ context.Context, cluster, id string, cpu, memory int64) error {
		if cluster != "test-cluster" || id != after.ID || cpu != 4000 || memory != 8192 {
			t.Fatal("start used stale resource allocation")
		}
		return errors.New("capacity unavailable")
	}
	if _, err = service.Start(t.Context(), owner, environment.ID); err == nil || provider.startCount != 0 {
		t.Fatal("capacity failure allowed runtime start")
	}
}

// 资源修改已成功而 PG 提交失败：保留旧权威快照和 journal，启动被拒绝，再次调用同目标完成。
func TestResourceUpgradeCommitFailureIsRecoverableAndFencesOtherActions(t *testing.T) {
	service, repository, provider, owner, environment := resourceUpgradeFixture(t)
	provider.snapshot.Resources.Limits = map[string]string{"cpu": "3", "memory": "6Gi"}
	if _, err := service.Stop(t.Context(), owner, environment.ID); err != nil {
		t.Fatal(err)
	}
	provider.afterResize = func() { repository.saveConflictsRemaining = 1 }
	if _, err := service.UpgradeResources(t.Context(), owner, upgradeRequest(environment)); !errors.Is(err, ErrPersonalEnvironmentRevisionConflict) {
		t.Fatal(err)
	}
	record, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if !resourceUpgradeActive(record) || record.CPUMillis != 2000 {
		t.Fatal("lost durable source or journal")
	}
	assertResourceUpgradeBusy(t, service, owner, environment)
	service.resolveResourceCatalog = func(context.Context) (sandboxsettings.Catalog, error) {
		return sandboxsettings.Catalog{}, errors.New("catalog unavailable")
	}
	plan, err := service.PlanResourceUpgrade(t.Context(), owner, environment.ID)
	if err != nil || !plan.UpgradeInProgress || plan.TargetSize != "enhanced" || plan.CatalogRevision != 5 || plan.CurrentCPULimitMillis != 3000 || plan.CurrentMemoryLimitMiB != 6144 {
		t.Fatalf("resume plan=%+v %v", plan, err)
	}
	provider.afterResize = nil
	result, err := service.UpgradeResources(t.Context(), owner, upgradeRequest(environment))
	if err != nil || result.CPUMillis != 4000 || result.Status != StatusStopped {
		t.Fatalf("resume=%+v %v", result, err)
	}
}

func assertResourceUpgradeBusy(t *testing.T, service *Service, owner identity.Principal, environment Environment) {
	t.Helper()
	for name, action := range map[string]func() (Environment, error){
		"start":  func() (Environment, error) { return service.Start(t.Context(), owner, environment.ID) },
		"stop":   func() (Environment, error) { return service.Stop(t.Context(), owner, environment.ID) },
		"delete": func() (Environment, error) { return service.Delete(t.Context(), owner, environment.ID) },
		"image":  func() (Environment, error) { return service.UpgradeRuntime(t.Context(), owner, environment.ID) },
	} {
		if _, err := action(); !errors.Is(err, ErrBusy) {
			t.Fatalf("%s during resource upgrade: %v", name, err)
		}
	}
	value, err := service.Get(t.Context(), owner)
	if err != nil || value.Status != StatusResizing || value.Ready {
		t.Fatalf("maintenance describe=%+v %v", value, err)
	}
}

func TestResourceUpgradeRejectsInvalidOrStaleRequestsBeforeMutation(t *testing.T) {
	for _, scenario := range []string{"running", "foreign", "downgrade", "same", "missing-size", "revision", "inspect-failed", "drift", "pvc-replaced", "journal-save"} {
		t.Run(scenario, func(t *testing.T) {
			service, repository, provider, owner, environment := resourceUpgradeFixture(t)
			request := upgradeRequest(environment)
			if scenario != "running" {
				if _, err := service.Stop(t.Context(), owner, environment.ID); err != nil {
					t.Fatal(err)
				}
			}
			switch scenario {
			case "foreign":
				owner.SubjectID = "user-b"
			case "downgrade":
				request.Size = "memory-down"
			case "same":
				request.Size = "standard"
			case "missing-size":
				request.Size = "removed"
			case "revision":
				request.ExpectedRevision++
			case "inspect-failed":
				provider.inspectErr = errors.New("runtime unavailable")
			case "drift":
				provider.snapshot.Resources.Requests["cpu"] = "3"
			case "pvc-replaced":
				provider.workspaceStatus.Identity = "replacement"
			case "journal-save":
				repository.saveConflictsRemaining = 1
			}
			if _, err := service.UpgradeResources(t.Context(), owner, request); err == nil || provider.resizeCount != 0 {
				t.Fatalf("unexpected mutation for %s: %v", scenario, err)
			}
		})
	}
}

// 最终 UPDATE 已提交、响应丢失：目录随后改变也不能把同一次操作重试误判为降配。
func TestResourceUpgradeAppliedCommitResponseLossReturnsCompletedRetry(t *testing.T) {
	service, repository, provider, owner, environment := resourceUpgradeFixture(t)
	if _, err := service.Stop(t.Context(), owner, environment.ID); err != nil {
		t.Fatal(err)
	}
	service.repository = resourceCommitResponseLost{repository}
	if _, err := service.UpgradeResources(t.Context(), owner, upgradeRequest(environment)); err == nil {
		t.Fatal("expected response loss")
	}
	record := repository.values[owner.SubjectID]
	if resourceUpgradeActive(record) || !resourceUpgradeCompleted(record, upgradeRequest(environment)) {
		t.Fatal("completion receipt was not committed atomically")
	}
	service.resolveResourceCatalog = func(context.Context) (sandboxsettings.Catalog, error) {
		return sandboxsettings.Catalog{}, errors.New("catalog changed")
	}
	result, err := service.UpgradeResources(t.Context(), owner, upgradeRequest(environment))
	if err != nil || result.CPUMillis != 4000 || result.Status != StatusStopped || provider.resizeCount != 1 {
		t.Fatalf("completed retry=%+v %v patches=%d", result, err, provider.resizeCount)
	}
	request := upgradeRequest(environment)
	request.Size = "different"
	if resourceUpgradeCompleted(record, request) {
		t.Fatal("completion receipt matched another target")
	}
}

// journal 已登记后，目标变更、目录失效和损坏记录都不能绕过原操作身份。
func TestResourceUpgradeJournalRejectsChangedTargetsAndCorruption(t *testing.T) {
	service, repository, provider, owner, environment := resourceUpgradeFixture(t)
	if _, err := service.Stop(t.Context(), owner, environment.ID); err != nil {
		t.Fatal(err)
	}
	provider.resizeErr = errors.New("PATCH result unknown")
	request := upgradeRequest(environment)
	if _, err := service.UpgradeResources(t.Context(), owner, request); err == nil {
		t.Fatal("expected unknown result")
	}
	request.Size = "cpu-only"
	if _, err := service.UpgradeResources(t.Context(), owner, request); !errors.Is(err, ErrResourceUpgradePlanChanged) {
		t.Fatal(err)
	}
	for _, raw := range []string{`{broken`, `{}`} {
		record := repository.values[owner.SubjectID]
		record.ResourceUpgradeJSON = json.RawMessage(raw)
		repository.values[owner.SubjectID] = record
		if _, err := service.PlanResourceUpgrade(t.Context(), owner, environment.ID); err == nil {
			t.Fatal("invalid journal offered a target")
		}
		if _, err := service.UpgradeResources(t.Context(), owner, upgradeRequest(environment)); err == nil {
			t.Fatal("invalid journal applied")
		}
	}
	if provider.resizeCount != 1 {
		t.Fatal("changed or corrupt journal reached runtime")
	}
}

func TestResourceUpgradePlanFailsClosedOnMissingAuthority(t *testing.T) {
	for _, scenario := range []string{"foreign", "image-upgrade", "provider-unavailable", "runtime-read-failed", "invalid-limits", "catalog-unavailable", "catalog-read-failed"} {
		t.Run(scenario, func(t *testing.T) {
			service, repository, provider, owner, environment := resourceUpgradeFixture(t)
			switch scenario {
			case "foreign":
				owner.SubjectID = "another-user"
			case "image-upgrade":
				record := repository.values[owner.SubjectID]
				record.ObservedState = StatusUpgrading
				repository.values[owner.SubjectID] = record
			case "provider-unavailable":
				service.provider = provider.personalFakeProvider
			case "runtime-read-failed":
				provider.inspectErr = errors.New("runtime read unavailable")
			case "invalid-limits":
				provider.snapshot.Resources.Limits["cpu"] = "invalid"
			case "catalog-unavailable":
				service.resolveResourceCatalog = nil
			case "catalog-read-failed":
				service.resolveResourceCatalog = func(context.Context) (sandboxsettings.Catalog, error) {
					return sandboxsettings.Catalog{}, errors.New("catalog read unavailable")
				}
			}
			if _, err := service.PlanResourceUpgrade(t.Context(), owner, environment.ID); err == nil {
				t.Fatal("missing authority was treated as available")
			}
			if provider.resizeCount != 0 {
				t.Fatal("plan performed resource mutation")
			}
		})
	}
}

func TestPersonalEnvironmentReportsLimitsWhileAccountingUsesRequests(t *testing.T) {
	now := time.Now().UTC()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service := newPersonalService(t, repository, provider, &now)
	service.mountedInstanceID = "cluster-a"
	catalog := sandboxsettings.DefaultCatalog(service.image, service.image)
	catalog.Development.ClusterIDs = []string{"cluster-a"}
	catalog.Development.ClusterID = "cluster-a"
	catalog.Development.Sizes = []sandboxsettings.ResourceTemplate{
		{ID: "standard", Name: "标准型", CPURequestMillis: 2000, MemoryRequestMiB: 4096, CPULimitMillis: 4000, MemoryLimitMiB: 16384},
	}
	settings, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), catalog)
	if err != nil {
		t.Fatal(err)
	}
	service.resolveDevelopment = settings.ResolveDevelopment
	owner := identity.Principal{SubjectID: "limit-owner"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "limit-machine", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if created.CPUMillis != 2000 || created.MemoryMiB != 4096 || created.CPULimitMillis != 4000 || created.MemoryLimitMiB != 16384 {
		t.Fatalf("created=%+v", created)
	}
	loaded, err := service.Get(t.Context(), owner)
	if err != nil || loaded.CPULimitMillis != 4000 || loaded.MemoryLimitMiB != 16384 || loaded.CPUMillis != 2000 || loaded.MemoryMiB != 4096 {
		t.Fatalf("get=%+v err=%v", loaded, err)
	}
	allocations, err := service.ActiveResourceAllocations(t.Context())
	if err != nil || len(allocations) != 1 || allocations[0].CPUMillis != 2000 || allocations[0].MemoryMiB != 4096 {
		t.Fatalf("allocations=%+v err=%v", allocations, err)
	}
}

func TestResourceUpgradeCommitsNewLimitsWithFixedRequestsAndDetectsSameRequestCompletion(t *testing.T) {
	service, repository, provider, owner, environment := resourceUpgradeFixture(t)
	if _, err := service.Stop(t.Context(), owner, environment.ID); err != nil {
		t.Fatal(err)
	}
	service.resolveResourceCatalog = func(context.Context) (sandboxsettings.Catalog, error) {
		var catalog sandboxsettings.Catalog
		catalog.Revision = 6
		catalog.Development.Sizes = []sandboxsettings.ResourceTemplate{
			{ID: "boost", Name: "高限", CPURequestMillis: 2000, MemoryRequestMiB: 4096, CPULimitMillis: 4000, MemoryLimitMiB: 16384},
			{ID: "boost-other", Name: "超高限", CPURequestMillis: 2000, MemoryRequestMiB: 4096, CPULimitMillis: 8000, MemoryLimitMiB: 16384},
		}
		return catalog, nil
	}
	req := ResourceUpgradeRequest{ID: environment.ID, Size: "boost", ExpectedRevision: 6}
	upgraded, err := service.UpgradeResources(t.Context(), owner, req)
	if err != nil || upgraded.CPUMillis != 2000 || upgraded.MemoryMiB != 4096 || upgraded.CPULimitMillis != 4000 || upgraded.MemoryLimitMiB != 16384 || provider.resizeCount != 1 {
		t.Fatalf("upgraded=%+v err=%v resizes=%d", upgraded, err, provider.resizeCount)
	}
	loaded, err := service.Get(t.Context(), owner)
	if err != nil || loaded.CPULimitMillis != 4000 || loaded.MemoryLimitMiB != 16384 {
		t.Fatalf("get=%+v err=%v", loaded, err)
	}
	record := repository.values[owner.SubjectID]
	if !resourceUpgradeCompleted(record, req) {
		t.Fatal("expected completion receipt match")
	}
	record.CPULimitMillis = 8000
	if resourceUpgradeCompleted(record, req) {
		t.Fatal("completion receipt ignored differing CPU limit")
	}
}

func TestLegacyRecordLimitsEnrichedFromProviderAndFallbackOnFailure(t *testing.T) {
	for _, scenario := range []string{"running-enriched", "stopped-enriched", "inspect-failed", "no-resizer"} {
		t.Run(scenario, func(t *testing.T) {
			service, repository, provider, owner, _ := resourceUpgradeFixture(t)
			record := repository.values[owner.SubjectID]
			record.CPULimitMillis = 0
			record.MemoryLimitMiB = 0
			if scenario == "stopped-enriched" {
				record.DesiredState = DesiredStopped
				record.ObservedState = StatusStopped
			}
			repository.values[owner.SubjectID] = record
			provider.snapshot.Resources.Limits = map[string]string{"cpu": "4", "memory": "16Gi"}
			switch scenario {
			case "inspect-failed":
				provider.inspectErr = errors.New("inspect unavailable")
			case "no-resizer":
				service.provider = provider.personalFakeProvider
			}
			got, err := service.Get(t.Context(), owner)
			if err != nil {
				t.Fatal(err)
			}
			wantCPU, wantMemory := 2000, 4096
			if scenario == "running-enriched" || scenario == "stopped-enriched" {
				wantCPU, wantMemory = 4000, 16384
			}
			if got.CPULimitMillis != wantCPU || got.MemoryLimitMiB != wantMemory {
				t.Fatalf("scenario=%s got=%d/%d want=%d/%d", scenario, got.CPULimitMillis, got.MemoryLimitMiB, wantCPU, wantMemory)
			}
		})
	}
}

func TestPersonalEnvironmentValidateRejectsInvalidResourceLimits(t *testing.T) {
	now := time.Now().UTC()
	base := PersonalEnvironment{
		ID: "env-1", UserID: "user-1", Handle: "{}", Name: "dev", Size: "standard",
		Image: "registry.example/dev@sha256:" + string(make([]byte, 64)), ImageTemplateID: "ubuntu",
		OperatingSystem: "linux", CPUMillis: 2000, MemoryMiB: 4096, RuntimeRevision: "1",
		TemplateRef: "ref", ManagedServicesJSON: json.RawMessage("[]"), AgentCLIPlanJSON: json.RawMessage("{}"),
		AgentCLIStatusesJSON: json.RawMessage("[]"), WorkspaceReference: "pvc", WorkspaceIdentity: "uid",
		WorkspaceSizeGiB: 50, DesiredState: DesiredRunning, ObservedState: DesiredRunning,
		LastActivityAt: now, BackupStatus: BackupDisabled, LegacyMigrationStatus: LegacyMigrationNotApplicable,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := base.validateForCreate(); err != nil {
		t.Fatalf("zero legacy limits should pass: %v", err)
	}
	for _, mutate := range []func(*PersonalEnvironment){
		func(v *PersonalEnvironment) { v.CPULimitMillis = -1 },
		func(v *PersonalEnvironment) { v.CPULimitMillis = 1000 },
		func(v *PersonalEnvironment) { v.MemoryLimitMiB = -1 },
		func(v *PersonalEnvironment) { v.MemoryLimitMiB = 2048 },
	} {
		candidate := base
		mutate(&candidate)
		if err := candidate.validateForCreate(); !errors.Is(err, ErrPersonalEnvironmentInvalid) {
			t.Fatalf("expected ErrPersonalEnvironmentInvalid for %+v, got %v", candidate, err)
		}
	}
}

func TestResourceUpgradePlanReturnsConflictWhenSnapshotMismatches(t *testing.T) {
	service, _, provider, owner, environment := resourceUpgradeFixture(t)
	provider.snapshot.Runtime.RunnerImage = "registry.example/different@sha256:00"
	_, err := service.PlanResourceUpgrade(t.Context(), owner, environment.ID)
	if !errors.Is(err, ErrResourceUpgradePlanChanged) {
		t.Fatalf("expected ErrResourceUpgradePlanChanged on mismatched runtime image, got %v", err)
	}
}
