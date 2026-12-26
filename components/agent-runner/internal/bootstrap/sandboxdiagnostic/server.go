// Package sandboxdiagnostic 组装 Runner 的固定身份引导入口与独立 mTLS 诊断服务。
package sandboxdiagnostic

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sandboxsecrets"
	protocol "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

const (
	RootPEMEnv      = "FUSION_DIAGNOSTIC_ROOT_PEM"
	BootstrapKeyEnv = "FUSION_DIAGNOSTIC_BOOTSTRAP_KEY"
	IdentityEnv     = "FUSION_DIAGNOSTIC_IDENTITY_JSON"
	A2APath         = "/internal/v1/sandbox-diagnostics/a2a"
	TLSAddress      = "0.0.0.0:17690"
)

// Enabled 区分旧部署完全未配置与不完整注入；任一变量出现即要求完整配置。
func Enabled(lookup func(string) (string, bool)) (bool, error) {
	present, valid := 0, 0
	for _, name := range []string{RootPEMEnv, BootstrapKeyEnv, IdentityEnv} {
		value, exists := lookup(name)
		if exists {
			present++
			if strings.TrimSpace(value) != "" {
				valid++
			}
		}
	}
	if present == 0 {
		return false, nil
	}
	if present != 3 || valid != 3 {
		return false, errors.New("incomplete diagnostic identity injection")
	}
	return true, nil
}

// Configure 将公开 CSR 引导接入已有管理 mux，诊断请求只在专用 mTLS listener 接受。
// expected 必须来自当前进程的权威启动身份；环境 JSON 只能确认该身份，不能覆盖它。
// 返回 nil 表示旧部署未启用；不完整配置、错身份及无执行器均失败关闭。
func Configure(lookup func(string) (string, bool), expected sandboxidentity.Identity, executor protocol.Executor, authorize func(context.Context, protocol.Request) error, management *http.ServeMux) (*http.Server, error) {
	runtime, err := prepare(lookup, expected)
	if err != nil {
		return nil, err
	}
	return Attach(runtime, executor, authorize, management)
}

// Attach 将已消费启动凭据的 Runtime 挂到服务；nil 保持旧部署兼容。
func Attach(runtime *sandboxidentity.Runtime, executor protocol.Executor, authorize func(context.Context, protocol.Request) error, management *http.ServeMux) (*http.Server, error) {
	if runtime == nil {
		return nil, nil
	}
	if executor == nil || authorize == nil || management == nil {
		return nil, errors.New("diagnostic executor, authorization and management mux required")
	}
	management.Handle(sandboxidentity.BootstrapPath, runtime.Handler())
	a2a := protocol.NewHandlerWithArtifacts(executor, authorize, diagnosticArtifacts(executor))
	handler := http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if !runtime.AuthorizeDiagnostic(request) {
			http.Error(w, "verified control-plane certificate required", http.StatusForbidden)
			return
		}
		if request.URL.Path != A2APath {
			http.NotFound(w, request)
			return
		}
		a2a.ServeHTTP(w, request)
	})
	return &http.Server{Addr: TLSAddress, Handler: handler, TLSConfig: runtime.TLSConfig(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}, nil
}

func diagnosticArtifacts(executor protocol.Executor) protocol.ArtifactProvider {
	provider, ok := executor.(interface {
		DiagnosticArtifacts() protocol.ArtifactProvider
	})
	if !ok {
		return nil
	}
	return provider.DiagnosticArtifacts()
}

// PrepareEnvironment 必须在任何外部进程启动前调用，生成 CSR 证明后立即移除 bootstrap key。
// 后续 Attach 只接收已准备身份，不能再次读取或向子进程传递启动密钥。
func PrepareEnvironment(expected sandboxidentity.Identity) (*sandboxidentity.Runtime, error) {
	runtime, err := prepare(sandboxsecrets.LookupEnv, expected)
	cleanupErr := os.Unsetenv(BootstrapKeyEnv)
	sandboxsecrets.Delete(BootstrapKeyEnv)
	if err != nil {
		return nil, err
	}
	if cleanupErr != nil {
		return nil, errors.New("diagnostic bootstrap key cleanup failed")
	}
	return runtime, nil
}

func prepare(lookup func(string) (string, bool), expected sandboxidentity.Identity) (*sandboxidentity.Runtime, error) {
	enabled, err := Enabled(lookup)
	if err != nil || !enabled {
		return nil, err
	}
	return runtimeFromEnvironment(lookup, expected)
}

func runtimeFromEnvironment(lookup func(string) (string, bool), expected sandboxidentity.Identity) (*sandboxidentity.Runtime, error) {
	raw, _ := lookup(IdentityEnv)
	var identity sandboxidentity.Identity
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&identity) != nil || decoder.Decode(new(any)) != io.EOF || identity != expected {
		return nil, errors.New("diagnostic workload identity mismatch")
	}
	root, _ := lookup(RootPEMEnv)
	encoded, _ := lookup(BootstrapKeyEnv)
	key, err := hex.DecodeString(encoded)
	if err != nil {
		return nil, errors.New("invalid diagnostic bootstrap key")
	}
	runtime, err := sandboxidentity.NewRuntime(identity, []byte(root), key)
	clear(key)
	if err != nil {
		return nil, errors.New("invalid diagnostic identity configuration")
	}
	return runtime, nil
}

// Servers 仅在启用诊断时追加 TLS 服务，避免旧部署向 servergroup 传入 nil。
func Servers(diagnostic *http.Server, existing ...*http.Server) []*http.Server {
	if diagnostic != nil {
		return append(existing, diagnostic)
	}
	return existing
}
