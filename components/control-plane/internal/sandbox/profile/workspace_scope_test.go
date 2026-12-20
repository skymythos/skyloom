package environmentconfig_test

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
)

func workspaceAdmin(subject, workspaceID string) iam.Principal {
	return iam.Principal{SubjectID: subject, PlatformRole: iam.PlatformRoleMember, WorkspaceIDs: []string{workspaceID}, Memberships: []iam.Membership{{UserID: subject, WorkspaceID: workspaceID, Role: iam.WorkspaceAdmin}}}
}
func workspaceMember(subject, workspaceID string) iam.Principal {
	return iam.Principal{SubjectID: subject, PlatformRole: iam.PlatformRoleMember, WorkspaceIDs: []string{workspaceID}, Memberships: []iam.Membership{{UserID: subject, WorkspaceID: workspaceID, Role: iam.WorkspaceMember}}}
}

func scopeService(t *testing.T) *ec.Service {
	t.Helper()
	service, err := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestWorkspaceAdminOwnsItsEnvironment(t *testing.T) {
	service := scopeService(t)
	owner := workspaceAdmin("alice", "workspace-a")
	env, err := service.SaveEnvironment(t.Context(), owner, ec.SaveEnvironmentRequest{Environment: ec.Environment{WorkspaceID: "workspace-a", Name: "Prod"}})
	if err != nil {
		t.Fatal(err)
	}
	if env.WorkspaceID != "workspace-a" || env.Scope != ec.ScopeWorkspace {
		t.Fatalf("expected a workspace-scoped environment: %#v", env)
	}
	if _, err = service.SavePlatformValue(t.Context(), owner, ec.SaveValueRequest{EnvironmentID: env.ID, Key: "TOKEN", Value: "secret"}); err != nil {
		t.Fatal(err)
	}
	statuses, err := service.ListPlatformValues(t.Context(), owner, env.ID)
	if err != nil || len(statuses) != 1 || !statuses[0].Configured {
		t.Fatalf("workspace admin must read its own value status: %#v %v", statuses, err)
	}
	if err = service.DeleteEnvironment(t.Context(), owner, ec.DeleteEnvironmentRequest{EnvironmentID: env.ID, ExpectedRevision: env.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.GetEnvironment(t.Context(), owner, env.ID); !errors.Is(err, ec.ErrNotFound) {
		t.Fatalf("expected the environment to be gone: %v", err)
	}
}

func TestWorkspaceMemberCreatesEditsAndDeletesEnvironment(t *testing.T) {
	service := scopeService(t)
	env, err := service.SaveEnvironment(t.Context(), workspaceMember("alice", "workspace-a"), ec.SaveEnvironmentRequest{Environment: ec.Environment{WorkspaceID: "workspace-a", Name: "Prod"}})
	if err != nil {
		t.Fatal(err)
	}
	member := workspaceMember("bob", "workspace-a")
	if _, err = service.GetEnvironment(t.Context(), member, env.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ListPlatformValues(t.Context(), member, env.ID); err != nil {
		t.Fatalf("member reads value status: %v", err)
	}
	saved, err := service.SaveEnvironment(t.Context(), member, ec.SaveEnvironmentRequest{Environment: ec.Environment{ID: env.ID, WorkspaceID: "workspace-a", Name: "Renamed"}, ExpectedRevision: env.Revision})
	if err != nil || saved.Name != "Renamed" {
		t.Fatalf("member edits environment: %#v, %v", saved, err)
	}
	if err = service.DeleteEnvironment(t.Context(), member, ec.DeleteEnvironmentRequest{EnvironmentID: env.ID, ExpectedRevision: saved.Revision}); err != nil {
		t.Fatalf("member deletes environment: %v", err)
	}
}

func TestOtherWorkspaceNeverSeesTheEnvironment(t *testing.T) {
	service := scopeService(t)
	env, err := service.SaveEnvironment(t.Context(), workspaceAdmin("alice", "workspace-a"), ec.SaveEnvironmentRequest{Environment: ec.Environment{WorkspaceID: "workspace-a", Name: "Prod"}})
	if err != nil {
		t.Fatal(err)
	}
	outsider := workspaceAdmin("carol", "workspace-b")
	if _, err = service.GetEnvironment(t.Context(), outsider, env.ID); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("expected forbidden for another workspace: %v", err)
	}
	if _, err = service.ResolveEnvironmentCapabilities(t.Context(), outsider, env.ID); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("expected forbidden capability resolution: %v", err)
	}
	if _, _, err = service.ResolveEnvironmentValues(t.Context(), outsider, env.ID, []string{"TOKEN"}); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("expected forbidden value resolution: %v", err)
	}
	listed, err := service.ListEnvironments(t.Context(), outsider, "workspace-b")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range listed {
		if item.ID == env.ID {
			t.Fatalf("another workspace must not list the environment: %#v", listed)
		}
	}
}

func TestListReturnsLegacyPlatformEnvironmentsToEveryWorkspace(t *testing.T) {
	service := scopeService(t)
	legacy, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "Shared"}})
	if err != nil {
		t.Fatal(err)
	}
	owned, err := service.SaveEnvironment(t.Context(), workspaceAdmin("alice", "workspace-a"), ec.SaveEnvironmentRequest{Environment: ec.Environment{WorkspaceID: "workspace-a", Name: "Prod"}})
	if err != nil {
		t.Fatal(err)
	}
	listed, err := service.ListEnvironments(t.Context(), workspaceMember("bob", "workspace-a"), "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	scopes := map[string]string{}
	for _, item := range listed {
		scopes[item.ID] = item.Scope
	}
	if scopes[legacy.ID] != ec.ScopePlatform || scopes[owned.ID] != ec.ScopeWorkspace {
		t.Fatalf("unexpected scopes: %#v", scopes)
	}
}

