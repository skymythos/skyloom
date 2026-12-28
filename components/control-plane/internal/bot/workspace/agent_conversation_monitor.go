package conversationworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// conversationTurnMonitor 仅保留绑定 owner/generation 的调用端与 Turn 定位。
// 回收平台租约不证明持有直连模型凭据的原生进程已停止，故确认终态前必须继续监督；
// 已观察到的撤权锁定为停止意图，暂时断连和后来恢复权限都不能撤销该意图。
type conversationTurnMonitor struct {
	client                                                 *AgentConversationClient
	owner, workspaceID, conversationID, turnID, actionMode string
	call                                                   func(context.Context, api.Request) (api.Response, error)
	lifetime                                               context.Context
	closeGrants, confirmActive                             func()
	stopRequested                                          bool
	legacyLookup                                           bool
}

func (m *conversationTurnMonitor) run(ctx context.Context, closeTransport func()) {
	defer closeTransport()
	defer m.releaseGrants()
	grantDone := m.lifetime.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-grantDone:
			m.releaseGrants()
			grantDone = nil
		case <-ticker.C:
			checkCtx, done := context.WithTimeout(ctx, 5*time.Second)
			finished := m.reconcile(checkCtx)
			done()
			if finished {
				return
			}
		}
	}
}

func (m *conversationTurnMonitor) releaseGrants() {
	if m.closeGrants != nil {
		m.closeGrants()
		m.closeGrants, m.confirmActive, m.lifetime = nil, nil, nil
	}
}

func (m *conversationTurnMonitor) authorized(ctx context.Context) bool {
	p, err := m.client.ResolvePrincipal(ctx, m.owner)
	if err != nil || p.SubjectID != m.owner || !p.CanAccessWorkspace(m.workspaceID) {
		return false
	}
	return m.client.Authorize == nil || m.client.Authorize(ctx, p, m.workspaceID, m.conversationID, m.actionMode) == nil
}

func (m *conversationTurnMonitor) reconcile(ctx context.Context) bool {
	if !m.stopRequested && !m.authorized(ctx) {
		m.stopRequested = true
		m.releaseGrants()
	}
	turn, err := m.lookupTurn(ctx)
	if errors.Is(err, ErrNotFound) {
		return true
	}
	if err != nil {
		return false
	}
	if conversationTurnTerminal(turn.Status) {
		return true
	}
	if m.stopRequested {
		return m.cancel(ctx, turn.Revision)
	}
	if m.confirmActive != nil && (turn.Status == "queued" || turn.Status == "running") {
		m.confirmActive()
	}
	return false
}

func (m *conversationTurnMonitor) lookupTurn(ctx context.Context) (api.Turn, error) {
	operation := api.OperationConversationState
	if m.legacyLookup {
		operation = "get"
	}
	reply, err := m.call(ctx, api.Request{Operation: operation, WorkspaceID: m.workspaceID, ConversationID: m.conversationID})
	if err == nil && !m.legacyLookup && (reply.Error == "invalid" || reply.Error == "unsupported") {
		m.legacyLookup = true
		reply, err = m.call(ctx, api.Request{Operation: "get", WorkspaceID: m.workspaceID, ConversationID: m.conversationID})
	}
	if err != nil {
		return api.Turn{}, err
	}
	if reply.Error == "not_found" {
		return api.Turn{}, ErrNotFound
	}
	var detail api.Detail
	if reply.Error != "" || json.Unmarshal(reply.Data, &detail) != nil {
		return api.Turn{}, ErrUnavailable
	}
	for _, turn := range detail.Turns {
		if turn.ID == m.turnID {
			return turn, nil
		}
	}
	// 分页或不完整快照中没读到 Turn 不等于得到明确的不存在证明。
	return api.Turn{}, ErrUnavailable
}

func (m *conversationTurnMonitor) cancel(ctx context.Context, revision uint64) bool {
	reply, err := m.call(ctx, api.Request{Operation: "cancel", WorkspaceID: m.workspaceID, ConversationID: m.conversationID, TurnID: m.turnID, ExpectedRevision: revision})
	var result struct {
		Turn api.Turn `json:"turn"`
	}
	return err == nil && reply.Error == "" && json.Unmarshal(reply.Data, &result) == nil && result.Turn.ID == m.turnID && conversationTurnTerminal(result.Turn.Status)
}

func conversationTurnTerminal(state string) bool {
	return state == "succeeded" || state == "failed" || state == "canceled"
}
