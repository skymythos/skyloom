package employee

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type definitionStore struct {
	Store
	instance Instance
	calls    int
}

func (s *definitionStore) Get(_ context.Context, owner, id string) (Instance, error) {
	s.calls++
	if owner != s.instance.OwnerUserID || id != s.instance.EmployeeID {
		return Instance{}, ErrNotFound
	}
	return s.instance, nil
}

func TestRootDefinitionUsesInjectedRuntimeRulesWithoutFabricatingAsset(t *testing.T) {
	store := &definitionStore{instance: Instance{EmployeeID: "root-alice", OwnerUserID: "alice", Kind: Root, DisplayName: "SkyBot", Revision: 1}}
	service := New(Config{Store: store, RootInstructions: "actual runtime base instructions"})
	result, err := service.Definition(t.Context(), iam.Principal{SubjectID: "alice", WorkspaceIDs: []string{"ws"}}, "root-alice", ExecutionScope{WorkspaceID: "ws"})
	if err != nil {
		t.Fatal(err)
	}
	if result.EmployeeID != "root-alice" || result.Configuration.Instructions != "actual runtime base instructions" || result.Configuration.Capabilities == nil {
		t.Fatalf("unexpected builtin definition: %#v", result)
	}
}

func TestRootDefinitionPreservesOwnerAndWorkspaceAuthorization(t *testing.T) {
	for _, test := range []struct {
		name      string
		principal iam.Principal
		workspace string
		err       error
		reads     int
	}{
		{name: "other owner", principal: iam.Principal{SubjectID: "bob"}, err: ErrNotFound, reads: 1},
		{name: "no workspace access", principal: iam.Principal{SubjectID: "alice"}, workspace: "private", err: ErrForbidden},
		{name: "no identity", err: ErrForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &definitionStore{instance: Instance{EmployeeID: "root-alice", OwnerUserID: "alice", Kind: Root}}
			_, err := New(Config{Store: store, RootInstructions: "private runtime rules"}).Definition(t.Context(), test.principal, "root-alice", ExecutionScope{WorkspaceID: test.workspace})
			if !errors.Is(err, test.err) || store.calls != test.reads {
				t.Fatalf("authorization error=%v reads=%d", err, store.calls)
			}
		})
	}
}

func TestRootDefinitionWithoutRuntimeSourceIsUnavailable(t *testing.T) {
	store := &definitionStore{instance: Instance{EmployeeID: "root", OwnerUserID: "alice", Kind: Root}}
	_, err := New(Config{Store: store}).Definition(t.Context(), iam.Principal{SubjectID: "alice"}, "root", ExecutionScope{})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing runtime source = %v", err)
	}
}

func TestProfessionalDefinitionReadsCurrentConfiguration(t *testing.T) {
	store := &definitionStore{instance: Instance{EmployeeID: "worker", OwnerUserID: "alice", Kind: Professional, Configuration: &Configuration{Instructions: "Current prompt", Capabilities: []CapabilityRef{}}}}
	result, err := New(Config{Store: store}).Definition(t.Context(), iam.Principal{SubjectID: "alice"}, "worker", ExecutionScope{})
	if err != nil || result.Configuration.Instructions != "Current prompt" {
		t.Fatalf("definition: %#v %v", result, err)
	}
	store.instance.Configuration.Instructions = "Updated prompt"
	result, err = New(Config{Store: store}).Definition(t.Context(), iam.Principal{SubjectID: "alice"}, "worker", ExecutionScope{})
	if err != nil || result.Configuration.Instructions != "Updated prompt" {
		t.Fatalf("updated definition: %#v %v", result, err)
	}
}
