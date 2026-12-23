package e2bclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const maxErrorBodyBytes = 64 * 1024

// Client talks to one E2B-compatible cluster control plane and its sandboxes' envd endpoints.
// Control-plane calls use bounded short timeouts; data-plane envd streams strictly follow caller contexts.
type Client struct {
	cfg           Config
	controlBase   string
	controlClient *http.Client
	dataClient    *http.Client
	preferV2List  atomic.Bool
}

// NewClient validates cfg and creates a Client whose data plane has no fixed http.Client timeout.
func NewClient(cfg Config) (*Client, error) {
	parsedURL, err := validateConfig(&cfg)
	if err != nil {
		return nil, err
	}
	controlTransport := cloneTransport(cfg.Transport)
	dataTransport := newDataTransport(cfg)
	controlClient := safehttp.NewStreaming()
	if controlTransport != nil {
		controlClient.Transport = controlTransport
	}
	dataClient := safehttp.NewStreaming()
	if dataTransport != nil {
		dataClient.Transport = dataTransport
	}
	// Deliberately omit http.Client.Timeout so long-running envd ConnectRPC streams follow ctx.
	return &Client{
		cfg:           cfg,
		controlBase:   strings.TrimRight(parsedURL.String(), "/"),
		controlClient: controlClient,
		dataClient:    dataClient,
	}, nil
}

// Capabilities returns the declared backend capabilities for routing decisions.
func (c *Client) Capabilities() Capabilities {
	return c.cfg.Capabilities
}

// EnvdPort returns the configured envd control daemon port inside sandboxes.
func (c *Client) EnvdPort() int {
	return c.cfg.EnvdPort
}

// DataProxyAddr returns the configured E2B data-plane proxy address (host:port) when direct sandbox DNS is not used.
func (c *Client) DataProxyAddr() string {
	return strings.TrimSpace(c.cfg.DataProxyAddr)
}

// DataTransport returns the configured data-plane HTTP RoundTripper (including DataProxyAddr dialing if set).
func (c *Client) DataTransport() http.RoundTripper {
	if c.dataClient == nil {
		return http.DefaultTransport
	}
	return c.dataClient.Transport
}

// ResolvePortURL builds the data-plane base URL targeting the requested sandbox port.
func (c *Client) ResolvePortURL(target EnvdTarget, port int) (string, error) {
	if port > 0 {
		target.Port = port
	}
	return c.resolveEnvdBaseURL(target)
}

// ApplyTrafficHeaders injects E2B sandbox routing headers for HTTP/WebSocket port forwarding.
func (c *Client) ApplyTrafficHeaders(req *http.Request, target EnvdTarget, port int) {
	if sandboxID := strings.TrimSpace(target.SandboxID); sandboxID != "" {
		req.Header.Set("e2b-sandbox-id", sandboxID)
	}
	effectivePort := port
	if effectivePort <= 0 {
		effectivePort = target.Port
	}
	if effectivePort <= 0 {
		effectivePort = c.cfg.EnvdPort
	}
	if effectivePort > 0 {
		req.Header.Set("e2b-sandbox-port", strconv.Itoa(effectivePort))
	}
	if access := strings.TrimSpace(target.EnvdAccessToken); access != "" {
		req.Header.Set("X-Access-Token", access)
	}
	if token := strings.TrimSpace(target.TrafficAccessToken); token != "" {
		req.Header.Set("e2b-traffic-access-token", token)
	}
}

func validateConfig(cfg *Config) (*url.URL, error) {
	rawURL := strings.TrimSpace(cfg.APIURL)
	if rawURL == "" {
		return nil, fmt.Errorf("%w: APIURL is required", ErrInvalidArgument)
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("%w: APIURL must be a valid http(s) URL", ErrInvalidArgument)
	}
	if cfg.EnvdPort == 0 {
		cfg.EnvdPort = DefaultEnvdPort
	}
	if cfg.EnvdPort < 1 || cfg.EnvdPort > 65535 {
		return nil, fmt.Errorf("%w: EnvdPort must be between 1 and 65535", ErrInvalidArgument)
	}
	applyConfigDefaults(cfg, parsed.Scheme)
	return parsed, nil
}

func applyConfigDefaults(cfg *Config, defaultScheme string) {
	if cfg.ControlTimeout <= 0 {
		cfg.ControlTimeout = DefaultControlTimeout
	}
	if cfg.MaxReadFileBytes <= 0 {
		cfg.MaxReadFileBytes = DefaultMaxReadFileBytes
	}
	if strings.TrimSpace(cfg.DataScheme) == "" {
		cfg.DataScheme = defaultScheme
	}
}

func cloneTransport(rt http.RoundTripper) http.RoundTripper {
	if rt != nil {
		return rt
	}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		return configureHTTPTransport(base, 64, 0)
	}
	return http.DefaultTransport
}

func newDataTransport(cfg Config) http.RoundTripper {
	if cfg.Transport != nil {
		return cfg.Transport
	}
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultTransport
	}
	cloned := configureHTTPTransport(base, 32, 30*time.Second)
	proxyAddr := strings.TrimSpace(cfg.DataProxyAddr)
	if proxyAddr == "" {
		return cloned
	}
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	cloned.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, proxyAddr)
	}
	return cloned
}

func configureHTTPTransport(base *http.Transport, maxPerHost int, responseHeaderTimeout time.Duration) *http.Transport {
	cloned := base.Clone()
	cloned.Proxy = nil
	cloned.MaxIdleConns = 128
	cloned.MaxIdleConnsPerHost = maxPerHost
	cloned.IdleConnTimeout = 90 * time.Second
	if responseHeaderTimeout > 0 {
		cloned.ResponseHeaderTimeout = responseHeaderTimeout
	}
	return cloned
}

