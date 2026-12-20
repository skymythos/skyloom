package knowledge

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

const lightRAGInternalPrefix = "/internal/fusion/v1"

// LightRAGBackend talks only to the authenticated Fusion namespace extension
// in the managed LightRAG fork. It never calls the native WebUI or unscoped
// upstream document/query endpoints.
type LightRAGBackend struct {
	client       *http.Client
	assertionKey []byte
	sources      SourceObjectStore
	now          func() time.Time
}

func NewLightRAGBackend(client *http.Client, assertionKey []byte, sources ...SourceObjectStore) (*LightRAGBackend, error) {
	if client == nil || len(assertionKey) < 32 || len(sources) > 1 {
		return nil, ErrInvalid
	}
	var sourceStore SourceObjectStore
	if len(sources) == 1 {
		sourceStore = sources[0]
	}
	return &LightRAGBackend{client: client, assertionKey: append([]byte(nil), assertionKey...), sources: sourceStore, now: time.Now}, nil
}

func (b *LightRAGBackend) CreateDraft(ctx context.Context, target BackendTarget, request CreateDraftRequest) (BackendKnowledgeBase, error) {
	if request.Namespace == "" || request.Scope == "" || request.OwnerID == "" || request.WorkspaceID == "" {
		return BackendKnowledgeBase{}, ErrInvalid
	}
	target.Namespace = request.Namespace
	input := map[string]any{"knowledge_base_id": target.KnowledgeBaseID, "scope": request.Scope, "owner_id": request.OwnerID, "workspace_id": request.WorkspaceID, "name": request.Name, "description": request.Description}
	if request.Embedding != nil {
		input["embedding"] = request.Embedding
	}
	var output struct {
		Namespace string              `json:"namespace"`
		Status    string              `json:"status"`
		Embedding *NamespaceEmbedding `json:"embedding,omitempty"`
	}
	if err := b.doJSON(ctx, target, http.MethodPut, lightRAGInternalPrefix+"/namespaces/"+url.PathEscape(request.Namespace), input, &output); err != nil {
		return BackendKnowledgeBase{}, err
	}
	if output.Namespace != request.Namespace || output.Status != "ready" || !embeddingAcknowledged(request.Embedding, output.Embedding) {
		return BackendKnowledgeBase{}, ErrBackendUnavailable
	}
	return BackendKnowledgeBase{ID: output.Namespace}, nil
}

func (b *LightRAGBackend) CreateManualDocument(ctx context.Context, target BackendTarget, namespace string, request CreateManualDocumentRequest) (BackendDocument, error) {
	documentID := uuid.NewString()
	return b.writeTextVersion(ctx, target, namespace, documentID, "", request)
}

func (b *LightRAGBackend) UpdateManualDocument(ctx context.Context, target BackendTarget, documentID string, request CreateManualDocumentRequest) (BackendDocument, error) {
	if target.Namespace == "" {
		return BackendDocument{}, ErrInvalid
	}
	previousVersionID, err := b.readyVersionID(ctx, target, documentID)
	if err != nil {
		return BackendDocument{}, err
	}
	return b.writeTextVersion(ctx, target, target.Namespace, documentID, previousVersionID, request)
}

func (b *LightRAGBackend) readyVersionID(ctx context.Context, target BackendTarget, documentID string) (string, error) {
	var output struct {
		Items []struct {
			DocumentID string `json:"document_id"`
			VersionID  string `json:"version_id"`
			State      string `json:"state"`
		} `json:"items"`
	}
	if err := b.doJSON(ctx, target, http.MethodGet, lightRAGInternalPrefix+"/documents?limit=100&state=ready", nil, &output); err != nil {
		return "", err
	}
	for _, item := range output.Items {
		if item.DocumentID == documentID && item.State == "ready" {
			return item.VersionID, nil
		}
	}
	return "", ErrNotFound
}

