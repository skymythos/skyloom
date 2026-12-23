package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestBuiltinMCPPolicyHandlerServesOrdinaryDeniedTools(t *testing.T) {
	service, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	owner := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws-1"}, Memberships: []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceMember}}}
	asset, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{
		WorkspaceID: "ws-1",
		Kind:        assetlibrary.KindMCP,
		Name:        "team-mcp",
		DisplayName: "Team MCP",
		Content:     []byte(`{"mcpServers":{"team":{"url":"https://mcp.example.test/mcp"}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveMCPAssetPolicy(t.Context(), owner, assetlibrary.SaveMCPAssetPolicyRequest{
		AssetID:       asset.ID,
		Enabled:       true,
		DefaultPolicy: assetlibrary.MCPToolPolicyAllow,
		ToolPolicies:  map[string]assetlibrary.MCPToolExecutionPolicy{"delete_all": assetlibrary.MCPToolPolicyDeny},
	}); err != nil {
		t.Fatal(err)
	}

	token := strings.Repeat("t", 32)
	handler := BuiltinMCPPolicyHandler(service, token, nil)
	body, _ := json.Marshal(api.BuiltinPolicyRequest{AssetID: asset.ID})
	req := httptest.NewRequest(http.MethodPost, api.BuiltinPolicyPath, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got api.BuiltinPolicy
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Builtin || !got.Enabled || got.AllowedTools != nil || !reflect.DeepEqual(got.DeniedTools, []string{"delete_all"}) {
		t.Fatalf("unexpected gateway policy response: %+v", got)
	}
}

type approvalProbe struct {
	calls   int
	allowed bool
	err     error
}

func (p *approvalProbe) ConsumeMCPApproval(_ context.Context, call api.ManagedToolCall) (bool, error) {
	p.calls++
	return p.allowed && call.RequiresApproval, p.err
}

func TestManagedCallRequiresCurrentAndFrozenPolicy(t *testing.T) {
	service, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	owner := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}, Memberships: []iam.Membership{{WorkspaceID: "ws", Role: iam.WorkspaceMember}}}
	asset, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "ws", Kind: assetlibrary.KindMCP, Name: "docs", DisplayName: "Docs", Content: []byte(`{"mcpServers":{"docs":{"url":"https://example.test/mcp"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.SaveMCPAssetPolicy(t.Context(), owner, assetlibrary.SaveMCPAssetPolicyRequest{AssetID: asset.ID, Enabled: true, DefaultPolicy: "ask", ToolPolicies: map[string]assetlibrary.MCPToolExecutionPolicy{"read": "allow", "write": "ask", "delete": "deny"}})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("t", 32)
	for _, tc := range []struct {
		name, tool                string
		frozenAsk, grant, allowed bool
		consume                   int
		status                    int
		err                       error
	}{
		{"allow", "read", false, false, true, 0, 200, nil},
		{"agent ask", "read", true, false, false, 1, 200, nil},
		{"approved once", "read", true, true, true, 1, 200, nil},
		{"live ask", "write", false, false, false, 1, 200, nil},
		{"default ask", "another", false, false, false, 1, 200, nil},
		{"deny before consume", "delete", true, true, false, 0, 200, nil},
		{"storage error", "write", true, true, false, 1, 503, errors.New("store down")},
		{"missing name", "", true, true, false, 0, 400, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &approvalProbe{allowed: tc.grant, err: tc.err}
			handler := BuiltinMCPPolicyHandler(service, token, probe)
			call := &api.ManagedToolCall{WorkspaceID: "ws", SessionID: "session", ServerName: "docs", ToolName: tc.tool, ArgumentsHash: strings.Repeat("a", 64), RequiresApproval: tc.frozenAsk}
			body, err := json.Marshal(api.BuiltinPolicyRequest{AssetID: asset.ID, ManagedCall: call})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, api.BuiltinPolicyPath, bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.status || probe.calls != tc.consume {
				t.Fatalf("status=%d calls=%d body=%s", rec.Code, probe.calls, rec.Body)
			}
			if rec.Code != http.StatusOK {
				return
			}
			var got api.BuiltinPolicy
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.ManagedCallAllowed != tc.allowed {
				t.Fatalf("response=%+v err=%v", got, err)
			}
		})
	}
}
