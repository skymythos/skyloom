package keymanagement

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

// ApiGoClient 使用工作区 OpenAPI 管理推理密钥。
type ApiGoClient struct {
	client   *client
	memberID string
}

// NewApiGo 验证独立工作区 OpenAPI 地址、凭据与工作区标识。
func NewApiGo(c Config) (*ApiGoClient, error) {
	if c.Provider != "apigo" || !validConfigURL(c.BaseURL) ||
		strings.TrimSpace(c.Token) == "" || !validNativeID(c.Scope) || (c.MemberID != "" && !validNativeID(c.MemberID)) {
		return nil, ErrInvalid
	}
	return &ApiGoClient{client: &client{
		config: c,
		http:   safehttp.NewWithHeaderTimeout(15*time.Second, 15*time.Second, true),
	}}, nil
}

// ForMember 返回绑定指定成员的独立客户端。
func (c *ApiGoClient) ForMember(memberID string) *ApiGoClient {
	copy := *c
	copy.memberID = memberID
	return &copy
}

type apiGoEnvelope struct {
	Code *int            `json:"code"`
	Data json.RawMessage `json:"data"`
}

type apiGoPage struct {
	Items    json.RawMessage `json:"items"`
	Total    *int            `json:"total"`
	Page     *int            `json:"page"`
	PageSize *int            `json:"page_size"`
}

type apiGoMember struct {
	ID     string `json:"id"`
	UserID string `json:"user_id"`
	Email  string `json:"email"`
	Status string `json:"status"`
}

type apiGoKey struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	MemberID string `json:"member_id"`
	Status   string `json:"status"`
}

func (c *ApiGoClient) request(ctx context.Context, method, path, requestID string, body any, data any) error {
	req, err := c.client.newRequest(ctx, method, path, body)
	if err != nil {
		return err
	}
	if requestID != "" {
		req.Header.Set("Idempotency-Key", requestID)
	}
	resp, err := c.client.http.Do(req)
	if err != nil {
		return apiGoRequestFailure(method)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusConflict {
		return ErrAmbiguous
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return responseFailure(resp.StatusCode, method, path)
	}
	return decodeApiGoResponse(resp.Body, method, data)
}

func decodeApiGoResponse(body io.Reader, method string, data any) error {
	var result apiGoEnvelope
	if json.NewDecoder(io.LimitReader(body, 8<<20)).Decode(&result) != nil ||
		result.Code == nil || *result.Code != 0 || len(result.Data) == 0 || string(result.Data) == "null" {
		return apiGoRequestFailure(method)
	}
	if err := json.Unmarshal(result.Data, data); err != nil {
		return apiGoRequestFailure(method)
	}
	return nil
}

func apiGoRequestFailure(method string) error {
	if method == http.MethodPost {
		return ErrOutcomeUnknown
	}
	return ErrUnavailable
}

func (c *ApiGoClient) page(ctx context.Context, path string, pageNumber int, output any) (bool, error) {
	query := fmt.Sprintf("%s?page=%d&page_size=100", path, pageNumber)
	var page apiGoPage
	if err := c.request(ctx, http.MethodGet, query, "", nil, &page); err != nil {
		return false, err
	}
	return decodeApiGoPage(page, pageNumber, output)
}

func decodeApiGoPage(page apiGoPage, pageNumber int, output any) (bool, error) {
	if !validApiGoPageFields(page, pageNumber) {
		return false, ErrUnavailable
	}
	more, err := validateApiGoPageCount(page.Items, pageNumber, *page.Total)
	if err != nil {
		return false, err
	}
	if json.Unmarshal(page.Items, output) != nil {
		return false, ErrUnavailable
	}
	return more, nil
}

func validApiGoPageFields(page apiGoPage, pageNumber int) bool {
	return page.Total != nil && *page.Total >= 0 && page.Page != nil && *page.Page == pageNumber &&
		page.PageSize != nil && *page.PageSize == 100 && len(page.Items) != 0 && string(page.Items) != "null"
}

func validateApiGoPageCount(raw json.RawMessage, pageNumber, total int) (bool, error) {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || len(items) > 100 {
		return false, ErrUnavailable
	}
	seen := (pageNumber-1)*100 + len(items)
	if seen > total || seen < total && len(items) != 100 {
		return false, ErrUnavailable
	}
	return seen < total, nil
}

// Check 校验当前工作区与成员和 Key 列表读取权限。
func (c *ApiGoClient) Check(ctx context.Context) error {
	var workspace struct {
		ID string `json:"id"`
	}
	if err := c.request(ctx, http.MethodGet, "/v1/workspace", "", nil, &workspace); err != nil {
		return err
	}
	if workspace.ID != c.client.config.Scope {
		return ErrInvalid
	}
	if c.client.config.MemberID != "" {
		if err := c.checkMemberID(ctx, c.client.config.MemberID); err != nil {
			return err
		}
	} else {
		var members []apiGoMember
		if _, err := c.page(ctx, "/v1/members", 1, &members); err != nil {
			return err
		}
	}
	var keys []apiGoKey
	_, err := c.page(ctx, "/v1/api-keys", 1, &keys)
	return err
}

func (c *ApiGoClient) checkMemberID(ctx context.Context, id string) error {
	found := false
	for pageNumber := 1; pageNumber <= 1000; pageNumber++ {
		var members []apiGoMember
		more, err := c.page(ctx, "/v1/members", pageNumber, &members)
		if err != nil {
			return err
		}
		found, err = matchApiGoMemberID(members, id, found)
		if err != nil {
			return err
		}
		if !more {
			if !found {
				return ErrInvalid
			}
			return nil
		}
	}
	return ErrUnavailable
}

func matchApiGoMemberID(members []apiGoMember, id string, found bool) (bool, error) {
	for _, member := range members {
		if member.ID != id {
			continue
		}
		if found || member.Status != "active" || !validNativeID(member.UserID) {
			return false, ErrInvalid
		}
		found = true
	}
	return found, nil
}

// ResolveMember 以邮箱查找唯一且有效的工作区成员。
func (c *ApiGoClient) ResolveMember(ctx context.Context, email string) (string, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return "", ErrInvalid
	}
	found := ""
	for pageNumber := 1; pageNumber <= 1000; pageNumber++ {
		var members []apiGoMember
		more, err := c.page(ctx, "/v1/members", pageNumber, &members)
		if err != nil {
			return "", err
		}
		found, err = matchApiGoMembers(members, email, found)
		if err != nil {
			return "", err
		}
		if !more {
			if found == "" {
				return "", ErrNotFound
			}
			return found, nil
		}
	}
	return "", ErrUnavailable
}

