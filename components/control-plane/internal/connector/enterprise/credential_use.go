package enterpriseconnector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"time"

	connectorbroker "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/broker"
)

func isLarkProvider(provider string) bool { return provider == "lark" || provider == "feishu" }

// verifyCredentialUse 是内容返回/导入前的最后一道代次检查，不持有跨网络锁。
// 例如读取时 generation=2，等待期间撤权或轮换到 3 → 丢弃结果；不回传旧内容。
func (s *service) verifyCredentialUse(ctx context.Context, original ContentConnection, grant grantedCredential) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	current, credential, err := s.repository.GetConnection(ctx, original.ID)
	if err != nil {
		return err
	}
	if !sameContentAuthority(current, original) {
		return ErrConnectionRevoked
	}
	if isLarkProvider(current.Provider) && (credential.Generation != grant.CredentialGeneration || credential.RefreshState == refreshPending || credential.RefreshState == refreshReauthorize) {
		return ErrAuthorization
	}
	return nil
}

func sameContentAuthority(current, original ContentConnection) bool {
	return current.Status == ConnectionActive && current.Revision == original.Revision &&
		current.OrganizationID == original.OrganizationID && current.WorkspaceID == original.WorkspaceID &&
		current.OwnerUserID == original.OwnerUserID && current.Provider == original.Provider &&
		current.AppID == original.AppID && current.ExternalTenantID == original.ExternalTenantID && current.ExternalSubject == original.ExternalSubject
}

// verifyGrantUse 保留旧文档入口自己的授权门槛；无托管配置的既有 provider 仍可用。
// 托管配置或 App/tenant 在请求中途改变时，成功 HTTP 响应也不能成为交付依据。
func (s *service) verifyGrantUse(ctx context.Context, connection ContentConnection, grant grantedCredential, runtime providerRuntime) error {
	if err := s.verifyCredentialUse(ctx, connection, grant); err != nil {
		return err
	}
	if isLarkProvider(connection.Provider) && !hasScopes(grant.Scopes, []string{"docs:document.content:read"}) {
		return ErrScopeMissing
	}
	current, ok := s.provider(ctx, connection.OrganizationID, connection.Provider, PurposeContentGrant)
	if !ok || current.revision != runtime.revision || !refreshRuntimeMatches(connection, current) {
		return ErrProviderUnavailable
	}
	return s.verifyRefreshConfig(ctx, connection, runtime)
}

func (s *service) verifyRefreshConfig(ctx context.Context, connection ContentConnection, runtime providerRuntime) error {
	record, err := s.repository.GetProviderConfig(ctx, connection.OrganizationID, connection.Provider)
	if errors.Is(err, ErrNotFound) && !runtime.managed {
		return nil
	}
	if err != nil {
		return err
	}
	config := record.Config
	if config.Revision != runtime.revision || !config.ContentEnabled {
		return ErrProviderUnavailable
	}
	if !refreshRuntimeMatches(connection, providerRuntime{appID: config.AppID, externalTenantID: config.ExternalTenantID}) {
		return ErrProviderUnavailable
	}
	return nil
}

func refreshRuntimeMatches(connection ContentConnection, runtime providerRuntime) bool {
	if connection.AppID != "" && runtime.appID != "" && connection.AppID != runtime.appID {
		return false
	}
	return connection.ExternalTenantID == "" || runtime.externalTenantID == "" || connection.ExternalTenantID == runtime.externalTenantID
}

func (s *service) fetchGrantedDocument(ctx context.Context, connection ContentConnection, credential connectionCredential, runtime providerRuntime, url string) (fetchedDocument, grantedCredential, error) {
	grant, err := s.unwrapGrantedCredential(ctx, connection, credential, runtime.provider)
	if err != nil {
		return fetchedDocument{}, grantedCredential{}, err
	}
	if err = s.verifyGrantUse(ctx, connection, grant, runtime); err != nil {
		return fetchedDocument{}, grantedCredential{}, err
	}
	document, err := runtime.provider.FetchDocument(ctx, grant, url)
	if err == nil {
		err = s.verifyGrantUse(ctx, connection, grant, runtime)
	}
	if err != nil {
		return fetchedDocument{}, grantedCredential{}, err
	}
	return document, grant, nil
}

