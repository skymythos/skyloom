package modelpolicy

import (
	"context"
	"errors"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestWorkspaceModelPoliciesDoNotProjectPlatformAgentSelection(t *testing.T) {
	repository := newMemoryRepository()
	repository.modelPurposes["workspace-a\x00workspace-agent"] = ModelPurposeSelection{WorkspaceID: "workspace-a", Purpose: ModelPurposeWorkspaceAgent, ModelKey: "gateway-a:reasoning", Revision: 1}
	service, err := New(repository)
	if err != nil {
		t.Fatal(err)
	}
	member := identity.Principal{SubjectID: "user-member", WorkspaceIDs: []string{"workspace-a"}, Roles: []identity.Role{identity.RoleWorkspaceMember}}
	policies, err := service.ListModelPolicies(t.Context(), member, "workspace-a")
	if err != nil || len(policies) != 0 {
		t.Fatalf("workspace policies unexpectedly include platform Agent selection: %#v, %v", policies, err)
	}
}
func TestWorkspaceGovernanceRequiresAdminAndUsesCAS(t *testing.T) {
	repository := newMemoryRepository()
	service, _ := New(repository)
	service.now = func() time.Time { return time.Date(2026, 8, 22, 11, 0, 0, 0, time.UTC) }
	member := identity.Principal{SubjectID: "user-member", WorkspaceIDs: []string{"workspace-a"}, Roles: []identity.Role{identity.RoleWorkspaceMember}}
	admin := identity.Principal{SubjectID: "user-admin", WorkspaceIDs: []string{"workspace-a"}, Memberships: []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceAdmin}}, Roles: []identity.Role{identity.RoleWorkspaceAdmin}}
	if _, err := service.SaveModelPolicy(t.Context(), member, SaveModelPolicyRequest{WorkspaceID: "workspace-a", ModelKey: "gateway:model", Enabled: true}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member save error = %v", err)
	}
	created, err := service.SaveModelPolicy(t.Context(), admin, SaveModelPolicyRequest{WorkspaceID: "workspace-a", ModelKey: "gateway:model", Enabled: true, MonthlyTokenLimit: 1_000_000, MonthlyCostLimitUSD: 25})
	if err != nil || created.Revision != 1 || created.UpdatedBy != admin.SubjectID {
		t.Fatalf("created policy = %#v, %v", created, err)
	}
	if _, err = service.SaveModelPolicy(t.Context(), admin, SaveModelPolicyRequest{WorkspaceID: "workspace-a", ModelKey: "gateway:model", Enabled: false, ExpectedRevision: 7}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save error = %v", err)
	}
}

type memoryRepository struct {
	modelPolicies map[string]ModelPolicy
	modelPurposes map[string]ModelPurposeSelection
}

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{modelPolicies: map[string]ModelPolicy{}, modelPurposes: map[string]ModelPurposeSelection{}}
}
func (r *memoryRepository) ListModelPolicies(_ context.Context, workspaceID string) ([]ModelPolicy, error) {
	values := []ModelPolicy{}
	for _, value := range r.modelPolicies {
		if value.WorkspaceID == workspaceID {
			values = append(values, value)
		}
	}
	return values, nil
}

func (r *memoryRepository) SaveModelPolicy(_ context.Context, value ModelPolicy, expected uint64) (ModelPolicy, error) {
	key := value.WorkspaceID + "\x00" + value.ModelKey
	current, exists := r.modelPolicies[key]
	if expected == 0 {
		if exists {
			return ModelPolicy{}, ErrConflict
		}
		value.Revision = 1
	} else {
		if !exists || current.Revision != expected {
			return ModelPolicy{}, ErrConflict
		}
		value.Revision = expected + 1
	}
	r.modelPolicies[key] = value
	return value, nil
}

func (r *memoryRepository) GetModelPurposeSelection(_ context.Context, workspaceID string, purpose ModelPurpose) (*ModelPurposeSelection, error) {
	value, exists := r.modelPurposes[workspaceID+"\x00"+string(purpose)]
	if !exists {
		return nil, nil
	}
	return &value, nil
}

func (r *memoryRepository) SelectModelPurpose(_ context.Context, value ModelPurposeSelection, expected uint64) (ModelPurposeSelection, error) {
	key := value.WorkspaceID + "\x00" + string(value.Purpose)
	current, exists := r.modelPurposes[key]
	if expected == 0 {
		if exists {
			return ModelPurposeSelection{}, ErrConflict
		}
		value.Revision = 1
	} else {
		if !exists || current.Revision != expected {
			return ModelPurposeSelection{}, ErrConflict
		}
		value.Revision = expected + 1
	}
	r.modelPurposes[key] = value
	return value, nil
}
