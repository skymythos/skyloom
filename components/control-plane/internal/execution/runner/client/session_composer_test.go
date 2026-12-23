package runnerclient

import (
	"context"
	"errors"
	"strings"
	"testing"

	port "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	wire "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type composerReaderServer struct {
	*recordingRunnerV1
	query   *wire.ReadSessionComposerRequest
	payload []byte
	err     error
}

func (s *composerReaderServer) ReadSessionComposer(_ context.Context, q *wire.ReadSessionComposerRequest) (*wire.ReadSessionComposerResponse, error) {
	s.query = q
	return &wire.ReadSessionComposerResponse{DataJson: s.payload}, s.err
}

func TestSessionComposerClientPreservesScopeAndBoundsNativeReply(t *testing.T) {
	s := &composerReaderServer{recordingRunnerV1: &recordingRunnerV1{}, payload: []byte(`{"items":[]}`)}
	client := newTestV1Client(t, s, "runner-secret")
	q := port.SessionComposerRequest{ExecutionScope: port.ExecutionScope{WorkspaceID: "ws", TaskID: "task"}, WorkNodeID: "node", ExpectedSessionID: "native", RequestedByUserID: "owner", Kind: "configuration", ModelSelectionJSON: []byte(`{"modelId":"native-model"}`)}
	value, err := client.ReadSessionComposer(t.Context(), q)
	if err != nil || string(value) != string(s.payload) || s.query.ExpectedSessionId != "native" || s.query.RequestedByUserId != "owner" || string(s.query.ModelSelectionJson) != string(q.ModelSelectionJSON) {
		t.Fatal(value, err, s.query)
	}
	for _, payload := range []string{`{`, strings.Repeat("x", 4<<20+1)} {
		s.payload = []byte(payload)
		if _, err = client.ReadSessionComposer(t.Context(), q); err == nil {
			t.Fatal("invalid native response accepted")
		}
	}
	s.err = status.Error(codes.FailedPrecondition, "private")
	if _, err = client.ReadSessionComposer(t.Context(), q); err == nil || errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
