package knowledge_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
)

func sessionFixture(t *testing.T) (*knowledge.Service, *knowledgetest.MemoryRepository, *documentWorkspaceTestBackend, knowledge.Principal, knowledge.SessionRecallRequest) {
	t.Helper()
	s, repo, principal, _, task := qualityFixture(t)
	backend := knowledge.GetBackend(s).(*documentWorkspaceTestBackend)
	repo.ClearQualityState()
	s.ConfigureQuality(knowledge.QualityRuntime{Task: func(context.Context, string, string) (knowledge.QualityTask, error) {
		return knowledge.QualityTask{}, errors.New("session must not query a Task")
	}})
	return s, repo, backend, principal, knowledge.SessionRecallRequest{WorkspaceID: "ws", ConversationID: "conversation", TurnID: "turn", KnowledgeBaseID: task.Hits[0].KnowledgeBaseID, Query: "quality", Limit: 8, ExecutionKind: "assistant_chat"}
}

func TestSessionRecallScopesSearchAndPersistsOnlyPublishedChunks(t *testing.T) {
	s, repo, backend, principal, req := sessionFixture(t)
	principal.WorkspaceIDs = append(principal.WorkspaceIDs, "other-ws")
	other := knowledge.KnowledgeBase{ID: "other-base", OrganizationID: "org", OwnerWorkspaceID: "other-ws", OwnerSubjectID: principal.SubjectID, Scope: knowledge.KnowledgeScopeSelf, Status: knowledge.KnowledgeBaseActive, DraftBackendKBID: "other-namespace"}
	if err := repo.CreateKnowledgeBase(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateDocument(t.Context(), knowledge.Document{ID: "other-doc", KnowledgeBaseID: other.ID, PublishedRevisionID: "other-revision"}); err != nil {
		t.Fatal(err)
	}
	repo.SetDocumentRevisionRaw(knowledge.DocumentRevision{ID: "other-revision", DocumentID: "other-doc", Status: "ready"})
	backend.searchHits = []knowledge.BackendSearchHit{
		{DocumentID: backend.publishedDocumentID, ChunkID: "stale", Metadata: map[string]any{"indexVersion": "old"}},
		{DocumentID: backend.publishedDocumentID, Score: .95, Metadata: map[string]any{"indexVersion": backend.publishedVersionID}},
		{DocumentID: backend.publishedDocumentID, ChunkID: "current", Score: .8, Metadata: map[string]any{"indexVersion": backend.publishedVersionID}},
	}
	req.KnowledgeBaseID = ""
	req.Limit = 1
	backend.searchedKBIDs = nil
	result, err := s.RecallSession(t.Context(), principal, req)
	if err != nil || result.Count != 1 || result.Hits[0].ChunkID != "current" || result.Hits[0].DocumentRevisionID != backend.publishedVersionID {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if len(backend.searchedKBIDs) != 1 || backend.searchedKBIDs[0] == other.DraftBackendKBID {
		t.Fatalf("searched outside current workspace: %v", backend.searchedKBIDs)
	}
	evidence, err := repo.GetRecallEvidence(t.Context(), result.EvidenceID)
	if err != nil || evidence.TaskID != "" || evidence.ConversationID != req.ConversationID || evidence.TurnID != req.TurnID || evidence.ExecutionKind != req.ExecutionKind || len(evidence.Hits) != 1 || len(evidence.AuthorizedKBs) != 1 {
		t.Fatalf("evidence=%+v err=%v", evidence, err)
	}
	event, err := repo.GetQualityEvent(t.Context(), "retrieval-"+result.EvidenceID)
	if err != nil || event.TaskID != "" || event.RunID != "" || event.WorkNodeID != "" || event.ConversationID != req.ConversationID || event.TurnID != req.TurnID || event.ExecutionKind != req.ExecutionKind {
		t.Fatalf("event=%+v err=%v", event, err)
	}
	second, err := s.RecallSession(t.Context(), principal, req)
	if err != nil || second.EvidenceID == result.EvidenceID {
		t.Fatalf("same turn must receive distinct evidence: %+v %v", second, err)
	}
	req.KnowledgeBaseID = other.ID
	if _, err = s.RecallSession(t.Context(), principal, req); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("other workspace accepted: %v", err)
	}
	events, _ := repo.ListQualityEvents(t.Context(), q.Query{WorkspaceID: "ws", From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Hour), Limit: 20})
	for _, event := range events {
		if event.ErrorCode == "forbidden" && len(event.KnowledgeBaseIDs) != 0 {
			t.Fatalf("unauthorized base recorded: %+v", event)
		}
	}
}

