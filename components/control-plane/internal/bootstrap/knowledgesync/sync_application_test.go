package knowledgesync

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

func (f *knowledgeSyncApplicationFixture) save(t *testing.T, input knowledgeSyncSaveRequest) knowledgeSyncTask {
	t.Helper()
	task, err := f.service.Save(t.Context(), f.owner, input)
	if err != nil {
		t.Fatal(err)
	}
	return task
}
func (f *knowledgeSyncApplicationFixture) target(t *testing.T, taskID string) knowledgeSyncTargetRequest {
	t.Helper()
	root, err := f.repository.GetRoot(t.Context(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	return knowledgeSyncTargetRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, TaskID: taskID, ExpectedRevision: root.Revision}
}
func (f *knowledgeSyncApplicationFixture) documents(t *testing.T) []knowledge.DocumentSummary {
	t.Helper()
	values, err := f.knowledge.ListWorkspaceDocuments(t.Context(), TaskPrincipal(f.platform), f.base.ID)
	if err != nil {
		t.Fatal(err)
	}
	return values
}
func (f *knowledgeSyncApplicationFixture) importDocument(t *testing.T, input knowledgeSyncImportRequest, want documentsync.ItemStatus) documentsync.SyncRun {
	t.Helper()
	run, err := f.service.Import(t.Context(), f.owner, input)
	if err != nil || run.Status != documentsync.RunSucceeded || len(run.Items) != 1 || run.Items[0].Status != want {
		t.Fatalf("run=%+v wanted=%s err=%v", run, want, err)
	}
	return run
}

func testKnowledgeSyncApplicationAPILifecycle(t *testing.T, f *knowledgeSyncApplicationFixture) {
	t.Helper()
	if f.owner.IsPlatformAdmin() || !f.owner.CanManageWorkspace(knowledgeSyncApplicationWorkspace) {
		t.Fatal("fixture must use an ordinary workspace administrator")
	}
	task := f.save(t, f.apiRequest())
	if task.SourceType != "api" || task.Frequency != "push" || task.OwnerUserID != f.owner.SubjectID {
		t.Fatalf("saved=%+v", task)
	}
	push := knowledgeSyncImportRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, TaskID: task.ID, ExternalDocumentID: "business-document", Title: "Runbook", Content: "# First", Path: "runbook.md", SourceRevision: "upstream-1"}
	f.importDocument(t, push, documentsync.ItemImported)
	documents := f.documents(t)
	if len(documents) != 1 || documents[0].Path != "business/runbook.md" || documents[0].SourceKind != knowledge.DocumentSourceAPI || documents[0].Revision != 1 || documents[0].IndexStatus != "ready" {
		t.Fatalf("documents=%+v", documents)
	}
	id := documents[0].ID
	f.importDocument(t, push, documentsync.ItemUnchanged)
	if f.backend.publishes != 1 {
		t.Fatalf("duplicate import published %d versions", f.backend.publishes)
	}
	push.Content, push.SourceRevision = "# Updated", "upstream-2"
	f.importDocument(t, push, documentsync.ItemUpdated)
	push.Path, push.Title = "renamed/runbook.md", "Renamed runbook"
	f.importDocument(t, push, documentsync.ItemUpdated)
	push.ContentType = "text/plain"
	f.importDocument(t, push, documentsync.ItemUpdated)
	detail, err := f.knowledge.GetWorkspaceDocument(t.Context(), TaskPrincipal(f.owner), f.base.ID, id)
	if err != nil || detail.Revision != 4 || detail.Path != "business/renamed/runbook.md" || detail.ContentType != "text/plain" || detail.Content != "# Updated" {
		t.Fatalf("updated detail=%+v err=%v", detail, err)
	}
	history, err := f.knowledge.ListDocumentHistory(t.Context(), TaskPrincipal(f.owner), f.base.ID, id)
	if err != nil || len(history) != 4 {
		t.Fatalf("history=%+v err=%v", history, err)
	}
	original, err := f.knowledge.GetDocumentRevision(t.Context(), TaskPrincipal(f.owner), f.base.ID, id, history[3].ID)
	if err != nil || original.Content != "# First" || original.Path != "business/runbook.md" {
		t.Fatalf("original=%+v err=%v", original, err)
	}
	target := f.target(t, task.ID)
	paused, err := f.service.Control(t.Context(), f.owner, knowledgeSyncControlRequest{WorkspaceID: target.WorkspaceID, TaskID: target.TaskID, ExpectedRevision: target.ExpectedRevision, Action: "pause"})
	if err != nil || !paused.Paused {
		t.Fatalf("paused=%+v err=%v", paused, err)
	}
	if _, err = f.service.Import(t.Context(), f.owner, push); err == nil {
		t.Fatal("paused task accepted an import")
	}
	resumed, err := f.service.Control(t.Context(), f.owner, knowledgeSyncControlRequest{WorkspaceID: target.WorkspaceID, TaskID: target.TaskID, ExpectedRevision: paused.Revision, Action: "resume"})
	if err != nil || resumed.Paused {
		t.Fatalf("resumed=%+v err=%v", resumed, err)
	}
	f.importDocument(t, push, documentsync.ItemUnchanged)
	result, err := f.service.Delete(t.Context(), f.owner, f.target(t, task.ID))
	if err != nil || !result["deleted"] {
		t.Fatalf("deleted=%v err=%v", result, err)
	}
	if _, err = f.service.Import(t.Context(), f.owner, push); !errors.Is(err, documentsync.ErrNotFound) {
		t.Fatalf("deleted import err=%v", err)
	}
	listed, err := f.service.List(t.Context(), f.owner, knowledgeSyncApplicationWorkspace)
	if err != nil || len(listed) != 0 || len(f.documents(t)) != 1 || f.backend.deletes != 0 {
		t.Fatalf("listed=%+v deletes=%d err=%v", listed, f.backend.deletes, err)
	}
}

