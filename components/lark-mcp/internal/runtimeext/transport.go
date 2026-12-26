package runtimeext

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/larksuite/cli/extension/transport"
)

type ManagedTransportProvider struct {
	Proxy *LoopbackProxy
}

func (p *ManagedTransportProvider) Name() string {
	return "fusion-managed-proxy"
}

func (p *ManagedTransportProvider) SupportsRequestClass(class transport.RequestClass) bool {
	return class == transport.RequestClassPlatform
}

func (p *ManagedTransportProvider) ResolveInterceptor(context.Context) transport.Interceptor {
	proxy := p.Proxy
	if proxy == nil {
		proxy = activeProxy.Load()
	}
	return &managedInterceptor{proxy: proxy}
}

type managedInterceptor struct {
	proxy *LoopbackProxy
}

func (i *managedInterceptor) PreRoundTrip(*http.Request) func(*http.Response, error) {
	return nil
}

func (i *managedInterceptor) PreRoundTripE(req *http.Request) (func(*http.Response, error), error) {
	if i.proxy == nil || i.proxy.Addr() == "" {
		return nil, errors.New("managed transport proxy is unavailable")
	}
	callCtx, ok := CallContextFromContext(req.Context())
	if !ok || strings.TrimSpace(callCtx.RequestNonce) == "" {
		return nil, errors.New("managed user connection is required")
	}
	if err := validateOpenAPITarget(req.URL, req.Method); err != nil {
		return nil, err
	}
	expectedAuth := "Bearer " + managedUATSentinel
	if callCtx.IsBotIdentity() {
		expectedAuth = "Bearer " + managedTATSentinel
	}
	if req.Header.Get("Authorization") != expectedAuth {
		return nil, errors.New("managed credential is required")
	}
	req.URL.Scheme = "http"
	req.URL.Host = i.proxy.Addr()
	req.Host = i.proxy.Addr()
	req.Header.Del("Authorization")
	req.Header.Del("DPoP")
	req.Header.Del("X-Lark-MCP-UAT")
	req.Header.Del("X-Lark-MCP-TAT")
	req.Header.Set(proxyNonceHeader, callCtx.RequestNonce)
	return nil, nil
}

func validateOpenAPITarget(u *url.URL, method string) error {
	if u == nil || u.Scheme != "https" || !allowedPlatformHost(u.Host) || !strings.HasPrefix(u.Path, "/open-apis/") || path.Clean(u.Path) != u.Path {
		return errors.New("only official OpenAPI endpoints are available")
	}
	if !allowedOpenAPI(method, u.Path) {
		return errors.New("credential endpoints are not available through Fusion")
	}
	return nil
}

func allowedPlatformHost(host string) bool {
	return host == "open.feishu.cn" || host == "open.larksuite.com"
}

func allowedOpenAPI(method, rawPath string) bool {
	lower := strings.ToLower(rawPath)
	if lower == "/open-apis/authen/v1/user_info" && method == http.MethodGet {
		return true
	}
	for _, prefix := range []string{"/open-apis/auth/", "/open-apis/authen/", "/open-apis/oauth/", "/open-apis/oauth2/"} {
		if strings.HasPrefix(lower, prefix) {
			return false
		}
	}
	return !strings.Contains(lower, "tenant_access_token") && !strings.Contains(lower, "refresh_access_token")
}
