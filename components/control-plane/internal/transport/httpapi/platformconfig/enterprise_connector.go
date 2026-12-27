package platformconfighttp

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) enterpriseConnector(w http.ResponseWriter, r *http.Request, operation string) {
	if h.config.Enterprise == nil {
		h.unavailable(w, r, "enterprise_connector")
		return
	}
	platform := operation == "enterprise-connector/get" || operation == "enterprise-connector/save" || operation == "enterprise-connector/activate" || operation == "enterprise-connector/verify-credentials" || operation == "enterprise-connector/message-status"
	principal, ok := h.principal(w, r, platform)
	if !ok {
		return
	}
	domainPrincipal := enterprisePrincipal(principal)
	switch operation {
	case "enterprise-connector/get":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "organizationId", Required: true}, {Name: "provider", Required: true}}})
		if err != nil || !supportedEnterpriseProvider(values.String("provider")) {
			h.invalid(w, r)
			return
		}
		items, err := h.config.Enterprise.ListProviderConfigs(r.Context(), domainPrincipal, values.String("organizationId"))
		if err != nil {
			h.enterpriseFailure(w, r, err)
			return
		}
		configuration := enterpriseconnector.ProviderConfig{OrganizationID: values.String("organizationId"), ID: values.String("provider"), Name: enterpriseProviderName(values.String("provider")), Region: enterpriseProviderRegion(values.String("provider")), Capabilities: enterpriseconnector.CapabilitiesForProvider(values.String("provider"))}
		for _, item := range items {
			if item.ID == values.String("provider") {
				response.OK(w, r, item)
				return
			}
			// 所有已保存配置携带同一组织策略快照；新渠道也必须沿用该 CAS 版本。
			configuration.PolicyRevision = item.PolicyRevision
		}
		if projector, ok := h.config.Enterprise.(interface {
			ProjectConsoleAddress(context.Context, enterpriseconnector.ProviderConfig) (enterpriseconnector.ProviderConfig, error)
		}); ok {
			configuration, err = projector.ProjectConsoleAddress(r.Context(), configuration)
			if err != nil {
				h.enterpriseFailure(w, r, err)
				return
			}
		}
		response.OK(w, r, configuration)
	case "enterprise-connector/save":
		var input struct {
			OrganizationID   string                             `json:"organizationId"`
			Provider         string                             `json:"provider"`
			Region           enterpriseconnector.ProviderRegion `json:"region"`
			AppID            string                             `json:"appId"`
			BotID            string                             `json:"botId,omitempty"`
			ExternalTenantID string                             `json:"externalTenantId"`
			AppSecret        *string                            `json:"appSecret,omitempty"`
			BotToken         *string                            `json:"botToken,omitempty"`
			AppToken         *string                            `json:"appToken,omitempty"`
			SigningSecret    *string                            `json:"signingSecret,omitempty"`
			BotSecret        *string                            `json:"botSecret,omitempty"`
			PublicBaseURL    string                             `json:"publicBaseUrl"`
			LoginEnabled     bool                               `json:"loginEnabled"`
			ContentEnabled   bool                               `json:"contentEnabled"`
			LarkCLIEnabled   *bool                              `json:"larkCLIEnabled,omitempty"`
			MessageEnabled   bool                               `json:"messageEnabled"`
			AutoProvision    bool                               `json:"autoProvision"`
			ExpectedRevision uint64                             `json:"expectedRevision"`
		}
		if !h.json(w, r, &input) || !supportedEnterpriseProvider(input.Provider) {
			if !supportedEnterpriseProvider(input.Provider) {
				h.invalid(w, r)
			}
			return
		}
		cliEnabled := input.LarkCLIEnabled != nil && *input.LarkCLIEnabled
		item, err := h.config.Enterprise.SaveProviderConfig(r.Context(), domainPrincipal, enterpriseconnector.SaveProviderConfigRequest{Config: enterpriseconnector.ProviderConfig{OrganizationID: input.OrganizationID, ID: input.Provider, Name: enterpriseProviderName(input.Provider), Region: input.Region, AppID: input.AppID, BotID: input.BotID, ExternalTenantID: input.ExternalTenantID, PublicBaseURL: input.PublicBaseURL, LoginEnabled: input.LoginEnabled, ContentEnabled: input.ContentEnabled, LarkCLIEnabled: cliEnabled, MessageEnabled: input.MessageEnabled, AutoProvision: input.AutoProvision}, AppSecret: input.AppSecret, BotToken: input.BotToken, AppToken: input.AppToken, SigningSecret: input.SigningSecret, BotSecret: input.BotSecret, ExpectedRevision: input.ExpectedRevision, LarkCLIUnchanged: input.LarkCLIEnabled == nil})
		if err != nil {
			h.enterpriseFailure(w, r, err)
			return
		}
		if input.ExpectedRevision == 0 {
			response.Created(w, r, item)
		} else {
			response.OK(w, r, item)
		}
	case "enterprise-connector/verify-credentials":
		var input enterpriseconnector.VerifyProviderCredentialsRequest
		if !h.json(w, r, &input) {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		item, err := h.config.Enterprise.VerifyProviderCredentials(r.Context(), domainPrincipal, input)
		h.writeEnterprise(w, r, item, err)
	case "enterprise-connector/message-status":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "organizationId", Required: true}, {Name: "provider", Required: true}}})
		if err != nil || !enterpriseconnector.CapabilitiesForProvider(values.String("provider")).OrganizationIM {
			h.invalid(w, r)
			return
		}
		// Reading the configuration through the domain enforces the
		// Organization Admin check before any runtime state is exposed.
		items, err := h.config.Enterprise.ListProviderConfigs(r.Context(), domainPrincipal, values.String("organizationId"))
		if err != nil {
			h.enterpriseFailure(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		response.OK(w, r, h.messageChannelStatus(r, values.String("organizationId"), values.String("provider"), items))
	case "enterprise-connector/activate":
		var input enterpriseconnector.ActivateProviderRequest
		if !h.json(w, r, &input) {
			return
		}
		item, err := h.config.Enterprise.ActivateProvider(r.Context(), domainPrincipal, input)
		h.writeEnterprise(w, r, item, err)
	case "enterprise-connector/content-grant-begin":
		var input enterpriseconnector.BeginContentGrantRequest
		if !h.json(w, r, &input) {
			return
		}
		if _, err := authz.RequireWorkspace(r.Context(), input.WorkspaceID); err != nil {
			h.authFailure(w, r, err)
			return
		}
		item, err := h.config.Enterprise.BeginContentGrant(r.Context(), domainPrincipal, input)
		h.writeEnterprise(w, r, item, err)
	case "enterprise-connector/connection-list":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "page"}, {Name: "size"}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		if _, err = authz.RequireWorkspace(r.Context(), values.String("workspaceId")); err != nil {
			h.authFailure(w, r, err)
			return
		}
		page, err := values.Pagination()
		if err != nil {
			h.invalid(w, r)
			return
		}
		items, err := h.config.Enterprise.ListConnections(r.Context(), domainPrincipal, values.String("workspaceId"))
		if err != nil {
			h.enterpriseFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "enterprise-connector/connection-revoke":
		var input struct {
			ConnectionID string `json:"connectionId"`
		}
		if !h.json(w, r, &input) {
			return
		}
		if err := h.config.Enterprise.RevokeConnection(r.Context(), domainPrincipal, input.ConnectionID); err != nil {
			h.enterpriseFailure(w, r, err)
			return
		}
		response.OK(w, r, map[string]bool{"revoked": true})
	case "enterprise-connector/document-sync-url":
		var input enterpriseconnector.SyncURLRequest
		if !h.json(w, r, &input) {
			return
		}
		item, err := h.config.Enterprise.SyncURL(r.Context(), domainPrincipal, input)
		h.writeEnterprise(w, r, item, err)
	}
}

