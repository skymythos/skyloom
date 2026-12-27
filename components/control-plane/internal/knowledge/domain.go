// Package knowledge owns Skymythos knowledge control-plane state while an
// external backend remains the sole authority for documents, chunks and search.
package knowledge

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var (
	ErrInvalid              = errors.New("invalid knowledge base request")
	ErrNotFound             = errors.New("knowledge base record not found")
	ErrRuntimeNotConfigured = errors.New("knowledge runtime is not configured")
	ErrForbidden            = errors.New("knowledge base access is forbidden")
	ErrConflict             = errors.New("knowledge base record already exists")
	ErrRevisionConflict     = errors.New("knowledge base revision conflict")
	ErrBackendUnavailable   = errors.New("knowledge backend unavailable")
	ErrReleasePending       = errors.New("knowledge release is not ready")
)

type Principal struct {
	SubjectID              string
	OrganizationIDs        []string
	WorkspaceIDs           []string
	WorkspaceAdminIDs      []string
	WorkspaceViewerIDs     []string
	WorkspaceOrganizations map[string]string
	SystemAdmin            bool
	PlatformOperator       bool
}

func (p Principal) CanAccessOrganization(id string) bool {
	if strings.TrimSpace(p.SubjectID) == "" {
		return false
	}
	for _, organizationID := range p.OrganizationIDs {
		if organizationID == id {
			return true
		}
	}
	return false
}

func (p Principal) OrganizationForWorkspace(id string) string {
	return p.WorkspaceOrganizations[id]
}

func (p Principal) CanAccessWorkspace(id string) bool {
	for _, workspaceID := range p.WorkspaceIDs {
		if workspaceID == id {
			return true
		}
	}
	return false
}

func (p Principal) CanAdminWorkspace(id string) bool {
	for _, workspaceID := range p.WorkspaceAdminIDs {
		if workspaceID == id {
			return true
		}
	}
	return false
}

// IsWorkspaceViewer 标记只读 Workspace 成员；缺省时按可写处理，兼容只提供
// WorkspaceIDs 的静态身份与历史调用方。
func (p Principal) IsWorkspaceViewer(id string) bool {
	return slices.Contains(p.WorkspaceViewerIDs, id)
}

// CanWriteWorkspace 允许工作区 Member 创建资源；Viewer 保持只读，
// 管理员即使只有 AdminIDs 投影也可写。
func (p Principal) CanWriteWorkspace(id string) bool {
	if p.IsWorkspaceViewer(id) {
		return false
	}
	return p.CanAccessWorkspace(id) || p.CanAdminWorkspace(id)
}

// CanManageKnowledgeBase 允许可写工作区成员编辑，个人范围仍由所有者维护。
func (p Principal) CanManageKnowledgeBase(base KnowledgeBase) bool {
	if p.SystemAdmin {
		return true
	}
	if base.Scope == KnowledgeScopeSelf {
		return base.OwnerSubjectID != "" && base.OwnerSubjectID == p.SubjectID
	}
	return p.CanWriteWorkspace(base.OwnerWorkspaceID)
}

// CanDeleteKnowledgeBase 保留创建者、所属工作区 Admin 与平台 Admin 三档删除权限。
func (p Principal) CanDeleteKnowledgeBase(base KnowledgeBase) bool {
	if p.SystemAdmin {
		return true
	}
	if base.Scope == KnowledgeScopeSelf {
		return base.OwnerSubjectID != "" && base.OwnerSubjectID == p.SubjectID
	}
	if p.IsWorkspaceViewer(base.OwnerWorkspaceID) {
		return false
	}
	if p.CanAdminWorkspace(base.OwnerWorkspaceID) {
		return true
	}
	return base.CreatedBy != "" && base.CreatedBy == p.SubjectID && p.CanAccessWorkspace(base.OwnerWorkspaceID)
}

func canDeleteKnowledgeBase(ctx context.Context, principal Principal, base KnowledgeBase) bool {
	switch iam.DeleteScopeFor(ctx, base.OwnerWorkspaceID) {
	case iam.DeleteScopeAny:
		return true
	case iam.DeleteScopeOwn:
		return base.OwnerSubjectID == principal.SubjectID || base.CreatedBy == principal.SubjectID
	case iam.DeleteScopeNone:
		return principal.CanDeleteKnowledgeBase(base)
	default:
		return principal.CanDeleteKnowledgeBase(base)
	}
}

type KnowledgeBaseStatus string

const (
	KnowledgeBaseActive   KnowledgeBaseStatus = "active"
	KnowledgeBaseArchived KnowledgeBaseStatus = "archived"
	KnowledgeBasePurged   KnowledgeBaseStatus = "purged"
)

