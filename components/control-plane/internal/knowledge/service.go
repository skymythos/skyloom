package knowledge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/google/uuid"
)

type GatewayModelResolver interface {
	GetAdmin(context.Context, string) (llmgateway.Gateway, error)
	GetEmbeddingAdmin(context.Context, string) (llmgateway.Gateway, error)
	ResolveWorkspaceModel(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error)
}

type Config struct {
	Repository            Repository
	Backend               Backend
	Cipher                Cipher
	ValidateWorkspace     func(context.Context, string) error
	WorkspaceOrganization func(context.Context, string) (string, error)
	WorkspaceNames        func(context.Context) (map[string]string, error)
	Now                   func() time.Time
	GatewayModels         GatewayModelResolver
}

type Service struct {
	qualityMu             sync.RWMutex
	quality               QualityRuntime
	qualityFlushMu        sync.Mutex
	qualitySnapshotAt     time.Time
	repository            Repository
	backend               Backend
	cipher                Cipher
	validateWorkspace     func(context.Context, string) error
	workspaceOrganization func(context.Context, string) (string, error)
	workspaceNames        func(context.Context) (map[string]string, error)
	now                   func() time.Time
	gatewayModels         GatewayModelResolver
}

func New(config Config) (*Service, error) {
	if config.Repository == nil || config.Backend == nil || config.Cipher == nil {
		return nil, ErrInvalid
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Service{repository: config.Repository, backend: config.Backend, cipher: config.Cipher, validateWorkspace: config.ValidateWorkspace, workspaceOrganization: config.WorkspaceOrganization, workspaceNames: config.WorkspaceNames, now: config.Now, gatewayModels: config.GatewayModels}, nil
}

type ConfigureOrganizationRuntimeRequest struct {
	OrganizationID   string `json:"organizationId"`
	BaseURL          string `json:"baseUrl"`
	APIKey           string `json:"apiKey,omitempty"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

func (s *Service) ConfigureOrganizationRuntime(ctx context.Context, principal Principal, request ConfigureOrganizationRuntimeRequest) (OrganizationRuntimeBinding, error) {
	request.OrganizationID = strings.TrimSpace(request.OrganizationID)
	request.BaseURL = strings.TrimRight(strings.TrimSpace(request.BaseURL), "/")
	parsed, err := url.Parse(request.BaseURL)
	if request.OrganizationID == "" || err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return OrganizationRuntimeBinding{}, ErrInvalid
	}
	if !principal.SystemAdmin && !principal.PlatformOperator {
		return OrganizationRuntimeBinding{}, ErrForbidden
	}
	credential := RuntimeCredential{}
	if request.ExpectedRevision > 0 {
		_, credential, err = s.repository.GetOrganizationRuntime(ctx, request.OrganizationID)
		if err != nil {
			return OrganizationRuntimeBinding{}, err
		}
	}
	if strings.TrimSpace(request.APIKey) != "" {
		ciphertext, wrapErr := s.cipher.Wrap(ctx, []byte(request.APIKey), runtimeCredentialAAD(request.OrganizationID))
		if wrapErr != nil {
			return OrganizationRuntimeBinding{}, wrapErr
		}
		credential.APIKey = SecretEnvelope{Ciphertext: ciphertext, KeyVersion: s.cipher.Version()}
	}
	if credential.APIKey.Ciphertext == "" {
		return OrganizationRuntimeBinding{}, ErrInvalid
	}
	now := s.now().UTC()
	saved, err := s.repository.SaveOrganizationRuntime(ctx, OrganizationRuntimeBinding{OrganizationID: request.OrganizationID, BaseURL: request.BaseURL, UpdatedBy: principal.SubjectID, UpdatedAt: now}, credential, request.ExpectedRevision)
	if err != nil {
		return OrganizationRuntimeBinding{}, err
	}
	return saved, nil
}

func (s *Service) GetOrganizationRuntime(ctx context.Context, principal Principal, organizationID string) (OrganizationRuntimeBinding, error) {
	if (!principal.SystemAdmin && !principal.PlatformOperator) || strings.TrimSpace(organizationID) == "" {
		return OrganizationRuntimeBinding{}, ErrForbidden
	}
	binding, _, err := s.repository.GetOrganizationRuntime(ctx, organizationID)
	return binding, err
}

type CreateKnowledgeBaseRequest struct {
	OwnerWorkspaceID string         `json:"ownerWorkspaceId"`
	Scope            KnowledgeScope `json:"scope,omitempty"`
	ProjectID        string         `json:"projectId,omitempty"`
	Name             string         `json:"name"`
	Description      string         `json:"description,omitempty"`
}

func (s *Service) CreateKnowledgeBase(ctx context.Context, principal Principal, request CreateKnowledgeBaseRequest) (KnowledgeBase, error) {
	request.OwnerWorkspaceID = strings.TrimSpace(request.OwnerWorkspaceID)
	request.Name = strings.TrimSpace(request.Name)
	if request.OwnerWorkspaceID == "" || request.Name == "" {
		return KnowledgeBase{}, ErrInvalid
	}
	if request.Scope == "" {
		request.Scope = KnowledgeScopeWorkspace
	}
	if request.Scope != KnowledgeScopeWorkspace && request.Scope != KnowledgeScopePublic {
		return KnowledgeBase{}, ErrInvalid
	}
	if !principal.SystemAdmin && !principal.CanWriteWorkspace(request.OwnerWorkspaceID) {
		return KnowledgeBase{}, ErrForbidden
	}
	if err := s.requireWorkspace(ctx, request.OwnerWorkspaceID); err != nil {
		return KnowledgeBase{}, err
	}
	organizationID := principal.OrganizationForWorkspace(request.OwnerWorkspaceID)
	if organizationID == "" && s.workspaceOrganization != nil {
		resolvedOrganizationID, err := s.workspaceOrganization(ctx, request.OwnerWorkspaceID)
		if err != nil {
			return KnowledgeBase{}, err
		}
		organizationID = resolvedOrganizationID
	}
	if organizationID == "" {
		organizationID = "default"
	}
	if !principal.SystemAdmin && len(principal.OrganizationIDs) > 0 && !principal.CanAccessOrganization(organizationID) {
		return KnowledgeBase{}, ErrForbidden
	}
	target, err := s.backendTargetForOrganization(ctx, organizationID)
	if err != nil {
		return KnowledgeBase{}, err
	}
	embedding, err := s.freezePlatformEmbedding(ctx, request.OwnerWorkspaceID)
	if err != nil {
		return KnowledgeBase{}, err
	}
	knowledgeBaseID := uuid.NewString()
	ownerID := request.OwnerWorkspaceID
	namespace := knowledgeNamespace(knowledgeBaseID)
	target.OrganizationID, target.Namespace = organizationID, namespace
	target.KnowledgeBaseID, target.Scope, target.OwnerID, target.WorkspaceID = canonicalKnowledgeBaseID(knowledgeBaseID), request.Scope, ownerID, request.OwnerWorkspaceID
	draft, err := s.backend.CreateDraft(ctx, target, CreateDraftRequest{Embedding: namespaceEmbedding(namespace, embedding), Namespace: namespace, Scope: request.Scope, OwnerID: ownerID, WorkspaceID: request.OwnerWorkspaceID, Name: request.Name, Description: request.Description})
	if err != nil {
		return KnowledgeBase{}, err
	}
	now := s.now().UTC()
	value := KnowledgeBase{Embedding: embedding, ID: knowledgeBaseID, OrganizationID: organizationID, OwnerWorkspaceID: request.OwnerWorkspaceID, Scope: request.Scope, ProjectID: strings.TrimSpace(request.ProjectID), Name: request.Name, Description: strings.TrimSpace(request.Description), DraftBackendKBID: draft.ID, Status: KnowledgeBaseActive, Revision: 1, CreatedBy: principal.SubjectID, CreatedAt: now, UpdatedBy: principal.SubjectID, UpdatedAt: now}
	if err = s.repository.CreateKnowledgeBase(ctx, value); err != nil {
		_ = s.backend.DeleteKnowledgeBase(ctx, target, draft.ID)
		return KnowledgeBase{}, err
	}
	return value, nil
}

func knowledgeNamespace(knowledgeBaseID string) string {
	return "kb_" + canonicalKnowledgeBaseID(knowledgeBaseID)
}

type CreateManualDocumentInput struct {
	KnowledgeBaseID string `json:"knowledgeBaseId"`
	Title           string `json:"title"`
	Content         string `json:"content"`
}

type ImportExternalDocumentInput struct {
	WorkspaceID        string
	ProjectID          string
	Provider           string
	ExternalDocumentID string
	Title              string
	Markdown           string
	SHA256             string
}

type ArchiveExternalDocumentInput struct {
	WorkspaceID        string
	ProjectID          string
	Provider           string
	ExternalDocumentID string
}

func (s *Service) ArchiveExternalDocument(ctx context.Context, principal Principal, request ArchiveExternalDocumentInput) error {
	request.WorkspaceID, request.ProjectID, request.Provider, request.ExternalDocumentID = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ProjectID), strings.ToLower(strings.TrimSpace(request.Provider)), strings.TrimSpace(request.ExternalDocumentID)
	if request.WorkspaceID == "" || request.ProjectID == "" || request.Provider == "" || request.ExternalDocumentID == "" || (!principal.SystemAdmin && !principal.CanAdminWorkspace(request.WorkspaceID)) {
		return ErrForbidden
	}
	current, err := s.repository.GetExternalDocument(ctx, request.WorkspaceID, request.ProjectID, request.Provider, request.ExternalDocumentID)
	if err != nil {
		return err
	}
	base, err := s.projectKnowledgeBase(ctx, request.WorkspaceID, request.ProjectID)
	if err != nil {
		return err
	}
	target, err := s.backendTargetForBase(ctx, base, CredentialIngest)
	if err != nil {
		return err
	}
	deleter, ok := s.backend.(CurrentDocumentDeleter)
	if !ok {
		return ErrBackendUnavailable
	}
	if err = deleter.DeleteCurrentDocument(ctx, target, current.BackendDocumentID); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	expected := current.Revision
	current.ContentSHA256, current.UpdatedAt = "", s.now().UTC()
	return s.repository.SaveExternalDocument(ctx, current, expected)
}

func (s *Service) ImportExternalDocument(ctx context.Context, principal Principal, request ImportExternalDocumentInput) (ExternalImportResult, error) {
	request.WorkspaceID, request.ProjectID, request.Provider, request.ExternalDocumentID = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ProjectID), strings.ToLower(strings.TrimSpace(request.Provider)), strings.TrimSpace(request.ExternalDocumentID)
	request.Title, request.Markdown, request.SHA256 = strings.TrimSpace(request.Title), strings.TrimSpace(request.Markdown), strings.ToLower(strings.TrimSpace(request.SHA256))
	if request.WorkspaceID == "" || request.ProjectID == "" || request.Provider == "" || request.ExternalDocumentID == "" || request.Title == "" || request.Markdown == "" || len(request.SHA256) != 64 {
		return ExternalImportResult{}, ErrInvalid
	}
	if _, err := hex.DecodeString(request.SHA256); err != nil {
		return ExternalImportResult{}, ErrInvalid
	}
	if !principal.SystemAdmin && !principal.CanAdminWorkspace(request.WorkspaceID) {
		return ExternalImportResult{}, ErrForbidden
	}
	if err := s.requireWorkspace(ctx, request.WorkspaceID); err != nil {
		return ExternalImportResult{}, err
	}
	current, err := s.repository.GetExternalDocument(ctx, request.WorkspaceID, request.ProjectID, request.Provider, request.ExternalDocumentID)
	if err == nil && current.ContentSHA256 == request.SHA256 {
		return ExternalImportResult{Status: ExternalImportUnchanged, PageID: current.BackendDocumentID, Revision: current.Revision}, nil
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return ExternalImportResult{}, err
	}
	base, err := s.projectKnowledgeBase(ctx, request.WorkspaceID, request.ProjectID)
	if errors.Is(err, ErrNotFound) {
		base, err = s.CreateKnowledgeBase(ctx, principal, CreateKnowledgeBaseRequest{OwnerWorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, Name: "Project " + request.ProjectID, Description: "External documents synchronized through Skymythos Connectors."})
	}
	if err != nil {
		return ExternalImportResult{}, err
	}
	target, err := s.backendTargetForBase(ctx, base, CredentialIngest)
	if err != nil {
		return ExternalImportResult{}, err
	}
	if current.Revision == 0 {
		document, createErr := s.backend.CreateManualDocument(ctx, target, base.DraftBackendKBID, CreateManualDocumentRequest{Title: request.Title, Content: request.Markdown})
		if createErr != nil {
			return ExternalImportResult{}, createErr
		}
		current = ExternalDocumentBinding{WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, Provider: request.Provider, ExternalDocumentID: request.ExternalDocumentID, KnowledgeBaseID: base.ID, BackendDocumentID: document.ID, ContentSHA256: request.SHA256, UpdatedAt: s.now().UTC()}
		if err = s.repository.SaveExternalDocument(ctx, current, 0); err != nil {
			return ExternalImportResult{}, err
		}
		return ExternalImportResult{Status: ExternalImportCreated, PageID: document.ID, Revision: 1}, nil
	}
	document, err := s.backend.UpdateManualDocument(ctx, target, current.BackendDocumentID, CreateManualDocumentRequest{Title: request.Title, Content: request.Markdown})
	if errors.Is(err, ErrNotFound) {
		document, err = s.backend.CreateManualDocument(ctx, target, base.DraftBackendKBID, CreateManualDocumentRequest{Title: request.Title, Content: request.Markdown})
	}
	if err != nil {
		return ExternalImportResult{}, err
	}
	expected := current.Revision
	current.KnowledgeBaseID, current.BackendDocumentID, current.ContentSHA256, current.UpdatedAt = base.ID, document.ID, request.SHA256, s.now().UTC()
	if err = s.repository.SaveExternalDocument(ctx, current, expected); err != nil {
		return ExternalImportResult{}, err
	}
	return ExternalImportResult{Status: ExternalImportUpdated, PageID: document.ID, Revision: expected + 1}, nil
}

func (s *Service) projectKnowledgeBase(ctx context.Context, workspaceID, projectID string) (KnowledgeBase, error) {
	bases, err := s.repository.ListKnowledgeBases(ctx)
	if err != nil {
		return KnowledgeBase{}, err
	}
	for _, base := range bases {
		if base.OwnerWorkspaceID == workspaceID && base.ProjectID == projectID && base.Status == KnowledgeBaseActive {
			return base, nil
		}
	}
	return KnowledgeBase{}, ErrNotFound
}

func (s *Service) CreateManualDocument(ctx context.Context, principal Principal, request CreateManualDocumentInput) (BackendDocument, error) {
	request.Title, request.Content = strings.TrimSpace(request.Title), strings.TrimSpace(request.Content)
	if request.Title == "" || request.Content == "" {
		return BackendDocument{}, ErrInvalid
	}
	base, err := s.requireKnowledgeEditor(ctx, principal, request.KnowledgeBaseID)
	if err != nil {
		return BackendDocument{}, err
	}
	if base.Status != KnowledgeBaseActive {
		return BackendDocument{}, ErrConflict
	}
	target, err := s.backendTargetForBase(ctx, base, CredentialIngest)
	if err != nil {
		return BackendDocument{}, err
	}
	document, err := s.backend.CreateManualDocument(ctx, target, base.DraftBackendKBID, CreateManualDocumentRequest{Title: request.Title, Content: request.Content})
	if err != nil {
		return BackendDocument{}, err
	}
	base.UpdatedAt, base.UpdatedBy = s.now().UTC(), principal.SubjectID
	if err = s.repository.UpdateKnowledgeBase(ctx, base, base.Revision); err != nil {
		return BackendDocument{}, err
	}
	return document, nil
}

type ManualDocument struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	ParseStatus string `json:"parseStatus"`
	Source      string `json:"source,omitempty"`
	FileType    string `json:"fileType,omitempty"`
	Content     string `json:"content"`
}

type UpdateManualDocumentInput struct {
	KnowledgeBaseID string `json:"knowledgeBaseId"`
	DocumentID      string `json:"documentId"`
	Title           string `json:"title"`
	Content         string `json:"content"`
}

func (s *Service) GetManualDocument(ctx context.Context, principal Principal, knowledgeBaseID, documentID string) (ManualDocument, error) {
	_, document, target, err := s.requireEditableManualDocument(ctx, principal, knowledgeBaseID, documentID)
	if err != nil {
		return ManualDocument{}, err
	}
	content, err := s.backend.ReadDocumentContent(ctx, target, document.ID)
	if err != nil {
		return ManualDocument{}, err
	}
	return ManualDocument{ID: document.ID, Title: document.Title, ParseStatus: document.ParseStatus, Source: document.Source, FileType: document.FileType, Content: content}, nil
}

func (s *Service) UpdateManualDocument(ctx context.Context, principal Principal, request UpdateManualDocumentInput) (BackendDocument, error) {
	request.KnowledgeBaseID, request.DocumentID = strings.TrimSpace(request.KnowledgeBaseID), strings.TrimSpace(request.DocumentID)
	request.Title, request.Content = strings.TrimSpace(request.Title), strings.TrimSpace(request.Content)
	if request.KnowledgeBaseID == "" || request.DocumentID == "" || request.Title == "" || request.Content == "" || len(request.Content) > 8<<20 {
		return BackendDocument{}, ErrInvalid
	}
	base, document, _, err := s.requireEditableManualDocument(ctx, principal, request.KnowledgeBaseID, request.DocumentID)
	if err != nil {
		return BackendDocument{}, err
	}
	target, err := s.backendTargetForBase(ctx, base, CredentialIngest)
	if err != nil {
		return BackendDocument{}, err
	}
	target.OrganizationID, target.Namespace = base.OrganizationID, base.DraftBackendKBID
	updated, err := s.backend.UpdateManualDocument(ctx, target, document.ID, CreateManualDocumentRequest{Title: request.Title, Content: request.Content})
	if err != nil {
		return BackendDocument{}, err
	}
	base.UpdatedAt, base.UpdatedBy = s.now().UTC(), principal.SubjectID
	if err = s.repository.UpdateKnowledgeBase(ctx, base, base.Revision); err != nil {
		return BackendDocument{}, err
	}
	return updated, nil
}

func (s *Service) requireEditableManualDocument(ctx context.Context, principal Principal, knowledgeBaseID, documentID string) (KnowledgeBase, BackendDocument, BackendTarget, error) {
	knowledgeBaseID, documentID = strings.TrimSpace(knowledgeBaseID), strings.TrimSpace(documentID)
	if knowledgeBaseID == "" || documentID == "" {
		return KnowledgeBase{}, BackendDocument{}, BackendTarget{}, ErrInvalid
	}
	base, err := s.requireKnowledgeEditor(ctx, principal, knowledgeBaseID)
	if err != nil {
		return KnowledgeBase{}, BackendDocument{}, BackendTarget{}, err
	}
	if base.Status != KnowledgeBaseActive {
		return KnowledgeBase{}, BackendDocument{}, BackendTarget{}, ErrConflict
	}
	target, err := s.backendTargetForBase(ctx, base, CredentialRetrieve)
	if err != nil {
		return KnowledgeBase{}, BackendDocument{}, BackendTarget{}, err
	}
	target.OrganizationID, target.Namespace = base.OrganizationID, base.DraftBackendKBID
	documents, err := s.backend.ListDocuments(ctx, target, base.DraftBackendKBID)
	if err != nil {
		return KnowledgeBase{}, BackendDocument{}, BackendTarget{}, err
	}
	for _, document := range documents {
		if document.ID != documentID {
			continue
		}
		if document.KnowledgeBaseID != "" && document.KnowledgeBaseID != base.DraftBackendKBID {
			return KnowledgeBase{}, BackendDocument{}, BackendTarget{}, ErrForbidden
		}
		if document.Type != "manual" && document.Source != "manual" && document.FileType != "manual" {
			return KnowledgeBase{}, BackendDocument{}, BackendTarget{}, ErrInvalid
		}
		bound, bindingErr := s.repository.HasExternalDocumentBinding(ctx, base.ID, document.ID)
		if bindingErr != nil {
			return KnowledgeBase{}, BackendDocument{}, BackendTarget{}, bindingErr
		}
		if bound {
			return KnowledgeBase{}, BackendDocument{}, BackendTarget{}, ErrForbidden
		}
		return base, document, target, nil
	}
	return KnowledgeBase{}, BackendDocument{}, BackendTarget{}, ErrNotFound
}

type UploadDocumentInput struct {
	KnowledgeBaseID string
	FileName        string
	Path            string
	ContentType     string
	Content         []byte
}

func (s *Service) UploadDocument(ctx context.Context, principal Principal, request UploadDocumentInput) (BackendDocument, error) {
	request.KnowledgeBaseID, request.FileName = strings.TrimSpace(request.KnowledgeBaseID), strings.TrimSpace(request.FileName)
	contentType, allowed := normalizeKnowledgeUploadType(request.FileName, request.ContentType)
	if request.KnowledgeBaseID == "" || request.FileName == "" || len(request.Content) == 0 || len(request.Content) > 50<<20 || !allowed || !validateKnowledgeUploadContent(request.FileName, contentType, request.Content) {
		return BackendDocument{}, ErrInvalid
	}
	request.ContentType = contentType
	base, err := s.requireKnowledgeEditor(ctx, principal, request.KnowledgeBaseID)
	if err != nil {
		return BackendDocument{}, err
	}
	if base.Status != KnowledgeBaseActive {
		return BackendDocument{}, ErrConflict
	}
	if _, ok := s.backend.(DocumentWorkspaceBackend); ok {
		documentPath := strings.TrimSpace(request.Path)
		if documentPath == "" {
			documentPath = request.FileName
		}
		documentPath, err = normalizeDocumentPath(documentPath)
		if err != nil || filepath.Base(documentPath) != request.FileName {
			return BackendDocument{}, ErrInvalid
		}
		document, createErr := s.createUploadedDraft(ctx, principal, base, documentPath, request.ContentType, request.Content)
		if createErr != nil {
			return BackendDocument{}, createErr
		}
		return BackendDocument{ID: document.ID, KnowledgeBaseID: base.DraftBackendKBID, Type: string(document.Kind), Title: document.Title, ParseStatus: document.IndexStatus, Source: "upload", FileType: document.ContentType}, nil
	}
	target, err := s.backendTargetForBase(ctx, base, CredentialIngest)
	if err != nil {
		return BackendDocument{}, err
	}
	document, err := s.backend.UploadDocument(ctx, target, base.DraftBackendKBID, UploadDocumentRequest{FileName: request.FileName, ContentType: request.ContentType, Content: request.Content})
	if err != nil {
		return BackendDocument{}, err
	}
	base.UpdatedAt, base.UpdatedBy = s.now().UTC(), principal.SubjectID
	if err = s.repository.UpdateKnowledgeBase(ctx, base, base.Revision); err != nil {
		return BackendDocument{}, err
	}
	return document, nil
}

var knowledgeUploadTypes = map[string]string{
	"jpeg": "image/jpeg", "jpg": "image/jpeg", "markdown": "text/markdown", "md": "text/markdown",
	"pdf": "application/pdf", "png": "image/png", "txt": "text/plain", "webp": "image/webp",
	"svg": "image/svg+xml",
}

func knowledgeUploadTypeAllowed(fileName, contentType string) bool {
	_, ok := normalizeKnowledgeUploadType(fileName, contentType)
	return ok
}

func normalizeKnowledgeUploadType(fileName, contentType string) (string, bool) {
	extension := strings.TrimPrefix(strings.ToLower(filepath.Ext(strings.TrimSpace(fileName))), ".")
	expected, ok := knowledgeUploadTypes[extension]
	if !ok {
		return "", false
	}
	contentType = strings.TrimSpace(contentType)
	if contentType == "" || strings.EqualFold(contentType, "application/octet-stream") {
		return expected, true
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", false
	}
	return expected, mediaType == expected
}

func validateKnowledgeUploadContent(fileName, contentType string, content []byte) bool {
	if len(content) == 0 {
		return false
	}
	extension := strings.TrimPrefix(strings.ToLower(filepath.Ext(strings.TrimSpace(fileName))), ".")
	switch extension {
	case "md", "markdown", "txt":
		return utf8.Valid(content) && !bytes.ContainsRune(content, '\x00')
	case "pdf":
		return len(content) >= 5 && bytes.Equal(content[:5], []byte("%PDF-"))
	case "png":
		return http.DetectContentType(content) == "image/png"
	case "jpg", "jpeg":
		return http.DetectContentType(content) == "image/jpeg"
	case "webp":
		return http.DetectContentType(content) == "image/webp"
	case "svg":
		if !utf8.Valid(content) {
			return false
		}
		decoder := xml.NewDecoder(bytes.NewReader(content))
		for {
			token, err := decoder.Token()
			if err != nil {
				return false
			}
			if start, ok := token.(xml.StartElement); ok {
				return strings.EqualFold(start.Name.Local, "svg")
			}
		}
	default:
		return false
	}
}

func (s *Service) StartPublish(ctx context.Context, principal Principal, knowledgeBaseID string) (Release, error) {
	base, err := s.requireKnowledgeEditor(ctx, principal, knowledgeBaseID)
	if err != nil {
		return Release{}, err
	}
	if base.Status != KnowledgeBaseActive {
		return Release{}, ErrConflict
	}
	target, err := s.backendTargetForBase(ctx, base, CredentialManage)
	if err != nil {
		return Release{}, err
	}
	operation, err := s.backend.StartRelease(ctx, target, base.DraftBackendKBID)
	if err != nil {
		return Release{}, err
	}
	now := s.now().UTC()
	release := Release{ID: uuid.NewString(), KnowledgeBaseID: base.ID, BackendKBID: operation.TargetKBID, BackendTaskID: operation.TaskID, SourceRevision: base.Revision, Status: ReleasePublishing, PublishedBy: principal.SubjectID, CreatedAt: now}
	if err = s.repository.CreateRelease(ctx, release); err != nil {
		return Release{}, err
	}
	return release, nil
}

func (s *Service) RefreshRelease(ctx context.Context, principal Principal, releaseID string) (Release, error) {
	release, err := s.repository.GetRelease(ctx, releaseID)
	if err != nil {
		return Release{}, err
	}
	base, err := s.requireKnowledgeEditor(ctx, principal, release.KnowledgeBaseID)
	if err != nil {
		return Release{}, err
	}
	if release.Status != ReleasePublishing {
		return release, nil
	}
	target, err := s.backendTargetForBase(ctx, base, CredentialManage)
	if err != nil {
		return Release{}, err
	}
	operation, err := s.backend.GetReleaseOperation(ctx, target, release.BackendTaskID)
	if err != nil {
		return Release{}, err
	}
	switch operation.Status {
	case BackendOperationCompleted:
		if strings.TrimSpace(operation.TargetKBID) == "" {
			return Release{}, ErrBackendUnavailable
		}
		now := s.now().UTC()
		release.Status, release.BackendKBID, release.ReadyAt = ReleaseReady, operation.TargetKBID, &now
		hash := sha256.Sum256([]byte(base.ID + ":" + release.ID + ":" + operation.TargetKBID))
		release.ControlDigest = "sha256:" + hex.EncodeToString(hash[:])
		base.LatestReleaseID, base.UpdatedAt, base.UpdatedBy = release.ID, now, principal.SubjectID
		if err = s.repository.PromoteRelease(ctx, release, base, base.Revision); err != nil {
			return Release{}, err
		}
	case BackendOperationFailed:
		release.Status, release.Failure = ReleaseFailed, operation.Failure
		if err = s.repository.UpdateRelease(ctx, release); err != nil {
			return Release{}, err
		}
	}
	return release, nil
}

type SaveGrantRequest struct {
	KnowledgeBaseID string      `json:"knowledgeBaseId"`
	GranteeType     GranteeType `json:"granteeType"`
	WorkspaceID     string      `json:"workspaceId,omitempty"`
	RawFileDownload bool        `json:"rawFileDownload"`
}

func (s *Service) SaveGrant(ctx context.Context, principal Principal, request SaveGrantRequest) (Grant, error) {
	base, err := s.requireKnowledgeEditor(ctx, principal, request.KnowledgeBaseID)
	if err != nil {
		return Grant{}, err
	}
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	if request.GranteeType != GranteeWorkspace || request.WorkspaceID == "" || request.WorkspaceID == base.OwnerWorkspaceID {
		return Grant{}, ErrInvalid
	}
	if err = s.requireWorkspace(ctx, request.WorkspaceID); err != nil {
		return Grant{}, err
	}
	organizationID := principal.OrganizationForWorkspace(request.WorkspaceID)
	if organizationID == "" && s.workspaceOrganization != nil {
		organizationID, err = s.workspaceOrganization(ctx, request.WorkspaceID)
		if err != nil {
			return Grant{}, err
		}
	}
	if organizationID == "" || organizationID != base.OrganizationID {
		return Grant{}, ErrForbidden
	}
	grant := Grant{ID: uuid.NewString(), KnowledgeBaseID: base.ID, GranteeType: request.GranteeType, WorkspaceID: request.WorkspaceID, RawFileDownload: request.RawFileDownload, GrantedBy: principal.SubjectID, GrantedAt: s.now().UTC()}
	if err = s.repository.SaveGrant(ctx, grant); err != nil {
		return Grant{}, err
	}
	return grant, nil
}

func (s *Service) RevokeGrant(ctx context.Context, principal Principal, knowledgeBaseID, grantID string) error {
	if _, err := s.requireKnowledgeEditor(ctx, principal, knowledgeBaseID); err != nil {
		return err
	}
	grants, err := s.repository.ListGrants(ctx, knowledgeBaseID)
	if err != nil {
		return err
	}
	for _, grant := range grants {
		if grant.ID == grantID && grant.Active() {
			return s.repository.RevokeGrant(ctx, grantID, principal.SubjectID, s.now().UTC())
		}
	}
	return ErrNotFound
}

func (s *Service) Archive(ctx context.Context, principal Principal, knowledgeBaseID string) (KnowledgeBase, error) {
	base, err := s.requireKnowledgeDeleter(ctx, principal, knowledgeBaseID)
	if err != nil {
		return KnowledgeBase{}, err
	}
	if base.Status != KnowledgeBaseActive {
		return KnowledgeBase{}, ErrConflict
	}
	now := s.now().UTC()
	base.Status, base.UpdatedAt, base.UpdatedBy = KnowledgeBaseArchived, now, principal.SubjectID
	if err = s.repository.UpdateKnowledgeBase(ctx, base, base.Revision); err != nil {
		return KnowledgeBase{}, err
	}
	base.Revision++
	return base, nil
}

func (s *Service) Purge(ctx context.Context, principal Principal, knowledgeBaseID string) (Tombstone, error) {
	base, err := s.requireKnowledgeDeleter(ctx, principal, knowledgeBaseID)
	if err != nil {
		return Tombstone{}, err
	}
	if base.Status != KnowledgeBaseArchived {
		return Tombstone{}, ErrConflict
	}
	target, err := s.backendTargetForBase(ctx, base, CredentialManage)
	if err != nil {
		return Tombstone{}, err
	}
	releases, err := s.repository.ListReleases(ctx, base.ID)
	if err != nil {
		return Tombstone{}, err
	}
	for _, release := range releases {
		if release.BackendKBID != "" && release.Status != ReleasePurged {
			if err = s.backend.DeleteKnowledgeBase(ctx, target, release.BackendKBID); err != nil && !errors.Is(err, ErrNotFound) {
				return Tombstone{}, err
			}
		}
	}
	if err = s.backend.DeleteKnowledgeBase(ctx, target, base.DraftBackendKBID); err != nil && !errors.Is(err, ErrNotFound) {
		return Tombstone{}, err
	}
	now := s.now().UTC()
	tombstone := Tombstone{KnowledgeBaseID: base.ID, OwnerWorkspaceID: base.OwnerWorkspaceID, Name: base.Name, PurgedBy: principal.SubjectID, PurgedAt: now}
	if err = s.repository.SaveTombstone(ctx, tombstone); err != nil {
		return Tombstone{}, err
	}
	for _, release := range releases {
		release.Status, release.PurgedAt = ReleasePurged, &now
		if err = s.repository.UpdateRelease(ctx, release); err != nil {
			return Tombstone{}, err
		}
	}
	base.Status, base.LatestReleaseID, base.DraftBackendKBID, base.UpdatedAt, base.UpdatedBy = KnowledgeBasePurged, "", "", now, principal.SubjectID
	if err = s.repository.UpdateKnowledgeBase(ctx, base, base.Revision); err != nil {
		return Tombstone{}, err
	}
	return tombstone, nil
}

func (s *Service) ListAccessible(ctx context.Context, principal Principal) ([]KnowledgeBase, error) {
	if strings.TrimSpace(principal.SubjectID) == "" {
		return nil, ErrForbidden
	}
	bases, err := s.repository.ListKnowledgeBases(ctx)
	if err != nil {
		return nil, err
	}
	values := make([]KnowledgeBase, 0, len(bases))
	scope, scopedSearch := ctx.Value(sessionSearchScopeKey{}).(map[string]bool)
	for _, base := range bases {
		if base.Status != KnowledgeBaseActive || scopedSearch && !scope[base.ID] {
			continue
		}
		allowed, accessErr := s.canRead(ctx, principal, base)
		if accessErr != nil {
			return nil, accessErr
		}
		if !allowed {
			continue
		}
		documents, listErr := s.repository.ListWorkspaceDocuments(ctx, base.ID)
		if listErr != nil {
			return nil, listErr
		}
		if len(documents) == 0 {
			continue
		}
		values = append(values, base)
	}
	return values, nil
}

func (s *Service) ListWorkspace(ctx context.Context, principal Principal, workspaceID string) ([]KnowledgeBase, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID == "" || !principal.SystemAdmin && !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	bases, err := s.repository.ListKnowledgeBases(ctx)
	if err != nil {
		return nil, err
	}
	values := []KnowledgeBase{}
	for _, base := range bases {
		if base.OwnerWorkspaceID == workspaceID && base.Status != KnowledgeBasePurged {
			values = append(values, base)
		}
	}
	return values, nil
}

// GetMetadata returns authorization and basic Knowledge Base metadata without
// listing documents or observing the data plane. Callers that need index
// evidence or the published document projection must use GetDetail.
func (s *Service) GetMetadata(ctx context.Context, principal Principal, knowledgeBaseID string) (Detail, error) {
	base, err := s.repository.GetKnowledgeBase(ctx, strings.TrimSpace(knowledgeBaseID))
	if err != nil {
		return Detail{}, err
	}
	canManage := principal.CanManageKnowledgeBase(base)
	if !canManage {
		allowed, accessErr := s.canRead(ctx, principal, base)
		if accessErr != nil {
			return Detail{}, accessErr
		}
		if !allowed || base.Status != KnowledgeBaseActive {
			return Detail{}, ErrForbidden
		}
	}
	detail := Detail{KnowledgeBase: base, CanManage: canManage, CanDelete: principal.CanDeleteKnowledgeBase(base), Releases: []Release{}, Grants: []Grant{}}
	if canManage {
		detail.Grants, err = s.repository.ListGrants(ctx, base.ID)
		if err != nil {
			return Detail{}, err
		}
	}
	return detail, nil
}

func (s *Service) GetDetail(ctx context.Context, principal Principal, knowledgeBaseID string) (Detail, error) {
	detail, err := s.GetMetadata(ctx, principal, knowledgeBaseID)
	if err != nil {
		return Detail{}, err
	}
	base := detail.KnowledgeBase
	documents, err := s.repository.ListWorkspaceDocuments(ctx, base.ID)
	if err != nil {
		return Detail{}, err
	}
	if detail.CanManage || base.Scope != KnowledgeScopeSelf && principal.CanAccessWorkspace(base.OwnerWorkspaceID) {
		detail.IndexProgress, err = s.indexProgress(ctx, principal, base, documents)
		if err != nil {
			return Detail{}, err
		}
	}
	if !detail.CanManage {
		detail.Documents = []BackendDocument{}
		for _, document := range documents {
			if document.PublishedRevisionID != "" {
				detail.Documents = append(detail.Documents, BackendDocument{ID: document.ID, KnowledgeBaseID: base.DraftBackendKBID, Type: string(document.Kind), Title: document.Title, ParseStatus: "ready", Source: "workspace", FileType: document.ContentType})
			}
		}
	}
	return detail, nil
}

func (s *Service) Search(ctx context.Context, principal Principal, query string, limit int) ([]SearchHit, error) {
	bases, err := s.ListAccessible(ctx, principal)
	if err != nil {
		return nil, err
	}
	return s.searchBases(ctx, bases, query, limit)
}

// SearchInBase searches one authorized Knowledge Base before ranking and limiting results.
func (s *Service) SearchInBase(ctx context.Context, principal Principal, knowledgeBaseID, query string, limit int) ([]SearchHit, error) {
	base, _, err := s.requireKnowledgeRead(ctx, principal, knowledgeBaseID)
	if err != nil {
		return nil, err
	}
	return s.searchBases(ctx, []KnowledgeBase{base}, query, limit)
}

func (s *Service) searchBases(ctx context.Context, bases []KnowledgeBase, query string, limit int) ([]SearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" || limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	hits := []SearchHit{}
	_, sessionSearch := ctx.Value(sessionSearchScopeKey{}).(map[string]bool)
	frozen, _ := ctx.Value(sessionSearchVersionsKey{}).(map[string]bool)
	for _, base := range bases {
		publishedByDocument, err := s.searchPublishedRevisions(ctx, base, sessionSearch, frozen)
		if err != nil {
			return nil, err
		}
		target, targetErr := s.backendTargetForBase(ctx, base, CredentialRetrieve)
		if targetErr != nil {
			return nil, targetErr
		}
		backendHits, searchErr := s.backend.Search(ctx, target, base.DraftBackendKBID, query, limit)
		if searchErr != nil {
			return nil, searchErr
		}
		for _, hit := range backendHits {
			revision, ok := publishedByDocument[hit.DocumentID]
			if !ok || !backendHitMatchesRevision(hit, revision) || sessionSearch && hit.ChunkID == "" {
				continue
			}
			hits = append(hits, SearchHit{KnowledgeBaseID: base.ID, DocumentRevisionID: revision.ID, DocumentID: hit.DocumentID, ChunkID: hit.ChunkID, Title: hit.Title, Content: hit.Content, Score: hit.Score, Metadata: hit.Metadata})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// backendHitMatchesRevision refuses to attribute a chunk to the current
// publication unless the data plane supplies the exact indexed version.
func backendHitMatchesRevision(hit BackendSearchHit, revision DocumentRevision) bool {
	version, ok := hit.Metadata["indexVersion"].(string)
	return ok && version != "" && version == revision.ID && hit.DocumentID == revision.DocumentID
}

func (s *Service) canRead(ctx context.Context, principal Principal, base KnowledgeBase) (bool, error) {
	if strings.TrimSpace(principal.SubjectID) == "" {
		return false, nil
	}
	if principal.SystemAdmin {
		return true, nil
	}
	if !principal.CanAccessOrganization(base.OrganizationID) {
		return false, nil
	}
	switch base.Scope {
	case KnowledgeScopeSelf:
		if base.OwnerSubjectID == principal.SubjectID {
			return true, nil
		}
	case KnowledgeScopeWorkspace:
		if principal.CanAccessWorkspace(base.OwnerWorkspaceID) {
			return true, nil
		}
	case KnowledgeScopePublic:
		return true, nil
	default:
		return false, ErrInvalid
	}
	grants, err := s.repository.ListGrants(ctx, base.ID)
	if err != nil {
		return false, err
	}
	for _, grant := range grants {
		if !grant.Active() {
			continue
		}
		if grant.GranteeType == GranteeWorkspace && principal.CanAccessWorkspace(grant.WorkspaceID) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) requireKnowledgeEditor(ctx context.Context, principal Principal, id string) (KnowledgeBase, error) {
	base, err := s.repository.GetKnowledgeBase(ctx, strings.TrimSpace(id))
	if err != nil {
		return KnowledgeBase{}, err
	}
	if !principal.CanManageKnowledgeBase(base) {
		return KnowledgeBase{}, ErrForbidden
	}
	return base, nil
}

func (s *Service) requireKnowledgeDeleter(ctx context.Context, principal Principal, id string) (KnowledgeBase, error) {
	base, err := s.repository.GetKnowledgeBase(ctx, strings.TrimSpace(id))
	if err != nil {
		return KnowledgeBase{}, err
	}
	if !canDeleteKnowledgeBase(ctx, principal, base) {
		return KnowledgeBase{}, ErrForbidden
	}
	return base, nil
}

func (s *Service) requireWorkspace(ctx context.Context, workspaceID string) error {
	if s.validateWorkspace == nil {
		return nil
	}
	return s.validateWorkspace(ctx, strings.TrimSpace(workspaceID))
}

func (s *Service) backendTargetForOrganization(ctx context.Context, organizationID string) (BackendTarget, error) {
	organizationID = strings.TrimSpace(organizationID)
	if organizationID == "" {
		return BackendTarget{}, ErrInvalid
	}
	binding, credential, err := s.repository.GetOrganizationRuntime(ctx, organizationID)
	// 业务操作缺少组织 Runtime 是部署配置缺失；管理端查询仍保留 NotFound 以引导首次配置。
	if errors.Is(err, ErrNotFound) {
		return BackendTarget{}, ErrRuntimeNotConfigured
	}
	if err != nil {
		return BackendTarget{}, err
	}
	plaintext, err := s.cipher.Unwrap(ctx, credential.APIKey.KeyVersion, credential.APIKey.Ciphertext, runtimeCredentialAAD(organizationID))
	if err != nil {
		return BackendTarget{}, err
	}
	return BackendTarget{BaseURL: binding.BaseURL, APIKey: string(plaintext), OrganizationID: organizationID}, nil
}

func (s *Service) backendTargetForBase(ctx context.Context, base KnowledgeBase, _ CredentialPurpose) (BackendTarget, error) {
	target, err := s.backendTargetForOrganization(ctx, base.OrganizationID)
	if err != nil {
		return BackendTarget{}, err
	}
	ownerID := base.OwnerWorkspaceID
	if base.Scope == KnowledgeScopeSelf {
		ownerID = base.OwnerSubjectID
	}
	target.OrganizationID, target.Namespace = base.OrganizationID, base.DraftBackendKBID
	target.KnowledgeBaseID, target.Scope, target.OwnerID, target.WorkspaceID = canonicalKnowledgeBaseID(base.ID), base.Scope, ownerID, base.OwnerWorkspaceID
	return target, nil
}

func canonicalKnowledgeBaseID(value string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(value)), "-", "")
}

func runtimeCredentialAAD(organizationID string) []byte {
	return []byte("knowledge:lightrag:runtime:" + organizationID)
}
