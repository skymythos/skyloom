package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// ConnectorAuthorizationError allows runtime tools to surface structured OAuth authorization requirements.
type ConnectorAuthorizationError interface {
	error
	ConnectorAuthorization() clibroker.AuthorizationRequired
}

// SetAuthorizationWaitStore wires persistent connector authorization wait recording and principal checks.
func (a *Application) SetAuthorizationWaitStore(store AuthorizationWaitStore, principals PrincipalResolver) error {
	if a == nil || store == nil || principals == nil {
		return ErrInvalid
	}
	a.authWaits = store
	a.authPrincipals = principals
	return nil
}

// NotifyConnectorAuthorization asynchronously wakes any conversation waiting on the completed grant.
func (a *Application) NotifyConnectorAuthorization(grant ConnectorAuthorizationGrant) {
	if a == nil || a.authWaits == nil {
		return
	}
	go safego.Run("auth-wait-reconcile", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := a.ReconcileConnectorAuthorization(ctx, grant); err != nil {
			slog.Warn("自动唤醒等待授权会话失败", "connectorKind", grant.ConnectorKind, "connectorId", grant.ConnectorID, "error", err)
		}
	})
}

// ReconcileConnectorAuthorization CAS-authorizes matching waits, verifies live access, wakes sandboxes, and submits continuation turns.
func (a *Application) ReconcileConnectorAuthorization(ctx context.Context, grant ConnectorAuthorizationGrant) error {
	if a == nil || a.authWaits == nil || a.authPrincipals == nil {
		return ErrCapabilityUnavailable
	}
	matched, err := a.authWaits.MatchAndAuthorize(ctx, grant)
	if err != nil {
		return err
	}
	// 同一会话若存在多条历史待授权记录，仅保留最新一条触发续跑，防止连续注入重复提示词。
	latestByConversation := make(map[string]AuthorizationWaitRecord, len(matched))
	order := make([]string, 0, len(matched))
	for _, wait := range matched {
		key := wait.WorkspaceID + "\x00" + wait.ConversationID
		if _, exists := latestByConversation[key]; !exists {
			order = append(order, key)
		}
		latestByConversation[key] = wait
	}
	var joined error
	for _, key := range order {
		wait := latestByConversation[key]
		if ctx.Err() != nil {
			return errors.Join(joined, ctx.Err())
		}
		if recErr := a.resumeAuthorizedWait(ctx, wait); recErr != nil {
			joined = errors.Join(joined, fmt.Errorf("authorization wait %q: %w", wait.WaitID, recErr))
		}
	}
	return joined
}

func (a *Application) resumeAuthorizedWait(ctx context.Context, wait AuthorizationWaitRecord) error {
	if wait.ContinuationTurnID != "" {
		return nil
	}
	principal, err := a.authPrincipals.ResolveActivePrincipal(ctx, wait.UserID)
	if err != nil || !principal.CanAccessWorkspace(wait.WorkspaceID) {
		_ = a.authWaits.CancelWait(ctx, wait.WaitID, wait.Revision)
		if err != nil {
			return err
		}
		return ErrForbidden
	}
	skip, skipErr := a.shouldSkipContinuationResume(ctx, principal, wait)
	if skipErr != nil {
		return skipErr
	}
	if skip {
		return nil
	}
	if wait.ConversationType == ConversationTypeAgentSession && a.wakeStore == nil && a.sandboxCoordinator != nil {
		if wakeErr := a.wakeSandboxForPermission(ctx, principal, wait.WorkspaceID); wakeErr != nil {
			return wakeErr
		}
	}
	accepted, err := a.SubmitTurn(ctx, principal, SubmitTurnRequest{
		WorkspaceID:      wait.WorkspaceID,
		ConversationID:   wait.ConversationID,
		ConversationType: wait.ConversationType,
		WorkMode:         wait.WorkMode,
		AgentBotID:       wait.AgentBotID,
		RuntimeID:        wait.RuntimeID,
		IdempotencyKey:   "connector-auth-continuation:" + wait.WaitID,
		Text:             connectorAuthorizationResumePrompt(wait),
	})
	if err != nil {
		return err
	}
	return a.authWaits.SetContinuationTurn(ctx, wait.WaitID, wait.Revision, accepted.Turn.ID)
}

func (a *Application) shouldSkipContinuationResume(ctx context.Context, principal identity.Principal, wait AuthorizationWaitRecord) (bool, error) {
	if wait.ConversationID == "" {
		return false, nil
	}
	detail, err := a.GetConversation(ctx, principal, wait.WorkspaceID, wait.ConversationID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return true, nil
		}
		return false, err
	}
	// 队列已暂停时不静默追加自动续跑消息，避免后续点击「继续队列」时意外吐出非用户主动发送的提示词。
	if detail.Queue.Paused {
		return true, nil
	}
	return a.hasActiveContinuationTurn(ctx, wait, detail), nil
}

func activeTurnIDSet(turns []Turn) map[string]struct{} {
	ids := make(map[string]struct{}, len(turns))
	for _, turn := range turns {
		if turn.Status == TurnRunning || turn.Status == TurnQueued {
			ids[turn.ID] = struct{}{}
		}
	}
	return ids
}

func (a *Application) hasActiveContinuationTurn(ctx context.Context, wait AuthorizationWaitRecord, detail ConversationDetail) bool {
	if a.authWaits == nil {
		return false
	}
	activeTurnIDs := activeTurnIDSet(detail.Turns)
	if len(activeTurnIDs) == 0 {
		return false
	}
	existing, err := a.authWaits.ListByConversation(ctx, wait.UserID, wait.WorkspaceID, wait.ConversationID)
	if err != nil {
		return false
	}
	for _, item := range existing {
		if item.ConnectorKind != wait.ConnectorKind {
			continue
		}
		if _, active := activeTurnIDs[item.ContinuationTurnID]; active {
			return true
		}
	}
	return false
}