type ReleaseStatus string

const (
	ReleasePublishing ReleaseStatus = "publishing"
	ReleaseReady      ReleaseStatus = "ready"
	ReleaseFailed     ReleaseStatus = "failed"
	ReleaseArchived   ReleaseStatus = "archived"
	ReleasePurged     ReleaseStatus = "purged"
)

type GranteeType string

const (
	GranteeWorkspace GranteeType = "workspace"
)

type KnowledgeScope string

const (
	KnowledgeScopeSelf      KnowledgeScope = "self"
	KnowledgeScopeWorkspace KnowledgeScope = "workspace"
	// KnowledgeScopePublic is never anonymous. It means every authenticated
	// member of the owning organization can discover and recall the knowledge.
	KnowledgeScopePublic KnowledgeScope = "public"
)

type CredentialPurpose string

const (
	CredentialRetrieve CredentialPurpose = "recall"
	CredentialIngest   CredentialPurpose = "ingest"
	CredentialManage   CredentialPurpose = "manage"
)

// OrganizationRuntimeBinding is safe to return to operators. The single
// internal API credential is encrypted separately and never serialized.
type OrganizationRuntimeBinding struct {
	OrganizationID string    `json:"organizationId"`
	BaseURL        string    `json:"baseUrl"`
	Revision       uint64    `json:"revision"`
	UpdatedBy      string    `json:"updatedBy"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

type SecretEnvelope struct {
	Ciphertext string
	KeyVersion string
}

type RuntimeCredential struct{ APIKey SecretEnvelope }

// PlatformModel is Fusion-owned Gateway routing desired state. LightRAG uses
// these references through Fusion; it never owns provider credentials.
type PlatformModel struct {
	ID           string                   `json:"id"`
	GatewayID    string                   `json:"gatewayId"`
	GatewayModel string                   `json:"gatewayModel"`
	DisplayName  string                   `json:"displayName"`
	Type         DataPlaneModelType       `json:"type"`
	Description  string                   `json:"description,omitempty"`
	Default      bool                     `json:"default"`
	Parameters   DataPlaneModelParameters `json:"parameters"`
	Revision     uint64                   `json:"revision"`
	UpdatedBy    string                   `json:"updatedBy"`
	UpdatedAt    time.Time                `json:"updatedAt"`
}

type KnowledgeBase struct {
	// Embedding 是索引内部的不可变绑定，工作区资源合同不暴露平台模型配置。
	Embedding        *WorkspaceEmbeddingBinding `json:"-"`
	ID               string                     `json:"id"`
	OrganizationID   string                     `json:"organizationId"`
	OwnerWorkspaceID string                     `json:"ownerWorkspaceId"`
	OwnerSubjectID   string                     `json:"ownerSubjectId,omitempty"`
	Scope            KnowledgeScope             `json:"scope"`
	ProjectID        string                     `json:"projectId,omitempty"`
	Name             string                     `json:"name"`
	Description      string                     `json:"description,omitempty"`
	DraftBackendKBID string                     `json:"-"`
	// LatestReleaseID is retained only for migration compatibility with the
	// retired Knowledge Base release workflow. It must never re-enter the
	// product contract: versions belong to documents.
	LatestReleaseID string              `json:"-"`
	Status          KnowledgeBaseStatus `json:"status"`
	Revision        uint64              `json:"revision"`
	CreatedBy       string              `json:"createdBy"`
	CreatedAt       time.Time           `json:"createdAt"`
	UpdatedBy       string              `json:"updatedBy"`
	UpdatedAt       time.Time           `json:"updatedAt"`
}

type Release struct {
	ID              string `json:"id"`
	KnowledgeBaseID string `json:"knowledgeBaseId"`
	BackendKBID     string `json:"-"`
	BackendTaskID   string `json:"-"`
	SourceRevision  uint64 `json:"sourceRevision"`
	// ControlDigest attests the immutable control-plane-to-data-plane index
	// mapping; document bodies remain owned by the Knowledge data plane.
	ControlDigest string        `json:"controlDigest,omitempty"`
	Status        ReleaseStatus `json:"status"`
	Failure       string        `json:"failure,omitempty"`
	PublishedBy   string        `json:"publishedBy"`
	CreatedAt     time.Time     `json:"createdAt"`
	ReadyAt       *time.Time    `json:"readyAt,omitempty"`
	ArchivedAt    *time.Time    `json:"archivedAt,omitempty"`
	PurgedAt      *time.Time    `json:"purgedAt,omitempty"`
}

type Grant struct {
	ID              string      `json:"id"`
	KnowledgeBaseID string      `json:"knowledgeBaseId"`
	GranteeType     GranteeType `json:"granteeType"`
	WorkspaceID     string      `json:"workspaceId,omitempty"`
	RawFileDownload bool        `json:"rawFileDownload"`
	GrantedBy       string      `json:"grantedBy"`
	GrantedAt       time.Time   `json:"grantedAt"`
	RevokedBy       string      `json:"revokedBy,omitempty"`
	RevokedAt       *time.Time  `json:"revokedAt,omitempty"`
}

func (g Grant) Active() bool { return g.RevokedAt == nil }

type Tombstone struct {
	KnowledgeBaseID  string    `json:"knowledgeBaseId"`
	OwnerWorkspaceID string    `json:"ownerWorkspaceId"`
	Name             string    `json:"name"`
	PurgedBy         string    `json:"purgedBy"`
	PurgedAt         time.Time `json:"purgedAt"`
}

type SearchHit struct {
	KnowledgeBaseID    string         `json:"knowledgeBaseId"`
	DocumentRevisionID string         `json:"documentRevisionId,omitempty"`
	DocumentID         string         `json:"documentId"`
	ChunkID            string         `json:"chunkId,omitempty"`
	Title              string         `json:"title"`
	Content            string         `json:"content"`
	Score              float64        `json:"score"`
	Metadata           map[string]any `json:"metadata,omitempty"`
}

// RecallEvidence records what the live authorization and retrieval path saw at
// query time. It is evidence for audit and cost attribution, not a frozen
// replay snapshot.
type RecallEvidence struct {
	Limit          int                 `json:"limit"`
	ID             string              `json:"id"`
	TaskID         string              `json:"taskId"`
	SubjectID      string              `json:"subjectId"`
	OrganizationID string              `json:"organizationId"`
	WorkspaceID    string              `json:"workspaceId"`
	ConversationID string              `json:"conversationId,omitempty"`
	TurnID         string              `json:"turnId,omitempty"`
	ExecutionKind  string              `json:"executionKind,omitempty"`
	Query          string              `json:"query"`
	AuthorizedKBs  []string            `json:"authorizedKnowledgeBaseIds"`
	IndexVersions  []string            `json:"indexVersions"`
	Hits           []RecallEvidenceHit `json:"hits"`
	HitCount       int                 `json:"hitCount"`
	QueriedAt      time.Time           `json:"queriedAt"`
}

// RecallEvidenceHit is a durable reference to one returned retrieval hit.
// Content remains in the Knowledge data plane; audit records retain only the
// authorization unit, source identity, index version, rank and score.
type RecallEvidenceHit struct {
	KnowledgeBaseID string  `json:"knowledgeBaseId"`
	DocumentID      string  `json:"documentId"`
	ChunkID         string  `json:"chunkId,omitempty"`
	IndexVersion    string  `json:"indexVersion"`
	Rank            int     `json:"rank"`
	Score           float64 `json:"score"`
}

type Detail struct {
	IndexProgress    *IndexProgress    `json:"indexProgress,omitempty"`
	KnowledgeBase    KnowledgeBase     `json:"knowledgeBase"`
	Documents        []BackendDocument `json:"-"`
	Releases         []Release         `json:"-"`
	Grants           []Grant           `json:"grants"`
	CanManage        bool              `json:"canManage"`
	CanDelete        bool              `json:"canDelete"`
	ViewingReleaseID string            `json:"-"`
}

type DocumentKind string

type DocumentSourceKind string

const (
	DocumentSourceUnknown    DocumentSourceKind = "unknown"
	DocumentSourceManual     DocumentSourceKind = "manual"
	DocumentSourceUpload     DocumentSourceKind = "upload"
	DocumentSourceLark       DocumentSourceKind = "lark"
	DocumentSourceSlack      DocumentSourceKind = "slack"
	DocumentSourceFeishu     DocumentSourceKind = "feishu"
	DocumentSourceDingTalk   DocumentSourceKind = "dingtalk"
	DocumentSourceWeCom      DocumentSourceKind = "wecom"
	DocumentSourceGitHubWiki DocumentSourceKind = "github_wiki"
	DocumentSourceAPI        DocumentSourceKind = "api"
)

const (
	DocumentKindDocument   DocumentKind = "document"
	DocumentKindAttachment DocumentKind = "attachment"
)

type Folder struct {
	ID              string     `json:"id"`
	KnowledgeBaseID string     `json:"knowledgeBaseId"`
	Path            string     `json:"path"`
	Revision        uint64     `json:"revision"`
	CreatedBy       string     `json:"createdBy"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedBy       string     `json:"updatedBy"`
	UpdatedAt       time.Time  `json:"updatedAt"`
	ArchivedAt      *time.Time `json:"archivedAt,omitempty"`
}

