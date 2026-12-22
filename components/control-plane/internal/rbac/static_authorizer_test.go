package rbac

import (
	"context"
	"errors"
	"slices"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestStaticAuthorizerCEExcludesEEPermissions(t *testing.T) {
	authz := NewStaticAuthorizer(EditionCE)
	admin := iam.Principal{
		SubjectID:    "u-admin",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleAdmin,
		Memberships: []iam.Membership{
			{UserID: "u-admin", WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin},
		},
	}

	eff, err := authz.Effective(context.Background(), admin)
	if err != nil {
		t.Fatalf("Effective failed: %v", err)
	}
	if slices.Contains(eff.PlatformPermissions, PermPlatformRolesManage) {
		t.Fatalf("CE platform admin must not receive %s", PermPlatformRolesManage)
	}
	if slices.Contains(eff.Workspaces["ws-1"].Permissions, PermObservabilityContentReadAny) {
		t.Fatalf("CE workspace admin must not receive %s", PermObservabilityContentReadAny)
	}
	if !slices.Contains(eff.PlatformPermissions, PermPlatformUsersManage) {
		t.Fatalf("CE platform admin must retain %s", PermPlatformUsersManage)
	}
}

func TestStaticAuthorizerViewerReadOnlyAndOwnVsAny(t *testing.T) {
	authz := NewStaticAuthorizer(EditionEE)
	viewer := iam.Principal{
		SubjectID:    "u-viewer",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships: []iam.Membership{
			{UserID: "u-viewer", WorkspaceID: "ws-1", Role: iam.WorkspaceViewer},
		},
	}
	readDec, err := authz.Evaluate(context.Background(), CheckRequest{
		Principal:  viewer,
		Scope:      Scope{Type: ScopeWorkspace, WorkspaceID: "ws-1"},
		Permission: PermAgentEmployeeRead,
	})
	if err != nil || !readDec.Allowed {
		t.Fatalf("viewer read decision = %+v, err=%v", readDec, err)
	}
	writeDec, err := authz.Evaluate(context.Background(), CheckRequest{
		Principal:  viewer,
		Scope:      Scope{Type: ScopeWorkspace, WorkspaceID: "ws-1"},
		Permission: PermAgentEmployeeWrite,
	})
	if err != nil || writeDec.Allowed || writeDec.Reason != ReasonMissingPermission {
		t.Fatalf("viewer write decision = %+v, err=%v", writeDec, err)
	}

	member := iam.Principal{
		SubjectID:    "u-member",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships: []iam.Membership{
			{UserID: "u-member", WorkspaceID: "ws-1", Role: iam.WorkspaceMember},
		},
	}
	ownOK, _ := authz.Evaluate(context.Background(), CheckRequest{
		Principal:  member,
		Scope:      Scope{Type: ScopeWorkspace, WorkspaceID: "ws-1"},
		Permission: PermAgentEmployeeDeleteOwn,
		Resource:   ResourceAttrs{OwnerUserID: "u-member"},
	})
	if !ownOK.Allowed {
		t.Fatalf("member should delete own resource: %+v", ownOK)
	}
	ownDenied, _ := authz.Evaluate(context.Background(), CheckRequest{
		Principal:  member,
		Scope:      Scope{Type: ScopeWorkspace, WorkspaceID: "ws-1"},
		Permission: PermAgentEmployeeDeleteOwn,
		Resource:   ResourceAttrs{OwnerUserID: "u-other"},
	})
	if ownDenied.Allowed || ownDenied.Reason != ReasonNotOwner {
		t.Fatalf("member must not delete other resource: %+v", ownDenied)
	}
	revealOwn, _ := authz.Evaluate(context.Background(), CheckRequest{
		Principal:  member,
		Scope:      Scope{Type: ScopeWorkspace, WorkspaceID: "ws-1"},
		Permission: PermObservabilityContentReadOwn,
		Resource:   ResourceAttrs{OwnerUserID: "u-member"},
	})
	if !revealOwn.Allowed {
		t.Fatalf("member should reveal own observability content: %+v", revealOwn)
	}
}

func TestStaticAuthorizerRejectsSuspendedUser(t *testing.T) {
	authz := NewStaticAuthorizer(EditionEE)
	suspended := iam.Principal{
		SubjectID:    "u-suspended",
		Status:       iam.UserSuspended,
		PlatformRole: iam.PlatformRoleAdmin,
	}
	dec, err := authz.Evaluate(context.Background(), CheckRequest{
		Principal:  suspended,
		Scope:      Scope{Type: ScopePlatform},
		Permission: PermPlatformUsersRead,
	})
	if err != nil || dec.Allowed || dec.Reason != ReasonSuspended {
		t.Fatalf("suspended decision = %+v, err=%v", dec, err)
	}
}

type failingExternalEvaluator struct{}

func (failingExternalEvaluator) EvaluateExternal(context.Context, CheckRequest, Decision) (Decision, error) {
	return Decision{Allowed: true}, errors.New("opa timeout")
}

func (failingExternalEvaluator) EffectiveExternal(context.Context, iam.Principal) (EffectivePermissions, error) {
	return EffectivePermissions{}, errors.New("opa timeout")
}

func TestCompositeAuthorizerFailsClosed(t *testing.T) {
	local := NewStaticAuthorizer(EditionEE)
	comp := NewCompositeAuthorizer(local, ExternalModeGuardrail, failingExternalEvaluator{})
	admin := iam.Principal{SubjectID: "u-admin", Status: iam.UserActive, PlatformRole: iam.PlatformRoleAdmin}

	dec, err := comp.Evaluate(context.Background(), CheckRequest{
		Principal:  admin,
		Scope:      Scope{Type: ScopePlatform},
		Permission: PermPlatformUsersRead,
	})
	if err == nil || dec.Allowed || dec.Reason != ReasonExternalPolicyDenied {
		t.Fatalf("guardrail timeout must fail closed: dec=%+v err=%v", dec, err)
	}

	eff, err := comp.Effective(context.Background(), admin)
	if err != nil || !slices.Contains(eff.PlatformPermissions, PermPlatformUsersRead) {
		t.Fatalf("guardrail Effective should stay local: eff=%+v err=%v", eff, err)
	}

	delegate := NewCompositeAuthorizer(local, ExternalModeDelegate, failingExternalEvaluator{})
	if _, err := delegate.Effective(context.Background(), admin); err == nil {
		t.Fatalf("delegate Effective failure must propagate error")
	}
}

func TestValidateForScopeRejectsCrossScopeAndUnknown(t *testing.T) {
	if err := ValidateForScope(ScopeWorkspace, PermPlatformRolesManage, EditionEE); !errors.Is(err, ErrScopeMismatch) {
		t.Fatalf("expected ErrScopeMismatch, got %v", err)
	}
	if err := ValidateForScope(ScopeWorkspace, Permission("unknown:perm"), EditionEE); !errors.Is(err, ErrUnknownPermission) {
		t.Fatalf("expected ErrUnknownPermission, got %v", err)
	}
	if err := ValidateForScope(ScopeWorkspace, PermObservabilityContentReadAny, EditionCE); !errors.Is(err, ErrUnknownPermission) {
		t.Fatalf("expected EE-only permission rejected in CE, got %v", err)
	}
}

func TestLegacyWorkspaceRoleFromIDsCoversWriteAndAdminPerms(t *testing.T) {
	writeCases := []Permission{
		PermWorkflowFlowWrite,
		PermConnectorCapabilityWrite,
		PermAgentManagedWrite,
		PermAutomationScheduleWrite,
		PermAutomationScheduleExecute,
		PermEnvironmentProfileWrite,
		PermKnowledgeSyncManage,
		PermKnowledgeQualityManage,
		PermGroupchatSessionManage,
		PermOpenAPIKeyManageAny,
	}
	for _, perm := range writeCases {
		got := LegacyWorkspaceRoleFromIDs([]string{"custom-role"}, func(string) []Permission { return []Permission{perm} })
		if got != iam.WorkspaceMember {
			t.Fatalf("perm %s mapped to %s, want workspace_member", perm, got)
		}
	}
	for _, perm := range []Permission{PermWorkspaceMembersManage, PermWorkspaceSettingsManage, PermWorkspaceRolesManage} {
		got := LegacyWorkspaceRoleFromIDs([]string{"custom-admin"}, func(string) []Permission { return []Permission{perm} })
		if got != iam.WorkspaceAdmin {
			t.Fatalf("perm %s mapped to %s, want workspace_admin", perm, got)
		}
	}
	viewer := LegacyWorkspaceRoleFromIDs([]string{"custom-ro"}, func(string) []Permission { return []Permission{PermWorkflowFlowRead} })
	if viewer != iam.WorkspaceViewer {
		t.Fatalf("read-only mapped to %s, want workspace_viewer", viewer)
	}
}
