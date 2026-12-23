package assetlibrary_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func TestAgentCardIsTheAgentAssetContentContract(t *testing.T) {
	service, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	owner := principal("owner", "workspace-a", identity.WorkspaceMember)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a",
		Kind:        assetlibrary.KindAgent,
		Name:        "api-contract-reviewer",
		DisplayName: "API Contract Reviewer",
		Content:     validAgentCard(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Kind != assetlibrary.KindAgent || created.Draft == nil {
		t.Fatalf("created Agent asset = %#v", created)
	}
	var card assetlibrary.AgentCard
	if err = json.Unmarshal(created.Draft.Content, &card); err != nil {
		t.Fatal(err)
	}
	if card.Version != "2.4.1" || len(card.SupportedInterfaces) != 2 || card.SupportedInterfaces[0].ProtocolBinding != "JSONRPC" || card.Capabilities == nil || !card.Capabilities.Streaming {
		t.Fatalf("Agent Card = %#v", card)
	}

	flow, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindFlow, Name: "delivery", DisplayName: "Delivery", Content: []byte(`{"nodes":[]}`)})
	if err != nil {
		t.Fatal(err)
	}
	agents, err := service.List(t.Context(), owner, assetlibrary.ListRequest{WorkspaceID: "workspace-a", Scope: assetlibrary.ScopeWorkspace, Kind: assetlibrary.KindAgent})
	if err != nil || len(agents) != 1 || agents[0].ID != created.ID {
		t.Fatalf("Agent list = %#v, %v", agents, err)
	}
	flows, err := service.List(t.Context(), owner, assetlibrary.ListRequest{WorkspaceID: "workspace-a", Scope: assetlibrary.ScopeWorkspace, Kind: assetlibrary.KindFlow})
	if err != nil || len(flows) != 1 || flows[0].ID != flow.ID {
		t.Fatalf("Flow list = %#v, %v", flows, err)
	}
}

func TestAgentCardAllowsOptionalEndpointVariablesOnlyOnOperationURL(t *testing.T) {
	base := string(validAgentCard(t))
	for _, endpoint := range []string{"https://{{artifact.AGENT_HOST}}/a2a", "{{platform.AGENT_URL}}"} {
		content := strings.Replace(base, "https://agents.example.com/api-reviewer/a2a", endpoint, 1)
		if _, err := assetlibrary.ParseAgentCard([]byte(content)); err != nil {
			t.Fatalf("endpoint template %q rejected: %v", endpoint, err)
		}
	}
	for _, endpoint := range []string{"http://{{artifact.AGENT_HOST}}/a2a", "https://user@{{artifact.AGENT_HOST}}/a2a", "{{UNKNOWN}}", "https://{{artifact.lower}}/a2a", "https://agents.example/a2a?next={{other.KEY}}", "https://agents.example/a2a?next={artifact.AGENT_HOST}"} {
		content := strings.Replace(base, "https://agents.example.com/api-reviewer/a2a", endpoint, 1)
		if _, err := assetlibrary.ParseAgentCard([]byte(content)); err == nil {
			t.Fatalf("unsafe endpoint template %q accepted", endpoint)
		}
	}
}

