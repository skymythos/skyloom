package developmentenvironment

import (
	"context"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxsettingstest"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestResourceUpgradeAcceptsHigherLimitsWithFixedRequests(t *testing.T) {
	from := sandbox.ResourceRequirements{Requests: map[string]string{"cpu": "2", "memory": "4Gi"}, Limits: map[string]string{"cpu": "2", "memory": "4Gi"}}
	target := sandboxsettings.ResourceTemplate{ID: "enhanced", Name: "Enhanced", CPURequestMillis: 2000, MemoryRequestMiB: 4096, CPULimitMillis: 4000, MemoryLimitMiB: 8192}
	if !resourceUpgradeAllowed(from, target) {
		t.Fatal("higher CPU/MEM limits with fixed scheduling requests must be an upgrade")
	}
	target.CPULimitMillis, target.MemoryLimitMiB = 2000, 4096
	if resourceUpgradeAllowed(from, target) {
		t.Fatal("unchanged compute resources must not count as an upgrade")
	}
}

func TestCreatePersonalEnvironmentUsesIndependentCatalogDiskCapacity(t *testing.T) {
	now := time.Now().UTC()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service := newPersonalService(t, repository, provider, &now)
	catalog := sandboxsettings.DefaultCatalog(service.image, service.image)
	catalog.Development.Disks = []sandboxsettings.DiskTemplate{{ID: "large", Name: "Large", CapacityGiB: 180}}
	catalog.Development.DefaultDiskID = "large"
	settings, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), catalog)
	if err != nil {
		t.Fatal(err)
	}
	service.resolveDevelopment = settings.ResolveDevelopment
	created, err := service.Create(t.Context(), identity.Principal{SubjectID: "disk-owner"}, CreateRequest{Name: "large-disk", Size: "enhanced"})
	if err != nil {
		t.Fatal(err)
	}
	if created.StorageGiB != 180 || provider.workspace.SizeGiB != 180 || provider.created.PersistentWorkspace.SizeGiB != 180 {
		t.Fatalf("disk selection did not reach volume and record: %+v, %+v", created, provider.workspace)
	}
	if created.CPUMillis != 2000 || created.MemoryMiB != 4096 || created.CPULimitMillis != 4000 || created.MemoryLimitMiB != 8192 {
		t.Fatalf("unexpected compute request/limit: %+v", created)
	}
	settingsCatalog, err := settings.ResolveCatalog(context.Background())
	if err != nil || settingsCatalog.Development.DefaultSizeID != "standard" {
		t.Fatalf("creation changed independent compute default: %+v, %v", settingsCatalog, err)
	}
}
