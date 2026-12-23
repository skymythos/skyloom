package knowledge

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/google/uuid"
)

const maxTaskKnowledgeBases = 100

var ErrInvalidTaskAccess = errors.New("invalid task knowledge access")

// TaskBinding delegates a Task identity to Fusion's live Recall endpoint. The
// policy identifier and digest describe the delegation itself; they do not
// freeze documents, grants, namespaces, index versions or search results.
type TaskBinding struct {
	PolicyID         string
	SHA256           string
	AccessToken      string
	OrganizationID   string
	KnowledgeBaseIDs []string
	QualityPolicy    *QualityPolicy
}

// TaskDelegation 描述一次经过控制面授权的知识召回与质量上报委派上下文。
type TaskDelegation struct {
	QualityPolicy    *QualityPolicy `json:"qualityPolicy,omitempty"`
	TaskID           string         `json:"taskId"`
	SubjectID        string         `json:"subjectId"`
	OrganizationID   string         `json:"organizationId"`
	WorkspaceID      string         `json:"workspaceId"`
	ConversationID   string         `json:"-"`
	TurnID           string         `json:"-"`
	ExecutionKind    string         `json:"-"`
	PolicyID         string         `json:"policyId"`
	KnowledgeBaseIDs []string       `json:"knowledgeBaseIds,omitempty"`
	ExpiresAt        int64          `json:"expiresAt"`
}

type taskAccessClaims = TaskDelegation

type TaskAccessSigner struct {
	key []byte
	now func() time.Time
}

func NewTaskAccessSigner(key []byte) (*TaskAccessSigner, error) {
	if len(key) < 32 {
		return nil, errors.New("task knowledge access key must contain at least 32 bytes")
	}
	return &TaskAccessSigner{key: append([]byte(nil), key...), now: time.Now}, nil
}

func (s *TaskAccessSigner) sign(claims taskAccessClaims) (string, error) {
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (s *TaskAccessSigner) verify(value string) (taskAccessClaims, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return taskAccessClaims{}, ErrInvalidTaskAccess
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return taskAccessClaims{}, ErrInvalidTaskAccess
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return taskAccessClaims{}, ErrInvalidTaskAccess
	}
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write(payload)
	if subtle.ConstantTimeCompare(signature, mac.Sum(nil)) != 1 {
		return taskAccessClaims{}, ErrInvalidTaskAccess
	}
	var claims taskAccessClaims
	if json.Unmarshal(payload, &claims) != nil || claims.TaskID == "" || claims.SubjectID == "" || claims.OrganizationID == "" || claims.WorkspaceID == "" || claims.PolicyID == "" || claims.ExpiresAt < s.now().UTC().Unix() {
		return taskAccessClaims{}, ErrInvalidTaskAccess
	}
	return claims, nil
}

