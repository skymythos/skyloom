package enterpriseconnector

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

// OpenBaseURLEnv names the environment variable that points every Open
// Platform request at one base URL instead of the public Feishu or Lark
// hosts. It exists for local verification against a fake server; production
// leaves it empty.
const OpenBaseURLEnv = "FUSION_LARK_OPEN_BASE_URL"

// OpenBaseURLOverride returns the configured Open Platform base URL without a
// trailing slash, or "" when the public hosts apply.
func OpenBaseURLOverride() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv(OpenBaseURLEnv)), "/")
}

// officialTenantVerifier exchanges the application credentials for a
// tenant_access_token and reads the owning tenant through the official Open
// API. A rejected token request classifies as ErrCredentialsRejected, a tenant
// query refused for a missing application scope as ErrScopeMissing, and every
// transport, redirect, status or payload problem as ErrProviderUnavailable so
// raw provider material never reaches callers.
type officialTenantVerifier struct{ client *http.Client }

// providerScopeDeniedCode is the Open API code returned (with HTTP 400) when
// the application has not been granted a scope the endpoint requires.
const providerScopeDeniedCode = 99991672

// TenantQueryScope is the application scope the tenant query requires. It is
// surfaced to administrators so they know which permission to grant.
const TenantQueryScope = "tenant:tenant:readonly"

// NewOfficialTenantVerifier returns the production verifier. A nil client
// uses a 10 second timeout and refuses redirects.
func NewOfficialTenantVerifier(client *http.Client) TenantVerifier {
	if client == nil {
		client = safehttp.CloneWithTimeout(nil, verificationTimeout, true)
	}
	return &officialTenantVerifier{client: client}
}

func defaultTenantVerifier(value TenantVerifier) TenantVerifier {
	if value != nil {
		return value
	}
	return NewOfficialTenantVerifier(nil)
}

func (v *officialTenantVerifier) VerifyTenant(ctx context.Context, region ProviderRegion, appID, secret string) (VerifiedTenant, error) {
	origin, ok := providerAPIOrigin(region)
	if !ok {
		return VerifiedTenant{}, ErrInvalid
	}
	return v.verify(ctx, origin, appID, secret)
}

func (v *officialTenantVerifier) verify(ctx context.Context, origin, appID, secret string) (VerifiedTenant, error) {
	token, err := v.tenantAccessToken(ctx, origin, appID, secret)
	if err != nil {
		return VerifiedTenant{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/open-apis/tenant/v2/tenant/query", nil)
	if err != nil {
		return VerifiedTenant{}, ErrProviderUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+token)
	var response struct {
		Code int `json:"code"`
		Data struct {
			Tenant struct {
				Name string `json:"name"`
				Key  string `json:"tenant_key"`
			} `json:"tenant"`
		} `json:"data"`
	}
	status, err := v.readJSON(request, &response)
	switch {
	case response.Code == providerScopeDeniedCode:
		// The token was minted, so the credentials are right; the tenant query
		// is refused until the application is granted TenantQueryScope.
		v.logOutcome("tenant query refused: application scope missing", origin, appID, status, response.Code)
		return VerifiedTenant{}, ErrScopeMissing
	case err != nil:
		v.logOutcome("tenant query failed", origin, appID, status, response.Code)
		return VerifiedTenant{}, err
	case response.Code != 0:
		v.logOutcome("tenant query returned an error code", origin, appID, status, response.Code)
		return VerifiedTenant{}, ErrProviderUnavailable
	}
	return VerifiedTenant{TenantKey: strings.TrimSpace(response.Data.Tenant.Key), TenantName: strings.TrimSpace(response.Data.Tenant.Name)}, nil
}

func providerAPIOrigin(region ProviderRegion) (string, bool) {
	var origin string
	switch region {
	case ProviderRegionFeishu:
		origin = "https://open.feishu.cn"
	case ProviderRegionLark:
		origin = "https://open.larksuite.com"
	default:
		return "", false
	}
	if override := OpenBaseURLOverride(); override != "" {
		return override, true
	}
	return origin, true
}

func (v *officialTenantVerifier) tenantAccessToken(ctx context.Context, origin, appID, secret string) (string, error) {
	body, _ := json.Marshal(map[string]string{"app_id": appID, "app_secret": secret})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/open-apis/auth/v3/tenant_access_token/internal", bytes.NewReader(body))
	if err != nil {
		return "", ErrProviderUnavailable
	}
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	var response struct {
		Code  int    `json:"code"`
		Token string `json:"tenant_access_token"`
	}
	status, err := v.readJSON(request, &response)
	if err != nil {
		v.logOutcome("tenant access token request failed", origin, appID, status, response.Code)
		return "", err
	}
	// The endpoint answers HTTP 200 with a non-zero code for a wrong App ID
	// or App Secret; an empty token with code 0 is treated the same way.
	if response.Code != 0 || strings.TrimSpace(response.Token) == "" {
		v.logOutcome("tenant access token rejected", origin, appID, status, response.Code)
		return "", ErrCredentialsRejected
	}
	return response.Token, nil
}

// readJSON performs the request and decodes the JSON payload into target. It
// returns the HTTP status alongside the classified error; a 4xx JSON payload
// is still decoded so callers can inspect the provider code.
func (v *officialTenantVerifier) readJSON(request *http.Request, target any) (int, error) {
	response, err := v.client.Do(request)
	if err != nil {
		return 0, ErrProviderUnavailable
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(payload) > 1<<20 {
		return response.StatusCode, ErrProviderUnavailable
	}
	decoded := json.Unmarshal(payload, target) == nil
	switch {
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return response.StatusCode, ErrCredentialsRejected
	case response.StatusCode < 200 || response.StatusCode >= 300, !decoded:
		return response.StatusCode, ErrProviderUnavailable
	}
	return response.StatusCode, nil
}

// logOutcome records a verification failure without the secret, the token or
// the raw provider payload so operators can see that the request reached the
// provider and how it was answered.
func (v *officialTenantVerifier) logOutcome(message, origin, appID string, status, code int) {
	slog.Warn("enterprise tenant verification: "+message, "origin", origin, "app_id", appID, "http_status", status, "provider_code", code)
}