func drainResponseTail(body io.Reader) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 4096))
}

func (c *Client) doControlJSON(ctx context.Context, op, method, path string, query url.Values, reqBody, respBody any) error {
	_, err := c.doControlJSONWithHeader(ctx, op, method, path, query, reqBody, respBody)
	return err
}

func (c *Client) doControlJSONWithHeader(ctx context.Context, op, method, path string, query url.Values, reqBody, respBody any) (http.Header, error) {
	reqCtx, cancel := context.WithTimeout(ctx, c.cfg.ControlTimeout)
	defer cancel()

	req, err := c.newControlRequest(reqCtx, op, method, path, query, reqBody)
	if err != nil {
		return nil, err
	}
	resp, err := c.controlClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("e2bclient %s: %w", op, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if err := decodeControlResponse(op, resp, respBody); err != nil {
		return nil, err
	}
	drainResponseTail(resp.Body)
	return resp.Header.Clone(), nil
}

func (c *Client) newControlRequest(ctx context.Context, op, method, path string, query url.Values, reqBody any) (*http.Request, error) {
	bodyReader, err := marshalOptionalJSON(reqBody)
	if err != nil {
		return nil, fmt.Errorf("e2bclient %s: marshal request: %w", op, err)
	}
	endpoint := c.controlBase + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("e2bclient %s: build request: %w", op, err)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	c.applyControlAuth(req)
	return req, nil
}

func decodeControlResponse(op string, resp *http.Response, respBody any) error {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return readAPIError(op, resp)
	}
	if respBody == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(respBody); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return fmt.Errorf("e2bclient %s: decode response: %w", op, err)
	}
	return nil
}

func marshalOptionalJSON(v any) (io.Reader, error) {
	if v == nil {
		return nil, nil
	}
	payload, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(payload), nil
}

func (c *Client) applyControlAuth(req *http.Request) {
	key := strings.TrimSpace(c.cfg.APIKey)
	if key == "" {
		return
	}
	req.Header.Set("X-API-Key", key)
	req.Header.Set("Authorization", "Bearer "+key)
}

func (c *Client) resolveEnvdBaseURL(target EnvdTarget) (string, error) {
	if direct := strings.TrimSpace(target.DirectURL); direct != "" {
		return strings.TrimRight(direct, "/"), nil
	}
	sandboxID := strings.TrimSpace(target.SandboxID)
	if sandboxID == "" {
		return "", fmt.Errorf("%w: sandboxID or DirectURL is required", ErrInvalidArgument)
	}
	domain := strings.TrimSpace(target.Domain)
	if domain == "" {
		domain = strings.TrimSpace(c.cfg.SandboxDomain)
	}
	if domain == "" {
		return "", fmt.Errorf("%w: sandbox domain is required to derive envd URL", ErrInvalidArgument)
	}
	port := target.Port
	if port <= 0 {
		port = c.cfg.EnvdPort
	}
	scheme := strings.TrimSpace(c.cfg.DataScheme)
	if strings.HasPrefix(domain, "http://") || strings.HasPrefix(domain, "https://") {
		parsed, err := url.Parse(domain)
		if err != nil {
			return "", fmt.Errorf("%w: invalid domain %q", ErrInvalidArgument, domain)
		}
		scheme = parsed.Scheme
		domain = parsed.Host
	}
	return fmt.Sprintf("%s://%s-%s.%s", scheme, strconv.Itoa(port), sandboxID, domain), nil
}

func (c *Client) resolveEnvdUser(target EnvdTarget, explicit string) string {
	for _, candidate := range []string{explicit, target.Username, c.cfg.DefaultUser} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed
		}
	}
	return "user"
}

func (c *Client) applyEnvdAuth(req *http.Request, target EnvdTarget) {
	if sandboxID := strings.TrimSpace(target.SandboxID); sandboxID != "" {
		req.Header.Set("e2b-sandbox-id", sandboxID)
		port := target.Port
		if port <= 0 {
			port = c.cfg.EnvdPort
		}
		if port > 0 {
			req.Header.Set("e2b-sandbox-port", strconv.Itoa(port))
		}
	}
	if req.Header.Get("Authorization") == "" {
		req.SetBasicAuth(c.resolveEnvdUser(target, ""), "")
	}
	if token := strings.TrimSpace(target.EnvdAccessToken); token != "" {
		req.Header.Set("X-Access-Token", token)
	}
	if traffic := strings.TrimSpace(target.TrafficAccessToken); traffic != "" {
		req.Header.Set("e2b-traffic-access-token", traffic)
	}
}

func readAPIError(op string, resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	var envelope struct {
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
		Error   string          `json:"error"`
	}
	_ = json.Unmarshal(raw, &envelope)
	msg := strings.TrimSpace(envelope.Message)
	if msg == "" {
		msg = strings.TrimSpace(envelope.Error)
	}
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
	}
	code := strings.Trim(strings.TrimSpace(string(envelope.Code)), `"`)
	return &APIError{
		Op:         op,
		StatusCode: resp.StatusCode,
		Code:       code,
		Message:    msg,
		Err:        classifyHTTPStatus(resp.StatusCode),
	}
}

func classifyHTTPStatus(status int) error {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return ErrInvalidArgument
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrUnauthorized
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusConflict:
		return ErrConflict
	case http.StatusTooManyRequests:
		return ErrRateLimited
	default:
		return nil
	}
}
