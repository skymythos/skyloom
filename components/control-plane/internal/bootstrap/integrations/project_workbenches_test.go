package integrations

import (
	"context"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

func TestProjectWorkbenchBackgroundStopsWithoutConfiguredProjection(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	RunProjectWorkbenches(ctx, &workspaceagent.Application{})
	cancel()
	ctx, cancel = context.WithCancel(t.Context())
	cancel()
	RunProjectWorkbenches(ctx, &workspaceagent.Application{})
}
