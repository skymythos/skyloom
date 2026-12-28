package agentconversation

import (
	"context"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// launch is called under Server.mu. Reserving before spawning fences retries.
func (s *Server) launch(parent context.Context, request native.RunRequest) {
	if _, exists := s.running[request.TurnID]; exists {
		return
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	s.running[request.TurnID] = cancel
	s.wg.Add(1)
	go safego.Run("agentconversation.launch", func() { defer cancel(); s.runContext(ctx, request) })
}

func (s *Server) startPending(ctx context.Context, q api.Request) (api.Acceptance, error) {
	if !validRestartRequest(q, s.generation) {
		return api.Acceptance{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return api.Acceptance{}, ErrConflict
	}
	detail, err := s.store.StateDetail(ctx, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return api.Acceptance{}, err
	}
	accepted, err := restartAcceptance(detail, q)
	if err != nil {
		return accepted, err
	}
	s.launch(ctx, *q.Native)
	return accepted, nil
}
func validRestartRequest(q api.Request, generation uint64) bool {
	return q.Native != nil && q.Native.ThreadPassResume == nil && q.Native.MemberResume == nil && q.Accept != nil && q.Native.RuntimeGeneration == generation && q.Native.WorkspaceID == q.WorkspaceID && q.Native.ConversationID == q.ConversationID && q.Native.TurnID == q.TurnID
}
func restartAcceptance(detail api.Detail, q api.Request) (api.Acceptance, error) {
	for _, turn := range detail.Turns {
		if turn.ID != q.TurnID {
			continue
		}
		if turn.Status != "queued" || digest(turn.Model) != digest(q.Accept.Turn.Model) || turn.RequestSHA256 != q.Accept.Turn.RequestSHA256 {
			return api.Acceptance{}, ErrConflict
		}
		return restartMessageAcceptance(detail, turn)
	}
	return api.Acceptance{}, ErrNotFound
}
func restartMessageAcceptance(detail api.Detail, turn api.Turn) (api.Acceptance, error) {
	for _, message := range detail.Messages {
		if message.ID != turn.MessageID {
			continue
		}
		if message.Action != "" || message.Role != "user" {
			return api.Acceptance{}, ErrConflict
		}
		return api.Acceptance{Conversation: detail.Conversation, Turn: turn, Message: message}, nil
	}
	return api.Acceptance{}, ErrNotFound
}

// Server shutdown owns all admitted turns, including detached queued requests.
func (s *Server) cancelRunningTurns() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cancel := range s.running {
		cancel()
	}
}
