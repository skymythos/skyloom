package keymanagement

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Revealer 可在拥有明文读取权限时取回已知密钥。
type Revealer interface {
	Reveal(context.Context, string) (string, error)
}
type userKey struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Key    string `json:"key"`
	Status int    `json:"status"`
}

func (c *client) listUser(ctx context.Context, label string) ([]Key, error) {
	if c.config.Provider == "new-api" {
		return c.listNew(ctx, label)
	}
	return c.listOne(ctx, label)
}
func (c *client) listNew(ctx context.Context, label string) ([]Key, error) {
	var found []Key
	seen := 0
	for page := 1; page <= 1000; page++ {
		var r struct {
			Success bool `json:"success"`
			Data    struct {
				Items []userKey `json:"items"`
				Total int       `json:"total"`
			} `json:"data"`
		}
		if err := c.request(ctx, http.MethodGet, fmt.Sprintf("/api/token/?p=%d&page_size=100", page), nil, &r); err != nil {
			return nil, err
		}
		if !r.Success || r.Data.Items == nil || r.Data.Total < 0 {
			return nil, ErrUnavailable
		}
		keys, err := filterUserKeys(r.Data.Items, label)
		if err != nil {
			return nil, err
		}
		found = append(found, keys...)
		seen += len(r.Data.Items)
		if seen == r.Data.Total {
			return found, nil
		}
		if seen > r.Data.Total || len(r.Data.Items) != 100 {
			return nil, ErrUnavailable
		}
	}
	return nil, ErrUnavailable
}
func (c *client) listOne(ctx context.Context, label string) ([]Key, error) {
	var found []Key
	for page := range 1000 {
		var r struct {
			Success bool      `json:"success"`
			Data    []userKey `json:"data"`
		}
		if err := c.request(ctx, http.MethodGet, fmt.Sprintf("/api/token/?p=%d", page), nil, &r); err != nil {
			return nil, err
		}
		if !r.Success || r.Data == nil {
			return nil, ErrUnavailable
		}
		if len(r.Data) == 0 {
			return found, nil
		}
		keys, err := filterUserKeys(r.Data, label)
		if err != nil {
			return nil, err
		}
		found = append(found, keys...)
	}
	return nil, ErrUnavailable
}
func filterUserKeys(keys []userKey, label string) ([]Key, error) {
	var found []Key
	for _, k := range keys {
		if label != "" && k.Name != label {
			continue
		}
		if k.ID <= 0 {
			return nil, ErrUnavailable
		}
		found = append(found, Key{ID: strconv.FormatInt(k.ID, 10), Enabled: k.Status == 1})
	}
	return found, nil
}
func (c *client) createUser(ctx context.Context, label string) (Key, error) {
	var r struct {
		Success bool    `json:"success"`
		Data    userKey `json:"data"`
	}
	body := map[string]any{"name": label, "remain_quota": c.config.Quota, "unlimited_quota": false, "expired_time": -1}
	if err := c.request(ctx, http.MethodPost, "/api/token/", body, &r); err != nil {
		return Key{}, err
	}
	if !r.Success {
		return Key{}, ErrUnavailable
	}
	if c.config.Provider == "new-api" {
		return Key{}, nil
	}
	if r.Data.ID <= 0 || r.Data.Key == "" {
		return Key{}, ErrOutcomeUnknown
	}
	return Key{strconv.FormatInt(r.Data.ID, 10), bearerKey(r.Data.Key), r.Data.Status == 1}, nil
}
func (c *client) setUserEnabled(ctx context.Context, id string, enabled bool) error {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return ErrInvalid
	}
	status := 2
	if enabled {
		status = 1
	}
	var r struct {
		Success bool `json:"success"`
	}
	if err = c.request(ctx, http.MethodPut, "/api/token/?status_only=true", map[string]any{"id": n, "status": status}, &r); err != nil {
		return err
	}
	if !r.Success {
		return ErrUnavailable
	}
	return nil
}

// Reveal 读取 New API 或 One API 已知 ID 的完整 bearer 密钥。
func (c *client) Reveal(ctx context.Context, id string) (string, error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return "", ErrInvalid
	}
	if c.config.Provider == "new-api" {
		return c.revealNew(ctx, id)
	}
	if c.config.Provider == "one-api" {
		return c.revealOne(ctx, id)
	}
	return "", ErrInvalid
}
func (c *client) revealNew(ctx context.Context, id string) (string, error) {
	var r struct {
		Success bool `json:"success"`
		Data    struct {
			Key string `json:"key"`
		} `json:"data"`
	}
	if err := c.request(ctx, http.MethodPost, "/api/token/"+url.PathEscape(id)+"/key", nil, &r); err != nil {
		return "", err
	}
	if !r.Success || r.Data.Key == "" {
		return "", ErrUnavailable
	}
	return bearerKey(r.Data.Key), nil
}
func (c *client) revealOne(ctx context.Context, id string) (string, error) {
	var r struct {
		Success bool    `json:"success"`
		Data    userKey `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, "/api/token/"+url.PathEscape(id), nil, &r); err != nil {
		return "", err
	}
	if !r.Success || r.Data.Key == "" {
		return "", ErrUnavailable
	}
	return bearerKey(r.Data.Key), nil
}
func bearerKey(key string) string {
	if strings.HasPrefix(key, "sk-") {
		return key
	}
	return "sk-" + key
}
