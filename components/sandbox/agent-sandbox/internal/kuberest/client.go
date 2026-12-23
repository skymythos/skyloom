package kuberest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// Client wraps typed REST calls against Kubernetes unstructured and Agent Sandbox endpoints.
type Client struct {
	APIURL      *url.URL
	BearerToken string
	HTTPClient  *http.Client
}

// APIError captures non-2xx HTTP responses from the Kubernetes API server.
type APIError struct {
	StatusCode int
	Message    string
}

func (e APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("Kubernetes API returned HTTP %d", e.StatusCode)
	}
	return fmt.Sprintf("Kubernetes API returned HTTP %d: %s", e.StatusCode, e.Message)
}

func IsNotFound(err error) bool { return errors.Is(err, sandbox.ErrNotFound) }

func IsConflict(err error) bool {
	var apiErr APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict
}

func ValidDNSLabel(value string) bool { return len(value) <= 63 && dnsLabel.MatchString(value) }

func (c Client) Do(ctx context.Context, method, resourcePath string, body []byte, contentType string, target any) error {
	if err := sandbox.CheckLifecycleOperation(ctx); err != nil {
		return err
	}
	request, err := c.newRequest(ctx, method, resourcePath, body, contentType)
	if err != nil {
		return err
	}
	response, err := c.HTTPClient.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	return decodeClientResponse(response, target)
}

func (c Client) newRequest(ctx context.Context, method, resourcePath string, body []byte, contentType string) (*http.Request, error) {
	resourceURL, err := url.Parse(resourcePath)
	if err != nil {
		return nil, fmt.Errorf("parse Kubernetes resource path: %w", err)
	}
	endpoint := *c.APIURL
	endpoint.Path = path.Join(c.APIURL.Path, resourceURL.Path)
	endpoint.RawQuery = resourceURL.RawQuery
	request, err := http.NewRequestWithContext(ctx, method, endpoint.String(), strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", contentType)
	}
	if c.BearerToken != "" {
		request.Header.Set("Authorization", "Bearer "+c.BearerToken)
	}
	return request, nil
}

func decodeClientResponse(response *http.Response, target any) error {
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		apiErr := APIError{StatusCode: response.StatusCode, Message: strings.TrimSpace(string(message))}
		if response.StatusCode == http.StatusNotFound {
			return fmt.Errorf("%w: %w", sandbox.ErrNotFound, apiErr)
		}
		return apiErr
	}
	if target != nil {
		if err := json.NewDecoder(response.Body).Decode(target); err != nil {
			return fmt.Errorf("decode Kubernetes response: %w", err)
		}
	}
	return nil
}

func (c Client) Get(ctx context.Context, resourcePath string, target any) error {
	return c.Do(ctx, http.MethodGet, resourcePath, nil, "application/json", target)
}

func (c Client) Post(ctx context.Context, resourcePath string, object any) error {
	body, err := json.Marshal(object)
	if err != nil {
		return fmt.Errorf("encode Kubernetes object: %w", err)
	}
	return c.Do(ctx, http.MethodPost, resourcePath, body, "application/json", nil)
}

func (c Client) RawPatch(ctx context.Context, resourcePath string, object any) error {
	body, err := json.Marshal(object)
	if err != nil {
		return fmt.Errorf("encode Kubernetes patch: %w", err)
	}
	return c.Do(ctx, http.MethodPatch, resourcePath, body, "application/merge-patch+json", nil)
}

func (c Client) DeleteRaw(ctx context.Context, resourcePath string) error {
	return c.Do(ctx, http.MethodDelete, resourcePath, nil, "application/json", nil)
}

func (c Client) DeleteWithPreconditions(ctx context.Context, resourcePath, uid, resourceVersion string) error {
	if uid == "" || resourceVersion == "" {
		return errors.New("kubernetes delete requires UID and resourceVersion preconditions")
	}
	body, err := json.Marshal(map[string]any{"preconditions": map[string]string{"uid": uid, "resourceVersion": resourceVersion}})
	if err != nil {
		return fmt.Errorf("encode Kubernetes delete preconditions: %w", err)
	}
	return c.Do(ctx, http.MethodDelete, resourcePath, body, "application/json", nil)
}
