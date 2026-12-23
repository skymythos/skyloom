package employee

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestSaveMCPToolPoliciesPreservesLegacyUpdatesAndExplicitReset(t *testing.T) {
	service, _ := newAvatarService()
	p := iam.Principal{SubjectID: "alice"}
	ref := CapabilityRef{Kind: "mcp", Name: "a", AssetID: "asset", Version: "1.0.0", Digest: "digest"}
	const key = "mcp/asset@1.0.0"
	request := SaveRequest{EmployeeID: "employee", ExpectedRevision: 1, DisplayName: "审阅员", Configuration: Configuration{
		Instructions: "review", Capabilities: []CapabilityRef{ref}, MCPToolPolicies: map[string]map[string]string{key: {"inspect": "ask"}},
	}}
	save := func(id string) Configuration {
		t.Helper()
		saved, err := service.Save(t.Context(), p, id, request)
		if err != nil {
			t.Fatal(err)
		}
		request.ExpectedRevision = saved.Revision
		return *saved.Configuration
	}
	first := save("with-policy")
	request.Configuration.MCPToolPolicies[key]["inspect"] = "allow"
	request.Configuration.MCPToolPolicies = nil
	replay := request
	if got := save("old-client").MCPToolPolicies[key]["inspect"]; got != "ask" {
		t.Fatalf("lost rule: %q", got)
	}
	replay.Configuration.MCPToolPolicies = map[string]map[string]string{}
	if _, err := service.Save(t.Context(), p, "old-client", replay); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("reset reused an omitted-policy command: %v", err)
	}
	request.Configuration.MCPToolPolicies = map[string]map[string]string{}
	if len(save("reset").MCPToolPolicies) != 0 {
		t.Fatal("explicit reset retained tool overrides")
	}
	request.Configuration = first
	save("restore")
	request.Configuration.Capabilities = nil
	request.Configuration.MCPToolPolicies = nil
	if len(save("unbind").MCPToolPolicies) != 0 {
		t.Fatal("removed binding retained policies")
	}
}

func TestRejectUnboundEmployeeMCPToolPolicies(t *testing.T) {
	ref := CapabilityRef{Kind: "mcp", Name: "service", Version: "1.0.0", Digest: "digest"}
	for _, rules := range []map[string]map[string]string{
		{"mcp/service@2.0.0": {"run": "deny"}},
		{"skill/service@1.0.0": {"run": "deny"}},
		{"mcp/service@1.0.0": {"invalid name": "deny"}},
		{"mcp/service@1.0.0": {"run": "unknown"}},
		{"mcp/service@1.0.0": nil},
	} {
		if err := validateConfiguration("name", Configuration{Instructions: "review", Capabilities: []CapabilityRef{ref}, MCPToolPolicies: rules}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid policies %v", rules)
		}
	}
}

func TestSaveConfigurationUpdatesSameEmployeeAndProtectsConcurrentEdits(t *testing.T) {
	service, store := newAvatarService()
	principal := iam.Principal{SubjectID: "alice"}
	request := SaveRequest{EmployeeID: "employee", ExpectedRevision: 1, DisplayName: "发布检查员", Configuration: Configuration{Responsibility: "核对发布", Instructions: "核对测试与产物", Capabilities: []CapabilityRef{}}}
	first, err := service.Save(t.Context(), principal, "edit", request)
	if err != nil || first.EmployeeID != "employee" || first.Revision != 2 || first.Configuration.Instructions != request.Configuration.Instructions {
		t.Fatalf("save: %#v %v", first, err)
	}
	replay, err := service.Save(t.Context(), principal, "edit", request)
	if err != nil || replay.Revision != 2 || store.value.Revision != 2 {
		t.Fatalf("replay: %#v %v", replay, err)
	}
	if _, err := service.Save(t.Context(), principal, "other-edit", request); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale edit: %v", err)
	}
	request.Configuration.Instructions = "其他指令"
	if _, err := service.Save(t.Context(), principal, "edit", request); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed replay: %v", err)
	}
}

func TestSaveConfigurationRejectsInvalidInputAndOtherOwners(t *testing.T) {
	for _, test := range []struct {
		name      string
		principal iam.Principal
		request   SaveRequest
		want      error
	}{
		{"other owner", iam.Principal{SubjectID: "bob"}, SaveRequest{EmployeeID: "employee", ExpectedRevision: 1, DisplayName: "员工", Configuration: Configuration{Instructions: "work"}}, ErrNotFound},
		{"missing instructions", iam.Principal{SubjectID: "alice"}, SaveRequest{DisplayName: "员工"}, ErrInvalid},
		{"invalid model", iam.Principal{SubjectID: "alice"}, SaveRequest{DisplayName: "员工", Configuration: Configuration{Instructions: "work", DefaultModel: &ModelRef{Model: "model"}}}, ErrInvalid},
		{"invalid capability", iam.Principal{SubjectID: "alice"}, SaveRequest{DisplayName: "员工", Configuration: Configuration{Instructions: "work", Capabilities: []CapabilityRef{{Kind: "shell", Name: "tool"}}}}, ErrInvalid},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, _ := newAvatarService()
			if _, err := service.Save(t.Context(), test.principal, "save", test.request); !errors.Is(err, test.want) {
				t.Fatalf("save error: %v", err)
			}
		})
	}
}

func TestConfigurationSnapshotChangesOnlyWhenDefinitionChanges(t *testing.T) {
	value := Instance{EmployeeID: "employee", Configuration: &Configuration{Instructions: "old"}}
	frozen := value.ExecutionReference()
	value.Revision++
	if value.ExecutionReference() != frozen {
		t.Fatal("metadata revision changed execution definition")
	}
	value.Configuration.Instructions = "new"
	if value.ExecutionReference() == frozen {
		t.Fatal("configuration edit reused old execution identity")
	}
}

func TestManagedAgentSourceRequiresOwnerProfessionalAndWorkspace(t *testing.T) {
	active := testEmployee("alice", "ws")
	retired := testEmployee("alice", "ws")
	retired.EmployeeID, retired.Lifecycle = "retired", Retired
	root := testEmployee("alice", "ws")
	root.EmployeeID, root.Kind = "root", Root
	s := New(Config{Store: newMemoryEmployeeStore(active, retired, root)})
	owner := iamPrincipal("alice", "ws")
	bob := iamPrincipal("bob", "ws")
	if _, err := s.ManagedAgentSource(t.Context(), owner, "ws", active.EmployeeID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ManagedAgentSource(t.Context(), bob, "ws", active.EmployeeID); err != nil {
		t.Fatalf("workspace collaborator import = %v", err)
	}
	readOnly := testEmployee("alice", "ws")
	readOnly.EmployeeID, readOnly.ReadOnly = "readonly", true
	sRO := New(Config{Store: newMemoryEmployeeStore(readOnly)})
	if _, err := sRO.ManagedAgentSource(t.Context(), bob, "ws", readOnly.EmployeeID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("readonly employee import by collaborator = %v", err)
	}
	for _, source := range []Instance{retired, root} {
		if _, err := s.ManagedAgentSource(t.Context(), owner, "ws", source.EmployeeID); !errors.Is(err, ErrForbidden) {
			t.Fatalf("employee %s import = %v", source.EmployeeID, err)
		}
	}
	other := iamPrincipal("alice", "other")
	if _, err := s.ManagedAgentSource(t.Context(), other, "other", active.EmployeeID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-workspace employee import = %v", err)
	}
}
