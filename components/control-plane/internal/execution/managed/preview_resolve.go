package managed

import (
	"crypto/hmac"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/previewtoken"
)

// InternalPreviewResolvePath 是控制面内部端口（:8086）向入网网关提供沙箱预览上游解析的 RouteOnly 路径。
const InternalPreviewResolvePath = "/internal/v1/preview/resolve"

// PreviewResolveResponse 描述控制面为指定 (sandboxId, port) 解析得到的上游目标与附加流量头。
type PreviewResolveResponse struct {
	UpstreamURL string            `json:"upstreamUrl"`
	Headers     map[string]string `json:"headers,omitempty"`
}

// NewPreviewResolveHandler 构造仅供 fusion-gateway --role=ingress 调用的沙箱预览目标解析器。
// 强制校验内部服务令牌并硬拒绝 envd:49983 控制面端口。
func NewPreviewResolveHandler(pool *e2bpool.Pool, internalToken string) (http.Handler, error) {
	token := strings.TrimSpace(internalToken)
	if len(token) < 32 {
		return nil, ErrInvalidSpec
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !hmac.Equal([]byte(strings.TrimSpace(r.Header.Get("Authorization"))), []byte("Bearer "+token)) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if pool == nil {
			http.Error(w, "e2b pool unavailable", http.StatusServiceUnavailable)
			return
		}
		servePreviewResolve(w, r, pool)
	}), nil
}

func servePreviewResolve(w http.ResponseWriter, r *http.Request, pool *e2bpool.Pool) {
	clusterID, sandboxID, port, status, msg := parsePreviewResolveQuery(r)
	if msg != "" {
		http.Error(w, msg, status)
		return
	}
	resp, status, msg := resolvePreviewTargetFromPool(r, pool, clusterID, sandboxID, port)
	if msg != "" {
		http.Error(w, msg, status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(resp)
}

func parsePreviewResolveQuery(r *http.Request) (clusterID, sandboxID string, port, errStatus int, errMsg string) {
	rawSandbox := strings.TrimSpace(r.URL.Query().Get("sandboxId"))
	parsedPort, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("port")))
	if rawSandbox == "" || err != nil || parsedPort <= 0 || parsedPort > 65535 {
		return "", "", 0, http.StatusBadRequest, "invalid sandboxId or port"
	}
	if parsedPort == previewtoken.EnvdReservedPort {
		return "", "", 0, http.StatusForbidden, "sandbox control port is forbidden"
	}
	clusterID = strings.TrimSpace(r.URL.Query().Get("clusterId"))
	sandboxID = rawSandbox
	if left, right, cut := strings.Cut(rawSandbox, "~"); cut && left != "" && right != "" {
		if clusterID == "" {
			clusterID = left
		}
		sandboxID = right
	}
	return clusterID, sandboxID, parsedPort, 0, ""
}

func resolvePreviewTargetFromPool(
	r *http.Request,
	pool *e2bpool.Pool,
	clusterID, sandboxID string,
	port int,
) (PreviewResolveResponse, int, string) {
	resolvedClusterID, target, status, msg := selectPreviewClusterAndTarget(r, pool, clusterID, sandboxID)
	if msg != "" {
		return PreviewResolveResponse{}, status, msg
	}
	client, _, err := pool.Client(resolvedClusterID)
	if err != nil {
		return PreviewResolveResponse{}, http.StatusNotFound, "unknown e2b cluster"
	}
	if port == client.EnvdPort() {
		return PreviewResolveResponse{}, http.StatusForbidden, "sandbox control port is forbidden"
	}
	upstreamRaw, err := client.ResolvePortURL(target, port)
	if err != nil {
		return PreviewResolveResponse{}, http.StatusBadGateway, "e2b preview upstream unavailable"
	}
	probeReq, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, "http://e2b.internal/", nil)
	client.ApplyTrafficHeaders(probeReq, target, port)
	headers := map[string]string{}
	for k, vals := range probeReq.Header {
		if len(vals) > 0 {
			headers[k] = vals[0]
		}
	}
	upstreamRaw = applyPreviewDataProxy(upstreamRaw, client.DataProxyAddr(), headers)
	return PreviewResolveResponse{UpstreamURL: upstreamRaw, Headers: headers}, 0, ""
}

func selectPreviewClusterAndTarget(
	r *http.Request,
	pool *e2bpool.Pool,
	clusterID, sandboxID string,
) (string, e2bclient.EnvdTarget, int, string) {
	if clusterID != "" {
		return clusterID, pool.ResolveEnvdTarget(r.Context(), clusterID, sandboxID), 0, ""
	}
	clusters := pool.ListClusters()
	if len(clusters) == 0 {
		return "", e2bclient.EnvdTarget{}, http.StatusNotFound, "no mounted e2b cluster"
	}
	fallbackCluster := clusters[0].ClusterID
	fallbackTarget := pool.ResolveEnvdTarget(r.Context(), fallbackCluster, sandboxID)
	if hasSandboxAccessToken(fallbackTarget) {
		return fallbackCluster, fallbackTarget, 0, ""
	}
	for _, cluster := range clusters[1:] {
		candidate := pool.ResolveEnvdTarget(r.Context(), cluster.ClusterID, sandboxID)
		if hasSandboxAccessToken(candidate) {
			return cluster.ClusterID, candidate, 0, ""
		}
	}
	return fallbackCluster, fallbackTarget, 0, ""
}

func hasSandboxAccessToken(target e2bclient.EnvdTarget) bool {
	return strings.TrimSpace(target.EnvdAccessToken) != "" || strings.TrimSpace(target.TrafficAccessToken) != ""
}

func applyPreviewDataProxy(upstreamRaw, proxyAddr string, headers map[string]string) string {
	if proxyAddr == "" {
		return upstreamRaw
	}
	parsed, err := url.Parse(upstreamRaw)
	if err != nil || parsed.Host == "" {
		return upstreamRaw
	}
	headers["Host"] = parsed.Host
	parsed.Host = proxyAddr
	return parsed.String()
}