func connectorAuthorizationResumePrompt(wait AuthorizationWaitRecord) string {
	target := wait.ConnectorKind
	if wait.Provider != "" {
		target += " (" + wait.Provider + ")"
	}
	return fmt.Sprintf(
		"用户已完成连接器 %s 的 OAuth 授权。请恢复上下文，先做必要的只读状态检查并避免重复执行已完成步骤，然后使用最新注入的短租约凭据继续完成上一轮因缺授权而暂停的操作。",
		target,
	)
}

func (w *Worker) recordPendingConnectorWait(ctx context.Context, turn Turn, conversationType ConversationType, agentBotID, runtimeID string, required clibroker.AuthorizationRequired) clibroker.AuthorizationRequired {
	if w == nil {
		return required
	}
	return recordPendingConnectorWaitWithStore(ctx, w.config.AuthorizationWaits, turn, conversationType, agentBotID, runtimeID, required)
}

func recordPendingConnectorWaitWithStore(ctx context.Context, store AuthorizationWaitStore, turn Turn, conversationType ConversationType, agentBotID, runtimeID string, required clibroker.AuthorizationRequired) clibroker.AuthorizationRequired {
	if store == nil || !ShouldSuspendForAuthorization(required.Reason) {
		return required
	}
	if required.ConnectorKind == "" {
		required.ConnectorKind = InferConnectorKind(required)
	}
	if required.ConnectorID == "" {
		required.ConnectorID = required.ConnectionID
	}
	// 自动续跑 Turn 自身再次命中同类授权缺口时，不再重新登记自动续跑等待，防止反复触发循环。
	if isRepeatedContinuationFailure(ctx, store, turn, required) {
		return required
	}
	stored, err := store.RecordPending(ctx, AuthorizationWaitRecord{
		UserID:           turn.UserID,
		WorkspaceID:      turn.WorkspaceID,
		ConversationID:   turn.ConversationID,
		ConversationType: conversationType,
		TurnID:           turn.ID,
		WorkMode:         turn.WorkMode,
		AgentBotID:       agentBotID,
		RuntimeID:        runtimeID,
		ConnectorKind:    required.ConnectorKind,
		ConnectorID:      required.ConnectorID,
		Provider:         required.Provider,
		Reason:           required.Reason,
	})
	if err != nil {
		return required
	}
	required.WaitID = stored.WaitID
	required.WaitState = stored.State
	return required
}

func isRepeatedContinuationFailure(ctx context.Context, store AuthorizationWaitStore, turn Turn, required clibroker.AuthorizationRequired) bool {
	if store == nil || turn.ID == "" || turn.ConversationID == "" {
		return false
	}
	existing, err := store.ListByConversation(ctx, turn.UserID, turn.WorkspaceID, turn.ConversationID)
	if err != nil {
		return false
	}
	for _, item := range existing {
		if item.ContinuationTurnID != turn.ID || item.ConnectorKind != required.ConnectorKind {
			continue
		}
		if item.ConnectorID == "" || required.ConnectorID == "" || item.ConnectorID == required.ConnectorID {
			return true
		}
	}
	return false
}

func (a *Application) enrichAuthorizationWaitEvents(ctx context.Context, principal identity.Principal, detail ConversationDetail) ConversationDetail {
	if a == nil || a.authWaits == nil || detail.Conversation.ID == "" {
		return detail
	}
	waits, err := a.authWaits.ListByConversation(ctx, principal.SubjectID, detail.Conversation.WorkspaceID, detail.Conversation.ID)
	if err != nil || len(waits) == 0 {
		return detail
	}
	return applyAuthorizationWaitOverlays(detail, waits)
}

func applyAuthorizationWaitOverlays(detail ConversationDetail, waits []AuthorizationWaitRecord) ConversationDetail {
	var maxCursor uint64
	for _, ev := range detail.Events {
		if ev.Cursor > maxCursor {
			maxCursor = ev.Cursor
		}
	}
	for _, wait := range waits {
		if wait.State == "" || wait.State == AuthorizationWaitStatePending || hasWaitStateEvent(detail.Events, wait) {
			continue
		}
		payload, err := json.Marshal(clibroker.AuthorizationRequired{
			WorkspaceID:   wait.WorkspaceID,
			ConnectionID:  wait.ConnectorID,
			Provider:      wait.Provider,
			ConnectorKind: wait.ConnectorKind,
			ConnectorID:   wait.ConnectorID,
			WaitID:        wait.WaitID,
			WaitState:     wait.State,
			Reason:        wait.Reason,
		})
		if err != nil {
			continue
		}
		maxCursor++
		detail.Events = append(detail.Events, Event{
			TurnID:     wait.TurnID,
			Cursor:     maxCursor,
			Sequence:   maxCursor,
			Type:       EventType(clibroker.AuthorizationRequiredEventType),
			Data:       payload,
			OccurredAt: wait.UpdatedAt,
		})
	}
	return detail
}

func hasWaitStateEvent(events []Event, wait AuthorizationWaitRecord) bool {
	for _, ev := range events {
		if ev.Type != EventType(clibroker.AuthorizationRequiredEventType) || ev.TurnID != wait.TurnID {
			continue
		}
		var parsed clibroker.AuthorizationRequired
		if json.Unmarshal(ev.Data, &parsed) != nil {
			continue
		}
		if strings.TrimSpace(parsed.WaitID) == wait.WaitID && strings.TrimSpace(parsed.WaitState) == wait.State {
			return true
		}
	}
	return false
}
