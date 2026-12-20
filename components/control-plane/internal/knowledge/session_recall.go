package knowledge

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

// SessionRecallRequest 的会话、轮次、工作区与执行类型由受信调用方提供。
// Limit 为零时使用 8；查询只覆盖当前工作区和组织中有权读取的知识。
type SessionRecallRequest struct {
	WorkspaceID, ConversationID, TurnID, KnowledgeBaseID, Query string
	Limit                                                       int
	ExecutionKind                                               string
}

// SessionRecallResult 返回本次检索的独立证据及已发布版本的命中。
type SessionRecallResult struct {
	EvidenceID string      `json:"evidenceId"`
	Hits       []SearchHit `json:"hits"`
	Count      int         `json:"count"`
}

// SessionQualityUsageRequest 将使用反馈绑定到受信会话和轮次。
type SessionQualityUsageRequest struct {
	WorkspaceID, ConversationID, TurnID string
	QualityUsageRequest
}

type sessionSearchScopeKey struct{}
type sessionSearchVersionsKey struct{}

// RecallSession 执行当前会话的实时授权检索并保存证据及质量事件。
// 例如有效的已发布版本无匹配返回空命中；已授权库无 Ready 索引返回
// ErrReleasePending 和 index_not_ready 事件。持久化失败会返回错误。
func (s *Service) RecallSession(ctx context.Context, principal Principal, req SessionRecallRequest) (result SessionRecallResult, resultErr error) {
	req.WorkspaceID, req.ConversationID, req.TurnID = strings.TrimSpace(req.WorkspaceID), strings.TrimSpace(req.ConversationID), strings.TrimSpace(req.TurnID)
	req.KnowledgeBaseID, req.Query = strings.TrimSpace(req.KnowledgeBaseID), strings.TrimSpace(req.Query)
	if req.Limit == 0 {
		req.Limit = 8
	}
	claims, scoped, err := s.sessionClaims(ctx, principal, req.WorkspaceID, req.ConversationID, req.TurnID)
	if err != nil {
		return result, err
	}
	claims.ExecutionKind = req.ExecutionKind
	ctx, span := otel.Tracer("fusion/knowledge").Start(ctx, "knowledge.retrieval")
	defer span.End()
	span.SetAttributes(attribute.String("fusion.workspace.id", claims.WorkspaceID), attribute.String("fusion.conversation.id", claims.ConversationID), attribute.String("fusion.turn.id", claims.TurnID), attribute.String("fusion.execution.kind", claims.ExecutionKind))
	started := time.Now()
	event, err := s.qualityEvent(ctx, claims, "retrieval.completed")
	if err != nil {
		return result, err
	}
	defer func() {
		if resultErr == nil {
			return
		}
		span.SetStatus(codes.Error, "knowledge retrieval failed")
		resultErr = s.recordSessionFailure(ctx, event, started, resultErr)
	}()
	result, resultErr = s.executeSessionRecall(ctx, scoped, claims, req, &event, started)
	if resultErr == nil {
		span.SetAttributes(attribute.String("fusion.knowledge.evidence_id", result.EvidenceID), attribute.Int("fusion.knowledge.hit_count", result.Count))
	}
	return result, resultErr
}

func (s *Service) recordSessionFailure(ctx context.Context, event q.Event, started time.Time, retrievalErr error) error {
	event.Name, event.Outcome, event.Phase = "retrieval.failed", "failed", "retrieval.error"
	event.DurationMS, event.ErrorCode = time.Since(started).Milliseconds(), sessionRecallErrorCode(retrievalErr)
	if _, err := s.recordQuality(context.WithoutCancel(ctx), event, event.Phase); err != nil {
		return errors.Join(retrievalErr, fmt.Errorf("persist retrieval failure event: %w", err))
	}
	return retrievalErr
}

func (s *Service) executeSessionRecall(ctx context.Context, scoped Principal, claims taskAccessClaims, req SessionRecallRequest, event *q.Event, started time.Time) (SessionRecallResult, error) {
	if !validSessionRecallRequest(req) {
		return SessionRecallResult{}, ErrInvalid
	}
	bases, err := s.sessionAuthorizedBases(ctx, scoped, claims, req.KnowledgeBaseID)
	if err != nil {
		return SessionRecallResult{}, err
	}
	for _, base := range bases {
		event.KnowledgeBaseIDs = append(event.KnowledgeBaseIDs, base.ID)
	}
	if len(bases) == 0 {
		return SessionRecallResult{}, ErrForbidden
	}
	ready, versions, err := s.sessionReadyBases(ctx, bases)
	if err != nil {
		return SessionRecallResult{}, err
	}
	if len(ready) == 0 {
		return SessionRecallResult{}, ErrReleasePending
	}
	hits, err := s.searchSession(ctx, scoped, req, ready, versions)
	if err != nil {
		return SessionRecallResult{}, err
	}
	for _, base := range bases {
		if _, err = s.sessionAuthorizedBase(ctx, scoped, claims.WorkspaceID, claims.OrganizationID, base.ID); err != nil {
			event.KnowledgeBaseIDs = []string{}
			return SessionRecallResult{}, err
		}
	}
	return s.saveSessionRecall(ctx, claims, req, *event, versions, hits, started)
}

