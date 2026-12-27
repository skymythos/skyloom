package autopilot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const (
	imVerifyDefaultTimeout = 15 * time.Second
	imVerifyMaxBytes       = 256 << 10
	imVerifyMaxIdentityLen = 256
	imVerifyMaxNameRunes   = 128
	feishuOpenOrigin       = "https://open.feishu.cn"
	larkOpenOrigin         = "https://open.larksuite.com"
	slackOpenOrigin        = "https://slack.com"
)

// IMCipher 封装平台 AEAD 密钥提供器，确保 IM 机器人凭据仅以带 AAD 的密文落库。
type IMCipher interface {
	Version() string
	Wrap(ctx context.Context, plaintext, aad []byte) (string, error)
	Unwrap(ctx context.Context, version, encoded string, aad []byte) ([]byte, error)
}

// IMVerifyRequest 描述一次只读 IM 供应商机器人凭据探测请求。
type IMVerifyRequest struct {
	Provider    string
	Credentials map[string]string
}

// IMVerifiedBot 是供应商只读探测返回的已验证机器人身份（不回显凭据）。
type IMVerifiedBot struct {
	AppID         string
	ExternalScope string
	ExternalBotID string
	DisplayName   string
}

// IMVerifier 在绑定托管 Agent IM 机器人前向官方供应商接口校验凭据与 Bot 身份。
type IMVerifier interface {
	Verify(ctx context.Context, req IMVerifyRequest) (IMVerifiedBot, error)
}

// HTTPIMVerifierConfig 配置真实供应商校验器；官方域名在代码内写死，不可外部配置。
type HTTPIMVerifierConfig struct {
	Transport http.RoundTripper
	Timeout   time.Duration
	Logger    *slog.Logger
}

// HTTPIMVerifier 通过官方固定域名执行只读探测（飞书/Lark、Slack、钉钉远程验真；企微格式验真）。
type HTTPIMVerifier struct {
	client  *http.Client
	timeout time.Duration
	logger  *slog.Logger
}

const dingtalkOpenOrigin = "https://api.dingtalk.com"

// NewHTTPIMVerifier 构造 SSRF 安全的官方 IM 供应商校验器（禁用重定向、限超时与响应体积）。
func NewHTTPIMVerifier(cfg HTTPIMVerifierConfig) *HTTPIMVerifier {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = imVerifyDefaultTimeout
	}
	transport := cfg.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &HTTPIMVerifier{
		client:  safehttp.NewWithTransport(transport, timeout, true),
		timeout: timeout,
		logger:  logger,
	}
}

// Verify 按 provider 分派官方只读探测并返回冻结后的机器人身份。
func (v *HTTPIMVerifier) Verify(ctx context.Context, req IMVerifyRequest) (IMVerifiedBot, error) {
	if v == nil || v.client == nil {
		return IMVerifiedBot{}, ErrProviderUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, v.timeout)
	defer cancel()
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	switch provider {
	case "feishu":
		return v.verifyLark(ctx, feishuOpenOrigin, req.Credentials)
	case "lark":
		return v.verifyLark(ctx, larkOpenOrigin, req.Credentials)
	case "slack":
		return v.verifySlack(ctx, req.Credentials)
	case "wecom":
		return verifyWeComFormat(req.Credentials)
	case "dingtalk":
		return v.verifyDingTalk(ctx, req.Credentials)
	default:
		return IMVerifiedBot{}, ErrProviderUnavailable
	}
}

func (v *HTTPIMVerifier) verifyLark(ctx context.Context, origin string, creds map[string]string) (IMVerifiedBot, error) {
	appID := strings.TrimSpace(creds["appId"])
	secret := strings.TrimSpace(creds["appSecret"])
	token, err := v.larkTenantToken(ctx, origin, appID, secret)
	if err != nil {
		return IMVerifiedBot{}, err
	}
	openID, appName, err := v.larkBotInfo(ctx, origin, token)
	if err != nil {
		return IMVerifiedBot{}, err
	}
	return IMVerifiedBot{
		AppID:         appID,
		ExternalScope: appID,
		ExternalBotID: openID,
		DisplayName:   appName,
	}, nil
}

