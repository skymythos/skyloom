package knowledge_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
)

func qualityFixture(t *testing.T) (*knowledge.Service, *knowledgetest.MemoryRepository, knowledge.Principal, knowledge.TaskDelegation, knowledge.TaskRecallResult) {
	t.Helper()
	repo := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	backend.draftID = "quality-draft"
	service, err := knowledge.New(knowledge.Config{Repository: repo, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org"}, WorkspaceIDs: []string{"ws"}, WorkspaceAdminIDs: []string{"ws"}, WorkspaceOrganizations: map[string]string{"ws": "org"}}
	admin := owner
	admin.SystemAdmin = true
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), admin, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org", BaseURL: "https://knowledge.invalid", APIKey: "fixture"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "ws", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Quality"})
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
	service.ConfigureQuality(knowledge.QualityRuntime{Task: func(_ context.Context, workspace, task string) (knowledge.QualityTask, error) {
		if workspace != "ws" || task != "task" {
			return knowledge.QualityTask{}, knowledge.ErrNotFound
		}
		return knowledge.QualityTask{RunID: "run", FlowID: "flow", FlowVersion: "1", OwnerID: "owner", WorkNodes: []string{"node"}}, nil
	}})
	claims := knowledge.TaskDelegation{TaskID: "task", SubjectID: "owner", OrganizationID: "org", WorkspaceID: "ws", PolicyID: "policy", ExpiresAt: time.Now().Add(time.Hour).Unix()}
	result, err := knowledge.RecallTaskForTest(knowledge.QualityContext(t.Context(), "node", 1), service, claims, "quality", 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Hits) == 0 {
		t.Fatal("fixture recall needs real hit")
	}
	return service, repo, owner, claims, result
}
func usageFor(result knowledge.TaskRecallResult) knowledge.QualityUsageRequest {
	h := result.Hits[0]
	return knowledge.QualityUsageRequest{ReportID: "report", EvidenceID: result.EvidenceID, WorkNodeID: "node", Attempt: 1, Skill: "knowledge-recall@1.1.0", Helpfulness: "partial", Uses: []q.Hit{{KnowledgeBaseID: h.KnowledgeBaseID, DocumentID: h.PageID, RevisionID: h.IndexVersion, ChunkID: h.ChunkID, Usage: "cited"}}, IssueCodes: []string{"missing_detail"}}
}

func TestQualityUsageIdempotencyAndEvidenceValidation(t *testing.T) {
	s, r, _, c, result := qualityFixture(t)
	v := usageFor(result)
	first, err := knowledge.ReportQualityForTest(t.Context(), s, c, v)
	if err != nil || first.Duplicate || first.Status != "accepted" {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	second, err := knowledge.ReportQualityForTest(t.Context(), s, c, v)
	if err != nil || !second.Duplicate {
		t.Fatalf("retry=%+v err=%v", second, err)
	}
	changed := v
	changed.Helpfulness = "helpful"
	if _, err = knowledge.ReportQualityForTest(t.Context(), s, c, changed); !errors.Is(err, knowledge.ErrConflict) {
		t.Fatalf("changed duplicate: %v", err)
	}
	bad := v
	bad.ReportID = "bad"
	bad.Uses = append([]q.Hit(nil), v.Uses...)
	bad.Uses[0].RevisionID = "forged"
	if _, err = knowledge.ReportQualityForTest(t.Context(), s, c, bad); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("forged version: %v", err)
	}
	other := c
	other.SubjectID = "other"
	if _, err = knowledge.ReportQualityForTest(t.Context(), s, other, v); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("other actor: %v", err)
	}
	event, err := r.GetQualityEvent(t.Context(), knowledge.QualityID("report-", "task", "report"))
	if err != nil || event.Source != "agent_self_report" || event.WorkNodeID != "node" || event.FlowID != "flow" {
		t.Fatalf("event=%+v err=%v", event, err)
	}
}
func TestQualityPolicyCASDisableAndUnknownPhase(t *testing.T) {
	s, r, p, c, result := qualityFixture(t)
	policy, err := s.QualityPolicy(t.Context(), p, "ws")
	if err != nil {
		t.Fatal(err)
	}
	policy.Enabled = false
	saved, err := s.SaveQualityPolicy(t.Context(), p, policy, 0)
	if err != nil || saved.Revision != 1 {
		t.Fatalf("save=%+v %v", saved, err)
	}
	if _, err = s.SaveQualityPolicy(t.Context(), p, policy, 0); !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatal(err)
	}
	receipt, err := knowledge.ReportQualityForTest(t.Context(), s, c, usageFor(result))
	if err != nil || receipt.Status != "disabled" {
		t.Fatalf("disabled=%+v %v", receipt, err)
	}
	if _, err = r.GetQualityEvent(t.Context(), knowledge.QualityID("report-", "task", "report")); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatal("disabled report persisted")
	}
	policy.Hooks = append(policy.Hooks, knowledge.QualityHook{"invented", true})
	if _, err = s.SaveQualityPolicy(t.Context(), p, policy, 1); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatal("unsupported phase accepted")
	}
	p.WorkspaceAdminIDs = nil
	if _, err = s.SaveQualityPolicy(t.Context(), p, saved, 1); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatal("non-admin saved policy")
	}
}

