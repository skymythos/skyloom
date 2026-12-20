package knowledgesync

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
)

type knowledgeSyncApplicationCommitFailure struct {
	documentsync.TaskRepository
	fail bool
}

func (r *knowledgeSyncApplicationCommitFailure) Commit(ctx context.Context, input documentsync.CommitRequest) (documentsync.SourceRoot, error) {
	if r.fail && len(input.Documents) > 0 {
		r.fail = false
		return documentsync.SourceRoot{}, errors.New("injected task commit failure")
	}
	return r.TaskRepository.Commit(ctx, input)
}

func TestKnowledgeSyncApplicationRetryAfterTargetWriteAndTaskCommitFailure(t *testing.T) {
	t.Parallel()
	repository := &knowledgeSyncApplicationCommitFailure{TaskRepository: knowledgesynctest.NewMemoryRepository(), fail: true}
	f := newKnowledgeSyncApplicationFixtureWithRepositories(t, repository, knowledgetest.NewMemoryRepository())
	task := f.save(t, f.apiRequest())
	push := knowledgeSyncImportRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, TaskID: task.ID, ExternalDocumentID: "same-record", Title: "Record", Content: "immutable body", Path: "record.md"}
	failed, err := f.service.Import(t.Context(), f.owner, push)
	if err == nil && failed.Status == documentsync.RunSucceeded {
		t.Fatalf("failed task commit reported success: %+v", failed)
	}
	stored := f.documents(t)
	if len(stored) != 1 || stored[0].Revision != 1 {
		t.Fatalf("knowledge write before failure=%+v", stored)
	}
	id := stored[0].ID
	f.importDocument(t, push, documentsync.ItemImported)
	recovered := f.documents(t)
	if len(recovered) != 1 || recovered[0].ID != id || recovered[0].Revision != 1 || f.backend.stores != 1 || f.backend.publishes != 1 {
		t.Fatalf("recovered=%+v stores=%d publishes=%d", recovered, f.backend.stores, f.backend.publishes)
	}
}

func TestKnowledgeSyncApplicationCannotOverwriteManualKnowledge(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	manual, err := f.knowledge.SaveDocument(t.Context(), TaskPrincipal(f.owner), knowledge.SaveDocumentInput{KnowledgeBaseID: f.base.ID, Path: "manual.md", Title: "Manual", Content: "preserve manual content"})
	if err != nil {
		t.Fatal(err)
	}
	input := f.apiRequest()
	input.FolderPath = ""
	task := f.save(t, input)
	run, importErr := f.service.Import(t.Context(), f.owner, knowledgeSyncImportRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, TaskID: task.ID, ExternalDocumentID: "external", Title: "External", Content: "overwrite", Path: "manual.md"})
	if importErr == nil && run.Status == documentsync.RunSucceeded {
		t.Fatalf("manual collision succeeded: %+v", run)
	}
	detail, err := f.knowledge.GetWorkspaceDocument(t.Context(), TaskPrincipal(f.owner), f.base.ID, manual.ID)
	if err != nil || detail.Content != "preserve manual content" || detail.Revision != 1 || detail.SourceKind != knowledge.DocumentSourceManual {
		t.Fatalf("manual=%+v err=%v", detail, err)
	}
	if len(f.documents(t)) != 1 {
		t.Fatal("collision created a second document")
	}
}
