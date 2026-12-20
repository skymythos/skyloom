package developmentenvironment

import (
	"context"
	"errors"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxsettingstest"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type recordingConnectorDisabler struct {
	calls   int
	userID  string
	reason  string
	failErr error
}

func (r *recordingConnectorDisabler) DisableForWorkstation(_ context.Context, userID, reason string) error {
	r.calls++
	r.userID = userID
	r.reason = reason
	return r.failErr
}

func TestCreateCompanionEnvironmentAppliesLightweightDefaultsAndRejectsMismatch(t *testing.T) {
	now := time.Now().UTC()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service := newPersonalService(t, repository, provider, &now)
	settingsService, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultBootstrapCatalog(service.image, service.image))
	if err != nil {
		t.Fatal(err)
	}
	service.resolveDevelopment = settingsService.ResolveDevelopment
	service.resolveResourceCatalog = settingsService.ResolveCatalog

	owner := identity.Principal{SubjectID: "companion-user"}
	if _, err := service.Create(t.Context(), owner, CreateRequest{Name: "bad", Size: "standard", Tier: TierCompanion}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mismatched tier/size err = %v, want ErrInvalid", err)
	}
	if _, err := service.Create(t.Context(), owner, CreateRequest{Name: "bad-tier", Size: "standard", Tier: "unknown"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid tier err = %v, want ErrInvalid", err)
	}

	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "light-cloud", Tier: TierCompanion})
	if err != nil {
		t.Fatalf("Create companion = %v", err)
	}
	if created.Tier != TierCompanion || created.Size != "companion-slim" || created.StorageGiB != 10 || created.CPUMillis != 250 || created.MemoryMiB != 768 {
		t.Fatalf("unexpected companion environment: %+v", created)
	}
	if created.IdleTimeoutMinutes == nil || *created.IdleTimeoutMinutes != 30 {
		t.Fatalf("companion default idle timeout = %v, want 30", created.IdleTimeoutMinutes)
	}
	if !hasRuntimeEnvironment(provider.created.Bootstrap.Runtime.Env, "FUSION_COMPANION_TIER", TierCompanion) {
		t.Fatalf("missing FUSION_COMPANION_TIER env in %+v", provider.created.Bootstrap.Runtime.Env)
	}
	tier, err := service.PersonalEnvironmentTier(t.Context(), owner.SubjectID)
	if err != nil || tier != TierCompanion {
		t.Fatalf("PersonalEnvironmentTier = (%q, %v), want companion", tier, err)
	}
}

func TestUpgradeCompanionToWorkstationPreservesPVCAndDisablesConnector(t *testing.T) {
	now := time.Now().UTC()
	repository := newMemoryPersonalEnvironmentRepository()
	p := &resourceUpgradeProvider{personalFakeProvider: &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}}
	service := newPersonalService(t, repository, p.personalFakeProvider, &now)
	service.provider = p
	disabler := &recordingConnectorDisabler{}
	service.WithConnectorDisabler(disabler)
	settingsService, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultBootstrapCatalog(service.image, service.image))
	if err != nil {
		t.Fatal(err)
	}
	service.resolveDevelopment = settingsService.ResolveDevelopment
	service.resolveResourceCatalog = settingsService.ResolveCatalog

	owner := identity.Principal{SubjectID: "upgrade-owner"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "my-companion", Tier: TierCompanion})
	if err != nil {
		t.Fatal(err)
	}
	p.snapshot = sandbox.DevelopmentResourceSnapshot{
		Resources:          p.created.Resources,
		ResourceUID:        "sandbox-uid",
		ResourceVersion:    "1",
		WorkspaceReference: created.WorkspaceReference,
		WorkspaceIdentity:  p.workspaceStatus.Identity,
		Runtime:            sandbox.DevelopmentRuntimeImages{RunnerImage: p.created.Bootstrap.Runtime.Image},
	}
	if _, err = service.Stop(t.Context(), owner, created.ID); err != nil {
		t.Fatalf("Stop before upgrade = %v", err)
	}
	p.status.Phase = sandbox.PhaseSucceeded

	plan, err := service.PlanResourceUpgrade(t.Context(), owner, created.ID)
	if err != nil {
		t.Fatalf("PlanResourceUpgrade = %v", err)
	}
	if len(plan.Sizes) < 2 {
		t.Fatalf("expected workstation upgrade sizes in %+v", plan.Sizes)
	}

	upgraded, err := service.UpgradeResources(t.Context(), owner, ResourceUpgradeRequest{
		ID:               created.ID,
		Size:             "standard",
		ExpectedRevision: plan.CatalogRevision,
	})
	if err != nil {
		t.Fatalf("UpgradeResources = %v", err)
	}
	if upgraded.Tier != TierWorkstation || upgraded.Size != "standard" || upgraded.WorkspaceReference != created.WorkspaceReference {
		t.Fatalf("unexpected upgraded workstation: %+v", upgraded)
	}
	if disabler.calls != 1 || disabler.userID != owner.SubjectID || disabler.reason != "upgraded_to_workstation" {
		t.Fatalf("expected connector disabler call, got %+v", disabler)
	}
}