// BindTaskAccess creates only a short-lived Task delegation. Every Recall
// resolves current Ready index versions and recomputes self/workspace/public/
// explicit-grant authorization from the repository.
func (s *Service) BindTaskAccess(ctx context.Context, signer *TaskAccessSigner, principal Principal, taskID, workspaceID string, ttl time.Duration, selectedKnowledgeBaseIDs ...string) (TaskBinding, error) {
	taskID, workspaceID = strings.TrimSpace(taskID), strings.TrimSpace(workspaceID)
	organizationID := principal.OrganizationForWorkspace(workspaceID)
	if signer == nil || taskID == "" || workspaceID == "" || organizationID == "" || ttl <= 0 || strings.TrimSpace(principal.SubjectID) == "" || !principal.CanAccessWorkspace(workspaceID) && !principal.SystemAdmin {
		return TaskBinding{}, ErrForbidden
	}
	selectedKnowledgeBaseIDs = normalizeKnowledgeBaseIDs(selectedKnowledgeBaseIDs)
	if len(selectedKnowledgeBaseIDs) > maxTaskKnowledgeBases {
		return TaskBinding{}, ErrInvalid
	}
	if len(selectedKnowledgeBaseIDs) > 0 {
		bases, err := s.ListAccessible(ctx, principal)
		if err != nil {
			return TaskBinding{}, err
		}
		accessible := make(map[string]struct{}, len(bases))
		for _, base := range bases {
			accessible[base.ID] = struct{}{}
		}
		for _, knowledgeBaseID := range selectedKnowledgeBaseIDs {
			if _, ok := accessible[knowledgeBaseID]; !ok {
				return TaskBinding{}, ErrForbidden
			}
		}
	}
	policyID := "live-knowledge-" + uuid.NewString()
	canonical, _ := json.Marshal(struct {
		TaskID           string   `json:"taskId"`
		SubjectID        string   `json:"subjectId"`
		OrganizationID   string   `json:"organizationId"`
		WorkspaceID      string   `json:"workspaceId"`
		PolicyID         string   `json:"policyId"`
		KnowledgeBaseIDs []string `json:"knowledgeBaseIds,omitempty"`
	}{taskID, principal.SubjectID, organizationID, workspaceID, policyID, selectedKnowledgeBaseIDs})
	digest := sha256.Sum256(canonical)
	claims := taskAccessClaims{TaskID: taskID, SubjectID: principal.SubjectID, OrganizationID: organizationID, WorkspaceID: workspaceID, PolicyID: policyID, KnowledgeBaseIDs: selectedKnowledgeBaseIDs, ExpiresAt: signer.now().UTC().Add(ttl).Unix()}
	qualityPolicy, policyErr := s.QualityPolicy(ctx, principal, workspaceID)
	if policyErr != nil {
		return TaskBinding{}, policyErr
	}
	claims.QualityPolicy = &qualityPolicy
	token, err := signer.sign(claims)
	if err != nil {
		return TaskBinding{}, err
	}
	return TaskBinding{
		PolicyID:         policyID,
		SHA256:           hex.EncodeToString(digest[:]),
		AccessToken:      token,
		OrganizationID:   organizationID,
		KnowledgeBaseIDs: selectedKnowledgeBaseIDs,
		QualityPolicy:    &qualityPolicy,
	}, nil
}