func (v *HTTPIMVerifier) larkTenantToken(ctx context.Context, origin, appID, secret string) (string, error) {
	body, err := json.Marshal(map[string]string{"app_id": appID, "app_secret": secret})
	if err != nil {
		return "", ErrProviderUnavailable
	}
	var resp struct {
		Code  *int   `json:"code"`
		Token string `json:"tenant_access_token"`
	}
	status, err := v.doJSON(ctx, http.MethodPost, origin+"/open-apis/auth/v3/tenant_access_token/internal",
		http.Header{"Content-Type": {"application/json; charset=utf-8"}}, body, &resp)
	return evalLarkTokenResp(v.logger, status, err, resp.Code, resp.Token)
}

func evalLarkTokenResp(logger *slog.Logger, status int, err error, code *int, token string) (string, error) {
	if err != nil {
		logVerifyFailure(logger, "lark", "tenant_access_token", status, "transport")
		return "", ErrProviderUnavailable
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		logVerifyFailure(logger, "lark", "tenant_access_token", status, larkCodeTag(code))
		return "", ErrCredentialInvalid
	}
	if (status != http.StatusOK && status != http.StatusBadRequest) || code == nil {
		logVerifyFailure(logger, "lark", "tenant_access_token", status, larkCodeTag(code))
		return "", ErrProviderUnavailable
	}
	if *code != 0 {
		logVerifyFailure(logger, "lark", "tenant_access_token", status, larkCodeTag(code))
		return "", ErrCredentialInvalid
	}
	if status != http.StatusOK || strings.TrimSpace(token) == "" {
		logVerifyFailure(logger, "lark", "tenant_access_token", status, "identity_missing")
		return "", ErrProviderUnavailable
	}
	return strings.TrimSpace(token), nil
}

func (v *HTTPIMVerifier) larkBotInfo(ctx context.Context, origin, token string) (string, string, error) {
	var resp struct {
		Code *int `json:"code"`
		Bot  struct {
			OpenID  string `json:"open_id"`
			AppName string `json:"app_name"`
		} `json:"bot"`
	}
	status, err := v.doJSON(ctx, http.MethodGet, origin+"/open-apis/bot/v3/info",
		http.Header{"Authorization": {"Bearer " + token}}, nil, &resp)
	if err != nil || status != http.StatusOK || resp.Code == nil || *resp.Code != 0 {
		logVerifyFailure(v.logger, "lark", "bot_info", status, larkCodeTag(resp.Code))
		return "", "", ErrProviderUnavailable
	}
	openID, ok := cleanVerifiedIdentity(resp.Bot.OpenID)
	if !ok {
		logVerifyFailure(v.logger, "lark", "bot_info", status, "identity_missing")
		return "", "", ErrProviderUnavailable
	}
	return openID, cleanVerifiedName(resp.Bot.AppName), nil
}

var slackRejectedErrors = map[string]bool{
	"invalid_auth":     true,
	"not_authed":       true,
	"token_revoked":    true,
	"token_expired":    true,
	"account_inactive": true,
	"invalid_token":    true,
}

func (v *HTTPIMVerifier) verifySlack(ctx context.Context, creds map[string]string) (IMVerifiedBot, error) {
	formAppID := strings.TrimSpace(creds["appId"])
	token := strings.TrimSpace(creds["botToken"])
	teamID, userID, botID, err := v.slackAuthTest(ctx, token)
	if err != nil {
		return IMVerifiedBot{}, err
	}
	appID, botName, err := v.slackBotInfo(ctx, token, botID, userID)
	if err != nil {
		return IMVerifiedBot{}, err
	}
	if appID != formAppID {
		logVerifyFailure(v.logger, "slack", "app_identity", http.StatusOK, "identity_mismatch")
		return IMVerifiedBot{}, ErrCredentialInvalid
	}
	if appToken := strings.TrimSpace(creds["appToken"]); appToken != "" {
		if err := v.slackSocketOpenTest(ctx, appToken); err != nil {
			return IMVerifiedBot{}, err
		}
	}
	return IMVerifiedBot{
		AppID:         appID,
		ExternalScope: teamID,
		ExternalBotID: userID,
		DisplayName:   botName,
	}, nil
}