func (s *service) FinishContentGrant(ctx context.Context, callback OAuthCallback) (ContentConnection, error) {
	tx, verifier, runtime, err := s.consume(ctx, PurposeContentGrant, callback)
	if err != nil {
		return ContentConnection{}, err
	}
	return s.finishContentGrant(ctx, callback, tx, verifier, runtime)
}

func (s *service) finishContentGrant(ctx context.Context, callback OAuthCallback, tx authorizationTransaction, verifier string, runtime providerRuntime) (ContentConnection, error) {
	grant, err := runtime.provider.ExchangeContentGrant(ctx, strings.TrimSpace(callback.Code), verifier)
	if err != nil {
		return ContentConnection{}, err
	}
	if strings.TrimSpace(grant.AccessToken) == "" {
		return ContentConnection{}, ErrAuthorization
	}
	id, err := s.newID("connection-")
	if err != nil {
		return ContentConnection{}, err
	}
	payload := []byte(grant.AccessToken + "\n" + grant.RefreshToken)
	wrapped, err := s.wrap(ctx, payload, []byte("enterpriseconnector:connection:"+id))
	if err != nil {
		return ContentConnection{}, err
	}
	now := s.now()
	if runtime.externalTenantID != "" && strings.TrimSpace(grant.TenantID) != runtime.externalTenantID {
		return ContentConnection{}, ErrAuthorization
	}
	if runtime.larkCLIEnabled && strings.TrimSpace(grant.Subject) == "" {
		return ContentConnection{}, ErrAuthorization
	}
	connection := ContentConnection{ID: id, OrganizationID: tx.OrganizationID, Provider: tx.Provider, WorkspaceID: tx.WorkspaceID, OwnerUserID: tx.OwnerUserID, ExternalTenantID: strings.TrimSpace(grant.TenantID), AppID: runtime.appID, ExternalSubject: strings.TrimSpace(grant.Subject), GrantedScopes: cloneStrings(grant.Scopes), Status: ConnectionActive, ExpiresAt: copyTime(grant.ExpiresAt), CreatedAt: now, UpdatedAt: now, Revision: 1}
	connection.ReturnTo = tx.ReturnTo
	if err = s.repository.SaveConnection(ctx, connection, connectionCredential{ConnectionID: id, Token: wrapped, ExpiresAt: copyTime(grant.ExpiresAt), RefreshTokenExpiresAt: copyTime(grant.RefreshTokenExpiresAt)}); err != nil {
		return ContentConnection{}, err
	}
	return connection, nil
}

func (s *service) ListConnections(ctx context.Context, principal Principal, workspaceID string) ([]ContentConnection, error) {
	if strings.TrimSpace(principal.SubjectID) == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	connections, err := s.repository.ListConnections(ctx, workspaceID, principal.SubjectID)
	if err != nil {
		return nil, err
	}
	for index, connection := range connections {
		connections[index], err = s.larkConnectionView(ctx, connection)
		if err != nil {
			return nil, err
		}
	}
	return connections, nil
}

func (s *service) RevokeConnection(ctx context.Context, principal Principal, connectionID string) error {
	connection, _, err := s.repository.GetConnection(ctx, strings.TrimSpace(connectionID))
	if err != nil {
		return err
	}
	if connection.OwnerUserID != principal.SubjectID || !principal.CanAccessWorkspace(connection.WorkspaceID) {
		return ErrForbidden
	}
	return s.repository.RevokeConnection(ctx, connection.ID, s.now())
}

