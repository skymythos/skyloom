// Package diagnostics 提供控制面到 Sandbox 的证书引导与 A2A 诊断通道。
package diagnostics

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

const (
	// EnvRootPEM 通过 SecretLease 向 Sandbox 投影公开根证书。
	EnvRootPEM = "FUSION_DIAGNOSTIC_ROOT_PEM"
	// EnvBootstrapKey 向 Sandbox 注入独立身份的十六进制引导密钥，不能通过 HTTP 传输。
	EnvBootstrapKey = "FUSION_DIAGNOSTIC_BOOTSTRAP_KEY"
	// EnvIdentityJSON 向 Sandbox 注入 kind/id/generation 身份 JSON。
	EnvIdentityJSON = "FUSION_DIAGNOSTIC_IDENTITY_JSON"
	// TLSPort 是 Sandbox 专用 mTLS 诊断监听端口。
	TLSPort = 17690
	// Port 是供创建流程共用的诊断 TLS 监听端口。
	Port = TLSPort
	// A2APath 是直接访问目标 IP 的诊断协议入口。
	A2APath = "/internal/v1/sandbox-diagnostics/a2a"
	// Path 是供创建流程共用的 A2A 诊断路径。
	Path            = A2APath
	certificateTTL  = 30 * time.Minute
	bootstrapDomain = "fusion-sandbox-diagnostics/bootstrap-key/v1\x00"
)

// Endpoint 是由控制面解析并授权的管理地址与精确工作负载身份。
type Endpoint struct {
	ManagementURL string
	Identity      sandboxidentity.Identity
	BearerToken   string
}

// Service 持有控制面本地 CA 与客户端私钥，构造后可并发使用。
// 每次诊断重新签发短期证书，避免跨目标共享证书缓存或使用过期证书。
type Service struct {
	authority *sandboxidentity.Authority
	clientCSR []byte
	clientKey []byte
}

// New 加载或创建 rootDir 下的独立诊断 CA，私钥不离开控制面。
// 相同持久目录重启保留根与引导密钥；损坏或不安全的权限返回错误，不覆盖已有身份。
func New(rootDir string) (*Service, error) {
	if rootDir == "" {
		return nil, errors.New("diagnostic root directory is required")
	}
	authority, err := sandboxidentity.LoadOrCreateAuthority(filepath.Join(rootDir, "sandbox-diagnostics", "authority.json"), time.Now(), 5*365*24*time.Hour)
	if err != nil {
		return nil, err
	}
	csr, key, err := sandboxidentity.NewCSR()
	if err != nil {
		return nil, err
	}
	return &Service{authority: authority, clientCSR: csr, clientKey: key}, nil
}

// Provision 返回可注入指定代际 Sandbox 的公开根证书和原始 32 字节引导密钥。
// 同身份重复调用得到同一密钥，代际改变会改变密钥；不返回 CA 或客户端私钥。
func (s *Service) Provision(identity sandboxidentity.Identity) (rootPEM, bootstrapKey []byte, err error) {
	uri, err := identity.URI()
	if err != nil {
		return nil, nil, err
	}
	if identity.Kind == "control-plane" {
		return nil, nil, errors.New("cannot provision control-plane as sandbox")
	}
	if s == nil || s.authority == nil {
		return nil, nil, errors.New("diagnostic service is not initialized")
	}
	root, private := s.authority.PEM()
	mac := hmac.New(sha256.New, private)
	_, _ = mac.Write([]byte(bootstrapDomain + uri.String()))
	return root, mac.Sum(nil), nil
}

// Diagnose 验证目标绑定，经公开 CSR 引导安装短期证书，再通过 mTLS 发送 A2A 请求。
// 例如 task/task-1/3 只能诊断同一 Task 与代次；项目及会话绑定其已授权的开发环境实例。
// 工作负载身份或 IP 不匹配在发送模型配置前失败。
// ctx 取消同时适用于引导 HTTP 与诊断 HTTPS，任何阶段失败均不回退到明文诊断。
func (s *Service) Diagnose(ctx context.Context, endpoint Endpoint, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
	return s.DiagnoseWithCollector(ctx, endpoint, request, nil)
}

// DiagnoseWithCollector 在原 mTLS 方向同步收集已授权的执行产物；不会给 Sandbox 下发存储凭据。
func (s *Service) DiagnoseWithCollector(ctx context.Context, endpoint Endpoint, request sandboxdiagnostic.Request, collector sandboxdiagnostic.Collector) (sandboxdiagnostic.Report, error) {
	address, ip, err := validateEndpoint(endpoint, request.Target)
	if err != nil {
		return sandboxdiagnostic.Report{}, err
	}
	if err := s.bootstrap(ctx, address, ip, endpoint.Identity, endpoint.BearerToken); err != nil {
		return sandboxdiagnostic.Report{}, err
	}
	a2aURL := url.URL{Scheme: "https", Host: net.JoinHostPort(ip.String(), strconv.Itoa(TLSPort)), Path: A2APath}
	return s.invokeWithCollector(ctx, a2aURL.String(), endpoint.Identity, request, collector)
}

func (s *Service) invoke(ctx context.Context, endpoint string, identity sandboxidentity.Identity, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
	return s.invokeWithCollector(ctx, endpoint, identity, request, nil)
}

func (s *Service) invokeWithCollector(ctx context.Context, endpoint string, identity sandboxidentity.Identity, request sandboxdiagnostic.Request, collector sandboxdiagnostic.Collector) (sandboxdiagnostic.Report, error) {
	config, err := s.clientTLS(identity)
	if err != nil {
		return sandboxdiagnostic.Report{}, err
	}
	transport := &http.Transport{TLSClientConfig: config, TLSHandshakeTimeout: 10 * time.Second,
		DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext}
	defer transport.CloseIdleConnections()
	client := (&sandboxdiagnostic.Client{HTTP: safehttp.NewStreamingWithTransport(transport)}).WithCollector(collector)
	return client.Diagnose(ctx, endpoint, request)
}

func validateEndpoint(endpoint Endpoint, target sandboxdiagnostic.Target) (*url.URL, net.IP, error) {
	if err := endpoint.Identity.Validate(); err != nil {
		return nil, nil, err
	}
	if !targetMatchesWorkload(target, endpoint.Identity) {
		return nil, nil, errors.New("diagnostic target identity mismatch")
	}
	return managementAddress(endpoint.ManagementURL)
}

// targetMatchesWorkload 区分业务目标和证书工作负载身份：项目/会话共用个人开发环境，
// 业务 ID 由控制面授权及 Runner 目录解析核对；Task/Automation 是独占实例，ID 必须一致。
func targetMatchesWorkload(target sandboxdiagnostic.Target, identity sandboxidentity.Identity) bool {
	if target.Generation != identity.Generation {
		return false
	}
	if identity.Kind == "development" {
		return target.Kind == "development" || target.Kind == "project"
	}
	return identity.Kind != "control-plane" && target.Kind == identity.Kind && target.ID == identity.ID
}

func managementAddress(value string) (*url.URL, net.IP, error) {
	address, err := url.Parse(value)
	if err != nil || address.Scheme != "http" || address.User != nil || address.RawQuery != "" || address.ForceQuery || address.Fragment != "" {
		return nil, nil, errors.New("diagnostic management URL must use an HTTP IP address")
	}
	ip := net.ParseIP(address.Hostname())
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
		return nil, nil, errors.New("diagnostic management URL requires a unicast IP literal")
	}
	address.Path, address.RawPath = sandboxidentity.BootstrapPath, ""
	return address, ip, nil
}
