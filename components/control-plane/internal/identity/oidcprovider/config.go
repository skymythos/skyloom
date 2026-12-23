// Package oidcprovider 将现有 Fusion 身份会话发布为通用 OIDC 授权码服务。
package oidcprovider

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

// Config 只接受部署方静态注册的客户端；Secret 不能从浏览器配置。
type Config struct {
	Issuer    string
	Clients   []Client
	AllowHTTP bool
}

// Client 固定回调地址和机密；不支持动态注册、通配回调或其他授权类型。
type Client struct {
	ID        string   `json:"client_id"`
	Secret    string   `json:"client_secret"`
	Redirects []string `json:"redirect_uris"`
	allowHTTP bool
}

// FromEnvironment 在未启用时不读取 Secret；开启但配置错误时阻止启动。
func FromEnvironment() (Config, bool, error) {
	if os.Getenv("FUSION_OIDC_ENABLED") != "true" {
		return Config{}, false, nil
	}
	c := Config{Issuer: strings.TrimRight(os.Getenv("FUSION_OIDC_ISSUER"), "/"), AllowHTTP: os.Getenv("FUSION_OIDC_ALLOW_INSECURE_HTTP") == "true"}
	if c.Issuer == "" {
		c.Issuer = strings.TrimRight(os.Getenv("FUSION_PUBLIC_BASE_URL"), "/") + "/oidc"
	}
	if err := json.Unmarshal([]byte(os.Getenv("FUSION_OIDC_CLIENTS_JSON")), &c.Clients); err != nil {
		return c, true, errors.New("invalid OIDC static clients JSON")
	}
	return c, true, c.validate()
}

func (c Config) validate() error {
	issuer, err := url.Parse(c.Issuer)
	if err != nil {
		return errors.New("invalid OIDC issuer")
	}
	if issuer.Path != "/oidc" || !validURL(issuer, c.AllowHTTP) {
		return errors.New("OIDC issuer must be an HTTPS origin with /oidc path")
	}
	if len(c.Clients) == 0 {
		return errors.New("OIDC requires registered clients")
	}
	ids := map[string]bool{}
	for _, client := range c.Clients {
		if ids[client.ID] {
			return errors.New("duplicate OIDC client")
		}
		if err := client.validate(c.AllowHTTP); err != nil {
			return err
		}
		ids[client.ID] = true
	}
	return nil
}

func (c Client) validate(allowHTTP bool) error {
	if c.ID == "" || len(c.Secret) < 32 || len(c.Redirects) == 0 {
		return errors.New("invalid OIDC client registration")
	}
	for _, redirect := range c.Redirects {
		uri, err := url.Parse(redirect)
		if err != nil {
			return errors.New("invalid OIDC redirect URI")
		}
		if !validURL(uri, allowHTTP) || strings.Contains(redirect, "*") {
			return errors.New("invalid OIDC redirect URI")
		}
	}
	return nil
}

func validURL(u *url.URL, allowHTTP bool) bool {
	if u == nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if !allowHTTP || u.Scheme != "http" {
		return false
	}
	return loopbackHost(u.Hostname())
}

func loopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

func (c Client) GetID() string                       { return c.ID }
func (c Client) RedirectURIs() []string              { return append([]string(nil), c.Redirects...) }
func (c Client) PostLogoutRedirectURIs() []string    { return nil }
func (c Client) ApplicationType() op.ApplicationType { return op.ApplicationTypeWeb }
func (c Client) AuthMethod() oidc.AuthMethod         { return oidc.AuthMethodBasic }
func (c Client) ResponseTypes() []oidc.ResponseType {
	return []oidc.ResponseType{oidc.ResponseTypeCode}
}
func (c Client) GrantTypes() []oidc.GrantType                                 { return []oidc.GrantType{oidc.GrantTypeCode} }
func (c Client) LoginURL(id string) string                                    { return "/oidc/resume?id=" + url.QueryEscape(id) }
func (c Client) AccessTokenType() op.AccessTokenType                          { return op.AccessTokenTypeBearer }
func (c Client) IDTokenLifetime() time.Duration                               { return 5 * time.Minute }
func (c Client) DevMode() bool                                                { return c.allowHTTP }
func (c Client) RestrictAdditionalIdTokenScopes() func([]string) []string     { return copyScopes }
func (c Client) RestrictAdditionalAccessTokenScopes() func([]string) []string { return copyScopes }
func copyScopes(scopes []string) []string                                     { return append([]string(nil), scopes...) }
func (c Client) IsScopeAllowed(scope string) bool {
	return scope == "openid" || scope == "profile" || scope == "email"
}
func (c Client) IDTokenUserinfoClaimsAssertion() bool { return true }
func (c Client) ClockSkew() time.Duration             { return 0 }
func (c Client) accepts(secret string) bool {
	return subtle.ConstantTimeCompare([]byte(c.Secret), []byte(secret)) == 1
}
