package sandboxsettings_test

import (
	"errors"
	"reflect"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxsettingstest"
)

func TestHistoricalRuntimeDirectoryProjectionPreservesStoredConfiguration(t *testing.T) {
	repository := sandboxsettingstest.NewMemoryRepository()
	legacy := sandboxsettings.DefaultCatalog("registry.example/workflow:v1", "registry.example/development:v2")
	legacy.Development.Sizes[0].DiskGiB = 120
	legacy.Development.Sizes[1].DiskGiB = 240
	legacy.UpdatedBy, legacy.UpdatedAt = "operator", timeNow()
	legacy.AgentsSectionPresent = true
	stored, err := repository.Save(t.Context(), legacy, 0)
	if err != nil {
		t.Fatal(err)
	}
	service, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultCatalog("registry.example/new:v3", "registry.example/new:v4"))
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := service.ResolveCatalog(t.Context())
	if err != nil || catalog.Revision != stored.Revision || catalog.Development.DefaultDiskID != "disk-120" || len(catalog.Development.Disks) != 2 {
		t.Fatalf("projection = %+v, %v", catalog, err)
	}
	if !reflect.DeepEqual(catalog.Serverless, legacy.Serverless) || catalog.Workflow.Resources != legacy.Workflow.Resources || catalog.Workflow.Image != legacy.Workflow.Image || catalog.Development.Sizes[0] != legacy.Development.Sizes[0] {
		t.Fatal("projection changed historical image, limits, disks or hidden configuration")
	}
	selection, err := service.ResolveDevelopment(t.Context(), "", "enhanced")
	if err != nil || selection.Resources.DiskGiB != 120 {
		t.Fatalf("compute selection changed independent default disk: %+v, %v", selection, err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	saved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: catalog, ExpectedRevision: catalog.Revision})
	if err != nil || saved.Revision != 2 || len(saved.Images) != 2 || !reflect.DeepEqual(saved.Serverless, legacy.Serverless) {
		t.Fatalf("persist migrated directory = %+v, %v", saved, err)
	}
}

func TestUnavailableRuntimeImagesKeepReferencesAndBlockNewInstances(t *testing.T) {
	for _, change := range []string{"disable", "delete", "withdraw-use"} {
		t.Run(change, func(t *testing.T) {
			service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/dev:v1"))
			if err != nil {
				t.Fatal(err)
			}
			catalog, _ := service.ResolveCatalog(t.Context())
			original := sandboxsettings.CloneCatalog(catalog)
			for index := range catalog.Images {
				catalog.Images[index].Enabled = change != "disable"
				if change == "withdraw-use" {
					catalog.Images[index].Uses = []string{}
				}
			}
			if change == "delete" {
				catalog.Images = []sandboxsettings.RuntimeImage{}
			}
			admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
			saved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: catalog, ExpectedRevision: catalog.Revision})
			if err != nil || saved.Workflow.ImageID != original.Workflow.ImageID || saved.Agents.ImageID != original.Agents.ImageID || saved.Development.DefaultImageID != original.Development.DefaultImageID {
				t.Fatalf("existing references changed: %+v, %v", saved, err)
			}
			assertUnavailableRuntimeImages(t, service)
		})
	}
}

func assertUnavailableRuntimeImages(t *testing.T, service *sandboxsettings.Service) {
	t.Helper()
	if _, err := service.ResolveDevelopment(t.Context(), "", ""); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("development resolved unavailable image: %v", err)
	}
	if _, err := service.ResolveWorkflow(t.Context(), ""); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("workflow resolved unavailable image: %v", err)
	}
	if _, err := service.ResolveAgents(t.Context(), ""); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("agents resolved unavailable image: %v", err)
	}
}

