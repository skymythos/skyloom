package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

type stubInstalledCapabilitiesResolver struct {
	snapshot workspaceagent.InstalledCapabilitySnapshot
	err      error
	calls    int
}

func (s *stubInstalledCapabilitiesResolver) ResolveActiveCapabilities(context.Context, iam.Principal, string, string) (workspaceagent.InstalledCapabilitySnapshot, error) {
	return s.snapshot, s.err
}

func (s *stubInstalledCapabilitiesResolver) EnsureRuntimeCapabilities(context.Context, iam.Principal, string, string) (workspaceagent.InstalledCapabilitySnapshot, error) {
	s.calls++
	return s.snapshot, s.err
}

func TestMergeMCPServersDeduplicatesAndSoftSkipsInvalidPolicy(t *testing.T) {
	policy := mcpendpoint.Policy{}
	filtered := workspaceagent.FilterInstalledMCPServers([]native.MCPServer{
		{CapabilityID: "mcp-public", Name: "public", URL: "https://mcp.example.com/sse"},
		{CapabilityID: "mcp-loopback", Name: "bad-local", URL: "http://127.0.0.1:9000/sse"},
		{CapabilityID: "mcp-stdio-bad", Name: "bad-stdio", Type: "stdio", Command: "", URL: "https://x.test"},
	}, policy)
	if len(filtered) != 1 || filtered[0].CapabilityID != "mcp-public" {
		t.Fatalf("unexpected filtered servers: %+v", filtered)
	}
	merged := workspaceagent.MergeMCPServers(
		[]native.MCPServer{{CapabilityID: "mcp-public", Name: "selected-public"}},
		append(filtered, native.MCPServer{CapabilityID: "mcp-extra", Name: "extra", URL: "https://extra.example.com/sse"}),
	)
	if len(merged) != 2 || merged[0].Name != "selected-public" || merged[1].CapabilityID != "mcp-extra" {
		t.Fatalf("unexpected merged servers: %+v", merged)
	}
}

func TestFreezeInstructionsIncludesInstalledAndDedupesSelectedSkill(t *testing.T) {
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{
		InstalledCapabilities: &stubInstalledCapabilitiesResolver{
			snapshot: workspaceagent.InstalledCapabilitySnapshot{
				MCPBindings: []artifactruntime.Binding{{Kind: "mcp", ID: "mcp-github", Version: "v2"}},
				Skills: []workspaceagent.SkillReference{
					{CapabilityID: "skill-shared", ReleaseVersion: "v1", Name: "Shared", Content: "查询飞书应收账单", Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("installed-content")}}},
					{CapabilityID: "skill-only", ReleaseVersion: "v1", Name: "Only", Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("only-content")}}},
				},
			},
		},
	})
	principal := iam.Principal{SubjectID: "user-1", Kind: iam.UserKindHuman, WorkspaceIDs: []string{"ws-1"}}
	snapshot, err := app.FreezeInstructionsForTest(context.Background(), principal, "ws-1", "", "", workspaceagent.ConversationTypeAgentSession)
	if err != nil || snapshot == nil || len(snapshot.Sources) != 3 {
		t.Fatalf("snapshot=%+v err=%v", snapshot, err)
	}
	if !strings.Contains(snapshot.Sources[0].Content, "查询飞书应收账单") || !strings.Contains(snapshot.Sources[0].Content, "无关请求请勿读取") {
		t.Fatalf("expected skill description and relevance guard in installed_skill content, got %q", snapshot.Sources[0].Content)
	}
	merged := workspaceagent.SelectedSkillInstructions(snapshot, []workspaceagent.SkillReference{
		{CapabilityID: "skill-shared", ReleaseVersion: "v2", Name: "Shared", Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("selected-content")}}},
	}, time.Now().UTC())
	sharedCount := 0
	for _, s := range merged.Sources {
		if s.ID != "skill-shared" {
			continue
		}
		sharedCount++
		if s.Kind != "selected_skill" || s.Version != "v2" {
			t.Fatalf("expected selected_skill v2 to replace installed_skill: %+v", s)
		}
	}
	if sharedCount != 1 {
		t.Fatalf("duplicate skill-shared sources: %d", sharedCount)
	}
}

