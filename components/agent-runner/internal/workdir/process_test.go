package sandboxprovider_test

import (
	"context"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir"
)

func TestProcessRejectsTaskIDPathTraversal(t *testing.T) {
	provider := sandboxprovider.NewProcess(t.TempDir())
	for _, taskID := range []string{"../outside", "nested/task", `nested\\task`, ".", ".."} {
		t.Run(taskID, func(t *testing.T) {
			if _, err := provider.Prepare(context.Background(), sandboxprovider.Request{TaskID: taskID}); err == nil {
				t.Fatalf("Prepare(%q) succeeded, want an error", taskID)
			}
		})
	}
}
