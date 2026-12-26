// Package browserpreview 将本人环境的独立浏览器控制与固定画面入口暴露给 Console。
package browserpreview

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const Prefix = "/api/v1/browser-preview/"
const runtimePrefix = runnerv1.BrowserPreviewPrefix + "/"

type Runtime struct {
	BaseURL     string
	Generation  uint64
	BearerToken string
}
type Config struct {
	ResolveRuntime       func(context.Context, iam.Principal, string) (Runtime, error)
	AuthorizeFile        func(context.Context, iam.Principal, string, string) error
	RevalidateRequest    func(context.Context, *http.Request) (iam.Principal, bool)
	ResolveConsoleOrigin func(context.Context) (string, error)
	Transport            http.RoundTripper
}
type Service struct {
	config             Config
	client             *http.Client
	revalidateInterval time.Duration
	views              viewRegistry
}
type Status struct {
	runnerv1.BrowserPreviewStatus
	Generation uint64 `json:"generation"`
	ViewURL    string `json:"viewUrl,omitempty"`
}

func New(c Config) (*Service, error) {
	if c.ResolveRuntime == nil || c.AuthorizeFile == nil || c.RevalidateRequest == nil {
		return nil, errors.New("browser preview requires runtime, file authorization and session revalidation")
	}
	if c.Transport == nil {
		c.Transport = http.DefaultTransport
	}
	client := safehttp.NewWithHeaderTimeout(40*time.Second, 30*time.Second, true)
	client.Transport = c.Transport
	return &Service{config: c, client: client, revalidateInterval: 15 * time.Second}, nil
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := iam.PrincipalFromContext(r.Context())
	if !ok || p.SubjectID == "" {
		fail(w, r, 401, "unauthorized", "请先登录")
		return
	}
	id, suffix, ok := route(r.URL, Prefix)
	if !ok {
		fail(w, r, 400, "invalid", "浏览器预览路径无效")
		return
	}
	ws := strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
	if !s.sameOrigin(r, r.Method != http.MethodGet || ws) {
		fail(w, r, 403, "forbidden", "请求来源不匹配")
		return
	}
	rt, err := s.config.ResolveRuntime(r.Context(), p, id)
	target, valid := runtimeURL(rt)
	if err != nil || !valid {
		fail(w, r, 409, "not_ready", "个人环境未就绪或无权访问")
		return
	}
	s.dispatch(w, r, p, id, rt, target, suffix)
}
func (s *Service) dispatch(w http.ResponseWriter, r *http.Request, p iam.Principal, id string, rt Runtime, target *url.URL, suffix string) {
	switch {
	case suffix == "status" && r.Method == http.MethodGet:
		s.status(w, r, p, id, rt, target)
	case suffix == "control" && r.Method == http.MethodPost:
		s.control(w, r, p, id, rt, target)
	case strings.HasPrefix(suffix, "view/") && r.Method == http.MethodGet:
		s.view(w, r, p, id, rt, target, suffix)
	default:
		fail(w, r, 405, "method_not_allowed", "请求方法不支持")
	}
}

func route(u *url.URL, prefix string) (string, string, bool) {
	if u.RawPath != "" || !strings.HasPrefix(u.Path, prefix) || strings.ContainsAny(u.Path, "\\\x00") {
		return "", "", false
	}
	parts := strings.SplitN(strings.TrimPrefix(u.Path, prefix), "/", 2)
	if len(parts) != 2 || !validID(parts[0]) {
		return "", "", false
	}
	for v := range strings.SplitSeq(parts[1], "/") {
		if v == "." || v == ".." {
			return "", "", false
		}
	}
	return parts[0], parts[1], true
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9_-]{1,160}$`)

func validID(v string) bool { return identifier.MatchString(v) }
func runtimeURL(rt Runtime) (*url.URL, bool) {
	u, err := url.Parse(rt.BaseURL)
	if err != nil || rt.Generation == 0 || !validRuntimeLocation(u) {
		return nil, false
	}
	return u, true
}
func validRuntimeLocation(u *url.URL) bool {
	if u == nil || u.User != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && (u.Path == "" || u.Path == "/")
}
func (s *Service) sameOrigin(r *http.Request, required bool) bool {
	raw := r.Header.Get("Origin")
	if raw == "" {
		return !required && r.Header.Get("Sec-Fetch-Site") != "cross-site"
	}
	origin, valid := parseOrigin(raw)
	if !valid {
		return false
	}
	base := &url.URL{Scheme: "http", Host: r.Host}
	if r.TLS != nil {
		base.Scheme = "https"
	}
	if s.config.ResolveConsoleOrigin != nil {
		configured, err := s.config.ResolveConsoleOrigin(r.Context())
		if err != nil {
			return false
		}
		if configured != "" {
			base, valid = parseOrigin(configured)
			if !valid {
				return false
			}
		}
	}
	return origin.Scheme == base.Scheme && strings.EqualFold(origin.Host, base.Host)
}
func parseOrigin(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, false
	}
	if u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Host == "" {
		return nil, false
	}
	return u, u.Scheme == "http" || u.Scheme == "https"
}
func fail(w http.ResponseWriter, r *http.Request, status int, code, info string) {
	response.Failure(w, r, response.Fault{Status: status, Code: code, Info: info})
}
