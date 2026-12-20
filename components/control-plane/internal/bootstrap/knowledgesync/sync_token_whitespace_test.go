package knowledgesync

import (
	"context"
	"errors"
	"testing"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

func TestKnowledgeSyncImportWhitespaceRejectedAtAllEntrypoints(t *testing.T) {
	t.Parallel()
	f, root, created, _ := openApiBarrierFixture(t)
	grant := barrierMachineCtx(t, f, created.Token)
	for _, target := range []struct{ ws, task string }{
		{" " + root.WorkspaceID, root.ID},
		{root.WorkspaceID, root.ID + " "},
		{"", root.ID},
		{root.WorkspaceID, ""},
	} {
		request := knowledgeSyncImportRequest{WorkspaceID: target.ws, TaskID: target.task, ExternalDocumentID: "x", Title: "x", Content: "x"}
		for _, ctx := range []context.Context{t.Context(), grant} {
			if _, err := f.service.Import(ctx, f.owner, request); !errors.Is(err, documentsync.ErrInvalid) {
				t.Fatalf("import %+v: %v", target, err)
			}
		}
	}
}
