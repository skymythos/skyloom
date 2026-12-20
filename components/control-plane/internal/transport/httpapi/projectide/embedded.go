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
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	access "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access/projectide"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

const (
	EmbeddedPrefix      = "/__fusion_preview/"
	PreviewModeEmbedded = "embedded-trusted"
)

func embeddedBase(sc scope, port int) string {
	return EmbeddedPrefix + "workspaces/" + sc.workspace + "/conversations/" + sc.conversation + "/ports/" + strconv.Itoa(port) + "/"
}
func supportsPreview(data map[string]any) bool {
	capabilities, _ := data["capabilities"].([]any)
	for _, c := range capabilities {
		if c == runnerv1.ProjectPreviewPathV1 {
			return true
		}
	}
	return false
}
func (s *Service) previewStatus(data map[string]any) {
	available := supportsPreview(data)
	reason := ""
	if !available {
		reason = "runtime_upgrade_required"
	}
	data["previewMode"], data["previewAvailable"], data["previewUnavailableReason"] = PreviewModeEmbedded, available, reason
}
func (s *Service) embeddedOrigin(r *http.Request, required bool) bool {
	origin := s.requestOrigin(r)
	if origin == nil {
		return false
	}
	raw := r.Header.Get("Origin")
	if raw == "" {
		return !required && r.Header.Get("Sec-Fetch-Site") != "cross-site"
	}
	u, err := parseOrigin(raw)
	return err == nil && origin != nil && u.Scheme == origin.Scheme && strings.EqualFold(u.Host, origin.Host)
}

