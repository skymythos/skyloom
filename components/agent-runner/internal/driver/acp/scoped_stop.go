package acpdriver

import (
	"context"

	agentdriver "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/driver"
	acp "github.com/coder/acp-go-sdk"
)

func (d *Driver) StopExpected(ctx context.Context, task, node, sessionID string, attempt int) error {
	d.mu.RLock()
	session := d.sessions[sessionKey(task, node)]
	d.mu.RUnlock()
	if session == nil {
		return agentdriver.ErrSessionNotRunning
	}
	if session.id != sessionID || (attempt > 0 && session.attempt != attempt) {
		return agentdriver.ErrSessionChanged
	}
	session.memberMu.Lock()
	if session.memberCancel != nil {
		session.memberCancel()
	}
	session.memberMu.Unlock()
	if session.interruptQuestions != nil {
		session.interruptQuestions()
	}
	if session.turns != nil && !session.turns.requestStop() {
		return nil
	}
	return session.client.Cancel(ctx, acp.CancelNotification{SessionId: acp.SessionId(session.id)})
}
