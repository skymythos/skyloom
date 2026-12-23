package conversationworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync/atomic"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
)

func continuationAdmissionServer(t *testing.T, ref RegisteredTurn) (RuntimeAccess, *atomic.Int32, chan api.CollaborationAcknowledgement) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server, calls, acknowledgements := grpc.NewServer(), &atomic.Int32{}, make(chan api.CollaborationAcknowledgement, 4)
	api.Register(server, conversationRPCFunc(func(_ context.Context, request *api.Request) (*api.Response, error) {
		calls.Add(1)
		if request.Operation != "collaboration.acknowledge" || request.WorkspaceID != ref.WorkspaceID || request.ConversationID != ref.ConversationID || request.Accept != nil || request.Native != nil {
			t.Error("admission revocation changed the canonical request scope")
		}
		var ack api.CollaborationAcknowledgement
		if json.Unmarshal(request.Value, &ack) != nil {
			t.Error("invalid acknowledgement")
		}
		acknowledgements <- ack
		return &api.Response{}, nil
	}))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: ref.Generation}}, calls, acknowledgements
}

func TestRegisteredContinuationRevocationRevalidatesCanonicalBatchAndTarget(t *testing.T) {
	ref := reclamationTestRef()
	ref.Kind, ref.ContinuationID = ReclaimCoordinator, "persisted-batch"
	access, calls, acknowledgements := continuationAdmissionServer(t, ref)
	allowed := true
	port, err := NewExecutionReclaimer(func(context.Context, RegisteredTurn) (RegisteredTurn, error) {
		if !allowed {
			return RegisteredTurn{}, ErrForbidden
		}
		return ref, nil
	}, func(context.Context, RegisteredTurn) (RuntimeAccess, error) { return access, nil })
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = port.RevokeRegisteredContinuation(t.Context(), ref, []string{"second", "first"}); err != nil {
			t.Fatal(err)
		}
		ack := <-acknowledgements
		if ack.BatchID != ref.ContinuationID || ack.ReceiverID != "cancelled-continuation-"+ref.RegistrationID || len(ack.ReceiptIDs) != 2 {
			t.Fatalf("revocation lost its persisted identity: %+v", ack)
		}
	}
	for _, change := range []func(*RegisteredTurn){func(v *RegisteredTurn) { v.OwnerUserID = "foreign" }, func(v *RegisteredTurn) { v.WorkspaceID = "foreign" }, func(v *RegisteredTurn) { v.ConversationID = "foreign" }, func(v *RegisteredTurn) { v.Generation++ }, func(v *RegisteredTurn) { v.ContinuationID = "foreign" }, func(v *RegisteredTurn) { v.Kind = ReclaimThread }} {
		input := ref
		change(&input)
		if err = port.RevokeRegisteredContinuation(t.Context(), input, []string{"first"}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("changed binding was accepted: %+v %v", input, err)
		}
	}
	allowed = false
	if err = port.RevokeRegisteredContinuation(t.Context(), ref, []string{"first"}); !errors.Is(err, ErrForbidden) || calls.Load() != 2 {
		t.Fatalf("revocation cached Root authorization: calls=%d error=%v", calls.Load(), err)
	}
}
