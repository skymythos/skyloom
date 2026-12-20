package modelpolicy

import (
	"context"
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type defaultCatalog struct{ err error }

func (c defaultCatalog) ListAvailable(context.Context) ([]llmgateway.AvailableGateway, error) {
	return []llmgateway.AvailableGateway{{ID: "gateway", Models: map[string]llmgateway.Model{"coding": {ModelID: "approved"}}}}, c.err
}

func defaultFixture(t *testing.T) (*Service, identity.Principal) {
	t.Helper()
	service, _ := New(newMemoryRepository())
	if err := service.SetCatalog(defaultCatalog{}); err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "user", Memberships: []identity.Membership{{WorkspaceID: "a", Role: identity.WorkspaceAdmin}, {WorkspaceID: "b", Role: identity.WorkspaceMember}}, Roles: []identity.Role{identity.RoleWorkspaceAdmin}}
	return service, admin
}

func TestDefaultModelSelectionUsesWorkspaceRoleAndCAS(t *testing.T) {
	service, admin := defaultFixture(t)
	if _, err := service.SelectDefault(t.Context(), admin, SelectWorkspaceAgentModelRequest{WorkspaceID: "b", ModelKey: "gateway:coding"}); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := service.SaveModelPolicy(t.Context(), admin, SaveModelPolicyRequest{WorkspaceID: "b", ModelKey: "gateway:coding"}); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	initial, err := service.GetDefault(t.Context(), admin, "a")
	if err != nil || initial.ModelKey != "" || initial.Revision != 0 {
		t.Fatalf("initial: %#v %v", initial, err)
	}
	selected, err := service.SelectDefault(t.Context(), admin, SelectWorkspaceAgentModelRequest{WorkspaceID: "a", ModelKey: "gateway:coding"})
	if err != nil || selected.Revision != 1 {
		t.Fatalf("selected: %#v %v", selected, err)
	}
	if _, err := service.SelectDefault(t.Context(), admin, SelectWorkspaceAgentModelRequest{WorkspaceID: "a", ModelKey: ""}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), admin)
	key, err := service.DefaultModelKey(ctx, "a")
	if err != nil || key != "gateway:coding" {
		t.Fatalf("default %q %v", key, err)
	}
	inherited, err := service.SelectDefault(ctx, admin, SelectWorkspaceAgentModelRequest{WorkspaceID: "a", ExpectedRevision: 1})
	if err != nil || inherited.ModelKey != "" || inherited.Revision != 2 {
		t.Fatalf("inherit %#v %v", inherited, err)
	}
}

func TestDefaultModelCannotUseUnknownOrDisabledModel(t *testing.T) {
	service, admin := defaultFixture(t)
	for _, key := range []string{"external:arbitrary", "gateway", "gateway:unknown"} {
		if _, err := service.SelectDefault(t.Context(), admin, SelectWorkspaceAgentModelRequest{WorkspaceID: "a", ModelKey: key}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", key, err)
		}
	}
	if _, err := service.SaveModelPolicy(t.Context(), admin, SaveModelPolicyRequest{WorkspaceID: "a", ModelKey: "gateway:coding", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SelectDefault(t.Context(), admin, SelectWorkspaceAgentModelRequest{WorkspaceID: "a", ModelKey: "gateway:coding"}); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := service.DefaultModelKey(t.Context(), "a"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := service.GetDefault(t.Context(), identity.Principal{SubjectID: "outsider"}, "a"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
}

func TestDefaultModelDependencyFailureDoesNotFallback(t *testing.T) {
	service, admin := defaultFixture(t)
	if err := service.SetCatalog(nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	failure := errors.New("catalog unavailable")
	_ = service.SetCatalog(defaultCatalog{err: failure})
	if _, err := service.SelectDefault(t.Context(), admin, SelectWorkspaceAgentModelRequest{WorkspaceID: "a", ModelKey: "gateway:coding"}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	service.catalog = nil
	if _, err := service.SelectDefault(t.Context(), admin, SelectWorkspaceAgentModelRequest{WorkspaceID: "a", ModelKey: "gateway:coding"}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestModelAccessAndDefaultFollowTargetWorkspaceRestrictions(t *testing.T) {
	service, admin := defaultFixture(t)
	ctx := identity.WithPrincipal(t.Context(), admin)
	if _, err := service.SelectDefault(ctx, admin, SelectWorkspaceAgentModelRequest{WorkspaceID: "a", ModelKey: "gateway:coding"}); err != nil {
		t.Fatal(err)
	}
	if err := service.AllowModel(ctx, "a", "gateway:coding"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveModelPolicy(ctx, admin, SaveModelPolicyRequest{WorkspaceID: "a", ModelKey: "gateway:coding", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if err := service.AllowModel(ctx, "a", "gateway:coding"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := service.DefaultModelKey(ctx, "a"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if err := service.AllowModel(ctx, "b", "gateway:coding"); err != nil {
		t.Fatal(err)
	}
}