// messageChannelStatus projects the controller state onto the saved
// configuration: a provider whose MessageEnabled flag is off is "disabled"
// whatever the controller last held, and a controller that has not yet
// picked up the saved revision reports "connecting" for that revision.
func (h *Handler) messageChannelStatus(r *http.Request, organizationID, provider string, items []enterpriseconnector.ProviderConfig) imgateway.ChannelStatus {
	status := imgateway.ChannelStatus{Provider: provider, State: imgateway.StateDisabled, UpdatedAt: time.Now().UTC()}
	for _, item := range items {
		if item.ID != provider {
			continue
		}
		status.Revision = item.Revision
		if !item.MessageEnabled {
			return status
		}
		if h.config.MessageChannels == nil {
			status.State = imgateway.StateConfigurationUnavailable
			status.LastError = "message channel controller is not running"
			return status
		}
		observed := h.config.MessageChannels.MessageChannelStatus(r.Context(), organizationID)
		switch {
		case observed.Provider == item.ID && observed.Revision == item.Revision:
			return observed
		case observed.State == imgateway.StateConfigurationUnavailable:
			status.State, status.LastError, status.UpdatedAt = observed.State, observed.LastError, observed.UpdatedAt
		default:
			status.State = imgateway.StateConnecting
		}
		return status
	}
	return status
}

