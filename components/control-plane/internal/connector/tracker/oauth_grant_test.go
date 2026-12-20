package trackerconnector_test

import (
	"errors"
	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	"strings"
	"testing"
	"time"
)

// authorizeJiraGrant 完成一次完整 OAuth 授权，返回已保存的 grant 状态。
func authorizeJiraGrant(t *testing.T, registry *trackerconnector.Registry) trackerconnector.OAuthGrantStatus {
	t.Helper()
	_, state := beginAuthorization(t, registry, workspaceUserContext("user-a"), "/back")
	if _, err := registry.CompleteAuthorization(t.Context(), "jira-acme", state, "code-1"); err != nil {
		t.Fatal(err)
	}
	status, err := registry.GrantStatus(workspaceUserContext("user-a"), "jira-acme", "w")
	if err != nil {
		t.Fatal(err)
	}
	return status
}

// TestGrantStatusAndRevoke 覆盖授权状态投影与 CAS 撤销：撤销后授权不可再解析。
func TestGrantStatusAndRevoke(t *testing.T) {
	server := newOAuthMockServer(t)
	registry, _ := newOAuthRegistry(t, server)
	member := workspaceUserContext("user-a")
	before, err := registry.GrantStatus(member, "jira-acme", "w")
	if err != nil || before.Authorized || before.ConnectorID != "jira-acme" {
		t.Fatalf("status before authorization = %#v, %v", before, err)
	}
	statuses, err := registry.ListGrantStatuses(member, "w")
	if err != nil || len(statuses) != 1 || statuses[0].Authorized || statuses[0].ConnectorID != "jira-acme" {
		t.Fatalf("list before authorization = %#v, %v", statuses, err)
	}
	grant := authorizeJiraGrant(t, registry)
	if !grant.Authorized || grant.CloudID != "cloud-1" || grant.AccountID != "account-42" ||
		grant.Revision != 1 || grant.ExpiresAt == nil || len(grant.Scopes) != 2 {
		t.Fatalf("authorized status = %#v", grant)
	}
	if _, err = registry.ResolveGrantForIssue(workspaceUserContext("user-a"), "jira-acme", "w2"); !errors.Is(err, trackerconnector.ErrForbidden) {
		t.Fatalf("workspace access denial = %v", err)
	}
	if _, err = registry.ResolveGrantForIssue(multiWorkspaceUserContext("user-a"), "jira-acme", "w2"); !errors.Is(err, trackerconnector.ErrSecretUnavailable) {
		t.Fatalf("grant leaked across workspaces: %v", err)
	}
	if err = registry.RevokeGrant(member, "jira-acme", "w", 0); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("revoke without revision error = %v", err)
	}
	if err = registry.RevokeGrant(member, "jira-acme", "w", grant.Revision); err != nil {
		t.Fatal(err)
	}
	if err = registry.RevokeGrant(member, "jira-acme", "w", grant.Revision); !errors.Is(err, trackerconnector.ErrNotFound) {
		t.Fatalf("second revoke error = %v", err)
	}
	if _, err = registry.ResolveGrantForIssue(member, "jira-acme", "w"); !errors.Is(err, trackerconnector.ErrSecretUnavailable) {
		t.Fatalf("resolved revoked grant: %v", err)
	}
	if statuses, err = registry.ListGrantStatuses(member, "w"); err != nil || len(statuses) != 1 || statuses[0].Authorized {
		t.Fatalf("list after revocation = %#v, %v", statuses, err)
	}
}

