package workspaceagent

import (
	"sync"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type sessionInteractionKey struct {
	user, workspace, conversation, turn string
}

func localInteractionKey(user string, run native.RunRequest) sessionInteractionKey {
	return sessionInteractionKey{user: user, workspace: run.WorkspaceID, conversation: run.ConversationID, turn: run.TurnID}
}

// sessionInteractionGate 串行化同一 Turn 的本地和平台交互。
type sessionInteractionGate struct {
	mu    sync.Mutex
	owner string
}

func (g *sessionInteractionGate) blocked() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.owner != ""
}

func (g *sessionInteractionGate) acquire(owner string, retry bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if owner == "" || (g.owner != "" && (!retry || g.owner != owner)) {
		return false
	}
	g.owner = owner
	return true
}

func (g *sessionInteractionGate) check(owner string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return owner != "" && g.owner == owner
}

func (g *sessionInteractionGate) release(owner string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if owner == "" || (g.owner != "" && g.owner != owner) {
		return false
	}
	g.owner = ""
	return true
}

func (w *Worker) localInteraction(run native.RunRequest, user string) (*sessionInteractionGate, error) {
	if run.SessionTools == nil {
		return &sessionInteractionGate{}, nil
	}
	gate, ok := w.localInteractions.Load(localInteractionKey(user, run))
	if !ok {
		return nil, ErrCapabilityUnavailable
	}
	return gate.(*sessionInteractionGate), nil
}

func (w *Worker) localInteractionCurrent(user string, run native.RunRequest, gate *sessionInteractionGate) bool {
	current, ok := w.localInteractions.Load(localInteractionKey(user, run))
	return ok && current == gate
}
