package knowledge

import (
	"context"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// PlatformKnowledgeOverview 统计活跃知识库及未归档文章的当前原文，不含附件、历史版本或索引。
// 文本原文的大小是 UTF-8 字节数；PDF 等非文本文章使用其原始文件字节数。
type PlatformKnowledgeOverview struct {
	KnowledgeBaseCount int       `json:"knowledgeBaseCount"`
	ArticleCount       int       `json:"articleCount"`
	ArticleBytes       int64     `json:"articleBytes"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

// PlatformKnowledgeBaseSummary 是管理员全平台目录，包含空库和个人范围库。
type PlatformKnowledgeBaseSummary struct {
	KnowledgeBase KnowledgeBase `json:"knowledgeBase"`
	WorkspaceName string        `json:"workspaceName"`
	ArticleCount  int           `json:"articleCount"`
	ArticleBytes  int64         `json:"articleBytes"`
	UpdatedAt     time.Time     `json:"updatedAt"`
}

// PlatformKnowledgeArticle 不暴露私有存储对象键；索引状态来自已保存版本，未伪造实时健康。
type PlatformKnowledgeArticle struct {
	ID              string             `json:"id"`
	KnowledgeBaseID string             `json:"knowledgeBaseId"`
	Title           string             `json:"title"`
	SourceKind      DocumentSourceKind `json:"sourceKind"`
	ContentType     string             `json:"contentType"`
	IndexStatus     string             `json:"indexStatus"`
	UpdatedAt       time.Time          `json:"updatedAt"`
	Bytes           int64              `json:"bytes"`
}

// PlatformKnowledgeArticleDetail 只把合法 UTF-8 文本当正文返回；其他原文通过受权端点下载。
type PlatformKnowledgeArticleDetail struct {
	PlatformKnowledgeArticle
	Content          string `json:"content"`
	PreviewAvailable bool   `json:"previewAvailable"`
}

// PlatformKnowledgeQuery 的排序在筛选后、分页前执行；空排序按最近更新时间排列。
type PlatformKnowledgeQuery struct {
	Query, WorkspaceID, Scope, Sort string
	Page, Size                      int
}

func requireKnowledgePlatformAdmin(principal Principal) error {
	if strings.TrimSpace(principal.SubjectID) == "" || !principal.SystemAdmin {
		return ErrForbidden
	}
	return nil
}

func (s *Service) platformWorkspaceNames(ctx context.Context) (map[string]string, error) {
	if s.workspaceNames == nil {
		return map[string]string{}, nil
	}
	return s.workspaceNames(ctx)
}

// PlatformOverview 返回真正全量统计；底层元数据或原文读取失败时返回错误，不返回假零值。
func (s *Service) PlatformOverview(ctx context.Context, principal Principal) (PlatformKnowledgeOverview, error) {
	values, err := s.platformKnowledgeBases(ctx, principal)
	if err != nil {
		return PlatformKnowledgeOverview{}, err
	}
	result := PlatformKnowledgeOverview{KnowledgeBaseCount: len(values), UpdatedAt: s.now().UTC()}
	for _, value := range values {
		result.ArticleCount += value.ArticleCount
		result.ArticleBytes += value.ArticleBytes
	}
	return result, nil
}

// PlatformBases 只允许平台管理员检索全平台活跃目录，普通可访问目录不参与此查询。
func (s *Service) PlatformBases(ctx context.Context, principal Principal, query PlatformKnowledgeQuery) ([]PlatformKnowledgeBaseSummary, int, error) {
	if err := validatePlatformKnowledgeQuery(query, true); err != nil {
		return nil, 0, err
	}
	values, err := s.platformKnowledgeBases(ctx, principal)
	if err != nil {
		return nil, 0, err
	}
	filtered := []PlatformKnowledgeBaseSummary{}
	needle := strings.ToLower(strings.TrimSpace(query.Query))
	for _, value := range values {
		base := value.KnowledgeBase
		if query.WorkspaceID != "" && base.OwnerWorkspaceID != query.WorkspaceID || query.Scope != "" && string(base.Scope) != query.Scope {
			continue
		}
		if strings.Contains(strings.ToLower(base.Name+" "+base.Description+" "+value.WorkspaceName), needle) {
			filtered = append(filtered, value)
		}
	}
	sortPlatformBases(filtered, query.Sort)
	start, end := pageWindow(len(filtered), query.Page, query.Size)
	return filtered[start:end], len(filtered), nil
}

func validatePlatformKnowledgeQuery(query PlatformKnowledgeQuery, bases bool) error {
	if query.Page < 1 || query.Size < 1 || query.Size > 100 {
		return ErrInvalid
	}
	if len(query.Query) > 1000 {
		return ErrInvalid
	}
	if !slices.Contains([]string{"", "self", "workspace", "public"}, query.Scope) {
		return ErrInvalid
	}
	orders := []string{"", "updated", "name", "bytes"}
	if bases {
		orders = append(orders, "articles")
	}
	if !slices.Contains(orders, query.Sort) {
		return ErrInvalid
	}
	return nil
}

func sortPlatformBases(values []PlatformKnowledgeBaseSummary, order string) {
	sort.SliceStable(values, func(i, j int) bool {
		a, b := values[i], values[j]
		switch order {
		case "name":
			return a.KnowledgeBase.Name < b.KnowledgeBase.Name
		case "bytes":
			if a.ArticleBytes != b.ArticleBytes {
				return a.ArticleBytes > b.ArticleBytes
			}
		case "articles":
			if a.ArticleCount != b.ArticleCount {
				return a.ArticleCount > b.ArticleCount
			}
		default:
			if !a.UpdatedAt.Equal(b.UpdatedAt) {
				return a.UpdatedAt.After(b.UpdatedAt)
			}
		}
		return a.KnowledgeBase.ID < b.KnowledgeBase.ID
	})
}

func (s *Service) platformKnowledgeBases(ctx context.Context, principal Principal) ([]PlatformKnowledgeBaseSummary, error) {
	if err := requireKnowledgePlatformAdmin(principal); err != nil {
		return nil, err
	}
	bases, err := s.repository.ListKnowledgeBases(ctx)
	if err != nil {
		return nil, err
	}
	names, err := s.platformWorkspaceNames(ctx)
	if err != nil {
		return nil, err
	}
	values := []PlatformKnowledgeBaseSummary{}
	for _, base := range bases {
		if base.Status != KnowledgeBaseActive {
			continue
		}
		value, summaryErr := s.platformBaseSummary(ctx, base, names[base.OwnerWorkspaceID])
		if summaryErr != nil {
			return nil, summaryErr
		}
		values = append(values, value)
	}
	return values, nil
}

// PlatformBase 支持刷新或深链直接进入单库管理，不依赖前一页面的内存目录。
func (s *Service) PlatformBase(ctx context.Context, principal Principal, id string) (PlatformKnowledgeBaseSummary, error) {
	base, err := s.platformBase(ctx, principal, id)
	if err != nil {
		return PlatformKnowledgeBaseSummary{}, err
	}
	names, err := s.platformWorkspaceNames(ctx)
	if err != nil {
		return PlatformKnowledgeBaseSummary{}, err
	}
	return s.platformBaseSummary(ctx, base, names[base.OwnerWorkspaceID])
}

func (s *Service) platformBase(ctx context.Context, principal Principal, id string) (KnowledgeBase, error) {
	if err := requireKnowledgePlatformAdmin(principal); err != nil {
		return KnowledgeBase{}, err
	}
	base, err := s.repository.GetKnowledgeBase(ctx, strings.TrimSpace(id))
	if err != nil {
		return KnowledgeBase{}, err
	}
	if base.Status != KnowledgeBaseActive {
		return KnowledgeBase{}, ErrNotFound
	}
	return base, nil
}

func (s *Service) platformBaseSummary(ctx context.Context, base KnowledgeBase, name string) (PlatformKnowledgeBaseSummary, error) {
	articles, err := s.platformArticles(ctx, base)
	if err != nil {
		return PlatformKnowledgeBaseSummary{}, err
	}
	base.Embedding = nil
	result := PlatformKnowledgeBaseSummary{KnowledgeBase: base, WorkspaceName: name, ArticleCount: len(articles), UpdatedAt: base.UpdatedAt}
	for _, article := range articles {
		result.ArticleBytes += article.Bytes
		if article.UpdatedAt.After(result.UpdatedAt) {
			result.UpdatedAt = article.UpdatedAt
		}
	}
	return result, nil
}

func (s *Service) platformArticles(ctx context.Context, base KnowledgeBase) ([]PlatformKnowledgeArticle, error) {
	documents, err := s.repository.ListWorkspaceDocuments(ctx, base.ID)
	if err != nil {
		return nil, err
	}
	values := make([]PlatformKnowledgeArticle, len(documents))
	err = forEachBounded(ctx, len(documents), func(ctx context.Context, index int) error {
		document := documents[index]
		if document.Kind != DocumentKindDocument || document.ArchivedAt != nil {
			return nil
		}
		size, statErr := s.platformSourceBytes(ctx, base, document)
		if statErr != nil {
			return statErr
		}
		values[index] = platformArticleMetadata(document, size)
		return nil
	})
	if err != nil {
		return nil, err
	}
	articles := []PlatformKnowledgeArticle{}
	for _, value := range values {
		if value.ID != "" {
			articles = append(articles, value)
		}
	}
	return articles, nil
}

func platformArticleMetadata(document Document, size int64) PlatformKnowledgeArticle {
	sourceKind := document.SourceKind
	if sourceKind == "" {
		sourceKind = DocumentSourceUnknown
	}
	return PlatformKnowledgeArticle{ID: document.ID, KnowledgeBaseID: document.KnowledgeBaseID, Title: document.Title, SourceKind: sourceKind, ContentType: document.ContentType, IndexStatus: "unknown", UpdatedAt: document.UpdatedAt, Bytes: size}
}

type sourceBytesRepository interface {
	SetDocumentSourceBytes(context.Context, Document, int64) error
}

func (s *Service) platformSourceBytes(ctx context.Context, base KnowledgeBase, document Document) (int64, error) {
	if document.SourceBytes != nil {
		if *document.SourceBytes < 0 {
			return 0, ErrInvalid
		}
		return *document.SourceBytes, nil
	}
	backend, ok := s.backend.(DocumentSourceStatBackend)
	if !ok {
		return 0, ErrBackendUnavailable
	}
	if !strings.Contains(document.DraftSource.ObjectKey, "/knowledge/"+document.ID+"/") {
		return 0, ErrForbidden
	}
	size, err := backend.StatDocumentSource(ctx, BackendTarget{OrganizationID: base.OrganizationID}, document.DraftSource)
	if err != nil {
		return 0, fmt.Errorf("%w: stat article source: %w", ErrBackendUnavailable, err)
	}
	if size < 0 {
		return 0, ErrBackendUnavailable
	}
	if repository, supported := s.repository.(sourceBytesRepository); supported {
		if err = repository.SetDocumentSourceBytes(ctx, document, size); err != nil {
			return 0, err
		}
	}
	return size, nil
}

type currentRevisionRepository interface {
	ListCurrentDocumentRevisions(context.Context, string) (map[string]DocumentRevision, error)
}

func (s *Service) platformArticleStatuses(ctx context.Context, baseID string, articles []PlatformKnowledgeArticle) error {
	if len(articles) == 0 {
		return nil
	}
	documents, err := s.repository.ListWorkspaceDocuments(ctx, baseID)
	if err != nil {
		return err
	}
	revisions, err := s.platformCurrentRevisions(ctx, baseID)
	if err != nil {
		return err
	}
	byID := map[string]Document{}
	for _, document := range documents {
		byID[document.ID] = document
	}
	for index := range articles {
		document, exists := byID[articles[index].ID]
		if !exists {
			return ErrConflict
		}
		id := document.PendingPublishedRevisionID
		if id == "" {
			id = document.PublishedRevisionID
		}
		if id == "" {
			articles[index].IndexStatus = "unpublished"
			continue
		}
		revision, found := revisions[id]
		if !found {
			return ErrConflict
		}
		articles[index].IndexStatus = publicIndexStatus(revision.Status)
	}
	return nil
}

func (s *Service) platformCurrentRevisions(ctx context.Context, baseID string) (map[string]DocumentRevision, error) {
	if repository, ok := s.repository.(currentRevisionRepository); ok {
		return repository.ListCurrentDocumentRevisions(ctx, baseID)
	}
	return s.repository.ListPublishedDocumentRevisions(ctx, baseID)
}

func (s *Service) platformArticleSource(ctx context.Context, base KnowledgeBase, document Document) ([]byte, error) {
	backend, ok := s.backend.(DocumentWorkspaceBackend)
	if !ok {
		return nil, ErrBackendUnavailable
	}
	if !strings.Contains(document.DraftSource.ObjectKey, "/knowledge/"+document.ID+"/") {
		return nil, ErrForbidden
	}
	content, err := backend.ReadDocumentSource(ctx, BackendTarget{OrganizationID: base.OrganizationID}, document.DraftSource)
	if err != nil {
		return nil, fmt.Errorf("%w: read article source: %w", ErrBackendUnavailable, err)
	}
	return content, nil
}

// PlatformArticles 只返回当前文章的元数据；正文与二进制原文另走独立受权读取。
func (s *Service) PlatformArticles(ctx context.Context, principal Principal, id string, query PlatformKnowledgeQuery) ([]PlatformKnowledgeArticle, int, error) {
	if err := validatePlatformKnowledgeQuery(query, false); err != nil {
		return nil, 0, err
	}
	base, err := s.platformBase(ctx, principal, id)
	if err != nil {
		return nil, 0, err
	}
	values, err := s.platformArticles(ctx, base)
	if err != nil {
		return nil, 0, err
	}
	filtered := filterAndSortPlatformArticles(values, query)
	start, end := pageWindow(len(filtered), query.Page, query.Size)
	page := filtered[start:end]
	if err = s.platformArticleStatuses(ctx, base.ID, page); err != nil {
		return nil, 0, err
	}
	return page, len(filtered), nil
}

// PlatformArticle 返回当前保存的文章正文；不存在、已归档或附件身份均返回 NotFound。
func (s *Service) PlatformArticle(ctx context.Context, principal Principal, baseID, documentID string) (PlatformKnowledgeArticleDetail, error) {
	base, document, err := s.platformDocument(ctx, principal, baseID, documentID)
	if err != nil {
		return PlatformKnowledgeArticleDetail{}, err
	}
	content, err := s.platformArticleSource(ctx, base, document)
	if err != nil {
		return PlatformKnowledgeArticleDetail{}, err
	}
	summary := platformArticleMetadata(document, int64(len(content)))
	rows := []PlatformKnowledgeArticle{summary}
	if err = s.platformArticleStatuses(ctx, base.ID, rows); err != nil {
		return PlatformKnowledgeArticleDetail{}, err
	}
	summary = rows[0]
	result := PlatformKnowledgeArticleDetail{PlatformKnowledgeArticle: summary, PreviewAvailable: strings.HasPrefix(document.ContentType, "text/") && utf8.Valid(content)}
	if result.PreviewAvailable {
		result.Content = string(content)
	}
	return result, nil
}

func (s *Service) platformDocument(ctx context.Context, principal Principal, baseID, documentID string) (KnowledgeBase, Document, error) {
	base, err := s.platformBase(ctx, principal, baseID)
	if err != nil {
		return KnowledgeBase{}, Document{}, err
	}
	document, err := s.repository.GetDocument(ctx, strings.TrimSpace(documentID))
	if err != nil {
		return KnowledgeBase{}, Document{}, err
	}
	if document.KnowledgeBaseID != base.ID || document.ArchivedAt != nil || document.Kind != DocumentKindDocument {
		return KnowledgeBase{}, Document{}, ErrNotFound
	}
	return base, document, nil
}

// PlatformArticleContent 通过同一平台管理员边界提供原文，存储键和存储凭据不出控制面。
func (s *Service) PlatformArticleContent(ctx context.Context, principal Principal, baseID, documentID string) (AssetContent, error) {
	base, document, err := s.platformDocument(ctx, principal, baseID, documentID)
	if err != nil {
		return AssetContent{}, err
	}
	content, err := s.platformArticleSource(ctx, base, document)
	if err != nil {
		return AssetContent{}, err
	}
	return AssetContent{Content: content, ContentType: document.ContentType, FileName: path.Base(document.Path)}, nil
}

func filterAndSortPlatformArticles(values []PlatformKnowledgeArticle, query PlatformKnowledgeQuery) []PlatformKnowledgeArticle {
	filtered := []PlatformKnowledgeArticle{}
	needle := strings.ToLower(strings.TrimSpace(query.Query))
	for _, value := range values {
		if strings.Contains(strings.ToLower(value.Title+" "+string(value.SourceKind)), needle) {
			filtered = append(filtered, value)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		if query.Sort == "name" {
			return a.Title < b.Title
		}
		if query.Sort == "bytes" && a.Bytes != b.Bytes {
			return a.Bytes > b.Bytes
		}
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			return a.UpdatedAt.After(b.UpdatedAt)
		}
		return a.ID < b.ID
	})
	return filtered
}
