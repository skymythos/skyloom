package browserpreview

import (
	"context"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type viewKey struct {
	owner, environment, session string
	generation                  uint64
}
type viewRegistry struct {
	mu     sync.Mutex
	next   uint64
	closed bool
	active map[viewKey]map[uint64]context.CancelFunc
}

// Close 撤销所有画面连接；正在启动的连接也不能越过关闭边界。
func (s *Service) Close() {
	s.views.mu.Lock()
	defer s.views.mu.Unlock()
	s.views.closed = true
	for key, views := range s.views.active {
		for _, cancel := range views {
			cancel()
		}
		delete(s.views.active, key)
	}
}
func (s *Service) cancelViews(owner, id string, generation uint64, session string) {
	s.views.mu.Lock()
	defer s.views.mu.Unlock()
	for _, cancel := range s.views.active[viewKey{owner: owner, environment: id, generation: generation, session: session}] {
		cancel()
	}
}
func (s *Service) registerView(ctx context.Context, owner, id string, generation uint64, session string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	s.views.mu.Lock()
	defer s.views.mu.Unlock()
	if s.views.closed {
		cancel()
		return ctx, cancel
	}
	if s.views.active == nil {
		s.views.active = map[viewKey]map[uint64]context.CancelFunc{}
	}
	key := viewKey{owner: owner, environment: id, generation: generation, session: session}
	if s.views.active[key] == nil {
		s.views.active[key] = map[uint64]context.CancelFunc{}
	}
	s.views.next++
	number := s.views.next
	s.views.active[key][number] = cancel
	return ctx, func() {
		cancel()
		s.views.mu.Lock()
		defer s.views.mu.Unlock()
		delete(s.views.active[key], number)
		if len(s.views.active[key]) == 0 {
			delete(s.views.active, key)
		}
	}
}
func (s *Service) view(w http.ResponseWriter, r *http.Request, p iam.Principal, id string, rt Runtime, target *url.URL, suffix string) {
	parts := strings.SplitN(strings.TrimPrefix(suffix, "view/"), "/", 3)
	if len(parts) != 3 || parts[0] != strconv.FormatUint(rt.Generation, 10) || !validID(parts[1]) {
		fail(w, r, 409, "runtime_changed", "预览环境已变化")
		return
	}
	status, err := s.readStatus(r.Context(), p, rt, target)
	if err != nil {
		s.failure(w, r, err)
		return
	}
	if status.State != "running" || status.SessionID != parts[1] {
		fail(w, r, 410, "preview_closed", "浏览器预览已关闭")
		return
	}
	if r.Header.Get("Service-Worker") == "script" || r.Header.Get("Sec-Fetch-Dest") == "serviceworker" {
		fail(w, r, 403, "forbidden", "视图不支持Service Worker")
		return
	}
	ctx, release := s.registerView(r.Context(), p.SubjectID, id, rt.Generation, parts[1])
	defer release()
	go s.monitor(ctx, release, r.Clone(context.WithoutCancel(r.Context())), p, id, rt, target, parts[1])
	s.proxyView(w, r.WithContext(ctx), p, rt, target, parts[1], parts[2])
}
func (s *Service) proxyView(w http.ResponseWriter, r *http.Request, p iam.Principal, rt Runtime, target *url.URL, session, suffix string) {
	proxy := httputil.ReverseProxy{Transport: s.config.Transport, FlushInterval: -1, Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(target)
		pr.Out.URL.Path = runtimePrefix + "view/" + session + "/" + suffix
		pr.Out.URL.RawPath = ""
		pr.Out.Host = target.Host
		stripHeaders(pr.Out)
		runtimeHeaders(pr.Out, p, rt)
	}, ModifyResponse: modifyResponse, ErrorHandler: func(w http.ResponseWriter, r *http.Request, _ error) {
		fail(w, r, 502, "unavailable", "浏览器画面连接已中断")
	}}
	proxy.ServeHTTP(w, r)
}
func modifyResponse(res *http.Response) error {
	res.Header.Set("X-Content-Type-Options", "nosniff")
	res.Header.Del("Set-Cookie")
	res.Header.Del("Service-Worker-Allowed")
	res.Header.Set("Cache-Control", "no-store")
	res.Header.Set("Referrer-Policy", "no-referrer")
	res.Header.Set("Content-Security-Policy", "frame-ancestors 'self'")
	if res.Header.Get("Location") != "" {
		return errors.New("unexpected view redirect")
	}
	return nil
}

func stripHeaders(r *http.Request) {
	for name := range r.Header {
		lower := strings.ToLower(name)
		if lower == "cookie" || lower == "authorization" || lower == "origin" || lower == "referer" || lower == "forwarded" || strings.HasPrefix(lower, "x-forwarded-") || strings.HasPrefix(lower, "x-fusion-") {
			r.Header.Del(name)
		}
	}
}
func (s *Service) monitor(ctx context.Context, cancel context.CancelFunc, r *http.Request, p iam.Principal, id string, rt Runtime, target *url.URL, session string) {
	ticker := time.NewTicker(s.revalidateInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !s.stillAuthorized(ctx, r, p, id, rt, target, session) {
				cancel()
				return
			}
		}
	}
}
func (s *Service) stillAuthorized(ctx context.Context, r *http.Request, p iam.Principal, id string, rt Runtime, target *url.URL, session string) bool {
	fresh, ok := s.config.RevalidateRequest(ctx, r)
	if !ok || fresh.SubjectID != p.SubjectID {
		return false
	}
	current, err := s.config.ResolveRuntime(ctx, fresh, id)
	if err != nil || current != rt {
		return false
	}
	status, err := s.readStatus(ctx, fresh, current, target)
	return err == nil && status.State == "running" && status.SessionID == session
}