// requestOrigin 仅在未固定公网入口时使用本次请求的同源身份，IP 安装无需另配预览地址。
func (s *Service) requestOrigin(r *http.Request) *url.URL {
	if s.config.ResolveConsoleOrigin != nil {
		raw, err := s.config.ResolveConsoleOrigin(r.Context())
		if err != nil {
			return nil
		}
		origin, err := parseOrigin(raw)
		if err != nil {
			return nil
		}
		return origin
	}
	if s.consoleOrigin != nil {
		return s.consoleOrigin
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if origin, err := parseOrigin(r.Header.Get("Origin")); err == nil && strings.EqualFold(origin.Host, r.Host) {
		scheme = origin.Scheme
	}
	return &url.URL{Scheme: scheme, Host: r.Host}
}
func (s *Service) embeddedPreviewAPI(w http.ResponseWriter, r *http.Request, p iam.Principal, sc scope, rt Runtime, suffix string) {
	if r.Method != http.MethodGet && !s.embeddedOrigin(r, true) {
		fail(w, r, 403, "forbidden", "请求来源不匹配")
		return
	}
	if suffix == "previews" && r.Method == http.MethodGet {
		type embeddedPreviewsResponse struct {
			Previews []access.View `json:"previews"`
		}
		response.OK(w, r, embeddedPreviewsResponse{Previews: s.registry.List(p.SubjectID, accessScope(sc), rt.Generation)})
		return
	}
	if strings.HasPrefix(suffix, "previews/") && strings.HasSuffix(suffix, "/revoke") && r.Method == http.MethodPost {
		id := strings.TrimSuffix(strings.TrimPrefix(suffix, "previews/"), "/revoke")
		if !s.registry.Revoke(p.SubjectID, accessScope(sc), id) {
			fail(w, r, 404, "not_found", "预览不存在")
			return
		}
		response.OK(w, r, map[string]bool{"revoked": true})
		return
	}
	if suffix != "previews" || r.Method != http.MethodPost {
		fail(w, r, 405, "method_not_allowed", "请求方法不支持")
		return
	}
	var input runnerv1.ProjectPreviewRegistration
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || decoder.Decode(&input) != nil || !access.AllowedPort(input.Port) || input.BasePath != "" || decoder.Decode(new(any)) != io.EOF {
		fail(w, r, 400, "invalid", "预览登记参数无效")
		return
	}
	if input.PathMode == "" {
		input.PathMode = runnerv1.ProjectPreviewStripBase
	}
	if input.PathMode != runnerv1.ProjectPreviewStripBase && input.PathMode != runnerv1.ProjectPreviewPreserveBase {
		fail(w, r, 400, "invalid", "预览路径模式无效")
		return
	}
	capable, err := s.previewCapability(r.Context(), p, sc, rt)
	if err != nil {
		fail(w, r, 502, "unavailable", "无法检查开发环境预览能力")
		return
	}
	if !capable {
		fail(w, r, 409, "runtime_upgrade_required", "当前个人环境不支持路径预览，请升级运行时")
		return
	}
	input.BasePath = embeddedBase(sc, input.Port)
	view, err := s.registry.IssueEmbedded(p.SubjectID, accessScope(sc), rt.Generation, input.Port, input.BasePath, input.PathMode, func() error { return s.registerEmbedded(r.Context(), p, sc, rt, input) })
	if err != nil {
		status, code, info := 502, "unavailable", "无法登记预览端口"
		if errors.Is(err, access.ErrBaseConflict) {
			status, code, info = 409, "preview_base_conflict", "另一会话已绑定此端口的不同路径，请使用其他端口"
		}
		if errors.Is(err, access.ErrRevoked) {
			status, code, info = 409, "preview_revoked", "登记期间预览已关闭，请重新打开"
		}
		if errors.Is(err, access.ErrCapacity) {
			status, code, info = 429, "capacity", "预览数量已达上限"
		}
		fail(w, r, status, code, info)
		return
	}
	response.OK(w, r, view)
}
func (s *Service) previewCapability(ctx context.Context, p iam.Principal, sc scope, rt Runtime) (bool, error) {
	target, _ := runtimeURL(rt)
	target.Path = internalPath(sc) + "status"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return false, err
	}
	setRuntimeHeaders(req, p, rt, sc, "")
	res, err := s.client.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	if res.StatusCode == 404 {
		return false, nil
	}
	if res.StatusCode != 200 {
		return false, errors.New("runtime status failed")
	}
	var data struct {
		Capabilities []string `json:"capabilities"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&data); err != nil {
		return false, err
	}
	return slices.Contains(data.Capabilities, runnerv1.ProjectPreviewPathV1), nil
}
func (s *Service) registerEmbedded(ctx context.Context, p iam.Principal, sc scope, rt Runtime, input runnerv1.ProjectPreviewRegistration) error {
	target, _ := runtimeURL(rt)
	target.Path = internalPath(sc) + "previews"
	body, err := json.Marshal(input)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	setRuntimeHeaders(req, p, rt, sc, "")
	req.Header.Set("Content-Type", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return errors.New("preview registration rejected")
	}
	return nil
}

type previewPath struct {
	scope
	port      int
	fileScope string
	suffix    string
	rawSuffix string
	base      string
}

// parsePreviewPath 使用转义路径固定会话及资源根，资源路径仅解码一次。
func parsePreviewPath(u *url.URL) (previewPath, bool) {
	raw := u.EscapedPath()
	if !strings.HasPrefix(raw, EmbeddedPrefix) {
		return previewPath{}, false
	}
	parts := strings.SplitN(strings.TrimPrefix(raw, EmbeddedPrefix), "/", 7)
	if len(parts) != 7 || parts[0] != "workspaces" || parts[2] != "conversations" || !validID(parts[1]) || !validID(parts[3]) {
		return previewPath{}, false
	}
	route := previewPath{scope: scope{parts[1], parts[3]}, rawSuffix: parts[6]}
	port, fileScope, valid := previewRouteTarget(parts[4], parts[5])
	if !valid {
		return previewPath{}, false
	}
	route.port, route.fileScope = port, fileScope
	decoded, valid := previewResourcePath(parts[6])
	route.suffix = decoded
	route.base = EmbeddedPrefix + strings.Join(parts[:6], "/") + "/"
	return route, valid
}

func previewRouteTarget(kind, value string) (int, string, bool) {
	if kind == "files" {
		return 0, value, validPreviewFileScope(value)
	}
	if kind != "ports" {
		return 0, "", false
	}
	port, err := strconv.Atoi(value)
	return port, "", err == nil && strconv.Itoa(port) == value && access.AllowedPort(port)
}

func validPreviewFileScope(value string) bool {
	return value == "project" || value == "repositories" || value == "inputs" || value == "artifacts"
}

func previewResourcePath(raw string) (string, bool) {
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
		return "", false
	}
	decoded, err := url.PathUnescape(raw)
	if err != nil || strings.ContainsAny(decoded, "\\\x00\r\n") {
		return "", false
	}
	lower = strings.ToLower(decoded)
	for _, escape := range []string{"%2e", "%2f", "%5c", "%25", "%00", "%0a", "%0d"} {
		if strings.Contains(lower, escape) {
			return "", false
		}
	}
	for _, segment := range strings.Split(decoded, "/") {
		if segment == "." || segment == ".." {
			return "", false
		}
	}
	return decoded, true
}

func parseEmbedded(u *url.URL) (scope, int, string, string, bool) {
	route, valid := parsePreviewPath(u)
	return route.scope, route.port, route.suffix, route.rawSuffix, valid
}

// EmbeddedHandler 必须由浏览器会话中间件包裹，并在 SPA fallback 之前挂载。
func (s *Service) EmbeddedHandler() http.Handler {
	return http.HandlerFunc(s.serveEmbedded)
}

func (s *Service) previewRequest(w http.ResponseWriter, r *http.Request) (iam.Principal, previewPath, bool) {
	p, ok := iam.PrincipalFromContext(r.Context())
	if !ok || p.SubjectID == "" {
		fail(w, r, 401, "unauthorized", "请先登录")
		return p, previewPath{}, false
	}
	route, ok := parsePreviewPath(r.URL)
	if !ok {
		fail(w, r, 400, "invalid_preview_path", "预览路径无效")
		return p, route, false
	}
	ws := strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
	if !s.embeddedOrigin(r, ws) || !p.CanAccessWorkspace(route.workspace) || s.config.Authorize(r.Context(), p, route.workspace, route.conversation) != nil {
		fail(w, r, 403, "forbidden", "预览权限或来源无效")
		return p, route, false
	}
	if !previewResourceMethodAllowed(route, r.Method) {
		fail(w, r, 405, "method_not_allowed", "文件预览只支持读取")
		return p, route, false
	}
	if previewServiceWorker(r) {
		fail(w, r, 403, "service_worker_unsupported", "预览不支持 Service Worker")
		return p, route, false
	}
	return p, route, true
}

func previewResourceMethodAllowed(route previewPath, method string) bool {
	return route.fileScope == "" || method == http.MethodGet || method == http.MethodHead
}

func previewServiceWorker(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Service-Worker"), "script") || r.Header.Get("Sec-Fetch-Dest") == "serviceworker"
}

func (s *Service) serveEmbedded(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, route, ok := s.previewRequest(w, r)
	if !ok {
		return
	}
	rt, err := s.config.ResolveRuntime(r.Context(), p)
	target, valid := runtimeURL(rt)
	if err != nil || !valid {
		fail(w, r, 502, "unavailable", "个人开发环境未就绪")
		return
	}
	grant, err := s.previewGrant(p, rt, route)
	if err != nil {
		status, code := 404, "preview_not_found"
		if errors.Is(err, access.ErrExpired) {
			status, code = 410, "preview_expired"
		}
		if errors.Is(err, access.ErrGeneration) {
			status, code = 409, "runtime_changed"
		}
		fail(w, r, status, code, "预览授权不存在、已过期或运行环境已变化")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if grant.Context != nil {
		stop := context.AfterFunc(grant.Context, cancel)
		defer stop()
	}
	go s.monitorEmbedded(ctx, cancel, r.Clone(context.WithoutCancel(r.Context())), p, route.scope, rt, grant)
	s.proxyEmbedded(w, r.WithContext(ctx), p, route.scope, rt, target, grant, route)
}

func (s *Service) previewGrant(p iam.Principal, rt Runtime, route previewPath) (access.Grant, error) {
	if route.fileScope != "" {
		return access.Grant{View: access.View{BasePath: route.base, PathMode: runnerv1.ProjectPreviewStripBase}, Owner: p.SubjectID, Scope: accessScope(route.scope), Generation: rt.Generation}, nil
	}
	return s.registry.LookupEmbedded(p.SubjectID, accessScope(route.scope), route.port, rt.Generation)
}
func (s *Service) monitorEmbedded(ctx context.Context, cancel context.CancelFunc, request *http.Request, p iam.Principal, sc scope, rt Runtime, grant access.Grant) {
	ticker := time.NewTicker(s.revalidateInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fresh, ok := s.config.RevalidateRequest(ctx, request)
			if !ok || fresh.SubjectID != p.SubjectID || !fresh.CanAccessWorkspace(sc.workspace) || s.config.Authorize(ctx, fresh, sc.workspace, sc.conversation) != nil {
				cancel()
				return
			}
			current, err := s.config.ResolveRuntime(ctx, fresh)
			if err != nil || current.Generation != rt.Generation || current.BaseURL != rt.BaseURL {
				cancel()
				return
			}
			if grant.Port != 0 {
				active, err := s.registry.LookupEmbedded(p.SubjectID, accessScope(sc), grant.Port, rt.Generation)
				if err != nil || active.ID != grant.ID {
					cancel()
					return
				}
			}
		}
	}
}
func (s *Service) proxyEmbedded(w http.ResponseWriter, r *http.Request, p iam.Principal, sc scope, rt Runtime, target *url.URL, grant access.Grant, route previewPath) {
	proxy := httputil.ReverseProxy{Transport: s.config.Transport, Rewrite: func(pr *httputil.ProxyRequest) {
		rewritePreviewRequest(pr, target, route)
		setRuntimeHeaders(pr.Out, p, rt, sc, r.Host)
	}, ModifyResponse: func(res *http.Response) error {
		return s.modifyPreviewResponse(r, res, grant)
	}, ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
		code, info := "unavailable", "开发服务暂时不可用"
		if errors.Is(err, errPreviewRedirect) {
			code, info = "preview_path_incompatible", "项目重定向逃离预览路径，请适配项目 base"
		}
		if errors.Is(err, errPreviewDocument) {
			code, info = "preview_document_incompatible", "预览文档过大或编码不受支持"
		}
		fail(w, r, 502, code, info)
	}}
	proxy.ServeHTTP(w, r)
}

func rewritePreviewRequest(pr *httputil.ProxyRequest, target *url.URL, route previewPath) {
	pr.SetURL(target)
	prefix := internalPath(route.scope) + "preview/" + strconv.Itoa(route.port) + "/"
	if route.fileScope != "" {
		prefix = internalPath(route.scope) + "files/" + route.fileScope + "/"
	}
	pr.Out.URL.Path, pr.Out.URL.RawPath = prefix+route.suffix, prefix+route.rawSuffix
	pr.Out.URL.RawQuery, pr.Out.Host = pr.In.URL.RawQuery, pr.In.Host
	for key := range pr.Out.Header {
		lower := strings.ToLower(key)
		if lower == "authorization" || lower == "cookie" || lower == "forwarded" || lower == "origin" || lower == "referer" || strings.HasPrefix(lower, "x-forwarded-") || strings.HasPrefix(lower, "x-fusion-") {
			pr.Out.Header.Del(key)
		}
	}
	pr.Out.Header.Set("Accept-Encoding", "identity")
	pr.Out.Header.Del("If-None-Match")
	pr.Out.Header.Del("If-Modified-Since")
}

func (s *Service) modifyPreviewResponse(r *http.Request, res *http.Response, grant access.Grant) error {
	res.Header.Del("Set-Cookie")
	res.Header.Del("Service-Worker-Allowed")
	res.Header.Set("Cache-Control", "no-store")
	res.Header.Set("Referrer-Policy", "no-referrer")
	res.Header.Set("X-Content-Type-Options", "nosniff")
	if location := res.Header.Get("Location"); location != "" {
		mapped, err := s.embeddedLocation(r, grant, location)
		if err != nil {
			return err
		}
		res.Header.Set("Location", mapped)
	}
	if grant.PathMode == runnerv1.ProjectPreviewStripBase {
		origin := s.requestOrigin(r)
		if origin == nil {
			return errPreviewRedirect
		}
		return newPreviewContent(r, grant.BasePath, origin, grant.Port).rewriteResponse(res)
	}
	return nil
}

var errPreviewRedirect = errors.New("preview redirect escapes base")

func (s *Service) embeddedLocation(r *http.Request, grant access.Grant, location string) (string, error) {
	destination, err := url.Parse(location)
	if err != nil || destination.User != nil {
		return "", errPreviewRedirect
	}
	origin := s.requestOrigin(r)
	if origin == nil {
		return "", errPreviewRedirect
	}
	if grant.PathMode == runnerv1.ProjectPreviewStripBase {
		content := newPreviewContent(r, grant.BasePath, origin, grant.Port)
		if !content.local(destination) {
			return "", errPreviewRedirect
		}
		mapped, err := url.Parse(content.address(location))
		if err != nil || !strings.HasPrefix(mapped.Path, grant.BasePath) {
			return "", errPreviewRedirect
		}
		if _, valid := parsePreviewPath(mapped); !valid {
			return "", errPreviewRedirect
		}
		return mapped.RequestURI() + fragment(mapped), nil
	}
	if destination.IsAbs() || destination.Host != "" {
		if destination.Scheme != origin.Scheme || !strings.EqualFold(destination.Host, origin.Host) {
			return "", errPreviewRedirect
		}
	}
	base := *r.URL
	base.Scheme = origin.Scheme
	base.Host = origin.Host
	resolved := base.ResolveReference(destination)
	// strip-base 的根路径属于项目根；映射回 B 后再执行同一边界检查。
	if grant.PathMode == runnerv1.ProjectPreviewStripBase && strings.HasPrefix(destination.Path, "/") && !strings.HasPrefix(destination.Path, grant.BasePath) && !destination.IsAbs() && destination.Host == "" {
		resolved.Path = grant.BasePath + strings.TrimPrefix(destination.Path, "/")
		resolved.RawPath = grant.BasePath + strings.TrimPrefix(destination.EscapedPath(), "/")
	}
	if !strings.HasPrefix(path.Clean(resolved.Path)+"/", grant.BasePath) || !strings.HasPrefix(resolved.EscapedPath(), grant.BasePath) {
		return "", errPreviewRedirect
	}
	if _, _, _, _, ok := parseEmbedded(resolved); !ok {
		return "", errPreviewRedirect
	}
	return resolved.RequestURI(), nil
}
