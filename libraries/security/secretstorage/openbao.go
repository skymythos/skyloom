package secretstorage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const (
	defaultOpenBaoMount        = "secret"
	defaultOpenBaoPrefix       = "fusion"
	defaultOpenBaoTransitMount = "transit"
	maxOpenBaoResponseBytes    = 1 << 20
)

// OpenBaoConfig 配置 OpenBao / HashiCorp Vault HTTP API 访问参数（零第三方依赖）。
type OpenBaoConfig struct {
	Address      string
	Token        string
	Namespace    string
	Mount        string
	KeyPrefix    string
	TransitMount string
	TransitKey   string
	HTTPClient   *http.Client
}

// OpenBaoStore 实现基于 OpenBao / Vault KV v2 的 SecretStore（PG 零密文），并支持 ext-openbao:// 只读外部引用。
type OpenBaoStore struct {
	baseURL   string
	token     string
	namespace string
	mount     string
	prefix    string
	client    *http.Client
}

// NewOpenBaoStore 使用 OpenBaoConfig 构造兼容 OpenBao 与 HashiCorp Vault KV v2 的 SecretStore。
func NewOpenBaoStore(cfg OpenBaoConfig) (*OpenBaoStore, error) {
	baseURL, token, client, err := normalizeOpenBaoHTTP(cfg)
	if err != nil {
		return nil, err
	}
	mount := strings.Trim(strings.TrimSpace(cfg.Mount), "/")
	if mount == "" {
		mount = defaultOpenBaoMount
	}
	prefix := strings.Trim(strings.TrimSpace(cfg.KeyPrefix), "/")
	if prefix == "" {
		prefix = defaultOpenBaoPrefix
	}
	return &OpenBaoStore{
		baseURL:   baseURL,
		token:     token,
		namespace: strings.TrimSpace(cfg.Namespace),
		mount:     mount,
		prefix:    prefix,
		client:    client,
	}, nil
}

// Provider 返回外部密钥存储后端标识 openbao。
func (s *OpenBaoStore) Provider() string { return ProviderOpenBao }

// Put 将明文与租户 Scope 元数据写入 OpenBao KV v2，并返回不透明引用 openbao://<id>。
func (s *OpenBaoStore) Put(ctx context.Context, scope Scope, value []byte) (SecretRef, error) {
	if err := scope.Validate(); err != nil {
		return "", err
	}
	if len(value) == 0 {
		return "", fmt.Errorf("%w: secret value must not be empty", ErrInvalid)
	}
	id, err := randomSecretID()
	if err != nil {
		return "", err
	}
	payload := map[string]any{
		"data": map[string]string{
			"value":         base64.StdEncoding.EncodeToString(value),
			"scope_org":     strings.TrimSpace(scope.OrgID),
			"scope_ws":      strings.TrimSpace(scope.WorkspaceID),
			"scope_owner":   strings.TrimSpace(scope.OwnerID),
			"scope_purpose": strings.TrimSpace(scope.Purpose),
		},
	}
	endpoint := s.kvDataURL(s.mount, path.Join(s.prefix, id))
	if _, err := s.doJSON(ctx, http.MethodPost, endpoint, payload); err != nil {
		return "", err
	}
	return FormatSecretRef(ProviderOpenBao, id)
}

// Get 解析 openbao:// 托管凭据或 ext-openbao:// 只读外部引用并返回明文。
func (s *OpenBaoStore) Get(ctx context.Context, scope Scope, ref SecretRef) ([]byte, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	provider, locator, err := ParseSecretRef(ref)
	if err != nil {
		return nil, err
	}
	switch provider {
	case ProviderOpenBao:
		return s.getManaged(ctx, scope, locator)
	case ProviderExternalOpenBao:
		return s.getExternal(ctx, locator)
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedProvider, provider)
	}
}

// Delete 删除 openbao:// 托管凭据元数据；ext-openbao:// 只读外部引用禁止由平台删除。
func (s *OpenBaoStore) Delete(ctx context.Context, scope Scope, ref SecretRef) error {
	if err := scope.Validate(); err != nil {
		return err
	}
	provider, locator, err := ParseSecretRef(ref)
	if err != nil {
		return err
	}
	if provider != ProviderOpenBao {
		return fmt.Errorf("%w: cannot delete %s reference", ErrUnsupportedProvider, provider)
	}
	if _, err := s.getManaged(ctx, scope, locator); err != nil {
		return err
	}
	endpoint := s.kvMetadataURL(s.mount, path.Join(s.prefix, locator))
	_, err = s.doJSON(ctx, http.MethodDelete, endpoint, nil)
	return err
}

// Rotate 校验 OpenBao 托管凭据仍可读且归属匹配；底层主密钥轮换由 OpenBao 屏障统一维护。
func (s *OpenBaoStore) Rotate(ctx context.Context, scope Scope, ref SecretRef) error {
	_, err := s.Get(ctx, scope, ref)
	return err
}

