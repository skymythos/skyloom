package identity

import (
	"context"
	"errors"
	"strings"
)

// IdentityLinkStatus 描述当前已登录用户在本组织内的密码与企业身份绑定状态。
type IdentityLinkStatus struct {
	HasPassword bool
	Link        *IdentityLink
}

func firstNonBlank(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func validExternalIdentity(external ExternalIdentity) bool {
	fields := []struct {
		value string
		limit int
	}{
		{external.OrganizationID, 128},
		{external.ConnectionID, 128},
		{external.Provider, 64},
		{external.ExternalTenantID, 512},
		{external.Issuer, 512},
		{external.Subject, 512},
	}
	for _, field := range fields {
		if field.value == "" || len(field.value) > field.limit {
			return false
		}
	}
	return len(external.ExternalUnionID) <= 512
}

func normalizeExternalIdentity(external ExternalIdentity, config ExternalLoginConfig) (ExternalIdentity, bool) {
	external.ConnectionID = strings.TrimSpace(external.ConnectionID)
	external.OrganizationID = firstNonBlank(external.OrganizationID, config.OrganizationID, DefaultOrganizationID)
	external.Provider = strings.ToLower(strings.TrimSpace(external.Provider))
	external.Issuer = strings.TrimSpace(external.Issuer)
	external.ExternalTenantID = firstNonBlank(external.ExternalTenantID, config.ExternalTenantID, external.Issuer)
	external.Subject = strings.TrimSpace(external.Subject)
	external.ExternalUnionID = strings.TrimSpace(external.ExternalUnionID)
	external.Email = strings.ToLower(strings.TrimSpace(external.Email))
	external.DisplayName = strings.TrimSpace(external.DisplayName)
	return external, validExternalIdentity(external)
}

// ActiveIdentityLink 返回有效浏览器会话用户的本地密码配置状态及当前组织的活跃外部身份绑定。
func (s *Service) ActiveIdentityLink(ctx context.Context, token, organizationID string) (IdentityLinkStatus, error) {
	organizationID = normalizeOrganizationID(organizationID)
	_, user, err := s.passwordSession(ctx, s.repository, token)
	if err != nil {
		return IdentityLinkStatus{}, err
	}
	status := IdentityLinkStatus{HasPassword: user.PasswordHash != ""}
	link, err := s.repository.FindActiveUserIdentityLink(ctx, organizationID, user.ID)
	if errors.Is(err, ErrNotFound) {
		return status, nil
	}
	if err != nil {
		return IdentityLinkStatus{}, err
	}
	if _, resolveErr := s.ResolveLinkedPrincipal(ctx, ExternalIdentityReference{
		OrganizationID: link.OrganizationID, ConnectionID: link.ConnectionID, Provider: link.Provider,
		ExternalTenantID: link.ExternalTenantID, Issuer: link.Issuer, Subject: link.Subject,
	}); resolveErr == nil {
		status.Link = &link
	} else if !errors.Is(resolveErr, ErrAuthenticationFailed) {
		return IdentityLinkStatus{}, resolveErr
	}
	return status, nil
}

// BindExternalIdentity 在同一组织内将已认证的人类账号与外部 IM 身份 1:1 绑定。
// 若目标外部身份已被其他账号占用则拒绝抢占；若当前账号已有旧活跃绑定则停用后替换为新绑定。
func (s *Service) BindExternalIdentity(ctx context.Context, userID string, external ExternalIdentity) (IdentityLink, error) {
	userID = strings.TrimSpace(userID)
	normalized, ok := normalizeExternalIdentity(external, ExternalLoginConfig{})
	if userID == "" || !ok {
		return IdentityLink{}, ErrAuthenticationFailed
	}
	var linked IdentityLink
	err := s.repository.WithTx(ctx, func(repo Repository) error {
		var txErr error
		linked, txErr = s.bindExternalIdentityTx(ctx, repo, userID, normalized)
		return txErr
	})
	if err != nil {
		return IdentityLink{}, err
	}
	return linked, nil
}

func (s *Service) bindExternalIdentityTx(ctx context.Context, repo Repository, userID string, external ExternalIdentity) (IdentityLink, error) {
	if err := ensureUserActiveInOrganization(ctx, repo, userID, external.OrganizationID); err != nil {
		return IdentityLink{}, err
	}
	existing, findErr := repo.FindActiveExternalIdentityLink(ctx, external.OrganizationID, external.Provider, external.ExternalTenantID, external.Issuer, external.Subject)
	if findErr == nil {
		if existing.UserID == userID && existing.ConnectionID == external.ConnectionID {
			if err := backfillBoundLinkUnionID(ctx, repo, &existing, external.ExternalUnionID); err != nil {
				return IdentityLink{}, err
			}
			return existing, nil
		}
		if existing.UserID != userID {
			return IdentityLink{}, ErrExternalIdentityAlreadyLinked
		}
	} else if !errors.Is(findErr, ErrNotFound) {
		return IdentityLink{}, findErr
	}
	if external.ExternalUnionID != "" {
		if unionExisting, unionErr := repo.FindActiveExternalIdentityLinkByUnionID(ctx, external.OrganizationID, external.Provider, external.ExternalTenantID, external.ExternalUnionID); unionErr == nil {
			if unionExisting.UserID != userID {
				return IdentityLink{}, ErrExternalIdentityAlreadyLinked
			}
		} else if !errors.Is(unionErr, ErrNotFound) {
			return IdentityLink{}, unionErr
		}
	}
	now := s.now().UTC()
	if _, err := repo.DeactivateUserIdentityLinks(ctx, external.OrganizationID, userID, now); err != nil {
		return IdentityLink{}, err
	}
	link := IdentityLink{
		OrganizationID:   external.OrganizationID,
		ConnectionID:     external.ConnectionID,
		Provider:         external.Provider,
		ExternalTenantID: external.ExternalTenantID,
		Issuer:           external.Issuer,
		Subject:          external.Subject,
		ExternalUnionID:  external.ExternalUnionID,
		UserID:           userID,
		Status:           "active",
		CreatedAt:        now,
	}
	if err := repo.CreateIdentityLink(ctx, link); err != nil {
		if errors.Is(err, ErrConflict) {
			return IdentityLink{}, ErrExternalIdentityAlreadyLinked
		}
		return IdentityLink{}, err
	}
	return link, nil
}

// UnbindExternalIdentity 在校验有效会话且已设置本地密码后，停用当前用户在组织中的外部身份绑定。
func (s *Service) UnbindExternalIdentity(ctx context.Context, token, organizationID string) error {
	organizationID = normalizeOrganizationID(organizationID)
	return s.repository.WithTx(ctx, func(repo Repository) error {
		_, user, err := s.passwordSession(ctx, repo, token)
		if err != nil {
			return err
		}
		if user.PasswordHash == "" {
			return ErrPasswordRequiredBeforeUnbind
		}
		count, err := repo.DeactivateUserIdentityLinks(ctx, organizationID, user.ID, s.now().UTC())
		if err != nil {
			return err
		}
		if count == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func hasActiveOrganization(orgs []Organization, organizationID string) bool {
	for _, org := range orgs {
		if org.ID == organizationID && org.Status == OrganizationActive {
			return true
		}
	}
	return false
}

func ensureUserActiveInOrganization(ctx context.Context, repo Repository, userID, organizationID string) error {
	organization, err := repo.FindOrganization(ctx, organizationID)
	if err != nil || activeOrganization(organization) != nil {
		return ErrAuthenticationFailed
	}
	user, err := repo.FindUserByID(ctx, userID)
	if err != nil || user.Status != UserActive || user.IsService() {
		return ErrAuthenticationFailed
	}
	admin, err := repo.IsSystemAdmin(ctx, user.ID)
	if err != nil {
		return err
	}
	orgs, err := repo.ListOrganizations(ctx, user.ID, admin)
	if err != nil || !hasActiveOrganization(orgs, organizationID) {
		return ErrAuthenticationFailed
	}
	return nil
}

func backfillIdentityLinkUnionID(ctx context.Context, repo Repository, link IdentityLink, unionID string) error {
	if unionID == "" || link.ExternalUnionID != "" {
		return nil
	}
	return repo.UpdateIdentityLinkUnionID(ctx, link.OrganizationID, link.ConnectionID, link.Provider, link.ExternalTenantID, link.Issuer, link.Subject, unionID)
}

func backfillBoundLinkUnionID(ctx context.Context, repo Repository, link *IdentityLink, unionID string) error {
	if err := backfillIdentityLinkUnionID(ctx, repo, *link, unionID); err != nil {
		if errors.Is(err, ErrConflict) {
			return ErrExternalIdentityAlreadyLinked
		}
		return err
	}
	if unionID != "" && link.ExternalUnionID == "" {
		link.ExternalUnionID = unionID
	}
	return nil
}

func resolveUserByExternalUnionID(ctx context.Context, repo Repository, external ExternalIdentity) (User, bool, error) {
	if external.ExternalUnionID == "" {
		return User{}, false, nil
	}
	unionLink, err := repo.FindActiveExternalIdentityLinkByUnionID(ctx, external.OrganizationID, external.Provider, external.ExternalTenantID, external.ExternalUnionID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return User{}, false, nil
		}
		return User{}, false, err
	}
	user, err := repo.FindUserByID(ctx, unionLink.UserID)
	if err != nil || user.Status != UserActive || user.IsService() {
		return User{}, false, ErrAuthenticationFailed
	}
	return user, true, nil
}

func normalizeUnionLookupInput(organizationID, provider, externalTenantID, unionID string) (string, string, string, string, bool) {
	organizationID = normalizeOrganizationID(organizationID)
	provider = strings.ToLower(strings.TrimSpace(provider))
	externalTenantID = strings.TrimSpace(externalTenantID)
	unionID = strings.TrimSpace(unionID)
	ok := organizationID != "" && provider != "" && externalTenantID != "" && unionID != ""
	return organizationID, provider, externalTenantID, unionID, ok
}

func normalizeExternalIdentityReference(reference ExternalIdentityReference) (ExternalIdentityReference, bool) {
	reference.OrganizationID = strings.TrimSpace(reference.OrganizationID)
	reference.ConnectionID = strings.TrimSpace(reference.ConnectionID)
	reference.Provider = strings.ToLower(strings.TrimSpace(reference.Provider))
	reference.ExternalTenantID = strings.TrimSpace(reference.ExternalTenantID)
	reference.Issuer = strings.TrimSpace(reference.Issuer)
	reference.Subject = strings.TrimSpace(reference.Subject)
	ok := reference.OrganizationID != "" && reference.ConnectionID != "" &&
		reference.Provider != "" && reference.ExternalTenantID != "" &&
		reference.Issuer != "" && reference.Subject != ""
	return reference, ok
}

func (s *Service) resolvePrincipalForActiveLink(ctx context.Context, link IdentityLink, organizationID string, inactiveErr error) (Principal, error) {
	if link.Status != "active" || link.DeactivatedAt != nil {
		return Principal{}, inactiveErr
	}
	principal, err := s.ResolveActivePrincipal(ctx, link.UserID)
	if err != nil {
		return Principal{}, err
	}
	if principal.IsService() || !hasActiveOrganization(principal.Organizations, organizationID) {
		return Principal{}, ErrAuthenticationFailed
	}
	return principal, nil
}

// ResolveLinkedPrincipal authenticates a background enterprise event against
// the same explicit IdentityLink used by browser OAuth, without issuing or
// extending a browser session. Every namespace component is required so a
// provider subject cannot be replayed across organizations, tenants or app
// connections.
func (s *Service) ResolveLinkedPrincipal(ctx context.Context, reference ExternalIdentityReference) (Principal, error) {
	ref, ok := normalizeExternalIdentityReference(reference)
	if !ok {
		return Principal{}, ErrAuthenticationFailed
	}
	link, err := s.repository.FindIdentityLink(ctx, ref.OrganizationID, ref.ConnectionID, ref.Provider, ref.ExternalTenantID, ref.Issuer, ref.Subject)
	if err != nil {
		return Principal{}, ErrAuthenticationFailed
	}
	return s.resolvePrincipalForActiveLink(ctx, link, ref.OrganizationID, ErrAuthenticationFailed)
}

// ResolveLinkedPrincipalByUnionID 按企业 IM 跨应用统一的 union_id 解析已绑定的活跃平台用户 Principal。
func (s *Service) ResolveLinkedPrincipalByUnionID(ctx context.Context, organizationID, provider, externalTenantID, unionID string) (Principal, error) {
	return s.resolveLinkedPrincipal(ctx, organizationID, provider, externalTenantID, unionID, s.repository.FindActiveExternalIdentityLinkByUnionID)
}

// ResolveLinkedPrincipalBySubject 按 (organizationID, provider, externalTenantID, subject) 解析已绑定的活跃平台用户 Principal。
func (s *Service) ResolveLinkedPrincipalBySubject(ctx context.Context, organizationID, provider, externalTenantID, subject string) (Principal, error) {
	return s.resolveLinkedPrincipal(ctx, organizationID, provider, externalTenantID, subject, s.repository.FindActiveExternalIdentityLinkBySubject)
}

func (s *Service) resolveLinkedPrincipal(
	ctx context.Context,
	organizationID, provider, externalTenantID, identifier string,
	find func(ctx context.Context, organizationID, provider, externalTenantID, identifier string) (IdentityLink, error),
) (Principal, error) {
	organizationID, provider, externalTenantID, identifier, ok := normalizeUnionLookupInput(organizationID, provider, externalTenantID, identifier)
	if !ok {
		return Principal{}, ErrAuthenticationFailed
	}
	if organization, err := s.repository.FindOrganization(ctx, organizationID); err != nil || activeOrganization(organization) != nil {
		return Principal{}, ErrAuthenticationFailed
	}
	link, err := find(ctx, organizationID, provider, externalTenantID, identifier)
	if errors.Is(err, ErrNotFound) {
		return Principal{}, ErrExternalIdentityNotBound
	}
	if err != nil {
		return Principal{}, err
	}
	return s.resolvePrincipalForActiveLink(ctx, link, organizationID, ErrExternalIdentityNotBound)
}

func normalizeOrganizationID(organizationID string) string {
	organizationID = strings.TrimSpace(organizationID)
	if organizationID == "" {
		return DefaultOrganizationID
	}
	return organizationID
}
