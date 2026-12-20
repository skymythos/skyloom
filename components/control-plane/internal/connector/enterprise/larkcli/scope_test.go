package larkcli

import (
	"context"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
)

func TestScopeSameAudienceChecksEveryIdentityField(t *testing.T) {
	original := Scope{WorkspaceID: "workspace", ExecutionID: "turn", GroupChatID: "chat", ProviderID: "feishu", ExternalTenantID: "tenant", ConnectionID: "connection", Shared: true}
	other := original
	other.OnAuthorizationRequired = func(context.Context, clibroker.AuthorizationRequired) error { return nil }
	if !original.SameAudience(other) {
		t.Fatal("notification callback changed authorization identity")
	}
	for _, test := range []struct {
		name   string
		change func(*Scope)
	}{
		{"workspace", func(s *Scope) { s.WorkspaceID = "other" }},
		{"execution", func(s *Scope) { s.ExecutionID = "other" }},
		{"group", func(s *Scope) { s.GroupChatID = "other" }},
		{"provider", func(s *Scope) { s.ProviderID = "lark" }},
		{"tenant", func(s *Scope) { s.ExternalTenantID = "other" }},
		{"connection", func(s *Scope) { s.ConnectionID = "other" }},
		{"shared", func(s *Scope) { s.Shared = false }},
	} {
		t.Run(test.name, func(t *testing.T) {
			value := original
			test.change(&value)
			if original.SameAudience(value) {
				t.Fatal("changed authorization audience was accepted")
			}
		})
	}
}
