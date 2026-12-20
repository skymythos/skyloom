package agentconversation

import (
	"context"
	"encoding/json"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func cloneMigrationRPCFixture(t *testing.T) (*Store, *Server, context.Context) {
	t.Helper()
	store := openTest(t)
	server, err := NewServer(t.Context(), store, 7, localRunner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	return store, server, ctx
}

func TestCloneLegacyRPCDispatchesAllMigrationOperations(t *testing.T) {
	t.Parallel()
	store, server, ctx := cloneMigrationRPCFixture(t)
	p := createProjectFixture(t, store, "rpc-legacy")
	call := func(q api.Request) *api.Response {
		t.Helper()
		response, err := server.Call(ctx, &q)
		if err != nil || response.Error != "" {
			t.Fatalf("%s: %+v %v", q.Operation, response, err)
		}
		return response
	}
	var state struct{ Ready bool }
	if err := json.Unmarshal(call(api.Request{Operation: "clone.legacy.status", WorkspaceID: p.WorkspaceID}).Data, &state); err != nil || state.Ready {
		t.Fatalf("migration initially ready: %+v %v", state, err)
	}
	call(api.Request{Operation: "clone.legacy.begin", WorkspaceID: p.WorkspaceID})
	call(api.Request{Operation: "clone.legacy.import", WorkspaceID: p.WorkspaceID, Value: encode([]any{legacyCloneRecord(p.ID, "rpc-queued", "queued")})})
	for _, q := range []api.Request{
		projectCloneRequest(p.ID, "rpc-new"),
		{Operation: "clone.claim", WorkspaceID: p.WorkspaceID, ProjectID: p.ID},
		{Operation: "clone.reconcile", WorkspaceID: p.WorkspaceID},
	} {
		response, err := server.Call(ctx, &q)
		if err != nil || response.Error == "" {
			t.Fatalf("migration RPC admitted execution before completion: %+v %v", response, err)
		}
	}
	call(api.Request{Operation: "clone.legacy.finish", WorkspaceID: p.WorkspaceID})
	if err := json.Unmarshal(call(api.Request{Operation: "clone.legacy.status", WorkspaceID: p.WorkspaceID}).Data, &state); err != nil || !state.Ready {
		t.Fatalf("migration did not become ready: %+v %v", state, err)
	}
	response := call(api.Request{Operation: "clone.list", WorkspaceID: p.WorkspaceID, ProjectID: p.ID})
	var records []struct{ ID, State string }
	if err := json.Unmarshal(response.Data, &records); err != nil || len(records) != 1 || records[0].ID != "rpc-queued" || records[0].State != "queued" {
		t.Fatalf("imported RPC history lost: %+v %v", records, err)
	}
}

func TestCloneLegacyRPCRejectsForeignRuntimeOwner(t *testing.T) {
	t.Parallel()
	_, server, _ := cloneMigrationRPCFixture(t)
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "other-owner", "x-fusion-runtime-generation", "7"))
	for _, operation := range []string{"clone.legacy.status", "clone.legacy.begin", "clone.legacy.import", "clone.legacy.finish"} {
		if _, err := server.Call(ctx, &api.Request{Operation: operation, WorkspaceID: "workspace", Value: json.RawMessage(`[]`)}); status.Code(err) != codes.PermissionDenied {
			t.Fatalf("%s bypassed runtime ownership: %v", operation, err)
		}
	}
}