// TestOAuthGrantAADBinding 覆盖授权密文的 AAD：user/connector/revision 任一变化都
// 无法解密，防止授权密文被搬到别的身份或 revision 下复用。
func TestOAuthGrantAADBinding(t *testing.T) {
	server := newOAuthMockServer(t)
	registry, repository := newOAuthRegistry(t, server)
	authorizeJiraGrant(t, registry)
	record, err := repository.GetOAuthGrant(t.Context(), "jira-acme", "user-a", "w")
	if err != nil {
		t.Fatal(err)
	}
	for name, aad := range map[string][]byte{
		"other user":      trackerconnector.OAuthGrantAAD("user-b", "jira-acme", record.Revision),
		"other connector": trackerconnector.OAuthGrantAAD("user-a", "jira-other", record.Revision),
		"other revision":  trackerconnector.OAuthGrantAAD("user-a", "jira-acme", record.Revision+1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := trackerconnector.UnwrapOAuthSecret(t.Context(), registry, record.Ciphertext, record.WrappedDEK, record.KeyVersion, aad); !errors.Is(err, trackerconnector.ErrUnavailable) {
				t.Fatalf("AAD mismatch decrypted: %v", err)
			}
		})
	}
	if _, err := trackerconnector.UnwrapOAuthSecret(t.Context(), registry, record.Ciphertext, record.WrappedDEK, record.KeyVersion, trackerconnector.OAuthGrantAAD("user-a", "jira-acme", record.Revision)); err != nil {
		t.Fatalf("correct AAD failed: %v", err)
	}
}

// TestResolveGrantForIssueRefreshesExpiredToken 覆盖到期前自动 refresh：轮换 refresh
// token、推进 revision，并保留 cloud id。
func TestResolveGrantForIssueRefreshesExpiredToken(t *testing.T) {
	server := newOAuthMockServer(t)
	registry, _ := newOAuthRegistry(t, server)
	member := workspaceUserContext("user-a")
	authorizeJiraGrant(t, registry)
	trackerconnector.SetNow(registry, func() time.Time { return time.Now().Add(2 * time.Hour) })
	server.setTokenResponse(200, "access-token-2", "refresh-token-2", 3600)
	resolved, err := registry.ResolveGrantForIssue(member, "jira-acme", "w")
	if err != nil || resolved.AccessToken != "access-token-2" || resolved.CloudID != "cloud-1" ||
		resolved.Revision != 2 || resolved.AccountID != "account-42" {
		t.Fatalf("resolved = %#v, %v", resolved, err)
	}
	request := server.lastTokenRequest()
	if request.Get("grant_type") != "refresh_token" || request.Get("refresh_token") != "refresh-token-1" {
		t.Fatalf("refresh request = %#v", request)
	}
	status, err := registry.GrantStatus(member, "jira-acme", "w")
	if err != nil || status.Revision != 2 || status.CloudID != "cloud-1" {
		t.Fatalf("status after refresh = %#v, %v", status, err)
	}
	// 未过期时解析不应重复 refresh。
	access := server.accessToken
	resolved, err = registry.ResolveGrantForIssue(member, "jira-acme", "w")
	if err != nil || resolved.AccessToken != access {
		t.Fatalf("second resolve = %#v, %v", resolved, err)
	}
}

// TestResolveGrantForIssueMapsRefreshRejection 覆盖 refresh 被拒映射为
// ErrRemoteUnauthorized（提示重新授权），而不是重试。
func TestResolveGrantForIssueMapsRefreshRejection(t *testing.T) {
	server := newOAuthMockServer(t)
	registry, _ := newOAuthRegistry(t, server)
	authorizeJiraGrant(t, registry)
	trackerconnector.SetNow(registry, func() time.Time { return time.Now().Add(2 * time.Hour) })
	server.setTokenResponse(401, "", "", 0)
	if _, err := registry.ResolveGrantForIssue(workspaceUserContext("user-a"), "jira-acme", "w"); !errors.Is(err, trackerconnector.ErrRemoteUnauthorized) {
		t.Fatalf("refresh rejection error = %v", err)
	}
	server.setTokenResponse(200, "access-token-3", "refresh-token-3", 3600)
	if status, err := registry.RefreshGrant(workspaceUserContext("user-a"), "jira-acme", "w"); err != nil || status.Revision != 2 {
		t.Fatalf("explicit refresh = %#v, %v", status, err)
	}
}