func TestRuntimeDirectoryValidatesNewReferencesAndIndependentDiskEdits(t *testing.T) {
	service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/dev:v1"))
	if err != nil {
		t.Fatal(err)
	}
	catalog, _ := service.ResolveCatalog(t.Context())
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	catalog.Images = append(catalog.Images, sandboxsettings.RuntimeImage{ID: "disabled", Name: "Disabled", Image: catalog.Workflow.Image, Uses: []string{"development", "workflow", "agents"}})
	catalog.Workflow.ImageID = "disabled"
	if _, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: catalog, ExpectedRevision: catalog.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("disabled reference saved: %v", err)
	}
	catalog, _ = service.ResolveCatalog(t.Context())
	catalog.Development.Disks = append(catalog.Development.Disks, sandboxsettings.DiskTemplate{ID: "large", Name: "Large", CapacityGiB: 180})
	catalog.Development.DefaultDiskID = "large"
	saved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: catalog, ExpectedRevision: catalog.Revision})
	if err != nil || !reflect.DeepEqual(saved.Development.Sizes, catalog.Development.Sizes) {
		t.Fatalf("independent disk save: %+v, %v", saved, err)
	}
	selection, err := service.ResolveDevelopment(t.Context(), "", "standard")
	if err != nil || selection.Resources.DiskGiB != 180 {
		t.Fatalf("selected disk did not reach creation selection: %+v, %v", selection, err)
	}
	saved.Development.Disks[0].CapacityGiB = 0
	if _, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: saved, ExpectedRevision: saved.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("zero capacity saved: %v", err)
	}
}

func TestRuntimeImageDirectoryRequiresPinnedUniqueNewAddresses(t *testing.T) {
	base := sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/dev:v1")
	sandboxsettings.HydrateRuntimeCatalog(&base)
	for _, invalid := range []sandboxsettings.RuntimeImage{
		{ID: "empty-uses", Name: "Empty", Image: "registry.example/new@sha256:" + repeat("b", 64), Enabled: true},
		{ID: "floating-tag", Name: "Tag", Image: "registry.example/new:v1", Enabled: true, Uses: []string{"development"}},
		{ID: "duplicate", Name: "Duplicate", Image: base.Images[0].Image, Enabled: true, Uses: []string{"development"}},
	} {
		next := sandboxsettings.CloneCatalog(base)
		next.Images = append(next.Images, invalid)
		if sandboxsettings.ValidImageDirectoryEdits(base, next) {
			t.Fatalf("invalid new image accepted: %+v", invalid)
		}
	}
	next := sandboxsettings.CloneCatalog(base)
	next.Images = append(next.Images, sandboxsettings.RuntimeImage{ID: "pinned", Name: "Pinned", Image: "registry.example/new@sha256:" + repeat("b", 64), Enabled: true, Uses: []string{"development"}})
	if !sandboxsettings.ValidImageDirectoryEdits(base, next) {
		t.Fatal("new pinned image and unchanged historical tags rejected")
	}
	next.Images = append(next.Images, sandboxsettings.RuntimeImage{ID: "duplicate-digest", Name: "Duplicate digest", Image: next.Images[len(next.Images)-1].Image, Uses: []string{"agents"}})
	if sandboxsettings.ValidImageDirectoryEdits(base, next) {
		t.Fatal("duplicate complete digest address accepted")
	}
}

func TestRuntimeResourceEditsRequireFixedRequests(t *testing.T) {
	service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/dev:v1"))
	if err != nil {
		t.Fatal(err)
	}
	catalog, _ := service.ResolveCatalog(t.Context())
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	catalog.Development.Sizes[0].CPURequestMillis = 3000
	catalog.Development.Sizes[0].CPULimitMillis = 4000
	if _, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: catalog, ExpectedRevision: catalog.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("variable requests saved: %v", err)
	}
	catalog.Development.Sizes[0].CPURequestMillis = sandboxsettings.RuntimeCPURequestMillis
	if _, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: catalog, ExpectedRevision: catalog.Revision}); err != nil {
		t.Fatalf("fixed requests with higher limit rejected: %v", err)
	}
}

