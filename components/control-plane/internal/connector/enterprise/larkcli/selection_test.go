package larkcli

import (
	"context"
	"errors"
	"testing"
	"time"

	enterprise "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
)

type selectedCredentials struct {
	CredentialService
	rows []enterprise.LarkCLIConnection
}

func (s selectedCredentials) ListLarkCLIConnections(context.Context, enterprise.Principal, string) ([]enterprise.LarkCLIConnection, error) {
	return s.rows, nil
}

func TestExplicitCLISelectionDoesNotLeaseOtherConnections(t *testing.T) {
	r, f, p := resolverFixture(t, nil)
	rows, err := f.ListLarkCLIConnections(t.Context(), actor(p, "workspace-a"), "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	other := rows[0]
	other.ID, other.ExternalTenantID = "conn-b", "tenant-b"
	r.Connector = selectedCredentials{CredentialService: f, rows: append(rows, other)}
	scope := Scope{WorkspaceID: "workspace-a", ExecutionID: "execution", ConnectionID: "conn-a"}
	authorize := func(context.Context) error { return nil }
	connections, closeLease, err := r.Open(t.Context(), p, scope, authorize)
	if err != nil {
		t.Fatal(err)
	}
	defer closeLease()
	if len(connections) != 1 || connections[0].ID != "conn-a" || connections[0].Token == "" {
		t.Fatalf("selected lease identities: %v", len(connections))
	}
	for _, id := range []string{"missing", "conn-b"} {
		scope.ConnectionID = id
		scope.Shared, scope.ProviderID, scope.ExternalTenantID, scope.GroupChatID = true, "lark", "tenant-a", "group"
		connections, closeOther, err := r.Open(t.Context(), p, scope, authorize)
		closeOther()
		if !errors.Is(err, enterprise.ErrForbidden) || len(connections) != 0 {
			t.Fatal("missing or wrong-tenant selection fell back to another grant")
		}
	}
	if f.callbacks.Load() != 0 {
		t.Fatal("selection discovery resolved a user credential")
	}
}

func TestExecutionCLIRejectsInvalidLifetimeAndUnavailableResolver(t *testing.T) {
	r, _, p := resolverFixture(t, nil)
	scope := Scope{WorkspaceID: "workspace-a", ExecutionID: "execution", ConnectionID: "conn-a"}
	for _, timeout := range []time.Duration{0, -time.Second, 25 * time.Hour} {
		if _, _, err := r.OpenExecution(t.Context(), p, scope, timeout, func(context.Context) error { return nil }); !errors.Is(err, enterprise.ErrForbidden) {
			t.Fatal("unbounded execution lease accepted")
		}
	}
	r.Registry = nil
	if _, _, err := r.OpenExecution(t.Context(), p, scope, time.Minute, func(context.Context) error { return nil }); !errors.Is(err, enterprise.ErrForbidden) {
		t.Fatal("missing registry accepted")
	}
}