// ValidateExternalRef 校验客户预建的 ext-openbao://<mount>/<path>#<field> 外部密钥是否存在且可读，不回传明文。
func (s *OpenBaoStore) ValidateExternalRef(ctx context.Context, scope Scope, ref SecretRef) error {
	if err := scope.Validate(); err != nil {
		return err
	}
	provider, locator, err := ParseSecretRef(ref)
	if err != nil {
		return err
	}
	if provider != ProviderExternalOpenBao {
		return fmt.Errorf("%w: expected %s ref", ErrUnsupportedProvider, ProviderExternalOpenBao)
	}
	_, err = s.getExternal(ctx, locator)
	return err
}

func (s *OpenBaoStore) getManaged(ctx context.Context, scope Scope, id string) ([]byte, error) {
	if strings.ContainsAny(id, "/\\") || strings.TrimSpace(id) == "" {
		return nil, fmt.Errorf("%w: invalid openbao secret id", ErrInvalid)
	}
	data, err := s.readKVData(ctx, s.mount, path.Join(s.prefix, id))
	if err != nil {
		return nil, err
	}
	storedScope := Scope{
		OrgID:       data["scope_org"],
		WorkspaceID: data["scope_ws"],
		OwnerID:     data["scope_owner"],
		Purpose:     data["scope_purpose"],
	}
	if !storedScope.Equal(scope) {
		return nil, ErrScopeMismatch
	}
	raw, err := base64.StdEncoding.DecodeString(data["value"])
	if err != nil {
		return nil, fmt.Errorf("%w: decode openbao secret payload", ErrKeyUnavailable)
	}
	return raw, nil
}

func (s *OpenBaoStore) getExternal(ctx context.Context, locator string) ([]byte, error) {
	mount, secretPath, field, err := parseExternalLocator(locator)
	if err != nil {
		return nil, err
	}
	data, err := s.readKVData(ctx, mount, secretPath)
	if err != nil {
		return nil, err
	}
	val, ok := data[field]
	if !ok {
		return nil, fmt.Errorf("%w: field %q missing in external secret", ErrNotFound, field)
	}
	return []byte(val), nil
}

