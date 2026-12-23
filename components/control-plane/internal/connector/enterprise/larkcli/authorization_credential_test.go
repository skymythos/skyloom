package larkcli

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	enterprise "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
)

func TestCredentialAuthorizationFailureReportsWithoutReadingInvalidToken(t *testing.T) {
	r, credential, principal := resolverFixture(t, transportFunc(func(*http.Request) (*http.Response, error) {
		t.Error("invalid credential reached supplier API")
		return nil, errors.New("unexpected supplier request")
	}))
	var stored []clibroker.AuthorizationRequired
	scope := Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a", OnAuthorizationRequired: func(_ context.Context, value clibroker.AuthorizationRequired) error {
		stored = append(stored, value)
		return nil
	}}
	connections, closeLease, err := r.Open(t.Context(), principal, scope, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer closeLease()
	failure := enterprise.ErrAuthorization
	credential.failure.Store(&failure)
	connection := connections[0]
	for range 2 {
		status, body := authorizationRequest(t, connection.URL+"/open-apis/authen/v1/user_info", connection.Token, "GET", "application/json", "")
		if status != http.StatusForbidden || strings.Contains(body, "private") {
			t.Fatalf("credential failure status=%d body=%q", status, body)
		}
	}
	status, _ := authorizationRequest(t, connection.URL+clibroker.AuthorizationRequiredPath, connection.Token, "POST", "application/json", `{"reason":"authorization_required"}`)
	if status != http.StatusNoContent || credential.callbacks.Load() != 0 || len(stored) != 1 {
		t.Fatalf("recovery not deduplicated without credentials: status=%d callbacks=%d events=%+v", status, credential.callbacks.Load(), stored)
	}
	if value := stored[0]; !value.Valid() || value.WorkspaceID != "workspace-a" || value.ConnectionID != "conn-a" || value.Provider != "lark" || value.Reason != "authorization_required" {
		t.Fatalf("unbound recovery: %+v", value)
	}
}

func TestCredentialAuthorizationCallbackFailureAllowsRetry(t *testing.T) {
	r, credential, principal := resolverFixture(t, nil)
	var reports atomic.Int32
	scope := Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a", OnAuthorizationRequired: func(context.Context, clibroker.AuthorizationRequired) error {
		if reports.Add(1) == 1 {
			return errors.New("private database failure")
		}
		return nil
	}}
	connections, closeLease, err := r.Open(t.Context(), principal, scope, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer closeLease()
	failure := enterprise.ErrAuthorization
	credential.failure.Store(&failure)
	for _, expected := range []int{503, 403, 403} {
		status, body := authorizationRequest(t, connections[0].URL+"/open-apis/authen/v1/user_info", connections[0].Token, "GET", "application/json", "")
		if status != expected || strings.Contains(body, "private") {
			t.Fatalf("status=%d want=%d body=%q", status, expected, body)
		}
	}
	if reports.Load() != 2 {
		t.Fatalf("failed persistence was deduplicated: reports=%d", reports.Load())
	}
}

func TestCredentialFailuresDoNotMisclassifyAuthorization(t *testing.T) {
	for _, failure := range []error{enterprise.ErrForbidden, enterprise.ErrProviderUnavailable, enterprise.ErrConnectionRevoked, context.DeadlineExceeded, errors.New("network failure")} {
		t.Run(failure.Error(), func(t *testing.T) {
			r, credential, principal := resolverFixture(t, nil)
			var reports atomic.Int32
			scope := Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a", OnAuthorizationRequired: func(context.Context, clibroker.AuthorizationRequired) error { reports.Add(1); return nil }}
			connections, closeLease, err := r.Open(t.Context(), principal, scope, func(context.Context) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			defer closeLease()
			credential.failure.Store(&failure)
			status, _ := authorizationRequest(t, connections[0].URL+"/open-apis/authen/v1/user_info", connections[0].Token, "GET", "application/json", "")
			if status != 403 || reports.Load() != 0 || credential.callbacks.Load() != 0 {
				t.Fatalf("unrelated failure created recovery: status=%d reports=%d", status, reports.Load())
			}
		})
	}
}

func TestCredentialAuthorizationRechecksCurrentIdentityAndExecution(t *testing.T) {
	for _, changed := range []string{"owner", "workspace", "connection", "execution", "revoked"} {
		t.Run(changed, func(t *testing.T) {
			r, credential, principal := resolverFixture(t, nil)
			p := actor(principal, "workspace-a")
			var reports atomic.Int32
			scope := Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a", OnAuthorizationRequired: func(context.Context, clibroker.AuthorizationRequired) error { reports.Add(1); return nil }}
			id := "conn-a"
			authorize := func(context.Context) error { return nil }
			switch changed {
			case "owner":
				p.SubjectID = "user-other"
			case "workspace":
				scope.WorkspaceID = "workspace-other"
			case "connection":
				id = "conn-other"
			case "execution":
				authorize = func(context.Context) error { return enterprise.ErrForbidden }
			case "revoked":
				credential.valid.Store(false)
			}
			notifications := &authorizationNotifications{gate: make(chan struct{}, 1), delivered: make(map[string]bool)}
			err := r.reportCredentialAuthorization(t.Context(), p, scope, authorize, id, enterprise.ErrAuthorization, notifications)
			if !errors.Is(err, enterprise.ErrForbidden) || reports.Load() != 0 {
				t.Fatalf("changed authority accepted: err=%v reports=%d", err, reports.Load())
			}
		})
	}
}

func TestAuthorizationNotificationRejectsChangedSharedAudience(t *testing.T) {
	r, _, principal := resolverFixture(t, nil)
	var reports atomic.Int32
	scope := Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a", Shared: true, GroupChatID: "group-a", ProviderID: "lark", ExternalTenantID: "tenant-other", OnAuthorizationRequired: func(context.Context, clibroker.AuthorizationRequired) error { reports.Add(1); return nil }}
	notifications := &authorizationNotifications{gate: make(chan struct{}, 1), delivered: make(map[string]bool)}
	failure := r.reportCredentialAuthorization(t.Context(), actor(principal, "workspace-a"), scope, func(context.Context) error { return nil }, "conn-a", enterprise.ErrAuthorization, notifications)
	if !errors.Is(failure, enterprise.ErrForbidden) || reports.Load() != 0 {
		t.Fatalf("wrong tenant accepted: err=%v reports=%d", failure, reports.Load())
	}
}
