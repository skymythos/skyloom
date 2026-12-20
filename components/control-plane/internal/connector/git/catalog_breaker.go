package gitconnector

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/resilience"
)

const (
	gitBreakerFailureThreshold  = 5
	gitBreakerResetTimeout      = 30 * time.Second
	gitBreakerHalfOpenMaxProbes = 1
)

type breakerHTTPClient struct {
	base     HTTPClient
	cfg      resilience.BreakerConfig
	mu       sync.Mutex
	breakers map[string]*resilience.CircuitBreaker
}

// WithCircuitBreaker 为出站 Git API 客户端按目标主机挂载确定性熔断器，
// 在上游连续不可用或 5xx 时快速失败并在冷却期后自动半开探测恢复。
func WithCircuitBreaker(cfg resilience.BreakerConfig, base HTTPClient) HTTPClient {
	if base == nil {
		base = defaultHTTPClient()
	}
	if cfg.FailureThreshold <= 0 {
		cfg.FailureThreshold = gitBreakerFailureThreshold
	}
	if cfg.ResetTimeout <= 0 {
		cfg.ResetTimeout = gitBreakerResetTimeout
	}
	if cfg.HalfOpenMaxProbes <= 0 {
		cfg.HalfOpenMaxProbes = gitBreakerHalfOpenMaxProbes
	}
	return &breakerHTTPClient{
		base:     base,
		cfg:      cfg,
		breakers: make(map[string]*resilience.CircuitBreaker),
	}
}

func defaultResilientHTTPClient() HTTPClient {
	return WithCircuitBreaker(resilience.BreakerConfig{}, defaultHTTPClient())
}

func (c *breakerHTTPClient) breakerForHost(host string) *resilience.CircuitBreaker {
	key := host
	if key == "" {
		key = "default"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	cb, ok := c.breakers[key]
	if !ok {
		cb = resilience.NewCircuitBreaker(c.cfg)
		c.breakers[key] = cb
	}
	return cb
}

func (c *breakerHTTPClient) Do(req *http.Request) (*http.Response, error) {
	return executeWithBreaker(c, c.base, req)
}

type breakerClientView struct {
	parent *breakerHTTPClient
	base   HTTPClient
}

func (c *breakerClientView) Do(req *http.Request) (*http.Response, error) {
	return executeWithBreaker(c.parent, c.base, req)
}

func executeWithBreaker(parent *breakerHTTPClient, base HTTPClient, req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return base.Do(req)
	}
	var resp *http.Response
	cb := parent.breakerForHost(req.URL.Host)
	err := cb.Do(req.Context(), func(_ context.Context) error {
		return executeIntoClient(base, req, &resp)
	})
	if err != nil {
		return nil, closeResponseWithError(resp, err)
	}
	return resp, nil
}

func executeIntoClient(base HTTPClient, req *http.Request, dst **http.Response) error {
	resp, err := base.Do(req)
	if err != nil {
		return closeResponseWithError(resp, err)
	}
	if resp != nil && resp.StatusCode >= http.StatusInternalServerError {
		return closeResponseWithError(resp, fmt.Errorf("upstream status %d", resp.StatusCode))
	}
	*dst = resp
	return nil
}

// noRedirectHTTPClient 返回禁止自动跟随重定向的出站客户端拷贝，同时保留熔断器保护。
func noRedirectHTTPClient(client HTTPClient) (HTTPClient, bool) {
	switch c := client.(type) {
	case *http.Client:
		if c == nil {
			return nil, false
		}
		copyClient := *c
		copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		return &copyClient, true
	case *breakerHTTPClient:
		if c == nil {
			return nil, false
		}
		base, ok := noRedirectHTTPClient(c.base)
		if !ok {
			return nil, false
		}
		return &breakerClientView{parent: c, base: base}, true
	case *breakerClientView:
		if c == nil || c.parent == nil {
			return nil, false
		}
		base, ok := noRedirectHTTPClient(c.base)
		if !ok {
			return nil, false
		}
		return &breakerClientView{parent: c.parent, base: base}, true
	default:
		return nil, false
	}
}

func closeResponseWithError(resp *http.Response, baseErr error) error {
	if resp != nil && resp.Body != nil {
		if closeErr := resp.Body.Close(); closeErr != nil {
			return errors.Join(baseErr, closeErr)
		}
	}
	return baseErr
}