func (b *LightRAGBackend) writeTextVersion(ctx context.Context, target BackendTarget, namespace, documentID, previousVersionID string, request CreateManualDocumentRequest) (BackendDocument, error) {
	request.Title, request.Content = strings.TrimSpace(request.Title), strings.TrimSpace(request.Content)
	if namespace == "" || documentID == "" || request.Title == "" || request.Content == "" {
		return BackendDocument{}, ErrInvalid
	}
	target.Namespace = namespace
	versionID := uuid.NewString()
	if b.sources == nil {
		return BackendDocument{}, ErrBackendUnavailable
	}
	objectKey := sourceObjectKey(target.OrganizationID, documentID, versionID, "source.md")
	digest, err := b.sources.Put(ctx, objectKey, []byte(request.Content), "text/markdown")
	if err != nil {
		return BackendDocument{}, err
	}
	input := map[string]any{
		"version_id": versionID,
		"title":      request.Title,
		"source":     map[string]any{"object_key": objectKey, "sha256": digest, "content_type": "text/markdown"},
	}
	if previousVersionID != "" {
		input["previousVersionID"] = previousVersionID
	}
	var output struct {
		DocumentID string `json:"document_id"`
		VersionID  string `json:"version_id"`
		BuildID    string `json:"build_id"`
		State      string `json:"state"`
	}
	path := lightRAGInternalPrefix + "/documents/" + url.PathEscape(documentID) + "/versions"
	if err := b.doJSON(ctx, target, http.MethodPost, path, input, &output); err != nil {
		return BackendDocument{}, err
	}
	if output.DocumentID != documentID || output.VersionID != versionID || output.BuildID == "" || !validBuildState(output.State) {
		return BackendDocument{}, ErrBackendUnavailable
	}
	return BackendDocument{ID: documentID, KnowledgeBaseID: namespace, Type: "manual", Title: request.Title, ParseStatus: output.State, Source: "manual", FileType: "manual"}, nil
}

func (b *LightRAGBackend) StoreDocumentSource(ctx context.Context, target BackendTarget, documentID, sourceID, name string, content []byte, contentType string) (BackendSource, error) {
	documentID, sourceID, name, contentType = strings.TrimSpace(documentID), strings.TrimSpace(sourceID), safeObjectName(name), strings.TrimSpace(contentType)
	if b.sources == nil || target.OrganizationID == "" || documentID == "" || sourceID == "" || name == "" || contentType == "" || len(content) == 0 {
		return BackendSource{}, ErrInvalid
	}
	objectKey := sourceObjectKey(target.OrganizationID, documentID, sourceID, name)
	digest, err := b.sources.Put(ctx, objectKey, content, contentType)
	if err != nil {
		return BackendSource{}, err
	}
	return BackendSource{ObjectKey: objectKey, SHA256: digest, ContentType: contentType}, nil
}

func (b *LightRAGBackend) ReadDocumentSource(ctx context.Context, target BackendTarget, source BackendSource) ([]byte, error) {
	organizationPrefix := "org/" + strings.TrimSpace(target.OrganizationID) + "/knowledge/"
	if b.sources == nil || target.OrganizationID == "" || source.ObjectKey == "" || !strings.HasPrefix(source.ObjectKey, organizationPrefix) || strings.Contains(source.ObjectKey, "..") {
		return nil, ErrForbidden
	}
	content, err := b.sources.Get(ctx, source.ObjectKey, 50<<20)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(content)
	if hex.EncodeToString(digest[:]) != source.SHA256 {
		return nil, ErrConflict
	}
	return content, nil
}