type Document struct {
	// SourceBytes 为当前原文字节数；nil 是升级前未知，0 是有效空原文。
	SourceBytes                *int64             `json:"-"`
	ID                         string             `json:"id"`
	KnowledgeBaseID            string             `json:"knowledgeBaseId"`
	Path                       string             `json:"path"`
	Title                      string             `json:"title"`
	Kind                       DocumentKind       `json:"kind"`
	SourceKind                 DocumentSourceKind `json:"sourceKind"`
	ContentType                string             `json:"contentType"`
	DraftSource                BackendSource      `json:"-"`
	DraftRevision              uint64             `json:"draftRevision"`
	PublishedRevisionID        string             `json:"publishedRevisionId,omitempty"`
	PendingPublishedRevisionID string             `json:"pendingPublishedRevisionId,omitempty"`
	CreatedBy                  string             `json:"createdBy"`
	CreatedAt                  time.Time          `json:"createdAt"`
	UpdatedBy                  string             `json:"updatedBy"`
	UpdatedAt                  time.Time          `json:"updatedAt"`
	ArchivedAt                 *time.Time         `json:"archivedAt,omitempty"`
}

type DocumentRevision struct {
	ID             string        `json:"id"`
	DocumentID     string        `json:"documentId"`
	RevisionNumber uint64        `json:"revisionNumber"`
	Path           string        `json:"path"`
	Title          string        `json:"title"`
	Kind           DocumentKind  `json:"kind"`
	ContentType    string        `json:"contentType"`
	Source         BackendSource `json:"-"`
	BackendBuildID string        `json:"-"`
	Status         string        `json:"status"`
	Failure        string        `json:"failure,omitempty"`
	PublishedBy    string        `json:"publishedBy"`
	CreatedAt      time.Time     `json:"createdAt"`
	ReadyAt        *time.Time    `json:"readyAt,omitempty"`
}