func (v *HTTPIMVerifier) slackSocketOpenTest(ctx context.Context, appToken string) error {
	var resp struct {
		OK    bool   `json:"ok"`
		URL   string `json:"url"`
		Error string `json:"error"`
	}
	header := http.Header{
		"Authorization": {"Bearer " + appToken},
		"Content-Type":  {"application/x-www-form-urlencoded"},
	}
	status, err := v.doJSON(ctx, http.MethodPost, slackOpenOrigin+"/api/apps.connections.open", header, nil, &resp)
	if err := evalSlackStatus(v.logger, "socket_open", status, err, resp.OK, resp.Error); err != nil {
		return err
	}
	if strings.TrimSpace(resp.URL) == "" {
		logVerifyFailure(v.logger, "slack", "socket_open", status, "socket_url_missing")
		return ErrProviderUnavailable
	}
	return nil
}

func (v *HTTPIMVerifier) slackAuthTest(ctx context.Context, token string) (string, string, string, error) {
	var resp struct {
		OK                bool   `json:"ok"`
		Error             string `json:"error"`
		TeamID            string `json:"team_id"`
		UserID            string `json:"user_id"`
		BotID             string `json:"bot_id"`
		EnterpriseInstall bool   `json:"is_enterprise_install"`
	}
	header := http.Header{
		"Authorization": {"Bearer " + token},
		"Content-Type":  {"application/x-www-form-urlencoded"},
	}
	status, err := v.doJSON(ctx, http.MethodPost, slackOpenOrigin+"/api/auth.test", header, nil, &resp)
	if err := evalSlackStatus(v.logger, "auth_test", status, err, resp.OK, resp.Error); err != nil {
		return "", "", "", err
	}
	if resp.EnterpriseInstall {
		logVerifyFailure(v.logger, "slack", "auth_test", status, "enterprise_install_unsupported")
		return "", "", "", ErrProviderUnavailable
	}
	teamID, teamOK := cleanVerifiedIdentity(resp.TeamID)
	userID, userOK := cleanVerifiedIdentity(resp.UserID)
	botID, botOK := cleanVerifiedIdentity(resp.BotID)
	if !teamOK || !userOK || !botOK {
		logVerifyFailure(v.logger, "slack", "auth_test", status, "identity_missing")
		return "", "", "", ErrProviderUnavailable
	}
	return teamID, userID, botID, nil
}

func (v *HTTPIMVerifier) slackBotInfo(ctx context.Context, token, botID, userID string) (string, string, error) {
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Bot   struct {
			ID      string `json:"id"`
			Deleted bool   `json:"deleted"`
			Name    string `json:"name"`
			AppID   string `json:"app_id"`
			UserID  string `json:"user_id"`
		} `json:"bot"`
	}
	target := slackOpenOrigin + "/api/bots.info?" + url.Values{"bot": {botID}}.Encode()
	status, err := v.doJSON(ctx, http.MethodGet, target, http.Header{"Authorization": {"Bearer " + token}}, nil, &resp)
	if err := evalSlackStatus(v.logger, "bots_info", status, err, resp.OK, resp.Error); err != nil {
		return "", "", err
	}
	appID, appOK := cleanVerifiedIdentity(resp.Bot.AppID)
	if !appOK || resp.Bot.Deleted || resp.Bot.ID != botID || resp.Bot.UserID != userID {
		logVerifyFailure(v.logger, "slack", "bots_info", status, "identity_mismatch")
		return "", "", ErrProviderUnavailable
	}
	return appID, cleanVerifiedName(resp.Bot.Name), nil
}

func evalSlackStatus(logger *slog.Logger, step string, status int, err error, ok bool, code string) error {
	if err != nil {
		logVerifyFailure(logger, "slack", step, status, "transport")
		return ErrProviderUnavailable
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		logVerifyFailure(logger, "slack", step, status, slackCodeTag(code))
		return ErrCredentialInvalid
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		logVerifyFailure(logger, "slack", step, status, slackCodeTag(code))
		return ErrProviderUnavailable
	}
	if !ok && slackRejectedErrors[strings.TrimSpace(code)] {
		logVerifyFailure(logger, "slack", step, status, slackCodeTag(code))
		return ErrCredentialInvalid
	}
	if !ok {
		logVerifyFailure(logger, "slack", step, status, slackCodeTag(code))
		return ErrProviderUnavailable
	}
	return nil
}

func verifyWeComFormat(creds map[string]string) (IMVerifiedBot, error) {
	botID, ok := cleanVerifiedIdentity(creds["botId"])
	if !ok {
		return IMVerifiedBot{}, ErrInvalid
	}
	return IMVerifiedBot{AppID: botID, ExternalScope: botID, ExternalBotID: botID}, nil
}

