package agentconversationv1

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	agentbot "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

const OperationInboxList = "inbox.list"

// InboxQuery 按创建时间和稳定事项 ID 降序翻页；ItemIDs 用于批量跟踪原事项，不能与游标混用。
type InboxQuery struct {
	Source  string       `json:"source,omitempty"`
	Kind    string       `json:"kind,omitempty"`
	Limit   int          `json:"limit"`
	Before  *InboxCursor `json:"before,omitempty"`
	ItemIDs []string     `json:"itemIds,omitempty"`
}

type InboxCursor struct {
	CreatedAt time.Time `json:"createdAt"`
	ID        string    `json:"id"`
}

type InboxSourceRef struct {
	ResourceID     string `json:"resourceId"`
	ConversationID string `json:"conversationId"`
	TurnID         string `json:"turnId"`
}

// InboxFollowup 是原会话最新轮次的实时观察，不能由问题回答状态推断执行完成。
type InboxFollowup struct {
	TurnID         string `json:"turnId"`
	Status         string `json:"status"`
	Revision       uint64 `json:"revision"`
	FailureCode    string `json:"failureCode,omitempty"`
	FailureMessage string `json:"failureMessage,omitempty"`
}

type InboxNativeQuestion struct {
	ID      string   `json:"id"`
	Message string   `json:"message"`
	Options []string `json:"options,omitempty"`
}

// InboxItem 仅投影原问题或授权，不拥有新的执行状态；Proposal 沿用原动作协议。
type InboxItem struct {
	ID             string               `json:"id"`
	Source         string               `json:"source"`
	Kind           string               `json:"kind"`
	State          string               `json:"state"`
	Title          string               `json:"title"`
	Summary        string               `json:"summary"`
	CreatedAt      time.Time            `json:"createdAt"`
	SourceStatus   string               `json:"sourceStatus"`
	SourceRef      InboxSourceRef       `json:"sourceRef"`
	Question       *uq.Question         `json:"question,omitempty"`
	NativeQuestion *InboxNativeQuestion `json:"nativeQuestion,omitempty"`
	Proposal       json.RawMessage      `json:"proposal,omitempty"`
	Permission     *agentbot.Permission `json:"permission,omitempty"`
	Followup       InboxFollowup        `json:"followup"`
}

// InboxBatch 只证明本来源此次查询；HasMore 不表示跨存储快照完整。
type InboxBatch struct {
	Items           []InboxItem `json:"items"`
	HasMore         bool        `json:"hasMore"`
	SnapshotVersion string      `json:"snapshotVersion,omitempty"`
}

// Kinds 将过滤先应用到来源查询；异常终态不再进入 Inbox，保留 exception 参数校验以兼容旧请求。
func (q InboxQuery) Kinds() []string {
	if len(q.ItemIDs) == 0 && q.Kind != "" {
		if q.Kind == "exception" {
			return nil
		}
		return []string{q.Kind}
	}
	return []string{"question", "authorization"}
}

func (q InboxQuery) Includes(source, kind string) bool {
	if len(q.ItemIDs) > 0 {
		return true
	}
	return (q.Source == "" || q.Source == source) && (q.Kind == "" || q.Kind == kind)
}

// Valid 限制来源、类型、跟踪批量和游标输入；调用端仍须从已认证身份决定 Owner。
func (q InboxQuery) Valid() bool {
	if q.Limit < 1 || q.Limit > 100 || len(q.ItemIDs) > 50 {
		return false
	}
	if q.Before != nil && len(q.ItemIDs) > 0 {
		return false
	}
	if !q.validFilters() || !validInboxCursor(q.Before) {
		return false
	}
	for _, id := range q.ItemIDs {
		if !validInboxID(id) {
			return false
		}
	}
	return true
}

func (q InboxQuery) validFilters() bool {
	source := q.Source == "" || q.Source == "skybot" || q.Source == "assistant"
	kind := q.Kind == "" || q.Kind == "question" || q.Kind == "authorization" || q.Kind == "exception"
	return source && kind
}

func validInboxID(id string) bool { return strings.TrimSpace(id) == id && id != "" && len(id) <= 300 }
func validInboxCursor(cursor *InboxCursor) bool {
	if cursor == nil {
		return true
	}
	return !cursor.CreatedAt.IsZero() && validInboxID(cursor.ID)
}

// PageInbox 合并已按同一游标约束读取的来源；跟踪查询保留全部请求记录。
func PageInbox(items []InboxItem, q InboxQuery) InboxBatch {
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].ID > items[j].ID
		}
		return items[i].CreatedAt.After(items[j].CreatedAt)
	})
	more := len(q.ItemIDs) == 0 && len(items) > q.Limit
	if more {
		items = items[:q.Limit]
	}
	if items == nil {
		items = []InboxItem{}
	}
	return InboxBatch{Items: items, HasMore: more}
}
