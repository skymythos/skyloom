package sandboxcatalog_test

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxcatalogtest"
)

func TestSaveGeneratesDNSIDAndConnectionFactsOverrideClientClaims(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	definition := fixtureDefinition()
	if _, err = service.SaveDefinition(t.Context(), admin, sandboxcatalog.SaveDefinitionRequest{Definition: definition}); err != nil {
		t.Fatal(err)
	}
	instance := fixtureInstance("")
	instance.Name = "内建集群"
	instance.ConnectionStatus = sandboxcatalog.ConnectionMounted
	saved, err := service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: instance})
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^c[0-9a-f]{12}$`).MatchString(saved.ID) || saved.ConnectionStatus != sandboxcatalog.ConnectionUnknown {
		t.Fatalf("generated instance = %#v", saved)
	}
	stored, err := repository.GetInstance(t.Context(), saved.ID)
	if err != nil || stored.Name != "内建集群" || stored.ConnectionStatus != sandboxcatalog.ConnectionRegistered {
		t.Fatalf("stored instance = %#v, %v", stored, err)
	}
	other := fixtureInstance("other-cluster")
	other.Name = "仅登记"
	if _, err = service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: other}); err != nil {
		t.Fatal(err)
	}
	if err = service.NoteConnectionFacts(t.Context(), []string{saved.ID}); err != nil {
		t.Fatal(err)
	}
	listed, err := service.ListInstances(t.Context(), admin)
	if err != nil || len(listed) != 2 {
		t.Fatalf("listed = %#v, %v", listed, err)
	}
	byID := map[string]sandboxcatalog.ProviderInstance{}
	for _, item := range listed {
		byID[item.ID] = item
	}
	if byID[saved.ID].ConnectionStatus != sandboxcatalog.ConnectionMounted || byID["other-cluster"].ConnectionStatus != sandboxcatalog.ConnectionRegistered {
		t.Fatalf("connection facts = %#v", byID)
	}
	renamed := stored
	renamed.Name = "改名后的集群"
	renamed.ConnectionStatus = sandboxcatalog.ConnectionMounted
	kept, err := service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: renamed, ExpectedRevision: stored.Revision})
	if err != nil || kept.Name != "改名后的集群" || kept.ConnectionStatus != sandboxcatalog.ConnectionMounted {
		t.Fatalf("rename kept adapter fact = %#v, %v", kept, err)
	}
}

func TestUpdateKeepsStoredRegionWhenTheClientOmitsIt(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	definition := fixtureDefinition()
	if _, err = service.SaveDefinition(t.Context(), admin, sandboxcatalog.SaveDefinitionRequest{Definition: definition}); err != nil {
		t.Fatal(err)
	}
	instance := fixtureInstance("region-cluster")
	instance.Name = "区域集群"
	instance.Region = "cn-east"
	saved, err := service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: instance})
	if err != nil || saved.Region != "cn-east" {
		t.Fatalf("saved region = %#v, %v", saved, err)
	}
	saved.Region = ""
	saved.Name = "只改名称"
	kept, err := service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: saved, ExpectedRevision: saved.Revision})
	if err != nil || kept.Name != "只改名称" || kept.Region != "cn-east" {
		t.Fatalf("omitted region cleared history = %#v, %v", kept, err)
	}
	kept.Region = "cn-south"
	replaced, err := service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: kept, ExpectedRevision: kept.Revision})
	if err != nil || replaced.Region != "cn-south" {
		t.Fatalf("explicit region = %#v, %v", replaced, err)
	}
}

func TestAllocationWitnessBackfillsMissingRowsAndRejectsIncompleteProof(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	definition := fixtureDefinition()
	if _, err = service.SaveDefinition(t.Context(), admin, sandboxcatalog.SaveDefinitionRequest{Definition: definition}); err != nil {
		t.Fatal(err)
	}
	first := fixtureInstance("cluster-a")
	first.Name = "甲"
	second := fixtureInstance("cluster-b")
	second.Name = "乙"
	if _, err = service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: first}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: second}); err != nil {
		t.Fatal(err)
	}
	if err = service.SetAllocationWitness(staticWitness{items: []sandboxcatalog.ActiveAllocation{{ProviderInstanceID: "cluster-a", Identity: "old-env", CPUMillis: 500, MemoryMiB: 512}}}); err != nil {
		t.Fatal(err)
	}
	listed, err := service.ListInstances(t.Context(), admin)
	if err != nil {
		t.Fatal(err)
	}
	got := instanceByID(t, listed)
	if got["cluster-a"].AllocationStatus != "recorded" || got["cluster-a"].AllocatedCPUMillis != 500 || got["cluster-a"].AllocatedMemoryMiB != 512 || got["cluster-b"].AllocationStatus != "recorded" || got["cluster-b"].AllocatedCPUMillis != 0 {
		t.Fatalf("backfill = %#v", got)
	}
	if err = service.SetAllocationWitness(staticWitness{items: []sandboxcatalog.ActiveAllocation{{Unattributed: true}}}); err != nil {
		t.Fatal(err)
	}
	listed, err = service.ListInstances(t.Context(), admin)
	got = instanceByID(t, listed)
	if err != nil || got["cluster-a"].AllocationStatus != "unknown" || got["cluster-a"].AllocatedCPUMillis != 0 {
		t.Fatalf("unattributed witness = %#v, %v", got, err)
	}
	if err = service.SetAllocationWitness(staticWitness{items: []sandboxcatalog.ActiveAllocation{{ProviderInstanceID: "cluster-a", Identity: "unproven-env", CPUMillis: -1, MemoryMiB: 512}}}); err != nil {
		t.Fatal(err)
	}
	listed, err = service.ListInstances(t.Context(), admin)
	got = instanceByID(t, listed)
	if err != nil || got["cluster-a"].AllocationStatus != "unknown" || got["cluster-b"].AllocationStatus != "recorded" {
		t.Fatalf("negative quantity = %#v, %v", got, err)
	}
	service.SetAllocationWitness(staticWitness{err: errors.New("witness unavailable")})
	listed, err = service.ListInstances(t.Context(), admin)
	got = instanceByID(t, listed)
	if err != nil || got["cluster-b"].AllocationStatus != "unknown" {
		t.Fatalf("witness error = %#v, %v", got, err)
	}
}

func TestExistingLedgerDoesNotHideNegativeOrStaleQuantities(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	if _, err = service.SaveDefinition(t.Context(), admin, sandboxcatalog.SaveDefinitionRequest{Definition: fixtureDefinition()}); err != nil {
		t.Fatal(err)
	}
	first := fixtureInstance("cluster-a")
	first.Name = "甲"
	second := fixtureInstance("cluster-b")
	second.Name = "乙"
	if _, err = service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: first}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: second}); err != nil {
		t.Fatal(err)
	}
	if err = service.RecordReservation(t.Context(), "cluster-a", "env-1", 4000, 8192); err != nil {
		t.Fatal(err)
	}
	if err = service.RecordReservation(t.Context(), "cluster-b", "task-1", 100, 128); err != nil {
		t.Fatal(err)
	}
	if err = service.SetAllocationWitness(staticWitness{items: []sandboxcatalog.ActiveAllocation{
		{ProviderInstanceID: "cluster-a", Identity: "env-1", CPUMillis: -1, MemoryMiB: 512},
		{ProviderInstanceID: "cluster-b", Identity: "task-1", CPUMillis: 100, MemoryMiB: 128},
	}}); err != nil {
		t.Fatal(err)
	}
	listed, err := service.ListInstances(t.Context(), admin)
	got := instanceByID(t, listed)
	if err != nil || got["cluster-a"].AllocationStatus != "unknown" || got["cluster-a"].AllocatedCPUMillis != 0 || got["cluster-a"].AllocatedMemoryMiB != 0 || got["cluster-b"].AllocationStatus != "recorded" || got["cluster-b"].AllocatedCPUMillis != 100 {
		t.Fatalf("negative witness with existing ledger = %#v, %v", got, err)
	}
	stored, err := repository.ListReservations(t.Context())
	if err != nil || reservationQuantity(t, stored, "cluster-a", "env-1") != [2]int64{4000, 8192} {
		t.Fatalf("negative witness rewrote ledger = %#v, %v", stored, err)
	}
	if err = service.SetAllocationWitness(staticWitness{items: []sandboxcatalog.ActiveAllocation{
		{ProviderInstanceID: "cluster-a", Identity: "env-1", CPUMillis: 500, MemoryMiB: 512},
		{ProviderInstanceID: "cluster-b", Identity: "task-1", CPUMillis: 100, MemoryMiB: 128},
	}}); err != nil {
		t.Fatal(err)
	}
	listed, err = service.ListInstances(t.Context(), admin)
	got = instanceByID(t, listed)
	if err != nil || got["cluster-a"].AllocationStatus != "recorded" || got["cluster-a"].AllocatedCPUMillis != 500 || got["cluster-a"].AllocatedMemoryMiB != 512 || got["cluster-b"].AllocatedCPUMillis != 100 {
		t.Fatalf("stale ledger repair = %#v, %v", got, err)
	}
	stored, err = repository.ListReservations(t.Context())
	if err != nil || reservationQuantity(t, stored, "cluster-a", "env-1") != [2]int64{500, 512} {
		t.Fatalf("repaired ledger = %#v, %v", stored, err)
	}
}

func reservationQuantity(t *testing.T, rows []sandboxcatalog.ResourceReservation, instanceID, identity string) [2]int64 {
	t.Helper()
	for _, row := range rows {
		if row.ProviderInstanceID == instanceID && row.Identity == identity && !row.Released {
			return [2]int64{row.CPUMillis, row.MemoryMiB}
		}
	}
	t.Fatalf("reservation %s/%s not found", instanceID, identity)
	return [2]int64{}
}

func TestPersistentWorkspaceFactIgnoresClientAndProviderClaims(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	service.SetTokenKey([]byte("catalog-token-key"))
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	if _, err = service.SaveDefinition(t.Context(), admin, sandboxcatalog.SaveDefinitionRequest{Definition: fixtureDefinition()}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveDefinition(t.Context(), admin, sandboxcatalog.SaveDefinitionRequest{Definition: sandboxcatalog.ProviderDefinition{ID: sandboxcatalog.PersistentWorkspaceProviderID, Name: "Kubernetes Agent Sandbox", ProtocolVersions: fixtureDefinition().ProtocolVersions, Features: fixtureDefinition().Features, ArtifactKinds: fixtureDefinition().ArtifactKinds, Platforms: fixtureDefinition().Platforms}}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveDefinition(t.Context(), admin, sandboxcatalog.SaveDefinitionRequest{Definition: sandboxcatalog.ProviderDefinition{ID: "fusion-e2b", Name: "E2B Sandbox", ProtocolVersions: fixtureDefinition().ProtocolVersions, Features: fixtureDefinition().Features, ArtifactKinds: fixtureDefinition().ArtifactKinds, Platforms: fixtureDefinition().Platforms}}); err != nil {
		t.Fatal(err)
	}
	real := fixtureInstance("builtin-a")
	real.Name = "内建集群"
	real.ProviderID = sandboxcatalog.PersistentWorkspaceProviderID
	real.Endpoint = sandboxcatalog.PersistentWorkspaceEndpoint
	real.SupportsPersistentWorkspace = false
	savedReal, err := service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: real})
	if err != nil || !savedReal.SupportsPersistentWorkspace {
		t.Fatalf("implemented adapter fact = %#v, %v", savedReal, err)
	}
	forged := []sandboxcatalog.ProviderInstance{
		func() sandboxcatalog.ProviderInstance {
			value := fixtureInstance("remote-a")
			value.Name = "外部集群"
			value.ProviderID = sandboxcatalog.PersistentWorkspaceProviderID
			value.Endpoint = "unix:///var/run/fusion-sandbox-provider/provider.sock"
			value.SupportsPersistentWorkspace = true
			return value
		}(),
		func() sandboxcatalog.ProviderInstance {
			value := fixtureInstance("forged-prefix")
			value.Name = "伪造前缀"
			value.ProviderID = "fusion-e2b"
			value.Endpoint = "builtin://foo"
			value.SupportsPersistentWorkspace = true
			return value
		}(),
		func() sandboxcatalog.ProviderInstance {
			value := fixtureInstance("forged-builtin")
			value.Name = "未知内建"
			value.ProviderID = sandboxcatalog.PersistentWorkspaceProviderID
			value.Endpoint = "builtin://foo"
			value.SupportsPersistentWorkspace = true
			return value
		}(),
		func() sandboxcatalog.ProviderInstance {
			value := fixtureInstance("wrong-provider")
			value.Name = "端点相同"
			value.ProviderID = "agent-sandbox"
			value.Endpoint = sandboxcatalog.PersistentWorkspaceEndpoint
			value.SupportsPersistentWorkspace = true
			return value
		}(),
	}
	for _, instance := range forged {
		token := ""
		if !sandboxcatalog.BuiltinEndpoint(instance.Endpoint) {
			token = "external-token"
		}
		saved, saveErr := service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: instance, ConnectionToken: token})
		if saveErr != nil || saved.SupportsPersistentWorkspace {
			t.Fatalf("forged fact %s = %#v, %v", instance.ID, saved, saveErr)
		}
		encoded, encodeErr := json.Marshal(saved)
		if encodeErr != nil || !strings.Contains(string(encoded), `"supportsPersistentWorkspace":false`) {
			t.Fatalf("forged JSON %s = %s, %v", instance.ID, encoded, encodeErr)
		}
	}
	stored, err := repository.GetInstance(t.Context(), "remote-a")
	if err != nil || stored.SupportsPersistentWorkspace {
		t.Fatalf("stored client claim = %#v, %v", stored, err)
	}
	listed, err := service.ListInstances(t.Context(), admin)
	if err != nil {
		t.Fatal(err)
	}
	got := instanceByID(t, listed)
	if !got["builtin-a"].SupportsPersistentWorkspace || got["remote-a"].SupportsPersistentWorkspace || got["forged-prefix"].SupportsPersistentWorkspace || got["forged-builtin"].SupportsPersistentWorkspace || got["wrong-provider"].SupportsPersistentWorkspace {
		t.Fatalf("listed facts = %#v", got)
	}
}

func instanceByID(t *testing.T, values []sandboxcatalog.ProviderInstance) map[string]sandboxcatalog.ProviderInstance {
	t.Helper()
	result := map[string]sandboxcatalog.ProviderInstance{}
	for _, value := range values {
		result[value.ID] = value
	}
	return result
}
