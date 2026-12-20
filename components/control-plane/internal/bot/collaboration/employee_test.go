package collaboration_test

import (
	"context"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	collaborationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/collaborationtest"
)

func TestEmployeeExecutionRestoresSnapshotAfterConfigurationEdit(t *testing.T) {
	repository := collaborationtest.NewMemoryRepository()
	principal := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	current := collaboration.AgentLock{IdentitySource: "employee", AssetID: "employee", WorkspaceID: "ws", ReleaseID: "snapshot-old", ReleaseDigest: "old", ManagedRole: &assetlibrary.ManagedRoleSpec{Instructions: "old prompt"}}
	service := collaboration.NewEmployeeTestService(repository, nil, managedCapabilityValidatorFunc(func(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
		return nil
	}))
	if err := service.SetEmployeeResolver(func(_ context.Context, p identity.Principal, workspace, id string) (collaboration.AgentLock, error) {
		if p.SubjectID != "owner" || workspace != "ws" || id != "employee" {
			return collaboration.AgentLock{}, collaboration.ErrForbidden
		}
		return current, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.CreateRecommendation(t.Context(), collaboration.Recommendation{ID: "execution", UserID: "owner", WorkspaceID: "ws", Agent: current}, collaboration.Event{}); err != nil {
		t.Fatal(err)
	}
	current.ReleaseID, current.ReleaseDigest = "snapshot-new", "new"
	current.ManagedRole = &assetlibrary.ManagedRoleSpec{Instructions: "new prompt"}
	next, err := service.PublishedManagedRole(t.Context(), principal, "ws", "employee", "")
	if err != nil || next.ManagedRole.Instructions != "new prompt" {
		t.Fatalf("next execution: %#v %v", next, err)
	}
	frozen, err := service.PublishedManagedRelease(t.Context(), principal, "ws", "employee", "snapshot-old")
	if err != nil || frozen.ManagedRole.Instructions != "old prompt" {
		t.Fatalf("running execution: %#v %v", frozen, err)
	}
	if _, err := service.PublishedManagedRelease(t.Context(), identity.Principal{SubjectID: "other", WorkspaceIDs: []string{"ws"}}, "ws", "employee", "snapshot-old"); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("other owner: %v", err)
	}
}

func TestEmployeeExecutionRechecksFrozenCapabilities(t *testing.T) {
	repository := collaborationtest.NewMemoryRepository()
	principal := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	frozen := collaboration.AgentLock{IdentitySource: "employee", AssetID: "employee", WorkspaceID: "ws", ReleaseID: "old", ManagedRole: &assetlibrary.ManagedRoleSpec{Instructions: "old", CapabilityRefs: []assetlibrary.ManagedCapabilityReference{{Kind: "skill", Name: "revoked"}}}}
	_, err := repository.CreateRecommendation(t.Context(), collaboration.Recommendation{ID: "execution", UserID: "owner", WorkspaceID: "ws", Agent: frozen}, collaboration.Event{})
	if err != nil {
		t.Fatal(err)
	}
	current := collaboration.CloneAgentLock(frozen)
	current.ReleaseID = "new"
	current.ManagedRole.CapabilityRefs = nil
	service := collaboration.NewEmployeeTestService(repository, func(context.Context, identity.Principal, string, string) (collaboration.AgentLock, error) {
		return current, nil
	}, managedCapabilityValidatorFunc(func(_ context.Context, _ identity.Principal, _ string, refs []assetlibrary.ManagedCapabilityReference) error {
		if len(refs) > 0 {
			return collaboration.ErrForbidden
		}
		return nil
	}))
	if _, err := service.PublishedManagedRelease(t.Context(), principal, "ws", "employee", "old"); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("revoked snapshot: %v", err)
	}
	if _, err := service.PublishedManagedRole(t.Context(), principal, "ws", "employee", ""); err != nil {
		t.Fatalf("current configuration: %v", err)
	}
}

func TestEmployeeSnapshotRejectsInvalidIdentityAndMissingAuthority(t *testing.T) {
	principal := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	valid := collaboration.AgentLock{IdentitySource: "employee", AssetID: "employee", WorkspaceID: "ws", ReleaseID: "current", ManagedRole: &assetlibrary.ManagedRoleSpec{Instructions: "Review"}}
	for _, test := range []struct {
		name   string
		change func(*collaboration.AgentLock)
		cause  error
		want   error
	}{
		{"resolver unavailable", func(*collaboration.AgentLock) {}, collaboration.ErrForbidden, collaboration.ErrForbidden},
		{"not an employee", func(*collaboration.AgentLock) {}, collaboration.ErrNotFound, nil},
		{"wrong employee", func(v *collaboration.AgentLock) { v.AssetID = "foreign" }, nil, collaboration.ErrInvalid},
		{"wrong workspace", func(v *collaboration.AgentLock) { v.WorkspaceID = "foreign" }, nil, collaboration.ErrInvalid},
		{"missing definition", func(v *collaboration.AgentLock) { v.ManagedRole = nil }, nil, collaboration.ErrAgentUnavailable},
		{"missing capability authority", func(v *collaboration.AgentLock) {
			v.ManagedRole = &assetlibrary.ManagedRoleSpec{CapabilityRefs: []assetlibrary.ManagedCapabilityReference{{Kind: "skill", Name: "review"}}}
		}, nil, collaboration.ErrAgentUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			lock := collaboration.CloneAgentLock(valid)
			test.change(&lock)
			service := collaboration.NewEmployeeTestService(collaborationtest.NewMemoryRepository(), func(context.Context, identity.Principal, string, string) (collaboration.AgentLock, error) {
				return lock, test.cause
			})
			_, found, err := collaboration.EmployeeLock(t.Context(), service, principal, "ws", "employee")
			if !errors.Is(err, test.want) || errors.Is(test.cause, collaboration.ErrNotFound) && found {
				t.Fatalf("identity check: found=%v %v", found, err)
			}
		})
	}
	service := collaboration.NewEmployeeTestService(collaborationtest.NewMemoryRepository(), func(context.Context, identity.Principal, string, string) (collaboration.AgentLock, error) {
		return valid, nil
	})
	if _, _, err := collaboration.EmployeeSnapshot(t.Context(), service, principal, "ws", "employee", "missing"); !errors.Is(err, collaboration.ErrNotFound) {
		t.Fatalf("missing execution snapshot: %v", err)
	}
	if err := service.SetEmployeeResolver(nil); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatalf("nil authority accepted: %v", err)
	}
	var missing *collaboration.Service
	if err := missing.SetEmployeeResolver(collaboration.GetEmployees(service)); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatalf("nil service accepted: %v", err)
	}
}
