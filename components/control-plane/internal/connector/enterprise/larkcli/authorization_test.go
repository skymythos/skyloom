package larkcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
)

func authorizationRequest(t *testing.T, endpoint, token, method, contentType, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", contentType)
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	data, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(data)
}

func TestAuthorizationNotificationBindsLeaseIdentityAndDeduplicatesAfterSuccess(t *testing.T) {
	r, credential, principal := resolverFixture(t, nil)
	var calls int
	var stored clibroker.AuthorizationRequired
	scope := Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a", OnAuthorizationRequired: func(_ context.Context, value clibroker.AuthorizationRequired) error {
		calls++
		if calls == 1 {
			return errors.New("private database failure")
		}
		stored = value
		return nil
	}}
	connections, closeLease, err := r.Open(t.Context(), principal, scope, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer closeLease()
	connection := connections[0]
	for _, expected := range []int{503, 204, 204} {
		status, text := authorizationRequest(t, connection.URL+clibroker.AuthorizationRequiredPath, connection.Token, "POST", "application/json", `{"reason":"missing_scope","missingScopes":["docx:document:create"]}`)
		if status != expected || strings.Contains(text, "private database") {
			t.Fatalf("notification status=%d body=%q want %d", status, text, expected)
		}
	}
	if calls != 2 || credential.callbacks.Load() != 0 || !stored.Valid() || stored.WorkspaceID != "workspace-a" || stored.ConnectionID != "conn-a" || stored.Provider != "lark" || stored.ConnectorKind != "lark" || stored.ConnectorID != "conn-a" {
		t.Fatalf("notification identity or success-only dedup: calls=%d credential=%d value=%+v", calls, credential.callbacks.Load(), stored)
	}
	closeLease()
	status, _ := authorizationRequest(t, connection.URL+clibroker.AuthorizationRequiredPath, connection.Token, "POST", "application/json", `{"reason":"missing_scope"}`)
	if status != 401 || calls != 2 {
		t.Fatalf("closed lease accepted notification: status=%d calls=%d", status, calls)
	}
}

func TestAuthorizationNotificationRejectsUntrustedInput(t *testing.T) {
	r, _, principal := resolverFixture(t, nil)
	var reports atomic.Int32
	scope := Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a", OnAuthorizationRequired: func(context.Context, clibroker.AuthorizationRequired) error { reports.Add(1); return nil }}
	connections, closeLease, err := r.Open(t.Context(), principal, scope, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer closeLease()
	cases := []struct {
		name, method, contentType, query, body string
		status                                 int
	}{
		{"method", "GET", "application/json", "", `{"reason":"missing_scope"}`, 405},
		{"content type", "POST", "text/plain", "", `{"reason":"missing_scope"}`, 400},
		{"query", "POST", "application/json", "?workspaceId=other", `{"reason":"missing_scope"}`, 400},
		{"workspace", "POST", "application/json", "", `{"workspaceId":"other","reason":"missing_scope"}`, 400},
		{"connection", "POST", "application/json", "", `{"connectionId":"other","reason":"missing_scope"}`, 400},
		{"provider", "POST", "application/json", "", `{"provider":"lark","reason":"missing_scope"}`, 400},
		{"connectorKind", "POST", "application/json", "", `{"connectorKind":"git","reason":"missing_scope"}`, 400},
		{"connectorId", "POST", "application/json", "", `{"connectorId":"conn-x","reason":"missing_scope"}`, 400},
		{"waitId", "POST", "application/json", "", `{"waitId":"wait-x","reason":"missing_scope"}`, 400},
		{"waitState", "POST", "application/json", "", `{"waitState":"authorized","reason":"missing_scope"}`, 400},
		{"unknown field", "POST", "application/json", "", `{"url":"https://example.test","reason":"missing_scope"}`, 400},
		{"trailing json", "POST", "application/json", "", `{"reason":"missing_scope"}{}`, 400},
		{"unknown reason", "POST", "application/json", "", `{"reason":"permission_denied"}`, 400},
		{"too large", "POST", "application/json", "", `{"reason":"missing_scope","missingScopes":["` + strings.Repeat("s", authorizationNotificationLimit) + `"]}`, 400},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			status, _ := authorizationRequest(t, connections[0].URL+clibroker.AuthorizationRequiredPath+test.query, connections[0].Token, test.method, test.contentType, test.body)
			if status != test.status {
				t.Fatalf("status=%d want %d", status, test.status)
			}
		})
	}
	if reports.Load() != 0 {
		t.Fatal("invalid notification reached callback")
	}
}

