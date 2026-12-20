package cowork

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// 编排包下载的配置。令牌与 GET /internal/capabilities/<digest> 入口共用 FUSION_SANDBOX_TOKEN_KEY。
const (
	DownloadTokenKeyEnv  = "FUSION_SANDBOX_TOKEN_KEY"
	downloadBaseURLEnv   = "FUSION_AUTOMATION_CAPABILITY_BASE_URL"
	downloadTTLEnv       = "FUSION_AUTOMATION_DOWNLOAD_TTL"
	downloadNamespaceEnv = "FUSION_POD_NAMESPACE"
	defaultDownloadTTL   = 15 * time.Minute
)

// downloads 为编排 Run 签发包下载凭据。taskId 是 Run ID，令牌只覆盖这个 Run 的包。
type downloads struct {
	key     []byte
	baseURL string
	ttl     time.Duration
	now     func() time.Time
}

func (d downloads) SignDownloads(runID string, digests []string) (*automation.CapabilityDownloads, error) {
	expiresAt := d.now().UTC().Add(d.ttl)
	token, err := capabilityprovisioner.SignDownloadToken(d.key, runID, digests, expiresAt)
	if err != nil {
		return nil, err
	}
	return &automation.CapabilityDownloads{BaseURL: d.baseURL, Token: token, ExpiresAt: expiresAt}, nil
}

// DownloadSigner 按环境变量构造下载签名器。没有令牌密钥时返回 nil：有包的 Run 会以
// capability_downloads_unavailable 失败。下载地址默认是本命名空间内控制面 Service 的
// /internal/capabilities，与 Sandbox 的包下载相同；FUSION_AUTOMATION_CAPABILITY_BASE_URL 可以覆盖。
// 凭据有效期默认 15 分钟，FUSION_AUTOMATION_DOWNLOAD_TTL 可以设为 1 分钟到 24 小时。
func DownloadSigner(lookup func(string) (string, bool)) (agentsservice.DownloadSigner, error) {
	key, _ := lookup(DownloadTokenKeyEnv)
	if len(key) < 32 {
		return nil, nil
	}
	base, err := downloadBaseURL(lookup)
	if err != nil {
		return nil, err
	}
	ttl := defaultDownloadTTL
	if raw, ok := lookup(downloadTTLEnv); ok && strings.TrimSpace(raw) != "" {
		ttl, err = time.ParseDuration(strings.TrimSpace(raw))
		if err != nil || ttl < time.Minute || ttl > 24*time.Hour {
			return nil, fmt.Errorf("invalid %s", downloadTTLEnv)
		}
	}
	return downloads{key: []byte(key), baseURL: base, ttl: ttl, now: time.Now}, nil
}

// downloadBaseURL 返回包下载地址，不带结尾的 /。
func downloadBaseURL(lookup func(string) (string, bool)) (string, error) {
	raw, _ := lookup(downloadBaseURLEnv)
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		namespace, _ := lookup(downloadNamespaceEnv)
		if namespace = strings.TrimSpace(namespace); namespace == "" {
			namespace = "fusion"
		}
		return "http://fusion-control-plane." + namespace + ".svc.cluster.local:8080/internal/capabilities", nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" {
		return "", fmt.Errorf("invalid %s", downloadBaseURLEnv)
	}
	return raw, nil
}
