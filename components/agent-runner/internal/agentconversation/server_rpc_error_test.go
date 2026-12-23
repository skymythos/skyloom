package agentconversation

import (
	"context"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestConversationRPCInterruptedStorageRead(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	if err := store.db.Close(); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store, generation: 7}
	base := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	canceled, cancel := context.WithCancel(base)
	cancel()
	expired, stop := context.WithDeadline(base, time.Time{})
	defer stop()
	for _, test := range []struct {
		name string
		ctx  context.Context
		code codes.Code
	}{
		{"canceled", canceled, codes.Canceled},
		{"deadline", expired, codes.DeadlineExceeded},
		{"live-storage-failure", base, codes.Unavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, err := server.Call(test.ctx, &api.Request{Operation: api.OperationTurnWaitStopped, WorkspaceID: "workspace", ConversationID: "conversation", TurnID: "turn"})
			if response != nil || status.Code(err) != test.code {
				t.Fatalf("interrupted read returned proof=%+v code=%s, want %s: %v", response, status.Code(err), test.code, err)
			}
		})
	}
}
