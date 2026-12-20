package development

import (
	"context"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type capacityNativeExecutor struct {
	nativeExecutor
	capacity api.ProjectCapacity
}

func (e capacityNativeExecutor) ProjectCapacity(_ context.Context, _ string, _, _ []string) api.ProjectCapacity {
	return e.capacity
}

func TestConversationCapacityUsesNativeProviderWhenAvailable(t *testing.T) {
	t.Parallel()
	want := api.ProjectCapacity{Known: true, Limit: 2, Busy: 1}
	executor := conversationNativeExecutor{sessions: capacityNativeExecutor{capacity: want}}
	if got := executor.ProjectCapacity(t.Context(), "workspace", []string{"thread"}, nil); got.Known != want.Known || got.Limit != want.Limit || got.Busy != want.Busy {
		t.Fatalf("native capacity=%+v", got)
	}
	executor.sessions = nil
	if got := executor.ProjectCapacity(t.Context(), "workspace", nil, nil); got.Known || got.Source != "unavailable" {
		t.Fatalf("missing provider capacity=%+v", got)
	}
}
