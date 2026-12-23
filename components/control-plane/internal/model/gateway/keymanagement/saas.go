package keymanagement

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

type remoteKey struct {
	ID          string `json:"id"`
	Hash        string `json:"hash"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Workspace   string `json:"workspace_id"`
	Project     string `json:"projectId"`
	Disabled    *bool  `json:"disabled"`
	Status      string `json:"status"`
	Token       string `json:"token"`
}

func (c *client) Check(ctx context.Context) error { _, err := c.list(ctx, ""); return err }
func (c *client) Find(ctx context.Context, label string) (Key, error) {
	if label == "" {
		return Key{}, ErrInvalid
	}
	keys, err := c.list(ctx, label)
	if err != nil {
		return Key{}, err
	}
	if len(keys) == 0 {
		return Key{}, ErrNotFound
	}
	if len(keys) > 1 {
		return Key{}, ErrAmbiguous
	}
	return keys[0], nil
}
func (c *client) list(ctx context.Context, label string) ([]Key, error) {
	switch c.config.Provider {
	case "openrouter":
		return c.listOpenRouter(ctx, label)
	case "llmgateway":
		return c.listLLM(ctx, label)
	default:
		return c.listUser(ctx, label)
	}
}
func (c *client) listOpenRouter(ctx context.Context, label string) ([]Key, error) {
	var found []Key
	for offset := 0; offset < 100000; {
		q := url.Values{"include_disabled": {"true"}, "offset": {fmt.Sprint(offset)}}
		if c.config.Scope != "" {
			q.Set("workspace_id", c.config.Scope)
		}
		var r struct {
			Data []remoteKey `json:"data"`
		}
		if err := c.request(ctx, http.MethodGet, "/keys?"+q.Encode(), nil, &r); err != nil {
			return nil, err
		}
		if r.Data == nil {
			return nil, ErrUnavailable
		}
		if len(r.Data) == 0 {
			return found, nil
		}
		keys, err := c.filterOpenRouter(r.Data, label)
		if err != nil {
			return nil, err
		}
		found = append(found, keys...)
		offset += len(r.Data)
	}
	return nil, ErrUnavailable
}
func (c *client) filterOpenRouter(data []remoteKey, label string) ([]Key, error) {
	var found []Key
	for _, k := range data {
		if !validNativeID(k.Hash) || k.Name == "" || k.Disabled == nil || c.config.Scope != "" && k.Workspace != c.config.Scope {
			return nil, ErrUnavailable
		}
		if label == "" || k.Name == label {
			found = append(found, Key{ID: k.Hash, Enabled: !*k.Disabled})
		}
	}
	return found, nil
}
func (c *client) listLLM(ctx context.Context, label string) ([]Key, error) {
	q := url.Values{"projectId": {c.config.Scope}}
	var r struct {
		APIKeys []remoteKey `json:"apiKeys"`
	}
	if err := c.request(ctx, http.MethodGet, "/v1/master/keys?"+q.Encode(), nil, &r); err != nil {
		return nil, err
	}
	if r.APIKeys == nil {
		return nil, ErrUnavailable
	}
	return c.filterLLM(r.APIKeys, label)
}
func (c *client) filterLLM(keys []remoteKey, label string) ([]Key, error) {
	var found []Key
	for _, k := range keys {
		if !validNativeID(k.ID) || k.Description == "" || k.Project != c.config.Scope || !validLLMStatus(k.Status) {
			return nil, ErrUnavailable
		}
		if k.Status != "deleted" && (label == "" || k.Description == label) {
			found = append(found, Key{ID: k.ID, Enabled: k.Status == "active"})
		}
	}
	return found, nil
}
func validLLMStatus(status string) bool {
	return status == "active" || status == "inactive" || status == "deleted"
}

func (c *client) Create(ctx context.Context, label string) (Key, error) {
	if label == "" {
		return Key{}, ErrInvalid
	}
	switch c.config.Provider {
	case "openrouter":
		return c.createOpenRouter(ctx, label)
	case "llmgateway":
		return c.createLLM(ctx, label)
	default:
		return c.createUser(ctx, label)
	}
}
func (c *client) createOpenRouter(ctx context.Context, label string) (Key, error) {
	body := map[string]any{"name": label}
	if c.config.Scope != "" {
		body["workspace_id"] = c.config.Scope
	}
	var r struct {
		Data   remoteKey `json:"data"`
		Secret string    `json:"key"`
	}
	if err := c.request(ctx, http.MethodPost, "/keys", body, &r); err != nil {
		return Key{}, err
	}
	if !validNativeID(r.Data.Hash) || r.Secret == "" || r.Data.Name != label || r.Data.Disabled == nil || c.config.Scope != "" && r.Data.Workspace != c.config.Scope {
		return Key{}, ErrOutcomeUnknown
	}
	return Key{r.Data.Hash, r.Secret, !*r.Data.Disabled}, nil
}
func (c *client) createLLM(ctx context.Context, label string) (Key, error) {
	var r struct {
		APIKey remoteKey `json:"apiKey"`
	}
	if err := c.request(ctx, http.MethodPost, "/v1/master/keys", map[string]any{"projectId": c.config.Scope, "description": label}, &r); err != nil {
		return Key{}, err
	}
	if !validNativeID(r.APIKey.ID) || r.APIKey.Token == "" || r.APIKey.Project != c.config.Scope || r.APIKey.Description != label || r.APIKey.Status != "active" {
		return Key{}, ErrOutcomeUnknown
	}
	return Key{r.APIKey.ID, r.APIKey.Token, r.APIKey.Status == "active"}, nil
}
func (c *client) SetEnabled(ctx context.Context, id string, enabled bool) error {
	if !validNativeID(id) {
		return ErrInvalid
	}
	switch c.config.Provider {
	case "openrouter":
		return c.request(ctx, http.MethodPatch, "/keys/"+url.PathEscape(id), map[string]any{"disabled": !enabled}, nil)
	case "llmgateway":
		status := "inactive"
		if enabled {
			status = "active"
		}
		return c.request(ctx, http.MethodPatch, "/v1/master/keys/"+url.PathEscape(id), map[string]any{"status": status}, nil)
	default:
		return c.setUserEnabled(ctx, id, enabled)
	}
}

func validNativeID(id string) bool { return len(id) <= 256 && validRequestID(id) }