func TestRuntimeUsageCountsInstalledMCPAndRejectsForeign(t *testing.T) {
	detail := workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{WorkspaceID: "ws", Type: workspaceagent.ConversationTypeAgentSession},
		Turns: []workspaceagent.Turn{{
			ID:     "turn-a",
			Status: workspaceagent.TurnRunning,
			Instructions: &workspaceagent.InstructionSnapshot{
				Sources: []workspaceagent.InstructionSource{{Kind: "installed_mcp", ID: "github", Version: "v3", Enabled: true}},
			},
		}},
	}
	appendNativeMCPUsage(t, &detail, native.Event{
		Kind: "tool", ToolID: "call-1", Status: "completed",
		MCP: &native.MCPToolIdentity{ID: "github", Name: "GitHub", ReleaseVersion: "v3"},
	})
	appendNativeMCPUsage(t, &detail, native.Event{
		Kind: "tool", ToolID: "call-2", Status: "completed",
		MCP: &native.MCPToolIdentity{ID: "foreign", Name: "Foreign", ReleaseVersion: "v1"},
	})
	usage, err := (&workspaceagent.Application{}).RuntimeUsageForTest(t.Context(), iam.Principal{}, detail)
	if err != nil || len(usage.MCP) != 1 || usage.MCP[0].ID != "github" || usage.MCP[0].CallCount != 1 {
		t.Fatalf("unexpected usage: %+v err=%v", usage, err)
	}
}

func TestLocalCapabilitiesAutoMountsInstalledSkillsAndSkippedHint(t *testing.T) {
	f := newDiscoveryFixture(t)
	ctx := t.Context()
	f.worker.ConfigPtrForTest().InstalledCapabilities = &stubInstalledCapabilitiesResolver{
		snapshot: workspaceagent.InstalledCapabilitySnapshot{
			MCPServers: []native.MCPServer{{CapabilityID: "mcp-a", Name: "MCP A", Type: "stdio", Command: "npx"}},
			Skills:     []workspaceagent.SkillReference{{CapabilityID: "skill-auto", ReleaseVersion: "v1", Name: "AutoSkill", Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("AUTO_SKILL_BODY")}}}},
			SkippedMCPs: []workspaceagent.SkippedInstalledMCP{{
				ID: "mcp-auth", Name: "Linear MCP", Status: "auth_required", Reason: "missing credentials",
			}},
		},
	}
	servers, prompt, closeBridge, err := f.worker.LocalCapabilities(ctx, f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	if !strings.Contains(prompt, "/w/"+f.run.WorkspaceID+"/connectors?connector=mcp-auth") || !strings.Contains(prompt, "Linear MCP") {
		t.Fatalf("expected skipped MCP auth guidance in prompt, got: %s", prompt)
	}
	foundMCP := false
	for _, s := range servers {
		if s.CapabilityID == "mcp-a" {
			foundMCP = true
		}
	}
	if !foundMCP {
		t.Fatalf("expected installed mcp-a in servers: %+v", servers)
	}
	skillTool := localTool(f.bridge.tools, "system_skill_read__v1")
	if skillTool.Definition().ProviderName() != "system_skill_read__v1" {
		t.Fatal("expected system_skill_read__v1 tool for auto-mounted skill")
	}
	call := agentruntime.RuntimeToolCall{
		TurnID: f.run.TurnID, WorkspaceID: f.run.WorkspaceID,
		Name: "system_skill_read__v1", Arguments: json.RawMessage(`{"skillId":"skill-auto","path":"SKILL.md"}`),
	}
	out, err := skillTool.Execute(ctx, call)
	if err != nil || !strings.Contains(string(out), "AUTO_SKILL_BODY") {
		t.Fatalf("reading installed skill failed: out=%s err=%v", out, err)
	}
}

