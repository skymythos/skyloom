package conversationworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

func repositoryClonePayload(request RepositoryCloneRequest, credential RepositoryCloneCredential) ([]byte, error) {
	return json.Marshal(struct {
		WorkspaceID    string `json:"workspaceId"`
		ConversationID string `json:"conversationId,omitempty"`
		ProjectID      string `json:"projectId,omitempty"`
		URL            string `json:"url"`
		Branch         string `json:"branch,omitempty"`
		Directory      string `json:"directory,omitempty"`
		Username       string `json:"username,omitempty"`
		Token          string `json:"token,omitempty"`
	}{request.WorkspaceID, request.ConversationID, request.ProjectID, request.URL, request.Branch, request.Directory, credential.Username, credential.Token})
}

func (service *Service) cloneRequestBody(ctx context.Context, principal iam.Principal, endpointPath string, query url.Values, body io.Reader) (io.Reader, error) {
	if service.guard == nil {
		return body, nil
	}
	payload, err := io.ReadAll(io.LimitReader(body, (12<<20)+1))
	if err != nil || len(payload) > 12<<20 {
		return nil, ErrInvalid
	}
	if err = service.guard.ValidateWorkspace(ctx, principal, endpointPath, query, payload); err != nil {
		return nil, err
	}
	return bytes.NewReader(payload), nil
}

func newCloneHTTPRequest(ctx context.Context, principal iam.Principal, access RuntimeAccess, endpointPath string, query url.Values, body io.Reader, budget clonebudget.Budget) (*http.Request, error) {
	base, err := url.Parse(strings.TrimSpace(access.BaseURL))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || access.Generation == 0 {
		return nil, ErrUnavailable
	}
	base.Path, base.RawQuery = endpointPath, query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base.String(), body)
	if err != nil {
		return nil, ErrInvalid
	}
	request.Header.Set("X-Forwarded-User", principal.SubjectID)
	if access.GroupID != "" {
		request.Header.Set("X-Fusion-Group-Id", access.GroupID)
	}
	request.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(access.Generation, 10))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(clonebudget.TimeoutHeader, budget.Total.String())
	return request, nil
}
