package identity_test

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestEmailUserBindRebindAndUnbindLifecycle(t *testing.T) {
	runIdentityLinkLifecycleSuite(t, identitytest.NewMemoryRepository())
}

func TestPostgresEmailUserBindRebindAndUnbindLifecycle(t *testing.T) {
	pool, repository, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	runIdentityLinkLifecycleSuite(t, repository)
}

func runIdentityLinkLifecycleSuite(t *testing.T, repository identity.Repository) {
	t.Helper()
	service := identity.NewService(repository)
	admin, err := service.Bootstrap(t.Context(), identity.BootstrapInput{
		Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple",
		OrganizationName: "Acme", OrganizationSlug: "acme",
	})
	if err != nil {
		t.Fatal(err)
	}
	adminPrincipal, err := service.ResolveActivePrincipal(t.Context(), admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	adminSession, err := service.Login(t.Context(), admin.Email, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	memberPassword := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("m", 32)))
	memberCreated, err := service.CreatePlatformAccount(t.Context(), adminPrincipal, "member@example.com", "Member", identity.PlatformRoleMember, memberPassword)
	if err != nil {
		t.Fatal(err)
	}
	memberSession, err := service.Login(t.Context(), "member@example.com", memberPassword)
	if err != nil {
		t.Fatal(err)
	}

	feishuA := identity.ExternalIdentity{
		OrganizationID: identity.DefaultOrganizationID, ConnectionID: identity.DefaultOrganizationID + ":feishu", Provider: "feishu", ExternalTenantID: "tenant-a",
		Issuer: "https://open.feishu.cn", Subject: "ou_alpha", Email: "im-other-email@corp.example", DisplayName: "Feishu Alpha",
	}
	linked, err := service.BindExternalIdentity(t.Context(), admin.ID, feishuA)
	if err != nil || linked.UserID != admin.ID || linked.Subject != "ou_alpha" {
		t.Fatalf("BindExternalIdentity = %#v, err=%v", linked, err)
	}
	// 绑定的 IM 邮箱不同，不得覆盖原平台账户邮箱。
	if refreshed, findErr := repository.FindUserByID(t.Context(), admin.ID); findErr != nil || refreshed.Email != "admin@example.com" {
		t.Fatalf("email mutated after bind: %#v, %v", refreshed, findErr)
	}
	// 同一主体幂等绑定自身成功。
	if again, bindErr := service.BindExternalIdentity(t.Context(), admin.ID, feishuA); bindErr != nil || again.Subject != "ou_alpha" {
		t.Fatalf("idempotent bind = %#v, %v", again, bindErr)
	}
	// 绑定后同时支持邮箱密码与 IM 外部登录，且 ResolveLinkedPrincipal 可用。
	extLogin, err := service.ExternalLogin(t.Context(), feishuA, identity.ExternalLoginConfig{OrganizationID: identity.DefaultOrganizationID, ExternalTenantID: "tenant-a"})
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := service.Authenticate(t.Context(), extLogin.Token); !ok || p.SubjectID != admin.ID {
		t.Fatalf("ExternalLogin principal=%#v ok=%t", p, ok)
	}
	if p, err := service.ResolveLinkedPrincipal(t.Context(), identity.ExternalIdentityReference(feishuA)); err != nil || p.SubjectID != admin.ID {
		t.Fatalf("ResolveLinkedPrincipal=%#v err=%v", p, err)
	}

	// 另一账号试图抢占已被占用的 IM 身份必须失败。
	if _, err := service.BindExternalIdentity(t.Context(), memberCreated.User.UserID, feishuA); !errors.Is(err, identity.ErrExternalIdentityAlreadyLinked) {
		t.Fatalf("stealing linked IM error=%v, want ErrExternalIdentityAlreadyLinked", err)
	}

	// 自动开户的纯 IM 账号（无密码）禁止直接解绑，但可以换绑到未占用的新 IM。
	feishuIMOnly := identity.ExternalIdentity{
		ConnectionID: identity.DefaultOrganizationID + ":feishu", Provider: "feishu", ExternalTenantID: "tenant-a",
		Issuer: "https://open.feishu.cn", Subject: "ou_im_only", Email: "imonly@example.com", DisplayName: "IM Only",
	}
	imOnlySession, err := service.ExternalLogin(t.Context(), feishuIMOnly, identity.ExternalLoginConfig{OrganizationID: identity.DefaultOrganizationID, ExternalTenantID: "tenant-a", AutoProvision: true})
	if err != nil {
		t.Fatal(err)
	}
	imOnlyPrincipal, ok := service.Authenticate(t.Context(), imOnlySession.Token)
	if !ok {
		t.Fatal("im-only session invalid")
	}
	if err := service.UnbindExternalIdentity(t.Context(), imOnlySession.Token, identity.DefaultOrganizationID); !errors.Is(err, identity.ErrPasswordRequiredBeforeUnbind) {
		t.Fatalf("unbind without password error=%v", err)
	}
	feishuIMOnlyNext := feishuIMOnly
	feishuIMOnlyNext.Subject = "ou_im_only_next"
	if _, err := service.BindExternalIdentity(t.Context(), imOnlyPrincipal.SubjectID, feishuIMOnlyNext); err != nil {
		t.Fatalf("rebind without password failed: %v", err)
	}
	if _, err := service.ExternalLogin(t.Context(), feishuIMOnly, identity.ExternalLoginConfig{OrganizationID: identity.DefaultOrganizationID, ExternalTenantID: "tenant-a"}); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("old subject login after rebind error=%v", err)
	}
	// 设置本地密码后可以解绑；未绑定后再解绑返回 ErrNotFound。
	if err := service.ChangePassword(t.Context(), imOnlySession.Token, "", "im only password long enough"); err != nil {
		t.Fatal(err)
	}
	if err := service.UnbindExternalIdentity(t.Context(), imOnlySession.Token, identity.DefaultOrganizationID); err != nil {
		t.Fatalf("unbind after setting password failed: %v", err)
	}
	if err := service.UnbindExternalIdentity(t.Context(), imOnlySession.Token, identity.DefaultOrganizationID); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("repeat unbind error=%v", err)
	}

	// 管理员自助解绑 feishuA 后，member 可绑定 feishuA；管理员自己仍可用原密码登录。
	if status, err := service.ActiveIdentityLink(t.Context(), adminSession.Token, identity.DefaultOrganizationID); err != nil || !status.HasPassword || status.Link == nil || status.Link.Subject != "ou_alpha" {
		t.Fatalf("ActiveIdentityLink before unbind = %#v, err=%v", status, err)
	}
	if err := service.UnbindExternalIdentity(t.Context(), adminSession.Token, identity.DefaultOrganizationID); err != nil {
		t.Fatal(err)
	}
	if status, err := service.ActiveIdentityLink(t.Context(), adminSession.Token, identity.DefaultOrganizationID); err != nil || !status.HasPassword || status.Link != nil {
		t.Fatalf("ActiveIdentityLink after unbind = %#v, err=%v", status, err)
	}
	if _, err := service.ExternalLogin(t.Context(), feishuA, identity.ExternalLoginConfig{OrganizationID: identity.DefaultOrganizationID, ExternalTenantID: "tenant-a"}); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("unbound admin still logged in with IM: %v", err)
	}
	if _, err := service.Login(t.Context(), admin.Email, "correct horse battery staple"); err != nil {
		t.Fatalf("admin password login after unbind failed: %v", err)
	}

	if _, err := service.BindExternalIdentity(t.Context(), memberCreated.User.UserID, feishuA); err != nil {
		t.Fatalf("member bind after release failed: %v", err)
	}
	// 管理员删除 member 后，其占用的 feishuA 被释放，管理员可重新绑回 feishuA。
	if err := service.DeleteUser(t.Context(), adminPrincipal, memberCreated.User.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.BindExternalIdentity(t.Context(), admin.ID, feishuA); err != nil {
		t.Fatalf("rebind after user deletion failed: %v", err)
	}
	if status, err := service.ActiveIdentityLink(t.Context(), memberSession.Token, identity.DefaultOrganizationID); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("deleted member session accepted: %#v, %v", status, err)
	}
}
