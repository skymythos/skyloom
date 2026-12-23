package agentconversationv1

// OperationConversationListPage 读取所有者空间内的有界会话目录；旧 list 操作保持完整读取合同。
const OperationConversationListPage = "list.page"

// MaxConversationListLimit 限制单次目录 RPC 的返回行数。
const MaxConversationListLimit = 100

// ConversationListQuery 在排序和分页前排除非个人目录会话；Offset 为零基偏移。
type ConversationListQuery struct {
	Offset      int      `json:"offset"`
	Limit       int      `json:"limit"`
	ExcludedIDs []string `json:"excludedIds,omitempty"`
	Archived    *bool    `json:"archived,omitempty"`
}

// Valid 校验分页范围，保证合并来源时 Offset+Limit 不溢出。
func (q ConversationListQuery) Valid() bool {
	return q.Offset >= 0 && q.Limit > 0 && q.Limit <= MaxConversationListLimit && q.Offset <= int(^uint(0)>>1)-q.Limit
}

// ConversationListPage 的 Total 为同一次读取快照、同过滤范围的完整目录计数。
type ConversationListPage struct {
	Items []Conversation `json:"items"`
	Total int            `json:"total"`
}
