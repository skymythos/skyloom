package application

import (
	"context"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	connectorbroker "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/broker"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type cultivationLarkFixture struct {
	grant        connectorbroker.Grant
	document     connectorbroker.ExternalDocument
	grantErr     error
	fetchErr     error
	grantRequest connectorbroker.ResolveGrantRequest
	fetchURL     string
}

func (f *cultivationLarkFixture) ResolveTaskGrant(_ context.Context, request connectorbroker.ResolveGrantRequest) (connectorbroker.Grant, error) {
	f.grantRequest = request
	return f.grant, f.grantErr
}

func (f *cultivationLarkFixture) FetchTaskDocument(_ context.Context, request connectorbroker.FetchDocumentRequest) (connectorbroker.ExternalDocument, error) {
	f.fetchURL = request.URL
	return f.document, f.fetchErr
}

func cultivationLarkPrincipal() identity.Principal {
	return identity.Principal{SubjectID: "u1", Memberships: []identity.Membership{{UserID: "u1", WorkspaceID: "w1", OrganizationID: "org-1"}}}
}

func TestCultivationLarkMaterialReadsThroughUserGrant(t *testing.T) {
	t.Parallel()
	fixture := &cultivationLarkFixture{grant: connectorbroker.Grant{ConnectionID: "conn"}, document: connectorbroker.ExternalDocument{Markdown: "# 需求"}}
	content, reason := (employeeCultivationMaterials{lark: fixture}).ReadCultivationMaterial(
		t.Context(), cultivationLarkPrincipal(),
		employee.CultivationMaterial{Kind: employee.CultivationMaterialLark, URL: "https://team.feishu.cn/docx/doc123"},
		employee.ExecutionScope{WorkspaceID: "w1"},
	)
	if reason != "" || content != "# 需求" {
		t.Fatalf("content=%q reason=%q", content, reason)
	}
	if fixture.grantRequest != (connectorbroker.ResolveGrantRequest{OrganizationID: "org-1", WorkspaceID: "w1", UserID: "u1", Provider: "feishu"}) {
		t.Fatalf("grant request = %#v", fixture.grantRequest)
	}
	if fixture.fetchURL != "https://team.feishu.cn/docx/doc123" {
		t.Fatalf("fetch url = %q", fixture.fetchURL)
	}
}

func TestCultivationLarkMaterialReportsUnavailableReasons(t *testing.T) {
	t.Parallel()
	principal := cultivationLarkPrincipal()
	noOrganization := identity.Principal{SubjectID: "u1"}
	cases := []struct {
		name      string
		principal identity.Principal
		scope     employee.ExecutionScope
		url       string
		grantErr  error
		fetchErr  error
		markdown  string
		missing   bool
		want      string
	}{
		{name: "no connector", principal: principal, scope: employee.ExecutionScope{WorkspaceID: "w1"}, url: "https://team.feishu.cn/docx/doc123", missing: true, want: "lark_connector_unavailable"},
		{name: "no workspace", principal: principal, url: "https://team.feishu.cn/docx/doc123", want: "lark_workspace_required"},
		{name: "no organization", principal: noOrganization, scope: employee.ExecutionScope{WorkspaceID: "w1"}, url: "https://team.feishu.cn/docx/doc123", want: "lark_organization_required"},
		{name: "not a Lark URL", principal: principal, scope: employee.ExecutionScope{WorkspaceID: "w1"}, url: "https://example.com/docx/doc123", want: "lark_invalid_url"},
		{name: "no connection", principal: principal, scope: employee.ExecutionScope{WorkspaceID: "w1"}, url: "https://team.feishu.cn/docx/doc123", grantErr: connectorbroker.ErrNotFound, want: "lark_connection_not_found"},
		{name: "missing scope", principal: principal, scope: employee.ExecutionScope{WorkspaceID: "w1"}, url: "https://team.feishu.cn/docx/doc123", fetchErr: enterpriseconnector.ErrScopeMissing, want: "lark_scope_missing"},
		{name: "expired authorization", principal: principal, scope: employee.ExecutionScope{WorkspaceID: "w1"}, url: "https://team.feishu.cn/docx/doc123", fetchErr: enterpriseconnector.ErrAuthorizationExpired, want: "lark_authorization_expired"},
		{name: "revoked connection", principal: principal, scope: employee.ExecutionScope{WorkspaceID: "w1"}, url: "https://team.feishu.cn/docx/doc123", fetchErr: enterpriseconnector.ErrConnectionRevoked, want: "lark_connection_revoked"},
		{name: "provider unavailable", principal: principal, scope: employee.ExecutionScope{WorkspaceID: "w1"}, url: "https://team.feishu.cn/docx/doc123", fetchErr: enterpriseconnector.ErrProviderUnavailable, want: "lark_provider_unavailable"},
		{name: "empty document", principal: principal, scope: employee.ExecutionScope{WorkspaceID: "w1"}, url: "https://team.feishu.cn/docx/doc123", want: "lark_document_empty"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := &cultivationLarkFixture{grant: connectorbroker.Grant{ConnectionID: "conn"}, document: connectorbroker.ExternalDocument{Markdown: tc.markdown}, grantErr: tc.grantErr, fetchErr: tc.fetchErr}
			var documents cultivationLarkDocuments
			if !tc.missing {
				documents = fixture
			}
			content, reason := (employeeCultivationMaterials{lark: documents}).ReadCultivationMaterial(
				t.Context(), tc.principal,
				employee.CultivationMaterial{Kind: employee.CultivationMaterialLark, URL: tc.url}, tc.scope,
			)
			if content != "" || reason != tc.want {
				t.Fatalf("content=%q reason=%q want=%q", content, reason, tc.want)
			}
		})
	}
}

func TestCultivationLarkProviderUsesDocumentHost(t *testing.T) {
	t.Parallel()
	for rawURL, want := range map[string]string{
		"https://team.feishu.cn/docx/doc123":     "feishu",
		"https://team.larksuite.com/docx/doc123": "lark",
	} {
		provider, ok := cultivationLarkProvider(rawURL)
		if !ok || provider != want {
			t.Fatalf("%s provider=%q ok=%v", rawURL, provider, ok)
		}
	}
	if _, ok := cultivationLarkProvider("http://team.feishu.cn/docx/doc123"); ok {
		t.Fatal("non-HTTPS URL accepted")
	}
}
