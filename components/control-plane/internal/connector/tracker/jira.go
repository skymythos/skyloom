package trackerconnector

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const (
	// jiraDefaultAPIBaseURL 是 Jira Cloud REST 的固定前缀；实际请求还需追加
	// 3LO 授权发现的 cloud id（api.atlassian.com/ex/jira/{cloudId}/rest/api/3）。
	jiraDefaultAPIBaseURL = "https://api.atlassian.com/ex/jira"
	// jiraBrowsePath 是 Jira issue 的 web 路径前缀。
	jiraBrowsePath = "/browse/"
	jiraIssuePath  = "/rest/api/3/issue/"
	// jiraDescriptionLimit 与 Linear 共用 issueDescriptionLimit 的语义：ADF 转换后
	// 超过上限视为异常响应，避免把超大正文写入需求快照。
	jiraTitleLimit      = 512
	jiraStateLimit      = 128
	jiraRepositoryLimit = 64
	jiraCloudIDLimit    = 128
)

// jiraCloudIDPattern 是 Atlassian cloud id 的形状（UUID 或等价 ID）。
var jiraCloudIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,127}$`)

// JiraProvider 实现 Jira Cloud REST v3 provider 适配器。凭据由部署级 OAuth 2.0
// (3LO) app + 每用户授权提供：Secret 是 access token，CloudID 决定 REST 基地址；
// 不收集个人 API token。
type JiraProvider struct {
	client     HTTPClient
	apiBaseURL string
}

// NewJiraProvider 创建 Jira 适配器；client 为 nil 时使用包内默认客户端
// （15 秒超时）。apiBaseURL 默认 api.atlassian.com/ex/jira，测试可指向 httptest。
func NewJiraProvider(client HTTPClient) *JiraProvider {
	return newJiraProvider(client, jiraDefaultAPIBaseURL)
}

func newJiraProvider(client HTTPClient, apiBaseURL string) *JiraProvider {
	if client == nil {
		client = defaultHTTPClient()
	}
	return &JiraProvider{client: client, apiBaseURL: strings.TrimRight(apiBaseURL, "/")}
}

// ID 返回 "jira"。
func (*JiraProvider) ID() Provider { return ProviderJira }

// DefaultBaseURL 返回空字符串：Jira 站点必须由部署管理员配置
// （https://<tenant>.atlassian.net），不设全局默认站点。
func (*JiraProvider) DefaultBaseURL() string { return "" }

// DefaultAPIBaseURL 返回 api.atlassian.com/ex/jira；Jira REST 的完整前缀由
// 授权的 cloud id 决定，所以这里只返回固定前缀。
func (*JiraProvider) DefaultAPIBaseURL() string { return jiraDefaultAPIBaseURL }

// ValidateIssueURL 校验 issue URL 并返回 key 与 /browse/<KEY-N> 的 canonical URL。
// 只接受 https、与 connector.BaseURL 同 authority（含端口）的 /browse/<KEY-N>，
// 或直接给 KEY-N（大小写敏感，必须匹配 [A-Z][A-Z0-9]+-[0-9]+）；
// 外部 host、http、userinfo、query/fragment、详情页等其它路径返回 ErrInvalid。
func (*JiraProvider) ValidateIssueURL(connector Connector, rawURL string) (string, string, error) {
	reference, err := parseJiraIssueURL(connector.BaseURL, rawURL)
	if err != nil {
		return "", "", err
	}
	return reference.key, reference.canonicalURL, nil
}

// jiraIssueReference 是 Jira Issue URL 的解析结果。
type jiraIssueReference struct {
	key          string
	canonicalURL string
}

// parseJiraIssueURL 解析 Jira issue URL 或裸 KEY-N。baseURL 是部署级站点地址，
// 其 authority 必须与 URL 完全一致；canonical 统一为 <site>/browse/<KEY-N>。
func parseJiraIssueURL(baseURL, rawURL string) (jiraIssueReference, error) {
	value := strings.TrimSpace(rawURL)
	if value == "" || value != rawURL || len(value) > 512 {
		return jiraIssueReference{}, ErrInvalid
	}
	base, err := jiraSiteBase(baseURL)
	if err != nil {
		return jiraIssueReference{}, err
	}
	if issueKeyPattern.MatchString(value) {
		return jiraIssueReference{key: value, canonicalURL: jiraCanonicalURL(base, value)}, nil
	}
	key, err := jiraURLIssueKey(value, base)
	if err != nil {
		return jiraIssueReference{}, err
	}
	return jiraIssueReference{key: key, canonicalURL: jiraCanonicalURL(base, key)}, nil
}

// jiraURLIssueKey 解析站点内 issue URL 并取出 /browse/<KEY-N> 的 key。
func jiraURLIssueKey(value string, base *url.URL) (string, error) {
	parsed, err := url.Parse(value)
	if err != nil {
		return "", ErrInvalid
	}
	if err = validateJiraIssueURL(parsed, base); err != nil {
		return "", err
	}
	key, ok := jiraBrowseKey(parsed.Path)
	if !ok {
		return "", ErrInvalid
	}
	return key, nil
}

// validateJiraIssueURL 要求 issue URL 与站点都是无 userinfo 的 https 绝对
// URL、无 query/fragment 且 authority 完全一致。
func validateJiraIssueURL(parsed, base *url.URL) error {
	if !validHTTPSAuthorityURL(parsed) || !validHTTPSAuthorityURL(base) {
		return ErrInvalid
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" || canonicalAuthority(parsed) != canonicalAuthority(base) {
		return ErrInvalid
	}
	return nil
}

// jiraSiteBase 校验部署级 Jira 站点：https、非空 host、无 userinfo/query/fragment。
func jiraSiteBase(baseURL string) (*url.URL, error) {
	base, err := url.Parse(baseURL)
	if err != nil || !validHTTPSAuthorityURL(base) || base.RawQuery != "" || base.Fragment != "" {
		return nil, ErrInvalid
	}
	return base, nil
}

// jiraBrowseKey 从路径中取出 /browse/<KEY-N> 的 key；其它形状一律拒绝。
func jiraBrowseKey(path string) (string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 2 || parts[0] != "browse" || !issueKeyPattern.MatchString(parts[1]) {
		return "", false
	}
	return parts[1], true
}

// jiraCanonicalURL 用站点 authority 重建 issue 的 canonical web URL。
func jiraCanonicalURL(base *url.URL, key string) string {
	return (&url.URL{Scheme: "https", Host: base.Host, Path: jiraBrowsePath + key}).String()
}

// issueEndpoint 拼接 Jira REST issue 端点；cloud id 与 key 只由已校验字符组成，
// 这里仍用 PathEscape 防御异常 cloud id。
func (p *JiraProvider) issueEndpoint(cloudID, key string) string {
	return p.apiBaseURL + "/" + url.PathEscape(cloudID) + jiraIssuePath + url.PathEscape(key)
}

// GetIssue 通过 Jira Cloud REST v3 读取 issue 元数据。
//
// 输入：credential.BaseURL 为部署级站点，credential.CloudID 为 3LO 授权发现的
// cloud id，credential.Secret 为 access token；issueURL 为站点内 /browse/<KEY>
// 或裸 KEY。
// 输出：映射后的 RemoteIssue（description 由 ADF 转为 Markdown）。
// 失败：缺 cloud id/token 返回 ErrSecretUnavailable；URL 非法 ErrInvalid；
// HTTP 401/403 → ErrRemoteUnauthorized；404 → ErrRemoteIssueNotFound；
// 其它非 200/非法 JSON/超限 → ErrRemoteUnavailable。
// 边界：只读取 4MiB 响应；不访问任何未由部署配置的地址。
func (p *JiraProvider) GetIssue(ctx context.Context, credential ResolvedCredential, issueURL string) (RemoteIssue, error) {
	reference, err := parseJiraIssueURL(credential.BaseURL, issueURL)
	if err != nil {
		return RemoteIssue{}, err
	}
	if credential.Secret == "" {
		return RemoteIssue{}, ErrSecretUnavailable
	}
	cloudID := strings.TrimSpace(credential.CloudID)
	if !jiraCloudIDPattern.MatchString(cloudID) || len(cloudID) > jiraCloudIDLimit {
		return RemoteIssue{}, ErrSecretUnavailable
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, p.issueEndpoint(cloudID, reference.key), nil)
	if err != nil {
		return RemoteIssue{}, ErrInvalid
	}
	request.Header.Set("Authorization", "Bearer "+credential.Secret)
	request.Header.Set("Accept", "application/json")
	response, err := p.client.Do(request)
	if err != nil {
		return RemoteIssue{}, fmt.Errorf("%w: %w", ErrRemoteUnavailable, err)
	}
	defer func() { _ = response.Body.Close() }()
	if err = checkJiraResponseStatus(response); err != nil {
		return RemoteIssue{}, err
	}
	payload, err := decodeJiraIssue(response.Body)
	if err != nil {
		return RemoteIssue{}, err
	}
	return mapJiraIssue(credential, reference, payload)
}

// checkJiraResponseStatus 把 HTTP 状态映射为包内错误，与 Linear 的错误语义一致。
func checkJiraResponseStatus(response *http.Response) error {
	switch response.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrRemoteUnauthorized
	case http.StatusNotFound:
		return ErrRemoteIssueNotFound
	default:
		return fmt.Errorf("%w: remote returned %s", ErrRemoteUnavailable, response.Status)
	}
}

// jiraIssuePayload 只声明读取用到的字段；Jira 返回的其它字段被忽略。
type jiraIssuePayload struct {
	Key    string `json:"key"`
	Fields struct {
		Summary string `json:"summary"`
		Status  *struct {
			Name string `json:"name"`
		} `json:"status"`
		Description json.RawMessage `json:"description"`
		Project     *struct {
			Key string `json:"key"`
		} `json:"project"`
	} `json:"fields"`
}

// decodeJiraIssue 读取并解析响应体：超限、读取失败或非法 JSON 统一映射为
// ErrRemoteUnavailable。
func decodeJiraIssue(body io.Reader) (jiraIssuePayload, error) {
	var payload jiraIssuePayload
	raw, err := io.ReadAll(io.LimitReader(body, remoteResponseLimit+1))
	if err != nil {
		return payload, fmt.Errorf("%w: failed to read response", ErrRemoteUnavailable)
	}
	if len(raw) > remoteResponseLimit {
		return payload, fmt.Errorf("%w: response exceeded %d bytes", ErrRemoteUnavailable, remoteResponseLimit)
	}
	if err = json.Unmarshal(raw, &payload); err != nil {
		return payload, fmt.Errorf("%w: invalid response", ErrRemoteUnavailable)
	}
	return payload, nil
}

// jiraIssueFields 是校验后的响应字段，避免把未校验值直接写进 RemoteIssue。
type jiraIssueFields struct {
	key         string
	title       string
	description string
	state       string
	repository  string
	webURL      string
}

// mapJiraIssue 把校验后的响应映射为 RemoteIssue。
func mapJiraIssue(credential ResolvedCredential, reference jiraIssueReference, payload jiraIssuePayload) (RemoteIssue, error) {
	fields, err := jiraFieldsForIssue(payload, reference)
	if err != nil {
		return RemoteIssue{}, err
	}
	return RemoteIssue{
		ConnectorID: credential.ConnectorID,
		Provider:    providerOr(credential, ProviderJira),
		Repository:  fields.repository,
		Key:         fields.key,
		Title:       fields.title,
		WebURL:      fields.webURL,
		State:       fields.state,
		Description: fields.description,
	}, nil
}

// jiraFieldsForIssue 校验响应 key/title/state/description 的形态与长度；响应 key
// 必须与 URL key 一致（大小写敏感），避免 URL 与内容错配。
func jiraFieldsForIssue(payload jiraIssuePayload, reference jiraIssueReference) (jiraIssueFields, error) {
	key := strings.TrimSpace(payload.Key)
	if key != reference.key || !issueKeyPattern.MatchString(key) {
		return jiraIssueFields{}, fmt.Errorf("%w: provider returned an invalid issue key", ErrRemoteUnavailable)
	}
	title := strings.TrimSpace(payload.Fields.Summary)
	if title == "" || len(title) > jiraTitleLimit {
		return jiraIssueFields{}, fmt.Errorf("%w: provider returned an invalid issue title", ErrRemoteUnavailable)
	}
	state := ""
	if payload.Fields.Status != nil {
		state = strings.TrimSpace(payload.Fields.Status.Name)
		if len(state) > jiraStateLimit {
			return jiraIssueFields{}, fmt.Errorf("%w: provider returned an invalid issue state", ErrRemoteUnavailable)
		}
	}
	description, err := jiraDescription(payload.Fields.Description)
	if err != nil {
		return jiraIssueFields{}, err
	}
	return jiraIssueFields{
		key:         key,
		title:       title,
		description: description,
		state:       state,
		repository:  jiraRepository(payload, key),
		webURL:      reference.canonicalURL,
	}, nil
}

// jiraDescription 把 description 字段转成 Markdown：v3 默认是 ADF 文档，也兼容
// 旧格式字符串；空/null 返回空串，超限或无法解析视为异常响应。
func jiraDescription(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	if raw[0] == '"' {
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return "", fmt.Errorf("%w: invalid issue description", ErrRemoteUnavailable)
		}
		return sizeLimitedDescription(strings.TrimSpace(text))
	}
	var document any
	if err := json.Unmarshal(raw, &document); err != nil {
		return "", fmt.Errorf("%w: invalid issue description", ErrRemoteUnavailable)
	}
	return sizeLimitedDescription(adfToMarkdown(document))
}

// sizeLimitedDescription 校验转换后的正文长度。
func sizeLimitedDescription(value string) (string, error) {
	if len(value) > issueDescriptionLimit {
		return "", fmt.Errorf("%w: provider returned an oversized issue description", ErrRemoteUnavailable)
	}
	return value, nil
}

// jiraRepository 优先使用 fields.project.key，缺失时回退 issue key 前缀
// （例如 PROJ-123 → PROJ），保证 RemoteIssue.Repository 总有可用 subject。
func jiraRepository(payload jiraIssuePayload, key string) string {
	if payload.Fields.Project != nil {
		if project := strings.TrimSpace(payload.Fields.Project.Key); len(project) <= jiraRepositoryLimit && teamKeyPattern.MatchString(project) {
			return project
		}
	}
	if prefix, _, ok := strings.Cut(key, "-"); ok && teamKeyPattern.MatchString(prefix) {
		return prefix
	}
	return ""
}

// providerOr 返回 credential 声明的 provider；直接调用适配器（未设置
// Selection.Provider）时回退到适配器自己的 provider。
func providerOr(credential ResolvedCredential, fallback Provider) Provider {
	if credential.Provider == "" {
		return fallback
	}
	return credential.Provider
}
