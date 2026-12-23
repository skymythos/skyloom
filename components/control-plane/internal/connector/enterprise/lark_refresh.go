package enterpriseconnector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const larkRefreshResponseLimit = 64 << 10

// larkRefreshFailure 只携带稳定分类；供应商响应和敏感令牌不进入日志或错误文本。
type larkRefreshFailure struct {
	code  int
	retry bool
}

func (e *larkRefreshFailure) Error() string {
	if e.code != 0 {
		return fmt.Sprintf("lark refresh failed: code %d", e.code)
	}
	return "lark refresh result unknown"
}

type larkRefreshResponse struct {
	Code                  *int            `json:"code"`
	AccessToken           string          `json:"access_token"`
	RefreshToken          string          `json:"refresh_token"`
	ExpiresIn             *int64          `json:"expires_in"`
	RefreshTokenExpiresIn *int64          `json:"refresh_token_expires_in"`
	TokenType             string          `json:"token_type"`
	Scope                 json.RawMessage `json:"scope"`
	Error                 string          `json:"error"`
	TenantID              string          `json:"tenant_key"`
	Subject               string          `json:"open_id"`
}

// 固定官方 CLI v1.0.98 internal/auth/uat_client.go:396-690 的协议映射。
// 单次 RT 的写后结果不确定时绝不重放；重试/重授权的持久决定留给 Connector。
func (a *LarkAdapter) refreshContentGrant(ctx context.Context, refreshToken string) (grantedCredential, error) {
	if ctx.Err() != nil {
		return grantedCredential{}, &larkRefreshFailure{retry: true}
	}
	if refreshToken == "" || refreshToken != strings.TrimSpace(refreshToken) || strings.ContainsAny(refreshToken, "\r\n") {
		return grantedCredential{}, &larkRefreshFailure{}
	}
	body, _ := json.Marshal(map[string]string{
		"grant_type": "refresh_token", "client_id": a.config.AppID,
		"client_secret": a.config.AppSecret, "refresh_token": refreshToken,
	})
	endpoint, err := a.larkRefreshEndpoint()
	if err != nil {
		return grantedCredential{}, &larkRefreshFailure{retry: true}
	}
	var wroteHeaders, wroteRequest atomic.Bool
	trace := &httptrace.ClientTrace{
		WroteHeaders: func() { wroteHeaders.Store(true) },
		WroteRequest: func(httptrace.WroteRequestInfo) { wroteRequest.Store(true) },
	}
	request, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return grantedCredential{}, &larkRefreshFailure{retry: true}
	}
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	client := a.refreshHTTPClient()
	// Do 尚未开始时取消不会消耗 RT；进入 Do 后只能按写入证据判断。
	if ctx.Err() != nil {
		return grantedCredential{}, &larkRefreshFailure{retry: true}
	}
	response, err := client.Do(request)
	if err != nil {
		return grantedCredential{}, &larkRefreshFailure{retry: larkRefreshPreWrite(err, wroteHeaders.Load(), wroteRequest.Load())}
	}
	defer func() { _ = response.Body.Close() }()
	return decodeLarkRefresh(response, refreshToken)
}

func (a *LarkAdapter) larkRefreshEndpoint() (string, error) {
	base, err := url.Parse(a.config.APIBaseURL)
	if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" {
		return "", ErrInvalid
	}
	base.Path, base.RawPath, base.RawQuery, base.Fragment = "/open-apis/authen/v2/oauth/token", "", "", ""
	return base.String(), nil
}

func (a *LarkAdapter) refreshHTTPClient() http.Client {
	return *safehttp.CloneWithTimeout(a.client, 10*time.Second, true)
}

func larkRefreshPreWrite(err error, wroteHeaders, wroteRequest bool) bool {
	if wroteHeaders || wroteRequest {
		return false
	}
	var network *net.OpError
	return errors.As(err, &network) && network.Op == "dial"
}

