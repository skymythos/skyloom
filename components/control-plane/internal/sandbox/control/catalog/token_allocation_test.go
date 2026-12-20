package sandboxcatalog_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxcatalogtest"
)

func TestConnectionTokenIsWriteOnlyAndAllocationDoesNotInventZero(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	service.SetTokenKey([]byte("test-token-key"))
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	definition := fixtureDefinition()
	if _, err = service.SaveDefinition(t.Context(), admin, sandboxcatalog.SaveDefinitionRequest{Definition: definition}); err != nil {
		t.Fatal(err)
	}
	unixInstance := fixtureInstance("remote-a")
	unixInstance.Endpoint = "unix:///tmp/fusion.sock"
	if _, err = service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: unixInstance, RequireResourceBudget: true}); !errors.Is(err, sandboxcatalog.ErrInvalid) {
		t.Fatalf("missing token and budget error = %v", err)
	}
	unixInstance.Name = "远程集群"
	unixInstance.CPUBudgetMillis = 2000
	unixInstance.MemoryBudgetMiB = 4096
	unixInstance.ConnectionStatus = sandboxcatalog.ConnectionMounted
	saved, err := service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: unixInstance, ConnectionToken: "plain-token", RequireResourceBudget: true})
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID != "remote-a" || saved.Name != "远程集群" || saved.ConnectionStatus != sandboxcatalog.ConnectionUnknown || !saved.ConnectionTokenConfigured || saved.ConnectionTokenCipher != "" || saved.CredentialRef != "" || saved.AllocationStatus != "unknown" || saved.AllocatedCPUMillis != 0 {
		t.Fatalf("public instance = %#v", saved)
	}
	encoded, err := json.Marshal(saved)
	if err != nil || strings.Contains(string(encoded), "plain-token") || strings.Contains(string(encoded), "credentialRef") {
		t.Fatalf("token or credential leaked: %s", encoded)
	}
	stored, err := repository.GetInstance(t.Context(), saved.ID)
	if err != nil || stored.ConnectionTokenCipher == "" || strings.Contains(stored.ConnectionTokenCipher, "plain-token") {
		t.Fatalf("stored token = %q, %v", stored.ConnectionTokenCipher, err)
	}
	opened, err := service.OpenConnectionToken(t.Context(), saved.ID)
	if err != nil || opened != "plain-token" {
		t.Fatalf("opened token err = %v", err)
	}
	updated := unixInstance
	updated.Endpoint = "unix:///tmp/fusion-next.sock"
	kept, err := service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: updated, ExpectedRevision: saved.Revision, RequireResourceBudget: true})
	if err != nil || !kept.ConnectionTokenConfigured {
		t.Fatalf("blank token must keep the stored secret: %#v, %v", kept, err)
	}
	if err = service.RecordReservation(t.Context(), saved.ID, "env-1", 1000, 2048); err != nil {
		t.Fatal(err)
	}
	if err = service.RecordReservation(t.Context(), saved.ID, "env-1", 1500, 3072); err != nil {
		t.Fatal(err)
	}
	if err = service.RecordReservation(t.Context(), saved.ID, "task-2", 500, 512); err != nil {
		t.Fatal(err)
	}
	listed, err := service.ListInstances(t.Context(), admin)
	if err != nil || len(listed) != 1 || listed[0].AllocationStatus != "unknown" || listed[0].AllocatedCPUMillis != 0 {
		t.Fatalf("partial ledger without a witness must stay unknown: %#v, %v", listed, err)
	}
	if err = service.SetAllocationWitness(staticWitness{items: []sandboxcatalog.ActiveAllocation{{ProviderInstanceID: saved.ID, Identity: "env-1", CPUMillis: 1500, MemoryMiB: 3072}, {ProviderInstanceID: saved.ID, Identity: "task-2", CPUMillis: 500, MemoryMiB: 512}}}); err != nil {
		t.Fatal(err)
	}
	listed, err = service.ListInstances(t.Context(), admin)
	if err != nil || listed[0].AllocationStatus != "recorded" || listed[0].AllocatedCPUMillis != 2000 || listed[0].AllocatedMemoryMiB != 3584 {
		t.Fatalf("allocation = %#v, %v", listed, err)
	}
	if err = service.ReleaseReservation(t.Context(), saved.ID, "task-2"); err != nil {
		t.Fatal(err)
	}
	if err = service.SetAllocationWitness(staticWitness{items: []sandboxcatalog.ActiveAllocation{{ProviderInstanceID: saved.ID, Identity: "env-1", CPUMillis: 1500, MemoryMiB: 3072}}}); err != nil {
		t.Fatal(err)
	}
	listed, err = service.ListInstances(t.Context(), admin)
	if err != nil || listed[0].AllocationStatus != "recorded" || listed[0].AllocatedCPUMillis != 1500 || listed[0].AllocatedMemoryMiB != 3072 {
		t.Fatalf("released allocation = %#v, %v", listed, err)
	}
	storedStatus, err := repository.GetInstance(t.Context(), saved.ID)
	if err != nil || storedStatus.ConnectionStatus != sandboxcatalog.ConnectionRegistered {
		t.Fatalf("client cannot declare mounted: %#v, %v", storedStatus, err)
	}
	generated, err := service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: sandboxcatalog.ProviderInstance{ProviderID: definition.ID, Endpoint: "builtin://agent-sandbox", ProtocolVersions: unixInstance.ProtocolVersions, Features: unixInstance.Features, ArtifactKinds: unixInstance.ArtifactKinds, Platforms: unixInstance.Platforms, RunnerAccessModes: unixInstance.RunnerAccessModes, State: sandboxcatalog.InstanceEnabled, Capacity: sandboxcatalog.CapacityAvailable}, RequireResourceBudget: true, ConnectionToken: ""})
	if err == nil || generated.ID != "" {
		t.Fatalf("builtin HTTP budget must be required, got %#v %v", generated, err)
	}
}

