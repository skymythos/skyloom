package workspaceagent_test

import (
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func TestPersonalExecutionFallsBackToWorkspaceCredentialAndFreezesRevision(t *testing.T) {
	gateway, models, admin, _ := credentialBoundaryModels(t)
	wsAdmin := identity.WithPrincipal(t.Context(), identity.Principal{
		SubjectID: "ws-admin",
		Roles:     []identity.Role{identity.RoleWorkspaceAdmin},
		Memberships: []identity.Membership{
			{WorkspaceID: "workspace-a", Role: identity.WorkspaceAdmin},
		},
	})
	member := identity.Principal{
		SubjectID: "member-a",
		Status:    identity.UserActive,
		Memberships: []identity.Membership{
			{WorkspaceID: "workspace-a", Role: identity.WorkspaceMember},
		},
	}
	memberCtx := llmgateway.WithWorkspaceModelScope(identity.WithPrincipal(t.Context(), member), "workspace-a")

	if _, err := models.Personal().Lock(memberCtx); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("expected ErrPersonalCredentialUnavailable before workspace credential, got %v", err)
	}
	if _, err := gateway.SetWorkspace(wsAdmin, llmgateway.SetWorkspaceCredentialRequest{
		WorkspaceID: "workspace-a", GatewayID: "models", APIKey: "ws-shared-1",
	}); err != nil {
		t.Fatal(err)
	}

	lock, err := models.Personal().Lock(memberCtx)
	if err != nil {
		t.Fatalf("personal lock with workspace fallback failed: %v", err)
	}
	if lock.CredentialUserID != member.SubjectID || lock.CredentialWorkspaceID != "workspace-a" || lock.CredentialRevision != 1 {
		t.Fatalf("unexpected lock: %+v", lock)
	}

	// 即使轮换了工作区共享凭据，已冻结 Lock 仍解析版本 1，且调用 Resolve 时无需再依赖 scope。
	if _, err := gateway.SetWorkspace(wsAdmin, llmgateway.SetWorkspaceCredentialRequest{
		WorkspaceID: "workspace-a", GatewayID: "models", APIKey: "ws-shared-2", ExpectedRevision: 1,
	}); err != nil {
		t.Fatal(err)
	}
	resolved, err := models.Personal().Resolve(identity.WithPrincipal(t.Context(), member), lock)
	if err != nil || resolved.APIKey != "ws-shared-1" {
		t.Fatalf("frozen workspace lock resolution = %+v, %v", resolved, err)
	}

	// 另一用户不能解析该用户的 Lock。
	other := identity.WithPrincipal(t.Context(), identity.Principal{
		SubjectID: "member-b",
		Status:    identity.UserActive,
		Memberships: []identity.Membership{
			{WorkspaceID: "workspace-a", Role: identity.WorkspaceMember},
		},
	})
	if _, err := models.Personal().Resolve(other, lock); !errors.Is(err, llmgateway.ErrForbidden) {
		t.Fatalf("other user resolved lock: %v", err)
	}

	// 若未携带 workspace scope，且个人未配 Key，仍拒绝。
	if _, err := models.Personal().Lock(identity.WithPrincipal(t.Context(), member)); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("missing workspace scope bypassed fallback check: %v", err)
	}

	// 若个人密钥已失效（网关换地址后仅工作区重新授权），个人执行必须失败关闭，不回退到工作区密钥。
	if _, err := gateway.SetCurrent(memberCtx, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "personal-v1"}); err != nil {
		t.Fatal(err)
	}
	gw, _ := gateway.GetAdmin(admin, "models")
	gw.BaseURL = "https://models-v2.invalid/v1"
	if _, err := gateway.Save(admin, llmgateway.SaveRequest{Gateway: gw, ExpectedRevision: gw.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.SetWorkspace(wsAdmin, llmgateway.SetWorkspaceCredentialRequest{
		WorkspaceID: "workspace-a", GatewayID: "models", APIKey: "ws-shared-3", ExpectedRevision: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := models.Personal().Lock(memberCtx); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("stale personal credential fell back to workspace key: %v", err)
	}

	// 删除工作区共享凭据后，原有冻结 Lock 立即失效。
	if _, err := gateway.DeleteWorkspace(wsAdmin, llmgateway.DeleteWorkspaceCredentialRequest{
		WorkspaceID: "workspace-a", GatewayID: "models", ExpectedRevision: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := models.Personal().Resolve(identity.WithPrincipal(t.Context(), member), lock); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("revoked workspace credential still resolved: %v", err)
	}
}
