package capabilityhttp

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"net/url"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
)

// 每次授权使用独立的 HttpOnly cookie，将 OAuth state 绑定到发起浏览器。
// 匿名回调只凭 state 会允许攻击者借其他人的授权给自己的连接绑定凭据。
func (h *Handler) bindMCPOAuthBrowser(w http.ResponseWriter, authorizationURL string) error {
	state, err := oauthAuthorizationState(authorizationURL)
	if err != nil {
		return err
	}
	name, value := mcpOAuthBrowserIdentity(state)
	setMCPOAuthBrowserCookie(w, name, value, 600, time.Now().UTC().Add(10*time.Minute))
	return nil
}
func (h *Handler) consumeMCPOAuthBrowser(w http.ResponseWriter, r *http.Request, state string) bool {
	name, expected := mcpOAuthBrowserIdentity(state)
	actual, err := r.Cookie(name)
	setMCPOAuthBrowserCookie(w, name, "", -1, time.Unix(1, 0).UTC())
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(actual.Value), []byte(expected)) == 1
}
func mcpOAuthBrowserIdentity(state string) (string, string) {
	sum := sha256.Sum256([]byte(state))
	digest := hex.EncodeToString(sum[:])
	return "__Host-fusion-mcp-oauth-" + digest[:24], digest
}
func setMCPOAuthBrowserCookie(w http.ResponseWriter, name, value string, maxAge int, expires time.Time) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: maxAge, Expires: expires})
}

func oauthAuthorizationState(value string) (string, error) {
	parsed, err := url.Parse(value)
	if err != nil || !validOAuthAuthorizationURL(parsed) {
		return "", mcpgateway.ErrUnavailable
	}
	states := parsed.Query()["state"]
	if len(states) != 1 || states[0] == "" || len(states[0]) > 1024 {
		return "", mcpgateway.ErrUnavailable
	}
	return states[0], nil
}
func validOAuthAuthorizationURL(parsed *url.URL) bool {
	return parsed.Host != "" && parsed.User == nil && parsed.Fragment == "" && (parsed.Scheme == "https" || parsed.Scheme == "http")
}
