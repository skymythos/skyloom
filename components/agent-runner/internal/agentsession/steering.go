package agentsession

import (
	"context"
	"strings"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

var ErrInputNotRunning = native.ErrInputNotRunning
var ErrInputUnsupported = native.ErrInputUnsupported

// Steer addresses the already-running Pi prompt. A transport failure retains unknown;
// it never cancels the prompt or creates another execution to conceal uncertainty.
func (m *Manager) Steer(ctx context.Context, owner string, generation uint64, in native.InputRequest) (native.InputReceipt, error) {
	unknown := native.InputReceipt{InputID: in.InputID, State: "unknown"}
	if err := m.validateSteeringRequest(ctx, owner, generation, in); err != nil {
		return unknown, err
	}
	rt, err := m.steeringTarget(in)
	if err != nil {
		return unknown, err
	}
	receipt := rt.session.Steer(ctx, in)
	if receipt.State == "not_ready" {
		return unknown, ErrInputNotRunning
	}
	return receipt, nil
}

func (m *Manager) validateSteeringRequest(ctx context.Context, owner string, generation uint64, in native.InputRequest) error {
	if owner != m.cfg.OwnerID || generation != m.cfg.Generation {
		return &requestError{requestForbidden, "forbidden"}
	}
	if !validSteeringInput(generation, in) {
		return &requestError{requestInvalid, "invalid request"}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if m.cfg.AuthorizeConversation != nil {
		return m.cfg.AuthorizeConversation(ctx, in.WorkspaceID, in.ConversationID)
	}
	return nil
}
func validSteeringInput(generation uint64, in native.InputRequest) bool {
	return in.RuntimeGeneration == generation && validID(in.WorkspaceID) && validID(in.ConversationID) && validID(in.TurnID) && validID(in.InputID) && (in.QueryOnly || (strings.TrimSpace(in.Text) != "" && len(in.Text) <= 1<<20))
}

// Snapshot only immutable runtime identity under activeMu: SessionUpdate needs the
// same lock while an extension request is pending, so it cannot span network I/O.
func (m *Manager) steeringTarget(in native.InputRequest) (*runtime, error) {
	m.mu.Lock()
	rt := m.live[key(in.WorkspaceID, in.ConversationID)]
	closed := m.closed
	m.mu.Unlock()
	if closed || rt == nil {
		return nil, ErrInputNotRunning
	}
	if rt.session != nil && !rt.session.CanSteer() {
		return nil, ErrInputUnsupported
	}
	rt.activeMu.Lock()
	defer rt.activeMu.Unlock()
	if rt.current == nil || rt.current.id != in.TurnID || rt.session == nil || rt.sessionID == "" {
		return nil, ErrInputNotRunning
	}
	if rt.current.ctx != nil && rt.current.ctx.Err() != nil {
		return nil, ErrInputNotRunning
	}
	return rt, nil
}