func validSessionRecallRequest(req SessionRecallRequest) bool {
	return req.Query != "" && len(req.Query) <= 4000 && req.Limit >= 1 && req.Limit <= 20 && hasString([]string{"assistant_chat", "agent_session"}, req.ExecutionKind)
}

func sessionRecallErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrReleasePending):
		return "index_not_ready"
	case errors.Is(err, ErrForbidden):
		return "forbidden"
	case errors.Is(err, ErrInvalid):
		return "invalid_request"
	default:
		return "retrieval_failed"
	}
}

func (s *Service) sessionClaims(ctx context.Context, p Principal, workspace, conversation, turn string) (taskAccessClaims, Principal, error) {
	org := strings.TrimSpace(p.OrganizationForWorkspace(workspace))
	if !validSessionIdentity(p, workspace, conversation, turn, org) {
		return taskAccessClaims{}, Principal{}, ErrForbidden
	}
	if s.workspaceOrganization != nil {
		actual, err := s.workspaceOrganization(ctx, workspace)
		if err != nil {
			return taskAccessClaims{}, Principal{}, err
		}
		if actual != org {
			return taskAccessClaims{}, Principal{}, ErrForbidden
		}
	}
	c := taskAccessClaims{SubjectID: p.SubjectID, OrganizationID: org, WorkspaceID: workspace, ConversationID: conversation, TurnID: turn}
	return c, claimsPrincipal(c), nil
}

func validSessionIdentity(p Principal, workspace, conversation, turn, organization string) bool {
	return strings.TrimSpace(p.SubjectID) != "" && workspace != "" && conversation != "" && turn != "" && organization != "" && p.CanAccessWorkspace(workspace) && p.CanAccessOrganization(organization)
}

func (s *Service) sessionAuthorizedBases(ctx context.Context, p Principal, c taskAccessClaims, id string) ([]KnowledgeBase, error) {
	if id != "" {
		base, err := s.sessionAuthorizedBase(ctx, p, c.WorkspaceID, c.OrganizationID, id)
		if err != nil {
			return nil, err
		}
		return []KnowledgeBase{base}, nil
	}
	all, err := s.repository.ListKnowledgeBases(ctx)
	if err != nil {
		return nil, err
	}
	bases := make([]KnowledgeBase, 0, len(all))
	for _, base := range all {
		allowed, err := s.sessionCanReadBase(ctx, p, c.WorkspaceID, c.OrganizationID, base)
		if err != nil {
			return nil, err
		}
		if allowed {
			bases = append(bases, base)
		}
	}
	if len(bases) > maxTaskKnowledgeBases {
		return nil, ErrConflict
	}
	sort.Slice(bases, func(i, j int) bool { return bases[i].ID < bases[j].ID })
	return bases, nil
}

func (s *Service) sessionAuthorizedBase(ctx context.Context, p Principal, workspace, organization, id string) (KnowledgeBase, error) {
	base, err := s.repository.GetKnowledgeBase(ctx, id)
	if err != nil {
		return KnowledgeBase{}, err
	}
	allowed, err := s.sessionCanReadBase(ctx, p, workspace, organization, base)
	if err != nil {
		return KnowledgeBase{}, err
	}
	if !allowed {
		return KnowledgeBase{}, ErrForbidden
	}
	return base, nil
}

func (s *Service) sessionCanReadBase(ctx context.Context, p Principal, workspace, organization string, base KnowledgeBase) (bool, error) {
	if base.Status != KnowledgeBaseActive || base.OrganizationID != organization {
		return false, nil
	}
	allowed, err := s.canRead(ctx, p, base)
	if err != nil || !allowed {
		return false, err
	}
	// canRead 允许本人读取其他工作区的个人库；会话只继承当前工作区的
	// 归属及显式授权，同时保留同组织公开库。
	if base.OwnerWorkspaceID == workspace || base.Scope == KnowledgeScopePublic {
		return true, nil
	}
	return s.hasWorkspaceGrant(ctx, base.ID, workspace)
}

func (s *Service) sessionReadyBases(ctx context.Context, bases []KnowledgeBase) (map[string]bool, []string, error) {
	ready, versions := map[string]bool{}, []string{}
	for _, base := range bases {
		documents, err := s.repository.ListWorkspaceDocuments(ctx, base.ID)
		if err != nil {
			return nil, nil, err
		}
		for _, document := range documents {
			_ = s.refreshPendingDocumentRevision(ctx, base, &document)
		}
		revisions, err := s.repository.ListPublishedDocumentRevisions(ctx, base.ID)
		if err != nil {
			return nil, nil, err
		}
		for _, revision := range revisions {
			if revision.Status == "ready" {
				ready[base.ID] = true
				versions = append(versions, revision.ID)
			}
		}
	}
	sort.Strings(versions)
	return ready, versions, nil
}