func TestSessionRecallAllowsPublicAndGrantedCrossWorkspaceBases(t *testing.T) {
	s, repo, backend, principal, req := sessionFixture(t)
	principal.WorkspaceIDs = append(principal.WorkspaceIDs, "remote-ws")
	principal.OrganizationIDs = append(principal.OrganizationIDs, "foreign-org")
	seedSessionBase(t, repo, "public", "org", knowledge.KnowledgeScopePublic)
	seedSessionBase(t, repo, "shared", "org", knowledge.KnowledgeScopeWorkspace)
	seedSessionBase(t, repo, "ungranted", "org", knowledge.KnowledgeScopeWorkspace)
	seedSessionBase(t, repo, "foreign", "foreign-org", knowledge.KnowledgeScopePublic)
	if err := repo.SaveGrant(t.Context(), knowledge.Grant{ID: "shared-grant", KnowledgeBaseID: "shared", GranteeType: knowledge.GranteeWorkspace, WorkspaceID: req.WorkspaceID}); err != nil {
		t.Fatal(err)
	}
	backend.searchHits = []knowledge.BackendSearchHit{{DocumentID: backend.publishedDocumentID, ChunkID: "current", Metadata: map[string]any{"indexVersion": backend.publishedVersionID}}}
	for _, id := range []string{"public", "shared", "ungranted", "foreign"} {
		backend.searchHits = append(backend.searchHits, knowledge.BackendSearchHit{DocumentID: id + "-doc", ChunkID: id + "-chunk", Metadata: map[string]any{"indexVersion": id + "-revision"}})
	}
	for _, id := range []string{"public", "shared"} {
		req.KnowledgeBaseID = id
		result, err := s.RecallSession(t.Context(), principal, req)
		if err != nil || result.Count != 1 || result.Hits[0].KnowledgeBaseID != id {
			t.Fatalf("selected base %s: result=%+v err=%v", id, result, err)
		}
		if _, err = s.ReportSessionUsage(t.Context(), principal, sessionUsage(req, result)); err != nil {
			t.Fatalf("report for %s: %v", id, err)
		}
		eval := knowledge.QualityEvaluationRequest{WorkspaceID: req.WorkspaceID, EvidenceID: result.EvidenceID, EvaluationID: "eval", DatasetVersion: "v1", RelevantDocumentIDs: []string{id + "-doc"}}
		if _, err = s.EvaluateQuality(t.Context(), principal, eval); err != nil {
			t.Fatalf("evaluation for %s: %v", id, err)
		}
	}
	for _, id := range []string{"ungranted", "foreign"} {
		req.KnowledgeBaseID = id
		if _, err := s.RecallSession(t.Context(), principal, req); !errors.Is(err, knowledge.ErrForbidden) {
			t.Fatalf("unauthorized base %s: %v", id, err)
		}
	}
	req.KnowledgeBaseID = ""
	result, err := s.RecallSession(t.Context(), principal, req)
	if err != nil || result.Count != 3 {
		t.Fatalf("cross-base result=%+v err=%v", result, err)
	}
	ids := map[string]bool{}
	for _, hit := range result.Hits {
		ids[hit.KnowledgeBaseID] = true
	}
	if !ids["public"] || !ids["shared"] || ids["ungranted"] || ids["foreign"] {
		t.Fatalf("cross-base scope=%v", ids)
	}
}

