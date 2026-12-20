package application

import (
	"context"
	"encoding/json"
	"errors"
	integrations "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"strings"
	"testing"
	"unicode/utf8"
)

type composerInstallationResolver struct {
	calls int
	err   error
}

func (r *composerInstallationResolver) ResolveRuntime(_ context.Context, p iam.Principal, ws, use string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
	r.calls++
	if p.SubjectID != "owner" || ws != "ws" || use != "message" || selection.EnvironmentID != "dev" {
		return artifactruntime.Payload{}, errors.New("forbidden")
	}
	return artifactruntime.Payload{Configurations: []artifactruntime.Configuration{{Binding: selection.Artifacts[0], Content: json.RawMessage(`{"mcpServers":{"configured":{"url":"https://mcp.example","headers":{"Authorization":"owner-secret"}}}}`)}}}, r.err
}
func TestComposerMCPResolverUsesExactReleaseAndCurrentAuthorization(t *testing.T) {
	t.Parallel()
	source := &composerInstallationResolver{}
	r := chatMCPResolver{configurations: source}
	p := iam.Principal{SubjectID: "owner"}
	q := &artifactruntime.Selection{EnvironmentID: "dev", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: "asset", Version: "1", TemplateVersion: "1"}}}
	servers, err := r.ResolveSelectedMCP(t.Context(), p, "ws", "message", q)
	if err != nil || len(servers) != 1 || source.calls != 1 {
		t.Fatal(servers, err)
	}
	if servers[0].CapabilityID != "asset" || servers[0].ReleaseVersion != "1" || servers[0].CapabilityName != "configured" {
		t.Fatalf("authorized MCP identity lost: %+v", servers[0])
	}
	q.Artifacts[0].TemplateVersion = "2"
	if _, err = r.ResolveSelectedMCP(t.Context(), p, "ws", "message", q); err == nil || source.calls != 1 {
		t.Fatal("unreleased template reached runtime resolver")
	}
	q.Artifacts[0].TemplateVersion = "1"
	source.err = errors.New("revoked")
	if _, err = r.ResolveSelectedMCP(t.Context(), p, "ws", "message", q); err == nil {
		t.Fatal("revoked source accepted")
	}
	if servers, err = r.ResolveSelectedMCP(t.Context(), p, "ws", "message", nil); err != nil || servers != nil {
		t.Fatal(servers, err)
	}
	q.Artifacts = nil
	if servers, err = r.ResolveSelectedMCP(t.Context(), p, "ws", "message", q); err != nil || len(servers) != 0 {
		t.Fatal(servers, err)
	}
}

func TestSelectedMCPKeepsHeadersPrivateAndRejectsAmbiguousDefinitions(t *testing.T) {
	t.Parallel()
	c := artifactruntime.Configuration{Content: json.RawMessage(`{"mcpServers":{"private-name":{"url":"https://mcp.example.com","headers":{"authorization":"Bearer owner-secret","X-Trace":"one"}}}}`)}
	server, err := integrations.SelectedMCPServer(c)
	if err != nil || !strings.HasPrefix(server.Name, "selected-") || server.URL != "https://mcp.example.com" || len(server.Headers) != 2 {
		t.Fatalf("server=%#v err=%v", server, err)
	}
	for _, body := range []string{`{}`, `{"mcpServers":{"a":{"url":"x"},"b":{"url":"y"}}}`, `{"mcpServers":{"a":{"url":"x","headers":{"Authorization":"one","authorization":"two"}}}}`, `{"mcpServers":{"a":{"url":"x","headers":{"X-Trace":"one\r\ntwo"}}}}`} {
		c.Content = json.RawMessage(body)
		if _, err = integrations.SelectedMCPServer(c); err == nil {
			t.Fatalf("ambiguous or injected MCP accepted: %s", body)
		}
	}
}
func TestMemberReceiptClipsAtUTF8Boundary(t *testing.T) {
	t.Parallel()
	got := memberTextPrefix("你好世界", 7)
	if got != "你好" || !utf8.ValidString(got) {
		t.Fatalf("invalid prefix %q", got)
	}
	if memberTextPrefix("你好", 10) != "你好" {
		t.Fatal("short receipt changed")
	}
}
