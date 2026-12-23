package application

import (
	"encoding/json"
	"errors"
	"net/url"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
)

func personalReportSnapshot() environmentconfig.UseSnapshot {
	return environmentconfig.UseSnapshot{Values: map[string]string{"artifact.LARK_USER_ACCESS_TOKEN": "user-fixture"}, FrozenValues: []environmentconfig.SecretValue{{Key: "LARK_USER_ACCESS_TOKEN", UserID: "owner", ArtifactKind: environmentconfig.ArtifactMCP}}, RenderedContent: json.RawMessage(`{"mcpServers":{"lark":{"url":"https://mcp.example/mcp","headers":{"Authorization":"Bearer user-fixture"}}}}`)}
}

func TestLarkReportMCPForcesPersonalRequestIdentity(t *testing.T) {
	t.Parallel()
	s := personalReportSnapshot()
	raw, err := personalLarkConfiguration(s, "owner")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Servers map[string]reportMCPServer `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &data) != nil {
		t.Fatal("invalid configuration")
	}
	u, err := url.Parse(data.Servers["lark"].URL)
	if err != nil || u.Query().Get("tokenMode") != "user_access_token" || u.Query().Get("domain") != "https://open.larksuite.com" || data.Servers["lark"].Headers["Authorization"] != "Bearer user-fixture" {
		t.Fatalf("identity not pinned: %v", err)
	}
}

func TestLarkReportMCPRejectsPlatformOtherOwnerAndEmbeddedIdentity(t *testing.T) {
	t.Parallel()
	for _, mutate := range []func(*environmentconfig.UseSnapshot){
		func(s *environmentconfig.UseSnapshot) { s.FrozenValues[0].UserID = "" },
		func(s *environmentconfig.UseSnapshot) { s.FrozenValues[0].UserID = "another" },
		func(s *environmentconfig.UseSnapshot) { s.FrozenValues[0].ArtifactKind = "" },
		func(s *environmentconfig.UseSnapshot) {
			s.Values = map[string]string{"platform.LARK_USER_ACCESS_TOKEN": "user-fixture"}
		},
		func(s *environmentconfig.UseSnapshot) {
			s.RenderedContent = json.RawMessage(`{"mcpServers":{"lark":{"url":"https://mcp.example/mcp","headers":{"Authorization":"Bearer platform"}}}}`)
		},
	} {
		s := personalReportSnapshot()
		mutate(&s)
		if _, err := personalLarkConfiguration(s, "owner"); !errors.Is(err, nativereport.ErrForbidden) {
			t.Fatalf("shared identity accepted: %v", err)
		}
	}
	for _, endpoint := range []string{"https://mcp.example/mcp?userAccessToken=other", "https://user:secret@mcp.example/mcp", "https://mcp.example/mcp#fragment"} {
		server := reportMCPServer{URL: endpoint, Headers: map[string]string{"Authorization": "Bearer user-fixture"}}
		if _, err := personalLarkServer(server, "user-fixture"); !errors.Is(err, nativereport.ErrInvalid) {
			t.Fatalf("embedded identity accepted: %v", err)
		}
	}
}

func TestReportToolFailureKeepsVersionForDeliveryRetry(t *testing.T) {
	t.Parallel()
	raw, err := reportToolResult(nativereport.Version{ID: "report-1", State: "creating_unknown"}, nativereport.ErrUnknown)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Report nativereport.Version `json:"report"`
		Code   string               `json:"failureCode"`
	}
	if json.Unmarshal(raw, &result) != nil || result.Report.ID != "report-1" || result.Code != "report.document_creation_unknown" {
		t.Fatalf("lost durable failure: %s", raw)
	}
}
