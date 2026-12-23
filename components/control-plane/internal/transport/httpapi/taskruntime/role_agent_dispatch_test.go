package taskruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	roleimhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/roleim"
)

type dispatchRoleAgentStub struct {
	RoleAgentService
	dispatchErr error
	cancels     int
}

func (s *dispatchRoleAgentStub) DispatchDirect(context.Context, iam.Principal, collaboration.DirectDispatchRequest) (collaboration.DirectDispatchResult, error) {
	return collaboration.DirectDispatchResult{}, s.dispatchErr
}
func (s *dispatchRoleAgentStub) CancelDirect(context.Context, iam.Principal, string, string, string) error {
	s.cancels++
	return nil
}

type directCancelChatStub struct {
	ChatService
	detail  workspaceagent.ConversationDetail
	cancels int
}

func (s *directCancelChatStub) GetConversation(context.Context, iam.Principal, string, string) (workspaceagent.ConversationDetail, error) {
	return s.detail, nil
}
func (s *directCancelChatStub) CancelTurn(_ context.Context, _ iam.Principal, r workspaceagent.CancelTurnRequest) (workspaceagent.Turn, workspaceagent.Event, error) {
	s.cancels++
	for _, turn := range s.detail.Turns {
		if turn.ID == r.TurnID {
			if turn.Revision != r.ExpectedRevision {
				return turn, workspaceagent.Event{}, workspaceagent.ErrConflict
			}
			turn.Status = workspaceagent.TurnCanceled
			turn.Revision++
			return turn, workspaceagent.Event{Type: workspaceagent.EventTurnCanceled}, nil
		}
	}
	return workspaceagent.Turn{}, workspaceagent.Event{}, workspaceagent.ErrNotFound
}

func TestRoleAgentDispatchUnavailableIs503(t *testing.T) {
	roles := &dispatchRoleAgentStub{dispatchErr: collaboration.ErrExecutionUnavailable}
	h := New(Services{RoleAgents: roles})
	r := authenticatedRequest(http.MethodPost, "/api/v1/chat/role-agent-dispatch", []byte(`{"workspaceId":"w","conversationId":"c","agentAssetId":"a","releaseVersion":"1.0.0","instruction":"review"}`))
	r.Header.Set("Idempotency-Key", "dispatch")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestDirectCancelChecksTurnCASBeforeCancellingExecution(t *testing.T) {
	turn := workspaceagent.Turn{ID: "turn", ConversationID: "c", WorkspaceID: "w", Status: workspaceagent.TurnRunning, Revision: 2}
	chat := &directCancelChatStub{detail: workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{turn}, Messages: []workspaceagent.Message{{ID: "message", ConversationID: "c", TurnID: "turn", Action: "role_agent_dispatch"}}}}
	roles := &dispatchRoleAgentStub{}
	h := New(Services{Chat: chat, RoleAgents: roles})
	r := authenticatedRequest(http.MethodPost, "/api/v1/chat/turn-cancel", []byte(`{"workspaceId":"w","conversationId":"c","turnId":"turn","expectedRevision":1}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusConflict || roles.cancels != 0 {
		t.Fatalf("status=%d physicalCancels=%d body=%s", w.Code, roles.cancels, w.Body.String())
	}
}

func TestDirectCancelPersistsCASBeforeCancellingExecution(t *testing.T) {
	turn := workspaceagent.Turn{ID: "turn", ConversationID: "c", WorkspaceID: "w", Status: workspaceagent.TurnRunning, Revision: 2}
	chat := &directCancelChatStub{detail: workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{turn}, Messages: []workspaceagent.Message{{ID: "message", ConversationID: "c", TurnID: "turn", Action: "role_agent_dispatch"}}}}
	roles := &dispatchRoleAgentStub{}
	h := New(Services{Chat: chat, RoleAgents: roles})
	r := authenticatedRequest(http.MethodPost, "/api/v1/chat/turn-cancel", []byte(`{"workspaceId":"w","conversationId":"c","turnId":"turn","expectedRevision":2}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || chat.cancels != 1 || roles.cancels != 1 {
		t.Fatalf("status=%d storeCancels=%d physicalCancels=%d body=%s", w.Code, chat.cancels, roles.cancels, w.Body.String())
	}
}

type collaborationRunStub struct {
	roleimhttp.Runs
	err error
}

func (s *collaborationRunStub) ControlRun(context.Context, iam.Principal, roleimhttp.RunControl) error {
	return s.err
}

func TestCancelChatTurnIgnoresInactiveCollaborationRunAndMapsConflict(t *testing.T) {
	turn := workspaceagent.Turn{ID: "turn", ConversationID: "c", WorkspaceID: "w", Status: workspaceagent.TurnRunning, Revision: 2}
	chat := &directCancelChatStub{detail: workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{turn}}}
	h := New(Services{Chat: chat, CollaborationRuns: &collaborationRunStub{err: collaborationrun.ErrRootNotActive}})
	r := authenticatedRequest(http.MethodPost, "/api/v1/chat/turn-cancel", []byte(`{"workspaceId":"w","conversationId":"c","turnId":"turn","expectedRevision":2,"collaborationRootId":"root-1","collaborationRevision":1}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || chat.cancels != 1 {
		t.Fatalf("inactive collab cancel status=%d cancels=%d body=%s", w.Code, chat.cancels, w.Body.String())
	}

	hConflict := New(Services{Chat: chat, CollaborationRuns: &collaborationRunStub{err: collaborationrun.ErrConflict}})
	r2 := authenticatedRequest(http.MethodPost, "/api/v1/chat/turn-cancel", []byte(`{"workspaceId":"w","conversationId":"c","turnId":"turn","expectedRevision":2,"collaborationRootId":"root-1","collaborationRevision":1}`))
	w2 := httptest.NewRecorder()
	hConflict.ServeHTTP(w2, r2)
	if w2.Code != http.StatusConflict {
		t.Fatalf("conflict collab cancel status=%d want 409 body=%s", w2.Code, w2.Body.String())
	}
}
