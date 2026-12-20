package enterpriseconnector

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

type larkDocxMetadata struct {
	ID       string      `json:"document_id"`
	Title    string      `json:"title"`
	Revision json.Number `json:"revision_id"`
}

func (a *LarkAdapter) docxMetadata(ctx context.Context, accessToken, token string) (larkDocxMetadata, error) {
	var response struct {
		Code int `json:"code"`
		Data struct {
			Document larkDocxMetadata `json:"document"`
		} `json:"data"`
	}
	endpoint := "/open-apis/docx/v1/documents/" + url.PathEscape(token)
	if err := a.requestJSON(ctx, http.MethodGet, endpoint, nil, "", accessToken, &response); err != nil {
		return larkDocxMetadata{}, err
	}
	if response.Code != 0 {
		return larkDocxMetadata{}, larkTreeAPIError(response.Code, "docx metadata")
	}
	if response.Data.Document.ID != token || response.Data.Document.Title == "" {
		return larkDocxMetadata{}, fmt.Errorf("%w: invalid lark document metadata", ErrProviderUnavailable)
	}
	return response.Data.Document, nil
}

func (a *LarkAdapter) listSingleTreeDocument(ctx context.Context, accessToken string, root larkTreeRoot) ([]documentsync.ProviderDocument, string, error) {
	metadata, err := a.docxMetadata(ctx, accessToken, root.token)
	if err != nil {
		return nil, "", err
	}
	document := documentsync.ProviderDocument{ExternalID: root.token, Name: metadata.Title, Path: safeLarkPathName(metadata.Title, root.token) + ".md", CanonicalURL: larkTreeDocumentURL(root.host, root.token), Revision: metadata.Revision.String()}
	return []documentsync.ProviderDocument{document}, document.Revision, nil
}

func larkTreeAPIError(code int, operation string) error {
	if code == providerScopeDeniedCode {
		return fmt.Errorf("%w: lark %s requires additional read access", ErrScopeMissing, operation)
	}
	return fmt.Errorf("%w: lark %s returned code %d", ErrProviderUnavailable, operation, code)
}

func larkHTTPFailure(response *http.Response) error {
	var failure struct {
		Code int `json:"code"`
	}
	// 非 JSON 的供应商错误也保留 HTTP 分类，不传播可能含敏感数据的响应正文。
	_ = json.NewDecoder(io.LimitReader(response.Body, 4<<10)).Decode(&failure)
	if failure.Code == providerScopeDeniedCode {
		return fmt.Errorf("%w: lark returned HTTP %d", ErrScopeMissing, response.StatusCode)
	}
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%w: lark returned HTTP %d", ErrAuthorization, response.StatusCode)
	}
	return fmt.Errorf("%w: lark returned HTTP %d", ErrProviderUnavailable, response.StatusCode)
}
