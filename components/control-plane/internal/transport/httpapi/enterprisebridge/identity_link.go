package enterprisebridge

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const IdentityLinkProofCookie = "fusion_identity_link"

type IdentityLinkProviderView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type IdentityLinkView struct {
	Provider     string    `json:"provider"`
	ProviderName string    `json:"providerName"`
	CreatedAt    time.Time `json:"createdAt"`
}

type IdentityLinkStatusView struct {
	HasPassword    bool                      `json:"hasPassword"`
	CanUnbind      bool                      `json:"canUnbind"`
	ActiveProvider *IdentityLinkProviderView `json:"activeProvider"`
	Linked         *IdentityLinkView         `json:"linked"`
}

type beginIdentityLinkBody struct {
	Provider string `json:"provider"`
}

type identityLinkBeginResponse struct {
	URL string `json:"url"`
}

type identityLinkCodeResponse struct {
	Code string `json:"code"`
}

func (h Handler) IdentityLinkStatus(w http.ResponseWriter, r *http.Request) {
	token, ok := h.authenticatedSessionToken(w, r)
	if !ok {
		return
	}
	status, err := h.Identity.ActiveIdentityLink(r.Context(), token, identity.DefaultOrganizationID)
	if err != nil {
		if errors.Is(err, identity.ErrAuthenticationFailed) {
			writeIdentityLinkCode(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		writeIdentityLinkCode(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	view := IdentityLinkStatusView{
		HasPassword:    status.HasPassword,
		ActiveProvider: h.activeLoginProvider(r.Context(), identity.DefaultOrganizationID),
	}
	if status.Link != nil {
		view.Linked = &IdentityLinkView{
			Provider:     status.Link.Provider,
			ProviderName: h.providerDisplayName(r.Context(), identity.DefaultOrganizationID, status.Link.Provider),
			CreatedAt:    status.Link.CreatedAt,
		}
		view.CanUnbind = status.HasPassword
	}
	writeConnectorJSON(w, http.StatusOK, view)
}

func (h Handler) BeginIdentityLink(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.authenticatedPrincipalForWrite(w, r)
	if !ok {
		return
	}
	if h.Service == nil {
		writeIdentityLinkCode(w, http.StatusServiceUnavailable, "provider_unavailable")
		return
	}
	provider := h.resolveBeginProvider(w, r)
	if provider == "" {
		return
	}
	proof, proofHash, err := newIdentityLinkProof()
	if err != nil {
		writeIdentityLinkCode(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	redirect, err := h.Service.BeginIdentityLink(r.Context(), identityConnectorPrincipal(principal), enterpriseconnector.BeginIdentityLinkRequest{
		OrganizationID:   identity.DefaultOrganizationID,
		Provider:         provider,
		ReturnTo:         "/account/profile",
		BrowserProofHash: proofHash,
	})
	if err != nil {
		writeBeginIdentityLinkError(w, err)
		return
	}
	setIdentityLinkProofCookie(w, proof)
	writeConnectorJSON(w, http.StatusOK, identityLinkBeginResponse{URL: redirect.URL})
}

func (h Handler) authenticatedPrincipalForWrite(w http.ResponseWriter, r *http.Request) (identity.Principal, bool) {
	token, ok := h.authenticatedSessionToken(w, r)
	if !ok {
		return identity.Principal{}, false
	}
	if !sameOriginJSONRequest(r) {
		writeIdentityLinkCode(w, http.StatusForbidden, "invalid_origin")
		return identity.Principal{}, false
	}
	principal, valid := h.Identity.Authenticate(r.Context(), token)
	if !valid {
		writeIdentityLinkCode(w, http.StatusUnauthorized, "unauthorized")
		return identity.Principal{}, false
	}
	return principal, true
}

func (h Handler) resolveBeginProvider(w http.ResponseWriter, r *http.Request) string {
	var body beginIdentityLinkBody
	if err := decodeConnectorJSON(w, r, &body); err != nil {
		writeIdentityLinkCode(w, http.StatusBadRequest, "invalid_request")
		return ""
	}
	provider := strings.ToLower(strings.TrimSpace(body.Provider))
	if provider == "" {
		if active := h.activeLoginProvider(r.Context(), identity.DefaultOrganizationID); active != nil {
			provider = active.ID
		}
	}
	if provider == "" {
		writeIdentityLinkCode(w, http.StatusBadRequest, "provider_unavailable")
		return ""
	}
	return provider
}

func writeBeginIdentityLinkError(w http.ResponseWriter, err error) {
	if errors.Is(err, enterpriseconnector.ErrProviderUnavailable) || errors.Is(err, enterpriseconnector.ErrSecretUnavailable) {
		writeIdentityLinkCode(w, http.StatusBadGateway, "provider_unavailable")
		return
	}
	writeIdentityLinkCode(w, http.StatusBadRequest, "invalid_request")
}

func (h Handler) UnbindIdentityLink(w http.ResponseWriter, r *http.Request) {
	token, ok := h.authenticatedSessionToken(w, r)
	if !ok {
		return
	}
	if !sameOriginJSONRequest(r) {
		writeIdentityLinkCode(w, http.StatusForbidden, "invalid_origin")
		return
	}
	var empty struct{}
	if err := decodeConnectorJSON(w, r, &empty); err != nil {
		writeIdentityLinkCode(w, http.StatusBadRequest, "invalid_request")
		return
	}
	err := h.Identity.UnbindExternalIdentity(r.Context(), token, identity.DefaultOrganizationID)
	switch {
	case err == nil:
		clearIdentityLinkProofCookie(w)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, identity.ErrAuthenticationFailed):
		writeIdentityLinkCode(w, http.StatusUnauthorized, "unauthorized")
	case errors.Is(err, identity.ErrPasswordRequiredBeforeUnbind):
		writeIdentityLinkCode(w, http.StatusBadRequest, "password_required")
	case errors.Is(err, identity.ErrNotFound):
		writeIdentityLinkCode(w, http.StatusConflict, "not_linked")
	default:
		writeIdentityLinkCode(w, http.StatusServiceUnavailable, "unavailable")
	}
}

func (h Handler) authenticatedSessionToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	if h.Identity == nil {
		http.NotFound(w, r)
		return "", false
	}
	token := identity.BrowserSessionCredential(r)
	if token == "" {
		writeIdentityLinkCode(w, http.StatusUnauthorized, "unauthorized")
		return "", false
	}
	return token, true
}

func (h Handler) activeLoginProvider(ctx context.Context, organizationID string) *IdentityLinkProviderView {
	if h.Service == nil {
		return nil
	}
	for _, status := range h.Service.ListProviderStatuses(ctx, organizationID) {
		if status.Active && status.LoginEnabled {
			return &IdentityLinkProviderView{ID: status.ID, Name: status.Name}
		}
	}
	return nil
}

func (h Handler) providerDisplayName(ctx context.Context, organizationID, providerID string) string {
	if h.Service != nil {
		for _, status := range h.Service.ListProviderStatuses(ctx, organizationID) {
			if status.ID == providerID && strings.TrimSpace(status.Name) != "" {
				return status.Name
			}
		}
	}
	switch providerID {
	case "feishu":
		return "飞书"
	case "lark":
		return "Lark"
	case "slack":
		return "Slack"
	case "dingtalk":
		return "钉钉"
	case "wecom":
		return "企业微信"
	default:
		return providerID
	}
}

func identityConnectorPrincipal(value identity.Principal) enterpriseconnector.Principal {
	out := enterpriseconnector.Principal{
		SubjectID:   value.SubjectID,
		SystemAdmin: value.HasRole(identity.RoleSystemAdmin),
	}
	for _, org := range value.Organizations {
		out.OrganizationIDs = append(out.OrganizationIDs, org.ID)
	}
	for _, membership := range value.OrganizationMemberships {
		if membership.Role == identity.OrganizationAdmin {
			out.OrganizationAdminIDs = append(out.OrganizationAdminIDs, membership.OrganizationID)
		}
	}
	return out
}

func sameOriginJSONRequest(r *http.Request) bool {
	origin, err := url.Parse(r.Header.Get("Origin"))
	contentType := strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0])
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" || !strings.EqualFold(contentType, "application/json") {
		return false
	}
	return err == nil && origin.User == nil && (origin.Scheme == "https" || origin.Scheme == "http") &&
		strings.EqualFold(origin.Host, r.Host) && origin.Path == "" && origin.RawQuery == "" && origin.Fragment == ""
}

func newIdentityLinkProof() (string, []byte, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	proof := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(proof))
	return proof, sum[:], nil
}

func readIdentityLinkProofCookie(r *http.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	cookie, err := r.Cookie(IdentityLinkProofCookie)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return "", false
	}
	return cookie.Value, true
}

func setIdentityLinkProofCookie(w http.ResponseWriter, proof string) {
	http.SetCookie(w, &http.Cookie{
		Name:     IdentityLinkProofCookie,
		Value:    proof,
		Path:     "/auth/enterprise",
		MaxAge:   600,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearIdentityLinkProofCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     IdentityLinkProofCookie,
		Value:    "",
		Path:     "/auth/enterprise",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0).UTC(),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

func writeIdentityLinkCode(w http.ResponseWriter, status int, code string) {
	writeConnectorJSON(w, status, identityLinkCodeResponse{Code: code})
}
