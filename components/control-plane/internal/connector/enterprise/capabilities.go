package enterpriseconnector

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ProviderCapabilities 是服务端提供方合同，控制页面展示和服务端可写能力。
type ProviderCapabilities struct {
	AccountLogin   bool `json:"accountLogin"`
	Documents      bool `json:"documents"`
	IMChatBot      bool `json:"imChatBot"`
	OrganizationIM bool `json:"organizationIM"`
	AutoProvision  bool `json:"autoProvision"`
}

func CapabilitiesForProvider(provider string) ProviderCapabilities {
	switch provider {
	case "lark", "feishu", "slack", "wecom", "dingtalk":
		return ProviderCapabilities{AccountLogin: true, Documents: true, IMChatBot: true, OrganizationIM: true, AutoProvision: true}
	default:
		return ProviderCapabilities{}
	}
}

// allowsCredentialFreeIMActivation 允许企微与钉钉在不配置 OAuth 登录凭据的情况下仅作为组织 IM 渠道激活。
func allowsCredentialFreeIMActivation(id string) bool { return id == "wecom" || id == "dingtalk" }

func providerCallbacks(value ProviderConfig) ProviderConfig {
	base := strings.TrimRight(strings.TrimSpace(value.PublicBaseURL), "/")
	if base == "" {
		value.LoginCallbackURL = ""
	} else {
		value.LoginCallbackURL = base + "/auth/enterprise/" + value.ID + "/callback"
	}
	return value
}

func validateSupportedCapabilities(config ProviderConfig) error {
	c := CapabilitiesForProvider(config.ID)
	if !c.AccountLogin && !c.OrganizationIM || config.LoginEnabled && !c.AccountLogin || config.ContentEnabled && !c.Documents || config.MessageEnabled && !c.IMChatBot || config.AutoProvision && !c.AutoProvision {
		return ErrInvalid
	}
	return nil
}

// IMApplicationClaimedError reports which existing Managed Agent or platform bot
// already owns the conflicting IM application ID.
type IMApplicationClaimedError struct {
	AppID      string
	HolderKind string
	HolderName string
	HolderID   string
}

func (e *IMApplicationClaimedError) Error() string {
	if e != nil && strings.TrimSpace(e.HolderName) != "" {
		return "IM application is already bound to " + e.HolderName
	}
	return ErrIMApplicationClaimed.Error()
}

func (e *IMApplicationClaimedError) Unwrap() error { return ErrIMApplicationClaimed }

func normalizeIMProviderFamily(providerID string) string {
	family := strings.ToLower(strings.TrimSpace(providerID))
	if family == "feishu" {
		return "lark"
	}
	return family
}

// CheckIMApplicationClaim prechecks im_application_claims before running remote
// provider credential verification so occupied App IDs return a 409 conflict
// naming the existing holder immediately.
func (r *PostgresRepository) CheckIMApplicationClaim(ctx context.Context, organizationID, providerID, appID string) error {
	family := normalizeIMProviderFamily(providerID)
	trimmedApp := strings.TrimSpace(appID)
	if r == nil || r.pool == nil || family == "" || trimmedApp == "" {
		return nil
	}
	table, connID, found, err := r.lookupIMClaim(ctx, family, trimmedApp)
	if err != nil || !found {
		return err
	}
	selfID := strings.TrimSpace(organizationID) + ":" + strings.ToLower(strings.TrimSpace(providerID))
	if table == "enterprise_connector_provider_configs" && connID == selfID {
		return nil
	}
	return r.resolveIMClaimHolder(ctx, table, connID, trimmedApp)
}

func (r *PostgresRepository) lookupIMClaim(ctx context.Context, family, appID string) (string, string, bool, error) {
	var table, connID string
	err := r.pool.QueryRow(ctx, `SELECT connection_table, connection_id FROM im_application_claims WHERE provider_family=$1 AND app_id=$2`, family, appID).Scan(&table, &connID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return table, connID, true, nil
}

func (r *PostgresRepository) resolveIMClaimConflict(ctx context.Context, providerID, appID string) error {
	family := normalizeIMProviderFamily(providerID)
	trimmedApp := strings.TrimSpace(appID)
	if r == nil || r.pool == nil || family == "" || trimmedApp == "" {
		return ErrIMApplicationClaimed
	}
	var table, connID string
	if err := r.pool.QueryRow(ctx, `SELECT connection_table, connection_id FROM im_application_claims WHERE provider_family=$1 AND app_id=$2`, family, trimmedApp).Scan(&table, &connID); err != nil {
		return ErrIMApplicationClaimed
	}
	return r.resolveIMClaimHolder(ctx, table, connID, trimmedApp)
}

func (r *PostgresRepository) resolveIMClaimHolder(ctx context.Context, table, connID, appID string) error {
	if table == "autopilot_im_connections" {
		var agentID, name string
		if err := r.pool.QueryRow(ctx, `SELECT a.id, COALESCE(NULLIF(a.body->>'name', ''), a.slug, a.id) FROM autopilot_im_connections c JOIN autopilot_managed_agents a ON a.workspace_id=c.workspace_id AND a.id=c.agent_id WHERE c.id=$1`, connID).Scan(&agentID, &name); err == nil && name != "" {
			return &IMApplicationClaimedError{AppID: appID, HolderKind: "managed_agent", HolderName: name, HolderID: agentID}
		}
	}
	if table == "enterprise_connector_provider_configs" || table == "im_bot_connections" {
		return &IMApplicationClaimedError{AppID: appID, HolderKind: "platform_bot", HolderID: connID}
	}
	return ErrIMApplicationClaimed
}