type staticWitness struct {
	items []sandboxcatalog.ActiveAllocation
	err   error
}

func (witness staticWitness) ListActiveAllocations(context.Context) ([]sandboxcatalog.ActiveAllocation, error) {
	if witness.err != nil {
		return nil, witness.err
	}
	return append([]sandboxcatalog.ActiveAllocation(nil), witness.items...), nil
}

func TestConfiguredRuntimeKeepsPlatformClusterOutsideWorkspaceAllowList(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	definition := fixtureDefinition()
	local := fixtureInstance("fusion-agent-sandbox-local")
	other := fixtureInstance("other-cluster")
	template := fixtureTemplate()
	if err = service.Bootstrap(t.Context(), definition, local, template, []string{"workspace-a"}); err != nil {
		t.Fatal(err)
	}
	other.ID = "other-cluster"
	if _, err = service.SaveInstance(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}, sandboxcatalog.SaveInstanceRequest{Instance: other}); err != nil {
		t.Fatal(err)
	}
	policy, err := repository.GetPolicy(t.Context(), "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	policy.AllowedInstances = []string{"other-cluster"}
	policy.DefaultInstanceID = "other-cluster"
	if _, err = service.SavePolicy(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}, sandboxcatalog.SavePolicyRequest{Policy: policy, ExpectedRevision: policy.Revision}); err != nil {
		t.Fatal(err)
	}
	selection, err := service.ResolveConfiguredRuntime(t.Context(), sandboxcatalog.MatchRequest{WorkspaceID: "workspace-a", InstanceID: local.ID, Platform: "linux/arm64"}, sandboxcatalog.TemplateRef{ID: template.ID, Version: template.Version})
	if err != nil || selection.InstanceID != local.ID {
		t.Fatalf("platform cluster excluded by workspace allow-list: %#v, %v", selection, err)
	}
}
