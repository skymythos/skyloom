package knowledgehttp

import (
	"path"
	"time"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

type documentRevisionDTO struct {
	ID             string                 `json:"id"`
	DocumentID     string                 `json:"documentId"`
	RevisionNumber uint64                 `json:"revisionNumber"`
	Title          string                 `json:"title"`
	Kind           knowledge.DocumentKind `json:"kind"`
	ContentType    string                 `json:"contentType"`
	Status         string                 `json:"status"`
	Failure        string                 `json:"failure"`
	PublishedBy    string                 `json:"publishedBy"`
	CreatedAt      time.Time              `json:"createdAt"`
	ReadyAt        *time.Time             `json:"readyAt"`
}

type documentRevisionDetailDTO struct {
	documentRevisionDTO
	Content string `json:"content"`
}

type knowledgeDetailDTO struct {
	KnowledgeBase knowledge.KnowledgeBase  `json:"knowledgeBase"`
	Grants        []knowledge.Grant        `json:"grants"`
	CanManage     bool                     `json:"canManage"`
	CanDelete     bool                     `json:"canDelete"`
	IndexProgress *knowledge.IndexProgress `json:"indexProgress,omitempty"`
}

func documentRevision(value knowledge.DocumentRevision) documentRevisionDTO {
	return documentRevisionDTO{
		ID:             value.ID,
		DocumentID:     value.DocumentID,
		RevisionNumber: value.RevisionNumber,
		Title:          value.Title,
		Kind:           value.Kind,
		ContentType:    value.ContentType,
		Status:         value.Status,
		Failure:        value.Failure,
		PublishedBy:    value.PublishedBy,
		CreatedAt:      value.CreatedAt,
		ReadyAt:        value.ReadyAt,
	}
}

func documentRevisions(values []knowledge.DocumentRevision) []documentRevisionDTO {
	result := make([]documentRevisionDTO, 0, len(values))
	for _, value := range values {
		result = append(result, documentRevision(value))
	}
	return result
}

func documentRevisionDetail(value knowledge.DocumentRevisionDetail) documentRevisionDetailDTO {
	return documentRevisionDetailDTO{
		documentRevisionDTO: documentRevision(value.DocumentRevision),
		Content:             value.Content,
	}
}

func knowledgeDetail(value knowledge.Detail) knowledgeDetailDTO {
	return knowledgeDetailDTO{
		KnowledgeBase: value.KnowledgeBase,
		Grants:        value.Grants,
		CanManage:     value.CanManage,
		CanDelete:     value.CanDelete,
		IndexProgress: value.IndexProgress,
	}
}

type documentSummaryDTO struct {
	ID                  string                       `json:"id"`
	KnowledgeBaseID     string                       `json:"knowledgeBaseId"`
	FolderPath          string                       `json:"folderPath,omitempty"`
	Title               string                       `json:"title"`
	Kind                knowledge.DocumentKind       `json:"kind"`
	SourceKind          knowledge.DocumentSourceKind `json:"sourceKind"`
	ContentType         string                       `json:"contentType"`
	Revision            uint64                       `json:"revision"`
	CurrentRevisionID   string                       `json:"currentRevisionId,omitempty"`
	DraftRevision       uint64                       `json:"draftRevision"`
	PublishedRevisionID string                       `json:"publishedRevisionId,omitempty"`
	DraftDirty          bool                         `json:"draftDirty"`
	CanDownloadRawFile  bool                         `json:"canDownloadRawFile"`
	IndexStatus         string                       `json:"indexStatus"`
	Indexing            *knowledge.DocumentIndexing  `json:"indexing,omitempty"`
	UpdatedBy           string                       `json:"updatedBy"`
	UpdatedAt           any                          `json:"updatedAt"`
}

func documentSummary(value knowledge.DocumentSummary) documentSummaryDTO {
	folderPath := path.Dir(value.Path)
	if folderPath == "." {
		folderPath = ""
	}
	return documentSummaryDTO{Revision: value.Revision, CurrentRevisionID: value.CurrentRevisionID, ID: value.ID, KnowledgeBaseID: value.KnowledgeBaseID, FolderPath: folderPath, Title: value.Title, Kind: value.Kind, SourceKind: value.SourceKind, ContentType: value.ContentType, DraftRevision: value.DraftRevision, PublishedRevisionID: value.PublishedRevisionID, DraftDirty: value.DraftDirty, CanDownloadRawFile: value.CanDownloadRawFile, IndexStatus: value.IndexStatus, Indexing: value.Indexing, UpdatedBy: value.UpdatedBy, UpdatedAt: value.UpdatedAt}
}

func documentSummaries(values []knowledge.DocumentSummary) []documentSummaryDTO {
	result := make([]documentSummaryDTO, 0, len(values))
	for _, value := range values {
		result = append(result, documentSummary(value))
	}
	return result
}

type documentDetailDTO struct {
	documentSummaryDTO
	Content   string `json:"content"`
	CanManage bool   `json:"canManage"`
}

func documentDetail(value knowledge.DocumentDetail) documentDetailDTO {
	return documentDetailDTO{documentSummaryDTO: documentSummary(value.DocumentSummary), Content: value.Content, CanManage: value.CanManage}
}