// RefreshTaskAccess re-signs the delegation frozen with a Task without changing
// its policy identity. The caller must still hold access to the Task workspace
// and every explicitly selected Knowledge Base at refresh time.
func (s *Service) RefreshTaskAccess(ctx context.Context, signer *TaskAccessSigner, principal Principal, taskID, workspaceID, policyID, expectedSHA256 string, ttl time.Duration, selectedKnowledgeBaseIDs ...string) (TaskBinding, error) {
	taskID, workspaceID, policyID = strings.TrimSpace(taskID), strings.TrimSpace(workspaceID), strings.TrimSpace(policyID)
	organizationID := principal.OrganizationForWorkspace(workspaceID)
	if signer == nil || taskID == "" || workspaceID == "" || policyID == "" || organizationID == "" || ttl <= 0 || strings.TrimSpace(principal.SubjectID) == "" || !principal.CanAccessWorkspace(workspaceID) && !principal.SystemAdmin {
		return TaskBinding{}, ErrForbidden
	}
	selectedKnowledgeBaseIDs = normalizeKnowledgeBaseIDs(selectedKnowledgeBaseIDs)
	if len(selectedKnowledgeBaseIDs) > maxTaskKnowledgeBases {
		return TaskBinding{}, ErrInvalid
	}
	if len(selectedKnowledgeBaseIDs) > 0 {
		bases, err := s.ListAccessible(ctx, principal)
		if err != nil {
			return TaskBinding{}, err
		}
		accessible := make(map[string]struct{}, len(bases))
		for _, base := range bases {
			accessible[base.ID] = struct{}{}
		}
		for _, knowledgeBaseID := range selectedKnowledgeBaseIDs {
			if _, ok := accessible[knowledgeBaseID]; !ok {
				return TaskBinding{}, ErrForbidden
			}
		}
	}
	canonical, _ := json.Marshal(struct {
		TaskID           string   `json:"taskId"`
		SubjectID        string   `json:"subjectId"`
		OrganizationID   string   `json:"organizationId"`
		WorkspaceID      string   `json:"workspaceId"`
		PolicyID         string   `json:"policyId"`
		KnowledgeBaseIDs []string `json:"knowledgeBaseIds,omitempty"`
	}{taskID, principal.SubjectID, organizationID, workspaceID, policyID, selectedKnowledgeBaseIDs})
	digest := sha256.Sum256(canonical)
	providedDigest, err := hex.DecodeString(expectedSHA256)
	if err != nil || len(providedDigest) != len(digest) || subtle.ConstantTimeCompare(providedDigest, digest[:]) != 1 {
		return TaskBinding{}, ErrForbidden
	}
	qualityPolicy, err := s.QualityPolicy(ctx, principal, workspaceID)
	if err != nil {
		return TaskBinding{}, err
	}
	claims := taskAccessClaims{TaskID: taskID, SubjectID: principal.SubjectID, OrganizationID: organizationID, WorkspaceID: workspaceID, PolicyID: policyID, KnowledgeBaseIDs: selectedKnowledgeBaseIDs, QualityPolicy: &qualityPolicy, ExpiresAt: signer.now().UTC().Add(ttl).Unix()}
	token, err := signer.sign(claims)
	if err != nil {
		return TaskBinding{}, err
	}
	return TaskBinding{
		PolicyID:         policyID,
		SHA256:           hex.EncodeToString(digest[:]),
		AccessToken:      token,
		OrganizationID:   organizationID,
		KnowledgeBaseIDs: selectedKnowledgeBaseIDs,
		QualityPolicy:    &qualityPolicy,
	}, nil
}

type TaskRecallHit struct {
	KnowledgeBaseID string  `json:"knowledgeBaseId"`
	IndexVersion    string  `json:"indexVersion"`
	ChunkID         string  `json:"chunkId,omitempty"`
	PageID          string  `json:"pageId"`
	Path            string  `json:"path"`
	Title           string  `json:"title"`
	Revision        uint64  `json:"revision"`
	Ordinal         int     `json:"ordinal"`
	Content         string  `json:"content"`
	Score           float64 `json:"score"`
}

type TaskRecallResult struct {
	EvidenceID        string          `json:"evidenceId"`
	AuthorizationMode string          `json:"authorizationMode"`
	Query             string          `json:"query"`
	Hits              []TaskRecallHit `json:"hits"`
}

// RecallWithDelegation 使用受控委派上下文执行实时知识检索并记录检索质量证据。
func (s *Service) RecallWithDelegation(ctx context.Context, delegation TaskDelegation, query string, limit int) (TaskRecallResult, error) {
	return s.recallTask(ctx, delegation, query, limit)
}

