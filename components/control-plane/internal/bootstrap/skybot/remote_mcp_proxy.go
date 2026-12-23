package skybot

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

const maxMCPProxyBodyBytes = 4 << 20

var mcpProxyBindingPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

type remoteMCPProxyParams struct {
	BindingID  string            `json:"bindingId"`
	Method     string            `json:"method"`
	Headers    map[string]string `json:"headers,omitempty"`
	BodyBase64 string            `json:"bodyBase64,omitempty"`
}

type remoteMCPProxyResult struct {
	Status     int               `json:"status"`
	Headers    map[string]string `json:"headers,omitempty"`
	BodyBase64 string            `json:"bodyBase64,omitempty"`
}

func (b *RemoteConnectorBridge) handleMCPProxy(ctx context.Context, _ identity.Principal, params json.RawMessage) (json.RawMessage, error) {
	return proxyMCPRequest(ctx, strings.TrimSpace(os.Getenv("FUSION_MCP_GATEWAY_URL")), params)
}

func proxyMCPRequest(ctx context.Context, gatewayBase string, params json.RawMessage) (json.RawMessage, error) {
	req, err := buildMCPProxyRequest(ctx, gatewayBase, params)
	if err != nil {
		return nil, err
	}
	return doMCPProxyRequest(req)
}

func buildMCPProxyRequest(ctx context.Context, gatewayBase string, params json.RawMessage) (*http.Request, error) {
	var in remoteMCPProxyParams
	if err := unmarshalOptionalJSON(params, &in); err != nil {
		return nil, localconnector.ErrInvalid
	}
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if !mcpProxyBindingPattern.MatchString(in.BindingID) || !allowedMCPProxyMethod(method) {
		return nil, localconnector.ErrInvalid
	}
	parsedBase, err := url.Parse(strings.TrimSpace(gatewayBase))
	if err != nil || (parsedBase.Scheme != "http" && parsedBase.Scheme != "https") || parsedBase.Host == "" {
		return nil, localconnector.ErrRemoteBridgeUnavailable
	}
	parsedBase.Path = strings.TrimRight(parsedBase.Path, "/") + "/mcp/" + in.BindingID
	body, err := decodeProxyBody(in.BodyBase64)
	if err != nil {
		return nil, localconnector.ErrInvalid
	}
	// #nosec G704 -- 目标地址固定为受信任部署环境变量 FUSION_MCP_GATEWAY_URL 下的 /mcp/{bindingId}，bindingId 经正则白名单校验。
	req, err := http.NewRequestWithContext(ctx, method, parsedBase.String(), bytes.NewReader(body))
	if err != nil {
		return nil, localconnector.ErrInvalid
	}
	copyMCPRequestHeaders(req, in.Headers)
	return req, nil
}

func allowedMCPProxyMethod(method string) bool {
	return method == http.MethodPost || method == http.MethodGet || method == http.MethodDelete
}

func doMCPProxyRequest(req *http.Request) (json.RawMessage, error) {
	// #nosec G704 -- 目标地址固定为受信任部署环境变量 FUSION_MCP_GATEWAY_URL 下的 /mcp/{bindingId}。
	resp, err := safehttp.NewDirect(65 * time.Second).Do(req)
	if err != nil {
		return nil, localconnector.ErrRemoteBridgeUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := safeio.ReadAllLimit(resp.Body, maxMCPProxyBodyBytes)
	if err != nil {
		return nil, localconnector.ErrRemoteBridgeUnavailable
	}
	return json.Marshal(remoteMCPProxyResult{
		Status:     resp.StatusCode,
		Headers:    extractMCPResponseHeaders(resp.Header),
		BodyBase64: base64.StdEncoding.EncodeToString(respBody),
	})
}

func decodeProxyBody(raw string) ([]byte, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	body, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(body) > maxMCPProxyBodyBytes {
		return nil, localconnector.ErrInvalid
	}
	return body, nil
}

func copyMCPRequestHeaders(req *http.Request, headers map[string]string) {
	for k, v := range headers {
		canonical := http.CanonicalHeaderKey(strings.TrimSpace(k))
		switch canonical {
		case "Authorization", "Content-Type", "Accept", "Mcp-Session-Id", "Mcp-Protocol-Version", "Last-Event-Id":
			if v != "" {
				req.Header.Set(canonical, v)
			}
		}
	}
}

func extractMCPResponseHeaders(h http.Header) map[string]string {
	out := make(map[string]string)
	for _, key := range []string{"Content-Type", "Mcp-Session-Id", "Mcp-Protocol-Version", "Cache-Control"} {
		if v := h.Get(key); v != "" {
			out[key] = v
		}
	}
	return out
}