type qualitySinkFixture struct {
	fail   bool
	events []q.Event
}

func (s *qualitySinkFixture) Record(_ context.Context, e q.Event) error {
	if s.fail {
		return errors.New("offline")
	}
	s.events = append(s.events, e)
	return nil
}
func TestQualityOutboxRetryAndAsyncRules(t *testing.T) {
	s, r, _, c, result := qualityFixture(t)
	_, err := knowledge.ReportQualityForTest(t.Context(), s, c, usageFor(result))
	if err != nil {
		t.Fatal(err)
	}
	sink := &qualitySinkFixture{fail: true}
	s.ConfigureQuality(knowledge.QualityRuntime{Sink: sink})
	if err = s.FlushQuality(t.Context()); err == nil {
		t.Fatal("offline must remain pending")
	}
	pending, _ := r.PendingQualityEvents(t.Context(), 100)
	if len(pending) < 2 {
		t.Fatal("offline events lost")
	}
	sink.fail = false
	for i := 0; i < 2; i++ {
		if err = s.FlushQuality(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	pending, _ = r.PendingQualityEvents(t.Context(), 100)
	if len(pending) != 0 {
		t.Fatalf("still pending: %v", pending)
	}
	found := false
	for _, e := range sink.events {
		if e.Name == "analysis.completed" && knowledge.HasString(e.IssueCodes, "missing_detail") {
			found = true
		}
	}
	if !found {
		t.Fatal("rule analysis missing")
	}
}
func TestQualityQueryAndEvaluationSeparateFromSelfReport(t *testing.T) {
	s, _, p, c, result := qualityFixture(t)
	if _, err := knowledge.ReportQualityForTest(t.Context(), s, c, usageFor(result)); err != nil {
		t.Fatal(err)
	}
	query := q.Query{WorkspaceID: "ws", TaskID: "task"}
	view, err := s.Quality(t.Context(), p, query)
	if err != nil {
		t.Fatal(err)
	}
	if view.Source != "control_plane" || view.Availability != "partial" || view.Metrics.AnswerAccuracy.Value != nil {
		t.Fatalf("view=%+v", view)
	}
	correct := true
	v := knowledge.QualityEvaluationRequest{WorkspaceID: "ws", EvidenceID: result.EvidenceID, EvaluationID: "eval", DatasetVersion: "set-v1", RelevantDocumentIDs: []string{result.Hits[0].PageID}, AnswerCorrect: &correct}
	missingGroundTruth := v
	missingGroundTruth.RelevantDocumentIDs = nil
	if _, err = s.EvaluateQuality(t.Context(), p, missingGroundTruth); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("missing ground truth must not become a zero score: %v", err)
	}
	if _, err = s.EvaluateQuality(t.Context(), p, v); err != nil {
		t.Fatal(err)
	}
	view, err = s.Quality(t.Context(), p, query)
	if err != nil || view.Metrics.Recall.Value == nil || *view.Metrics.Recall.Value != 1 || view.Metrics.AnswerAccuracy.Value == nil || *view.Metrics.AnswerAccuracy.Value != 1 {
		t.Fatalf("metrics=%+v err=%v", view.Metrics, err)
	}
	for _, e := range view.Events {
		if e.Evaluation != nil && e.Evaluation.K != 8 {
			t.Fatalf("request K was not retained: %+v", e.Evaluation)
		}
	}
	outsider := p
	outsider.SubjectID = "different"
	outsider.WorkspaceAdminIDs = nil
	other, err := s.Quality(t.Context(), outsider, query)
	if err != nil || len(other.Events) != 0 {
		t.Fatalf("private execution leaked: %+v %v", other, err)
	}
}
func TestQualityReportHTTPStrictAndTokenScope(t *testing.T) {
	s, _, _, c, result := qualityFixture(t)
	signer, _ := knowledge.NewTaskAccessSigner([]byte(strings.Repeat("k", 32)))
	token, _ := knowledge.SignTaskAccess(signer, c)
	h, _ := knowledge.NewTaskQualityReportHandler(signer, s)
	payload, _ := json.Marshal(usageFor(result))
	send := func(body, auth string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/internal/knowledge/report", strings.NewReader(body))
		r.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := send(string(payload), "Bearer "+token); w.Code != http.StatusAccepted {
		t.Fatalf("valid status=%d %s", w.Code, w.Body.String())
	}
	if w := send(string(payload)+" {}", "Bearer "+token); w.Code != 400 {
		t.Fatal("trailing JSON accepted")
	}
	if w := send(string(payload), "Bearer fake"); w.Code != 401 {
		t.Fatal("invalid token accepted")
	}
}

func TestQualityFrozenPolicyAndImmediateDisable(t *testing.T) {
	s, _, p, c, result := qualityFixture(t)
	policy, _ := s.QualityPolicy(t.Context(), p, "ws")
	c.QualityPolicy = &policy
	changed := policy
	changed.Hooks = append([]knowledge.QualityHook(nil), policy.Hooks...)
	for i := range changed.Hooks {
		if changed.Hooks[i].Phase == "skill.complete" {
			changed.Hooks[i].Enabled = false
		}
	}
	saved, err := s.SaveQualityPolicy(t.Context(), p, changed, 0)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := knowledge.ReportQualityForTest(t.Context(), s, c, usageFor(result))
	if err != nil || receipt.Status != "accepted" {
		t.Fatalf("frozen rule changed: %+v %v", receipt, err)
	}
	saved.Enabled = false
	if _, err = s.SaveQualityPolicy(t.Context(), p, saved, saved.Revision); err != nil {
		t.Fatal(err)
	}
	v := usageFor(result)
	v.ReportID = "after-disable"
	receipt, err = knowledge.ReportQualityForTest(t.Context(), s, c, v)
	if err != nil || receipt.Status != "disabled" {
		t.Fatalf("disable did not override frozen: %+v %v", receipt, err)
	}
}
func TestQualityWorkNodeHookFindsMissingReport(t *testing.T) {
	s, r, _, c, result := qualityFixture(t)
	receipt, err := knowledge.ReportQualityHookForTest(t.Context(), s, c, knowledge.QualityHookRequest{EventID: "hook", WorkNodeID: "node", Attempt: 1, Phase: "worknode.complete", Outcome: "succeeded"})
	if err != nil || receipt.EventID != "hook" {
		t.Fatalf("hook: %+v %v", receipt, err)
	}
	missing, err := r.GetQualityEvent(t.Context(), "missing-"+result.EvidenceID)
	if err != nil || missing.Name != "report.missing" || missing.Source != "rule" {
		t.Fatalf("missing report: %+v %v", missing, err)
	}
	if _, err = knowledge.ReportQualityForTest(t.Context(), s, c, usageFor(result)); err != nil {
		t.Fatal(err)
	}
}

func TestQualityNoReadyIndexIsNotZeroHitSuccess(t *testing.T) {
	s, r, p, c, _ := qualityFixture(t)
	r.MutateDocumentRevisionsRaw(func(revision knowledge.DocumentRevision) knowledge.DocumentRevision {
		revision.Status = "failed"
		return revision
	})
	before, _ := s.Quality(t.Context(), p, q.Query{WorkspaceID: "ws", TaskID: "task"})
	result, err := knowledge.RecallTaskForTest(t.Context(), s, c, "quality", 8)
	if err != nil || len(result.Hits) != 0 {
		t.Fatalf("legacy response changed: %+v %v", result, err)
	}
	event, err := r.GetQualityEvent(t.Context(), "retrieval-"+result.EvidenceID)
	if err != nil || event.ErrorCode != "index_not_ready" || event.Name != "retrieval.failed" {
		t.Fatalf("event=%+v %v", event, err)
	}
	after, _ := s.Quality(t.Context(), p, q.Query{WorkspaceID: "ws", TaskID: "task"})
	if after.Metrics.NoResults.Denominator != before.Metrics.NoResults.Denominator {
		t.Fatal("unready index polluted no-result denominator")
	}
}
