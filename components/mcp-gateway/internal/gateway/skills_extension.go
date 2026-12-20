package gateway

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpskills"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const ssePeerForwardHeader = "X-Fusion-SSE-Peer-Hop"

// serverCapabilitiesForTransport 按传输协议与策略构造 MCP ServerCapabilities。
// 仅 Streamable HTTP（/mcp/{id}）且策略开启时宣告 SEP-2640 扩展；旧版 /sse/{id} 永不宣告。
func serverCapabilitiesForTransport(transport mcpskills.Transport, policy mcpskills.Policy) *mcp.ServerCapabilities {
	caps := &mcp.ServerCapabilities{
		Tools: &mcp.ToolCapabilities{},
	}
	if mcpskills.AdvertiseExtension(transport, policy) {
		caps.Resources = &mcp.ResourceCapabilities{}
		caps.AddExtension(mcpskills.ExtensionID, map[string]any{
			"allowScripts": policy.AllowScripts,
		})
	}
	return caps
}

func (s *Service) skillsPolicyForConnection() mcpskills.Policy {
	if s.config.SkillsPolicy != nil {
		return *s.config.SkillsPolicy
	}
	return mcpskills.DefaultPolicy()
}

// encodeSSESessionRoute 把持有 SSE 长连接的本机 PeerBaseURL 与随机会话键打包并用 SigningKey 签名，
// 使任意副本收到 POST /sse/{id}/{session} 时无需 ClientIP 粘性即可准确转发。
func encodeSSESessionRoute(signingKey []byte, peerBaseURL, sessionKey string) string {
	peer := strings.TrimRight(strings.TrimSpace(peerBaseURL), "/")
	if peer == "" || len(signingKey) == 0 {
		return sessionKey
	}
	payload := base64.RawURLEncoding.EncodeToString([]byte(peer + "|" + sessionKey))
	mac := hmac.New(sha256.New, signingKey)
	_, _ = mac.Write([]byte("sse-route:" + payload))
	sig := hex.EncodeToString(mac.Sum(nil))[:24]
	return "p1." + payload + "." + sig
}

// decodeSSESessionRoute 校验并解析签名后的跨副本 SSE 路由令牌。
func decodeSSESessionRoute(signingKey []byte, routeToken string) (peerBaseURL, sessionKey string, ok bool) {
	if !strings.HasPrefix(routeToken, "p1.") || len(signingKey) == 0 {
		return "", routeToken, false
	}
	payload, sig, hasDot := strings.Cut(strings.TrimPrefix(routeToken, "p1."), ".")
	if !hasDot || !verifySSERouteSig(signingKey, payload, sig) {
		return "", "", false
	}
	return unpackSSERoutePayload(payload)
}

func verifySSERouteSig(signingKey []byte, payload, sig string) bool {
	if payload == "" || sig == "" {
		return false
	}
	mac := hmac.New(sha256.New, signingKey)
	_, _ = mac.Write([]byte("sse-route:" + payload))
	expected := hex.EncodeToString(mac.Sum(nil))[:24]
	return hmac.Equal([]byte(sig), []byte(expected))
}

func unpackSSERoutePayload(payload string) (string, string, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return "", "", false
	}
	peer, key, cutOK := strings.Cut(string(raw), "|")
	if !cutOK || peer == "" || key == "" {
		return "", "", false
	}
	return peer, key, true
}

func (g *sseGateway) forwardToPeer(w http.ResponseWriter, r *http.Request, peerBaseURL string) bool {
	if r.Header.Get(ssePeerForwardHeader) != "" {
		return false
	}
	target, ok := buildSSEPeerTarget(peerBaseURL, r.URL.RequestURI())
	if !ok {
		return false
	}
	// #nosec G704 -- peerBaseURL 经 decodeSSESessionRoute HMAC 校验，仅转发至集群同服务副本。
	outReq, err := http.NewRequestWithContext(r.Context(), r.Method, target, http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		http.Error(w, "peer forward failed", http.StatusBadGateway)
		return true
	}
	outReq.Header = r.Header.Clone()
	outReq.Header.Set(ssePeerForwardHeader, "1")
	client := g.peerClient
	if client == nil {
		client = safehttp.New(30 * time.Second)
	}
	// #nosec G704 -- 目标为经签名核验的同服务内网副本。
	resp, err := client.Do(outReq)
	if err != nil {
		http.Error(w, "peer unavailable", http.StatusBadGateway)
		return true
	}
	defer func() { _ = resp.Body.Close() }()
	writeSSEPeerResponse(w, resp)
	return true
}

func buildSSEPeerTarget(peerBaseURL, requestURI string) (string, bool) {
	parsed, err := url.Parse(peerBaseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", false
	}
	return strings.TrimRight(peerBaseURL, "/") + requestURI, true
}

func writeSSEPeerResponse(w http.ResponseWriter, resp *http.Response) {
	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 4<<20))
}