func (b *LightRAGBackend) PublishDocumentRevision(ctx context.Context, target BackendTarget, namespace, documentID, versionID, previousVersionID, title string, source BackendSource) (BackendPublishedRevision, error) {
	namespace, documentID, versionID, title = strings.TrimSpace(namespace), strings.TrimSpace(documentID), strings.TrimSpace(versionID), strings.TrimSpace(title)
	if namespace == "" || documentID == "" || versionID == "" || title == "" || source.ObjectKey == "" || source.SHA256 == "" || source.ContentType == "" {
		return BackendPublishedRevision{}, ErrInvalid
	}
	target.Namespace = namespace
	input := map[string]any{
		"version_id": versionID,
		"title":      title,
		"source":     map[string]any{"object_key": source.ObjectKey, "sha256": source.SHA256, "content_type": source.ContentType},
	}
	if strings.TrimSpace(previousVersionID) != "" {
		input["previousVersionID"] = strings.TrimSpace(previousVersionID)
	}
	var output struct {
		DocumentID string `json:"document_id"`
		VersionID  string `json:"version_id"`
		BuildID    string `json:"build_id"`
		State      string `json:"state"`
	}
	path := lightRAGInternalPrefix + "/documents/" + url.PathEscape(documentID) + "/versions"
	if err := b.doJSON(ctx, target, http.MethodPost, path, input, &output); err != nil {
		return BackendPublishedRevision{}, err
	}
	if output.DocumentID != documentID || output.VersionID != versionID || output.BuildID == "" || !validBuildState(output.State) {
		return BackendPublishedRevision{}, ErrBackendUnavailable
	}
	status := output.State
	if status == "ready" {
		// A publish response is an acceptance receipt. Only the build-status
		// endpoint carries a checked_at proving a doc_status point read.
		status = "indexing"
	}
	return BackendPublishedRevision{DocumentID: output.DocumentID, VersionID: output.VersionID, BuildID: output.BuildID, Status: status}, nil
}

func (b *LightRAGBackend) GetDocumentRevisionStatus(ctx context.Context, target BackendTarget, documentID, versionID string) (BackendPublishedRevision, error) {
	documentID, versionID = strings.TrimSpace(documentID), strings.TrimSpace(versionID)
	if target.Namespace == "" || documentID == "" || versionID == "" {
		return BackendPublishedRevision{}, ErrInvalid
	}
	var output struct {
		DocumentID string  `json:"document_id"`
		VersionID  string  `json:"version_id"`
		BuildID    string  `json:"build_id"`
		State      string  `json:"state"`
		Error      *string `json:"error"`
		ErrorCode  string  `json:"error_code"`
		CheckedAt  string  `json:"checked_at"`
	}
	path := lightRAGInternalPrefix + "/documents/" + url.PathEscape(documentID) + "/versions/" + url.PathEscape(versionID) + "/build"
	if err := b.doJSON(ctx, target, http.MethodGet, path, nil, &output); err != nil {
		return BackendPublishedRevision{}, err
	}
	if output.DocumentID != documentID || output.VersionID != versionID || output.BuildID == "" {
		return BackendPublishedRevision{}, ErrBackendUnavailable
	}
	if !validBuildState(output.State) {
		return BackendPublishedRevision{DocumentID: output.DocumentID, VersionID: output.VersionID, BuildID: output.BuildID, Status: output.State}, nil
	}
	failure := strings.TrimSpace(output.ErrorCode)
	if failure == "" && output.Error != nil && *output.Error != "" {
		failure = "upstream_processing_failed"
	}
	var checkedAt *time.Time
	if value, parseErr := time.Parse(time.RFC3339Nano, output.CheckedAt); parseErr == nil {
		value = value.UTC()
		checkedAt = &value
	}
	return BackendPublishedRevision{DocumentID: output.DocumentID, VersionID: output.VersionID, BuildID: output.BuildID, Status: output.State, Failure: failure, CheckedAt: checkedAt}, nil
}

func (b *LightRAGBackend) RetryDocumentRevision(ctx context.Context, target BackendTarget, documentID, versionID string) (BackendPublishedRevision, error) {
	documentID, versionID = strings.TrimSpace(documentID), strings.TrimSpace(versionID)
	if target.Namespace == "" || documentID == "" || versionID == "" {
		return BackendPublishedRevision{}, ErrInvalid
	}
	var output struct {
		DocumentID string `json:"document_id"`
		VersionID  string `json:"version_id"`
		BuildID    string `json:"build_id"`
		State      string `json:"state"`
	}
	path := lightRAGInternalPrefix + "/documents/" + url.PathEscape(documentID) + "/versions/" + url.PathEscape(versionID) + "/retry"
	if err := b.doJSON(ctx, target, http.MethodPost, path, nil, &output); err != nil {
		return BackendPublishedRevision{}, err
	}
	if output.DocumentID != documentID || output.VersionID != versionID || output.BuildID == "" || !validBuildState(output.State) {
		return BackendPublishedRevision{}, ErrBackendUnavailable
	}
	return BackendPublishedRevision{DocumentID: output.DocumentID, VersionID: output.VersionID, BuildID: output.BuildID, Status: output.State}, nil
}

