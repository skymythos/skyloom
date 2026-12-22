package enterpriseconnector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"golang.org/x/time/rate"
)

// LarkConfig has separate scope sets even though Lark may use the same OAuth
// endpoint.  This keeps its identity authority and document authority visibly
// distinct in configuration and persisted transactions.
type LarkConfig struct {
	ProviderID            string
	AppID                 string
	AppSecret             string
	AuthorizationURL      string
	APIBaseURL            string
	RedirectURL           string
	LoginScopes           []string
	ContentScopes         []string
	UseApplicationScopes  bool
	RequireContentSubject bool
	HTTPClient            *http.Client
	Issuer                string
}

type LarkAdapter struct {
	config       LarkConfig
	client       *http.Client
	contentReads *rate.Limiter
}

func NewLarkAdapter(config LarkConfig) (*LarkAdapter, error) {
	config.ProviderID = strings.ToLower(strings.TrimSpace(config.ProviderID))
	if config.ProviderID == "" {
		config.ProviderID = "lark"
	}
	if config.ProviderID != "lark" && config.ProviderID != "feishu" {
		return nil, ErrInvalid
	}
	if strings.TrimSpace(config.AppID) == "" || strings.TrimSpace(config.AppSecret) == "" || strings.TrimSpace(config.RedirectURL) == "" {
		return nil, ErrInvalid
	}
	if config.AuthorizationURL == "" {
		config.AuthorizationURL = "https://accounts.feishu.cn/open-apis/authen/v1/authorize"
	}
	if config.APIBaseURL == "" {
		config.APIBaseURL = "https://open.feishu.cn"
	}
	if config.Issuer == "" {
		config.Issuer = "https://open.feishu.cn"
	}
	if config.HTTPClient == nil {
		config.HTTPClient = safehttp.New(safehttp.DefaultTimeout)
	}
	if _, err := url.ParseRequestURI(config.AuthorizationURL); err != nil {
		return nil, ErrInvalid
	}
	if _, err := url.ParseRequestURI(config.APIBaseURL); err != nil {
		return nil, ErrInvalid
	}
	return &LarkAdapter{config: config, client: config.HTTPClient, contentReads: rate.NewLimiter(rate.Every(200*time.Millisecond), 1)}, nil
}

func (a *LarkAdapter) ID() string                 { return a.config.ProviderID }
func (a *LarkAdapter) RedirectURI(Purpose) string { return a.config.RedirectURL }

func (a *LarkAdapter) AuthorizationURL(ctx context.Context, request AuthorizationRequest) (string, error) {
	if !validPurpose(request.Purpose) || request.State == "" || request.CodeChallenge == "" || request.RedirectURI == "" {
		return "", ErrInvalid
	}
	endpoint, err := url.Parse(a.config.AuthorizationURL)
	if err != nil {
		return "", ErrInvalid
	}
	scopes, err := a.authorizationScopes(ctx, request.Purpose)
	if err != nil {
		return "", err
	}
	query := endpoint.Query()
	query.Set("client_id", a.config.AppID)
	query.Set("redirect_uri", request.RedirectURI)
	query.Set("response_type", "code")
	query.Set("state", request.State)
	query.Set("scope", strings.Join(scopes, " "))
	query.Set("code_challenge", request.CodeChallenge)
	query.Set("code_challenge_method", "S256")
	if isIdentityAuthPurpose(request.Purpose) {
		query.Set("nonce", request.Nonce)
	}
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}

func (a *LarkAdapter) ExchangeLogin(ctx context.Context, code, verifier, nonce string) (ExternalIdentity, error) {
	credential, err := a.exchange(ctx, code, verifier, a.config.RedirectURL)
	if err != nil {
		return ExternalIdentity{}, err
	}
	slog.InfoContext(ctx, "enterprise OAuth login scopes", "provider", a.ID(), "stage", "token_exchange",
		"base_scope_granted", slices.Contains(credential.Scopes, "contact:user.base:readonly"),
		"email_scope_granted", slices.Contains(credential.Scopes, "contact:user.email:readonly"))
	identity, err := a.userInfo(ctx, credential.AccessToken)
	if err != nil {
		return ExternalIdentity{}, err
	}
	if identity.ExternalTenantID == "" {
		identity.ExternalTenantID = credential.TenantID
	}
	if identity.Subject == "" || identity.ExternalTenantID == "" || nonce == "" {
		return ExternalIdentity{}, ErrAuthorization
	}
	return identity, nil
}

