package identity_test

import (
	"bytes"
	"encoding/json"
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"log/slog"
	"strings"
	"testing"
)

func TestExternalProfileRejectionDiagnosticsDoNotExposeProfile(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	if _, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, email, displayName string
		want                     map[string]bool
	}{
		{"missing_email", "", "Private Member", map[string]bool{"email_present": false, "email_valid": false, "name_present": true, "name_within_limit": true}},
		{"invalid_email", "private-invalid-email", "Private Member", map[string]bool{"email_present": true, "email_valid": false, "name_present": true, "name_within_limit": true}},
		{"missing_name", "private@example.test", " ", map[string]bool{"email_present": true, "email_valid": true, "name_present": false, "name_within_limit": true}},
		{"long_name", "private@example.test", strings.Repeat("Private Member", 12), map[string]bool{"email_present": true, "email_valid": true, "name_present": true, "name_within_limit": false}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			output.Reset()
			external := identity.ExternalIdentity{ConnectionID: "private-connection", Provider: "feishu", Issuer: "https://open.feishu.cn", Subject: "private-subject", Email: tc.email, DisplayName: tc.displayName}
			login, err := service.ExternalLogin(t.Context(), external, identity.ExternalLoginConfig{AutoProvision: true})
			if !errors.Is(err, identity.ErrExternalProfileIncomplete) || login.Token != "" {
				t.Fatalf("profile rejection changed: %v", err)
			}
			assertProfileRejectionDiagnostic(t, output.String(), tc.want)
			if count, err := repository.CountUsers(t.Context()); err != nil || count != 1 {
				t.Fatalf("profile rejection created a user: count=%d err=%v", count, err)
			}
		})
	}
}

func assertProfileRejectionDiagnostic(t *testing.T, output string, want map[string]bool) {
	t.Helper()
	for _, sensitive := range []string{"private@example.test", "private-invalid-email", "Private Member", "private-connection", "private-subject"} {
		if strings.Contains(output, sensitive) {
			t.Fatal("profile rejection diagnostic exposed personal data")
		}
	}
	var event map[string]any
	if err := json.Unmarshal([]byte(output), &event); err != nil {
		t.Fatal(err)
	}
	if event["provider"] != "feishu" || event["stage"] != "account_provision" {
		t.Fatalf("unexpected diagnostic provider/stage: %v/%v", event["provider"], event["stage"])
	}
	for key, value := range want {
		if event[key] != value {
			t.Fatalf("diagnostic %s = %v, want %v", key, event[key], value)
		}
	}
}
