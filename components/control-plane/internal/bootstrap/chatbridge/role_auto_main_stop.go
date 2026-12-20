package chatbridge

import workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"

// mainInputStoppedTurn preserves background work only for the dedicated current-response stop.
// A failed Turn does not gain that privilege from a stale stop marker.
func MainInputStoppedTurn(turn workspaceagent.Turn) bool {
	return turn.Status == workspaceagent.TurnCanceled && turn.MainInputStop
}
