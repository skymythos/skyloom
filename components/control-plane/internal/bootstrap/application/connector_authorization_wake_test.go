package application

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/enterprisebridge"
)

type stubCustomConnectorService struct {
	customconnector.Service
	outcome customconnector.FinishOutcome
}

func (s stubCustomConnectorService) Finish(context.Context, customconnector.OAuthCallback) (customconnector.FinishOutcome, error) {
	return s.outcome, nil
}

type stubEnterpriseAuthService struct {
	enterpriseconnector.Service
	outcome enterpriseconnector.AuthorizationOutcome
}

func (s stubEnterpriseAuthService) FinishAuthorization(context.Context, enterpriseconnector.OAuthCallback) (enterpriseconnector.AuthorizationOutcome, error) {
	return s.outcome, nil
}

func TestOAuthCallbackWiringEmitsConnectorGrantsForAllKinds(t *testing.T) {
	t.Parallel()
	var emitted []workspaceagent.ConnectorAuthorizationGrant
	routes := newAuthRoutes(
		connectorsModule{
			enterpriseHTTP: enterprisebridge.Handler{
				Service: stubEnterpriseAuthService{
					outcome: enterpriseconnector.AuthorizationOutcome{
						Purpose: enterpriseconnector.PurposeContentGrant,
						Connection: enterpriseconnector.ContentConnection{
							ID:          "conn-lark-1",
							OwnerUserID: "user-1",
							WorkspaceID: "ws-1",
							Provider:    "feishu",
							Revision:    3,
						},
					},
				},
			},
			custom: stubCustomConnectorService{
				outcome: customconnector.FinishOutcome{
					WorkspaceID: "ws-1",
					ConnectorID: "notion-mcp",
					OwnerUserID: "user-1",
					Revision:    2,
					ReturnTo:    "/w/ws-1/connectors",
				},
			},
		},
		fakeAuthenticator{},
		nil,
		func(grant workspaceagent.ConnectorAuthorizationGrant) {
			emitted = append(emitted, grant)
		},
	)

	rec1 := httptest.NewRecorder()
	routes.enterprise.FinishAuthorization(rec1, httptest.NewRequest(http.MethodGet, "/auth/enterprise/feishu/callback?state=s1&code=c1", nil))
	if rec1.Code != http.StatusFound {
		t.Fatalf("enterprise callback status = %d", rec1.Code)
	}

	rec2 := httptest.NewRecorder()
	routes.customConnectorCallback(rec2, httptest.NewRequest(http.MethodGet, "/auth/custom-connectors/callback?state=s2&code=c2", nil))
	if rec2.Code != http.StatusFound {
		t.Fatalf("custom callback status = %d", rec2.Code)
	}

	if len(emitted) != 2 {
		t.Fatalf("emitted grants = %+v, want 2", emitted)
	}
	if emitted[0].ConnectorKind != workspaceagent.ConnectorKindLark || emitted[0].Provider != "feishu" || emitted[0].CredentialRevision != 3 {
		t.Fatalf("unexpected lark grant: %+v", emitted[0])
	}
	if emitted[1].ConnectorKind != workspaceagent.ConnectorKindCustomMCP || emitted[1].ConnectorID != "notion-mcp" || emitted[1].CredentialRevision != 2 {
		t.Fatalf("unexpected custom_mcp grant: %+v", emitted[1])
	}

	// 登录回调不得触发连接器等待唤醒。
	loginOnly := routes.enterprise
	loginOnly.Service = stubEnterpriseAuthService{
		outcome: enterpriseconnector.AuthorizationOutcome{Purpose: enterpriseconnector.PurposeLogin},
	}
	rec3 := httptest.NewRecorder()
	loginOnly.FinishAuthorization(rec3, httptest.NewRequest(http.MethodGet, "/auth/enterprise/feishu/callback?state=s3&code=c3", nil))
	if len(emitted) != 2 {
		t.Fatalf("login purpose unexpectedly emitted grant: %+v", emitted)
	}
}
