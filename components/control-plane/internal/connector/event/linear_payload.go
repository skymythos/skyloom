package connevent

import (
	"encoding/json"
	"strings"
	"time"
)

// linearPayload 是归一化实际用到的 Linear webhook payload 子集。Linear 会持续新增
// 字段，解码不拒绝未知字段；未单独处理 resource 只写入通用字段。
type linearPayload struct {
	Action           string       `json:"action"`
	Type             string       `json:"type"`
	Actor            linearPerson `json:"actor"`
	CreatedAt        string       `json:"createdAt"`
	URL              string       `json:"url"`
	WebhookTimestamp int64        `json:"webhookTimestamp"`
	Data             linearData   `json:"data"`
}

type linearPerson struct {
	Name string `json:"name"`
}

// linearData 是 payload.data 的并集：Issue/Comment/Project/Cycle/Document/IssueLabel
// 共用同一结构，按 resource 取各自字段。
type linearData struct {
	ID          string          `json:"id"`
	Identifier  string          `json:"identifier"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	URL         string          `json:"url"`
	State       *linearState    `json:"state"`
	Team        *linearTeam     `json:"team"`
	Assignee    *linearPerson   `json:"assignee"`
	Issue       *linearIssueRef `json:"issue"`
	Body        string          `json:"body"`
	Name        string          `json:"name"`
	Number      int             `json:"number"`
}

// linearIssueRef 是 Comment 等实体引用的所属 Issue 摘要。
type linearIssueRef struct {
	Identifier string      `json:"identifier"`
	Title      string      `json:"title"`
	URL        string      `json:"url"`
	Team       *linearTeam `json:"team"`
}

type linearTeam struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// linearState 同时接受 Issue 的 state 对象（{"name":…}）与 Project 的 state 字符串
// （"planned"），避免同一 data 结构因资源类型不同而解码失败。
type linearState struct {
	Name string `json:"name"`
}

// UnmarshalJSON 兼容对象与字符串两种 state 形态；null 视为缺省。
func (s *linearState) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "null" {
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) {
		return json.Unmarshal(data, &s.Name)
	}
	type stateAlias linearState
	return json.Unmarshal(data, (*stateAlias)(s))
}

// occurredAt 返回事件时间：优先 payload.createdAt（ISO8601），其次
// webhookTimestamp（毫秒），都缺失时回退服务器时间，保证 OccurredAt 非零。
func (p linearPayload) occurredAt() time.Time {
	if parsed, ok := parseLinearTime(p.CreatedAt); ok {
		return parsed
	}
	if p.WebhookTimestamp > 0 {
		return time.UnixMilli(p.WebhookTimestamp).UTC()
	}
	return serverNow()
}

// subject 返回团队 key：优先 Issue 等实体上的 data.team.key，其次 Comment 引用
// 的 data.issue.team.key；没有团队上下文时返回空（订阅仍可匹配全部 subject）。
func (p linearPayload) subject() string {
	if p.Data.Team != nil && p.Data.Team.Key != "" {
		return p.Data.Team.Key
	}
	if p.Data.Issue != nil && p.Data.Issue.Team != nil {
		return p.Data.Issue.Team.Key
	}
	return ""
}

// data 生成扁平事件字段。action/resource/actor/url 对所有资源可用，其余字段按
// resource 裁剪；data 的键必须与 Catalog 中同一事件的 fields 名称一致。
func (p linearPayload) data(resource, action string) map[string]any {
	data := map[string]any{}
	putString(data, "action", action)
	putString(data, "resource", resource)
	putString(data, "actor", p.Actor.Name)
	putString(data, "url", p.URL)
	switch resource {
	case "issue":
		p.issueData(data)
	case "comment":
		p.commentData(data)
	case "project":
		p.projectData(data)
	case "cycle":
		p.cycleData(data)
	case "document":
		p.documentData(data)
	case "issuelabel":
		p.labelData(data)
	}
	return data
}

func (p linearPayload) issueData(data map[string]any) {
	putString(data, "issue_identifier", p.Data.Identifier)
	putString(data, "issue_title", truncateText(p.Data.Title, maxTextBytes))
	putString(data, "issue_url", p.Data.URL)
	if p.Data.State != nil {
		putString(data, "issue_state", p.Data.State.Name)
	}
	if p.Data.Team != nil {
		putString(data, "team", p.Data.Team.Key)
	}
	if p.Data.Assignee != nil {
		putString(data, "assignee", p.Data.Assignee.Name)
	}
	putString(data, "issue_description", truncateText(p.Data.Description, maxBodyBytes))
}

func (p linearPayload) commentData(data map[string]any) {
	if p.Data.Issue != nil {
		putString(data, "issue_identifier", p.Data.Issue.Identifier)
		putString(data, "issue_title", truncateText(p.Data.Issue.Title, maxTextBytes))
		putString(data, "issue_url", p.Data.Issue.URL)
	}
	putString(data, "comment_body", truncateText(p.Data.Body, maxBodyBytes))
}

func (p linearPayload) projectData(data map[string]any) {
	putString(data, "project_name", truncateText(p.Data.Name, maxTextBytes))
	if p.Data.State != nil {
		putString(data, "project_state", p.Data.State.Name)
	}
	putString(data, "project_url", p.Data.URL)
	putString(data, "project_description", truncateText(p.Data.Description, maxBodyBytes))
}

func (p linearPayload) cycleData(data map[string]any) {
	putString(data, "cycle_name", p.Data.Name)
	putNumber(data, "cycle_number", p.Data.Number)
}

func (p linearPayload) documentData(data map[string]any) {
	putString(data, "document_title", truncateText(p.Data.Title, maxTextBytes))
	putString(data, "document_url", p.Data.URL)
}

func (p linearPayload) labelData(data map[string]any) {
	putString(data, "label_name", p.Data.Name)
}

// parseLinearTime 解析 Linear createdAt 的 ISO8601/RFC3339 时间；空值或格式异常
// 返回 false，由调用方回退 webhookTimestamp 或服务器时间。
func parseLinearTime(value string) (time.Time, bool) {
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(value))
	if err != nil {
		return time.Time{}, false
	}
	return parsed.UTC(), true
}
