package e2bclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Create provisions a new E2B sandbox from req via POST /sandboxes.
func (c *Client) Create(ctx context.Context, req CreateRequest) (Sandbox, error) {
	if strings.TrimSpace(req.TemplateID) == "" {
		return Sandbox{}, fmt.Errorf("%w: templateID is required", ErrInvalidArgument)
	}
	if req.TimeoutSeconds <= 0 {
		req.TimeoutSeconds = int(DefaultSandboxTimeout.Seconds())
	}
	var created Sandbox
	if err := c.doControlJSON(ctx, "Create", http.MethodPost, "/sandboxes", nil, req, &created); err != nil {
		return Sandbox{}, err
	}
	if created.Domain == "" {
		created.Domain = c.cfg.SandboxDomain
	}
	if len(created.Metadata) == 0 && len(req.Metadata) > 0 {
		created.Metadata = req.Metadata
	}
	return created, nil
}

// Get inspects an existing sandbox via GET /sandboxes/{sandboxID}.
func (c *Client) Get(ctx context.Context, sandboxID string) (SandboxInfo, error) {
	id := strings.TrimSpace(sandboxID)
	if id == "" {
		return SandboxInfo{}, fmt.Errorf("%w: sandboxID is required", ErrInvalidArgument)
	}
	var info SandboxInfo
	path := "/sandboxes/" + url.PathEscape(id)
	if err := c.doControlJSON(ctx, "Get", http.MethodGet, path, nil, nil, &info); err != nil {
		return SandboxInfo{}, err
	}
	return info, nil
}

// List queries active/paused sandboxes matching all metadata key-value pairs, following X-Next-Token pagination.
// It probes GET /sandboxes first and falls back to E2B v2 (GET /v2/sandboxes) when 404/405 is returned.
// If the v2 endpoint returns a real failure (anything other than 404/405), that error is returned directly
// instead of masking it behind the initial v1 404/405 probe error.
func (c *Client) List(ctx context.Context, metadataFilter map[string]string) ([]SandboxInfo, error) {
	query := buildListMetadataQuery(metadataFilter)
	path := "/sandboxes"
	if c.preferV2List.Load() {
		path = "/v2/sandboxes"
	}
	items, err := c.listSandboxesPaged(ctx, path, query)
	if !c.preferV2List.Load() && isListRouteUnsupported(err) {
		v2Items, v2Err := c.listSandboxesPaged(ctx, "/v2/sandboxes", query)
		if v2Err == nil {
			c.preferV2List.Store(true)
			return filterSandboxesByMetadata(v2Items, metadataFilter), nil
		}
		if !isListRouteUnsupported(v2Err) {
			return nil, v2Err
		}
	}
	if err != nil {
		return nil, err
	}
	return filterSandboxesByMetadata(items, metadataFilter), nil
}

func (c *Client) listSandboxesPaged(ctx context.Context, path string, baseQuery url.Values) ([]SandboxInfo, error) {
	const maxListPages = 20
	pageQuery := cloneURLValues(baseQuery)
	seenTokens := make(map[string]struct{})
	var all []SandboxInfo
	for range maxListPages {
		var page []SandboxInfo
		hdr, err := c.doControlJSONWithHeader(ctx, "List", http.MethodGet, path, pageQuery, nil, &page)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		nextToken := strings.TrimSpace(hdr.Get("X-Next-Token"))
		if nextToken == "" {
			return all, nil
		}
		if _, dup := seenTokens[nextToken]; dup {
			return all, nil
		}
		seenTokens[nextToken] = struct{}{}
		if pageQuery == nil {
			pageQuery = url.Values{}
		}
		pageQuery.Set("nextToken", nextToken)
	}
	return all, nil
}

func cloneURLValues(src url.Values) url.Values {
	if len(src) == 0 {
		return nil
	}
	dst := make(url.Values, len(src))
	for k, v := range src {
		dst[k] = append([]string(nil), v...)
	}
	return dst
}

func buildListMetadataQuery(metadataFilter map[string]string) url.Values {
	if len(metadataFilter) == 0 {
		return nil
	}
	metaValues := url.Values{}
	for k, v := range metadataFilter {
		metaValues.Set(k, v)
	}
	query := url.Values{}
	query.Set("metadata", metaValues.Encode())
	return query
}

func isListRouteUnsupported(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.StatusCode == http.StatusMethodNotAllowed || apiErr.StatusCode == http.StatusNotFound
}

// SetTimeout resets the remaining sandbox lifetime via POST /sandboxes/{sandboxID}/timeout.
func (c *Client) SetTimeout(ctx context.Context, sandboxID string, timeout time.Duration) error {
	id := strings.TrimSpace(sandboxID)
	if id == "" || timeout <= 0 {
		return fmt.Errorf("%w: sandboxID and positive timeout are required", ErrInvalidArgument)
	}
	seconds := max(int(timeout.Seconds()), 1)
	payload := struct {
		Timeout int `json:"timeout"`
	}{Timeout: seconds}
	path := "/sandboxes/" + url.PathEscape(id) + "/timeout"
	return c.doControlJSON(ctx, "SetTimeout", http.MethodPost, path, nil, payload, nil)
}

