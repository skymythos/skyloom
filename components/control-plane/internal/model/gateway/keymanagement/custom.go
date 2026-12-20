package keymanagement

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

type customBackend struct {
	client                               *client
	installationID, gatewayID, subjectID string
}
type customStatus struct {
	KeyID   string `json:"key_id"`
	Enabled *bool  `json:"enabled"`
}

// NewCustom 创建遵循 Fusion v1 合同的自定义密钥管理客户端。
// subjectID 可为空以检查草稿配置，但创建密钥前必须提供。
func NewCustom(config Config, installationID, gatewayID, subjectID string) (Backend, error) {
	u, err := url.Parse(config.BaseURL)
	if err != nil {
		return nil, ErrInvalid
	}
	if u.Scheme == "http" {
		ip := net.ParseIP(u.Hostname())
		if ip == nil || !ip.IsLoopback() {
			return nil, ErrInvalid
		}
	}
	if strings.TrimSpace(installationID) == "" || strings.TrimSpace(gatewayID) == "" {
		return nil, ErrInvalid
	}
	config.Provider = "openrouter"
	backend, err := New(config)
	if err != nil {
		return nil, err
	}
	return &customBackend{backend.(*client), installationID, gatewayID, subjectID}, nil
}
func (c *customBackend) do(ctx context.Context, method, path string, body any, out any) (int, error) {
	req, err := c.client.newRequest(ctx, method, path, body)
	if err != nil {
		return 0, err
	}
	resp, err := c.client.http.Do(req)
	if err != nil {
		if method == http.MethodPost && path == "/credentials/ensure" {
			return 0, ErrOutcomeUnknown
		}
		return 0, ErrUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, customHTTPError(resp.StatusCode, method, path)
	}
	if resp.StatusCode == http.StatusNoContent {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, decodeCustomResponse(resp.Body, path, out)
}
func decodeCustomResponse(body io.Reader, path string, out any) error {
	decoder := json.NewDecoder(io.LimitReader(body, 1<<20))
	decoder.DisallowUnknownFields()
	if out != nil && decoder.Decode(out) == nil {
		return nil
	}
	if path == "/credentials/ensure" {
		return ErrOutcomeUnknown
	}
	return ErrUnavailable
}

func customHTTPError(status int, method, path string) error {
	switch status {
	case 401, 403:
		return ErrUnauthenticated
	case 404:
		return ErrNotFound
	case 400, 409, 422:
		return ErrInvalid
	}
	if method == http.MethodPost && path == "/credentials/ensure" && (status >= 500 || status >= 300 && status < 400) {
		return ErrOutcomeUnknown
	}
	return ErrUnavailable
}
func (c *customBackend) Check(ctx context.Context) error {
	var r struct {
		Version    string   `json:"version"`
		Operations []string `json:"operations"`
	}
	code, err := c.do(ctx, http.MethodGet, "/capabilities", nil, &r)
	if err != nil {
		return err
	}
	if code != http.StatusOK || r.Version != "v1" || len(r.Operations) != 3 {
		return ErrUnavailable
	}
	found := map[string]bool{}
	for _, v := range r.Operations {
		found[v] = true
	}
	if !found["credentials.ensure"] || !found["credentials.lookup"] || !found["credentials.set-status"] {
		return ErrUnavailable
	}
	return nil
}
func validRequestID(s string) bool {
	return s != "" && strings.Trim(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-") == ""
}
func (c *customBackend) Find(ctx context.Context, label string) (Key, error) {
	if !validRequestID(label) {
		return Key{}, ErrInvalid
	}
	var r customStatus
	code, err := c.do(ctx, http.MethodGet, "/credentials/by-request/"+label, nil, &r)
	if err != nil {
		return Key{}, err
	}
	if code != http.StatusOK || r.KeyID == "" || r.Enabled == nil {
		return Key{}, ErrUnavailable
	}
	return Key{ID: r.KeyID, Enabled: *r.Enabled}, nil
}
func (c *customBackend) Create(ctx context.Context, label string) (Key, error) {
	if !validRequestID(label) || strings.TrimSpace(c.subjectID) == "" {
		return Key{}, ErrInvalid
	}
	body := map[string]string{"installation_id": c.installationID, "gateway_id": c.gatewayID, "subject_id": c.subjectID, "request_id": label}
	var r struct {
		KeyID   string `json:"key_id"`
		APIKey  string `json:"api_key"`
		Enabled *bool  `json:"enabled"`
	}
	code, err := c.do(ctx, http.MethodPost, "/credentials/ensure", body, &r)
	if err != nil {
		return Key{}, err
	}
	if code != 200 && code != 201 || r.KeyID == "" || r.APIKey == "" || r.Enabled == nil {
		return Key{}, ErrOutcomeUnknown
	}
	return Key{r.KeyID, r.APIKey, *r.Enabled}, nil
}
func (c *customBackend) SetEnabled(ctx context.Context, id string, enabled bool) error {
	if !validCustomKeyID(id) {
		return ErrInvalid
	}
	var r customStatus
	code, err := c.do(ctx, http.MethodPost, "/credentials/status/"+url.PathEscape(id), map[string]bool{"enabled": enabled}, &r)
	if err != nil {
		return err
	}
	if code == http.StatusNoContent {
		return nil
	}
	if code != http.StatusOK || r.KeyID != id || r.Enabled == nil || *r.Enabled != enabled {
		return ErrUnavailable
	}
	return nil
}

func validCustomKeyID(id string) bool {
	return strings.TrimSpace(id) != "" && !strings.ContainsAny(id, "/\\") && id != "." && id != ".."
}