func TestAuthorizationNotificationRechecksExecutionAndGrant(t *testing.T) {
	r, credential, principal := resolverFixture(t, nil)
	var active atomic.Bool
	active.Store(true)
	var reports atomic.Int32
	scope := Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a", OnAuthorizationRequired: func(context.Context, clibroker.AuthorizationRequired) error { reports.Add(1); return nil }}
	connections, closeLease, err := r.Open(t.Context(), principal, scope, func(context.Context) error {
		if !active.Load() {
			return errors.New("execution revoked")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeLease()
	active.Store(false)
	for _, revokedExecution := range []bool{true, false} {
		if !revokedExecution {
			active.Store(true)
			credential.valid.Store(false)
		}
		status, _ := authorizationRequest(t, connections[0].URL+clibroker.AuthorizationRequiredPath, connections[0].Token, "POST", "application/json", `{"reason":"missing_scope"}`)
		if status != 403 || reports.Load() != 0 {
			t.Fatalf("revoked authorization reached callback: status=%d reports=%d", status, reports.Load())
		}
	}
}

func TestAuthorizationNotificationWithoutReporterStillValidatesAndReturnsNoContent(t *testing.T) {
	r, credential, principal := resolverFixture(t, nil)
	connections, closeLease, err := r.Open(t.Context(), principal, Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a"}, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer closeLease()
	status, _ := authorizationRequest(t, connections[0].URL+clibroker.AuthorizationRequiredPath, connections[0].Token, "POST", "application/json", `{"reason":"missing_scope"}`)
	if status != 204 || credential.callbacks.Load() != 0 {
		t.Fatalf("status=%d credential callbacks=%d", status, credential.callbacks.Load())
	}
}

func TestAuthorizationNotificationIsolatesReservedPathAndDeadline(t *testing.T) {
	r, _, principal := resolverFixture(t, nil)
	var reports atomic.Int32
	scope := Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a", OnAuthorizationRequired: func(ctx context.Context, _ clibroker.AuthorizationRequired) error {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 2*time.Second {
			t.Error("notification callback has no bounded deadline")
		}
		reports.Add(1)
		return nil
	}}
	connections, closeLease, err := r.Open(t.Context(), principal, scope, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer closeLease()
	for _, suffix := range []string{clibroker.AuthorizationRequiredPath + "/extra", "/_fusion/other"} {
		status, _ := authorizationRequest(t, connections[0].URL+suffix, connections[0].Token, "POST", "application/json", `{"reason":"missing_scope"}`)
		if status != 403 || reports.Load() != 0 {
			t.Fatalf("non-notification suffix reached callback: status=%d reports=%d", status, reports.Load())
		}
	}
	status, _ := authorizationRequest(t, connections[0].URL+clibroker.AuthorizationRequiredPath, connections[0].Token, "POST", "application/json", `{"reason":"missing_scope"}`)
	if status != 204 || reports.Load() != 1 {
		t.Fatalf("valid notification missing: status=%d reports=%d", status, reports.Load())
	}
}

func TestAuthorizationNotificationCallbackHasBoundedWait(t *testing.T) {
	notifications := &authorizationNotifications{gate: make(chan struct{}, 1), delivered: make(map[string]bool)}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	value := clibroker.AuthorizationRequired{WorkspaceID: "workspace", Reason: "missing_scope"}
	err := notifications.notify(ctx, func(ctx context.Context, _ clibroker.AuthorizationRequired) error { <-ctx.Done(); return ctx.Err() }, value)
	if !errors.Is(err, context.DeadlineExceeded) || len(notifications.delivered) != 0 {
		t.Fatalf("callback timeout was swallowed or cached: %v", err)
	}
	data, _ := json.Marshal(value)
	if notifications.delivered[string(data)] {
		t.Fatal("failed notification cached")
	}
}

func TestAuthorizationNotificationCancelsWhileWaitingForDelivery(t *testing.T) {
	notifications := &authorizationNotifications{gate: make(chan struct{}, 1), delivered: make(map[string]bool)}
	value := clibroker.AuthorizationRequired{WorkspaceID: "workspace", Reason: "missing_scope"}
	entered, release, first := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		first <- notifications.notify(t.Context(), func(context.Context, clibroker.AuthorizationRequired) error {
			close(entered)
			<-release
			return nil
		}, value)
	}()
	defer func() {
		close(release)
		if err := <-first; err != nil {
			t.Errorf("first notification failed: %v", err)
		}
	}()
	<-entered
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	var callbacks atomic.Int32
	second := make(chan error, 1)
	go func() {
		second <- notifications.notify(ctx, func(context.Context, clibroker.AuthorizationRequired) error {
			callbacks.Add(1)
			return nil
		}, value)
	}()
	select {
	case err := <-second:
		if !errors.Is(err, context.DeadlineExceeded) || callbacks.Load() != 0 {
			t.Fatalf("waiting notification ignored cancellation: err=%v calls=%d", err, callbacks.Load())
		}
	case <-time.After(time.Second):
		t.Fatal("notification remained blocked after context expired")
	}
}

func TestAuthorizationNotificationDeduplicatesReorderedScopes(t *testing.T) {
	notifications := &authorizationNotifications{gate: make(chan struct{}, 1), delivered: make(map[string]bool)}
	var callbacks int
	report := func(context.Context, clibroker.AuthorizationRequired) error { callbacks++; return nil }
	for _, scopes := range [][]string{{"docs:write", "docs:read"}, {"docs:read", "docs:write"}} {
		value := clibroker.AuthorizationRequired{WorkspaceID: "workspace", Reason: "missing_scope", MissingScopes: scopes}
		if err := notifications.notify(t.Context(), report, value); err != nil {
			t.Fatal(err)
		}
	}
	if callbacks != 1 || len(notifications.delivered) != 1 {
		t.Fatalf("scope order bypassed deduplication: callbacks=%d stored=%d", callbacks, len(notifications.delivered))
	}
}

func TestAuthorizationNotificationEnforcesCapacityAfterDeduplication(t *testing.T) {
	notifications := &authorizationNotifications{gate: make(chan struct{}, 1), delivered: make(map[string]bool)}
	var callbacks int
	report := func(context.Context, clibroker.AuthorizationRequired) error { callbacks++; return nil }
	value := clibroker.AuthorizationRequired{WorkspaceID: "workspace", Reason: "missing_scope"}
	for i := range 128 {
		value.ConnectionID = fmt.Sprintf("connection-%d", i)
		if err := notifications.notify(t.Context(), report, value); err != nil {
			t.Fatalf("valid notification %d rejected: %v", i, err)
		}
	}
	if err := notifications.notify(t.Context(), report, value); err != nil {
		t.Fatalf("duplicate rejected at capacity: %v", err)
	}
	value.ConnectionID = "connection-128"
	if err := notifications.notify(t.Context(), report, value); err == nil || callbacks != 128 || len(notifications.delivered) != 128 {
		t.Fatalf("notification capacity not enforced: err=%v calls=%d stored=%d", err, callbacks, len(notifications.delivered))
	}
}

func TestAuthorizationNotificationDoesNotCacheSuccessAfterCancellation(t *testing.T) {
	notifications := &authorizationNotifications{gate: make(chan struct{}, 1), delivered: make(map[string]bool)}
	value := clibroker.AuthorizationRequired{WorkspaceID: "workspace", Reason: "missing_scope"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := notifications.notify(ctx, func(context.Context, clibroker.AuthorizationRequired) error { cancel(); return nil }, value)
	if !errors.Is(err, context.Canceled) || len(notifications.delivered) != 0 {
		t.Fatalf("callback success after cancellation was cached: err=%v stored=%d", err, len(notifications.delivered))
	}
	var callbacks int
	if err := notifications.notify(t.Context(), func(context.Context, clibroker.AuthorizationRequired) error { callbacks++; return nil }, value); err != nil || callbacks != 1 {
		t.Fatalf("canceled delivery could not retry: err=%v calls=%d", err, callbacks)
	}
}