func (s *OpenBaoStore) readKVData(ctx context.Context, mount, secretPath string) (map[string]string, error) {
	body, err := s.doJSON(ctx, http.MethodGet, s.kvDataURL(mount, secretPath), nil)
	if err != nil {
		return nil, err
	}
	var env struct {
		Data struct {
			Data map[string]any `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("%w: decode KV v2 response", ErrKeyUnavailable)
	}
	if env.Data.Data == nil {
		return nil, ErrNotFound
	}
	out := make(map[string]string, len(env.Data.Data))
	for k, v := range env.Data.Data {
		if str, ok := v.(string); ok {
			out[k] = str
		}
	}
	return out, nil
}

func (s *OpenBaoStore) kvDataURL(mount, secretPath string) string {
	return fmt.Sprintf("%s/v1/%s/data/%s", s.baseURL, mount, strings.TrimPrefix(secretPath, "/"))
}

func (s *OpenBaoStore) kvMetadataURL(mount, secretPath string) string {
	return fmt.Sprintf("%s/v1/%s/metadata/%s", s.baseURL, mount, strings.TrimPrefix(secretPath, "/"))
}

func (s *OpenBaoStore) doJSON(ctx context.Context, method, endpoint string, payload any) ([]byte, error) {
	return doOpenBaoJSON(ctx, s.client, method, endpoint, s.token, s.namespace, payload)
}

// OpenBaoTransitKeyProvider 实现基于 OpenBao / Vault Transit 引擎的 Tier 1 KeyProvider（主密钥永不离开 KMS）。
type OpenBaoTransitKeyProvider struct {
	baseURL      string
	token        string
	namespace    string
	transitMount string
	keyName      string
	client       *http.Client
}

// NewOpenBaoTransitKeyProvider 构造调用 OpenBao Transit 引擎执行加解密的 KeyProvider。
func NewOpenBaoTransitKeyProvider(cfg OpenBaoConfig) (*OpenBaoTransitKeyProvider, error) {
	baseURL, token, client, err := normalizeOpenBaoHTTP(cfg)
	if err != nil {
		return nil, err
	}
	keyName := strings.TrimSpace(cfg.TransitKey)
	if keyName == "" || strings.ContainsAny(keyName, "/\\ ") {
		return nil, fmt.Errorf("%w: transit key name is required", ErrInvalid)
	}
	mount := strings.Trim(strings.TrimSpace(cfg.TransitMount), "/")
	if mount == "" {
		mount = defaultOpenBaoTransitMount
	}
	return &OpenBaoTransitKeyProvider{
		baseURL:      baseURL,
		token:        token,
		namespace:    strings.TrimSpace(cfg.Namespace),
		transitMount: mount,
		keyName:      keyName,
		client:       client,
	}, nil
}

// Name 返回提供方标识 openbao-transit。
func (p *OpenBaoTransitKeyProvider) Name() string { return "openbao-transit" }

// ActiveVersion 返回 Transit 逻辑版本标识（真实密文内自带 vault:vN 前缀）。
func (p *OpenBaoTransitKeyProvider) ActiveVersion() string { return "openbao-transit:" + p.keyName }

// Wrap 调用 OpenBao Transit /encrypt 接口对明文和关联上下文执行封装。
func (p *OpenBaoTransitKeyProvider) Wrap(ctx context.Context, plaintext, aad []byte) (string, string, error) {
	payload := map[string]string{
		"plaintext": base64.StdEncoding.EncodeToString(plaintext),
	}
	if len(aad) > 0 {
		payload["context"] = base64.StdEncoding.EncodeToString(aad)
	}
	endpoint := fmt.Sprintf("%s/v1/%s/encrypt/%s", p.baseURL, p.transitMount, p.keyName)
	body, err := doOpenBaoJSON(ctx, p.client, http.MethodPost, endpoint, p.token, p.namespace, payload)
	if err != nil {
		return "", "", err
	}
	var resp struct {
		Data struct {
			Ciphertext string `json:"ciphertext"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || strings.TrimSpace(resp.Data.Ciphertext) == "" {
		return "", "", fmt.Errorf("%w: invalid transit encrypt response", ErrKeyUnavailable)
	}
	return extractTransitVersion(resp.Data.Ciphertext), resp.Data.Ciphertext, nil
}

// Unwrap 调用 OpenBao Transit /decrypt 接口解封密文并核验关联上下文。
func (p *OpenBaoTransitKeyProvider) Unwrap(ctx context.Context, _, ciphertext string, aad []byte) ([]byte, error) {
	payload := map[string]string{"ciphertext": strings.TrimSpace(ciphertext)}
	if len(aad) > 0 {
		payload["context"] = base64.StdEncoding.EncodeToString(aad)
	}
	endpoint := fmt.Sprintf("%s/v1/%s/decrypt/%s", p.baseURL, p.transitMount, p.keyName)
	body, err := doOpenBaoJSON(ctx, p.client, http.MethodPost, endpoint, p.token, p.namespace, payload)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data struct {
			Plaintext string `json:"plaintext"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.Data.Plaintext == "" {
		return nil, fmt.Errorf("%w: invalid transit decrypt response", ErrKeyUnavailable)
	}
	plain, err := base64.StdEncoding.DecodeString(resp.Data.Plaintext)
	if err != nil {
		return nil, fmt.Errorf("%w: decode transit plaintext", ErrKeyUnavailable)
	}
	return plain, nil
}

func normalizeOpenBaoHTTP(cfg OpenBaoConfig) (string, string, *http.Client, error) {
	rawAddr := strings.TrimRight(strings.TrimSpace(cfg.Address), "/")
	parsed, err := url.Parse(rawAddr)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", "", nil, fmt.Errorf("%w: valid openbao address is required", ErrInvalid)
	}
	token := strings.TrimSpace(cfg.Token)
	if token == "" {
		return "", "", nil, fmt.Errorf("%w: openbao token is required", ErrInvalid)
	}
	client := cfg.HTTPClient
	if client == nil {
		client = safehttp.New(10 * time.Second)
	}
	return rawAddr, token, client, nil
}

func parseExternalLocator(locator string) (mount, secretPath, field string, err error) {
	pathPart, fieldPart, ok := strings.Cut(locator, "#")
	if !ok || strings.TrimSpace(fieldPart) == "" {
		return "", "", "", fmt.Errorf("%w: ext-openbao ref requires <mount>/<path>#<field>", ErrInvalid)
	}
	cleaned := path.Clean("/" + strings.TrimSpace(pathPart))
	trimmed := strings.TrimPrefix(cleaned, "/")
	mount, secretPath, hasSlash := strings.Cut(trimmed, "/")
	if !hasSlash || mount == "" || secretPath == "" || strings.Contains(secretPath, "..") {
		return "", "", "", fmt.Errorf("%w: malformed ext-openbao mount/path", ErrInvalid)
	}
	return mount, secretPath, strings.TrimSpace(fieldPart), nil
}

func extractTransitVersion(ciphertext string) string {
	parts := strings.SplitN(strings.TrimSpace(ciphertext), ":", 3)
	if len(parts) == 3 && parts[0] == "vault" && strings.HasPrefix(parts[1], "v") {
		return "transit-" + parts[1]
	}
	return "openbao-transit"
}

func doOpenBaoJSON(
	ctx context.Context,
	client *http.Client,
	method, endpoint, token, namespace string,
	payload any,
) ([]byte, error) {
	var bodyReader io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Vault-Token", token)
	if namespace != "" {
		req.Header.Set("X-Vault-Namespace", namespace)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrKeyUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxOpenBaoResponseBytes))
	if err != nil {
		return nil, err
	}
	return classifyOpenBaoStatus(resp.StatusCode, raw)
}

func classifyOpenBaoStatus(status int, body []byte) ([]byte, error) {
	switch {
	case status >= 200 && status < 300:
		return body, nil
	case status == http.StatusNotFound:
		return nil, ErrNotFound
	case status == http.StatusForbidden || status == http.StatusUnauthorized:
		return nil, fmt.Errorf("%w: openbao status %d", ErrKeyUnavailable, status)
	default:
		return nil, fmt.Errorf("%w: openbao unexpected status %d", ErrKeyUnavailable, status)
	}
}
