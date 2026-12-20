package identity

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// LinkedIdentity 返回用户在组织中已绑定的企业身份，并复核账号与组织状态。
func (s *Service) LinkedIdentity(ctx context.Context, organization, provider, user string) (IdentityLink, error) {
	link, err := s.repository.FindUserIdentityLink(ctx, organization, provider, user)
	if err != nil {
		return IdentityLink{}, err
	}
	_, err = s.ResolveLinkedPrincipal(ctx, ExternalIdentityReference{OrganizationID: link.OrganizationID, ConnectionID: link.ConnectionID, Provider: link.Provider, ExternalTenantID: link.ExternalTenantID, Issuer: link.Issuer, Subject: link.Subject})
	return link, err
}

// FindUserIdentityLink 读取用户在指定组织与提供方下的有效企业身份。
func (r *PostgresRepository) FindUserIdentityLink(ctx context.Context, organization, provider, user string) (IdentityLink, error) {
	var link IdentityLink
	err := r.query.QueryRow(ctx, `SELECT organization_id::text,connection_id,provider,external_tenant_id,issuer,subject,user_id::text,status,created_at,deactivated_at FROM identity_links WHERE organization_id=$1 AND provider=$2 AND user_id=$3 AND status='active' AND deactivated_at IS NULL`, organization, provider, user).Scan(&link.OrganizationID, &link.ConnectionID, &link.Provider, &link.ExternalTenantID, &link.Issuer, &link.Subject, &link.UserID, &link.Status, &link.CreatedAt, &link.DeactivatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return link, err
}

func filterUUIDStrings(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, value := range raw {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if _, err := uuid.Parse(trimmed); err != nil {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}