func (a *LarkAdapter) ExchangeContentGrant(ctx context.Context, code, verifier string) (grantedCredential, error) {
	credential, err := a.exchange(ctx, code, verifier, a.config.RedirectURL)
	if err != nil {
		return grantedCredential{}, err
	}
	if credential.TenantID != "" && !a.config.RequireContentSubject {
		return credential, nil
	}
	identity, err := a.userInfo(ctx, credential.AccessToken)
	if err != nil {
		return grantedCredential{}, err
	}
	if identity.ExternalTenantID == "" && credential.TenantID == "" || credential.TenantID != "" && identity.ExternalTenantID != "" && identity.ExternalTenantID != credential.TenantID || a.config.RequireContentSubject && identity.Subject == "" {
		return grantedCredential{}, ErrAuthorization
	}
	if credential.TenantID == "" {
		credential.TenantID = identity.ExternalTenantID
	}
	credential.Subject = identity.Subject
	return credential, nil
}

func (a *LarkAdapter) RefreshContentGrant(ctx context.Context, refreshToken string) (grantedCredential, error) {
	return a.refreshContentGrant(ctx, refreshToken)
}

func (a *LarkAdapter) exchange(ctx context.Context, code, verifier, redirectURI string) (grantedCredential, error) {
	if strings.TrimSpace(code) == "" || strings.TrimSpace(verifier) == "" {
		return grantedCredential{}, ErrAuthorization
	}
	body, err := json.Marshal(map[string]string{"grant_type": "authorization_code", "code": code, "client_id": a.config.AppID, "client_secret": a.config.AppSecret, "redirect_uri": redirectURI, "code_verifier": verifier})
	if err != nil {
		return grantedCredential{}, err
	}
	return a.exchangeToken(ctx, body)
}

func (a *LarkAdapter) exchangeToken(ctx context.Context, body []byte) (grantedCredential, error) {
	var response struct {
		Code                  int    `json:"code"`
		Msg                   string `json:"msg"`
		AccessToken           string `json:"access_token"`
		RefreshToken          string `json:"refresh_token"`
		ExpiresIn             int64  `json:"expires_in"`
		RefreshTokenExpiresIn int64  `json:"refresh_token_expires_in"`
		Scope                 any    `json:"scope"`
		TenantKey             string `json:"tenant_key"`
	}
	if err := a.requestJSON(ctx, http.MethodPost, "/open-apis/authen/v2/oauth/token", bytes.NewReader(body), "application/json", "", &response); err != nil {
		return grantedCredential{}, err
	}
	if response.Code != 0 || strings.TrimSpace(response.AccessToken) == "" {
		return grantedCredential{}, fmt.Errorf("%w: lark token exchange: %s", ErrAuthorization, response.Msg)
	}
	var expiresAt *time.Time
	if response.ExpiresIn > 0 {
		value := time.Now().UTC().Add(time.Duration(response.ExpiresIn) * time.Second)
		expiresAt = &value
	}
	var refreshExpiresAt *time.Time
	if response.RefreshTokenExpiresIn > 0 && response.RefreshTokenExpiresIn <= int64(1<<63-1)/int64(time.Second) {
		value := time.Now().UTC().Add(time.Duration(response.RefreshTokenExpiresIn) * time.Second)
		refreshExpiresAt = &value
	}
	return grantedCredential{AccessToken: response.AccessToken, RefreshToken: response.RefreshToken, ExpiresAt: expiresAt, RefreshTokenExpiresAt: refreshExpiresAt, Scopes: scopes(response.Scope), TenantID: response.TenantKey}, nil
}

func (a *LarkAdapter) userInfo(ctx context.Context, accessToken string) (ExternalIdentity, error) {
	var response struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			OpenID          string   `json:"open_id"`
			UnionID         string   `json:"union_id"`
			UserID          string   `json:"user_id"`
			Email           string   `json:"email"`
			EnterpriseEmail string   `json:"enterprise_email"`
			Name            string   `json:"name"`
			TenantKey       string   `json:"tenant_key"`
			DepartmentIDs   []string `json:"department_ids"`
			Groups          []string `json:"groups"`
		} `json:"data"`
	}
	if err := a.requestJSON(ctx, http.MethodGet, "/open-apis/authen/v1/user_info", nil, "", accessToken, &response); err != nil {
		return ExternalIdentity{}, err
	}
	if response.Code != 0 {
		return ExternalIdentity{}, fmt.Errorf("%w: lark user info: %s", ErrAuthorization, response.Msg)
	}
	slog.InfoContext(ctx, "enterprise OAuth profile fields", "provider", a.ID(), "stage", "user_info",
		"email_present", strings.TrimSpace(response.Data.Email) != "",
		"enterprise_email_present", strings.TrimSpace(response.Data.EnterpriseEmail) != "",
		"name_present", strings.TrimSpace(response.Data.Name) != "")
	subject := response.Data.OpenID
	if subject == "" {
		subject = response.Data.UserID
	}
	// 飞书可只返回 enterprise_email；email 为空时使用已授权返回的企业邮箱作为开户资料。
	// 两者都有值时保持 email 优先；都为空时交由 IAM 拒绝开户，邮箱不作为身份绑定依据。
	email := strings.TrimSpace(response.Data.Email)
	if email == "" {
		email = strings.TrimSpace(response.Data.EnterpriseEmail)
	}
	return ExternalIdentity{Provider: a.ID(), ExternalTenantID: strings.TrimSpace(response.Data.TenantKey), Issuer: a.config.Issuer, Subject: subject, UnionID: strings.TrimSpace(response.Data.UnionID), Email: email, DisplayName: response.Data.Name, Groups: mergeUniqueStrings(response.Data.DepartmentIDs, response.Data.Groups)}, nil
}

