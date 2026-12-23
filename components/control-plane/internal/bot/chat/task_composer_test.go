package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"strings"
	"testing"
)

type composerMCP struct{ calls int }

func (r *composerMCP) ResolveSelectedMCP(_ context.Context, _ iam.Principal, _, _ string, q *artifactruntime.Selection) ([]native.MCPServer, error) {
	r.calls++
	if q.EnvironmentID != "dev" {
		return nil, workspaceagent.ErrForbidden
	}
	return []native.MCPServer{{Name: "configured", URL: "https://mcp.example", Headers: []native.HTTPHeader{{Name: "Authorization", Value: "owner-secret"}}}}, nil
}
func TestTaskComposerResolvesFrozenSourcesWithUserAuthorization(t *testing.T) {
	repo := chattest.NewMemoryRepository()
	modes, _ := workspaceagent.NewActionModeService(repo)
	skills := &skillSnapshotResolver{}
	mcp := &composerMCP{}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Skills: skills, ActionModes: modes})
	if err := app.SetMCPResolver(mcp); err != nil {
		t.Fatal(err)
	}
	p := iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"ws"}}
	q := &native.ComposerSelection{ActionMode: "smart_approval", WorkMode: "plan", Thinking: &native.ThinkingSelection{ConfigID: "effort", Value: "high"}, Documents: []native.ComposerDocument{{Name: "需求.md", Text: "原文"}}, Skills: []native.CapabilityReference{{ID: "skill", Version: "1"}}, MCPSelection: json.RawMessage(`{"environmentId":"dev","artifacts":[]}`)}
	result, err := app.ResolveSessionComposer(t.Context(), p, "ws", "message", q)
	if err != nil || !strings.Contains(result.Instructions, "原文") || !strings.Contains(result.Instructions, "原始版本正文") || len(result.MCPServers) != 1 || skills.calls != 1 || mcp.calls != 1 {
		t.Fatal(result, err)
	}
	raw, _ := json.Marshal(q)
	if strings.Contains(string(raw), "owner-secret") {
		t.Fatal("credential entered frozen selection")
	}
	if _, err = app.ResolveSessionComposer(t.Context(), p, "foreign", "message", q); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal("foreign workspace accepted:", err)
	}
	if _, err = modes.Update(t.Context(), p.SubjectID, workspaceagent.UpdateActionModeRequest{WorkspaceID: "ws", Scope: workspaceagent.ActionModeScopeWorkspaceMaximum, Mode: workspaceagent.ActionModeConfirmEach, ExpectedRevision: 0}); err != nil {
		t.Fatal(err)
	}
	if _, err = app.ResolveSessionComposer(t.Context(), p, "ws", "message", q); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal("workspace maximum ignored:", err)
	}
}
func TestTaskComposerRejectsMalformedOrUnavailableSources(t *testing.T) {
	app := &workspaceagent.Application{}
	p := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	if _, err := app.ResolveSessionComposer(t.Context(), p, "ws", "id", nil); err != nil {
		t.Fatal(err)
	}
	cases := []*native.ComposerSelection{{Thinking: &native.ThinkingSelection{Value: "high"}}, {WorkMode: "unknown"}, {Agents: []native.CapabilityReference{{ID: "one", Version: "1"}, {ID: "one", Version: "1"}}}, {Documents: []native.ComposerDocument{{Name: "a", Text: "\x00"}}}, {Documents: []native.ComposerDocument{{Name: "a", Text: strings.Repeat("x", (64<<10)+1)}}}, {ActionMode: "automatic"}, {MCPSelection: json.RawMessage(`{`)}}
	for _, q := range cases {
		if _, err := app.ResolveSessionComposer(t.Context(), p, "ws", "id", q); err == nil {
			t.Fatal("malformed source accepted")
		}
	}
	for _, q := range []*native.ComposerSelection{{Skills: []native.CapabilityReference{{ID: "skill", Version: "1"}}}, {MCPSelection: json.RawMessage(`{"environmentId":"dev","artifacts":[]}`)}} {
		if _, err := app.ResolveSessionComposer(t.Context(), p, "ws", "id", q); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
			t.Fatal("unavailable source accepted:", err)
		}
	}
}