func (s *Service) searchSession(ctx context.Context, p Principal, req SessionRecallRequest, ready map[string]bool, versions []string) ([]SearchHit, error) {
	var hits []SearchHit
	var err error
	ctx = context.WithValue(ctx, sessionSearchScopeKey{}, ready)
	frozen := make(map[string]bool, len(versions))
	for _, version := range versions {
		frozen[version] = true
	}
	ctx = context.WithValue(ctx, sessionSearchVersionsKey{}, frozen)
	if req.KnowledgeBaseID != "" {
		hits, err = s.SearchInBase(ctx, p, req.KnowledgeBaseID, req.Query, req.Limit)
	} else {
		hits, err = s.Search(ctx, p, req.Query, req.Limit)
	}
	if err != nil {
		return nil, err
	}
	verified := make([]SearchHit, 0, len(hits))
	for _, hit := range hits {
		if ready[hit.KnowledgeBaseID] && hit.DocumentRevisionID != "" && hit.ChunkID != "" {
			verified = append(verified, hit)
		}
	}
	return verified, nil
}

func (s *Service) saveSessionRecall(ctx context.Context, c taskAccessClaims, req SessionRecallRequest, event q.Event, versions []string, hits []SearchHit, started time.Time) (SessionRecallResult, error) {
	evidence := RecallEvidence{ID: uuid.NewString(), SubjectID: c.SubjectID, OrganizationID: c.OrganizationID, WorkspaceID: c.WorkspaceID, ConversationID: c.ConversationID, TurnID: c.TurnID, ExecutionKind: c.ExecutionKind, Query: req.Query, Limit: req.Limit, AuthorizedKBs: event.KnowledgeBaseIDs, IndexVersions: versions, Hits: []RecallEvidenceHit{}, HitCount: len(hits), QueriedAt: s.now().UTC()}
	for rank, hit := range hits {
		evidence.Hits = append(evidence.Hits, RecallEvidenceHit{KnowledgeBaseID: hit.KnowledgeBaseID, DocumentID: hit.DocumentID, ChunkID: hit.ChunkID, IndexVersion: hit.DocumentRevisionID, Rank: rank + 1, Score: hit.Score})
		event.Hits = append(event.Hits, q.Hit{KnowledgeBaseID: hit.KnowledgeBaseID, DocumentID: hit.DocumentID, RevisionID: hit.DocumentRevisionID, ChunkID: hit.ChunkID, Rank: rank + 1, Score: hit.Score})
	}
	event.ID, event.EvidenceID, event.Phase, event.Outcome = "retrieval-"+evidence.ID, evidence.ID, "retrieval.after", "succeeded"
	event.DurationMS = time.Since(started).Milliseconds()
	enabled, err := s.qualityEnabled(ctx, c.WorkspaceID, event.Phase)
	if err != nil {
		return SessionRecallResult{}, err
	}
	if enabled {
		store, storeErr := s.qualityStore()
		if storeErr != nil {
			return SessionRecallResult{}, storeErr
		}
		err = store.SaveRecallQuality(ctx, evidence, event)
	} else {
		err = s.repository.SaveRecallEvidence(ctx, evidence)
	}
	if err != nil {
		return SessionRecallResult{}, err
	}
	return SessionRecallResult{EvidenceID: evidence.ID, Hits: hits, Count: len(hits)}, nil
}

// ReportSessionUsage 接受本人与本轮证据的实际命中引用，并按证据和 ReportID 去重。
// 例如同一报告重试返回 Duplicate，引用另一轮证据或撤销授权后返回错误。
func (s *Service) ReportSessionUsage(ctx context.Context, principal Principal, req SessionQualityUsageRequest) (QualityReceipt, error) {
	workspace, conversation, turn := strings.TrimSpace(req.WorkspaceID), strings.TrimSpace(req.ConversationID), strings.TrimSpace(req.TurnID)
	claims, _, err := s.sessionClaims(ctx, principal, workspace, conversation, turn)
	if err != nil {
		return QualityReceipt{}, err
	}
	store, err := s.qualityStore()
	if err != nil {
		return QualityReceipt{}, err
	}
	evidence, err := store.GetRecallEvidence(ctx, req.EvidenceID)
	if err != nil {
		return QualityReceipt{}, err
	}
	if evidence.TaskID != "" || !hasString([]string{"assistant_chat", "agent_session"}, evidence.ExecutionKind) {
		return QualityReceipt{}, ErrForbidden
	}
	claims.ExecutionKind = evidence.ExecutionKind
	return s.reportQuality(ctx, claims, req.QualityUsageRequest)
}
