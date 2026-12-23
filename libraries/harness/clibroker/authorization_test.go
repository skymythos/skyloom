package clibroker

import (
	"fmt"
	"strings"
	"testing"
)

func TestAuthorizationRequiredValidation(t *testing.T) {
	for _, reason := range []string{"missing_scope", "application_scope_missing", "authorization_required", "connection_unavailable"} {
		value := AuthorizationRequired{WorkspaceID: "workspace-a", ConnectionID: "connection-a", Provider: "feishu", Reason: reason, MissingScopes: []string{"docx:document:create"}}
		if !value.Valid() {
			t.Fatalf("valid recovery rejected: %+v", value)
		}
	}
	mutations := []func(*AuthorizationRequired){
		func(v *AuthorizationRequired) { v.WorkspaceID = "" },
		func(v *AuthorizationRequired) { v.WorkspaceID = strings.Repeat("w", 257) },
		func(v *AuthorizationRequired) { v.ConnectionID = "bad\nidentity" },
		func(v *AuthorizationRequired) { v.Provider = "slack" },
		func(v *AuthorizationRequired) { v.ConnectorKind = "unknown" },
		func(v *AuthorizationRequired) { v.ConnectorKind = "git"; v.Provider = "feishu" },
		func(v *AuthorizationRequired) { v.ConnectorID = "https://untrusted.example" },
		func(v *AuthorizationRequired) { v.WaitID = "wait/escape" },
		func(v *AuthorizationRequired) { v.WaitState = "running" },
		func(v *AuthorizationRequired) { v.Reason = "permission_denied" },
		func(v *AuthorizationRequired) { v.MissingScopes = []string{""} },
		func(v *AuthorizationRequired) { v.MissingScopes = []string{"doc read"} },
		func(v *AuthorizationRequired) { v.MissingScopes = []string{"doc", "doc"} },
		func(v *AuthorizationRequired) { v.MissingScopes = []string{strings.Repeat("s", 257)} },
	}
	for i, mutate := range mutations {
		value := AuthorizationRequired{WorkspaceID: "workspace-a", Reason: "missing_scope"}
		mutate(&value)
		if value.Valid() {
			t.Errorf("invalid notification %d accepted: %+v", i, value)
		}
	}
	for _, validCase := range []AuthorizationRequired{
		{WorkspaceID: "ws", ConnectorKind: "git", ConnectorID: "github-com", Provider: "github", WaitID: "authw-1", WaitState: "pending", Reason: "authorization_required"},
		{WorkspaceID: "ws", ConnectorKind: "tracker", ConnectorID: "jira-acme", Provider: "jira", WaitID: "authw-2", WaitState: "authorized", Reason: "missing_scope"},
		{WorkspaceID: "ws", ConnectorKind: "custom_mcp", ConnectorID: "notion", Provider: "custom", WaitID: "authw-3", WaitState: "expired", Reason: "authorization_required"},
	} {
		if !validCase.Valid() {
			t.Errorf("valid extended notification rejected: %+v", validCase)
		}
	}
}

func TestAuthorizationRequiredScopeCountBoundary(t *testing.T) {
	scopes := make([]string, 65)
	for i := range scopes {
		scopes[i] = fmt.Sprintf("docs:scope:%d", i)
	}
	value := AuthorizationRequired{WorkspaceID: "workspace", Reason: "missing_scope", MissingScopes: scopes[:64]}
	if !value.Valid() {
		t.Fatal("64 distinct valid scopes rejected")
	}
	value.MissingScopes = scopes
	if value.Valid() {
		t.Fatal("65 distinct valid scopes accepted")
	}
}
