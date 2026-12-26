// Package projectide exposes the owner's project editor without coupling its
// lifetime to an Agent turn. Runtime paths and identity always come from trusted
// resolvers; browser-supplied URLs never become proxy targets.
package projectide

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	projectideaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access/projectide"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const Prefix = "/api/v1/chat/project-ide/"
const runtimePrefix = "/internal/v1/project-ide/"

type Runtime struct {
	BaseURL     string
	Generation  uint64
	BearerToken string
}
type Config struct {
	ResolveRuntime       func(context.Context, iam.Principal) (Runtime, error)
	Authorize            func(context.Context, iam.Principal, string, string) error
	ConsoleOrigin        string
	ResolveConsoleOrigin func(context.Context) (string, error)
	RevalidateRequest    func(context.Context, *http.Request) (iam.Principal, bool)
	Transport            http.RoundTripper
}
type Service struct {
	config             Config
	consoleOrigin      *url.URL
	client             *http.Client
	registry           *projectideaccess.Registry
	revalidateInterval time.Duration
}
type scope struct{ workspace, conversation string }

func New(config Config) (*Service, error) {
	if config.ResolveRuntime == nil || config.Authorize == nil {
		return nil, errors.New("project IDE requires runtime and conversation authorization")
	}
	if config.RevalidateRequest == nil {
		return nil, errors.New("embedded preview requires session revalidation")
	}
	if config.Transport == nil {
		config.Transport = http.DefaultTransport
	}
	client := safehttp.NewWithHeaderTimeout(40*time.Second, 30*time.Second, true)
	client.Transport = config.Transport
	s := &Service{config: config, client: client, registry: projectideaccess.NewRegistry(), revalidateInterval: 30 * time.Second}
	if config.ConsoleOrigin != "" {
		origin, err := parseOrigin(config.ConsoleOrigin)
		if err != nil {
			return nil, err
		}
		s.consoleOrigin = origin
	}
	return s, nil
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := iam.PrincipalFromContext(r.Context())
	sc, suffix, valid := parseScope(r.URL.Path)
	if !ok || !valid || p.SubjectID == "" || !p.CanAccessWorkspace(sc.workspace) {
		fail(w, r, 403, "forbidden", "无权访问项目工作区")
		return
	}
	if !sameOrigin(r) {
		fail(w, r, 403, "forbidden", "请求来源不匹配")
		return
	}
	if err := s.config.Authorize(r.Context(), p, sc.workspace, sc.conversation); err != nil {
		fail(w, r, 403, "forbidden", "会话不可用或无权访问")
		return
	}
	runtime, err := s.config.ResolveRuntime(r.Context(), p)
	target, valid := runtimeURL(runtime)
	if err != nil || !valid {
		fail(w, r, 503, "unavailable", "个人开发环境未就绪")
		return
	}
	if suffix == "previews" || strings.HasPrefix(suffix, "previews/") {
		s.embeddedPreviewAPI(w, r, p, sc, runtime, suffix)
		return
	}
	if strings.HasPrefix(suffix, "editor/") {
		s.proxy(w, r, p, sc, runtime, target, suffix)
		return
	}
	methods := map[string]string{"status": http.MethodGet, "open": http.MethodPost, "commands": http.MethodPost, "events": http.MethodGet}
	method, known := methods[suffix]
	if !known {
		http.NotFound(w, r)
		return
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		fail(w, r, 405, "method_not_allowed", "请求方法不支持")
		return
	}
	var body []byte
	if r.Method == http.MethodPost {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			fail(w, r, 415, "invalid", "需要 JSON 请求")
			return
		}
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<10))
		if err != nil || !json.Valid(body) {
			fail(w, r, 400, "invalid", "请求内容无效或过大")
			return
		}
	}
	target.Path = internalPath(sc) + suffix
	target.RawQuery = r.URL.RawQuery
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		fail(w, r, 400, "invalid", "请求无效")
		return
	}
	setRuntimeHeaders(req, p, runtime, sc, r.Host)
	req.Header.Set("Content-Type", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		fail(w, r, 502, "unavailable", "IDE 服务暂时不可用")
		return
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		code, info := "unavailable", "IDE 服务暂时不可用"
		if res.StatusCode == 404 {
			code, info = "runtime_upgrade_required", "当前个人环境尚未安装项目 IDE，请升级运行时"
		}
		if res.StatusCode == 400 {
			code, info = "invalid", "文件位置或命令无效"
		}
		if res.StatusCode == 403 {
			code, info = "forbidden", "无权访问此 IDE 会话"
		}
		if res.StatusCode == 409 {
			code, info = "not_ready", "IDE 尚未连接，请等待编辑器就绪后重试"
		}
		fail(w, r, res.StatusCode, code, info)
		return
	}
	var data map[string]any
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&data) != nil {
		fail(w, r, 502, "invalid_response", "IDE 服务响应无效")
		return
	}
	if suffix == "status" {
		s.previewStatus(data)
	}
	response.OK(w, r, data)
}

