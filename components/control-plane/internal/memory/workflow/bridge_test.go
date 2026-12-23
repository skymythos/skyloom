package workflowmemory

import (
	"context"
	"errors"
	"strings"
	"testing"

	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

func TestBridgeCapturesTaskContributionAsIdempotentEvidenceAndAutomaticallyCollectedMemory(t *testing.T) {
	service, repository, _, _, _ := memorytest.NativeService(t)
	bridge, err := New(service)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", Status: identity.UserActive}
	request := CaptureTaskContributionRequest{
		Principal: principal, TaskID: "task-a", WorkspaceID: "workspace-a", FlowID: "feature-delivery", ExecutionGeneration: 2,
		Contributions: []ContributionArtifact{{WorkNodeID: "deliver", Attempt: 1, SHA256: "sha256:contribution", Content: []byte(`{
          "apiVersion":"fusion.io/v1alpha1","kind":"MemoryContribution",
          "summary":"The rollback procedure was verified.",
          "evidence":[{"title":"Rollback verification","content":"The documented rollback command restored the service."}],
          "candidates":[{"category":"expertise","title":"Rollback practice","content":"Verify rollback commands before release.","confidence":0.9}],
          "sourceArtifacts":[{"name":"delivery.md","sha256":"sha256:delivery"}]
        }`)}},
	}
	first, err := bridge.CaptureTaskContribution(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := bridge.CaptureTaskContribution(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if first.Disabled || first.EvidenceCount != 1 || first.CandidateCount != 1 || first.IdempotencyKey == "" || second.IdempotencyKey != first.IdempotencyKey {
		t.Fatalf("receipts = %#v / %#v", first, second)
	}
	if len(first.Results) != 1 || first.Results[0].Scope != "personal" || first.Results[0].State != "active" || first.Results[0].ID == "" || first.Results[0].Revision == 0 || first.Results[0] != second.Results[0] {
		t.Fatalf("personal result receipts = %#v / %#v", first.Results, second.Results)
	}
	memories, err := repository.ListMemories(t.Context(), principal.SubjectID)
	if err != nil {
		t.Fatal(err)
	}
	if len(memories) != 1 || !memories[0].Enabled || memories[0].Source.URI != "task:task-a/worknode:deliver/attempt:1" {
		t.Fatalf("overview = %#v", memories)
	}
	candidate := memories[0]
	if candidate.ExpirationDate != "" {
		t.Fatalf("automatically collected workflow memory must not expire as a candidate: %#v", candidate.ExpirationDate)
	}
	if candidate.Provenance == nil || len(candidate.Provenance.EvidenceIDs) != 1 {
		t.Fatalf("candidate provenance = %#v", candidate.Provenance)
	}
	evidence, err := repository.GetEvidence(t.Context(), "user-a", candidate.Provenance.EvidenceIDs[0])
	if err != nil || evidence.ExpiresAt != nil {
		t.Fatalf("workflow evidence retention = %#v, error = %v", evidence.ExpiresAt, err)
	}
}

func TestProjectMemoryFreezeIsScopedAndUnaffectedByLaterEdits(t *testing.T) {
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	scope := projectmemory.Scope{UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a"}
	created, err := backend.ApplyProjectMemory(t.Context(), projectmemory.Command{Operation: "project.memory.upsert", Scope: scope, IdempotencyKey: "manual-create", Memory: api.ProjectMemory{ID: "rule", ProjectID: scope.ProjectID, Title: "发布规则", Content: "先验证"}})
	if err != nil {
		t.Fatal(err)
	}
	personal, _ := personalmemory.New(memorytest.New())
	bridge, err := NewWithProjectMemory(personal, backend)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", Status: identity.UserActive}
	snapshot, err := bridge.FreezeProjectTaskContext(t.Context(), FreezeProjectTaskContextRequest{Principal: principal, WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, TaskID: "task-a", Query: "发布"})
	if err != nil || len(snapshot.Entries) != 1 || snapshot.UserID != "user-a" || snapshot.Entries[0].Content != "先验证" {
		t.Fatalf("snapshot = %#v, %v", snapshot, err)
	}
	_, err = backend.ApplyProjectMemory(t.Context(), projectmemory.Command{Operation: "project.memory.upsert", Scope: scope, IdempotencyKey: "manual-edit", ExpectedRevision: created.Revision, Memory: api.ProjectMemory{ID: "rule", ProjectID: scope.ProjectID, Title: "发布规则", Content: "人工修订"}})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Entries[0].Content != "先验证" {
		t.Fatalf("frozen snapshot changed: %#v", snapshot)
	}
	_, err = bridge.FreezeProjectTaskContext(t.Context(), FreezeProjectTaskContextRequest{Principal: identity.Principal{SubjectID: "user-b", Status: identity.UserActive}, WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, TaskID: "task-b", Query: "发布"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestProjectContributionUsesReceiptAndNeverWritesPersonalMemory(t *testing.T) {
	personal, personalRepository, engine, s, operations := memorytest.NativeService(t)
	backend, err := projectmemory.NewStoreBackend(s, operations.WithMemoryLock)
	if err != nil {
		t.Fatal(err)
	}
	bridge, err := NewWithProjectMemoryDistiller(personal, backend, engine)
	if err != nil {
		t.Fatal(err)
	}
	request := CaptureTaskContributionRequest{Principal: identity.Principal{SubjectID: "user-a", Status: identity.UserActive}, TaskID: "task-a", WorkspaceID: "workspace-a", ProjectID: "project-a", ExecutionGeneration: 1, Contributions: []ContributionArtifact{{WorkNodeID: "code", Attempt: 1, SHA256: "sha256:one", Content: []byte(`{"apiVersion":"fusion.io/v1alpha1","kind":"MemoryContribution","summary":"done","candidates":[{"category":"expertise","title":"规则","content":"项目经验","confidence":0.9}]}`)}}}
	first, err := bridge.CaptureTaskContribution(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := bridge.CaptureTaskContribution(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Results) != 1 || first.Results[0].Scope != "project" || first.Results[0].ProjectID != "project-a" || first.Results[0].State != "active" || first.Results[0].ID == "" || first.Results[0].Revision == 0 || first.Results[0] != second.Results[0] {
		t.Fatalf("project result receipts = %#v / %#v", first.Results, second.Results)
	}
	items, err := backend.ListProjectMemories(t.Context(), projectmemory.Scope{UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a"}, false)
	if err != nil || len(items) != 1 || items[0].Revision == 0 {
		t.Fatalf("project items = %#v, %v", items, err)
	}
	all, err := backend.ListProjectMemories(t.Context(), projectmemory.Scope{UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a"}, true)
	if err != nil || len(all) != 1 || all[0].Disabled {
		t.Fatalf("project evidence was recalled: %#v, %v", all, err)
	}
	candidate := items[0]
	_, err = backend.ApplyProjectMemory(t.Context(), projectmemory.Command{Operation: "project.memory.upsert", Scope: projectmemory.Scope{UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a"}, IdempotencyKey: "human-edit", ExpectedRevision: candidate.Revision, Memory: api.ProjectMemory{ID: candidate.ID, ProjectID: "project-a", Title: candidate.Title, Content: "人工优先"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = bridge.CaptureTaskContribution(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	items, err = backend.ListProjectMemories(t.Context(), projectmemory.Scope{UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a"}, false)
	for _, item := range items {
		if item.ID == candidate.ID && item.Content != "人工优先" {
			t.Fatalf("retry overwrote manual Project Memory: %#v", item)
		}
	}
	memories, err := personalRepository.ListMemories(t.Context(), "user-a")
	if err != nil || len(memories) != 0 {
		t.Fatalf("Personal Memory was polluted: %#v, %v", memories, err)
	}
	_, err = personalRepository.GetEvidence(t.Context(), "user-a", "anything")
	if err == nil {
		t.Fatal("unexpected personal evidence")
	}
}

func TestLegacyBridgeDisablesProjectContributionWithoutPersonalFallback(t *testing.T) {
	personalRepository := memorytest.New()
	personal, _ := personalmemory.New(personalRepository)
	bridge, _ := New(personal)
	receipt, err := bridge.CaptureTaskContribution(t.Context(), CaptureTaskContributionRequest{Principal: identity.Principal{SubjectID: "user-a", Status: identity.UserActive}, TaskID: "task-a", WorkspaceID: "workspace-a", ProjectID: "project-a", ExecutionGeneration: 1, Contributions: []ContributionArtifact{{WorkNodeID: "code", Attempt: 1, SHA256: "sha256:x", Content: []byte(`{"apiVersion":"fusion.io/v1alpha1","kind":"MemoryContribution","summary":"done"}`)}}})
	if err != nil || !receipt.Disabled {
		t.Fatalf("legacy receipt = %#v, %v", receipt, err)
	}
	memories, err := personalRepository.ListMemories(t.Context(), "user-a")
	if err != nil || len(memories) != 0 {
		t.Fatalf("legacy bridge polluted Personal Memory: %#v, %v", memories, err)
	}
}

func TestProjectEvidenceUsesNativeExtractionWithoutRawEvidenceCopy(t *testing.T) {
	personal, _, engine, s, operations := memorytest.NativeService(t)
	backend, err := projectmemory.NewStoreBackend(s, operations.WithMemoryLock)
	if err != nil {
		t.Fatal(err)
	}
	bridge, err := NewWithProjectMemoryDistiller(personal, backend, engine)
	if err != nil {
		t.Fatal(err)
	}
	request := CaptureTaskContributionRequest{Principal: identity.Principal{SubjectID: "user-a", Status: identity.UserActive}, TaskID: "task-a", WorkspaceID: "workspace-a", ProjectID: "project-a", ExecutionGeneration: 1, Contributions: []ContributionArtifact{{WorkNodeID: "code", Attempt: 1, SHA256: "sha256:evidence", Content: []byte(`{"apiVersion":"fusion.io/v1alpha1","kind":"MemoryContribution","summary":"evidence only"}`)}}}
	receipt, err := bridge.CaptureTaskContribution(t.Context(), request)
	if err != nil || receipt.EvidenceCount != 1 || receipt.CandidateCount != 1 {
		t.Fatalf("receipt=%+v err=%v", receipt, err)
	}
	all, err := backend.ListProjectMemories(t.Context(), projectmemory.Scope{UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a"}, true)
	if err != nil || len(all) != 1 || all[0].ID != receipt.Results[0].ID {
		t.Fatalf("all=%+v err=%v", all, err)
	}
}

func TestBridgeRejectsContributionThatCarriesAuthorityOrSensitiveContent(t *testing.T) {
	service, _ := personalmemory.New(memorytest.New())
	bridge, _ := New(service)
	principal := identity.Principal{SubjectID: "user-a", Status: identity.UserActive}
	for name, content := range map[string]string{
		"authority": `{"apiVersion":"fusion.io/v1alpha1","kind":"MemoryContribution","userId":"other-user","summary":"x"}`,
		"sensitive": `{"apiVersion":"fusion.io/v1alpha1","kind":"MemoryContribution","summary":"api_key=sk-abcdefghijklmnopqrstuvwxyz123456"}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := bridge.CaptureTaskContribution(t.Context(), CaptureTaskContributionRequest{Principal: principal, TaskID: "task-a", WorkspaceID: "workspace-a", ExecutionGeneration: 1, Contributions: []ContributionArtifact{{WorkNodeID: "code", Attempt: 1, SHA256: "sha256:x", Content: []byte(content)}}})
			if !errors.Is(err, ErrInvalidContribution) && !errors.Is(err, personalmemory.ErrSensitive) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestBridgeValidatesTheWholeContributionSetBeforeWriting(t *testing.T) {
	repository := memorytest.New()
	service, _ := personalmemory.New(repository)
	bridge, _ := New(service)
	principal := identity.Principal{SubjectID: "user-a", Status: identity.UserActive}
	valid := []byte(`{"apiVersion":"fusion.io/v1alpha1","kind":"MemoryContribution","summary":"verified","candidates":[{"category":"expertise","title":"lesson","content":"durable lesson","confidence":0.9}]}`)
	invalid := []byte(`{"apiVersion":"fusion.io/v1alpha1","kind":"MemoryContribution","summary":"invalid","unknown":true}`)
	_, err := bridge.CaptureTaskContribution(t.Context(), CaptureTaskContributionRequest{Principal: principal, TaskID: "task-a", WorkspaceID: "workspace-a", ExecutionGeneration: 1, Contributions: []ContributionArtifact{{WorkNodeID: "code", Attempt: 1, SHA256: "sha256:a", Content: valid}, {WorkNodeID: "verify", Attempt: 1, SHA256: "sha256:b", Content: invalid}}})
	if !errors.Is(err, ErrInvalidContribution) {
		t.Fatalf("error = %v", err)
	}
	memories, err := repository.ListMemories(t.Context(), principal.SubjectID)
	if err != nil || len(memories) != 0 {
		t.Fatalf("partial candidates were written: %#v, error = %v", memories, err)
	}
}

func TestBridgeSkipsCaptureWhenWorkflowLearningIsPaused(t *testing.T) {
	service, _ := personalmemory.New(memorytest.New())
	principal := identity.Principal{SubjectID: "user-a", Status: identity.UserActive}
	if _, err := service.SaveSettings(context.Background(), principal, personalmemory.SaveSettingsRequest{WorkflowLearningPaused: true}); err != nil {
		t.Fatal(err)
	}
	bridge, _ := New(service)
	receipt, err := bridge.CaptureTaskContribution(t.Context(), CaptureTaskContributionRequest{Principal: principal, TaskID: "task-a", WorkspaceID: "workspace-a", ExecutionGeneration: 1, Contributions: []ContributionArtifact{{WorkNodeID: "code", Attempt: 1, SHA256: "sha256:x", Content: []byte(`{"apiVersion":"fusion.io/v1alpha1","kind":"MemoryContribution","summary":"durable"}`)}}})
	if err != nil || !receipt.Disabled || receipt.EvidenceCount != 0 || receipt.CandidateCount != 0 {
		t.Fatalf("receipt = %#v, error = %v", receipt, err)
	}
}

type orderedProjectRecaller struct {
	projectmemory.Backend
	items []api.ProjectMemory
}

func (r orderedProjectRecaller) Recall(context.Context, projectmemory.Scope, string, int) ([]api.ProjectMemory, error) {
	return r.items, nil
}

func TestFreezeProjectTaskContextPreservesRelevanceOrderAndFitsByteBudget(t *testing.T) {
	service, _ := personalmemory.New(memorytest.New())
	recaller := orderedProjectRecaller{
		items: []api.ProjectMemory{
			{ID: "z-top-relevant", ProjectID: "project-a", Revision: 3, Title: "最相关规则", Content: strings.Repeat("高优先", 2000)},
			{ID: "m-oversized", ProjectID: "project-a", Revision: 2, Title: "超大次相关", Content: strings.Repeat("超预算", 8000)},
			{ID: "a-compact-relevant", ProjectID: "project-a", Revision: 1, Title: "紧凑相关项", Content: "保留在预算内"},
		},
	}
	bridge, err := NewWithProjectMemory(service, recaller)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", Status: identity.UserActive, WorkspaceIDs: []string{"workspace-a"}}
	snapshot, err := bridge.FreezeProjectTaskContext(t.Context(), FreezeProjectTaskContextRequest{
		Principal:   principal,
		WorkspaceID: "workspace-a",
		ProjectID:   "project-a",
		TaskID:      "task-budget",
		Query:       "部署规则",
	})
	if err != nil {
		t.Fatalf("FreezeProjectTaskContext failed on large recall set: %v", err)
	}
	if len(snapshot.Entries) != 2 || snapshot.Entries[0].MemoryID != "z-top-relevant" || snapshot.Entries[1].MemoryID != "a-compact-relevant" {
		t.Fatalf("expected relevance order [z-top-relevant, a-compact-relevant], got %+v", snapshot.Entries)
	}
}