func seedSessionBase(t *testing.T, repo *knowledgetest.MemoryRepository, id, org string, scope knowledge.KnowledgeScope) {
	t.Helper()
	base := knowledge.KnowledgeBase{ID: id, OrganizationID: org, OwnerWorkspaceID: "remote-ws", OwnerSubjectID: "someone-else", Scope: scope, Status: knowledge.KnowledgeBaseActive, DraftBackendKBID: id + "-namespace"}
	if err := repo.CreateKnowledgeBase(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateDocument(t.Context(), knowledge.Document{ID: id + "-doc", KnowledgeBaseID: id, PublishedRevisionID: id + "-revision"}); err != nil {
		t.Fatal(err)
	}
	repo.SetDocumentRevisionRaw(knowledge.DocumentRevision{ID: id + "-revision", DocumentID: id + "-doc", Status: "ready"})
}

type failingSessionBackend struct {
	knowledge.Backend
	err error
}

func (b failingSessionBackend) Search(context.Context, knowledge.BackendTarget, string, string, int) ([]knowledge.BackendSearchHit, error) {
	return nil, b.err
}

func TestSessionRecallQualityCountsEmptyFailureAndNotReady(t *testing.T) {
	s, repo, backend, principal, req := sessionFixture(t)
	if _, err := s.RecallSession(t.Context(), principal, req); err != nil {
		t.Fatal(err)
	}
	backend.searchHits = []knowledge.BackendSearchHit{}
	if result, err := s.RecallSession(t.Context(), principal, req); err != nil || result.Count != 0 || result.Hits == nil {
		t.Fatalf("empty result=%+v err=%v", result, err)
	}
	knowledge.SetBackend(s, failingSessionBackend{Backend: backend, err: knowledge.ErrBackendUnavailable})
	if _, err := s.RecallSession(t.Context(), principal, req); !errors.Is(err, knowledge.ErrBackendUnavailable) {
		t.Fatalf("dependency failure=%v", err)
	}
	knowledge.SetBackend(s, backend)
	repo.MutateDocumentRevisionsRaw(func(revision knowledge.DocumentRevision) knowledge.DocumentRevision {
		revision.Status = "failed"
		return revision
	})
	if _, err := s.RecallSession(t.Context(), principal, req); !errors.Is(err, knowledge.ErrReleasePending) {
		t.Fatalf("no ready index=%v", err)
	}
	events, err := repo.ListQualityEvents(t.Context(), q.Query{WorkspaceID: "ws", From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Hour), Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	metrics := q.Summarize(events)
	if metrics.Queries != 4 || metrics.Failures != 2 || metrics.NoResults.Numerator != 1 || metrics.NoResults.Denominator != 2 || metrics.Recall.Value != nil || metrics.Precision.Value != nil {
		t.Fatalf("metrics=%+v", metrics)
	}
	seen := map[string]bool{}
	for _, event := range events {
		if event.Outcome != "failed" {
			continue
		}
		seen[event.ErrorCode] = true
		if len(event.KnowledgeBaseIDs) != 1 || event.KnowledgeBaseIDs[0] != req.KnowledgeBaseID {
			t.Fatalf("authorized failed lookup lost base: %+v", event)
		}
	}
	if !seen["retrieval_failed"] || !seen["index_not_ready"] {
		t.Fatalf("failure types=%v", seen)
	}
}

func sessionUsage(req knowledge.SessionRecallRequest, result knowledge.SessionRecallResult) knowledge.SessionQualityUsageRequest {
	hit := result.Hits[0]
	return knowledge.SessionQualityUsageRequest{WorkspaceID: req.WorkspaceID, ConversationID: req.ConversationID, TurnID: req.TurnID, QualityUsageRequest: knowledge.QualityUsageRequest{ReportID: "report", EvidenceID: result.EvidenceID, Helpfulness: "helpful", Uses: []q.Hit{{KnowledgeBaseID: hit.KnowledgeBaseID, DocumentID: hit.DocumentID, RevisionID: hit.DocumentRevisionID, ChunkID: hit.ChunkID, Usage: "cited"}}}}
}

func TestSessionUsageIdentityReferencesIdempotencyAndEvaluation(t *testing.T) {
	s, repo, _, principal, req := sessionFixture(t)
	result, err := s.RecallSession(t.Context(), principal, req)
	if err != nil {
		t.Fatal(err)
	}
	usage := sessionUsage(req, result)
	first, err := s.ReportSessionUsage(t.Context(), principal, usage)
	if err != nil || first.Duplicate || first.Status != "accepted" {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	again, err := s.ReportSessionUsage(t.Context(), principal, usage)
	if err != nil || !again.Duplicate {
		t.Fatalf("retry=%+v err=%v", again, err)
	}
	changed := usage
	changed.Helpfulness = "partial"
	if _, err = s.ReportSessionUsage(t.Context(), principal, changed); !errors.Is(err, knowledge.ErrConflict) {
		t.Fatalf("conflicting retry=%v", err)
	}
	for _, mutate := range []func(*knowledge.SessionQualityUsageRequest){
		func(v *knowledge.SessionQualityUsageRequest) { v.TurnID = "another-turn" },
		func(v *knowledge.SessionQualityUsageRequest) { v.ConversationID = "another-conversation" },
	} {
		other := usage
		mutate(&other)
		if _, err = s.ReportSessionUsage(t.Context(), principal, other); !errors.Is(err, knowledge.ErrForbidden) {
			t.Fatalf("different session accepted: %v", err)
		}
	}
	other := principal
	other.SubjectID = "another-user"
	if _, err = s.ReportSessionUsage(t.Context(), other, usage); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("different subject accepted: %v", err)
	}
	for _, mutate := range []func(*q.Hit){
		func(h *q.Hit) { h.ChunkID = "forged" },
		func(h *q.Hit) { h.RevisionID = "forged" },
		func(h *q.Hit) { h.Usage = "invented" },
	} {
		bad := usage
		bad.ReportID = "invalid"
		bad.Uses = append([]q.Hit(nil), usage.Uses...)
		mutate(&bad.Uses[0])
		if _, err = s.ReportSessionUsage(t.Context(), principal, bad); !errors.Is(err, knowledge.ErrInvalid) {
			t.Fatalf("forged usage accepted: %v", err)
		}
	}
	event, err := repo.GetQualityEvent(t.Context(), knowledge.QualityID("report-", result.EvidenceID, usage.ReportID))
	if err != nil || event.Source != "agent_self_report" || event.TaskID != "" || event.ConversationID != req.ConversationID {
		t.Fatalf("report=%+v err=%v", event, err)
	}
	correct := true
	eval := knowledge.QualityEvaluationRequest{WorkspaceID: req.WorkspaceID, EvidenceID: result.EvidenceID, EvaluationID: "eval", DatasetVersion: "v1", RelevantDocumentIDs: []string{result.Hits[0].DocumentID}, AnswerCorrect: &correct}
	if _, err = s.EvaluateQuality(t.Context(), principal, eval); err != nil {
		t.Fatal(err)
	}
	view, err := s.Quality(t.Context(), principal, q.Query{WorkspaceID: req.WorkspaceID})
	if err != nil || view.Metrics.Recall.Value == nil || *view.Metrics.Recall.Value != 1 || view.Metrics.AnswerAccuracy.Value == nil || *view.Metrics.AnswerAccuracy.Value != 1 {
		t.Fatalf("evaluation view=%+v err=%v", view.Metrics, err)
	}
}

func TestSessionUsageRechecksRevokedGrant(t *testing.T) {
	s, repo, _, owner, req := sessionFixture(t)
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org"}, WorkspaceIDs: []string{"viewer-ws"}, WorkspaceOrganizations: map[string]string{"viewer-ws": "org"}}
	grant := knowledge.Grant{ID: "viewer-grant", KnowledgeBaseID: req.KnowledgeBaseID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "viewer-ws", GrantedBy: owner.SubjectID, GrantedAt: time.Now()}
	if err := repo.SaveGrant(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	req.WorkspaceID = "viewer-ws"
	result, err := s.RecallSession(t.Context(), viewer, req)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.RevokeGrant(t.Context(), grant.ID, owner.SubjectID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReportSessionUsage(t.Context(), viewer, sessionUsage(req, result)); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("revoked grant accepted: %v", err)
	}
}

func TestSessionIndependentEvidenceScopesReportsAndEvaluations(t *testing.T) {
	s, _, _, principal, req := sessionFixture(t)
	now := time.Now().UTC()
	knowledge.SetNow(s, func() time.Time { now = now.Add(time.Second); return now })
	first, err := s.RecallSession(t.Context(), principal, req)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.RecallSession(t.Context(), principal, req)
	if err != nil {
		t.Fatal(err)
	}
	for _, result := range []knowledge.SessionRecallResult{first, second} {
		if receipt, reportErr := s.ReportSessionUsage(t.Context(), principal, sessionUsage(req, result)); reportErr != nil || receipt.Duplicate {
			t.Fatalf("same report ID on independent evidence: %+v %v", receipt, reportErr)
		}
		correct := true
		eval := knowledge.QualityEvaluationRequest{WorkspaceID: req.WorkspaceID, EvidenceID: result.EvidenceID, EvaluationID: "shared-id", DatasetVersion: "v1", RelevantDocumentIDs: []string{result.Hits[0].DocumentID}, AnswerCorrect: &correct}
		if receipt, evalErr := s.EvaluateQuality(t.Context(), principal, eval); evalErr != nil || receipt.Duplicate {
			t.Fatalf("same evaluation ID on independent evidence: %+v %v", receipt, evalErr)
		}
	}
	incorrect := false
	review := knowledge.QualityEvaluationRequest{WorkspaceID: req.WorkspaceID, EvidenceID: first.EvidenceID, EvaluationID: "review", DatasetVersion: "v1", RelevantDocumentIDs: []string{first.Hits[0].DocumentID}, AnswerCorrect: &incorrect}
	if _, err = s.EvaluateQuality(t.Context(), principal, review); err != nil {
		t.Fatal(err)
	}
	view, err := s.Quality(t.Context(), principal, q.Query{WorkspaceID: req.WorkspaceID, From: now.Add(-time.Hour), To: now.Add(time.Hour)})
	if err != nil || view.Metrics.ReportCoverage.Numerator != 2 || view.Metrics.AnswerAccuracy.Numerator != 1 || view.Metrics.AnswerAccuracy.Denominator != 2 {
		t.Fatalf("re-evaluation should replace its own evidence: %+v err=%v", view.Metrics, err)
	}
}

func TestSessionRecallKeepsEvidenceWhenQualityDisabled(t *testing.T) {
	s, repo, _, principal, req := sessionFixture(t)
	policy, err := s.QualityPolicy(t.Context(), principal, req.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	policy.Enabled = false
	if _, err = s.SaveQualityPolicy(t.Context(), principal, policy, 0); err != nil {
		t.Fatal(err)
	}
	result, err := s.RecallSession(t.Context(), principal, req)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := repo.GetRecallEvidence(t.Context(), result.EvidenceID)
	if err != nil || evidence.ConversationID != req.ConversationID || evidence.TurnID != req.TurnID {
		t.Fatalf("disabled policy lost evidence: %+v %v", evidence, err)
	}
	if _, err = repo.GetQualityEvent(t.Context(), "retrieval-"+result.EvidenceID); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("disabled event persisted: %v", err)
	}
	if receipt, reportErr := s.ReportSessionUsage(t.Context(), principal, sessionUsage(req, result)); reportErr != nil || receipt.Status != "disabled" {
		t.Fatalf("disabled report=%+v err=%v", receipt, reportErr)
	}
}

type failingSessionQualityRepository struct {
	knowledge.Repository
	knowledge.QualityRepository
	err error
}

func (r failingSessionQualityRepository) SaveQualityEvent(context.Context, q.Event) (bool, error) {
	return false, r.err
}

func TestSessionRecallDoesNotHideFailureEventPersistenceError(t *testing.T) {
	s, repo, backend, principal, req := sessionFixture(t)
	retrievalErr := errors.New("search unavailable")
	persistErr := errors.New("event store unavailable")
	knowledge.SetBackend(s, failingSessionBackend{Backend: backend, err: retrievalErr})
	knowledge.SetRepository(s, failingSessionQualityRepository{Repository: repo, QualityRepository: repo, err: persistErr})
	_, err := s.RecallSession(t.Context(), principal, req)
	if !errors.Is(err, retrievalErr) || !errors.Is(err, persistErr) {
		t.Fatalf("both failures must reach caller: %v", err)
	}
}

type failingRevisionRepository struct {
	knowledge.Repository
	knowledge.QualityRepository
	err error
}

func (r failingRevisionRepository) GetDocumentRevision(context.Context, string) (knowledge.DocumentRevision, error) {
	return knowledge.DocumentRevision{}, r.err
}

func (r failingRevisionRepository) ListPublishedDocumentRevisions(context.Context, string) (map[string]knowledge.DocumentRevision, error) {
	return nil, r.err
}

func TestSessionRecallVersionReadFailureIsNotEmptySuccess(t *testing.T) {
	s, repo, _, principal, req := sessionFixture(t)
	revisionErr := errors.New("revision read unavailable")
	knowledge.SetRepository(s, failingRevisionRepository{Repository: repo, QualityRepository: repo, err: revisionErr})
	if _, err := s.RecallSession(t.Context(), principal, req); !errors.Is(err, revisionErr) {
		t.Fatalf("revision read error was hidden: %v", err)
	}
	events, err := repo.ListQualityEvents(t.Context(), q.Query{WorkspaceID: req.WorkspaceID, From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Hour), Limit: 10})
	if err != nil || len(events) != 1 || events[0].Name != "retrieval.failed" || len(events[0].KnowledgeBaseIDs) != 1 || events[0].KnowledgeBaseIDs[0] != req.KnowledgeBaseID {
		t.Fatalf("failure event=%+v err=%v", events, err)
	}
}

func TestSessionEmptyHumanEvaluationCountsCoverageWithoutQualityScores(t *testing.T) {
	s, _, backend, principal, req := sessionFixture(t)
	backend.searchHits = []knowledge.BackendSearchHit{}
	result, err := s.RecallSession(t.Context(), principal, req)
	if err != nil {
		t.Fatal(err)
	}
	eval := knowledge.QualityEvaluationRequest{WorkspaceID: req.WorkspaceID, EvidenceID: result.EvidenceID, EvaluationID: "empty", DatasetVersion: "v1", RelevantDocumentIDs: []string{}}
	if _, err = s.EvaluateQuality(t.Context(), principal, eval); err != nil {
		t.Fatal(err)
	}
	view, err := s.Quality(t.Context(), principal, q.Query{WorkspaceID: req.WorkspaceID})
	if err != nil {
		t.Fatal(err)
	}
	for _, ratio := range []q.Ratio{view.Metrics.Recall, view.Metrics.Precision, view.Metrics.AnswerAccuracy} {
		if ratio.Value != nil {
			t.Fatalf("zero denominator was treated as a score: %+v", ratio)
		}
	}
	coverage := view.Metrics.EvaluationCoverage
	if coverage.Numerator != 1 || coverage.Denominator != 1 || coverage.Value == nil || *coverage.Value != 1 {
		t.Fatalf("zero denominators were treated as scores: %+v err=%v", view.Metrics, err)
	}
}

// 首个保存的索引已在远端完成时，会话召回本身负责观察并提升，无需先打开文档。
func TestSessionRecallPromotesFirstReadyIndex(t *testing.T) {
	s, repo, backend, principal, req := sessionFixture(t)
	oldID := backend.publishedDocumentID
	old, _ := repo.GetDocumentRaw(oldID)
	now := time.Now().UTC()
	old.ArchivedAt = &now
	repo.SetDocumentRaw(old)
	backend.publishedStatus, backend.observedStatus = "queued", "queued"
	saved, err := s.SaveDocument(t.Context(), principal, knowledge.SaveDocumentInput{KnowledgeBaseID: req.KnowledgeBaseID, Path: "first.md", Title: "first", Content: "first body"})
	if err != nil || saved.IndexStatus != "pending" {
		t.Fatalf("save=%+v err=%v", saved, err)
	}
	backend.observedStatus = "ready"
	result, err := s.RecallSession(t.Context(), principal, req)
	if err != nil || len(result.Hits) != 1 || result.Hits[0].DocumentRevisionID != saved.CurrentRevisionID {
		t.Fatalf("recall=%+v err=%v", result, err)
	}
	evidence, err := repo.GetRecallEvidence(t.Context(), result.EvidenceID)
	if err != nil || len(evidence.IndexVersions) != 1 || evidence.IndexVersions[0] != saved.CurrentRevisionID {
		t.Fatalf("evidence=%+v err=%v", evidence, err)
	}
}

// A 已 ready、B 在远端完成时，先提升 B 再冻结证据，命中和 IndexVersions 必须一致。
func TestSessionRecallFreezesPromotedVersionInEvidence(t *testing.T) {
	s, repo, backend, principal, req := sessionFixture(t)
	doc, err := repo.GetDocument(t.Context(), backend.publishedDocumentID)
	if err != nil {
		t.Fatal(err)
	}
	oldID := doc.PublishedRevisionID
	backend.publishedStatus, backend.observedStatus = "indexing", "indexing"
	saved, err := s.SaveDocument(t.Context(), principal, knowledge.SaveDocumentInput{KnowledgeBaseID: req.KnowledgeBaseID, DocumentID: doc.ID, Title: "second", Content: "second body", ExpectedRevision: doc.DraftRevision})
	if err != nil || saved.CurrentRevisionID == oldID {
		t.Fatalf("save=%+v err=%v", saved, err)
	}
	backend.observedStatus = "ready"
	result, err := s.RecallSession(t.Context(), principal, req)
	if err != nil || len(result.Hits) != 1 || result.Hits[0].DocumentRevisionID != saved.CurrentRevisionID {
		t.Fatalf("recall=%+v err=%v", result, err)
	}
	evidence, err := repo.GetRecallEvidence(t.Context(), result.EvidenceID)
	if err != nil || len(evidence.IndexVersions) != 1 || evidence.IndexVersions[0] != saved.CurrentRevisionID || len(evidence.Hits) != 1 || evidence.Hits[0].IndexVersion != saved.CurrentRevisionID {
		t.Fatalf("evidence=%+v err=%v", evidence, err)
	}
}

type sessionFreezeBarrierRepository struct {
	once sync.Once
	*knowledgetest.MemoryRepository
	frozen chan struct{}
	resume chan struct{}
}

func (r *sessionFreezeBarrierRepository) ListPublishedDocumentRevisions(ctx context.Context, baseID string) (map[string]knowledge.DocumentRevision, error) {
	revisions, err := r.MemoryRepository.ListPublishedDocumentRevisions(ctx, baseID)
	r.once.Do(func() {
		close(r.frozen)
		<-r.resume
	})
	return revisions, err
}

// 快照冻结后另一次保存提升了 B，不能将 B 的命中写入只含 A 的证据。
func TestSessionRecallConcurrentPromotionDoesNotMixEvidence(t *testing.T) {
	s, repo, backend, principal, req := sessionFixture(t)
	oldID := backend.publishedVersionID
	doc, err := repo.GetDocument(t.Context(), backend.publishedDocumentID)
	if err != nil {
		t.Fatal(err)
	}
	barrier := &sessionFreezeBarrierRepository{MemoryRepository: repo, frozen: make(chan struct{}), resume: make(chan struct{})}
	knowledge.SetRepository(s, barrier)
	type response struct {
		result knowledge.SessionRecallResult
		err    error
	}
	done := make(chan response, 1)
	go func() {
		result, recallErr := s.RecallSession(t.Context(), principal, req)
		done <- response{result, recallErr}
	}()
	<-barrier.frozen
	saved, saveErr := s.SaveDocument(t.Context(), principal, knowledge.SaveDocumentInput{KnowledgeBaseID: req.KnowledgeBaseID, DocumentID: doc.ID, Title: "new", Content: "new body", ExpectedRevision: doc.DraftRevision})
	close(barrier.resume)
	result := <-done
	if saveErr != nil || saved.CurrentRevisionID == oldID {
		t.Fatalf("save=%+v err=%v", saved, saveErr)
	}
	if result.err != nil || len(result.result.Hits) != 0 {
		t.Fatalf("recall=%+v err=%v", result.result, result.err)
	}
	evidence, err := repo.GetRecallEvidence(t.Context(), result.result.EvidenceID)
	if err != nil || len(evidence.IndexVersions) != 1 || evidence.IndexVersions[0] != oldID || len(evidence.Hits) != 0 {
		t.Fatalf("evidence=%+v err=%v", evidence, err)
	}
}