func enterprisePrincipal(value iam.Principal) enterpriseconnector.Principal {
	p := enterpriseconnector.Principal{SubjectID: value.SubjectID, WorkspaceIDs: append([]string(nil), value.WorkspaceIDs...), WorkspaceOrganizations: map[string]string{}, SystemAdmin: value.HasRole(iam.RoleSystemAdmin)}
	for _, m := range value.Memberships {
		p.WorkspaceOrganizations[m.WorkspaceID] = m.OrganizationID
		if m.Role == iam.WorkspaceAdmin {
			p.WorkspaceAdminIDs = append(p.WorkspaceAdminIDs, m.WorkspaceID)
		}
	}
	for _, o := range value.Organizations {
		p.OrganizationIDs = append(p.OrganizationIDs, o.ID)
	}
	for _, m := range value.OrganizationMemberships {
		if m.Role == iam.OrganizationAdmin {
			p.OrganizationAdminIDs = append(p.OrganizationAdminIDs, m.OrganizationID)
		}
	}
	if p.SystemAdmin {
		p.WorkspaceAdminIDs = append(p.WorkspaceAdminIDs, value.WorkspaceIDs...)
	}
	return p
}
func supportedEnterpriseProvider(value string) bool {
	return value == "lark" || value == "feishu" || value == "slack" || value == "wecom" || value == "dingtalk"
}
func enterpriseProviderName(value string) string {
	if value == "wecom" {
		return "企业微信"
	}
	if value == "dingtalk" {
		return "钉钉"
	}
	if value == "slack" {
		return "Slack"
	}
	if value == "feishu" {
		return "飞书"
	}
	return "Lark"
}
func enterpriseProviderRegion(value string) enterpriseconnector.ProviderRegion {
	if value == "wecom" || value == "dingtalk" {
		return enterpriseconnector.ProviderRegionChina
	}
	if value == "slack" {
		return enterpriseconnector.ProviderRegionGlobal
	}
	if value == "lark" {
		return enterpriseconnector.ProviderRegionLark
	}
	return enterpriseconnector.ProviderRegionFeishu
}
func (h *Handler) writeEnterprise(w http.ResponseWriter, r *http.Request, value any, err error) {
	if err != nil {
		h.enterpriseFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

type enterpriseRequiredScopesData struct {
	RequiredScopes []string `json:"requiredScopes"`
}

func (h *Handler) enterpriseFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, enterpriseconnector.ErrForbidden):
		h.authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, enterpriseconnector.ErrNotFound):
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "enterprise_connector.not_found", Info: "Enterprise connector record was not found."})
	case errors.Is(err, enterpriseconnector.ErrAuthorization):
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "enterprise_connector.authorization_invalid", Info: "Enterprise authorization is invalid or expired."})
	case errors.Is(err, enterpriseconnector.ErrProviderUnavailable):
		response.Failure(w, r, response.Fault{Status: http.StatusBadGateway, Code: "enterprise_connector.provider_unavailable", Info: "Enterprise connector provider is unavailable."})
	case errors.Is(err, enterpriseconnector.ErrConnectionRevoked):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "enterprise_connector.connection_revoked", Info: "Enterprise connector connection is revoked or expired."})
	case errors.Is(err, enterpriseconnector.ErrIMApplicationClaimed):
		var claimed *enterpriseconnector.IMApplicationClaimedError
		if !errors.As(err, &claimed) || claimed.HolderKind == "" {
			response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "enterprise_connector.im_app_already_bound", Info: "IM application is already bound to another Managed Agent or platform bot."})
			return
		}
		response.Failure(w, r, response.Fault{
			Status: http.StatusConflict,
			Code:   "enterprise_connector.im_app_already_bound",
			Info:   imApplicationClaimedInfo(claimed),
			Data:   map[string]string{"holderKind": claimed.HolderKind, "holderName": claimed.HolderName, "holderId": claimed.HolderID},
		})
	case errors.Is(err, enterpriseconnector.ErrRevisionConflict):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "enterprise_connector.revision_conflict", Info: "Enterprise connector configuration changed; refresh and retry."})
	case errors.Is(err, enterpriseconnector.ErrIdentityRebindRequired):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "enterprise_connector.identity_rebind_required", Info: "Existing external identities must be rebound before switching the active enterprise provider."})
	case errors.Is(err, enterpriseconnector.ErrCredentialsRejected):
		response.Failure(w, r, response.Fault{Status: http.StatusUnprocessableEntity, Code: "enterprise_connector.credentials_rejected", Info: "The provider rejected the App ID and App Secret."})
	case errors.Is(err, enterpriseconnector.ErrApplicationScopeMissing):
		response.Failure(w, r, response.Fault{Status: http.StatusUnprocessableEntity, Code: "enterprise_connector.application_scope_missing", Info: "The application lacks permission to read its configured user scopes.", Data: enterpriseRequiredScopesData{RequiredScopes: []string{enterpriseconnector.ApplicationInfoScope}}})
	case errors.Is(err, enterpriseconnector.ErrScopeMissing):
		response.Failure(w, r, response.Fault{Status: http.StatusUnprocessableEntity, Code: "enterprise_connector.scope_missing", Info: "The provider accepted the credentials but the application lacks the " + enterpriseconnector.TenantQueryScope + " scope.", Data: enterpriseRequiredScopesData{RequiredScopes: []string{enterpriseconnector.TenantQueryScope}}})
	case errors.Is(err, enterpriseconnector.ErrSecretUnavailable):
		response.Failure(w, r, response.Fault{Status: http.StatusUnprocessableEntity, Code: "enterprise_connector.secret_unavailable", Info: "Enterprise connector secret is unavailable."})
	case errors.Is(err, enterpriseconnector.ErrInvalid):
		h.invalid(w, r)
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "enterprise_connector.operation_failed", Info: "Enterprise connector operation failed."})
	}
}

func imApplicationClaimedInfo(claimed *enterpriseconnector.IMApplicationClaimedError) string {
	if claimed.HolderKind == "managed_agent" && claimed.HolderName != "" {
		return "IM application is already bound to Managed Agent \"" + claimed.HolderName + "\"."
	}
	if claimed.HolderName != "" {
		return "IM application is already bound to " + claimed.HolderName + "."
	}
	return "IM application is already bound to another Managed Agent or platform bot."
}
