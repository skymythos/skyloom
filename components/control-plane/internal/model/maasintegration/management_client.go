package maasintegration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/resilience"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

type managementClient struct {
	baseURL, token string
	http           *http.Client
	breaker        *resilience.CircuitBreaker
}

type memberRequest struct {
	ExternalID   string `json:"external_id"`
	Issuer       string `json:"issuer"`
	Subject      string `json:"subject"`
	Email        string `json:"email"`
	Name         string `json:"name"`
	Role         string `json:"role"`
	AccessStatus string `json:"access_status"`
}

type credential struct {
	KeyID      string `json:"key_id"`
	APIKey     string `json:"api_key"`
	Generation int64  `json:"generation"`
}

func newManagementClient(config Config) *managementClient {
	return &managementClient{
		baseURL: strings.TrimRight(config.ControlPlaneURL, "/"),
		token:   config.IntegrationToken,
		http:    safehttp.NewDirect(10 * time.Second),
		breaker: resilience.NewCircuitBreaker(resilience.BreakerConfig{
			FailureThreshold:  5,
			ResetTimeout:      15 * time.Second,
			HalfOpenMaxProbes: 1,
		}),
	}
}

func (c *managementClient) capabilities(ctx context.Context) error {
	var result struct {
		Version        string   `json:"version"`
		Operations     []string `json:"operations"`
		CatalogVersion string   `json:"catalog_version"`
	}
	if err := c.call(ctx, http.MethodGet, "capabilities", nil, &result); err != nil {
		return err
	}
	if result.Version != "v1" || result.CatalogVersion != "ai-gateway.v1" {
		return ErrUnavailable
	}
	for _, operation := range []string{"members.ensure", "credentials.ensure", "platform-credential.ensure"} {
		if !slices.Contains(result.Operations, operation) {
			return ErrUnavailable
		}
	}
	return nil
}

func (c *managementClient) ensureMember(ctx context.Context, value memberRequest) error {
	var result struct {
		Member struct {
			ID         string `json:"id"`
			ExternalID string `json:"external_id"`
		} `json:"member"`
	}
	if err := c.call(ctx, http.MethodPost, "members/ensure", value, &result); err != nil {
		return err
	}
	if result.Member.ID == "" || result.Member.ExternalID != value.ExternalID {
		return ErrUnavailable
	}
	return nil
}

func (c *managementClient) ensureCredential(ctx context.Context, externalID string, platform bool) (credential, error) {
	path, request := "credentials/ensure", map[string]string{"external_id": externalID}
	if platform {
		path, request = "platform-credential/ensure", map[string]string{}
	}
	var result credential
	if err := c.call(ctx, http.MethodPost, path, request, &result); err != nil {
		return credential{}, err
	}
	if result.KeyID == "" || result.APIKey == "" || len(result.APIKey) > 16<<10 || strings.TrimSpace(result.APIKey) != result.APIKey || strings.ContainsAny(result.APIKey, "\r\n") || result.Generation < 1 {
		return credential{}, ErrUnavailable
	}
	return result, nil
}

// call 拒绝全部重定向，避免管理 Token 被转发；错误仅含状态码，不包含远端响应或密钥。
func (c *managementClient) call(ctx context.Context, method, path string, input, output any) error {
	var encoded []byte
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		encoded = raw
	}
	doRequest := func(ctx context.Context) error {
		var body io.Reader
		if encoded != nil {
			body = bytes.NewReader(encoded)
		}
		request, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/api/v1/integrations/"+path, body)
		if err != nil {
			return ErrInvalid
		}
		request.Header.Set("X-Platform-Authorization", c.token)
		request.Header.Set("Accept", "application/json")
		if input != nil {
			request.Header.Set("Content-Type", "application/json")
		}
		response, err := c.http.Do(request)
		if err != nil {
			return ErrUnavailable
		}
		defer func() { _ = response.Body.Close() }()
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("%w: management HTTP %d", ErrUnavailable, response.StatusCode)
		}
		return decodeManagementBody(response.Body, output)
	}
	if c.breaker != nil {
		if err := c.breaker.Do(ctx, doRequest); err != nil {
			if errors.Is(err, resilience.ErrCircuitOpen) {
				return fmt.Errorf("%w: %w", ErrUnavailable, err)
			}
			return err
		}
		return nil
	}
	return doRequest(ctx)
}

func decodeManagementBody(body io.Reader, output any) error {
	encoded, err := io.ReadAll(io.LimitReader(body, (1<<20)+1))
	if err != nil || len(encoded) > 1<<20 {
		return ErrUnavailable
	}
	var envelope struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(encoded, &envelope) != nil || envelope.Code == nil || *envelope.Code != 0 || len(envelope.Data) == 0 {
		return ErrUnavailable
	}
	if json.Unmarshal(envelope.Data, output) != nil {
		return ErrUnavailable
	}
	return nil
}
