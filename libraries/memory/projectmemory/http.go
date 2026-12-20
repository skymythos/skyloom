package projectmemory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

// HTTPConfig configures the user-bound Project Memory service adapter. Token
// is a short-lived derivation for the authenticated Runner owner.
type HTTPConfig struct {
	Endpoint string
	Token    string
	Client   *http.Client
}

type HTTPBackend struct {
	endpoint, token string
	client          *http.Client
}

func NewHTTPBackend(config HTTPConfig) (*HTTPBackend, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(config.Endpoint), "/")
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || len(strings.TrimSpace(config.Token)) < 32 {
		return nil, ErrInvalid
	}
	client := cloneHTTPClient(config.Client)
	return &HTTPBackend{endpoint: endpoint, token: strings.TrimSpace(config.Token), client: client}, nil
}

const maxHTTPBodyBytes = 4 << 20

func (b *HTTPBackend) ListProjectMemories(ctx context.Context, scope Scope, includeDisabled bool) ([]api.ProjectMemory, error) {
	query := PageQuery{Size: 32, State: "enabled"}
	if includeDisabled {
		query.State = "all"
	}
	items := []api.ProjectMemory{}
	for {
		page, err := b.PageProjectMemories(ctx, scope, query)
		if err != nil {
			return nil, err
		}
		items = append(items, page.Items...)
		if page.NextCursor == "" {
			sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
			return items, nil
		}
		if page.NextCursor <= query.Cursor {
			return nil, ErrUnavailable
		}
		query.Cursor = page.NextCursor
	}
}

func (b *HTTPBackend) PageProjectMemories(ctx context.Context, scope Scope, query PageQuery) (Page, error) {
	query, err := query.Normalize()
	if err != nil {
		return Page{}, err
	}
	var response struct {
		Items      []api.ProjectMemory `json:"items"`
		NextCursor *string             `json:"nextCursor"`
	}
	err = b.call(ctx, "/internal/memory/projects/list", struct {
		Scope Scope     `json:"scope"`
		Query PageQuery `json:"query"`
	}{scope, query}, &response)
	if err != nil {
		return Page{}, err
	}
	if response.Items == nil || response.NextCursor == nil || len(response.Items) > query.Size {
		return Page{}, ErrUnavailable
	}
	next := *response.NextCursor
	if next != "" {
		if _, err := (PageQuery{Cursor: next}).Normalize(); err != nil || next <= query.Cursor {
			return Page{}, ErrUnavailable
		}
	}
	return Page{Items: response.Items, NextCursor: next}, nil
}

func (b *HTTPBackend) ApplyProjectMemory(ctx context.Context, command Command) (api.ProjectMemory, error) {
	if len(command.Memory.Content) > maxBodyBytes {
		return api.ProjectMemory{}, ErrInvalid
	}
	var response struct {
		Memory api.ProjectMemory `json:"memory"`
	}
	if err := b.call(ctx, "/internal/memory/projects/apply", command, &response); err != nil {
		return api.ProjectMemory{}, err
	}
	return response.Memory, nil
}

func (b *HTTPBackend) call(ctx context.Context, path string, payload, output any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return ErrInvalid
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint+path, bytes.NewReader(raw))
	if err != nil {
		return ErrInvalid
	}
	request.Header.Set("Authorization", "Bearer "+b.token)
	request.Header.Set("Content-Type", "application/json")
	response, err := b.client.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer response.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxHTTPBodyBytes+1))
	if readErr != nil || len(body) > maxHTTPBodyBytes {
		if readErr != nil {
			return fmt.Errorf("%w: %w", ErrUnavailable, readErr)
		}
		return ErrUnavailable
	}
	switch response.StatusCode {
	case http.StatusOK:
		if json.Unmarshal(body, output) != nil {
			return ErrUnavailable
		}
		return nil
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusBadRequest:
		return ErrInvalid
	case http.StatusConflict:
		return ErrConflict
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusServiceUnavailable, http.StatusGatewayTimeout, http.StatusBadGateway:
		return ErrUnavailable
	default:
		return fmt.Errorf("%w: HTTP %d", ErrUnavailable, response.StatusCode)
	}
}

func cloneHTTPClient(source *http.Client) *http.Client {
	return safehttp.CloneWithTimeout(source, safehttp.DefaultTimeout, true)
}

var _ Backend = (*HTTPBackend)(nil)

// PurgeProjectMemories 使用当前用户的派生凭据执行可重试的永久清理。
func (b *HTTPBackend) PurgeProjectMemories(ctx context.Context, scope Scope, key string) error {
	if !validScope(scope) || !validPart(key) {
		return ErrInvalid
	}
	return b.call(ctx, "/internal/memory/projects/purge", struct {
		Scope          Scope  `json:"scope"`
		IdempotencyKey string `json:"idempotencyKey"`
	}{scope, key}, &struct{}{})
}

var _ Purger = (*HTTPBackend)(nil)

func (b *HTTPBackend) Recall(ctx context.Context, scope Scope, query string, limit int) ([]api.ProjectMemory, error) {
	var response struct {
		Items []api.ProjectMemory `json:"items"`
	}
	err := b.call(ctx, "/internal/memory/projects/recall", struct {
		Scope Scope  `json:"scope"`
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}{scope, query, limit}, &response)
	return response.Items, err
}
