package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type selectedMCPFixture struct {
	servers []native.MCPServer
	err     error
}

func (r selectedMCPFixture) ResolveSelectedMCP(context.Context, iam.Principal, string, string, *artifactruntime.Selection) ([]native.MCPServer, error) {
	return r.servers, r.err
}

func TestQueuedSelectedMCPRequiresCurrentOwnerGrantAndEndpointPolicy(t *testing.T) {
	p := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	selection := &artifactruntime.Selection{EnvironmentID: "dev", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: "owned", Version: "1"}}}
	a := &workspaceagent.Application{}
	if err := a.SetMCPResolver(nil); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := a.ResolveSelectedMCP(t.Context(), p, "ws", "turn", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ResolveSelectedMCP(t.Context(), p, "foreign", "turn", selection); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := a.ResolveSelectedMCP(t.Context(), p, "ws", "turn", selection); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatal(err)
	}
	resolver := selectedMCPFixture{servers: []native.MCPServer{{Name: "owned", URL: "https://mcp.example", Headers: []native.HTTPHeader{{Name: "Authorization", Value: "temporary-owner-grant"}}}}}
	if err := a.SetMCPResolver(resolver); err != nil {
		t.Fatal(err)
	}
	if servers, err := a.ResolveSelectedMCP(t.Context(), p, "ws", "turn", selection); err != nil || servers[0].Headers[0].Value != "temporary-owner-grant" {
		t.Fatal(servers, err)
	}
	w := &workspaceagent.Worker{}
	turn := workspaceagent.Turn{ID: "turn", WorkspaceID: "ws", MCPSelection: selection}
	if _, err := w.SelectedMCPServersForTest(t.Context(), p, turn); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatal(err)
	}
	w.ConfigPtrForTest().SelectedMCP = resolver
	if _, err := w.SelectedMCPServersForTest(t.Context(), p, turn); err != nil {
		t.Fatal(err)
	}
	resolver.servers[0].URL = "file:///private"
	w.ConfigPtrForTest().SelectedMCP = resolver
	if _, err := w.SelectedMCPServersForTest(t.Context(), p, turn); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatal("unsafe MCP endpoint delivered", err)
	}
	resolver.servers[0] = native.MCPServer{Name: "local", Type: "stdio", Command: "npx", Args: []string{"-y", "test-tools"}}
	if _, err := w.SelectedMCPServersForTest(t.Context(), p, turn); err != nil {
		t.Fatal("valid stdio definition rejected", err)
	}
	resolver.servers[0].URL = "file:///private"
	if _, err := w.SelectedMCPServersForTest(t.Context(), p, turn); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatal("invalid stdio definition delivered", err)
	}
	resolver.err = workspaceagent.ErrForbidden
	w.ConfigPtrForTest().SelectedMCP = resolver
	if _, err := w.SelectedMCPServersForTest(t.Context(), p, turn); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal("revoked grant delivered", err)
	}
}