type DocumentSummary struct {
	ID                  string             `json:"id"`
	KnowledgeBaseID     string             `json:"knowledgeBaseId"`
	Path                string             `json:"path"`
	Title               string             `json:"title"`
	Kind                DocumentKind       `json:"kind"`
	SourceKind          DocumentSourceKind `json:"sourceKind"`
	ContentType         string             `json:"contentType"`
	Revision            uint64             `json:"revision"`
	CurrentRevisionID   string             `json:"currentRevisionId,omitempty"`
	DraftRevision       uint64             `json:"draftRevision"`
	PublishedRevisionID string             `json:"publishedRevisionId,omitempty"`
	DraftDirty          bool               `json:"draftDirty"`
	CanDownloadRawFile  bool               `json:"canDownloadRawFile"`
	IndexStatus         string             `json:"indexStatus"`
	Indexing            *DocumentIndexing  `json:"indexing,omitempty"`
	CreatedBy           string             `json:"createdBy"`
	CreatedAt           time.Time          `json:"createdAt"`
	UpdatedBy           string             `json:"updatedBy"`
	UpdatedAt           time.Time          `json:"updatedAt"`
}

type DocumentIndexing struct {
	RevisionID      string     `json:"revisionId"`
	Status          string     `json:"status"`
	CheckedAt       *time.Time `json:"checkedAt,omitempty"`
	FailureReason   string     `json:"failureReason,omitempty"`
	CurrentRevision bool       `json:"currentRevision"`
}

type DocumentDetail struct {
	DocumentSummary
	Content   string `json:"content"`
	CanManage bool   `json:"canManage"`
	CanDelete bool   `json:"canDelete"`
}

type DocumentRevisionDetail struct {
	DocumentRevision
	Content string `json:"content"`
}

type AssetContent struct {
	FileName    string `json:"fileName"`
	ContentType string `json:"contentType"`
	Content     []byte `json:"content"`
}

type ExternalDocumentBinding struct {
	WorkspaceID        string    `json:"workspaceId"`
	ProjectID          string    `json:"projectId"`
	Provider           string    `json:"provider"`
	ExternalDocumentID string    `json:"externalDocumentId"`
	KnowledgeBaseID    string    `json:"knowledgeBaseId"`
	BackendDocumentID  string    `json:"backendDocumentId"`
	ContentSHA256      string    `json:"contentSha256"`
	Revision           uint64    `json:"revision"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

type ExternalImportStatus string

const (
	ExternalImportCreated   ExternalImportStatus = "created"
	ExternalImportUpdated   ExternalImportStatus = "updated"
	ExternalImportUnchanged ExternalImportStatus = "unchanged"
)

type ExternalImportResult struct {
	Status   ExternalImportStatus
	PageID   string
	Revision uint64
}
