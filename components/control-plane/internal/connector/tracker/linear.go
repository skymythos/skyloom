package trackerconnector

import (
	"bytes"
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
	linearDefaultBaseURL    = "https://linear.app"
	linearDefaultAPIBaseURL = "https://api.linear.app/graphql"
	// linearIssueQuery 是唯一允许访问的 Linear GraphQL 查询；issue(id: KEY-N)
	// 直接接受 Linear 的 identifier 简写，description 供后续需求快照使用。
	linearIssueQuery = `query Issue($key: String!) { issue(id: $key) { identifier title url description state { name } team { key } } }`
	// remoteResponseLimit 限制单次 Issue 响应体，防止异常/恶意响应耗尽内存。
	remoteResponseLimit   = 4 << 20
	issueTitleLimit       = 512
	issueDescriptionLimit = 256 << 10
	issueStateLimit       = 128
	workspaceLimit        = 64
)

var (
	// issueKeyPattern 匹配 Linear issue identifier，例如 ENG-123；
	// team key 至少两个字符，与 Linear 要求一致。
	issueKeyPattern  = regexp.MustCompile(`^[A-Z][A-Z0-9]+-[0-9]+$`)
	teamKeyPattern   = regexp.MustCompile(`^[A-Z][A-Z0-9]+$`)
	workspacePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// LinearProvider 实现 Linear GraphQL（个人 API key）provider 适配器。
type LinearProvider struct {
	client HTTPClient
}

// NewLinearProvider 创建 Linear 适配器；client 为 nil 时使用包内默认客户端
// （15 秒超时），测试应注入 httptest.Server.Client()。
func NewLinearProvider(client HTTPClient) *LinearProvider {
	if client == nil {
		client = defaultHTTPClient()
	}
	return &LinearProvider{client: client}
}

// ID 返回 "linear"。
func (*LinearProvider) ID() Provider { return ProviderLinear }

// DefaultBaseURL 返回 Linear SaaS web 站点。
func (*LinearProvider) DefaultBaseURL() string { return linearDefaultBaseURL }

// DefaultAPIBaseURL 返回 Linear GraphQL 端点。
func (*LinearProvider) DefaultAPIBaseURL() string { return linearDefaultAPIBaseURL }

// ValidateIssueURL 校验 issue URL 并返回 key 与去掉 slug 的 canonical URL。
// 仅接受 https、与 connector.BaseURL 同 authority（含端口）、路径形如
// /<workspace>/issue/<KEY-N>[/<slug>] 的 URL；userinfo/query/fragment、
// 外部 host、非法 key 都返回 ErrInvalid。
func (*LinearProvider) ValidateIssueURL(connector Connector, rawURL string) (string, string, error) {
	reference, err := parseLinearIssueURL(connector.BaseURL, rawURL)
	if err != nil {
		return "", "", err
	}
	return reference.key, reference.canonicalURL, nil
}

// linearIssueReference 是 Issue URL 的解析结果；workspace 用于 provider 未
// 返回 team key 时填充 Repository，canonicalURL 用于响应缺失合法 URL 时回退。
type linearIssueReference struct {
	workspace    string
	key          string
	canonicalURL string
}

// parseLinearIssueURL 解析并规范化 Issue URL。baseURL 为部署级站点地址，
// 允许带 base path（自建/代理域），但其 authority 必须与 URL 完全一致；
// 路径必须恰好是 /<workspace>/issue/<KEY-N>[/<slug>]，slug 不进入 canonical。
func parseLinearIssueURL(baseURL, rawURL string) (linearIssueReference, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return linearIssueReference{}, ErrInvalid
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return linearIssueReference{}, ErrInvalid
	}
	if !validIssueURL(parsed, base) {
		return linearIssueReference{}, ErrInvalid
	}
	basePath := strings.Trim(base.Path, "/")
	parts, err := splitIssuePath(basePath, parsed.Path)
	if err != nil || !validIssueParts(parts) {
		return linearIssueReference{}, ErrInvalid
	}
	canonicalPath := canonicalIssuePath(basePath, parts)
	canonical := (&url.URL{Scheme: "https", Host: base.Host, Path: canonicalPath}).String()
	return linearIssueReference{workspace: parts[0], key: parts[2], canonicalURL: canonical}, nil
}