// ResolveTaskGrant returns only a non-secret, revisioned authorization handle.
// The caller never receives the underlying SaaS token.
func (s *service) ResolveTaskGrant(ctx context.Context, request connectorbroker.ResolveGrantRequest) (connectorbroker.Grant, error) {
	request.Provider = normalizeProvider(request.Provider)
	if !validResolveGrantRequest(request) {
		return connectorbroker.Grant{}, ErrInvalid
	}
	connections, err := s.repository.ListConnections(ctx, request.WorkspaceID, request.UserID)
	if err != nil {
		return connectorbroker.Grant{}, err
	}
	for _, connection := range connections {
		if !matchesGrantConnection(connection, request) {
			continue
		}
		grant := connectorGrant(connection)
		if s.ValidateTaskGrant(ctx, grant) == nil {
			return grant, nil
		}
	}
	return connectorbroker.Grant{}, ErrNotFound
}

func validResolveGrantRequest(request connectorbroker.ResolveGrantRequest) bool {
	return strings.TrimSpace(request.OrganizationID) != "" &&
		strings.TrimSpace(request.WorkspaceID) != "" &&
		strings.TrimSpace(request.UserID) != "" &&
		request.Provider != ""
}

func matchesGrantConnection(connection ContentConnection, request connectorbroker.ResolveGrantRequest) bool {
	return connection.OrganizationID == request.OrganizationID &&
		connection.Provider == request.Provider &&
		connection.Status == ConnectionActive
}

func (s *service) ValidateTaskGrant(ctx context.Context, grant connectorbroker.Grant) error {
	connection, _, err := s.repository.GetConnection(ctx, strings.TrimSpace(grant.ConnectionID))
	if err != nil {
		return err
	}
	if connection.Status != ConnectionActive || connection.Revision != grant.Revision || connection.OrganizationID != grant.OrganizationID || connection.WorkspaceID != grant.WorkspaceID || connection.OwnerUserID != grant.OwnerUserID || connection.Provider != normalizeProvider(grant.Provider) {
		return ErrConnectionRevoked
	}
	_, ok := s.provider(ctx, connection.OrganizationID, connection.Provider, PurposeContentGrant)
	if !ok {
		return ErrProviderUnavailable
	}
	return nil
}

func (s *service) FetchTaskDocument(ctx context.Context, request connectorbroker.FetchDocumentRequest) (connectorbroker.ExternalDocument, error) {
	if err := s.ValidateTaskGrant(ctx, request.Grant); err != nil {
		return connectorbroker.ExternalDocument{}, err
	}
	connection, credential, err := s.repository.GetConnection(ctx, request.Grant.ConnectionID)
	if err != nil {
		return connectorbroker.ExternalDocument{}, err
	}
	runtime, ok := s.provider(ctx, connection.OrganizationID, connection.Provider, PurposeContentGrant)
	if !ok {
		return connectorbroker.ExternalDocument{}, ErrProviderUnavailable
	}
	document, _, err := s.fetchGrantedDocument(ctx, connection, credential, runtime, strings.TrimSpace(request.URL))
	if err != nil {
		return connectorbroker.ExternalDocument{}, err
	}
	if err = s.ValidateTaskGrant(ctx, request.Grant); err != nil {
		return connectorbroker.ExternalDocument{}, err
	}
	if document.Ref.Provider != connection.Provider || strings.TrimSpace(document.Ref.ExternalDocumentID) == "" || strings.TrimSpace(document.Ref.CanonicalURL) == "" || strings.TrimSpace(document.Markdown) == "" {
		return connectorbroker.ExternalDocument{}, ErrInvalid
	}
	return connectorbroker.ExternalDocument{Provider: document.Ref.Provider, ExternalDocumentID: document.Ref.ExternalDocumentID, CanonicalURL: document.Ref.CanonicalURL, ExternalRevision: document.Ref.ExternalRevision, Title: document.Title, Markdown: document.Markdown}, nil
}

func connectorGrant(connection ContentConnection) connectorbroker.Grant {
	return connectorbroker.Grant{ConnectionID: connection.ID, Provider: connection.Provider, Revision: connection.Revision, OrganizationID: connection.OrganizationID, WorkspaceID: connection.WorkspaceID, OwnerUserID: connection.OwnerUserID}
}