func TestKnowledgeSyncApplicationAPILifecycle(t *testing.T) {
	t.Parallel()
	testKnowledgeSyncApplicationAPILifecycle(t, newKnowledgeSyncApplicationFixture(t))
}

func TestKnowledgeSyncApplicationCurrentIdentityAndTargetIsolation(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	if _, err := f.service.Save(t.Context(), f.member, f.apiRequest()); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("member save err=%v", err)
	}
	foreign := f.createBase(t, "other-workspace")
	if _, err := f.knowledge.SaveGrant(t.Context(), TaskPrincipal(f.platform), knowledge.SaveGrantRequest{KnowledgeBaseID: foreign.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: knowledgeSyncApplicationWorkspace}); err != nil {
		t.Fatal(err)
	}
	input := f.apiRequest()
	input.KnowledgeBaseID = foreign.ID
	if _, err := f.service.Save(t.Context(), f.owner, input); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("foreign base err=%v", err)
	}
	input = f.apiRequest()
	input.WorkspaceID = "other-workspace"
	if _, err := f.service.Save(t.Context(), f.owner, input); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("foreign workspace err=%v", err)
	}
	task := f.save(t, f.apiRequest())
	if _, err := f.service.Get(t.Context(), f.member, knowledgeSyncApplicationWorkspace, task.ID); err != nil {
		t.Fatalf("member read err=%v", err)
	}
	push := knowledgeSyncImportRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, TaskID: task.ID, ExternalDocumentID: "record", Title: "Record", Content: "body"}
	if _, err := f.service.Import(t.Context(), f.member, push); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("member import err=%v", err)
	}
	if err := f.identityRepository.UpsertMembership(t.Context(), iam.Membership{UserID: f.owner.SubjectID, WorkspaceID: knowledgeSyncApplicationWorkspace, OrganizationID: iam.DefaultOrganizationID, Role: iam.WorkspaceMember}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Import(t.Context(), f.platform, push); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("downgraded owner accepted by platform caller: %v", err)
	}
	if _, err := f.service.SyncRoot(t.Context(), task.ID); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("background owner downgrade err=%v", err)
	}
	if len(f.documents(t)) != 0 {
		t.Fatal("owner downgrade wrote knowledge")
	}
}

func TestKnowledgeSyncApplicationArchivedWorkspaceRejected(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	workspace, err := f.identityRepository.FindWorkspace(t.Context(), knowledgeSyncApplicationWorkspace)
	if err != nil {
		t.Fatal(err)
	}
	workspace.Status = "archived"
	if _, err = f.identityRepository.SaveWorkspace(t.Context(), workspace, workspace.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = f.service.Save(t.Context(), f.platform, f.apiRequest()); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("archived workspace err=%v", err)
	}
}