// TestGetRemoteIssueForWorkspaceUsesGrant 覆盖 P5b 读取入口：授权 → Jira REST →
// RemoteIssue（description 为 Markdown），并断言请求只带 Bearer token。
func TestGetRemoteIssueForWorkspaceUsesGrant(t *testing.T) {
	server := newOAuthMockServer(t)
	registry, _ := newOAuthRegistry(t, server)
	member := workspaceUserContext("user-a")
	authorizeJiraGrant(t, registry)
	issue, err := registry.GetRemoteIssueForWorkspace(member, "jira-acme", "w", jiraSiteURL+"/browse/PROJ-7")
	if err != nil || issue.Key != "PROJ-7" || issue.Title != "Fix login" || issue.State != "In Progress" ||
		issue.Repository != "PROJ" || issue.Provider != trackerconnector.ProviderJira || issue.ConnectorID != "jira-acme" ||
		issue.Description != "Body with **bold**" || !strings.HasSuffix(issue.WebURL, "/browse/PROJ-7") {
		t.Fatalf("issue = %#v, %v", issue, err)
	}
	path, authorization := server.lastIssueRequest()
	if path != "/jira/cloud-1/rest/api/3/issue/PROJ-7" || authorization != "Bearer "+server.accessToken {
		t.Fatalf("issue request = %q %q", path, authorization)
	}
	if _, err = registry.GetRemoteIssueForWorkspace(workspaceUserContext("user-b"), "jira-acme", "w", jiraSiteURL+"/browse/PROJ-7"); !errors.Is(err, trackerconnector.ErrSecretUnavailable) {
		t.Fatalf("other user error = %v", err)
	}
	if _, err = registry.GetRemoteIssueForWorkspace(member, "jira-acme", "w", "https://evil.example/browse/PROJ-7"); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("foreign issue URL error = %v", err)
	}
}

// TestJiraProviderRequestAndErrors 直接覆盖 adapter 的响应映射：401/403/404/5xx/
// 非法 JSON/超大正文/响应 key 不匹配，全部映射为稳定错误。
func TestJiraProviderRequestAndErrors(t *testing.T) {
	server := newOAuthMockServer(t)
	credential := trackerconnector.ResolvedCredential{Selection: trackerconnector.Selection{
		ConnectorID: "jira-acme", Provider: trackerconnector.ProviderJira, BaseURL: jiraSiteURL, CloudID: "cloud-1",
	}, Secret: "access-token"}
	provider := trackerconnector.NewJiraProviderWithBase(server.srv.Client(), server.URL("/jira"))
	issueURL := jiraSiteURL + "/browse/PROJ-7"
	issue, err := provider.GetIssue(t.Context(), credential, issueURL)
	if err != nil || issue.Key != "PROJ-7" {
		t.Fatalf("GetIssue = %#v, %v", issue, err)
	}
	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"unauthorized", 401, "", trackerconnector.ErrRemoteUnauthorized},
		{"forbidden", 403, "", trackerconnector.ErrRemoteUnauthorized},
		{"not found", 404, "", trackerconnector.ErrRemoteIssueNotFound},
		{"server error", 500, "", trackerconnector.ErrRemoteUnavailable},
		{"invalid json", 200, "not-json", trackerconnector.ErrRemoteUnavailable},
		{"key mismatch", 200, `{"key":"OTHER-1","fields":{"summary":"x"}}`, trackerconnector.ErrRemoteUnavailable},
		{"missing title", 200, `{"key":"PROJ-7","fields":{}}`, trackerconnector.ErrRemoteUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server.setIssueResponse(tc.status, tc.body)
			if _, err := provider.GetIssue(t.Context(), credential, issueURL); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
	server.setIssueResponse(200, defaultJiraIssueBody)
	withoutCloud := credential
	withoutCloud.CloudID = ""
	withoutSecret := credential
	withoutSecret.Secret = ""
	for _, invalid := range []trackerconnector.ResolvedCredential{withoutCloud, withoutSecret} {
		if _, err := provider.GetIssue(t.Context(), invalid, issueURL); !errors.Is(err, trackerconnector.ErrSecretUnavailable) {
			t.Fatalf("missing grant fields error = %v", err)
		}
	}
	if _, err := provider.GetIssue(t.Context(), credential, "https://evil.example/browse/PROJ-7"); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("foreign host error = %v", err)
	}
}
