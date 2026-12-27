package enterpriseconnector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const (
	defaultDingTalkAuthBase = "https://login.dingtalk.com"
	defaultDingTalkAPIBase  = "https://api.dingtalk.com"
	defaultDingTalkOAPIBase = "https://oapi.dingtalk.com"
	defaultWeComLoginBase   = "https://login.work.weixin.qq.com"
	defaultWeComAPIBase     = "https://qyapi.weixin.qq.com"
	maxChinaSSORespBytes    = 1 << 20
)

type DingTalkConfig struct {
	ClientID     string
	ClientSecret string
	CorpID       string
	RedirectURL  string
	AuthBaseURL  string
	APIBaseURL   string
	OAPIBaseURL  string
	HTTPClient   *http.Client
}

type DingTalkAdapter struct {
	config DingTalkConfig
	client *http.Client
}

func NewDingTalkAdapter(config DingTalkConfig) (*DingTalkAdapter, error) {
	config.ClientID = strings.TrimSpace(config.ClientID)
	config.ClientSecret = strings.TrimSpace(config.ClientSecret)
	config.CorpID = strings.TrimSpace(config.CorpID)
	config.RedirectURL = strings.TrimSpace(config.RedirectURL)
	config.AuthBaseURL = defaultTrimURL(config.AuthBaseURL, defaultDingTalkAuthBase)
	config.APIBaseURL = defaultTrimURL(config.APIBaseURL, defaultDingTalkAPIBase)
	config.OAPIBaseURL = defaultTrimURL(config.OAPIBaseURL, defaultDingTalkOAPIBase)
	if config.ClientID == "" || config.ClientSecret == "" || config.CorpID == "" || config.RedirectURL == "" {
		return nil, ErrInvalid
	}
	client := config.HTTPClient
	if client == nil {
		client = safehttp.New(15 * time.Second)
	}
	return &DingTalkAdapter{config: config, client: client}, nil
}

func (a *DingTalkAdapter) ID() string { return "dingtalk" }

func (a *DingTalkAdapter) RedirectURI(Purpose) string { return a.config.RedirectURL }

func (a *DingTalkAdapter) AuthorizationURL(_ context.Context, request AuthorizationRequest) (string, error) {
	if !isIdentityAuthPurpose(request.Purpose) && request.Purpose != PurposeContentGrant {
		return "", ErrProviderUnavailable
	}
	scope := "openid"
	if request.Purpose == PurposeContentGrant {
		scope = "openid corpid"
	}
	query := url.Values{
		"client_id":     {a.config.ClientID},
		"prompt":        {"consent"},
		"redirect_uri":  {request.RedirectURI},
		"response_type": {"code"},
		"scope":         {scope},
		"state":         {request.State},
	}
	return a.config.AuthBaseURL + "/oauth2/auth?" + query.Encode(), nil
}

func (a *DingTalkAdapter) ExchangeLogin(ctx context.Context, code, _, _ string) (ExternalIdentity, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return ExternalIdentity{}, ErrAuthorization
	}
	userToken, err := a.exchangeUserToken(ctx, code)
	if err != nil {
		return ExternalIdentity{}, err
	}
	unionID, nick, meEmail, err := a.fetchCurrentUser(ctx, userToken)
	if err != nil {
		return ExternalIdentity{}, err
	}
	appToken, err := a.fetchAppToken(ctx)
	if err != nil {
		return ExternalIdentity{}, err
	}
	staffID, err := a.resolveStaffID(ctx, appToken, unionID)
	if err != nil {
		return ExternalIdentity{}, err
	}
	displayName, email := a.enrichStaffProfile(ctx, appToken, staffID, nick, meEmail)
	return ExternalIdentity{
		Provider:         a.ID(),
		ExternalTenantID: a.config.CorpID,
		Issuer:           a.config.AuthBaseURL,
		Subject:          staffID,
		UnionID:          unionID,
		Email:            email,
		DisplayName:      displayName,
	}, nil
}

