package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

type stubLarkEnterpriseAuthority struct {
	enabled     bool
	appScopes   []string
	connections []enterpriseconnector.LarkCLIConnection
	secretToken string
}

func (s *stubLarkEnterpriseAuthority) LarkMCPEnabled(context.Context) (bool, error) {
	return s.enabled, nil
}

func (s *stubLarkEnterpriseAuthority) ResolveLarkMCPApplicationScopes(context.Context, enterpriseconnector.Principal, string) (bool, []string, error) {
	return s.enabled, slices.Clone(s.appScopes), nil
}

func (s *stubLarkEnterpriseAuthority) ListLarkCLIConnections(context.Context, enterpriseconnector.Principal, string) ([]enterpriseconnector.LarkCLIConnection, error) {
	return slices.Clone(s.connections), nil
}

func (s *stubLarkEnterpriseAuthority) WithLarkCLICredential(_ context.Context, _ enterpriseconnector.Principal, req enterpriseconnector.LarkCLIRequest, use func(enterpriseconnector.LarkCLIAccess) error) error {
	for _, c := range s.connections {
		if c.ID == req.ConnectionID {
			return use(enterpriseconnector.LarkCLIAccess{
				Provider:         c.Provider,
				AppID:            c.AppID,
				ExternalSubject:  c.ExternalSubject,
				ExternalTenantID: c.ExternalTenantID,
				UserAccessToken:  s.secretToken,
				GrantedScopes:    slices.Clone(c.GrantedScopes),
			})
		}
	}
	return enterpriseconnector.ErrNotFound
}

func TestBuiltinMCPLarkHandlerGrantsAndSharedGroupIsolation(t *testing.T) {
	service, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.SetBuiltinMCPs(OfficialMCPs()); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("k", 32)
	ent := &stubLarkEnterpriseAuthority{
		enabled:     true,
		appScopes:   []string{"offline_access", "im:message:readonly", "docx:document:readonly"},
		secretToken: "uat-secret-token-xyz",
		connections: []enterpriseconnector.LarkCLIConnection{{
			ID:               "conn-personal",
			Provider:         "lark",
			AppID:            "cli_app_1",
			ExternalSubject:  "ou_user_1",
			ExternalTenantID: "tenant-1",
			GrantedScopes:    []string{"im:message:readonly"},
			Ready:            true,
			Active:           true,
		}},
	}
	handler := BuiltinMCPLarkHandler(BuiltinMCPLarkConfig{
		Assets:     service,
		Enterprise: ent,
		ResolveUser: func(_ context.Context, userID string) (iam.Principal, error) {
			return iam.Principal{
				SubjectID:    userID,
				WorkspaceIDs: []string{"ws-1"},
				Memberships:  []iam.Membership{{WorkspaceID: "ws-1", OrganizationID: "org-1", Role: iam.WorkspaceMember}},
			}, nil
		},
		Token:                 token,
		FileBridgeBase:        "http://control-plane.internal:8080",
		ResolveConsoleBaseURL: func(context.Context) (string, error) { return "https://console.skymythos.test/", nil },
		Now:                   func() time.Time { return time.Unix(1700000000, 0).UTC() },
	})

	call := func(reqBody api.BuiltinLarkRequest) api.BuiltinLarkGrant {
		t.Helper()
		raw, _ := json.Marshal(reqBody)
		req := httptest.NewRequest(http.MethodPost, api.BuiltinLarkPath, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out api.BuiltinLarkGrant
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	disc := call(api.BuiltinLarkRequest{Mode: api.LarkModeDiscover, AssetID: OfficialMCPID("lark"), OwnerUserID: "user-1", WorkspaceID: "ws-1"})
	if !disc.Enabled || disc.UserAccessToken != "" || len(disc.AppUserScopes) != 3 || disc.FileBridgeToken == "" {
		t.Fatalf("unexpected discover grant: %+v", disc)
	}
	if !strings.Contains(disc.AuthorizationGuidance, "[前往授权](https://console.skymythos.test/w/ws-1/connectors?type=enterprise)") {
		t.Fatalf("expected absolute console guidance link, got %q", disc.AuthorizationGuidance)
	}

	sharedGrant := call(api.BuiltinLarkRequest{
		Mode:        api.LarkModeCall,
		AssetID:     OfficialMCPID("lark"),
		OwnerUserID: "user-1",
		WorkspaceID: "ws-1",
		Purpose:     api.FormatLarkSharedGroupPurpose("lark", "tenant-1", "oc_group_1"),
	})
	if !sharedGrant.Shared || sharedGrant.GroupChatID != "oc_group_1" || sharedGrant.UserAccessToken != "uat-secret-token-xyz" {
		t.Fatalf("unexpected shared call grant: %+v", sharedGrant)
	}
	claims, ok := VerifyFileBridgeToken(token, sharedGrant.FileBridgeToken, time.Unix(1700000060, 0).UTC())
	if !ok || !claims.Shared || claims.OwnerUserID != "user-1" {
		t.Fatalf("unexpected bridge token claims: ok=%v claims=%+v", ok, claims)
	}

	policyHandler := BuiltinMCPPolicyHandlerWithLark(service, token, nil, ent.LarkMCPEnabled)
	polBody, _ := json.Marshal(api.BuiltinPolicyRequest{AssetID: OfficialMCPID("lark")})
	polReq := httptest.NewRequest(http.MethodPost, api.BuiltinPolicyPath, bytes.NewReader(polBody))
	polReq.Header.Set("Authorization", "Bearer "+token)
	polRec := httptest.NewRecorder()
	policyHandler.ServeHTTP(polRec, polReq)
	if polRec.Code != http.StatusOK || !strings.Contains(polRec.Body.String(), `"enabled":true`) {
		t.Fatalf("policy sync failed: code=%d body=%s", polRec.Code, polRec.Body.String())
	}
}

type stubManagedSessionLookup struct {
	runID string
}

func (s stubManagedSessionLookup) GetSession(context.Context, string, string) (autopilot.Session, []autopilot.SessionEvent, error) {
	return autopilot.Session{ID: "sess-1", WorkspaceID: "ws-1", ManagedRunID: s.runID}, nil, nil
}

func TestPopulateFileBridgeSignsManagedRunID(t *testing.T) {
	secret := strings.Repeat("m", 32)
	now := time.Unix(1700000000, 0).UTC()
	grant := api.BuiltinLarkGrant{OwnerUserID: "user-1"}
	cfg := BuiltinMCPLarkConfig{
		Token:          secret,
		FileBridgeBase: "http://cp.internal:8080",
		Sessions:       stubManagedSessionLookup{runID: "mrun-99"},
		Now:            func() time.Time { return now },
	}
	populateFileBridge(t.Context(), &grant, cfg, api.BuiltinLarkRequest{
		WorkspaceID:   "ws-1",
		EnvironmentID: "default",
		ManagedCall:   &api.ManagedToolCall{WorkspaceID: "ws-1", SessionID: "sess-1", ServerName: "lark", ToolName: "lark_im_messages_send"},
	})
	claims, ok := VerifyFileBridgeToken(secret, grant.FileBridgeToken, now.Add(time.Minute))
	if !ok || claims.ManagedRunID != "mrun-99" {
		t.Fatalf("expected ManagedRunID=mrun-99, got ok=%v claims=%+v", ok, claims)
	}
}