func mergeUniqueStrings(slicesList ...[]string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, list := range slicesList {
		for _, raw := range list {
			item := strings.TrimSpace(raw)
			if item == "" {
				continue
			}
			if _, ok := seen[item]; ok {
				continue
			}
			seen[item] = struct{}{}
			out = append(out, item)
		}
	}
	return out
}

func (a *LarkAdapter) FetchDocument(ctx context.Context, credential grantedCredential, rawURL string) (fetchedDocument, error) {
	token, canonical, err := larkDocumentRef(rawURL)
	if err != nil {
		return fetchedDocument{}, err
	}
	return a.fetchDocxContent(ctx, credential, token, canonical)
}

func (a *LarkAdapter) fetchDocxContent(ctx context.Context, credential grantedCredential, token, canonical string) (fetchedDocument, error) {
	if err := a.contentReads.Wait(ctx); err != nil {
		return fetchedDocument{}, err
	}
	endpoint := "/open-apis/docs/v1/content?" + url.Values{"doc_token": {token}, "doc_type": {"docx"}, "content_type": {"markdown"}}.Encode()
	var response struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			Content    string `json:"content"`
			RevisionID string `json:"revision_id"`
		} `json:"data"`
	}
	if err := a.requestJSON(ctx, http.MethodGet, endpoint, nil, "", credential.AccessToken, &response); err != nil {
		return fetchedDocument{}, err
	}
	if response.Code != 0 {
		return fetchedDocument{}, larkTreeAPIError(response.Code, "document content")
	}
	digest := sha256.Sum256([]byte(response.Data.Content))
	revision := response.Data.RevisionID
	if revision == "" {
		revision = hex.EncodeToString(digest[:])
	}
	return fetchedDocument{Ref: ExternalDocumentRef{Provider: a.ID(), ExternalDocumentID: token, CanonicalURL: canonical, ExternalRevision: revision}, Title: "Lark " + token, Markdown: response.Data.Content}, nil
}

func (a *LarkAdapter) requestJSON(ctx context.Context, method, endpoint string, body io.Reader, contentType, accessToken string, target any) error {
	base, err := url.Parse(a.config.APIBaseURL)
	if err != nil {
		return ErrInvalid
	}
	relative, err := url.Parse(endpoint)
	if err != nil {
		return ErrInvalid
	}
	requestURL := base.ResolveReference(relative)
	request, err := http.NewRequestWithContext(ctx, method, requestURL.String(), body)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if accessToken != "" {
		request.Header.Set("Authorization", "Bearer "+accessToken)
	}
	response, err := a.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return larkHTTPFailure(response)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(target); err != nil {
		return fmt.Errorf("decode lark response: %w", err)
	}
	return nil
}

func larkDocumentRef(raw string) (string, string, error) {
	parsed, err := trustedLarkURL(raw)
	if err != nil {
		return "", "", err
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	token := parsed.Query().Get("doc_token")
	if len(parts) == 2 && parts[0] == "docx" {
		if token != "" && token != parts[1] {
			return "", "", ErrInvalid
		}
		token = parts[1]
	} else if token == "" || strings.Contains(parsed.Path, "/docs/") || parsed.Query().Get("doc_type") != "" && parsed.Query().Get("doc_type") != "docx" {
		return "", "", ErrInvalid
	}
	if !validLarkToken(token) {
		return "", "", ErrInvalid
	}
	return token, "https://" + parsed.Host + "/docx/" + token, nil
}

func scopes(value any) []string {
	switch typed := value.(type) {
	case string:
		return strings.Fields(typed)
	case []any:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			if scope, ok := item.(string); ok && scope != "" {
				result = append(result, scope)
			}
		}
		return result
	default:
		return nil
	}
}

var _ Provider = (*LarkAdapter)(nil)
