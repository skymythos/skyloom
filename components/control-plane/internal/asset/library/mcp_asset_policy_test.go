package assetlibrary_test

import (
	"errors"
	"reflect"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func TestMCPAssetPolicyOrdinaryLifecycleAndGatewayProjection(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", iam.WorkspaceMember)
	other := principal("other", "workspace-b", iam.WorkspaceMember)
	reader := principal("reader", "workspace-a", iam.WorkspaceMember)
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}

	asset, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{
		WorkspaceID: "workspace-a",
		Kind:        assetlibrary.KindMCP,
		Name:        "ordinary-mcp",
		DisplayName: "Ordinary MCP",
		Content:     []byte(`{"mcpServers":{"ordinary":{"url":"https://mcp.example.test/mcp"}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 初始读取：未配置时默认开启、沿用入口默认策略、revision=0。
	initial, err := service.GetMCPAssetPolicy(t.Context(), reader, asset.ID)
	if err != nil || initial.Builtin || !initial.Enabled || initial.DefaultPolicy != "" || len(initial.ToolPolicies) != 0 || initial.Revision != 0 {
		t.Fatalf("unexpected initial policy: %+v err=%v", initial, err)
	}
	if _, err := service.GetMCPAssetPolicy(t.Context(), other, asset.ID); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("cross-workspace read allowed: %v", err)
	}

	// 无维护权限的其它工作区成员与服务账号不能保存策略。
	for _, p := range []iam.Principal{other, {SubjectID: "svc", Kind: iam.UserKindService, PlatformRole: iam.PlatformRoleAdmin}} {
		if _, err := service.SaveMCPAssetPolicy(t.Context(), p, assetlibrary.SaveMCPAssetPolicyRequest{
			AssetID: asset.ID,
			Enabled: true,
		}); !errors.Is(err, assetlibrary.ErrForbidden) {
			t.Fatalf("unauthorized save accepted for %+v: %v", p, err)
		}
	}

	// 输入校验：非法工具名、非法决策、非法默认策略均返回 ErrInvalid。
	for _, req := range []assetlibrary.SaveMCPAssetPolicyRequest{
		{AssetID: asset.ID, Enabled: true, DefaultPolicy: "bogus"},
		{AssetID: asset.ID, Enabled: true, ToolPolicies: map[string]assetlibrary.MCPToolExecutionPolicy{"bad name": assetlibrary.MCPToolPolicyAllow}},
		{AssetID: asset.ID, Enabled: true, ToolPolicies: map[string]assetlibrary.MCPToolExecutionPolicy{"read": "bogus"}},
		{AssetID: asset.ID, Enabled: true, ToolPolicies: map[string]assetlibrary.MCPToolExecutionPolicy{"read": ""}},
	} {
		if _, err := service.SaveMCPAssetPolicy(t.Context(), owner, req); !errors.Is(err, assetlibrary.ErrInvalid) {
			t.Fatalf("invalid request accepted %+v: %v", req, err)
		}
	}

	// 维护者保存：默认 ask，read=allow，drop=deny。
	saved, err := service.SaveMCPAssetPolicy(t.Context(), owner, assetlibrary.SaveMCPAssetPolicyRequest{
		AssetID:       asset.ID,
		Enabled:       true,
		DefaultPolicy: assetlibrary.MCPToolPolicyAsk,
		ToolPolicies: map[string]assetlibrary.MCPToolExecutionPolicy{
			"read": assetlibrary.MCPToolPolicyAllow,
			"drop": assetlibrary.MCPToolPolicyDeny,
		},
		ExpectedRevision: 0,
	})
	if err != nil || saved.Revision != 1 || saved.DefaultPolicy != assetlibrary.MCPToolPolicyAsk || saved.ToolPolicies["drop"] != assetlibrary.MCPToolPolicyDeny {
		t.Fatalf("save failed: %+v err=%v", saved, err)
	}
	gw, err := service.BuiltinMCPToolPolicy(t.Context(), asset.ID)
	if err != nil || gw.Builtin || !gw.Enabled || gw.AllowedTools != nil || !reflect.DeepEqual(gw.DeniedTools, []string{"drop"}) {
		t.Fatalf("unexpected gateway policy: %+v err=%v", gw, err)
	}

	// 乐观锁冲突。
	if _, err := service.SaveMCPAssetPolicy(t.Context(), owner, assetlibrary.SaveMCPAssetPolicyRequest{
		AssetID:          asset.ID,
		Enabled:          true,
		ExpectedRevision: 0,
	}); !errors.Is(err, assetlibrary.ErrRevisionConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}

	// DefaultPolicy=deny 时仅 allow/ask 工具可进入网关 AllowedTools；全无则为空切片 []。
	saved, err = service.SaveMCPAssetPolicy(t.Context(), admin, assetlibrary.SaveMCPAssetPolicyRequest{
		AssetID:       asset.ID,
		Enabled:       true,
		DefaultPolicy: assetlibrary.MCPToolPolicyDeny,
		ToolPolicies: map[string]assetlibrary.MCPToolExecutionPolicy{
			"read":  assetlibrary.MCPToolPolicyAllow,
			"write": assetlibrary.MCPToolPolicyAsk,
			"drop":  assetlibrary.MCPToolPolicyDeny,
		},
		ExpectedRevision: 1,
	})
	if err != nil || saved.Revision != 2 {
		t.Fatalf("default deny save failed: %+v err=%v", saved, err)
	}
	gw, err = service.BuiltinMCPToolPolicy(t.Context(), asset.ID)
	if err != nil || !gw.Enabled || !reflect.DeepEqual(gw.AllowedTools, []string{"read", "write"}) {
		t.Fatalf("default deny gateway projection = %+v err=%v", gw, err)
	}

	// 关闭资产总开关。
	saved, err = service.SaveMCPAssetPolicy(t.Context(), owner, assetlibrary.SaveMCPAssetPolicyRequest{
		AssetID:          asset.ID,
		Enabled:          false,
		DefaultPolicy:    assetlibrary.MCPToolPolicyDeny,
		ExpectedRevision: 2,
	})
	if err != nil || saved.Enabled {
		t.Fatalf("disable failed: %+v err=%v", saved, err)
	}
	gw, err = service.BuiltinMCPToolPolicy(t.Context(), asset.ID)
	if err != nil || gw.Enabled {
		t.Fatalf("disabled ordinary asset stayed enabled: %+v err=%v", gw, err)
	}
}

func TestMCPAssetPolicyBuiltinPreservesEnabledAndNarrowsOnly(t *testing.T) {
	service, admin, member, id := builtinPolicyFixture(t)

	// 未开放的内置 MCP 普通成员不可读，企业管理员可读。
	if _, err := service.GetMCPAssetPolicy(t.Context(), member, id); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("member read closed builtin policy: %v", err)
	}
	adminView, err := service.GetMCPAssetPolicy(t.Context(), admin, id)
	if err != nil || !adminView.Builtin || adminView.Enabled {
		t.Fatalf("admin read closed builtin policy = %+v err=%v", adminView, err)
	}

	// 开放内置 MCP 并限制为 ["old_tool", "new_tool"]。
	if _, err := service.SaveBuiltinMCPPolicy(t.Context(), admin, assetlibrary.SaveBuiltinMCPPolicyRequest{
		AssetID:      id,
		Enabled:      true,
		AllowedTools: []string{"old_tool"},
	}); err != nil {
		t.Fatal(err)
	}

	// 非管理员不能保存内置 MCP 策略；管理员保存时即使传 Enabled=false 也不会关闭全局开关。
	if _, err := service.SaveMCPAssetPolicy(t.Context(), member, assetlibrary.SaveMCPAssetPolicyRequest{
		AssetID: id,
		Enabled: true,
	}); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("member saved builtin policy: %v", err)
	}
	saved, err := service.SaveMCPAssetPolicy(t.Context(), admin, assetlibrary.SaveMCPAssetPolicyRequest{
		AssetID:       id,
		Enabled:       false,
		DefaultPolicy: assetlibrary.MCPToolPolicyDeny,
		ToolPolicies: map[string]assetlibrary.MCPToolExecutionPolicy{
			"old_tool": assetlibrary.MCPToolPolicyAsk,
			"new_tool": assetlibrary.MCPToolPolicyAllow, // 超出 BuiltinMCPPolicy.AllowedTools，不能放宽！
		},
		ExpectedRevision: 0,
	})
	if err != nil || !saved.Enabled || !saved.Builtin {
		t.Fatalf("builtin asset policy save = %+v err=%v", saved, err)
	}

	gw, err := service.BuiltinMCPToolPolicy(t.Context(), id)
	if err != nil || !gw.Enabled || !reflect.DeepEqual(gw.AllowedTools, []string{"old_tool"}) {
		t.Fatalf("builtin policy widened or wrong: %+v err=%v", gw, err)
	}

	// 单工具 deny 对内置 MCP 同样生效。
	if _, err := service.SaveMCPAssetPolicy(t.Context(), admin, assetlibrary.SaveMCPAssetPolicyRequest{
		AssetID:          id,
		DefaultPolicy:    assetlibrary.MCPToolPolicyAllow,
		ToolPolicies:     map[string]assetlibrary.MCPToolExecutionPolicy{"old_tool": assetlibrary.MCPToolPolicyDeny},
		ExpectedRevision: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.AuthorizeBuiltinTool(t.Context(), id, "old_tool"); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("denied builtin tool still authorized: %v", err)
	}
	if err := service.UseMCPAssetPolicyStore(nil); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("nil store accepted: %v", err)
	}
}