func (s *Service) recallTask(ctx context.Context, claims taskAccessClaims, query string, limit int) (result TaskRecallResult, resultErr error) {
	ctx = withQualityPolicy(ctx, claims.QualityPolicy)
	ctx, span := otel.Tracer("fusion/knowledge").Start(ctx, "knowledge.retrieval")
	defer span.End()
	span.SetAttributes(attribute.String("fusion.workspace.id", claims.WorkspaceID), attribute.String("fusion.task.id", claims.TaskID))
	started := time.Now()
	event, contextErr := s.qualityEvent(ctx, claims, "retrieval.completed")
	if contextErr != nil {
		return TaskRecallResult{}, contextErr
	}
	defer func() {
		if resultErr != nil {
			span.SetStatus(codes.Error, "knowledge retrieval failed")
			event.Name = "retrieval.failed"
			event.Outcome = "failed"
			event.DurationMS = time.Since(started).Milliseconds()
			event.ErrorCode = "retrieval_failed"
			if errors.Is(resultErr, ErrForbidden) {
				event.ErrorCode = "forbidden"
			}
			if errors.Is(resultErr, ErrInvalid) {
				event.ErrorCode = "invalid_request"
			}
			if _, err := s.recordQuality(context.WithoutCancel(ctx), event, "retrieval.error"); err != nil {
				slog.Warn("knowledge quality failure event was not persisted")
			}
		}
	}()
	query = strings.TrimSpace(query)
	if query == "" || len(query) > 4000 || limit < 1 || limit > 20 {
		return TaskRecallResult{}, ErrInvalid
	}
	principal := Principal{SubjectID: claims.SubjectID, OrganizationIDs: []string{claims.OrganizationID}, WorkspaceIDs: []string{claims.WorkspaceID}, WorkspaceOrganizations: map[string]string{claims.WorkspaceID: claims.OrganizationID}}
	bases, err := s.ListAccessible(ctx, principal)
	if err != nil {
		return TaskRecallResult{}, err
	}
	if len(bases) > maxTaskKnowledgeBases {
		return TaskRecallResult{}, ErrConflict
	}
	if len(bases) == 0 {
		return TaskRecallResult{}, ErrForbidden
	}
	if len(claims.KnowledgeBaseIDs) > 0 {
		selected := make(map[string]struct{}, len(claims.KnowledgeBaseIDs))
		for _, knowledgeBaseID := range claims.KnowledgeBaseIDs {
			selected[knowledgeBaseID] = struct{}{}
		}
		filtered := bases[:0]
		for _, base := range bases {
			if _, ok := selected[base.ID]; ok {
				filtered = append(filtered, base)
			}
		}
		bases = filtered
		if len(bases) == 0 {
			return TaskRecallResult{}, ErrForbidden
		}
	}
	hits := []TaskRecallHit{}
	authorized := make([]string, 0, len(bases))
	versions := make([]string, 0, len(bases))
	for _, base := range bases {
		allowed, accessErr := s.canRead(ctx, principal, base)
		if accessErr != nil {
			return TaskRecallResult{}, accessErr
		}
		if !allowed {
			continue
		}
		publishedByDocument := map[string]DocumentRevision{}
		documents, listErr := s.repository.ListWorkspaceDocuments(ctx, base.ID)
		if listErr != nil {
			return TaskRecallResult{}, listErr
		}
		for _, document := range documents {
			_ = s.refreshPendingDocumentRevision(ctx, base, &document)
			if document.PublishedRevisionID == "" {
				continue
			}
			revision, getErr := s.repository.GetDocumentRevision(ctx, document.PublishedRevisionID)
			if getErr == nil && revision.Status == "ready" {
				publishedByDocument[document.ID] = revision
				versions = append(versions, revision.ID)
			}
		}
		if len(publishedByDocument) == 0 {
			continue
		}
		target, targetErr := s.backendTargetForBase(ctx, base, CredentialRetrieve)
		if targetErr != nil {
			return TaskRecallResult{}, targetErr
		}
		backendHits, searchErr := s.backend.Search(ctx, target, base.DraftBackendKBID, query, limit)
		if searchErr != nil {
			return TaskRecallResult{}, searchErr
		}
		authorized = append(authorized, base.ID)
		for ordinal, hit := range backendHits {
			documentRevision, ok := publishedByDocument[hit.DocumentID]
			if !ok || !backendHitMatchesRevision(hit, documentRevision) {
				continue
			}
			hits = append(hits, TaskRecallHit{KnowledgeBaseID: base.ID, IndexVersion: documentRevision.ID, ChunkID: hit.ChunkID, PageID: hit.DocumentID, Path: documentRevision.Path, Title: hit.Title, Revision: documentRevision.RevisionNumber, Ordinal: ordinal, Content: hit.Content, Score: hit.Score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	evidenceHits := make([]RecallEvidenceHit, 0, len(hits))
	for rank, hit := range hits {
		evidenceHits = append(evidenceHits, RecallEvidenceHit{KnowledgeBaseID: hit.KnowledgeBaseID, DocumentID: hit.PageID, ChunkID: hit.ChunkID, IndexVersion: hit.IndexVersion, Rank: rank + 1, Score: hit.Score})
	}
	evidence := RecallEvidence{Limit: limit, ID: uuid.NewString(), TaskID: claims.TaskID, SubjectID: claims.SubjectID, OrganizationID: claims.OrganizationID, WorkspaceID: claims.WorkspaceID, Query: query, AuthorizedKBs: authorized, IndexVersions: versions, Hits: evidenceHits, HitCount: len(hits), QueriedAt: s.now().UTC()}
	span.SetAttributes(attribute.String("fusion.knowledge.evidence_id", evidence.ID), attribute.Int("fusion.knowledge.hit_count", len(hits)))
	event.Phase = "retrieval.after"
	event.EvidenceID = evidence.ID
	event.ID = "retrieval-" + evidence.ID
	event.Outcome = "succeeded"
	event.DurationMS = time.Since(started).Milliseconds()
	event.KnowledgeBaseIDs = authorized
	for _, hit := range evidenceHits {
		event.Hits = append(event.Hits, q.Hit{KnowledgeBaseID: hit.KnowledgeBaseID, DocumentID: hit.DocumentID, RevisionID: hit.IndexVersion, ChunkID: hit.ChunkID, Rank: hit.Rank, Score: hit.Score})
	}
	if len(authorized) == 0 {
		event.Name = "retrieval.failed"
		event.Outcome = "failed"
		event.ErrorCode = "index_not_ready"
		event.Phase = "retrieval.error"
		// No backend query ran: keep the existing empty Recall response but do not
		// count an unavailable index as a successful zero-hit retrieval.
		for _, base := range bases {
			event.KnowledgeBaseIDs = append(event.KnowledgeBaseIDs, base.ID)
		}
	}
	enabled, policyErr := s.qualityEnabled(ctx, claims.WorkspaceID, event.Phase)
	if policyErr != nil {
		return TaskRecallResult{}, policyErr
	}
	if enabled {
		store, storeErr := s.qualityStore()
		if storeErr != nil {
			return TaskRecallResult{}, storeErr
		}
		err = store.SaveRecallQuality(ctx, evidence, event)
	} else {
		err = s.repository.SaveRecallEvidence(ctx, evidence)
	}
	if err != nil {
		return TaskRecallResult{}, err
	}
	return TaskRecallResult{EvidenceID: evidence.ID, AuthorizationMode: "live", Query: query, Hits: hits}, nil
}

func normalizeKnowledgeBaseIDs(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

type taskRecallHandler struct {
	signer  *TaskAccessSigner
	service *Service
}

func NewTaskRecallHandler(signer *TaskAccessSigner, service *Service) (http.Handler, error) {
	if signer == nil || service == nil {
		return nil, ErrInvalid
	}
	return &taskRecallHandler{signer: signer, service: service}, nil
}

func (h *taskRecallHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	scheme, token, ok := strings.Cut(request.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	claims, err := h.signer.verify(token)
	if err != nil {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	var input struct {
		Query      string `json:"query"`
		Limit      int    `json:"limit"`
		WorkNodeID string `json:"workNodeId,omitempty"`
		Attempt    int    `json:"attempt,omitempty"`
	}
	decoder := json.NewDecoder(io.LimitReader(request.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil {
		http.Error(writer, "invalid request", http.StatusBadRequest)
		return
	}
	if input.Limit == 0 {
		input.Limit = 8
	}
	result, err := h.service.recallTask(qualityContext(context.WithoutCancel(request.Context()), input.WorkNodeID, input.Attempt), claims, input.Query, input.Limit)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, ErrInvalid) {
			status = http.StatusBadRequest
		} else if errors.Is(err, ErrForbidden) {
			status = http.StatusForbidden
		}
		http.Error(writer, "knowledge recall failed", status)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(result)
}
