package llmgateway

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func userWorkspaceFallbackFixture(t *testing.T) (*Registry, context.Context, identity.Principal, identity.Principal) {
	t.Helper()
	r, err := New(Config{Path: filepath.Join(t.TempDir(), "models.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	platform := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "platform", PlatformRole: identity.PlatformRoleAdmin})
	if _, err := r.Save(platform, SaveRequest{Gateway: Gateway{
		ID: "ja-test", Name: "JA-TEST Gateway", BaseURL: "https://gateway.invalid/v1",
		Protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions},
		Models: map[string]Model{
			"deepseek": {ProviderID: "deepseek", ModelID: "deepseek-v4.1-flash-1017", Protocol: runnerv1.ModelProtocolOpenAIChatCompletions},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	wsAdmin := identity.Principal{
		SubjectID: "admin-a",
		Roles:     []identity.Role{identity.RoleWorkspaceAdmin},
		Memberships: []identity.Membership{
			{WorkspaceID: "ws-a", Role: identity.WorkspaceAdmin},
		},
	}
	member := identity.Principal{
		SubjectID: "member-a",
		Status:    identity.UserActive,
		Memberships: []identity.Membership{
			{WorkspaceID: "ws-a", Role: identity.WorkspaceMember},
		},
	}
	return r, platform, wsAdmin, member
}

func TestUserResolveFallsBackToWorkspaceCredentialWhenPersonalUnassigned(t *testing.T) {
	r, platform, wsAdmin, member := userWorkspaceFallbackFixture(t)
	wsAdminCtx := identity.WithPrincipal(t.Context(), wsAdmin)
	memberCtx := WithWorkspaceModelScope(identity.WithPrincipal(t.Context(), member), "ws-a")
	ref := ModelRef{GatewayID: "ja-test", Model: "deepseek"}

	if _, err := r.ResolveForUser(memberCtx, member.SubjectID, ref); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("expected ErrSecretUnavailable before workspace credential, got %v", err)
	}
	wsStatus, err := r.SetWorkspace(wsAdminCtx, SetWorkspaceCredentialRequest{WorkspaceID: "ws-a", GatewayID: "ja-test", APIKey: "ws-shared-v1"})
	if err != nil || wsStatus.Revision != 1 {
		t.Fatalf("set workspace credential: %+v %v", wsStatus, err)
	}

	resolved, err := r.ResolveForUser(memberCtx, member.SubjectID, ref)
	if err != nil {
		t.Fatalf("resolve with workspace fallback: %v", err)
	}
	if resolved.CredentialSource != CredentialSourceWorkspace || resolved.CredentialRevision != 1 || resolved.Secret != "ws-shared-v1" {
		t.Fatalf("unexpected fallback resolution: %+v", resolved)
	}

	// StatusCurrent 带 workspace scope 时应返回 workspace 来源；不带时仍未配置。
	noScopeStatuses, err := r.StatusCurrent(identity.WithPrincipal(t.Context(), member), "ja-test")
	if err != nil || len(noScopeStatuses) != 1 || noScopeStatuses[0].Configured || noScopeStatuses[0].Source != "" {
		t.Fatalf("status without workspace scope = %+v, %v", noScopeStatuses, err)
	}
	wsStatuses, err := r.StatusCurrent(memberCtx, "ja-test")
	if err != nil || len(wsStatuses) != 1 || !wsStatuses[0].Configured || wsStatuses[0].Source != CredentialSourceWorkspace || wsStatuses[0].Revision != 1 {
		t.Fatalf("status with workspace scope = %+v, %v", wsStatuses, err)
	}

	// 工作区轮换密钥后，已冻结版本仍可解密。
	if _, err := r.SetWorkspace(wsAdminCtx, SetWorkspaceCredentialRequest{WorkspaceID: "ws-a", GatewayID: "ja-test", APIKey: "ws-shared-v2", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	frozenSecret, err := r.ResolveUserWorkspaceCredential(identity.WithPrincipal(t.Context(), member), member.SubjectID, "ws-a", "ja-test", 1)
	if err != nil || frozenSecret != "ws-shared-v1" {
		t.Fatalf("frozen workspace secret = %q, %v", frozenSecret, err)
	}

	// 个人配置后优先使用个人密钥。
	if _, err := r.SetCurrent(memberCtx, SetCredentialRequest{GatewayID: "ja-test", APIKey: "personal-v1"}); err != nil {
		t.Fatal(err)
	}
	personalResolved, err := r.ResolveForUser(memberCtx, member.SubjectID, ref)
	if err != nil || personalResolved.CredentialSource != CredentialSourceUser || personalResolved.Secret != "personal-v1" {
		t.Fatalf("personal priority broken: %+v %v", personalResolved, err)
	}
	userStatuses, err := r.StatusCurrent(memberCtx, "ja-test")
	if err != nil || len(userStatuses) != 1 || !userStatuses[0].Configured || userStatuses[0].Source != CredentialSourceUser {
		t.Fatalf("status should prefer user credential: %+v, %v", userStatuses, err)
	}

	// 网关端点变化使个人凭据需重新授权时，不回退工作区凭据（即使管理员重配了工作区凭据）。
	gateway, _ := r.repository.GetGateway(t.Context(), "ja-test")
	gateway.BaseURL = "https://gateway-new.invalid/v1"
	if _, err := r.Save(platform, SaveRequest{Gateway: gateway, ExpectedRevision: gateway.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetWorkspace(wsAdminCtx, SetWorkspaceCredentialRequest{WorkspaceID: "ws-a", GatewayID: "ja-test", APIKey: "ws-shared-v3", ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ResolveForUser(memberCtx, member.SubjectID, ref); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("stale personal credential bypassed into workspace fallback: %v", err)
	}
	staleStatuses, err := r.StatusCurrent(memberCtx, "ja-test")
	if err != nil || len(staleStatuses) != 1 || staleStatuses[0].Configured || !staleStatuses[0].NeedsReauthorization {
		t.Fatalf("stale personal status fell back to workspace: %+v, %v", staleStatuses, err)
	}
}

func TestUserWorkspaceFallbackBoundariesAndRevocation(t *testing.T) {
	r, _, wsAdmin, member := userWorkspaceFallbackFixture(t)
	authority := &liveCredentialAuthority{}
	if err := r.SetCredentialAuthority(authority); err != nil {
		t.Fatal(err)
	}
	wsAdminCtx := identity.WithPrincipal(t.Context(), wsAdmin)
	memberCtx := WithWorkspaceModelScope(identity.WithPrincipal(t.Context(), member), "ws-a")
	ref := ModelRef{GatewayID: "ja-test", Model: "deepseek"}

	if _, err := r.SetWorkspace(wsAdminCtx, SetWorkspaceCredentialRequest{WorkspaceID: "ws-a", GatewayID: "ja-test", APIKey: "ws-shared"}); err != nil {
		t.Fatal(err)
	}

	// 个人凭据显式删除后，允许降级到工作区凭据。
	personal, err := r.SetCurrent(memberCtx, SetCredentialRequest{GatewayID: "ja-test", APIKey: "temp-personal"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.DeleteCurrent(memberCtx, DeleteCredentialRequest{GatewayID: "ja-test", ExpectedRevision: personal.Revision}); err != nil {
		t.Fatal(err)
	}
	resolved, err := r.ResolveForUser(memberCtx, member.SubjectID, ref)
	if err != nil || resolved.CredentialSource != CredentialSourceWorkspace || resolved.Secret != "ws-shared" {
		t.Fatalf("deleted personal credential did not fall back: %+v %v", resolved, err)
	}

	// 跨工作区访问与服务账号均拒绝降级或读取冻结版本。
	outsiderCtx := WithWorkspaceModelScope(identity.WithPrincipal(t.Context(), identity.Principal{
		SubjectID: "outsider", Status: identity.UserActive,
		Memberships: []identity.Membership{{WorkspaceID: "ws-b", Role: identity.WorkspaceMember}},
	}), "ws-a")
	if _, err := r.ResolveForUser(outsiderCtx, "outsider", ref); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("outsider accessed ws-a fallback: %v", err)
	}
	if _, err := r.StatusCurrent(outsiderCtx, "ja-test"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("outsider queried ws-a status: %v", err)
	}
	if _, err := r.ResolveUserWorkspaceCredential(outsiderCtx, "outsider", "ws-a", "ja-test", 1); !errors.Is(err, ErrForbidden) {
		t.Fatalf("outsider resolved ws-a frozen credential: %v", err)
	}
	serviceCtx := WithWorkspaceModelScope(identity.WithPrincipal(t.Context(), identity.Principal{
		SubjectID: "svc-a", Kind: identity.UserKindService, Status: identity.UserActive, WorkspaceIDs: []string{"ws-a"},
	}), "ws-a")
	if _, err := r.ResolveForUser(serviceCtx, "svc-a", ref); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("service account used workspace fallback: %v", err)
	}

	// personal-* 官方个人网关不走工作区降级。
	officialCtx := WithPersonalProviderModels(memberCtx)
	if _, err := r.ResolveForUser(officialCtx, member.SubjectID, ModelRef{GatewayID: "personal-openai", Model: "gpt-5.4"}); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("personal provider gateway expected ErrSecretUnavailable, got %v", err)
	}
	if _, err := r.ResolveUserWorkspaceCredential(memberCtx, member.SubjectID, "ws-a", "personal-openai", 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("personal provider gateway expected ErrInvalid, got %v", err)
	}

	// CredentialAuthority 实时撤权立即生效。
	authority.denied = true
	if _, err := r.ResolveForUser(memberCtx, member.SubjectID, ref); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked authority allowed fallback: %v", err)
	}
	if _, err := r.ResolveUserWorkspaceCredential(memberCtx, member.SubjectID, "ws-a", "ja-test", 1); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked authority allowed frozen lookup: %v", err)
	}
	authority.denied = false

	// 工作区撤销共享凭据后，冻结版本与新解析都不可用。
	if _, err := r.DeleteWorkspace(wsAdminCtx, DeleteWorkspaceCredentialRequest{WorkspaceID: "ws-a", GatewayID: "ja-test", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ResolveUserWorkspaceCredential(memberCtx, member.SubjectID, "ws-a", "ja-test", 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("deleted workspace credential still resolved frozen version: %v", err)
	}
	if _, err := r.ResolveForUser(memberCtx, member.SubjectID, ref); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("deleted workspace credential still resolved new request: %v", err)
	}
}
