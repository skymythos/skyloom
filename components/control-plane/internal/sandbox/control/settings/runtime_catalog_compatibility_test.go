package sandboxsettings_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxsettingstest"
)

func TestLegacyPayloadCannotRestoreUnavailableRuntimeDirectory(t *testing.T) {
	for _, change := range []string{"disable", "delete"} {
		t.Run(change, func(t *testing.T) {
			service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/dev:v1"))
			if err != nil {
				t.Fatal(err)
			}
			catalog, _ := service.ResolveCatalog(t.Context())
			for i := range catalog.Images {
				catalog.Images[i].Enabled = false
			}
			if change == "delete" {
				catalog.Images = []sandboxsettings.RuntimeImage{}
			}
			admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
			saved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: catalog, ExpectedRevision: catalog.Revision})
			if err != nil {
				t.Fatal(err)
			}
			legacy := sandboxsettings.CloneCatalog(saved)
			legacy.Images = nil
			legacy.Development.Disks = nil
			legacy.Development.DefaultDiskID = ""
			legacy.Workflow.ImageID, legacy.Agents.ImageID = "", ""
			resaved, err := service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: legacy, ExpectedRevision: saved.Revision})
			if err != nil || !reflect.DeepEqual(resaved.Images, saved.Images) || !reflect.DeepEqual(resaved.Development.Disks, saved.Development.Disks) {
				t.Fatalf("legacy payload restored directories: %+v, %v", resaved, err)
			}
			assertUnavailableRuntimeImages(t, service)
		})
	}
}

func TestRuntimeSectionEditsRejectUnusableCurrentReference(t *testing.T) {
	for _, section := range []string{"development-compute", "development-disk", "workflow-resource", "workflow-retention", "agents-retention"} {
		t.Run(section, func(t *testing.T) {
			service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/dev:v1"))
			if err != nil {
				t.Fatal(err)
			}
			catalog, _ := service.ResolveCatalog(t.Context())
			for i := range catalog.Images {
				catalog.Images[i].Enabled = false
			}
			admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
			catalog, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: catalog, ExpectedRevision: catalog.Revision})
			if err != nil {
				t.Fatal(err)
			}
			switch section {
			case "development-compute":
				catalog.Development.Sizes[0].CPULimitMillis += 1000
			case "development-disk":
				catalog.Development.Disks[0].CapacityGiB++
			case "workflow-resource":
				catalog.Workflow.Resources.CPULimitMillis += 1000
			case "workflow-retention":
				catalog.Workflow.MaxRetentionSeconds++
			case "agents-retention":
				catalog.Agents.MaxRetentionSeconds++
			}
			if _, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: catalog, ExpectedRevision: catalog.Revision}); !errors.Is(err, sandboxsettings.ErrInvalid) {
				t.Fatalf("changed section kept invalid reference: %v", err)
			}
		})
	}
}

func TestUnrelatedRuntimeSectionEditDoesNotRequireInvalidReference(t *testing.T) {
	service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/dev:v1"))
	if err != nil {
		t.Fatal(err)
	}
	catalog, _ := service.ResolveCatalog(t.Context())
	for i := range catalog.Images {
		if catalog.Images[i].ID == catalog.Development.DefaultImageID {
			catalog.Images[i].Enabled = false
		}
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	catalog.Workflow.MaxRetentionSeconds++
	if _, err = service.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: catalog, ExpectedRevision: catalog.Revision}); err != nil {
		t.Fatalf("unrelated disabled reference blocked valid section: %v", err)
	}
}