func TestLocalCapabilitiesGroupExcludesPrivateInstalledCapabilities(t *testing.T) {
	ctx, f := newGroupDiscoveryFixture(t)
	stub := &stubInstalledCapabilitiesResolver{
		snapshot: workspaceagent.InstalledCapabilitySnapshot{
			MCPServers: []native.MCPServer{{CapabilityID: "private-mcp", Name: "Private MCP", Type: "stdio", Command: "npx"}},
			Skills:     []workspaceagent.SkillReference{{CapabilityID: "private-skill", ReleaseVersion: "v1", Name: "Priv", Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("SECRET")}}}},
		},
	}
	f.worker.ConfigPtrForTest().InstalledCapabilities = stub
	servers, _, closeBridge, err := f.worker.LocalCapabilities(ctx, f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	if stub.calls != 0 {
		t.Fatalf("expected group session not to invoke installed capabilities, got calls=%d", stub.calls)
	}
	for _, s := range servers {
		if s.CapabilityID == "private-mcp" {
			t.Fatalf("private installed MCP leaked into group session: %+v", servers)
		}
	}
}

func TestInstalledMCPLoadErrorAndPolicyRejectSurfaceVisibleWarnings(t *testing.T) {
	f := newDiscoveryFixture(t)
	ctx := t.Context()

	hasMCPServer := func(list []native.MCPServer, capabilityID string) bool {
		for _, item := range list {
			if item.CapabilityID == capabilityID {
				return true
			}
		}
		return false
	}

	// 1. 加载异常时不静默吞错：正常返回且写入明确告警提示。
	f.worker.ConfigPtrForTest().InstalledCapabilities = &stubInstalledCapabilitiesResolver{
		err: errors.New("sandbox offline"),
	}
	servers, prompt, closeBridge, err := f.worker.LocalCapabilities(ctx, f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatalf("load failure should stay non-fatal: %v", err)
	}
	closeBridge()
	if hasMCPServer(servers, "mcp-ok") || !strings.Contains(prompt, "load_failed") || !strings.Contains(prompt, "加载异常") {
		t.Fatalf("expected non-fatal load failure hint, servers=%+v prompt=%s", servers, prompt)
	}

	// 2. 策略拦截时不静默丢弃：过滤出被拒 MCP 并生成可见失败工具事件。
	f.worker.ConfigPtrForTest().InstalledCapabilities = &stubInstalledCapabilitiesResolver{
		snapshot: workspaceagent.InstalledCapabilitySnapshot{
			MCPServers: []native.MCPServer{
				{CapabilityID: "mcp-ok", Name: "Healthy MCP", URL: "https://mcp.example.com/sse"},
				{CapabilityID: "mcp-bad", Name: "Local Unsafe MCP", URL: "http://127.0.0.1:9000/sse"},
			},
		},
	}
	servers, prompt, closeBridge, err = f.worker.LocalCapabilities(ctx, f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	closeBridge()
	if !hasMCPServer(servers, "mcp-ok") || hasMCPServer(servers, "mcp-bad") {
		t.Fatalf("unexpected allowed servers: %+v", servers)
	}
	if !strings.Contains(prompt, "policy_rejected") || !strings.Contains(prompt, "Local Unsafe MCP") {
		t.Fatalf("expected policy rejection prompt warning, got: %s", prompt)
	}

	_, skipped := workspaceagent.FilterInstalledMCPServersWithSkipped([]native.MCPServer{
		{CapabilityID: "mcp-bad", Name: "Local Unsafe MCP", URL: "http://127.0.0.1:9000/sse"},
	}, mcpendpoint.Policy{})
	if len(skipped) != 1 || skipped[0].Status != "policy_rejected" {
		t.Fatalf("unexpected skipped warnings: %+v", skipped)
	}
	var emitted []native.Event
	workspaceagent.EmitInstalledMCPWarnings(ctx, func(_ context.Context, _ workspaceagent.EventType, data json.RawMessage) (time.Time, error) {
		var ev native.Event
		if err := json.Unmarshal(data, &ev); err != nil {
			t.Fatal(err)
		}
		emitted = append(emitted, ev)
		return time.Now(), nil
	}, skipped)
	if len(emitted) != 1 || emitted[0].Kind != "tool" || emitted[0].Status != "failed" || !strings.Contains(emitted[0].Title, "Local Unsafe MCP") || !strings.Contains(string(emitted[0].Data), "未通过安全策略校验") {
		t.Fatalf("unexpected emitted MCP warning event: %+v", emitted)
	}
}
