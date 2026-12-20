package sandboxidentity

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
)

// BootstrapPath 提供公开 CSR 及其密钥证明，并接受由固定信任根签发的证书。
const BootstrapPath = "/internal/v1/sandbox-diagnostics/identity"

const maxBootstrapBodyBytes = 128 << 10

// Runtime 持有单个工作负载实例的固定私钥、CSR 和当前不可变 TLS 配置。
// 私钥不通过 HTTP 暴露；安装只更新原子快照，失败保留当前快照。
// Runtime 不复制已安装配置，调用方不得修改 GetConfigForClient 返回的配置。
type Runtime struct {
	identity Identity
	csrPEM   []byte
	keyPEM   []byte
	rootPEM  []byte
	proof    string
	current  atomic.Pointer[tls.Config]
}

// NewRuntime 为服务端工作负载生成本地 Ed25519 私钥、固定 CSR 及其 HMAC 证明。
// rootPEM 和至少 32 字节的 bootstrapKey 须经可信创建流程注入，不能从 bootstrap HTTP 获取。
// 仅保留公开证明，不保存 bootstrapKey；例如 task/job-1/2 合法，control-plane 或无效根返回错误。
func NewRuntime(identity Identity, rootPEM, bootstrapKey []byte) (*Runtime, error) {
	if err := identity.Validate(); err != nil {
		return nil, err
	}
	if identity.Kind == "control-plane" {
		return nil, errors.New("runtime requires a server workload identity")
	}
	if _, err := parseRoot(rootPEM); err != nil {
		return nil, err
	}
	csr, key, err := NewCSR()
	if err != nil {
		return nil, err
	}
	proof, err := CSRProof(bootstrapKey, identity, csr)
	if err != nil {
		return nil, err
	}
	return &Runtime{identity: identity, csrPEM: csr, keyPEM: key, rootPEM: append([]byte(nil), rootPEM...), proof: proof}, nil
}

// Handler 返回仅接受 BootstrapPath 上 GET/PUT 的公开 bootstrap 入口。
// GET → {"csrPEM":"...","proof":"..."}；签发方须先按预期身份验证 CSRProof。
// PUT {"certificatePEM":"..."} → 固定根验证并安装后返回 204，不能通过 HTTP 替换根。
// 证书必须匹配本地私钥、完整身份、当前有效期、ServerAuth 和有效 IP SAN；
// 无效请求返回 400，失败不影响已安装证书；续签不能缩短当前证书的截止时间。JSON 上限为 128 KiB。
func (r *Runtime) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path != BootstrapPath {
			http.NotFound(w, request)
			return
		}
		switch request.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			if err := json.NewEncoder(w).Encode(struct {
				CSRPEM string `json:"csrPEM"`
				Proof  string `json:"proof"`
			}{CSRPEM: string(r.csrPEM), Proof: r.proof}); err != nil {
				return // 连接写入失败时不能再向同一连接报告错误。
			}
		case http.MethodPut:
			r.installRequest(w, request)
		default:
			w.Header().Set("Allow", "GET, PUT")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
}

// TLSConfig 返回按每次握手读取当前快照的 TLS 1.3 入口配置。
// 未安装证书 → 握手失败；成功 PUT 后的新握手使用新快照，既有连接由调用方管理。
// 返回值可用于专用 TLS listener，调用方不得覆盖 GetConfigForClient 绕开安装状态。
func (r *Runtime) TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			current := r.current.Load()
			if current == nil {
				return nil, errors.New("workload certificate is not installed")
			}
			return current, nil
		},
	}
}

// AuthorizeDiagnostic 要求请求来自已验证客户端证书链的 control-plane 身份。
// HTTP、未验证 TLS、其他工作负载或不规范 URI → false；通过后调用方仍需执行业务授权。
func (r *Runtime) AuthorizeDiagnostic(request *http.Request) bool {
	if request == nil || request.TLS == nil {
		return false
	}
	identity, err := verifiedIdentity(*request.TLS)
	return err == nil && identity.Kind == "control-plane"
}

func (r *Runtime) installRequest(w http.ResponseWriter, request *http.Request) {
	var payload struct {
		CertificatePEM string `json:"certificatePEM"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, request.Body, maxBootstrapBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		http.Error(w, "invalid certificate installation JSON", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		http.Error(w, "expected one certificate installation object", http.StatusBadRequest)
		return
	}
	if err := r.install([]byte(payload.CertificatePEM)); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (r *Runtime) install(certificatePEM []byte) error {
	config, err := ServerTLS(r.rootPEM, certificatePEM, r.keyPEM)
	if err != nil {
		return err
	}
	leaf := config.Certificates[0].Leaf
	identity, err := CertificateIdentity(leaf)
	if err != nil {
		return err
	}
	if identity != r.identity {
		return errors.New("installed certificate workload identity does not match runtime")
	}
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots: config.ClientCAs, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		return fmt.Errorf("verify installed certificate: %w", err)
	}
	if _, err := certificateIPs(identity.Kind, leaf.IPAddresses); err != nil {
		return err
	}
	return r.publishConfig(config)
}

// publishConfig 用 CAS 保护续签单调性，避免旧 HTTP 响应或证书重放覆盖更长有效期的证书。
func (r *Runtime) publishConfig(config *tls.Config) error {
	for {
		previous := r.current.Load()
		if previous != nil && config.Certificates[0].Leaf.NotAfter.Before(previous.Certificates[0].Leaf.NotAfter) {
			return errors.New("certificate renewal cannot reduce the installed validity period")
		}
		if r.current.CompareAndSwap(previous, config) {
			return nil
		}
	}
}