// Pause snapshots and suspends a running sandbox via POST /sandboxes/{sandboxID}/pause.
func (c *Client) Pause(ctx context.Context, sandboxID string) error {
	if !c.cfg.Capabilities.SupportsPauseResume {
		return fmt.Errorf("%w: Pause is not supported by runtime %q", ErrUnsupportedCapability, c.cfg.Capabilities.IsolationRuntime)
	}
	id := strings.TrimSpace(sandboxID)
	if id == "" {
		return fmt.Errorf("%w: sandboxID is required", ErrInvalidArgument)
	}
	path := "/sandboxes/" + url.PathEscape(id) + "/pause"
	return c.doControlJSON(ctx, "Pause", http.MethodPost, path, nil, nil, nil)
}

// Connect wakes a paused sandbox or re-establishes lifetime via POST /sandboxes/{sandboxID}/connect.
func (c *Client) Connect(ctx context.Context, sandboxID string, timeout time.Duration) (Sandbox, error) {
	id := strings.TrimSpace(sandboxID)
	if id == "" {
		return Sandbox{}, fmt.Errorf("%w: sandboxID is required", ErrInvalidArgument)
	}
	if timeout <= 0 {
		timeout = DefaultSandboxTimeout
	}
	payload := struct {
		Timeout int `json:"timeout"`
	}{Timeout: max(int(timeout.Seconds()), 1)}
	var connected Sandbox
	path := "/sandboxes/" + url.PathEscape(id) + "/connect"
	if err := c.doControlJSON(ctx, "Connect", http.MethodPost, path, nil, payload, &connected); err != nil {
		return Sandbox{}, err
	}
	if connected.Domain == "" {
		connected.Domain = c.cfg.SandboxDomain
	}
	return connected, nil
}

// Delete terminates a sandbox via DELETE /sandboxes/{sandboxID}.
func (c *Client) Delete(ctx context.Context, sandboxID string) error {
	id := strings.TrimSpace(sandboxID)
	if id == "" {
		return fmt.Errorf("%w: sandboxID is required", ErrInvalidArgument)
	}
	path := "/sandboxes/" + url.PathEscape(id)
	return c.doControlJSON(ctx, "Delete", http.MethodDelete, path, nil, nil, nil)
}

// DeleteIgnoreNotFound deletes a sandbox and succeeds if it was already removed.
func (c *Client) DeleteIgnoreNotFound(ctx context.Context, sandboxID string) error {
	err := c.Delete(ctx, sandboxID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// EnsureSandbox provides client-side idempotency on top of standard E2B POST /sandboxes.
// It searches by (installation_id, run_id), cleans up stale incarnations, and reuses the current incarnation if healthy.
func (c *Client) EnsureSandbox(ctx context.Context, key IdempotencyKey, req CreateRequest) (Sandbox, bool, error) {
	if err := key.Validate(); err != nil {
		return Sandbox{}, false, err
	}
	existing, err := c.List(ctx, map[string]string{
		metaInstallationID: strings.TrimSpace(key.InstallationID),
		metaRunID:          strings.TrimSpace(key.RunID),
	})
	if err != nil {
		return Sandbox{}, false, err
	}

	reused, found, err := c.reconcileExistingSandboxes(ctx, key, req, existing)
	if err != nil {
		return Sandbox{}, false, err
	}
	if found {
		return reused, true, nil
	}

	req.Metadata = cloneWithIdempotency(req.Metadata, key)
	created, err := c.Create(ctx, req)
	if err != nil {
		return Sandbox{}, false, err
	}
	return created, false, nil
}

func (c *Client) reconcileExistingSandboxes(ctx context.Context, key IdempotencyKey, req CreateRequest, existing []SandboxInfo) (Sandbox, bool, error) {
	timeout := time.Duration(req.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = DefaultSandboxTimeout
	}
	targetInc := strconv.Itoa(key.SandboxIncarnation)
	for _, info := range existing {
		if key.WorkspaceID != "" && !matchesAllMetadata(info.Metadata, key.Metadata()) {
			continue
		}
		sb, reused, err := c.reconcileOneSandbox(ctx, info, targetInc, timeout)
		if err != nil {
			return Sandbox{}, false, err
		}
		if reused {
			return sb, true, nil
		}
	}
	return Sandbox{}, false, nil
}

func (c *Client) reconcileOneSandbox(ctx context.Context, info SandboxInfo, targetInc string, timeout time.Duration) (Sandbox, bool, error) {
	if info.State == StateKilling {
		return Sandbox{}, false, nil
	}
	if info.Metadata[metaIncarnation] != targetInc {
		return Sandbox{}, false, c.DeleteIgnoreNotFound(ctx, info.SandboxID)
	}
	sb, err := c.Connect(ctx, info.SandboxID, timeout)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Sandbox{}, false, nil
		}
		return Sandbox{}, false, err
	}
	if len(sb.Metadata) == 0 {
		sb.Metadata = info.Metadata
	}
	return sb, true, nil
}

func filterSandboxesByMetadata(items []SandboxInfo, filter map[string]string) []SandboxInfo {
	if len(filter) == 0 {
		return items
	}
	out := make([]SandboxInfo, 0, len(items))
	for _, item := range items {
		if matchesAllMetadata(item.Metadata, filter) {
			out = append(out, item)
		}
	}
	return out
}

func matchesAllMetadata(actual, expected map[string]string) bool {
	for k, v := range expected {
		if actual[k] != v {
			return false
		}
	}
	return true
}