func matchApiGoMembers(members []apiGoMember, email, found string) (string, error) {
	for _, member := range members {
		if member.Status != "active" || !strings.EqualFold(strings.TrimSpace(member.Email), email) {
			continue
		}
		if !validNativeID(member.ID) || !validNativeID(member.UserID) {
			return "", ErrUnavailable
		}
		if found != "" {
			return "", ErrAmbiguous
		}
		found = member.ID
	}
	return found, nil
}

// Find 按稳定名称查找工作区密钥并验证成员归属。
func (c *ApiGoClient) Find(ctx context.Context, label string) (Key, error) {
	if !validApiGoLabel(label) {
		return Key{}, ErrInvalid
	}
	var found Key
	for pageNumber := 1; pageNumber <= 1000; pageNumber++ {
		var keys []apiGoKey
		more, err := c.page(ctx, "/v1/api-keys", pageNumber, &keys)
		if err != nil {
			return Key{}, err
		}
		found, err = matchApiGoKeys(keys, label, c.memberID, found)
		if err != nil {
			return Key{}, err
		}
		if !more {
			if found.ID == "" {
				return Key{}, ErrNotFound
			}
			return found, nil
		}
	}
	return Key{}, ErrUnavailable
}

func matchApiGoKeys(keys []apiGoKey, label, memberID string, found Key) (Key, error) {
	for _, item := range keys {
		if item.Name != label {
			continue
		}
		if !validNativeID(item.ID) || !validNativeID(item.MemberID) || (item.Status != "active" && item.Status != "disabled") {
			return Key{}, ErrUnavailable
		}
		if memberID != "" && item.MemberID != memberID || found.ID != "" {
			return Key{}, ErrAmbiguous
		}
		found = Key{ID: item.ID, Enabled: item.Status == "active"}
	}
	return found, nil
}

func validApiGoLabel(label string) bool {
	return len(label) <= 64 && validNativeID(label)
}

// Create 以稳定请求号为绑定成员创建或重放同一推理密钥。
func (c *ApiGoClient) Create(ctx context.Context, label string) (Key, error) {
	if !validApiGoLabel(label) || !validNativeID(c.memberID) {
		return Key{}, ErrInvalid
	}
	body := map[string]any{"name": label, "member_id": c.memberID, "billing_type": "credit_balance"}
	var result struct {
		Key    apiGoKey `json:"key"`
		Secret string   `json:"full_secret"`
	}
	if err := c.request(ctx, http.MethodPost, "/v1/api-keys", label, body, &result); err != nil {
		return Key{}, err
	}
	if !validNativeID(result.Key.ID) || result.Key.MemberID != c.memberID ||
		result.Key.Name != label || result.Key.Status != "active" || strings.TrimSpace(result.Secret) == "" {
		return Key{}, ErrOutcomeUnknown
	}
	return Key{ID: result.Key.ID, Secret: result.Secret, Enabled: true}, nil
}

// SetEnabled 停用工作区内指定密钥。
func (c *ApiGoClient) SetEnabled(ctx context.Context, id string, enabled bool) error {
	if enabled || !validNativeID(id) {
		return ErrInvalid
	}
	hash := sha256.Sum256([]byte(id))
	requestID := fmt.Sprintf("fu-disable-%x", hash[:16])
	var result apiGoKey
	if err := c.request(ctx, http.MethodPost, "/v1/api-keys/"+url.PathEscape(id)+"/disable", requestID, nil, &result); err != nil {
		return err
	}
	if result.ID != id || result.Status != "disabled" {
		return ErrOutcomeUnknown
	}
	return nil
}
