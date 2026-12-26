package conversationworkspace

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/gitproxy"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

func prepareProxiedClonePayload(gp *gitproxy.Proxy, request RepositoryCloneRequest, credential RepositoryCloneCredential) ([]byte, func(), error) {
	noop := func() {}
	proxyURL := ""
	if gp != nil && strings.TrimSpace(credential.Token) != "" && (strings.HasPrefix(request.URL, "https://") || strings.HasPrefix(request.URL, "http://")) {
		username := strings.TrimSpace(credential.Username)
		if username == "" {
			username = "x-access-token"
		}
		authHeader := "Basic " + base64.StdEncoding.EncodeToString([]byte(username+":"+credential.Token))
		token, mintedURL, err := gp.MintLease(gitproxy.LeaseSpec{
			UpstreamRepoURL: request.URL,
			AuthHeader:      authHeader,
			AllowPush:       false,
		})
		if err != nil {
			return nil, noop, err
		}
		proxyURL = mintedURL
		credential = RepositoryCloneCredential{}
		noop = func() { gp.Revoke(token) }
	}
	raw, err := json.Marshal(struct {
		WorkspaceID    string `json:"workspaceId"`
		ConversationID string `json:"conversationId,omitempty"`
		ProjectID      string `json:"projectId,omitempty"`
		URL            string `json:"url"`
		ProxyURL       string `json:"proxyUrl,omitempty"`
		Branch         string `json:"branch,omitempty"`
		Directory      string `json:"directory,omitempty"`
		Username       string `json:"username,omitempty"`
		Token          string `json:"token,omitempty"`
	}{request.WorkspaceID, request.ConversationID, request.ProjectID, request.URL, proxyURL, request.Branch, request.Directory, credential.Username, credential.Token})
	if err != nil {
		noop()
		return nil, func() {}, err
	}
	return raw, noop, nil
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

func setEndpointHeaders(request *http.Request, principal iam.Principal, endpoint RuntimeEndpoint) {
	request.Header.Set("X-Forwarded-User", principal.SubjectID)
	if endpoint.GroupID != "" {
		request.Header.Set("X-Fusion-Group-Id", endpoint.GroupID)
	}
	request.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(endpoint.Generation, 10))
	if endpoint.BearerToken != "" {
		request.Header.Set("Authorization", "Bearer "+endpoint.BearerToken)
	}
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
	setEndpointHeaders(request, principal, access.RuntimeEndpoint)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(clonebudget.TimeoutHeader, budget.Total.String())
	return request, nil
}