func (b *LightRAGBackend) DeleteDocumentRevision(ctx context.Context, target BackendTarget, documentID, versionID string) error {
	documentID, versionID = strings.TrimSpace(documentID), strings.TrimSpace(versionID)
	if target.Namespace == "" || documentID == "" || versionID == "" {
		return ErrInvalid
	}
	path := lightRAGInternalPrefix + "/documents/" + url.PathEscape(documentID) + "/versions/" + url.PathEscape(versionID)
	return b.doJSON(ctx, target, http.MethodDelete, path, nil, nil)
}

func (b *LightRAGBackend) DeleteCurrentDocument(ctx context.Context, target BackendTarget, documentID string) error {
	versionID, err := b.readyVersionID(ctx, target, documentID)
	if err != nil {
		return err
	}
	return b.DeleteDocumentRevision(ctx, target, documentID, versionID)
}

func (b *LightRAGBackend) ReadDocumentContent(ctx context.Context, target BackendTarget, documentID string) (string, error) {
	if target.Namespace == "" || documentID == "" {
		return "", ErrInvalid
	}
	var output struct {
		Text string `json:"text"`
	}
	path := lightRAGInternalPrefix + "/documents/" + url.PathEscape(documentID) + "/content"
	if err := b.doJSON(ctx, target, http.MethodGet, path, nil, &output); err != nil {
		return "", err
	}
	return output.Text, nil
}

func (b *LightRAGBackend) ListDocuments(ctx context.Context, target BackendTarget, namespace string) ([]BackendDocument, error) {
	if namespace == "" {
		return nil, ErrInvalid
	}
	target.Namespace = namespace
	var output struct {
		Items []struct {
			DocumentID string `json:"document_id"`
			Title      string `json:"title"`
			State      string `json:"state"`
			Source     struct {
				ObjectKey   string `json:"object_key"`
				ContentType string `json:"content_type"`
			} `json:"source"`
		} `json:"items"`
	}
	if err := b.doJSON(ctx, target, http.MethodGet, lightRAGInternalPrefix+"/documents?limit=100", nil, &output); err != nil {
		return nil, err
	}
	values := make([]BackendDocument, 0, len(output.Items))
	for _, item := range output.Items {
		documentType, source, fileType := "file", "file", item.Source.ContentType
		if strings.HasSuffix(item.Source.ObjectKey, "/source.md") {
			documentType, source, fileType = "manual", "manual", "manual"
		}
		values = append(values, BackendDocument{ID: item.DocumentID, KnowledgeBaseID: namespace, Type: documentType, Title: item.Title, ParseStatus: item.State, Source: source, FileType: fileType})
	}
	return values, nil
}

func (b *LightRAGBackend) UploadDocument(ctx context.Context, target BackendTarget, namespace string, input UploadDocumentRequest) (BackendDocument, error) {
	if namespace == "" || input.FileName == "" || len(input.Content) == 0 || b.sources == nil {
		return BackendDocument{}, ErrInvalid
	}
	target.Namespace = namespace
	documentID, versionID := uuid.NewString(), uuid.NewString()
	objectKey := sourceObjectKey(target.OrganizationID, documentID, versionID, safeObjectName(input.FileName))
	digest, err := b.sources.Put(ctx, objectKey, input.Content, input.ContentType)
	if err != nil {
		return BackendDocument{}, err
	}
	payload := map[string]any{
		"version_id": versionID,
		"title":      input.FileName,
		"source":     map[string]any{"object_key": objectKey, "sha256": digest, "content_type": input.ContentType},
	}
	var output struct {
		DocumentID string `json:"document_id"`
		VersionID  string `json:"version_id"`
		BuildID    string `json:"build_id"`
		State      string `json:"state"`
	}
	path := lightRAGInternalPrefix + "/documents/" + url.PathEscape(documentID) + "/versions"
	if err := b.doJSON(ctx, target, http.MethodPost, path, payload, &output); err != nil {
		return BackendDocument{}, err
	}
	return BackendDocument{ID: documentID, KnowledgeBaseID: namespace, Type: "file", Title: input.FileName, ParseStatus: output.State, Source: "file", FileType: input.ContentType}, nil
}