func (s *service) unwrapLegacyGrantedCredential(ctx context.Context, connection ContentConnection, credential connectionCredential, provider Provider) (grantedCredential, error) {
	payload, err := s.unwrap(ctx, credential.Token, []byte("enterpriseconnector:connection:"+connection.ID))
	if err != nil {
		return grantedCredential{}, err
	}
	grant := grantedCredential{ExpiresAt: copyTime(credential.ExpiresAt)}
	parts := strings.SplitN(string(payload), "\n", 2)
	grant.AccessToken = parts[0]
	if len(parts) == 2 {
		grant.RefreshToken = parts[1]
	}
	if credential.ExpiresAt == nil || s.now().Before(*credential.ExpiresAt) {
		return grant, nil
	}
	refreshed, err := provider.RefreshContentGrant(ctx, grant.RefreshToken)
	if err != nil || refreshed.AccessToken == "" {
		return grantedCredential{}, ErrConnectionRevoked
	}
	payload = []byte(refreshed.AccessToken + "\n" + refreshed.RefreshToken)
	wrapper, err := s.wrap(ctx, payload, []byte("enterpriseconnector:connection:"+connection.ID))
	if err != nil {
		return grantedCredential{}, err
	}
	if err = s.repository.UpdateCredential(ctx, connection.ID, connectionCredential{ConnectionID: connection.ID, Token: wrapper, ExpiresAt: copyTime(refreshed.ExpiresAt)}, s.now()); err != nil {
		return grantedCredential{}, err
	}
	return refreshed, nil
}

func (s *service) SyncURL(ctx context.Context, principal Principal, request SyncURLRequest) (result SyncResult, finalErr error) {
	started := s.now()
	defer s.recordSyncURLRun(ctx, request, started, &result, &finalErr)
	connection, runtime, document, grant, err := s.loadAndFetchSyncDocument(ctx, principal, request)
	if err != nil {
		return SyncResult{}, err
	}
	stablePath, tenant, digest, err := prepareSyncImportMetadata(connection, document)
	if err != nil {
		return SyncResult{}, err
	}
	if err = s.verifyGrantUse(ctx, connection, grant, runtime); err != nil {
		return SyncResult{}, err
	}
	imported, err := s.importer.ImportExternalDocument(ctx, ImportExternalDocumentRequest{ProjectID: request.ProjectID, WorkspaceID: connection.WorkspaceID, ActorID: principal.SubjectID, IsWorkspaceAdmin: principal.CanAdminWorkspace(connection.WorkspaceID), Tenant: tenant, Path: stablePath, Source: document.Ref, Title: document.Title, Markdown: document.Markdown, SHA256: hex.EncodeToString(digest[:])})
	if err != nil {
		return SyncResult{}, err
	}
	return SyncResult{Status: imported.Status, ConnectionID: connection.ID, ExternalDocument: document.Ref, KnowledgePageID: imported.PageID, Revision: imported.Revision}, nil
}

func (s *service) recordSyncURLRun(ctx context.Context, request SyncURLRequest, started time.Time, result *SyncResult, finalErr *error) {
	if request.ConnectionID == "" {
		return
	}
	status := result.Status
	if *finalErr != nil {
		status = SyncFailed
	}
	run := SyncRun{ID: mustID(s.newID, "sync-"), ConnectionID: request.ConnectionID, ProjectID: request.ProjectID, Status: status, StartedAt: started, FinishedAt: s.now()}
	if *finalErr != nil {
		run.Failure = (*finalErr).Error()
	}
	if result.ExternalDocument.ExternalDocumentID != "" {
		run.DocumentID = result.ExternalDocument.ExternalDocumentID
	}
	_ = s.repository.RecordSyncRun(context.WithoutCancel(ctx), run)
}

