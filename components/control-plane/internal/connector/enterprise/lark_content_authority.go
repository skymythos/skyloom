package enterpriseconnector

import (
	"context"
	"strings"
)

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value != "" && !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

func hasScopes(granted, required []string) bool {
	set := make(map[string]bool, len(granted))
	for _, scope := range granted {
		set[scope] = true
	}
	for _, scope := range required {
		if !set[scope] {
			return false
		}
	}
	return true
}

func (s *service) larkContentOrganization(ctx context.Context, principal Principal, workspaceID string) (string, error) {
	organizationID := principal.WorkspaceOrganizations[workspaceID]
	if principal.SubjectID == "" || workspaceID == "" || organizationID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return "", ErrForbidden
	}
	if s.bindingGuard != nil && s.bindingGuard.CanUseOrganization(ctx, organizationID) != nil {
		return "", ErrForbidden
	}
	return organizationID, nil
}

func (s *service) readyLarkCredential(ctx context.Context, connection ContentConnection, credential connectionCredential) bool {
	now := credentialObservedTime(credential, s.now())
	if !credentialReadiness(credential, now) {
		return false
	}
	if usableLarkCredential(credential, now) || credential.RefreshState == refreshPending {
		return true
	}
	grant, err := s.decodeConnectionGrant(ctx, connection, credential)
	return err == nil && usableRefreshToken(grant, now)
}

func validLarkContentConnection(connection ContentConnection, config ProviderConfig) bool {
	return connection.Status == ConnectionActive && connection.Provider == config.ID && connection.OrganizationID == config.OrganizationID && connection.AppID != "" && connection.AppID == config.AppID && connection.ExternalTenantID != "" && connection.ExternalTenantID == config.ExternalTenantID && strings.TrimSpace(connection.ExternalSubject) != ""
}

func (s *service) recheckLarkContentUse(ctx context.Context, connection ContentConnection, config ProviderConfig, grant grantedCredential) error {
	if err := s.verifyCredentialUse(ctx, connection, grant); err != nil {
		return err
	}
	return s.recheckLarkContent(ctx, connection, config)
}

func (s *service) recheckLarkContent(ctx context.Context, connection ContentConnection, config ProviderConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	latest, _, err := s.repository.GetConnection(ctx, connection.ID)
	if err != nil || latest.Status != ConnectionActive || latest.Revision != connection.Revision {
		return ErrConnectionRevoked
	}
	current, err := s.repository.GetProviderConfig(ctx, config.OrganizationID, config.ID)
	if err != nil || current.Config.Revision != config.Revision || !current.Config.ContentEnabled {
		return ErrProviderUnavailable
	}
	return nil
}