// LightRAG activates each document's new version when its asynchronous build
// is ready. The control-plane release is therefore a live readiness/audit
// marker, never a Task-frozen copy.
func (b *LightRAGBackend) StartRelease(ctx context.Context, target BackendTarget, namespace string) (BackendReleaseOperation, error) {
	if namespace == "" {
		return BackendReleaseOperation{}, ErrInvalid
	}
	target.Namespace = namespace
	return b.releaseOperation(ctx, target, "live:"+namespace, namespace)
}

func (b *LightRAGBackend) GetReleaseOperation(ctx context.Context, target BackendTarget, taskID string) (BackendReleaseOperation, error) {
	namespace := strings.TrimPrefix(taskID, "live:")
	if namespace == "" || namespace == taskID {
		return BackendReleaseOperation{}, ErrInvalid
	}
	target.Namespace = namespace
	return b.releaseOperation(ctx, target, taskID, namespace)
}

func (b *LightRAGBackend) releaseOperation(ctx context.Context, target BackendTarget, taskID, namespace string) (BackendReleaseOperation, error) {
	var output struct {
		Items []struct {
			State string `json:"state"`
		} `json:"items"`
	}
	if err := b.doJSON(ctx, target, http.MethodGet, lightRAGInternalPrefix+"/documents?limit=1000", nil, &output); err != nil {
		return BackendReleaseOperation{}, err
	}
	operation := BackendReleaseOperation{TaskID: taskID, TargetKBID: namespace, Status: BackendOperationCompleted}
	for _, item := range output.Items {
		switch item.State {
		case "failed", "cancelled":
			operation.Status, operation.Failure = BackendOperationFailed, "one or more document versions failed to build"
			return operation, nil
		case "queued", "parsing", "embedding", "indexing":
			operation.Status = BackendOperationRunning
		}
	}
	return operation, nil
}

func (b *LightRAGBackend) DeleteKnowledgeBase(ctx context.Context, target BackendTarget, namespace string) error {
	if namespace == "" {
		return ErrInvalid
	}
	target.Namespace = namespace
	return b.doJSON(ctx, target, http.MethodDelete, lightRAGInternalPrefix+"/namespaces/"+url.PathEscape(namespace), nil, nil)
}

func (b *LightRAGBackend) Search(ctx context.Context, target BackendTarget, namespace, query string, limit int) ([]BackendSearchHit, error) {
	if namespace == "" || strings.TrimSpace(query) == "" || limit < 1 {
		return nil, ErrInvalid
	}
	target.Namespace = namespace
	input := map[string]any{"query": query, "mode": "hybrid", "top_k": limit, "include_evidence": true}
	var output struct {
		Evidence []struct {
			DocumentID string         `json:"document_id"`
			VersionID  string         `json:"version_id"`
			ChunkID    string         `json:"chunk_id"`
			Title      string         `json:"title"`
			Score      float64        `json:"score"`
			Content    string         `json:"content"`
			Metadata   map[string]any `json:"metadata"`
		} `json:"evidence"`
	}
	if err := b.doJSON(ctx, target, http.MethodPost, lightRAGInternalPrefix+"/query", input, &output); err != nil {
		return nil, err
	}
	values := make([]BackendSearchHit, 0, len(output.Evidence))
	for _, item := range output.Evidence {
		metadata := item.Metadata
		if metadata == nil {
			metadata = map[string]any{}
		}
		metadata["indexVersion"] = item.VersionID
		values = append(values, BackendSearchHit{DocumentID: item.DocumentID, ChunkID: item.ChunkID, Title: item.Title, Content: item.Content, Score: item.Score, Metadata: metadata})
	}
	return values, nil
}