func (s *Service) proxy(w http.ResponseWriter, r *http.Request, p iam.Principal, sc scope, runtime Runtime, target *url.URL, suffix string) {
	proxy := &httputil.ReverseProxy{Transport: s.config.Transport, Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(target)
		pr.Out.URL.Path = internalPath(sc) + suffix
		pr.Out.URL.RawPath = ""
		pr.Out.Host = r.Host
		for key := range pr.Out.Header {
			lower := strings.ToLower(key)
			if lower == "authorization" || lower == "cookie" || lower == "forwarded" || strings.HasPrefix(lower, "x-forwarded-") || strings.HasPrefix(lower, "x-fusion-") {
				pr.Out.Header.Del(key)
			}
		}
		setRuntimeHeaders(pr.Out, p, runtime, sc, r.Host)
	}, ErrorHandler: func(w http.ResponseWriter, r *http.Request, _ error) {
		fail(w, r, 502, "unavailable", "开发服务暂时不可用")
	}}
	proxy.ServeHTTP(w, r)
}

func setRuntimeHeaders(r *http.Request, p iam.Principal, rt Runtime, sc scope, host string) {
	r.Header.Set("X-Forwarded-User", p.SubjectID)
	r.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(rt.Generation, 10))
	r.Header.Set("X-Fusion-Public-Prefix", publicPath(sc))
	r.Header.Set("X-Fusion-Public-Host", host)
	if rt.BearerToken != "" {
		r.Header.Set("Authorization", "Bearer "+rt.BearerToken)
	}
}
func publicPath(sc scope) string {
	return Prefix + "workspaces/" + url.PathEscape(sc.workspace) + "/conversations/" + url.PathEscape(sc.conversation) + "/"
}
func internalPath(sc scope) string {
	return runtimePrefix + "workspaces/" + url.PathEscape(sc.workspace) + "/conversations/" + url.PathEscape(sc.conversation) + "/"
}
func parseScope(path string) (scope, string, bool) {
	if !strings.HasPrefix(path, Prefix) {
		return scope{}, "", false
	}
	parts := strings.SplitN(strings.TrimPrefix(path, Prefix), "/", 5)
	if len(parts) != 5 || parts[0] != "workspaces" || parts[2] != "conversations" || !validID(parts[1]) || !validID(parts[3]) {
		return scope{}, "", false
	}
	return scope{parts[1], parts[3]}, parts[4], true
}
func validID(v string) bool {
	if v == "" || len(v) > 160 {
		return false
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
func runtimeURL(rt Runtime) (*url.URL, bool) {
	u, err := url.Parse(rt.BaseURL)
	return u, err == nil && u != nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil && (u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == "" && rt.Generation > 0
}
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return r.Header.Get("Sec-Fetch-Site") != "cross-site"
	}
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host == r.Host && u.User == nil
}
func fail(w http.ResponseWriter, r *http.Request, status int, code, info string) {
	response.Failure(w, r, response.Fault{Status: status, Code: code, Info: info})
}