func (s *service) loadAndFetchSyncDocument(ctx context.Context, principal Principal, request SyncURLRequest) (ContentConnection, providerRuntime, fetchedDocument, grantedCredential, error) {
	if !validSyncURLRequest(principal, request) {
		return ContentConnection{}, providerRuntime{}, fetchedDocument{}, grantedCredential{}, ErrInvalid
	}
	connection, credential, err := s.repository.GetConnection(ctx, request.ConnectionID)
	if err != nil {
		return ContentConnection{}, providerRuntime{}, fetchedDocument{}, grantedCredential{}, err
	}
	if err := validateSyncConnectionAccess(principal, connection); err != nil {
		return ContentConnection{}, providerRuntime{}, fetchedDocument{}, grantedCredential{}, err
	}
	runtime, ok := s.provider(ctx, connection.OrganizationID, connection.Provider, PurposeContentGrant)
	if !ok {
		return ContentConnection{}, providerRuntime{}, fetchedDocument{}, grantedCredential{}, ErrProviderUnavailable
	}
	document, grant, err := s.fetchGrantedDocument(ctx, connection, credential, runtime, request.URL)
	if err != nil {
		return ContentConnection{}, providerRuntime{}, fetchedDocument{}, grantedCredential{}, err
	}
	return connection, runtime, document, grant, nil
}

func validSyncURLRequest(principal Principal, request SyncURLRequest) bool {
	return strings.TrimSpace(request.ProjectID) != "" &&
		strings.TrimSpace(request.ConnectionID) != "" &&
		strings.TrimSpace(request.URL) != "" &&
		strings.TrimSpace(principal.SubjectID) != ""
}

func validateSyncConnectionAccess(principal Principal, connection ContentConnection) error {
	if connection.OwnerUserID != principal.SubjectID || !principal.CanAccessWorkspace(connection.WorkspaceID) || !principal.CanAdminWorkspace(connection.WorkspaceID) {
		return ErrForbidden
	}
	if connection.Status == ConnectionRevoked {
		return ErrConnectionRevoked
	}
	return nil
}

func prepareSyncImportMetadata(connection ContentConnection, document fetchedDocument) (string, string, [sha256.Size]byte, error) {
	if document.Ref.Provider != connection.Provider || strings.TrimSpace(document.Ref.ExternalDocumentID) == "" || strings.TrimSpace(document.Ref.CanonicalURL) == "" || strings.TrimSpace(document.Markdown) == "" {
		return "", "", [sha256.Size]byte{}, ErrInvalid
	}
	stablePath, err := externalKnowledgePath(connection.Provider, document.Ref.ExternalDocumentID)
	if err != nil {
		return "", "", [sha256.Size]byte{}, err
	}
	tenant := connection.ExternalTenantID
	if tenant == "" {
		if parsed, parseErr := url.Parse(document.Ref.CanonicalURL); parseErr == nil {
			tenant = strings.ToLower(parsed.Hostname())
		}
	}
	if tenant == "" {
		return "", "", [sha256.Size]byte{}, ErrInvalid
	}
	return stablePath, tenant, sha256.Sum256([]byte(document.Markdown)), nil
}

func cloneStrings(values []string) []string { return append([]string(nil), values...) }

func copyTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

// externalKnowledgePath turns provider-controlled identity into a stable,
// project-local Markdown path.  It rejects separators and dot files instead
// of sanitising them into a potentially colliding identity.
func validExternalPathSegment(value string, maxLen int) bool {
	if value == "" || strings.HasPrefix(value, ".") || len(value) > maxLen {
		return false
	}
	for _, character := range value {
		if !isExternalDocumentIDChar(character) {
			return false
		}
	}
	return true
}

func externalKnowledgePath(provider, documentID string) (string, error) {
	provider = normalizeProvider(provider)
	documentID = strings.TrimSpace(documentID)
	if !validExternalPathSegment(provider, 64) || !validExternalPathSegment(documentID, 180) {
		return "", ErrInvalid
	}
	return "external/" + provider + "/" + documentID + ".md", nil
}

func isExternalDocumentIDChar(character rune) bool {
	if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' {
		return true
	}
	return character >= '0' && character <= '9' || character == '-' || character == '_' || character == '.'
}
