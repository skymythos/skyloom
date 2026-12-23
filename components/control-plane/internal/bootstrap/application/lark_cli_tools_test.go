package application

import (
	"context"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
)

func TestLarkConversationCLIWiresPrivateTurnToLease(t *testing.T) {
	t.Parallel()
	registry, err := clibroker.New("http://127.0.0.1:1234")
	if err != nil {
		t.Fatal(err)
	}
	grants := &managedCLIGrants{}
	if newLarkConversationCLI(nil, registry) != nil || newLarkConversationCLI(grants, nil) != nil {
		t.Fatal("incomplete CLI wiring became available")
	}
	resolver := newLarkConversationCLI(grants, registry)
	principal := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	connections, closeLease, err := resolver.OpenLarkCLI(t.Context(), principal, workspaceagent.Turn{ID: "turn", UserID: "owner", WorkspaceID: "ws"}, func(context.Context) error { return nil })
	if err != nil || len(connections) != 1 || connections[0].ID != "cli-connection" || connections[0].URL == "" || connections[0].Token == "" || closeLease == nil {
		t.Fatalf("private Turn CLI wiring: connections=%+v err=%v", connections, err)
	}
	closeLease()
}