func TestWorkspaceAdminCannotCreateAPlatformEnvironment(t *testing.T) {
	service := scopeService(t)
	if _, err := service.SaveEnvironment(t.Context(), workspaceAdmin("alice", "workspace-a"), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "Platform"}}); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("expected forbidden platform-level creation: %v", err)
	}
}

func TestSaveNeverMovesAnEnvironmentToAnotherWorkspace(t *testing.T) {
	service := scopeService(t)
	owner := workspaceAdmin("alice", "workspace-a")
	env, err := service.SaveEnvironment(t.Context(), owner, ec.SaveEnvironmentRequest{Environment: ec.Environment{WorkspaceID: "workspace-a", Name: "Prod"}})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := service.SaveEnvironment(t.Context(), owner, ec.SaveEnvironmentRequest{Environment: ec.Environment{ID: env.ID, WorkspaceID: "workspace-b", Name: "Prod"}, ExpectedRevision: env.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if saved.WorkspaceID != "workspace-a" {
		t.Fatalf("the owning workspace must be immutable: %#v", saved)
	}
}

func serviceUser(subject, workspaceID string) iam.Principal {
	principal := workspaceMember(subject, workspaceID)
	principal.Kind = iam.UserKindService
	return principal
}

// 普通成员可使用本工作区环境；Viewer 与服务身份不能由目录可见性获得明文参数。
func TestEnvironmentValuesNeedResourceWritePermission(t *testing.T) {
	service := scopeService(t)
	owner := workspaceAdmin("alice", "workspace-a")
	env, err := service.SaveEnvironment(t.Context(), owner, ec.SaveEnvironmentRequest{Environment: ec.Environment{WorkspaceID: "workspace-a", Name: "Prod"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SavePlatformValue(t.Context(), owner, ec.SaveValueRequest{EnvironmentID: env.ID, Key: "TOKEN", Value: "secret"}); err != nil {
		t.Fatal(err)
	}
	member := workspaceMember("bob", "workspace-a")
	if _, err = service.GetEnvironment(t.Context(), member, env.ID); err != nil {
		t.Fatal("a member must still see the environment", err)
	}
	values, _, err := service.ResolveEnvironmentValues(t.Context(), member, env.ID, []string{"TOKEN"})
	if err != nil || values["TOKEN"] != "secret" {
		t.Fatalf("member resolves workspace environment values: %#v, %v", values, err)
	}
	viewer := workspaceMember("viewer", "workspace-a")
	viewer.Memberships[0].Role = iam.WorkspaceViewer
	if _, _, err = service.ResolveEnvironmentValues(t.Context(), viewer, env.ID, []string{"TOKEN"}); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("viewer resolves environment values: %v", err)
	}
	// A service user of the retired Agent Cowork assistant is always refused.
	if _, _, err = service.ResolveEnvironmentValues(t.Context(), serviceUser("assistant-service-user", "workspace-a"), env.ID, []string{"TOKEN"}); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("a service user must not read Environment values: %v", err)
	}
	// The Workspace administrator who owns the Environment keeps reading it.
	if _, _, err = service.ResolveEnvironmentValues(t.Context(), owner, env.ID, []string{"TOKEN"}); err != nil {
		t.Fatal(err)
	}
}

// A legacy platform Environment is readable by everyone, so its values must be
// restricted to platform operations.
func TestPlatformEnvironmentValuesNeedPlatformOperations(t *testing.T) {
	service := scopeService(t)
	operator := admin()
	env, err := service.SaveEnvironment(t.Context(), operator, ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "Platform"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SavePlatformValue(t.Context(), operator, ec.SaveValueRequest{EnvironmentID: env.ID, Key: "TOKEN", Value: "secret"}); err != nil {
		t.Fatal(err)
	}
	for name, caller := range map[string]iam.Principal{"member": workspaceMember("bob", "workspace-a"), "workspaceAdmin": workspaceAdmin("alice", "workspace-a")} {
		t.Run(name, func(t *testing.T) {
			if _, _, valueErr := service.ResolveEnvironmentValues(t.Context(), caller, env.ID, []string{"TOKEN"}); !errors.Is(valueErr, ec.ErrForbidden) {
				t.Fatalf("expected forbidden: %v", valueErr)
			}
		})
	}
	if _, _, err = service.ResolveEnvironmentValues(t.Context(), operator, env.ID, []string{"TOKEN"}); err != nil {
		t.Fatal(err)
	}
}