func TestCompanionResourceTierAllowsLightweightRequestsAndPreservesCompanionDisk(t *testing.T) {
	service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultBootstrapCatalog("registry.example/runner:v1", "registry.example/dev:v1"))
	if err != nil {
		t.Fatal(err)
	}
	selection, err := service.ResolveDevelopment(t.Context(), "", "companion-slim")
	if err != nil {
		t.Fatalf("ResolveDevelopment(companion-slim) = %v", err)
	}
	if selection.Resources.Tier != sandboxsettings.TierCompanion || selection.Resources.CPURequestMillis != 250 || selection.Resources.MemoryRequestMiB != 768 || selection.Resources.DiskGiB != 10 {
		t.Fatalf("unexpected companion selection: %+v", selection.Resources)
	}

	catalog, _ := service.ResolveCatalog(t.Context())
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	catalog.Development.Sizes[0].CPURequestMillis = 120
	if _, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: catalog, ExpectedRevision: catalog.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("companion below minimum floor accepted: %v", err)
	}
	catalog, _ = service.ResolveCatalog(t.Context())
	catalog.Development.Sizes[0].Tier = "invalid-tier"
	if _, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: catalog, ExpectedRevision: catalog.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("invalid tier accepted: %v", err)
	}
}

func TestExistingCatalogSeedsCompanionTierOnceAndRespectsAdminDeletion(t *testing.T) {
	repository := sandboxsettingstest.NewMemoryRepository()
	legacy := sandboxsettings.DefaultCatalog("registry.example/workflow:v1", "registry.example/dev:v1")
	legacy.Development.Disks = []sandboxsettings.DiskTemplate{{ID: "disk-100", Name: "100 GiB", CapacityGiB: 100}}
	legacy.Development.DefaultDiskID = "disk-100"
	legacy.UpdatedBy, legacy.UpdatedAt = "operator", timeNow()
	legacy.AgentsSectionPresent = true
	if _, err := repository.Save(t.Context(), legacy, 0); err != nil {
		t.Fatal(err)
	}

	service, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultBootstrapCatalog("registry.example/workflow:v1", "registry.example/dev:v1"))
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := service.ResolveCatalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !catalog.CompanionTierSeeded || catalog.Revision != 2 || catalog.Development.DefaultSizeID != "standard" {
		t.Fatalf("seeded catalog = %+v", catalog)
	}
	if len(catalog.Development.Sizes) != 3 || catalog.Development.Sizes[0].ID != "companion-slim" || catalog.Development.Sizes[0].Tier != sandboxsettings.TierCompanion {
		t.Fatalf("seeded sizes = %+v", catalog.Development.Sizes)
	}
	if len(catalog.Development.Disks) != 1 || catalog.Development.Disks[0].ID != "disk-100" {
		t.Fatalf("disks changed unexpectedly = %+v", catalog.Development.Disks)
	}
	companionSel, err := service.ResolveDevelopment(t.Context(), "", "companion-slim")
	if err != nil || companionSel.Resources.DiskGiB != 10 {
		t.Fatalf("companion selection = %+v, %v", companionSel, err)
	}
	defaultSel, err := service.ResolveDevelopment(t.Context(), "", "")
	if err != nil || defaultSel.Resources.DiskGiB != 100 {
		t.Fatalf("default selection = %+v, %v", defaultSel, err)
	}

	// 再次初始化幂等，不重复递增 revision。
	if _, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultBootstrapCatalog("registry.example/workflow:v1", "registry.example/dev:v1")); err != nil {
		t.Fatal(err)
	}
	afterSecondBoot, err := service.ResolveCatalog(t.Context())
	if err != nil || afterSecondBoot.Revision != 2 {
		t.Fatalf("second boot changed revision: %+v, %v", afterSecondBoot, err)
	}

	// 管理员删除 companion 规格后重启不再加回。
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	afterSecondBoot.Development.Sizes = afterSecondBoot.Development.Sizes[1:]
	saved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: afterSecondBoot, ExpectedRevision: afterSecondBoot.Revision})
	if err != nil || !saved.CompanionTierSeeded || len(saved.Development.Sizes) != 2 {
		t.Fatalf("save after deleting companion = %+v, %v", saved, err)
	}
	if _, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultBootstrapCatalog("registry.example/workflow:v1", "registry.example/dev:v1")); err != nil {
		t.Fatal(err)
	}
	finalCatalog, err := service.ResolveCatalog(t.Context())
	if err != nil || len(finalCatalog.Development.Sizes) != 2 || sandboxsettings.HasCompanionResource(finalCatalog.Development.Sizes) {
		t.Fatalf("deleted companion restored on restart: %+v, %v", finalCatalog, err)
	}
}
