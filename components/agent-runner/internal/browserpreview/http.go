package browserpreview

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// Handler 仅接受控制面注入的本人身份与当前代次，画面始终指向当前会话的固定 noVNC。
func Handler(service *Service, owner string, generation uint64) http.Handler {
	return handler(service, owner, generation, runnerv1.BrowserPreviewPrefix)
}

func handler(service *Service, owner string, generation uint64, base string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !previewAuthority(r, owner, generation) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if service == nil {
			http.Error(w, "preview unavailable", http.StatusServiceUnavailable)
			return
		}
		switch {
		case r.URL.Path == base+"/status" && r.Method == http.MethodGet:
			writeJSON(w, service.Status())
		case r.URL.Path == base+"/control" && r.Method == http.MethodPost:
			service.controlHTTP(w, r)
		case strings.HasPrefix(r.URL.Path, base+"/view/") && r.Method == http.MethodGet:
			service.viewHTTP(w, r, base)
		default:
			http.NotFound(w, r)
		}
	})
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func (s *Service) controlHTTP(w http.ResponseWriter, r *http.Request) {
	var command runnerv1.BrowserPreviewCommand
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&command) != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid command", 400)
		return
	}
	status, err := s.Apply(r.Context(), command)
	if err != nil {
		code := http.StatusBadGateway
		if errors.Is(err, ErrInvalid) {
			code = 400
		}
		if errors.Is(err, ErrConflict) || errors.Is(err, ErrClosed) {
			code = 409
		}
		if errors.Is(err, ErrAgentControl) {
			code = http.StatusForbidden
		}
		if errors.Is(err, ErrAgentUnsupported) {
			code = http.StatusNotImplemented
		}
		http.Error(w, http.StatusText(code), code)
		return
	}
	writeJSON(w, status)
}

func (s *Service) acquireView(id string) (*session, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.current
	if s.closed || s.status.State != "running" || current == nil || current.id != id || current.ctx.Err() != nil {
		return nil, nil, ErrConflict
	}
	current.connections++
	current.expires = time.Now().Add(s.grace)
	var once sync.Once
	return current, func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			current.connections--
			current.expires = time.Now().Add(s.grace)
		})
	}, nil
}

func (s *Service) viewHTTP(w http.ResponseWriter, r *http.Request, base string) {
	rest := strings.TrimPrefix(r.URL.Path, base+"/view/")
	id, suffix, ok := strings.Cut(rest, "/")
	if !ok || !validViewPath(suffix) {
		http.NotFound(w, r)
		return
	}
	current, release, err := s.acquireView(id)
	if err != nil {
		http.Error(w, "preview closed", http.StatusConflict)
		return
	}
	defer release()
	if suffix == "package.json" {
		writeJSON(w, map[string]string{"version": "1.3.0"})
		return
	}
	target, err := viewTarget(current.runtime.ViewURL)
	if err != nil {
		http.Error(w, "preview unavailable", http.StatusBadGateway)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := current.interrupt(cancel)
	defer stop()
	proxy := viewProxy(target, suffix)
	proxy.ServeHTTP(w, r.WithContext(ctx))
}

func viewProxy(target *url.URL, suffix string) *httputil.ReverseProxy {
	proxy := httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(target)
		pr.Out.URL.Path = "/" + suffix
		pr.Out.URL.RawPath = ""
		for key := range pr.Out.Header {
			lower := strings.ToLower(key)
			if lower == "cookie" || lower == "authorization" || lower == "origin" || lower == "forwarded" || strings.HasPrefix(lower, "x-forwarded-") || strings.HasPrefix(lower, "x-fusion-") {
				pr.Out.Header.Del(key)
			}
		}
	}, ModifyResponse: func(response *http.Response) error {
		response.Header.Del("Set-Cookie")
		response.Header.Set("Cache-Control", "no-store")
		return patchNoVNCScript(suffix, response)
	}, ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
		http.Error(w, "preview disconnected", http.StatusBadGateway)
	}}
	return &proxy
}
func previewAuthority(r *http.Request, owner string, generation uint64) bool {
	return owner != "" && generation != 0 && r.Header.Get("X-Forwarded-User") == owner && r.Header.Get("X-Fusion-Runtime-Generation") == strconv.FormatUint(generation, 10)
}
func viewTarget(raw string) (*url.URL, error) {
	target, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if target.Scheme != "http" || target.Hostname() != "127.0.0.1" {
		return nil, ErrInvalid
	}
	return target, nil
}

func validViewPath(suffix string) bool {
	if suffix == "" {
		return false
	}
	if strings.ContainsAny(suffix, "\\\x00%") {
		return false
	}
	for part := range strings.SplitSeq(suffix, "/") {
		if part == ".." || part == "." {
			return false
		}
	}
	return true
}
