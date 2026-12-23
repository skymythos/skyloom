package trackerconnector_test

import (
	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	"strings"
	"testing"
)

// jiraTestConnector 是 URL 校验用的部署级定义。
func jiraTestConnector() trackerconnector.Connector {
	return trackerconnector.Connector{ID: "jira-acme", Name: "Acme Jira", Provider: trackerconnector.ProviderJira, BaseURL: jiraSiteURL, Enabled: true}
}

// TestJiraProviderDefaults 覆盖 provider 标识与默认地址：站点不设全局默认，
// API 基地址固定为 api.atlassian.com/ex/jira。
func TestJiraProviderDefaults(t *testing.T) {
	provider := trackerconnector.NewJiraProvider(nil)
	if provider.ID() != trackerconnector.ProviderJira || provider.DefaultBaseURL() != "" || provider.DefaultAPIBaseURL() != "https://api.atlassian.com/ex/jira" {
		t.Fatalf("provider = %#v", provider)
	}
}

// TestJiraValidateIssueURL 覆盖 issue URL 正反例：大小写、evil host、非 browse
// 路径、query/fragment、非 https 与裸 KEY。
func TestJiraValidateIssueURL(t *testing.T) {
	provider := trackerconnector.NewJiraProvider(nil)
	connector := jiraTestConnector()
	valid := map[string]string{
		jiraSiteURL + "/browse/PROJ-123":  jiraSiteURL + "/browse/PROJ-123",
		jiraSiteURL + "/browse/PROJ-123/": jiraSiteURL + "/browse/PROJ-123",
		jiraSiteURL + "/browse/AB-1":      jiraSiteURL + "/browse/AB-1",
		"PROJ-123":                        jiraSiteURL + "/browse/PROJ-123",
	}
	for rawURL, canonical := range valid {
		key, gotCanonical, err := provider.ValidateIssueURL(connector, rawURL)
		if err != nil || canonical != gotCanonical || !trackerconnector.IssueKeyPattern.MatchString(key) {
			t.Fatalf("ValidateIssueURL(%q) = %q %q %v", rawURL, key, gotCanonical, err)
		}
	}
	invalid := []string{
		"https://evil.atlassian.net/browse/PROJ-123",
		"http://acme.atlassian.net/browse/PROJ-123",
		jiraSiteURL + "/browse/proj-123",
		jiraSiteURL + "/browse/PROJ",
		jiraSiteURL + "/issues/PROJ-123",
		jiraSiteURL + "/browse/PROJ-123?selectedIssue=PROJ-123",
		jiraSiteURL + "/browse/PROJ-123#comment",
		jiraSiteURL + "/browse/PROJ-123/extra",
		"not-a-key",
		"PROJ-123-extra",
		"https://user@" + strings.TrimPrefix(jiraSiteURL, "https://") + "/browse/PROJ-123",
	}
	for _, rawURL := range invalid {
		if _, _, err := provider.ValidateIssueURL(connector, rawURL); err == nil {
			t.Fatalf("ValidateIssueURL(%q) accepted", rawURL)
		}
	}
}

// TestJiraValidateIssueURLRejectsBadConnectorSite 覆盖站点配置异常：BaseURL 为空、
// 非 https 或带 query 时任何 issue URL 都不可用。
func TestJiraValidateIssueURLRejectsBadConnectorSite(t *testing.T) {
	provider := trackerconnector.NewJiraProvider(nil)
	for _, baseURL := range []string{"", "http://acme.atlassian.net", "https://acme.atlassian.net?x=1", "https://acme.atlassian.net/#frag"} {
		connector := jiraTestConnector()
		connector.BaseURL = baseURL
		if _, _, err := provider.ValidateIssueURL(connector, jiraSiteURL+"/browse/PROJ-1"); err == nil {
			t.Fatalf("baseURL %q accepted", baseURL)
		}
	}
}