func (v *HTTPIMVerifier) verifyDingTalk(ctx context.Context, creds map[string]string) (IMVerifiedBot, error) {
	verified, err := verifyDingTalkFormat(creds)
	if err != nil {
		return IMVerifiedBot{}, err
	}
	secret := strings.TrimSpace(creds["appSecret"])
	if secret == "" {
		return verified, nil
	}
	body, err := json.Marshal(map[string]string{"appKey": verified.AppID, "appSecret": secret})
	if err != nil {
		return IMVerifiedBot{}, ErrProviderUnavailable
	}
	var resp struct {
		AccessToken string `json:"accessToken"`
		Code        string `json:"code"`
	}
	status, err := v.doJSON(ctx, http.MethodPost, dingtalkOpenOrigin+"/v1.0/oauth2/accessToken",
		http.Header{"Content-Type": {"application/json; charset=utf-8"}}, body, &resp)
	if err := evalDingTalkTokenResp(v.logger, status, err, resp.AccessToken, resp.Code); err != nil {
		return IMVerifiedBot{}, err
	}
	return verified, nil
}

func evalDingTalkTokenResp(logger *slog.Logger, status int, err error, token, code string) error {
	if err != nil {
		logVerifyFailure(logger, "dingtalk", "access_token", status, "transport")
		return ErrProviderUnavailable
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden || (status == http.StatusBadRequest && strings.TrimSpace(code) != "") {
		logVerifyFailure(logger, "dingtalk", "access_token", status, cleanVerifyCode(code))
		return ErrCredentialInvalid
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		logVerifyFailure(logger, "dingtalk", "access_token", status, cleanVerifyCode(code))
		return ErrProviderUnavailable
	}
	if strings.TrimSpace(token) == "" {
		logVerifyFailure(logger, "dingtalk", "access_token", status, "token_missing")
		return ErrCredentialInvalid
	}
	return nil
}

func cleanVerifyCode(code string) string {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return "none"
	}
	return "dingtalk_rejected"
}

func verifyDingTalkFormat(creds map[string]string) (IMVerifiedBot, error) {
	appKey, ok1 := cleanVerifiedIdentity(creds["appKey"])
	robotCode, ok2 := cleanVerifiedIdentity(creds["robotCode"])
	if !ok1 || !ok2 {
		return IMVerifiedBot{}, ErrInvalid
	}
	return IMVerifiedBot{AppID: appKey, ExternalScope: appKey, ExternalBotID: robotCode}, nil
}

func (v *HTTPIMVerifier) doJSON(ctx context.Context, method, target string, header http.Header, body []byte, dest any) (int, error) {
	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bodyReader)
	if err != nil {
		return 0, err
	}
	maps.Copy(req.Header, header)
	resp, err := v.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, imVerifyMaxBytes+1))
	if err != nil {
		return resp.StatusCode, err
	}
	if len(raw) > imVerifyMaxBytes {
		return resp.StatusCode, errors.New("provider response exceeds size cap")
	}
	if err := json.Unmarshal(raw, dest); err != nil {
		return resp.StatusCode, err
	}
	return resp.StatusCode, nil
}

func larkCodeTag(code *int) string {
	if code == nil {
		return "no_code"
	}
	return "lark_code_" + strconv.Itoa(*code)
}

func slackCodeTag(code string) string {
	trimmed := strings.TrimSpace(code)
	if slackRejectedErrors[trimmed] {
		return trimmed
	}
	if trimmed == "" {
		return "none"
	}
	return "unknown"
}

func logVerifyFailure(logger *slog.Logger, provider, step string, status int, reason string) {
	if logger == nil {
		return
	}
	logger.Warn("autopilot IM provider verification failed", "provider", provider, "step", step, "http_status", status, "reason", reason)
}

func cleanVerifiedIdentity(raw string) (string, bool) {
	val := strings.TrimSpace(raw)
	if val == "" || len(val) > imVerifyMaxIdentityLen || strings.IndexFunc(val, unicode.IsControl) >= 0 {
		return "", false
	}
	return val, true
}

func cleanVerifiedName(raw string) string {
	val := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(raw))
	if utf8.RuneCountInString(val) > imVerifyMaxNameRunes {
		return string([]rune(val)[:imVerifyMaxNameRunes])
	}
	return val
}

func imProviderFamily(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "feishu", "lark":
		return "lark"
	default:
		return strings.ToLower(strings.TrimSpace(provider))
	}
}
