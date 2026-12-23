package assetlibrary_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func TestAgentRoleTagsAuthorizationAndLifecycle(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err := service.SetAgentCapabilityValidator(managedCapabilityValidatorFunc(func(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	if err := service.UseAgentRoleTagStore(nil); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("nil store err = %v, want ErrInvalid", err)
	}

	member := principal("member", "workspace-a", identity.WorkspaceMember)
	wsAdmin := principal("ws-admin", "workspace-a", identity.WorkspaceAdmin)
	otherWSAdmin := principal("other-admin", "workspace-b", identity.WorkspaceAdmin)
	platformOps := identity.Principal{SubjectID: "ops", PlatformRole: identity.PlatformRoleOperations}
	platformAdmin := identity.Principal{SubjectID: "p-admin", PlatformRole: identity.PlatformRoleAdmin}
	serviceUser := identity.Principal{SubjectID: "svc", Kind: identity.UserKindService, PlatformRole: identity.PlatformRoleAdmin}

	// 未登录不可读
	if _, err := service.ListAgentRoleTags(t.Context(), identity.Principal{}); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("anonymous list = %v, want ErrForbidden", err)
	}

	// 普通成员可读默认 4 个内置核心角色
	initial, err := service.ListAgentRoleTags(t.Context(), member)
	if err != nil || len(initial) != 4 {
		t.Fatalf("initial tags = %+v, err=%v", initial, err)
	}
	wantIDs := []string{"architect", "developer", "reviewer", "tester"}
	for i, want := range wantIDs {
		if initial[i].ID != want || !initial[i].Builtin || initial[i].Customized {
			t.Fatalf("initial[%d] = %+v, want builtin %s", i, initial[i], want)
		}
	}

	// 成员、跨工作区管理员、Platform Operations、Service 账号均被拒绝写操作
	for _, denied := range []identity.Principal{member, otherWSAdmin, platformOps, serviceUser} {
		if _, err = service.CreateAgentRoleTag(t.Context(), denied, assetlibrary.CreateAgentRoleTagRequest{WorkspaceID: "workspace-a", Label: "运维专家"}); !errors.Is(err, assetlibrary.ErrForbidden) {
			t.Fatalf("create by %s = %v, want ErrForbidden", denied.SubjectID, err)
		}
		if _, err = service.SaveAgentRoleTag(t.Context(), denied, assetlibrary.SaveAgentRoleTagRequest{WorkspaceID: "workspace-a", ID: "developer", Label: "研发", ExpectedRevision: 1}); !errors.Is(err, assetlibrary.ErrForbidden) {
			t.Fatalf("save by %s = %v, want ErrForbidden", denied.SubjectID, err)
		}
		if err = service.DeleteAgentRoleTag(t.Context(), denied, assetlibrary.DeleteAgentRoleTagRequest{WorkspaceID: "workspace-a", ID: "developer"}); !errors.Is(err, assetlibrary.ErrForbidden) {
			t.Fatalf("delete by %s = %v, want ErrForbidden", denied.SubjectID, err)
		}
	}

	// 本工作区 WorkspaceAdmin 可创建自定义标签
	created, err := service.CreateAgentRoleTag(t.Context(), wsAdmin, assetlibrary.CreateAgentRoleTagRequest{WorkspaceID: "workspace-a", Label: "安全合规"})
	if err != nil || created.Builtin || created.Customized || created.Revision != 1 || !strings.HasPrefix(created.ID, "role-") {
		t.Fatalf("created = %+v, err=%v", created, err)
	}

	// PlatformAdmin 无需 workspaceId 也可创建并校验重名（大小写不敏感）
	createdEN, err := service.CreateAgentRoleTag(t.Context(), platformAdmin, assetlibrary.CreateAgentRoleTagRequest{ID: "security-ops", Label: "SecOps"})
	if err != nil || createdEN.ID != "security-ops" {
		t.Fatalf("createdEN = %+v, err=%v", createdEN, err)
	}
	if _, err = service.CreateAgentRoleTag(t.Context(), platformAdmin, assetlibrary.CreateAgentRoleTagRequest{Label: "secops"}); !errors.Is(err, assetlibrary.ErrNameExists) {
		t.Fatalf("duplicate label err = %v, want ErrNameExists", err)
	}
	if _, err = service.CreateAgentRoleTag(t.Context(), platformAdmin, assetlibrary.CreateAgentRoleTagRequest{ID: "uncategorized", Label: "非法保留词"}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("reserved id err = %v, want ErrInvalid", err)
	}

	// 绑定标签发布一个员工资产，随后重命名和删除内置标签均不破坏该员工资产读取
	agentContent := []byte(strings.Replace(string(managedRoleContent()), `,"capabilityRefs":`, `,"roles":["developer","security-ops"],"capabilityRefs":`, 1))
	asset, err := service.Create(t.Context(), member, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "dev-sec-agent", DisplayName: "DevSec", Content: agentContent})
	if err != nil {
		t.Fatal(err)
	}
	published, err := service.Publish(t.Context(), member, assetlibrary.PublishRequest{AssetID: asset.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "init", ExpectedRevision: asset.Revision})
	if err != nil {
		t.Fatal(err)
	}

	// 重命名内置标签（保持 builtin=true，置 customized=true）
	renamed, err := service.SaveAgentRoleTag(t.Context(), wsAdmin, assetlibrary.SaveAgentRoleTagRequest{WorkspaceID: "workspace-a", ID: "developer", Label: "全栈开发", ExpectedRevision: 1})
	if err != nil || !renamed.Builtin || !renamed.Customized || renamed.Revision != 2 || renamed.Label != "全栈开发" {
		t.Fatalf("renamed = %+v, err=%v", renamed, err)
	}
	if _, err = service.SaveAgentRoleTag(t.Context(), wsAdmin, assetlibrary.SaveAgentRoleTagRequest{WorkspaceID: "workspace-a", ID: "developer", Label: "冲突", ExpectedRevision: 1}); !errors.Is(err, assetlibrary.ErrRevisionConflict) {
		t.Fatalf("stale save err = %v, want ErrRevisionConflict", err)
	}

	// 方案 A：允许删除已绑定的内置标签
	if err = service.DeleteAgentRoleTag(t.Context(), wsAdmin, assetlibrary.DeleteAgentRoleTagRequest{WorkspaceID: "workspace-a", ID: "developer", ExpectedRevision: 1}); !errors.Is(err, assetlibrary.ErrRevisionConflict) {
		t.Fatalf("stale delete err = %v, want ErrRevisionConflict", err)
	}
	if err = service.DeleteAgentRoleTag(t.Context(), wsAdmin, assetlibrary.DeleteAgentRoleTagRequest{WorkspaceID: "workspace-a", ID: "developer", ExpectedRevision: 2}); err != nil {
		t.Fatalf("delete bound builtin tag err = %v", err)
	}

	// 原已发布员工资产仍可正常读取且保留历史不可变快照
	gotAsset, err := service.Get(t.Context(), member, published.ID)
	if err != nil || len(gotAsset.Releases) != 1 {
		t.Fatalf("get bound asset after role deletion = %+v, err=%v", gotAsset, err)
	}
	parsed, err := assetlibrary.ParseAgentContent(gotAsset.Releases[0].Content)
	if err != nil || len(parsed.ManagedRole.Roles) != 2 {
		t.Fatalf("release snapshot corrupted = %+v, err=%v", parsed.ManagedRole, err)
	}
}
