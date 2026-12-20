package personalmemory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type EvidenceState string

const EvidenceActive EvidenceState = "active"

type MemoryEvidence struct {
	Results        []DistillationResultRef `json:"results,omitempty"`
	ID             string                  `json:"id"`
	UserID         string                  `json:"-"`
	IdempotencyKey string                  `json:"idempotencyKey"`
	SHA256         string                  `json:"sha256"`
	State          EvidenceState           `json:"state"`
	Scope          Scope                   `json:"scope"`
	ScopeID        string                  `json:"scopeId"`
	WorkspaceID    string                  `json:"workspaceId,omitempty"`
	ProjectID      string                  `json:"projectId,omitempty"`
	Title          string                  `json:"title"`
	Content        string                  `json:"content"`
	Source         Source                  `json:"source"`
	ExpiresAt      *time.Time              `json:"expiresAt,omitempty"`
	CreatedAt      time.Time               `json:"createdAt"`
}

type CaptureEvidenceRequest struct {
	IdempotencyKey string     `json:"idempotencyKey"`
	Scope          Scope      `json:"scope"`
	ScopeID        string     `json:"scopeId"`
	WorkspaceID    string     `json:"workspaceId,omitempty"`
	ProjectID      string     `json:"projectId,omitempty"`
	Title          string     `json:"title"`
	Content        string     `json:"content"`
	Source         Source     `json:"source"`
	ExpiresAt      *time.Time `json:"expiresAt,omitempty"`
}

type DistillationJobState string

const (
	DistillationQueued    DistillationJobState = "queued"
	DistillationSucceeded DistillationJobState = "succeeded"
)

type DistillationJob struct {
	ID          string
	UserID      string
	WorkspaceID string
	ProjectID   string
	EvidenceIDs []string
	ResultRefs  []DistillationResultRef
	State       DistillationJobState

	CreatedAt time.Time
	UpdatedAt time.Time
}

type DistillationResultRef struct {
	Title     string `json:"title,omitempty"`
	Revision  uint64 `json:"revision,omitempty"`
	ID        string `json:"id"`
	ProjectID string `json:"projectId"`
}

type CandidateDraft struct {
	NativeID       string
	NativeRevision uint64

	Category Category
	Title    string
	Content  string
}

type MemoryProvenance struct {
	EvidenceIDs       []string `json:"evidenceIds"`
	DistillationJobID string   `json:"distillationJobId"`
}

type DistillationRequest struct {
	TaskExecution       bool // 已由员工学习服务核对的 Task 节点执行来源。
	AutomationExecution bool // 已由 Automation 验证的终态步骤执行。
	Metadata            map[string]any
	Target              *store.Scope

	Job      DistillationJob
	Evidence []MemoryEvidence
}

type Distiller interface {
	Distill(context.Context, DistillationRequest) ([]CandidateDraft, error)
}

func (s *service) CaptureEvidence(ctx context.Context, principal identity.Principal, request CaptureEvidenceRequest) (MemoryEvidence, error) {
	userID, err := requireUser(principal)
	if err != nil {
		return MemoryEvidence{}, err
	}
	request.IdempotencyKey, request.ScopeID, request.Title, request.Content = strings.TrimSpace(request.IdempotencyKey), strings.TrimSpace(request.ScopeID), strings.TrimSpace(request.Title), strings.TrimSpace(request.Content)
	request.WorkspaceID, request.ProjectID = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ProjectID)
	request.Source.Kind, request.Source.Label, request.Source.URI = strings.TrimSpace(request.Source.Kind), strings.TrimSpace(request.Source.Label), strings.TrimSpace(request.Source.URI)
	isReference := request.Source.Kind == "conversation_ref"
	validReference := !isReference || (request.Scope == ScopeConversation && request.WorkspaceID != "" && request.Content == "" && request.Source.Label != "" && len(request.Source.Label) <= 240 && request.Source.URI == "conversation:"+request.ScopeID+"/turn:"+request.Source.Label)
	if request.IdempotencyKey == "" || len(request.IdempotencyKey) > 240 || !validScope(request.Scope) || request.ScopeID == "" || request.Title == "" || len(request.Title) > maxTitleBytes || (!isReference && request.Content == "") || len(request.Content) > maxContentBytes || request.Source.Kind == "" || !validReference || (request.ProjectID != "" && request.WorkspaceID == "") || containsSensitive(request.Title+"\n"+request.Content) {
		if containsSensitive(request.Title + "\n" + request.Content) {
			return MemoryEvidence{}, ErrSensitive
		}
		return MemoryEvidence{}, ErrInvalid
	}
	repository, ok := s.repository.(*StoreRepository)
	if !ok {
		return MemoryEvidence{}, ErrInvalid
	}
	now := s.now()
	digest, err := evidenceDigest(request)
	if err != nil {
		return MemoryEvidence{}, err
	}

	evidenceID := "evidence-" + digest[:24]
	jobDigest := sha256.Sum256([]byte(userID + "\x00" + request.IdempotencyKey))
	jobID := "distill-" + hex.EncodeToString(jobDigest[:12])
	evidence := MemoryEvidence{ID: evidenceID, UserID: userID, IdempotencyKey: request.IdempotencyKey, SHA256: digest, State: EvidenceActive, Scope: request.Scope, ScopeID: request.ScopeID, WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, Title: request.Title, Content: request.Content, Source: request.Source, ExpiresAt: request.ExpiresAt, CreatedAt: now}
	job := DistillationJob{ID: jobID, UserID: userID, WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, EvidenceIDs: []string{evidenceID}, State: DistillationQueued, CreatedAt: now, UpdatedAt: now}
	if s.engine == nil {
		return MemoryEvidence{}, ErrInvalid
	}
	if err := repository.processEvidence(ctx, s, evidence, job); err != nil {
		return MemoryEvidence{}, err
	}
	var completed DistillationJob
	if _, err = repository.record(ctx, userID, "deliveries", jobID, &completed); err != nil {
		return MemoryEvidence{}, err
	}
	evidence.Results = completed.ResultRefs
	return evidence, nil
}

func evidenceDigest(request CaptureEvidenceRequest) (string, error) {
	payload, err := json.Marshal(struct {
		Scope       Scope      `json:"scope"`
		ScopeID     string     `json:"scopeId"`
		WorkspaceID string     `json:"workspaceId,omitempty"`
		ProjectID   string     `json:"projectId,omitempty"`
		Title       string     `json:"title"`
		Content     string     `json:"content"`
		Source      Source     `json:"source"`
		ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	}{request.Scope, request.ScopeID, request.WorkspaceID, request.ProjectID, request.Title, request.Content, request.Source, request.ExpiresAt})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:]), nil
}
