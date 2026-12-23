package trackerconnector_test

import (
	"encoding/json"
	"errors"
	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	trackerconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/trackerconnectortest"
	"strings"
	"testing"
)

// TestOAuthConfigCASAndSecretProjection 覆盖部署级 OAuth app 配置：admin-only、
// revision CAS、client secret 加密保存且任何投影都不回传明文。
func TestOAuthConfigCASAndSecretProjection(t *testing.T) {
	registry, repository, _ := newTestRegistry(t)
	saveJiraConnector(t, registry, "jira-acme")
	if _, err := registry.SaveOAuthConfig(userContext("user-a"), trackerconnector.SaveOAuthConfigRequest{
		ConnectorID: "jira-acme", ClientID: "client-1", ClientSecret: "client-secret-1",
	}); !errors.Is(err, trackerconnector.ErrForbidden) {
		t.Fatalf("member save error = %v", err)
	}
	status, err := registry.SaveOAuthConfig(adminContext(), trackerconnector.SaveOAuthConfigRequest{
		ConnectorID: "jira-acme", ClientID: "client-1", ClientSecret: "client-secret-1",
	})
	if err != nil || status.ClientID != "client-1" || !status.SecretConfigured || status.Revision != 1 || status.UpdatedAt == nil {
		t.Fatalf("status = %#v, %v", status, err)
	}
	record, err := repository.GetOAuthConfig(t.Context(), "jira-acme")
	if err != nil || record.ClientSecretCiphertext == "" || record.WrappedDEK == "" || record.KeyVersion == "" {
		t.Fatalf("stored config = %#v, %v", record, err)
	}
	if strings.Contains(record.ClientSecretCiphertext, "client-secret-1") || strings.Contains(record.WrappedDEK, "client-secret-1") {
		t.Fatal("client secret was stored in plaintext")
	}
	config, err := registry.GetOAuthConfig(adminContext(), "jira-acme")
	if err != nil || config.ClientID != "client-1" || config.ClientSecret != "client-secret-1" || config.Revision != 1 {
		t.Fatalf("GetOAuthConfig = %#v, %v", config, err)
	}
	if raw, marshalErr := json.Marshal(config); marshalErr != nil || strings.Contains(string(raw), "client-secret-1") {
		t.Fatalf("config JSON leaked the secret: %s, %v", raw, marshalErr)
	}
	if _, err = registry.SaveOAuthConfig(adminContext(), trackerconnector.SaveOAuthConfigRequest{
		ConnectorID: "jira-acme", ClientID: "client-2", ClientSecret: "client-secret-2",
	}); !errors.Is(err, trackerconnector.ErrRevisionConflict) {
		t.Fatalf("duplicate create error = %v", err)
	}
	rotated, err := registry.SaveOAuthConfig(adminContext(), trackerconnector.SaveOAuthConfigRequest{
		ConnectorID: "jira-acme", ClientID: "client-2", ClientSecret: "client-secret-2", ExpectedRevision: 1,
	})
	if err != nil || rotated.Revision != 2 || rotated.ClientID != "client-2" {
		t.Fatalf("rotated = %#v, %v", rotated, err)
	}
	if config, err = registry.GetOAuthConfig(adminContext(), "jira-acme"); err != nil || config.ClientSecret != "client-secret-2" {
		t.Fatalf("rotated secret = %#v, %v", config, err)
	}
	if _, err = registry.SaveOAuthConfig(adminContext(), trackerconnector.SaveOAuthConfigRequest{
		ConnectorID: "jira-acme", ClientID: "c", ClientSecret: "s", ExpectedRevision: 1,
	}); !errors.Is(err, trackerconnector.ErrRevisionConflict) {
		t.Fatalf("stale update error = %v", err)
	}
	if _, err = registry.GetOAuthConfig(userContext("user-a"), "jira-acme"); !errors.Is(err, trackerconnector.ErrForbidden) {
		t.Fatalf("member GetOAuthConfig error = %v", err)
	}
	if _, err = registry.OAuthConfigStatus(userContext("user-a"), "jira-acme"); !errors.Is(err, trackerconnector.ErrForbidden) {
		t.Fatalf("member OAuthConfigStatus error = %v", err)
	}
}

// TestOAuthConfigValidation 覆盖字段/connector/provider/KeyProvider 的拒绝路径。
func TestOAuthConfigValidation(t *testing.T) {
	registry, _, _ := newTestRegistry(t)
	saveJiraConnector(t, registry, "jira-acme")
	bootstrapLinear(t, registry)
	invalid := []trackerconnector.SaveOAuthConfigRequest{
		{ConnectorID: "BAD", ClientID: "client-1", ClientSecret: "secret"},
		{ConnectorID: "jira-acme", ClientID: "", ClientSecret: "secret"},
		{ConnectorID: "jira-acme", ClientID: " client-1", ClientSecret: "secret"},
		{ConnectorID: "jira-acme", ClientID: strings.Repeat("c", trackerconnector.OAuthClientIDLimit+1), ClientSecret: "secret"},
		{ConnectorID: "jira-acme", ClientID: "client-1", ClientSecret: "secret\n"},
		{ConnectorID: "jira-acme", ClientID: "client-1", ClientSecret: strings.Repeat("s", trackerconnector.OAuthClientSecretLimit+1)},
	}
	for _, request := range invalid {
		if _, err := registry.SaveOAuthConfig(adminContext(), request); !errors.Is(err, trackerconnector.ErrInvalid) {
			t.Fatalf("SaveOAuthConfig(%#v) error = %v", request, err)
		}
	}
	if _, err := registry.SaveOAuthConfig(adminContext(), trackerconnector.SaveOAuthConfigRequest{ConnectorID: "linear", ClientID: "client-1", ClientSecret: "secret"}); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("linear connector error = %v", err)
	}
	if _, err := registry.SaveOAuthConfig(adminContext(), trackerconnector.SaveOAuthConfigRequest{ConnectorID: "missing", ClientID: "client-1", ClientSecret: "secret"}); !errors.Is(err, trackerconnector.ErrNotFound) {
		t.Fatalf("missing connector error = %v", err)
	}
	if _, err := registry.OAuthConfigStatus(adminContext(), "jira-acme"); !errors.Is(err, trackerconnector.ErrNotFound) {
		t.Fatalf("status before save error = %v", err)
	}
	noKeys := trackerconnector.NewService(trackerconnectortest.NewMemoryRepository(), nil)
	saveJiraConnector(t, noKeys, "jira-acme")
	if _, err := noKeys.SaveOAuthConfig(adminContext(), trackerconnector.SaveOAuthConfigRequest{ConnectorID: "jira-acme", ClientID: "client-1", ClientSecret: "secret"}); !errors.Is(err, trackerconnector.ErrUnavailable) {
		t.Fatalf("missing KeyProvider error = %v", err)
	}
}