func (a *DingTalkAdapter) exchangeUserToken(ctx context.Context, code string) (string, error) {
	var resp struct {
		AccessToken string `json:"accessToken"`
	}
	payload := map[string]string{
		"clientId":     a.config.ClientID,
		"clientSecret": a.config.ClientSecret,
		"code":         code,
		"grantType":    "authorization_code",
	}
	if err := doChinaSSOJSON(ctx, a.client, "dingtalk", http.MethodPost, a.config.APIBaseURL+"/v1.0/oauth2/userAccessToken", "", payload, &resp); err != nil {
		return "", err
	}
	if strings.TrimSpace(resp.AccessToken) == "" {
		return "", ErrAuthorization
	}
	return strings.TrimSpace(resp.AccessToken), nil
}

func (a *DingTalkAdapter) fetchCurrentUser(ctx context.Context, userToken string) (unionID, nick, email string, err error) {
	var resp struct {
		UnionID string `json:"unionId"`
		Nick    string `json:"nick"`
		Email   string `json:"email"`
	}
	if err = doChinaSSOJSON(ctx, a.client, "dingtalk", http.MethodGet, a.config.APIBaseURL+"/v1.0/contact/users/me", userToken, nil, &resp); err != nil {
		return "", "", "", err
	}
	unionID = strings.TrimSpace(resp.UnionID)
	if unionID == "" {
		return "", "", "", ErrAuthorization
	}
	return unionID, strings.TrimSpace(resp.Nick), strings.TrimSpace(resp.Email), nil
}

func (a *DingTalkAdapter) fetchAppToken(ctx context.Context) (string, error) {
	var resp struct {
		AccessToken string `json:"accessToken"`
	}
	payload := map[string]string{"appKey": a.config.ClientID, "appSecret": a.config.ClientSecret}
	if err := doChinaSSOJSON(ctx, a.client, "dingtalk", http.MethodPost, a.config.APIBaseURL+"/v1.0/oauth2/accessToken", "", payload, &resp); err != nil {
		return "", err
	}
	if strings.TrimSpace(resp.AccessToken) == "" {
		return "", ErrAuthorization
	}
	return strings.TrimSpace(resp.AccessToken), nil
}

func (a *DingTalkAdapter) resolveStaffID(ctx context.Context, appToken, unionID string) (string, error) {
	var resp struct {
		ErrCode int `json:"errcode"`
		Result  struct {
			UserID string `json:"userid"`
		} `json:"result"`
	}
	endpoint := a.config.OAPIBaseURL + "/topapi/user/getbyunionid?" + url.Values{"access_token": {appToken}}.Encode()
	if err := doChinaSSOJSON(ctx, a.client, "dingtalk", http.MethodPost, endpoint, "", map[string]string{"unionid": unionID}, &resp); err != nil {
		return "", err
	}
	staffID := strings.TrimSpace(resp.Result.UserID)
	if resp.ErrCode != 0 || staffID == "" {
		return "", ErrAuthorization
	}
	return staffID, nil
}

func (a *DingTalkAdapter) enrichStaffProfile(ctx context.Context, appToken, staffID, fallbackName, fallbackEmail string) (string, string) {
	var resp struct {
		ErrCode int `json:"errcode"`
		Result  struct {
			Name     string `json:"name"`
			OrgEmail string `json:"org_email"`
			Email    string `json:"email"`
		} `json:"result"`
	}
	endpoint := a.config.OAPIBaseURL + "/topapi/v2/user/get?" + url.Values{"access_token": {appToken}}.Encode()
	if err := doChinaSSOJSON(ctx, a.client, "dingtalk", http.MethodPost, endpoint, "", map[string]string{"userid": staffID}, &resp); err != nil || resp.ErrCode != 0 {
		return firstNonEmptyString(fallbackName, staffID), fallbackEmail
	}
	return firstNonEmptyString(resp.Result.Name, fallbackName, staffID), firstNonEmptyString(resp.Result.OrgEmail, resp.Result.Email, fallbackEmail)
}

func (a *DingTalkAdapter) ExchangeContentGrant(ctx context.Context, code, _ string) (grantedCredential, error) {
	return a.exchangeDingTalkContentToken(ctx, "authorization_code", strings.TrimSpace(code))
}

