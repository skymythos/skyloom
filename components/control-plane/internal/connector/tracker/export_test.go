package trackerconnector

import (
	"context"
	"time"
)

const (
	IssueTitleLimit         = issueTitleLimit
	IssueDescriptionLimit   = issueDescriptionLimit
	RemoteResponseLimit     = remoteResponseLimit
	JiraOAuthAudience       = jiraOAuthAudience
	JiraOAuthScopes         = jiraOAuthScopes
	OAuthClientIDLimit      = oauthClientIDLimit
	OAuthClientSecretLimit  = oauthClientSecretLimit
	CredentialMaxBytes      = credentialMaxBytes
	LinearDefaultBaseURL    = linearDefaultBaseURL
	LinearDefaultAPIBaseURL = linearDefaultAPIBaseURL
	LinearIssueQuery        = linearIssueQuery
)

type (
	LinearGraphQLRequest = linearGraphQLRequest
	AtlassianResource    = atlassianResource
	OAuthTokenSet        = oauthTokenSet
)

var (
	IssueKeyPattern         = issueKeyPattern
	ADFToMarkdown           = adfToMarkdown
	HashOAuthState          = hashOAuthState
	OAuthTransactionAAD     = oauthTransactionAAD
	CodeChallenge           = codeChallenge
	NewJiraProviderWithBase = newJiraProvider
	OAuthGrantAAD           = oauthGrantAAD
)

func Now(r *Registry) time.Time { return r.now() }

func SetNow(r *Registry, fn func() time.Time) { r.now = fn }

func OAuthPtr(r *Registry) *OAuthSettings { return &r.oauth }

func LoadOAuthGrantTokens(ctx context.Context, r *Registry, connectorID, userID, workspaceID string) (OAuthTokenSet, error) {
	g, err := r.loadOAuthGrant(ctx, connectorID, userID, workspaceID)
	return g.tokens, err
}

func SaveOAuthGrant(ctx context.Context, r *Registry, connectorID, userID, workspaceID string, tokens OAuthTokenSet, cloudID, accountID string, expected uint64) (OAuthGrantRecord, error) {
	return r.saveOAuthGrant(ctx, connectorID, userID, workspaceID, tokens, cloudID, accountID, expected)
}

func UnwrapOAuthSecret(ctx context.Context, r *Registry, ciphertext, wrapped, keyVersion string, aad []byte) (string, error) {
	return r.unwrapOAuthSecret(ctx, ciphertext, wrapped, keyVersion, aad)
}

func EncryptBound(ctx context.Context, r *Registry, connector Connector, userID, secret string, revision uint64) (string, string, error) {
	return r.encryptBound(ctx, connector, userID, secret, revision)
}

func DecryptBound(ctx context.Context, r *Registry, connector Connector, userID string, revision uint64, ciphertext, wrapped, keyVersion string) (string, error) {
	return r.decryptBound(ctx, connector, userID, revision, ciphertext, wrapped, keyVersion)
}