func TestAgentCardValidationFailsClosed(t *testing.T) {
	tests := map[string]string{
		"missing required skills":      `{"name":"Reviewer","description":"Review APIs","supportedInterfaces":[{"url":"https://agents.example.com/a2a","protocolBinding":"JSONRPC","protocolVersion":"1.0"}],"version":"1.0.0","capabilities":{},"defaultInputModes":["text/plain"],"defaultOutputModes":["text/plain"]}`,
		"non HTTPS operation endpoint": `{"name":"Reviewer","description":"Review APIs","supportedInterfaces":[{"url":"http://agents.example.com/a2a","protocolBinding":"JSONRPC","protocolVersion":"1.0"}],"version":"1.0.0","capabilities":{},"defaultInputModes":["text/plain"],"defaultOutputModes":["text/plain"],"skills":[{"id":"review","name":"Review","description":"Review APIs","tags":["api"]}]}`,
		"patch protocol version":       `{"name":"Reviewer","description":"Review APIs","supportedInterfaces":[{"url":"https://agents.example.com/a2a","protocolBinding":"JSONRPC","protocolVersion":"1.0.1"}],"version":"1.0.0","capabilities":{},"defaultInputModes":["text/plain"],"defaultOutputModes":["text/plain"],"skills":[{"id":"review","name":"Review","description":"Review APIs","tags":["api"]}]}`,
		"empty skill tags":             `{"name":"Reviewer","description":"Review APIs","supportedInterfaces":[{"url":"https://agents.example.com/a2a","protocolBinding":"JSONRPC","protocolVersion":"1.0"}],"version":"1.0.0","capabilities":{},"defaultInputModes":["text/plain"],"defaultOutputModes":["text/plain"],"skills":[{"id":"review","name":"Review","description":"Review APIs","tags":[]}]}`,
		"embedded credentials":         `{"name":"Reviewer","description":"Review APIs","supportedInterfaces":[{"url":"https://agents.example.com/a2a","protocolBinding":"JSONRPC","protocolVersion":"1.0"}],"version":"1.0.0","capabilities":{},"defaultInputModes":["text/plain"],"defaultOutputModes":["text/plain"],"skills":[{"id":"review","name":"Review","description":"Review APIs","tags":["api"]}],"credentials":{"token":"secret"}}`,
	}
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", identity.WorkspaceMember)
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "review-" + slugForTest(name), DisplayName: "Reviewer", Content: []byte(content)})
			if !errors.Is(err, assetlibrary.ErrInvalidAgentCard) {
				t.Fatalf("error = %v, want ErrInvalidAgentCard", err)
			}
		})
	}
}

func TestAgentDraftCannotReplaceCardWithArbitraryMarketplaceManifest(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", identity.WorkspaceMember)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "reviewer", DisplayName: "Reviewer", Content: validAgentCard(t)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: created.Revision, Content: []byte(`{"role":"reviewer","skills":["marketplace-skill"]}`)})
	if !errors.Is(err, assetlibrary.ErrInvalidAgentCard) {
		t.Fatalf("save error = %v, want ErrInvalidAgentCard", err)
	}
	loaded, err := service.Get(t.Context(), owner, created.ID)
	if err != nil || loaded.Revision != created.Revision || loaded.Draft == nil {
		t.Fatalf("loaded = %#v, %v", loaded, err)
	}
}

func validAgentCard(t *testing.T) []byte {
	t.Helper()
	return []byte(`{
		"name":"API Contract Reviewer",
		"description":"Review API compatibility and caller impact.",
		"supportedInterfaces":[
			{"url":"https://agents.example.com/api-reviewer/a2a","protocolBinding":"JSONRPC","protocolVersion":"1.0"},
			{"url":"https://agents.example.com/api-reviewer/grpc","protocolBinding":"GRPC","protocolVersion":"1.0","tenant":"public"}
		],
		"provider":{"organization":"SkyMythos","url":"https://skymythos.ai"},
		"version":"2.4.1",
		"documentationUrl":"https://skymythos.ai/docs/agents/api-reviewer",
		"iconUrl":"https://assets.skymythos.ai/agents/api-reviewer.svg",
		"capabilities":{"streaming":true,"pushNotifications":true,"extendedAgentCard":true,"extensions":[{"uri":"urn:skymythos:audit-evidence:v1","description":"Audit evidence","required":false,"params":{"format":"json"}}]},
		"securitySchemes":{"oidc":{"openIdConnectSecurityScheme":{"openIdConnectUrl":"https://identity.example.com/.well-known/openid-configuration"}}},
		"securityRequirements":[{"schemes":{"oidc":{"list":["agent.invoke"]}}}],
		"defaultInputModes":["text/plain","application/json"],
		"defaultOutputModes":["text/plain","application/json"],
		"skills":[{"id":"api-change-analysis","name":"API Change Analysis","description":"Find breaking API changes.","tags":["openapi","compatibility"],"examples":["Compare two OpenAPI documents"],"inputModes":["application/json"],"outputModes":["application/json"]}],
		"signatures":[{"protected":"eyJhbGciOiJFUzI1NiJ9","signature":"c2lnbmF0dXJl"}]
	}`)
}

func slugForTest(value string) string {
	result := make([]byte, 0, len(value))
	for index := range len(value) {
		char := value[index]
		if char >= 'a' && char <= 'z' {
			result = append(result, char)
		} else if len(result) == 0 || result[len(result)-1] != '-' {
			result = append(result, '-')
		}
	}
	for len(result) > 0 && result[len(result)-1] == '-' {
		result = result[:len(result)-1]
	}
	return string(result)
}