func (a *DingTalkAdapter) RefreshContentGrant(ctx context.Context, refreshToken string) (grantedCredential, error) {
	return a.exchangeDingTalkContentToken(ctx, "refresh_token", strings.TrimSpace(refreshToken))
}

func (a *DingTalkAdapter) FetchDocument(ctx context.Context, credential grantedCredential, rawURL string) (fetchedDocument, error) {
	return a.fetchDingTalkDocument(ctx, credential, rawURL)
}

type WeComConfig struct {
	CorpID       string
	AgentID      string
	Secret       string
	RedirectURL  string
	LoginBaseURL string
	APIBaseURL   string
	HTTPClient   *http.Client
}

type WeComAdapter struct {
	config WeComConfig
	client *http.Client
}

func NewWeComAdapter(config WeComConfig) (*WeComAdapter, error) {
	config.CorpID = strings.TrimSpace(config.CorpID)
	config.AgentID = strings.TrimSpace(config.AgentID)
	config.Secret = strings.TrimSpace(config.Secret)
	config.RedirectURL = strings.TrimSpace(config.RedirectURL)
	config.LoginBaseURL = defaultTrimURL(config.LoginBaseURL, defaultWeComLoginBase)
	config.APIBaseURL = defaultTrimURL(config.APIBaseURL, defaultWeComAPIBase)
	if config.CorpID == "" || config.AgentID == "" || config.Secret == "" || config.RedirectURL == "" {
		return nil, ErrInvalid
	}
	client := config.HTTPClient
	if client == nil {
		client = safehttp.New(15 * time.Second)
	}
	return &WeComAdapter{config: config, client: client}, nil
}

func (a *WeComAdapter) ID() string { return "wecom" }

func (a *WeComAdapter) RedirectURI(Purpose) string { return a.config.RedirectURL }

func (a *WeComAdapter) AuthorizationURL(_ context.Context, request AuthorizationRequest) (string, error) {
	if !isIdentityAuthPurpose(request.Purpose) && request.Purpose != PurposeContentGrant {
		return "", ErrProviderUnavailable
	}
	query := url.Values{
		"agentid":      {a.config.AgentID},
		"appid":        {a.config.CorpID},
		"login_type":   {"CorpApp"},
		"redirect_uri": {request.RedirectURI},
		"state":        {request.State},
	}
	return a.config.LoginBaseURL + "/wwlogin/sso/login?" + query.Encode(), nil
}

func (a *WeComAdapter) ExchangeLogin(ctx context.Context, code, _, _ string) (ExternalIdentity, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return ExternalIdentity{}, ErrAuthorization
	}
	token, err := a.fetchAccessToken(ctx)
	if err != nil {
		return ExternalIdentity{}, err
	}
	userID, ticket, err := a.fetchUserInfo(ctx, token, code)
	if err != nil {
		return ExternalIdentity{}, err
	}
	name, email := a.fetchUserProfile(ctx, token, userID, ticket)
	return ExternalIdentity{
		Provider:         a.ID(),
		ExternalTenantID: a.config.CorpID,
		Issuer:           a.config.LoginBaseURL,
		Subject:          userID,
		Email:            email,
		DisplayName:      firstNonEmptyString(name, userID),
	}, nil
}

func (a *WeComAdapter) fetchAccessToken(ctx context.Context) (string, error) {
	var resp struct {
		ErrCode     int    `json:"errcode"`
		AccessToken string `json:"access_token"`
	}
	query := url.Values{"corpid": {a.config.CorpID}, "corpsecret": {a.config.Secret}}
	if err := doChinaSSOJSON(ctx, a.client, "wecom", http.MethodGet, a.config.APIBaseURL+"/cgi-bin/gettoken?"+query.Encode(), "", nil, &resp); err != nil {
		return "", err
	}
	if resp.ErrCode != 0 || strings.TrimSpace(resp.AccessToken) == "" {
		return "", ErrAuthorization
	}
	return strings.TrimSpace(resp.AccessToken), nil
}

