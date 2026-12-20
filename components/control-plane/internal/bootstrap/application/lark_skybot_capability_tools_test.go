package application

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotcapabilities"
)

type stubSkybotCapMgr struct {
	matches       []skybotcapabilities.SearchMatch
	snapshot      skybotcapabilities.Snapshot
	installCalls  int
	uninstallCall int
	lastInstall   skybotcapabilities.InstallRequest
}

func (s *stubSkybotCapMgr) List(context.Context, iam.Principal, string) (skybotcapabilities.Snapshot, error) {
	return s.snapshot, nil
}

func (s *stubSkybotCapMgr) Search(_ context.Context, _ iam.Principal, _ string, query, kind string) ([]skybotcapabilities.SearchMatch, error) {
	out := make([]skybotcapabilities.SearchMatch, 0, len(s.matches))
	for _, m := range s.matches {
		if kind != "" && m.Kind != kind {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(m.ID+" "+m.DisplayName), strings.ToLower(query)) {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

func (s *stubSkybotCapMgr) Install(_ context.Context, _ iam.Principal, req skybotcapabilities.InstallRequest) (skybotcapabilities.Snapshot, error) {
	s.installCalls++
	s.lastInstall = req
	return s.snapshot, nil
}

func (s *stubSkybotCapMgr) Uninstall(_ context.Context, _ iam.Principal, kind, id, _ string) (skybotcapabilities.Snapshot, error) {
	s.uninstallCall++
	return skybotcapabilities.Snapshot{Revision: s.snapshot.Revision + 1, SyncStatus: skybotcapabilities.SyncSynced}, nil
}

func findRuntimeTool(tools []agentruntime.RuntimeTool, name string) agentruntime.RuntimeTool {
	for _, tool := range tools {
		if tool.Definition().ProviderName() == name {
			return tool
		}
	}
	return agentruntime.RuntimeTool{}
}

func TestSkybotCapabilityNativeToolsSearchInstallCancelAndUninstall(t *testing.T) {
	f := newNativeToolsFixture(t)
	mgr := &stubSkybotCapMgr{
		matches: []skybotcapabilities.SearchMatch{
			{Kind: skybotcapabilities.KindMCP, ID: "mcp-linear", DisplayName: "Linear MCP", Status: skybotcapabilities.StatusAuthRequired},
			{Kind: skybotcapabilities.KindSkill, ID: "skill-review", DisplayName: "Code Review", Status: skybotcapabilities.StatusReady},
		},
		snapshot: skybotcapabilities.Snapshot{
			Revision:   7,
			SyncStatus: skybotcapabilities.SyncSynced,
			Items: []skybotcapabilities.InstalledCapability{{
				Kind: skybotcapabilities.KindMCP, ID: "mcp-linear", DisplayName: "Linear MCP",
				Enabled: true, Status: skybotcapabilities.StatusAuthRequired,
			}},
		},
	}
	resolver := newNativePlatformOperationTools(nil, f.principals, f.operations, mgr).(*nativePlatformOperationTools)
	tools, prompt, err := resolver.ResolveNativeTurnTools(t.Context(), f.principal, f.principal.WorkspaceIDs[0], "conversation", "durable-native-turn", f.ask)
	if err != nil || len(tools) != 8 || !strings.Contains(prompt, skybotCapabilityInstallTool) {
		t.Fatalf("tools=%d err=%v prompt=%q", len(tools), err, prompt)
	}
	assertNoRuntimeTool(t, tools, "system_skill_read__v1")

	// 1. Search
	searchTool := findRuntimeTool(tools, skybotCapabilitySearchTool)
	out, err := searchTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		WorkspaceID: f.principal.WorkspaceIDs[0], TurnID: "durable-native-turn", Name: skybotCapabilitySearchTool,
		Arguments: json.RawMessage(`{"query":"linear","kind":"mcp"}`),
	})
	if err != nil || !strings.Contains(string(out), "mcp-linear") {
		t.Fatalf("search out=%s err=%v", out, err)
	}

	// 2. Cancelled install does not call Install
	f.action, f.decision = "decline", "cancel"
	installTool := findRuntimeTool(tools, skybotCapabilityInstallTool)
	out, err = installTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		WorkspaceID: f.principal.WorkspaceIDs[0], TurnID: "durable-native-turn", Name: skybotCapabilityInstallTool,
		Arguments: json.RawMessage(`{"kind":"mcp","id":"mcp-linear"}`),
	})
	if err != nil || mgr.installCalls != 0 || !strings.Contains(string(out), `"status":"cancelled"`) {
		t.Fatalf("cancelled install out=%s calls=%d err=%v", out, mgr.installCalls, err)
	}

	// 3. Approved install returns connectorAuthUrl for auth_required MCP
	f.action, f.decision = "accept", "confirm"
	out, err = installTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		WorkspaceID: f.principal.WorkspaceIDs[0], TurnID: "durable-native-turn", Name: skybotCapabilityInstallTool,
		Arguments: json.RawMessage(`{"kind":"mcp","id":"mcp-linear"}`),
	})
	if err != nil || mgr.installCalls != 1 {
		t.Fatalf("approved install out=%s calls=%d err=%v", out, mgr.installCalls, err)
	}
	wantURL := "/w/" + f.principal.WorkspaceIDs[0] + "/connectors?connector=mcp-linear"
	if !strings.Contains(string(out), `"authorizationRequired":true`) || !strings.Contains(string(out), wantURL) {
		t.Fatalf("expected auth redirect in %s", out)
	}

	// 4. Approved uninstall calls Uninstall
	uninstallTool := findRuntimeTool(tools, skybotCapabilityUninstallTool)
	out, err = uninstallTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		WorkspaceID: f.principal.WorkspaceIDs[0], TurnID: "durable-native-turn", Name: skybotCapabilityUninstallTool,
		Arguments: json.RawMessage(`{"kind":"mcp","id":"mcp-linear"}`),
	})
	if err != nil || mgr.uninstallCall != 1 || !strings.Contains(string(out), `"status":"uninstalled"`) {
		t.Fatalf("uninstall out=%s calls=%d err=%v", out, mgr.uninstallCall, err)
	}
}
