package knowledge_test

import (
	"context"
	"os"
	"testing"
	"time"

	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

// TestQualityEndToEndIntegration requires task-owned isolated PostgreSQL,
// Collector and GreptimeDB endpoints. It intentionally never targets the
// shared local deployment.
func TestQualityEndToEndIntegration(t *testing.T) {
	collectorEndpoint := os.Getenv("FUSION_TEST_QUALITY_COLLECTOR_ENDPOINT")
	greptimeEndpoint := os.Getenv("FUSION_TEST_QUALITY_GREPTIME_ENDPOINT")
	if collectorEndpoint == "" || greptimeEndpoint == "" {
		t.Skip("set FUSION_TEST_QUALITY_COLLECTOR_ENDPOINT and FUSION_TEST_QUALITY_GREPTIME_ENDPOINT to run this test")
	}
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository, err := knowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	backend := newDocumentWorkspaceTestBackend()
	backend.draftID = "quality-e2e-draft"
	clock := time.Date(2026, 9, 13, 8, 59, 0, 0, time.UTC)
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}, Now: func() time.Time { return clock }})
	if err != nil {
		t.Fatal(err)
	}
	suffix := uuid.NewString()
	workspaceID, subjectID, organizationID, taskID := "quality-ws-"+suffix, "quality-user-"+suffix, "quality-org-"+suffix, "quality-task-"+suffix
	owner := knowledge.Principal{SubjectID: subjectID, OrganizationIDs: []string{organizationID}, WorkspaceIDs: []string{workspaceID}, WorkspaceAdminIDs: []string{workspaceID}, WorkspaceOrganizations: map[string]string{workspaceID: organizationID}}
	admin := owner
	admin.SystemAdmin = true
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), admin, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: organizationID, BaseURL: "https://knowledge.invalid", APIKey: "fixture"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: workspaceID, Scope: knowledge.KnowledgeScopeWorkspace, Name: "Quality E2E"})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, Path: "quality.md", Title: "Quality", Content: "quality evidence"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draft.DraftRevision}); err != nil {
		t.Fatal(err)
	}
	exporter, err := q.New(t.Context(), q.Config{Enabled: true, Endpoint: collectorEndpoint, ServiceName: "quality-control-plane-e2e"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exporter.Shutdown(context.Background()) })
	reader, err := q.NewGreptimeDB(q.GreptimeConfig{Endpoint: greptimeEndpoint})
	if err != nil {
		t.Fatal(err)
	}
	service.ConfigureQuality(knowledge.QualityRuntime{Sink: exporter, Reader: reader, Task: func(_ context.Context, workspace, task string) (knowledge.QualityTask, error) {
		if workspace != workspaceID || task != taskID {
			return knowledge.QualityTask{}, knowledge.ErrNotFound
		}
		return knowledge.QualityTask{RunID: "run-" + suffix, FlowID: "flow-e2e", FlowVersion: "1", OwnerID: subjectID, WorkNodes: []string{"node-e2e"}}, nil
	}})
	claims := knowledge.TaskDelegation{TaskID: taskID, SubjectID: subjectID, OrganizationID: organizationID, WorkspaceID: workspaceID, ExpiresAt: time.Now().Add(time.Hour).Unix()}
	recalled, err := knowledge.RecallTaskForTest(knowledge.QualityContext(t.Context(), "node-e2e", 1), service, claims, "quality", 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(recalled.Hits) == 0 {
		t.Fatal("LightRAG fixture returned no hit")
	}
	hit := recalled.Hits[0]
	usage := knowledge.QualityUsageRequest{ReportID: "report-e2e", EvidenceID: recalled.EvidenceID, WorkNodeID: "node-e2e", Attempt: 1, Skill: "knowledge-recall@1.1.0", Helpfulness: "helpful", Uses: []q.Hit{{KnowledgeBaseID: hit.KnowledgeBaseID, DocumentID: hit.PageID, RevisionID: hit.IndexVersion, ChunkID: hit.ChunkID, Usage: "cited"}}}
	first, err := knowledge.ReportQualityForTest(t.Context(), service, claims, usage)
	if err != nil || first.Duplicate {
		t.Fatalf("first report=%+v err=%v", first, err)
	}
	duplicate, err := knowledge.ReportQualityForTest(t.Context(), service, claims, usage)
	if err != nil || !duplicate.Duplicate {
		t.Fatalf("duplicate report=%+v err=%v", duplicate, err)
	}
	clock = time.Date(2026, 9, 13, 9, 5, 0, 0, time.UTC)
	correct := true
	if _, err = service.EvaluateQuality(t.Context(), owner, knowledge.QualityEvaluationRequest{WorkspaceID: workspaceID, EvidenceID: recalled.EvidenceID, EvaluationID: "eval-e2e", DatasetVersion: "set-v1", RelevantDocumentIDs: []string{hit.PageID}, AnswerCorrect: &correct}); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 5; attempt++ {
		if err = service.FlushQuality(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	query := q.Query{WorkspaceID: workspaceID, TaskID: taskID, From: time.Date(2026, 9, 13, 8, 0, 0, 0, time.UTC), To: time.Date(2026, 9, 13, 10, 0, 0, 0, time.UTC), Limit: 100}
	for {
		view, queryErr := service.Quality(t.Context(), owner, query)
		if queryErr == nil && view.Source == "greptimedb" && view.Metrics.AnswerAccuracy.Value != nil && *view.Metrics.AnswerAccuracy.Value == 1 && view.Metrics.ReportCoverage.Value != nil && *view.Metrics.ReportCoverage.Value == 1 {
			if view.Metrics.ReportCoverage.Numerator != 1 || view.Metrics.ReportCoverage.Denominator != 1 {
				t.Fatalf("duplicate report deformed coverage: %#v", view.Metrics.ReportCoverage)
			}
			if view.Metrics.EvaluationCoverage.Numerator != 1 || view.Metrics.EvaluationCoverage.Denominator != 1 {
				t.Fatalf("late evaluation deformed coverage: %#v", view.Metrics.EvaluationCoverage)
			}
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("quality E2E was not queryable: view=%#v err=%v", view, queryErr)
		case <-ticker.C:
		}
	}
}
