package enterpriseconnector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/coreos/go-oidc/v3/oidc"
)

const maxSlackDocumentBytes = 10 << 20

type SlackConfig struct {
	ClientID     string
	ClientSecret string
	WorkspaceID  string
	RedirectURL  string
	Issuer       string
	APIBaseURL   string
	HTTPClient   *http.Client
}

type SlackAdapter struct {
	config SlackConfig
	client *http.Client
}

func NewSlackAdapter(config SlackConfig) (*SlackAdapter, error) {
	config.ClientID = strings.TrimSpace(config.ClientID)
	config.ClientSecret = strings.TrimSpace(config.ClientSecret)
	config.WorkspaceID = strings.TrimSpace(config.WorkspaceID)
	config.Issuer = strings.TrimRight(strings.TrimSpace(config.Issuer), "/")
	config.APIBaseURL = strings.TrimRight(strings.TrimSpace(config.APIBaseURL), "/")
	if config.Issuer == "" {
		config.Issuer = "https://slack.com"
	}
	if config.APIBaseURL == "" {
		config.APIBaseURL = "https://slack.com/api"
	}
	if config.ClientID == "" || config.ClientSecret == "" || config.WorkspaceID == "" || config.RedirectURL == "" {
		return nil, ErrInvalid
	}
	client := config.HTTPClient
	if client == nil {
		client = safehttp.New(15 * time.Second)
	}
	return &SlackAdapter{config: config, client: client}, nil
}

func (a *SlackAdapter) ID() string { return "slack" }

func (a *SlackAdapter) RedirectURI(Purpose) string { return a.config.RedirectURL }

func (a *SlackAdapter) AuthorizationURL(_ context.Context, request AuthorizationRequest) (string, error) {
	base := a.config.Issuer + "/oauth/v2/authorize"
	query := url.Values{"client_id": {a.config.ClientID}, "redirect_uri": {request.RedirectURI}, "state": {request.State}, "team": {a.config.WorkspaceID}}
	if isIdentityAuthPurpose(request.Purpose) {
		base = a.config.Issuer + "/openid/connect/authorize"
		query.Set("response_type", "code")
		query.Set("scope", "openid profile email")
		query.Set("nonce", request.Nonce)
	} else {
		query.Set("user_scope", "files:read")
	}
	if request.CodeChallenge != "" {
		query.Set("code_challenge", request.CodeChallenge)
		query.Set("code_challenge_method", "S256")
	}
	return base + "?" + query.Encode(), nil
}

func (a *SlackAdapter) ExchangeLogin(ctx context.Context, code, verifier, nonce string) (ExternalIdentity, error) {
	values := url.Values{"client_id": {a.config.ClientID}, "client_secret": {a.config.ClientSecret}, "code": {strings.TrimSpace(code)}, "redirect_uri": {a.config.RedirectURL}, "grant_type": {"authorization_code"}, "code_verifier": {verifier}}
	var token struct {
		OK          bool   `json:"ok"`
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
		Error       string `json:"error"`
	}
	if err := a.formJSON(ctx, a.config.APIBaseURL+"/openid.connect.token", values, &token); err != nil || !token.OK || token.AccessToken == "" || token.IDToken == "" {
		if err != nil {
			return ExternalIdentity{}, err
		}
		return ExternalIdentity{}, fmt.Errorf("%w: slack openid token: %s", ErrAuthorization, token.Error)
	}
	oidcContext := oidc.ClientContext(ctx, a.client)
	provider, err := oidc.NewProvider(oidcContext, a.config.Issuer)
	if err != nil {
		return ExternalIdentity{}, err
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: a.config.ClientID}).Verify(oidcContext, token.IDToken)
	if err != nil {
		return ExternalIdentity{}, ErrAuthorization
	}
	var claims struct {
		Nonce  string   `json:"nonce"`
		Groups []string `json:"groups"`
	}
	if err = idToken.Claims(&claims); err != nil || nonce == "" || claims.Nonce != nonce {
		return ExternalIdentity{}, ErrAuthorization
	}
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, a.config.APIBaseURL+"/openid.connect.userInfo", nil)
	request.Header.Set("Authorization", "Bearer "+token.AccessToken)
	var user struct {
		OK      bool     `json:"ok"`
		Subject string   `json:"sub"`
		Email   string   `json:"email"`
		Name    string   `json:"name"`
		TeamID  string   `json:"https://slack.com/team_id"`
		UserID  string   `json:"https://slack.com/user_id"`
		Groups  []string `json:"groups"`
	}
	if err = a.requestJSON(request, &user); err != nil || !user.OK || user.TeamID != a.config.WorkspaceID {
		if err != nil {
			return ExternalIdentity{}, err
		}
		return ExternalIdentity{}, ErrAuthorization
	}
	subject := user.UserID
	if subject == "" {
		subject = user.Subject
	}
	if subject == "" {
		return ExternalIdentity{}, ErrAuthorization
	}
	return ExternalIdentity{Provider: a.ID(), ExternalTenantID: user.TeamID, Issuer: a.config.Issuer, Subject: subject, Email: user.Email, DisplayName: user.Name, Groups: mergeUniqueStrings(claims.Groups, user.Groups)}, nil
}

func (a *SlackAdapter) ExchangeContentGrant(ctx context.Context, code, verifier string) (grantedCredential, error) {
	values := url.Values{"client_id": {a.config.ClientID}, "client_secret": {a.config.ClientSecret}, "code": {strings.TrimSpace(code)}, "redirect_uri": {a.config.RedirectURL}, "code_verifier": {verifier}}
	return a.exchangeContent(ctx, a.config.APIBaseURL+"/oauth.v2.access", values)
}

