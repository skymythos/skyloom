package agentconversation

import (
	"context"
	"errors"
	"log/slog"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type mainInputExecutor interface {
	Steer(context.Context, native.InputRequest) (native.InputReceipt, error)
}

// launchMainInput 在 Server.mu 内登记，RPC 断开不取消已接收的输入。
// 写前保存 unknown 意图；超时后只能按同一 ID 查询，不再发新的 steer。
func (s *Server) launchMainInput(accepted api.Acceptance, candidate native.RunRequest) {
	if s.inputWorkers == nil {
		s.inputWorkers = map[string]bool{}
		s.inputWorkerCancels = map[string]context.CancelFunc{}
	}
	id := accepted.MainInput.ID
	if s.inputWorkers[id] {
		return
	}
	s.inputWorkers[id] = true
	ctx, cancel := context.WithCancel(s.ctx)
	s.inputWorkerCancels[id] = cancel
	s.wg.Go(func() {
		defer func() {
			cancel()
			s.mu.Lock()
			delete(s.inputWorkers, id)
			delete(s.inputWorkerCancels, id)
			s.notifyWorkerExitedLocked()
			s.mu.Unlock()
		}()
		s.deliverMainInput(ctx, accepted.Conversation, id, candidate)
	})
}

func (s *Server) deliverMainInput(ctx context.Context, conversation api.Conversation, id string, candidate native.RunRequest) {
	executor, ok := s.executor.(mainInputExecutor)
	if !ok {
		if err := s.store.updateMainInput(ctx, conversation.WorkspaceID, conversation.ID, id, api.MainInputFailed, "runtime_input_unavailable"); err != nil {
			slog.Warn("更新主输入失败状态出错", "inputId", id, "error", err)
		}
		return
	}
	timer := time.NewTimer(150 * time.Millisecond)
	defer timer.Stop()
	for ctx.Err() == nil {
		again := s.tryMainInput(ctx, conversation, id, candidate, executor)
		if !again {
			return
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(150 * time.Millisecond)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

func (s *Server) tryMainInput(ctx context.Context, c api.Conversation, id string, candidate native.RunRequest, executor mainInputExecutor) bool {
	r, message, target, err := s.store.mainInput(ctx, c.WorkspaceID, c.ID, id)
	if err != nil || inputFinal(r.State) {
		return false
	}
	if target.Status != "queued" && target.Status != "running" {
		s.finishEndedMainInput(ctx, c, id, r, target)
		return false
	}
	if target.Status == "queued" {
		return true
	}
	if !s.mainInputSettingsMatch(target.ID, candidate) {
		if err := s.store.updateMainInput(ctx, c.WorkspaceID, c.ID, id, api.MainInputFailed, "main_input_configuration_changed"); err != nil {
			slog.Warn("更新主输入配置变更状态出错", "inputId", id, "error", err)
		}
		return false
	}
	query := r.State != api.MainInputReceived
	if !query {
		blocked, prepareErr := s.prepareMainInputDelivery(ctx, c, id, r)
		if prepareErr != nil {
			return false
		}
		if blocked {
			return true
		}
	}
	return s.sendMainInput(ctx, c, id, candidate, executor, message, target, query)
}

func (s *Server) finishEndedMainInput(ctx context.Context, c api.Conversation, id string, r api.MainInputReceipt, target api.Turn) {
	switch r.State {
	case api.MainInputReceived:
		state := api.MainInputFailed
		if target.Status == "canceled" {
			state = api.MainInputCancelled
		}
		if err := s.store.updateMainInput(ctx, c.WorkspaceID, c.ID, id, state, "main_turn_ended_before_input"); err != nil {
			slog.Warn("更新主输入结束状态出错", "inputId", id, "error", err)
		}
	case api.MainInputAccepted:
		if err := s.store.updateMainInput(ctx, c.WorkspaceID, c.ID, id, api.MainInputUnknown, "main_turn_ended_without_consumption_proof"); err != nil {
			slog.Warn("更新主输入未知状态出错", "inputId", id, "error", err)
		}
	}
}

// prepareMainInputDelivery 先等待前序输入，再持久写下未知投递意图；此后只能按原 ID 查询。
func (s *Server) prepareMainInputDelivery(ctx context.Context, c api.Conversation, id string, r api.MainInputReceipt) (bool, error) {
	blocked, err := s.store.mainInputBlocked(ctx, c.ID, r)
	if err != nil || blocked {
		return blocked, err
	}
	return false, s.store.updateMainInput(ctx, c.WorkspaceID, c.ID, id, api.MainInputUnknown, "")
}

func (s *Server) sendMainInput(ctx context.Context, c api.Conversation, id string, candidate native.RunRequest, executor mainInputExecutor, message api.Message, target api.Turn, query bool) bool {
	text := candidate.Prompt
	if text == "" {
		text = message.Text
	}
	call, cancel := context.WithTimeout(ctx, 5*time.Second)
	result, err := executor.Steer(call, native.InputRequest{WorkspaceID: c.WorkspaceID, ConversationID: c.ID, TurnID: target.ID, InputID: id, Text: text, RuntimeGeneration: s.generation, QueryOnly: query})
	cancel()
	return s.recordMainInputResult(ctx, c, id, result, err, query)
}

func (s *Server) recordMainInputResult(ctx context.Context, c api.Conversation, id string, result native.InputReceipt, err error, query bool) bool {
	if errors.Is(err, native.ErrInputNotRunning) && !query {
		// 仅 Manager 明确确认尚未入队时恢复 received；传输不明不授予重投权限。
		_ = s.store.updateMainInput(ctx, c.WorkspaceID, c.ID, id, api.MainInputReceived, "")
		return true
	}
	if errors.Is(err, native.ErrInputUnsupported) && !query {
		_ = s.store.updateMainInput(ctx, c.WorkspaceID, c.ID, id, api.MainInputFailed, "runtime_input_unavailable")
		return false
	}
	if err != nil || result.InputID != id {
		return !query
	}
	switch result.State {
	case api.MainInputAccepted, api.MainInputDelivered, api.MainInputUnknown, api.MainInputCancelled:
		_ = s.store.updateMainInput(ctx, c.WorkspaceID, c.ID, id, result.State, "")
	}
	return !inputFinal(result.State)
}

// received/unknown 的前序尚不能证明已进入原生FIFO；先等其明确接收，
// 防止多个消息的 goroutine 调度顺序改变用户输入顺序。已接收无需等模型处理完。
func (s *Store) mainInputBlocked(ctx context.Context, conv string, input api.MainInputReceipt) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM main_inputs i JOIN messages m ON m.id=json_extract(i.document,'$.messageId') WHERE i.conversation=? AND i.turn=? AND m.ordinal<(SELECT ordinal FROM messages WHERE id=?) AND json_extract(i.document,'$.state') IN ('received','unknown')`, conv, input.TurnID, input.MessageID).Scan(&count)
	return count > 0, err
}

func inputFinal(state string) bool {
	return state == api.MainInputDelivered || state == api.MainInputCancelled || state == api.MainInputFailed
}

func (s *Server) mainInputSettingsMatch(turn string, candidate native.RunRequest) bool {
	s.mu.Lock()
	active, ok := s.activeRequests[turn]
	s.mu.Unlock()
	return !ok || (active.ActionMode == candidate.ActionMode && normalizedInputWorkMode(active.WorkMode) == normalizedInputWorkMode(candidate.WorkMode))
}

func (s *Server) rememberActiveRequest(request native.RunRequest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeRequests == nil {
		s.activeRequests = map[string]native.RunRequest{}
	}
	s.activeRequests[request.TurnID] = request
}
