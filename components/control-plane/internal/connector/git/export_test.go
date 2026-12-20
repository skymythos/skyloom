package gitconnector

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

const RepositoryFileLimit = repositoryFileLimit

type MergeRequestPayload = mergeRequestPayload

var (
	RetryAfter              = retryAfter
	NormalizeMergeRequest   = normalizeMergeRequest
	OAuthIssuerValid        = oauthIssuerValid
	CanonicalAuthority      = canonicalAuthority
	CanonicalConnector      = canonicalConnector
	RepositoryReferencePath = repositoryReferencePath
)

func NewHTTPClientRegistry(client HTTPClient) *Registry {
	return &Registry{httpClient: client}
}

func ReadRemoteCatalog[T any](ctx context.Context, registry *Registry, provider Provider, endpoint, secret string, target *[]T) error {
	return readRemoteCatalog(ctx, registry, provider, endpoint, secret, target)
}

func SetNow(r *Registry, fn func() time.Time) { r.now = fn }

func OAuthSettingsPtr(r *Registry) *OAuthSettings { return &r.oauthSettings }

func GetRepository(r *Registry) Repository { return r.repository }

func DecodeOAuthResponse(r *Registry, provider Provider, resp *http.Response) (oauthTokens, error) {
	return r.decodeOAuthResponse(provider, resp)
}

func ExchangeOAuth(ctx context.Context, r *Registry, connector Connector, config OAuthConfigRecord, secret string, form url.Values) (oauthTokens, error) {
	return r.exchangeOAuth(ctx, connector, config, secret, form)
}

func ResolveCurrentCredential(ctx context.Context, r *Registry, connectorID string) (Connector, string, error) {
	return r.resolveCurrentCredential(ctx, connectorID)
}
