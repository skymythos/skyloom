package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

// 父轮仍运行时，旧派发身份也不得退化成普通send并被绑定到当前代次。
func TestThreadManagedIdentityNeverFallsBackToLegacy(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	source := parentThreadSource(t, s, parent)
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "identity")), 1)
	th = bindThreadFixture(t, s, th, 2)
	for _, tc := range []struct {
		name, work string
		revision   uint64
		source     string
	}{
		{"old", th.WorkItemID, 1, source.ID}, {"half-work", th.WorkItemID, 0, source.ID}, {"half-revision", "", 2, source.ID}, {"foreign", "other-work", 2, source.ID}, {"missing-source", th.WorkItemID, 2, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := threadAcceptance(t, s, th, tc.name)
			in.ThreadSourceTurnID = tc.source
			in.ThreadWorkItemID = tc.work
			in.ThreadOperationRevision = tc.revision
			if _, _, err := s.Accept(t.Context(), in, tc.name); !errors.Is(err, ErrConflict) {
				t.Fatalf("mismatched managed identity=%v", err)
			}
		})
	}
	for _, bare := range []api.Accept{threadAcceptance(t, s, th, "bare"), func() api.Accept {
		in := threadAcceptance(t, s, th, "legacy-source")
		in.ThreadSourceTurnID = source.ID
		return in
	}()} {
		if _, _, err := s.Accept(t.Context(), bare, bare.Turn.ID); !errors.Is(err, ErrConflict) {
			t.Fatalf("bound Thread accepted without managed proof=%v", err)
		}
	}
	current, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil || current.ActiveTurnCount != 0 {
		t.Fatalf("rejected requests changed execution=%+v %v", current, err)
	}
}

// 请求摘要不能替代受管身份；即使正文和模型相同，同键换工作项/版本也必须冲突。
func TestThreadManagedIdentityParticipatesInAcceptanceReplay(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	source := parentThreadSource(t, s, parent)
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "replay-identity")), 1)
	in := threadAcceptance(t, s, th, "first")
	in.ThreadSourceTurnID = source.ID
	in.ThreadWorkItemID = th.WorkItemID
	in.ThreadOperationRevision = 1
	first, _, err := s.Accept(t.Context(), in, "same-key")
	if err != nil {
		t.Fatal(err)
	}
	if first.Turn.ThreadWorkItemID != th.WorkItemID || first.Turn.ThreadOperationRevision != 1 {
		t.Fatalf("identity not persisted=%+v", first.Turn)
	}
	for _, changed := range []api.Accept{withManagedIdentity(in, "other-work", 1), withManagedIdentity(in, th.WorkItemID, 2), withManagedIdentity(in, "", 0)} {
		if _, _, err = s.Accept(t.Context(), changed, "same-key"); !errors.Is(err, ErrConflict) {
			t.Fatalf("changed identity replay=%v", err)
		}
	}
	replay, created, err := s.Accept(t.Context(), in, "same-key")
	if err != nil || created || replay.Turn.ID != first.Turn.ID {
		t.Fatalf("same identity replay=%+v %v", replay, err)
	}
	if _, err = s.db.ExecContext(t.Context(), `UPDATE project_threads SET document=json_set(document,'$.archived',json('true')) WHERE id=?`, th.ID); err != nil {
		t.Fatal(err)
	}
	replay, created, err = s.Accept(t.Context(), in, "same-key")
	if err != nil || created || replay.Turn.ID != first.Turn.ID {
		t.Fatalf("archived Thread lost historical acceptance=%+v %v", replay, err)
	}
	newTurn := threadAcceptance(t, s, th, "after-archive")
	newTurn.ThreadSourceTurnID, newTurn.ThreadWorkItemID, newTurn.ThreadOperationRevision = source.ID, th.WorkItemID, th.OperationRevision
	if _, _, err = s.Accept(t.Context(), newTurn, "after-archive"); err != nil {
		t.Fatalf("archived Thread rejected current managed continuation=%v", err)
	}
}
func withManagedIdentity(in api.Accept, work string, revision uint64) api.Accept {
	in.ThreadWorkItemID, in.ThreadOperationRevision = work, revision
	return in
}

func TestBoundThreadRPCRequiresCurrentManagedProofForNewTurn(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	source := parentThreadSource(t, s, parent)
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "rpc-managed")), 2)
	server, err := NewServer(context.Background(), s, 7, &memberContextExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	call := func(input api.Accept, key string) (*api.Response, error) {
		request := api.Request{Operation: "accept", WorkspaceID: th.WorkspaceID, IdempotencyKey: key, Accept: &input,
			Native: &native.RunRequest{WorkspaceID: th.WorkspaceID, ConversationID: th.ID, TurnID: input.Turn.ID,
				RuntimeID: input.Conversation.RuntimeID, RuntimeGeneration: 7, TimeoutSeconds: 10}}
		return server.Call(ctx, &request)
	}
	for _, tc := range []struct {
		name, source, work string
		revision           uint64
	}{
		{"bare", "", "", 0},
		{"source-only", source.ID, "", 0},
		{"wrong-work", source.ID, "other", 2},
		{"wrong-revision", source.ID, th.WorkItemID, 1},
	} {
		input := threadAcceptance(t, s, th, tc.name)
		input.ThreadSourceTurnID, input.ThreadWorkItemID, input.ThreadOperationRevision = tc.source, tc.work, tc.revision
		response, callErr := call(input, tc.name)
		if callErr != nil || response.Error != ErrConflict.Error() {
			t.Fatalf("%s response=%+v err=%v", tc.name, response, callErr)
		}
	}
	input := threadAcceptance(t, s, th, "trusted")
	input.ThreadSourceTurnID, input.ThreadWorkItemID, input.ThreadOperationRevision = source.ID, th.WorkItemID, th.OperationRevision
	first, err := call(input, "trusted-key")
	if err != nil || first.Error != "" {
		t.Fatalf("trusted response=%+v err=%v", first, err)
	}
	var accepted api.Acceptance
	if json.Unmarshal(first.Data, &accepted) != nil || accepted.Turn.ID != input.Turn.ID {
		t.Fatalf("trusted acceptance=%+v", first)
	}
	replay, err := call(input, "trusted-key")
	var repeated api.Acceptance
	if err != nil || replay.Error != "" || json.Unmarshal(replay.Data, &repeated) != nil || repeated.Turn.ID != accepted.Turn.ID {
		t.Fatalf("replay response=%+v err=%v", replay, err)
	}
	var count int
	if err = s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM turns WHERE conversation=?`, th.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("accepted turns=%d err=%v", count, err)
	}
}