func (a *WeComAdapter) fetchUserInfo(ctx context.Context, token, code string) (userID, userTicket string, err error) {
	var resp struct {
		ErrCode    int    `json:"errcode"`
		CorpID     string `json:"corpid"`
		UserID     string `json:"userid"`
		UserTicket string `json:"user_ticket"`
	}
	query := url.Values{"access_token": {token}, "code": {code}}
	if err = doChinaSSOJSON(ctx, a.client, "wecom", http.MethodGet, a.config.APIBaseURL+"/cgi-bin/auth/getuserinfo?"+query.Encode(), "", nil, &resp); err != nil {
		return "", "", err
	}
	userID = strings.TrimSpace(resp.UserID)
	corpID := strings.TrimSpace(resp.CorpID)
	if resp.ErrCode != 0 || userID == "" || (corpID != "" && corpID != a.config.CorpID) {
		return "", "", ErrAuthorization
	}
	return userID, strings.TrimSpace(resp.UserTicket), nil
}

func (a *WeComAdapter) fetchUserProfile(ctx context.Context, token, userID, ticket string) (string, string) {
	name, email := a.fetchDirectoryUser(ctx, token, userID)
	if email == "" && ticket != "" {
		detailName, detailEmail := a.fetchUserDetailByTicket(ctx, token, ticket)
		name = firstNonEmptyString(name, detailName)
		email = firstNonEmptyString(email, detailEmail)
	}
	return name, email
}

func (a *WeComAdapter) fetchDirectoryUser(ctx context.Context, token, userID string) (string, string) {
	var resp struct {
		ErrCode int    `json:"errcode"`
		Name    string `json:"name"`
		BizMail string `json:"biz_mail"`
		Email   string `json:"email"`
	}
	query := url.Values{"access_token": {token}, "userid": {userID}}
	if err := doChinaSSOJSON(ctx, a.client, "wecom", http.MethodGet, a.config.APIBaseURL+"/cgi-bin/user/get?"+query.Encode(), "", nil, &resp); err != nil || resp.ErrCode != 0 {
		return "", ""
	}
	return strings.TrimSpace(resp.Name), firstNonEmptyString(resp.BizMail, resp.Email)
}

func (a *WeComAdapter) fetchUserDetailByTicket(ctx context.Context, token, ticket string) (string, string) {
	var resp struct {
		ErrCode int    `json:"errcode"`
		Name    string `json:"name"`
		BizMail string `json:"biz_mail"`
		Email   string `json:"email"`
	}
	endpoint := a.config.APIBaseURL + "/cgi-bin/auth/getuserdetail?" + url.Values{"access_token": {token}}.Encode()
	if err := doChinaSSOJSON(ctx, a.client, "wecom", http.MethodPost, endpoint, "", map[string]string{"user_ticket": ticket}, &resp); err != nil || resp.ErrCode != 0 {
		return "", ""
	}
	return strings.TrimSpace(resp.Name), firstNonEmptyString(resp.BizMail, resp.Email)
}

func (a *WeComAdapter) ExchangeContentGrant(ctx context.Context, code, _ string) (grantedCredential, error) {
	return a.exchangeWeComContentGrant(ctx, strings.TrimSpace(code))
}

func (a *WeComAdapter) RefreshContentGrant(ctx context.Context, refreshToken string) (grantedCredential, error) {
	return a.refreshWeComContentGrant(ctx, strings.TrimSpace(refreshToken))
}

func (a *WeComAdapter) FetchDocument(ctx context.Context, credential grantedCredential, rawURL string) (fetchedDocument, error) {
	return a.fetchWeComDocument(ctx, credential, rawURL)
}

func doChinaSSOJSON(ctx context.Context, client *http.Client, provider, method, endpoint, userToken string, payload, target any) error {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if userToken != "" {
		req.Header.Set("x-acs-dingtalk-access-token", userToken)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: %s HTTP %d", ErrAuthorization, provider, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxChinaSSORespBytes)).Decode(target)
}

func defaultTrimURL(raw, fallback string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return fallback
	}
	return trimmed
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
