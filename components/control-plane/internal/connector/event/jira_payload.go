package connevent

import (
	"net/url"
	"regexp"
	"strings"
	"time"
)

// jiraIssueKeyPattern 匹配 Jira issue key，例如 PRJ-123；用于校验 payload 与 URL
// 推导，避免把任意字符串拼进 browse 地址。
var jiraIssueKeyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9]+-[0-9]+$`)

// jiraPayload 是归一化实际用到的 Jira admin webhook payload 子集。Jira 会持续新增
// 字段与事件，解码不拒绝未知字段；未单独处理的事件只写入通用字段。
type jiraPayload struct {
	Timestamp          int64          `json:"timestamp"`
	WebhookEvent       string         `json:"webhookEvent"`
	IssueEventTypeName string         `json:"issue_event_type_name"`
	User               jiraUser       `json:"user"`
	Issue              jiraIssue      `json:"issue"`
	Comment            jiraComment    `json:"comment"`
	Attachment         jiraAttachment `json:"attachment"`
	Project            jiraProject    `json:"project"`
}

type jiraUser struct {
	DisplayName string `json:"displayName"`
	Name        string `json:"name"`
}

type jiraIssue struct {
	Key    string `json:"key"`
	Self   string `json:"self"`
	Fields struct {
		Summary string      `json:"summary"`
		Project jiraProject `json:"project"`
		Status  struct {
			Name string `json:"name"`
		} `json:"status"`
	} `json:"fields"`
}

type jiraProject struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type jiraComment struct {
	ID     string   `json:"id"`
	Self   string   `json:"self"`
	Body   string   `json:"body"`
	Author jiraUser `json:"author"`
}

type jiraAttachment struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Self     string `json:"self"`
}

// occurredAt 返回事件时间：payload.timestamp（毫秒）优先，缺失时回退服务器时间，
// 保证事件队列拿到的 OccurredAt 永远非零。
func (p jiraPayload) occurredAt() time.Time {
	if parsed, ok := jiraTimestamp(p.Timestamp); ok {
		return parsed
	}
	return serverNow()
}

// subject 返回项目 key：优先 issue.fields.project.key，其次顶层 project.key；
// 缺失时返回空（订阅可按空 subject 匹配该 connector 的全部事件）。
func (p jiraPayload) subject() string {
	if key := strings.TrimSpace(p.Issue.Fields.Project.Key); key != "" {
		return key
	}
	return strings.TrimSpace(p.Project.Key)
}

// data 生成扁平事件字段。webhook_event/issue/project/user 对所有事件可用，评论与
// 附件事件追加各自字段；data 的键必须与 Catalog 中同一事件的 fields 名称一致。
func (p jiraPayload) data(event string) map[string]any {
	data := map[string]any{}
	putString(data, "webhook_event", p.WebhookEvent)
	putString(data, "issue_key", p.Issue.Key)
	putString(data, "issue_summary", truncateText(p.Issue.Fields.Summary, maxTextBytes))
	putString(data, "issue_status", p.Issue.Fields.Status.Name)
	putString(data, "issue_url", p.issueWebURL())
	if project := p.project(); project.Key != "" || project.Name != "" {
		putString(data, "project_key", project.Key)
		putString(data, "project_name", project.Name)
	}
	putString(data, "user", p.userName())
	switch {
	case strings.HasPrefix(event, "comment_"):
		putString(data, "comment_body", truncateText(p.Comment.Body, maxBodyBytes))
	case strings.HasPrefix(event, "attachment_"):
		putString(data, "attachment_name", p.Attachment.Filename)
		putString(data, "attachment_url", p.Attachment.Self)
	}
	return data
}

// project 返回 Issue 所属项目；部分项目级事件把 project 放在 payload 顶层。
func (p jiraPayload) project() jiraProject {
	if p.Issue.Fields.Project.Key != "" || p.Issue.Fields.Project.Name != "" {
		return p.Issue.Fields.Project
	}
	return p.Project
}

// userName 优先使用 Cloud 的 displayName，Server/旧字段回退到 name。
func (p jiraPayload) userName() string {
	if name := strings.TrimSpace(p.User.DisplayName); name != "" {
		return name
	}
	return strings.TrimSpace(p.User.Name)
}

// issueWebURL 从 payload.issue.self（REST API 地址）推导浏览地址：
// https://<site>/rest/api/3/issue/<id> → https://<site>/browse/<KEY>。
// self 非法、非 https 或 key 形状不符时返回空，不猜测站点地址。
func (p jiraPayload) issueWebURL() string {
	key := strings.TrimSpace(p.Issue.Key)
	if !jiraIssueKeyPattern.MatchString(key) {
		return ""
	}
	parsed, err := url.Parse(strings.TrimSpace(p.Issue.Self))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return ""
	}
	return "https://" + parsed.Host + "/browse/" + url.PathEscape(key)
}