func decodeLarkRefresh(response *http.Response, oldRefreshToken string) (grantedCredential, error) {
	payload, err := readLarkRefreshResponse(response.Body)
	if err != nil || payload.Code == nil {
		return grantedCredential{}, &larkRefreshFailure{}
	}
	if *payload.Code != 0 {
		return grantedCredential{}, &larkRefreshFailure{code: *payload.Code, retry: larkRefreshRejectedRetry(*payload.Code)}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 || payload.Error != "" || !validLarkRefreshPayload(payload, oldRefreshToken) {
		return grantedCredential{}, &larkRefreshFailure{}
	}
	return larkRefreshGrant(payload)
}

func readLarkRefreshResponse(bodyReader io.Reader) (larkRefreshResponse, error) {
	body, err := io.ReadAll(io.LimitReader(bodyReader, larkRefreshResponseLimit+1))
	if err != nil || len(body) > larkRefreshResponseLimit {
		return larkRefreshResponse{}, &larkRefreshFailure{}
	}
	var payload larkRefreshResponse
	if json.Unmarshal(body, &payload) != nil {
		return larkRefreshResponse{}, &larkRefreshFailure{}
	}
	return payload, nil
}

func larkRefreshGrant(payload larkRefreshResponse) (grantedCredential, error) {
	scopes, ok := parseLarkRefreshScope(payload.Scope)
	if !ok {
		return grantedCredential{}, &larkRefreshFailure{}
	}
	now := time.Now().UTC()
	accessExpiry := now.Add(time.Duration(*payload.ExpiresIn) * time.Second)
	grant := grantedCredential{AccessToken: payload.AccessToken, RefreshToken: payload.RefreshToken,
		ExpiresAt: &accessExpiry, Scopes: scopes, TenantID: payload.TenantID, Subject: payload.Subject}
	if payload.RefreshTokenExpiresIn != nil {
		refreshExpiry := now.Add(time.Duration(*payload.RefreshTokenExpiresIn) * time.Second)
		grant.RefreshTokenExpiresAt = &refreshExpiry
	}
	return grant, nil
}

func larkRefreshRejectedRetry(code int) bool {
	switch code {
	case 20026, 20037, 20064, 20073:
		return false
	case 20050, 99991400:
		return true
	default:
		return true // 明确拒绝但未证实 RT 失效；保留原代际并退避。
	}
}

func validLarkRefreshPayload(payload larkRefreshResponse, old string) bool {
	return validLarkRefreshToken(payload.AccessToken) && validLarkRefreshToken(payload.RefreshToken) &&
		payload.RefreshToken != old && (payload.TokenType == "" || strings.EqualFold(payload.TokenType, "Bearer")) &&
		validLarkRefreshSeconds(payload.ExpiresIn) &&
		(payload.RefreshTokenExpiresIn == nil || validLarkRefreshSeconds(payload.RefreshTokenExpiresIn))
}

func validLarkRefreshToken(value string) bool {
	return value != "" && value == strings.TrimSpace(value) && !strings.ContainsAny(value, "\r\n")
}

func validLarkRefreshSeconds(seconds *int64) bool {
	return seconds != nil && *seconds > 0 && *seconds <= math.MaxInt64/int64(time.Second)
}

// nil=响应未给 scope；显式空字符串或空数组=实际授权为空。
func parseLarkRefreshScope(raw json.RawMessage) ([]string, bool) {
	if len(raw) == 0 {
		return nil, true
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil, false
	}
	switch typed := value.(type) {
	case string:
		return append([]string{}, strings.Fields(typed)...), true
	case []any:
		result := []string{}
		for _, item := range typed {
			text, ok := item.(string)
			if !ok || text == "" || strings.ContainsAny(text, " \t\r\n") {
				return nil, false
			}
			result = append(result, text)
		}
		return result, true
	default:
		return nil, false
	}
}