func validBuildState(value string) bool {
	switch value {
	case "queued", "parsing", "embedding", "indexing", "ready", "failed", "cancelled":
		return true
	default:
		return false
	}
}

func (b *LightRAGBackend) doJSON(ctx context.Context, target BackendTarget, method, path string, input, output any) error {
	if target.BaseURL == "" || target.APIKey == "" || target.OrganizationID == "" || !validKnowledgeNamespace(target.Namespace, target.KnowledgeBaseID) || target.Scope == "" || target.OwnerID == "" || target.WorkspaceID == "" || !strings.HasPrefix(path, lightRAGInternalPrefix) {
		return ErrInvalid
	}
	body := []byte{}
	var err error
	if input != nil {
		body, err = json.Marshal(input)
		if err != nil {
			return err
		}
	}
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(target.BaseURL, "/")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if input != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("X-API-Key", target.APIKey)
	assertionPath := request.URL.Path
	assertion, err := b.namespaceAssertion(target, method, assertionPath, body)
	if err != nil {
		return err
	}
	request.Header.Set("X-Fusion-Namespace-Assertion", assertion)
	response, err := b.client.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBackendUnavailable, err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if response.StatusCode == http.StatusConflict {
		return ErrConflict
	}
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return ErrForbidden
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		return ErrBackendUnavailable
	}
	if output == nil || response.StatusCode == http.StatusNoContent {
		return nil
	}
	// The internal response contract is additive: the data plane may return
	// operational fields that an older control plane does not consume. Request
	// payloads remain strict in the fork, while responses ignore unknown fields.
	decoder := json.NewDecoder(io.LimitReader(response.Body, 8<<20))
	if err = decoder.Decode(output); err != nil && !errors.Is(err, io.EOF) {
		return ErrBackendUnavailable
	}
	return nil
}

func validKnowledgeNamespace(namespace, knowledgeBaseID string) bool {
	if len(knowledgeBaseID) != 32 || namespace != "kb_"+knowledgeBaseID {
		return false
	}
	for _, char := range knowledgeBaseID {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f')) {
			return false
		}
	}
	return true
}

func sourceObjectKey(organizationID, documentID, versionID, name string) string {
	return "org/" + organizationID + "/knowledge/" + documentID + "/" + versionID + "/" + name
}

func safeObjectName(value string) string {
	value = strings.TrimSpace(value)
	var result strings.Builder
	for _, char := range value {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '.' || char == '-' || char == '_' {
			result.WriteRune(char)
		}
	}
	if result.Len() == 0 {
		return "source.bin"
	}
	return result.String()
}

func (b *LightRAGBackend) namespaceAssertion(target BackendTarget, method, path string, body []byte) (string, error) {
	header, _ := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	digest := sha256.Sum256(body)
	claims, err := json.Marshal(map[string]any{
		"iss": "fusion", "aud": "lightrag-internal", "org_id": target.OrganizationID,
		"namespace": target.Namespace, "knowledge_base_id": target.KnowledgeBaseID, "scope": target.Scope,
		"owner_id": target.OwnerID, "workspace_id": target.WorkspaceID,
		"request_id": uuid.NewString(), "exp": b.now().UTC().Add(30 * time.Second).Unix(),
		"method": method, "path": path, "body_sha256": hex.EncodeToString(digest[:]),
	})
	if err != nil {
		return "", err
	}
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	mac := hmac.New(sha256.New, b.assertionKey)
	_, _ = mac.Write([]byte(unsigned))
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func embeddingAcknowledged(expected, actual *NamespaceEmbedding) bool {
	if expected == nil {
		return actual == nil
	}
	return actual != nil && *expected == *actual
}