func (a *SlackAdapter) RefreshContentGrant(ctx context.Context, refreshToken string) (grantedCredential, error) {
	values := url.Values{"client_id": {a.config.ClientID}, "client_secret": {a.config.ClientSecret}, "grant_type": {"refresh_token"}, "refresh_token": {strings.TrimSpace(refreshToken)}}
	return a.exchangeContent(ctx, a.config.APIBaseURL+"/oauth.v2.access", values)
}

func (a *SlackAdapter) exchangeContent(ctx context.Context, endpoint string, values url.Values) (grantedCredential, error) {
	var response struct {
		OK           bool   `json:"ok"`
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Scope        string `json:"scope"`
		Error        string `json:"error"`
		Team         struct {
			ID string `json:"id"`
		} `json:"team"`
		AuthedUser struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			ExpiresIn    int64  `json:"expires_in"`
			Scope        string `json:"scope"`
		} `json:"authed_user"`
	}
	if err := a.formJSON(ctx, endpoint, values, &response); err != nil || !response.OK || response.Team.ID != a.config.WorkspaceID {
		if err != nil {
			return grantedCredential{}, err
		}
		return grantedCredential{}, fmt.Errorf("%w: slack oauth: %s", ErrAuthorization, response.Error)
	}
	accessToken, refreshToken, expiresIn, scope := response.AuthedUser.AccessToken, response.AuthedUser.RefreshToken, response.AuthedUser.ExpiresIn, response.AuthedUser.Scope
	if accessToken == "" {
		accessToken, refreshToken, expiresIn, scope = response.AccessToken, response.RefreshToken, response.ExpiresIn, response.Scope
	}
	if accessToken == "" {
		return grantedCredential{}, ErrAuthorization
	}
	var expiresAt *time.Time
	if expiresIn > 0 {
		value := time.Now().UTC().Add(time.Duration(expiresIn) * time.Second)
		expiresAt = &value
	}
	return grantedCredential{AccessToken: accessToken, RefreshToken: refreshToken, ExpiresAt: expiresAt, Scopes: strings.Fields(strings.ReplaceAll(scope, ",", " ")), TenantID: response.Team.ID}, nil
}

func (a *SlackAdapter) FetchDocument(ctx context.Context, credential grantedCredential, rawURL string) (fetchedDocument, error) {
	fileID, err := slackFileID(rawURL)
	if err != nil {
		return fetchedDocument{}, err
	}
	endpoint := a.config.APIBaseURL + "/files.info?" + url.Values{"file": {fileID}}.Encode()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	request.Header.Set("Authorization", "Bearer "+credential.AccessToken)
	var info struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		File  struct {
			ID                 string `json:"id"`
			Name               string `json:"name"`
			Title              string `json:"title"`
			Mimetype           string `json:"mimetype"`
			URLPrivateDownload string `json:"url_private_download"`
			Permalink          string `json:"permalink"`
			Timestamp          int64  `json:"timestamp"`
		} `json:"file"`
	}
	if err = a.requestJSON(request, &info); err != nil || !info.OK || info.File.ID != fileID || info.File.URLPrivateDownload == "" {
		if err != nil {
			return fetchedDocument{}, err
		}
		return fetchedDocument{}, fmt.Errorf("%w: slack file: %s", ErrAuthorization, info.Error)
	}
	download, _ := http.NewRequestWithContext(ctx, http.MethodGet, info.File.URLPrivateDownload, nil)
	download.Header.Set("Authorization", "Bearer "+credential.AccessToken)
	response, err := a.client.Do(download)
	if err != nil {
		return fetchedDocument{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fetchedDocument{}, ErrAuthorization
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxSlackDocumentBytes+1))
	if err != nil || len(body) == 0 || len(body) > maxSlackDocumentBytes || bytes.IndexByte(body, 0) >= 0 {
		return fetchedDocument{}, ErrInvalid
	}
	title := strings.TrimSpace(info.File.Title)
	if title == "" {
		title = info.File.Name
	}
	canonical := info.File.Permalink
	if canonical == "" {
		canonical = rawURL
	}
	return fetchedDocument{Ref: ExternalDocumentRef{Provider: a.ID(), ExternalDocumentID: fileID, CanonicalURL: canonical, ExternalRevision: fmt.Sprint(info.File.Timestamp)}, Title: title, Markdown: string(body)}, nil
}

func slackFileID(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	host := strings.ToLower(parsed.Hostname())
	if err != nil || parsed.Scheme != "https" || host != "slack.com" && !strings.HasSuffix(host, ".slack.com") {
		return "", ErrInvalid
	}
	if value := strings.TrimSpace(parsed.Query().Get("file")); strings.HasPrefix(value, "F") {
		return value, nil
	}
	for _, segment := range strings.Split(path.Clean(parsed.Path), "/") {
		if len(segment) >= 9 && strings.HasPrefix(segment, "F") {
			return segment, nil
		}
	}
	return "", ErrInvalid
}

func (a *SlackAdapter) formJSON(ctx context.Context, endpoint string, values url.Values, target any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return a.requestJSON(request, target)
}

func (a *SlackAdapter) requestJSON(request *http.Request, target any) error {
	response, err := a.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("%w: slack HTTP %d", ErrAuthorization, response.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 2<<20))
	if err = decoder.Decode(target); err != nil {
		return err
	}
	return nil
}