// validIssueURL 要求 issue URL 与站点 URL 都是无 userinfo 的 https 绝对 URL，
// issue URL 不含 query/fragment，且两者 authority 完全一致（含端口）。
func validIssueURL(parsed, base *url.URL) bool {
	if !validHTTPSAuthorityURL(parsed) || !validHTTPSAuthorityURL(base) {
		return false
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	return canonicalAuthority(parsed) == canonicalAuthority(base)
}

// validHTTPSAuthorityURL 只校验 scheme/host/userinfo，不限定路径，供 issue URL
// 与站点 URL 共用的基础形态检查。
func validHTTPSAuthorityURL(parsed *url.URL) bool {
	return parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil
}

// splitIssuePath 去掉站点 base path 后按 "/" 拆分，要求恰好 3（无 slug）或
// 4（带 slug）段；base path 不匹配时返回 ErrInvalid。
func splitIssuePath(basePath, rawPath string) ([]string, error) {
	path := strings.Trim(rawPath, "/")
	if basePath != "" {
		if !strings.HasPrefix(path, basePath+"/") {
			return nil, ErrInvalid
		}
		path = strings.TrimPrefix(path, basePath+"/")
	}
	parts := strings.Split(path, "/")
	if len(parts) != 3 && len(parts) != 4 {
		return nil, ErrInvalid
	}
	return parts, nil
}

// validIssueParts 校验 workspace 段、issue 段与 issue key；slug 段不能为空或
// 路径穿越片段。
func validIssueParts(parts []string) bool {
	if !validWorkspace(parts[0]) || parts[1] != "issue" || !issueKeyPattern.MatchString(parts[2]) {
		return false
	}
	if len(parts) == 4 {
		return parts[3] != "" && parts[3] != "." && parts[3] != ".."
	}
	return true
}

// canonicalIssuePath 用已验证的 workspace/key 重建 canonical 路径（丢弃 slug）。
func canonicalIssuePath(basePath string, parts []string) string {
	value := "/" + parts[0] + "/issue/" + parts[2]
	if basePath != "" {
		value = "/" + basePath + value
	}
	return value
}

// validWorkspace 校验 Linear workspace slug：字母或数字开头，可含 . _ -；
// 拒绝 ".", ".." 等路径穿越片段。
func validWorkspace(value string) bool {
	return len(value) <= workspaceLimit && value != "." && value != ".." && workspacePattern.MatchString(value)
}

// GetIssue 通过 Linear GraphQL 读取 issue 元数据。
//
// 输入：credential.BaseURL 必须与 issueURL 站点一致，credential.APIBaseURL
//
//	为 GraphQL 端点（空时用默认端点），credential.Secret 为个人 API key。
//
// 输出：映射后的 RemoteIssue；HTTP 401/403 → ErrRemoteUnauthorized，
//
//	其他非 200/非法 JSON/GraphQL errors/超限 → ErrRemoteUnavailable，
//	Issue 不存在 → ErrRemoteIssueNotFound。
//
// 边界：请求只发往已配置的 API 端点；响应体最多读取 4MiB。
func (p *LinearProvider) GetIssue(ctx context.Context, credential ResolvedCredential, issueURL string) (RemoteIssue, error) {
	request, reference, err := newLinearIssueRequest(ctx, credential, issueURL)
	if err != nil {
		return RemoteIssue{}, err
	}
	response, err := p.client.Do(request)
	if err != nil {
		return RemoteIssue{}, fmt.Errorf("%w: %w", ErrRemoteUnavailable, err)
	}
	defer func() { _ = response.Body.Close() }()
	if err = checkLinearResponseStatus(response); err != nil {
		return RemoteIssue{}, err
	}
	payload, err := decodeLinearIssueResponse(response.Body)
	if err != nil {
		return RemoteIssue{}, err
	}
	return mapLinearIssue(credential, reference, payload)
}

// newLinearIssueRequest 组装 GraphQL POST：只发往 https API 端点，使用个人
// API key 原样作为 Authorization（Linear 不使用 Bearer 前缀）。
func newLinearIssueRequest(ctx context.Context, credential ResolvedCredential, issueURL string) (*http.Request, linearIssueReference, error) {
	if credential.Secret == "" {
		return nil, linearIssueReference{}, ErrSecretUnavailable
	}
	reference, err := parseLinearIssueURL(credential.BaseURL, issueURL)
	if err != nil {
		return nil, linearIssueReference{}, err
	}
	endpoint := credential.APIBaseURL
	if endpoint == "" {
		endpoint = linearDefaultAPIBaseURL
	}
	if !validAPIScheme(endpoint) {
		return nil, linearIssueReference{}, ErrInvalid
	}
	body, err := json.Marshal(linearGraphQLRequest{Query: linearIssueQuery, Variables: map[string]string{"key": reference.key}})
	if err != nil {
		return nil, linearIssueReference{}, ErrInvalid
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, linearIssueReference{}, ErrInvalid
	}
	request.Header.Set("Authorization", credential.Secret)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	return request, reference, nil
}

// validAPIScheme 要求 API 端点是 https 绝对 URL；http.NewRequest 的宽松解析
// 不足以阻止管理员误配明文端点。
func validAPIScheme(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	return err == nil && parsed.Scheme == "https" && parsed.Host != ""
}

// checkLinearResponseStatus 把 HTTP 状态映射为包内错误：401/403 表示凭据被
// 拒绝，其余非 200 视为远端不可用。
func checkLinearResponseStatus(response *http.Response) error {
	switch {
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return ErrRemoteUnauthorized
	case response.StatusCode != http.StatusOK:
		return fmt.Errorf("%w: remote returned %s", ErrRemoteUnavailable, response.Status)
	default:
		return nil
	}
}

// linearGraphQLRequest 是 Linear GraphQL POST body；variables.key 使用
// KEY-N 简写而不是 UUID。
type linearGraphQLRequest struct {
	Query     string            `json:"query"`
	Variables map[string]string `json:"variables"`
}

// linearIssueNode 只声明查询用到的字段；Linear 返回的额外字段被忽略。
type linearIssueNode struct {
	Identifier  string `json:"identifier"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
	State       *struct {
		Name string `json:"name"`
	} `json:"state"`
	Team *struct {
		Key string `json:"key"`
	} `json:"team"`
}

// linearGraphQLResponse 是 Linear 响应外壳；errors 非空或 issue 为空分别在
// adapter 层映射为 ErrRemoteUnavailable/ErrRemoteIssueNotFound。
type linearGraphQLResponse struct {
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
	Data struct {
		Issue *linearIssueNode `json:"issue"`
	} `json:"data"`
}

// decodeLinearIssueResponse 读取并解析响应体：超限、读取失败或非法 JSON
// 统一映射为 ErrRemoteUnavailable。
func decodeLinearIssueResponse(body io.Reader) (linearGraphQLResponse, error) {
	var payload linearGraphQLResponse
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

// linearIssueFields 是校验后的响应字段，避免把未校验值直接写进 RemoteIssue。
type linearIssueFields struct {
	identifier  string
	title       string
	description string
	state       string
	repository  string
	webURL      string
}

// mapLinearIssue 校验 GraphQL 错误与缺省后把 Issue 映射为 RemoteIssue。
func mapLinearIssue(credential ResolvedCredential, reference linearIssueReference, payload linearGraphQLResponse) (RemoteIssue, error) {
	if len(payload.Errors) > 0 {
		return RemoteIssue{}, fmt.Errorf("%w: provider returned GraphQL errors", ErrRemoteUnavailable)
	}
	issue := payload.Data.Issue
	if issue == nil {
		return RemoteIssue{}, ErrRemoteIssueNotFound
	}
	fields, err := linearFieldsForIssue(issue, reference)
	if err != nil {
		return RemoteIssue{}, err
	}
	return RemoteIssue{
		ConnectorID: credential.ConnectorID,
		Provider:    providerOr(credential, ProviderLinear),
		Repository:  fields.repository,
		Key:         fields.identifier,
		Title:       fields.title,
		WebURL:      fields.webURL,
		State:       fields.state,
		Description: fields.description,
	}, nil
}

// linearFieldsForIssue 校验 identifier/title/description 的形态与长度，并组合
// state/repository/webURL 的降级规则；identifier 必须与 URL key 一致，避免
// URL 与内容错配。
func linearFieldsForIssue(issue *linearIssueNode, reference linearIssueReference) (linearIssueFields, error) {
	identifier := strings.TrimSpace(issue.Identifier)
	if identifier != reference.key || !issueKeyPattern.MatchString(identifier) {
		return linearIssueFields{}, fmt.Errorf("%w: provider returned an invalid issue identifier", ErrRemoteUnavailable)
	}
	title := strings.TrimSpace(issue.Title)
	if title == "" || len(title) > issueTitleLimit {
		return linearIssueFields{}, fmt.Errorf("%w: provider returned an invalid issue title", ErrRemoteUnavailable)
	}
	description := strings.TrimSpace(issue.Description)
	if len(description) > issueDescriptionLimit {
		return linearIssueFields{}, fmt.Errorf("%w: provider returned an oversized issue description", ErrRemoteUnavailable)
	}
	state, err := linearIssueState(issue)
	if err != nil {
		return linearIssueFields{}, err
	}
	return linearIssueFields{
		identifier:  identifier,
		title:       title,
		description: description,
		state:       state,
		repository:  linearIssueRepository(issue, reference),
		webURL:      linearIssueWebURL(issue, reference),
	}, nil
}

// linearIssueState 返回 state.name；Linear 未返回 state 时留空，超长视为异常响应。
func linearIssueState(issue *linearIssueNode) (string, error) {
	if issue.State == nil {
		return "", nil
	}
	state := strings.TrimSpace(issue.State.Name)
	if len(state) > issueStateLimit {
		return "", fmt.Errorf("%w: provider returned an invalid issue state", ErrRemoteUnavailable)
	}
	return state, nil
}

// linearIssueRepository 优先使用 team key（例如 ENG），缺失时回退 workspace
// 段，保证 RemoteIssue.Repository 总有可用 subject。
func linearIssueRepository(issue *linearIssueNode, reference linearIssueReference) string {
	if issue.Team == nil {
		return reference.workspace
	}
	if teamKey := strings.TrimSpace(issue.Team.Key); teamKeyPattern.MatchString(teamKey) {
		return teamKey
	}
	return reference.workspace
}

// linearIssueWebURL 优先使用 provider 返回的合法 https url，否则回退 canonical
// URL，保证调用方拿到可展示链接。
func linearIssueWebURL(issue *linearIssueNode, reference linearIssueReference) string {
	webURL := strings.TrimSpace(issue.URL)
	if validHTTPSURL(webURL) {
		return webURL
	}
	return reference.canonicalURL
}

// validHTTPSURL 判断 provider 返回的 web URL 是否可安全展示：https、非空
// host、无 userinfo；不限制 host，因为 Linear 支持自定义工作区域名。
func validHTTPSURL(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil
}
