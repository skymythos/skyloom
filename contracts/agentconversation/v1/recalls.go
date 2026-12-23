package agentconversationv1

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

const OperationRecallTurnsList = "recall.turns.list"

// RecallTurnQuery 只查询已接受且冻结了指定员工身份的 Turn；owner 来自认证后的 Store。
// Cursor 是按创建时间和 Turn ID 倒序的扫描位置，权限过滤后的空页仍可继续。
type RecallTurnQuery struct {
	WorkspaceID string `json:"workspaceId"`
	EmployeeID  string `json:"employeeId"`
	Cursor      string `json:"cursor,omitempty"`
	Limit       int    `json:"limit"`
}

// RecallTurn 是召回审计需要的最小持久化投影，不含模型凭据、Skill 文件或其他指令。
// Sources 仅允许员工身份、经验及群上下文授权绑定；正文不能进入通用遥测。
type RecallTurn struct {
	WorkspaceID                  string              `json:"workspaceId"`
	ProjectID                    string              `json:"projectId,omitempty"`
	ConversationID               string              `json:"conversationId"`
	ThreadID                     string              `json:"threadId,omitempty"`
	TurnID                       string              `json:"turnId"`
	Query                        string              `json:"query"`
	CreatedAt                    time.Time           `json:"createdAt"`
	PersonalMemorySnapshotID     string              `json:"personalMemorySnapshotId,omitempty"`
	PersonalMemorySnapshotSHA256 string              `json:"personalMemorySnapshotSha256,omitempty"`
	Sources                      []InstructionSource `json:"sources"`
}

type RecallTurnPage struct {
	Items      []RecallTurn `json:"items"`
	NextCursor string       `json:"nextCursor,omitempty"`
	HasMore    bool         `json:"hasMore"`
}

// RecallTurnCursor 表示最后扫描的 Turn，不绑定权限；读取端始终另行限制 owner/workspace/employee。
type RecallTurnCursor struct {
	CreatedAt time.Time `json:"createdAt"`
	TurnID    string    `json:"turnId"`
}

// ParseRecallTurnCursor 解析有界游标；空串表示第一页，非法输入返回错误，不退回第一页。
func ParseRecallTurnCursor(value string) (RecallTurnCursor, error) {
	var cursor RecallTurnCursor
	if value == "" {
		return cursor, nil
	}
	if len(value) > 1024 {
		return cursor, errors.New("invalid recall cursor")
	}
	payload, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return cursor, errors.New("invalid recall cursor")
	}
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&cursor) != nil || cursor.CreatedAt.IsZero() || cursor.TurnID == "" || len(cursor.TurnID) > 200 || strings.ContainsAny(cursor.TurnID, "/\\\x00\n\r") {
		return RecallTurnCursor{}, errors.New("invalid recall cursor")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return RecallTurnCursor{}, errors.New("invalid recall cursor")
	}
	return cursor, nil
}

// FormatRecallTurnCursor 为最后扫描项编码；零值用于第一页，输出空串。
func FormatRecallTurnCursor(cursor RecallTurnCursor) string {
	if cursor.CreatedAt.IsZero() || cursor.TurnID == "" {
		return ""
	}
	cursor.CreatedAt = cursor.CreatedAt.UTC()
	payload, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(payload)
}

// RecallInstructionSources 复制召回白名单字段；不返回 Skill 文件，群绑定只保留授权标识和版本。
// 例如 group_context_binding 的 Content/Name/Files 均丢弃；skill 来源整个丢弃。
func RecallInstructionSources(sources []InstructionSource) []InstructionSource {
	result := []InstructionSource{}
	for _, source := range sources {
		switch source.Kind {
		case "employee_identity", "employee_experience", "group_employee_experience":
			result = append(result, InstructionSource{Kind: source.Kind, ID: source.ID, Name: source.Name, Version: source.Version, Content: source.Content, Enabled: source.Enabled, Digest: source.Digest})
		case "group_context_binding":
			result = append(result, InstructionSource{Kind: source.Kind, ID: source.ID, Version: source.Version, Enabled: source.Enabled})
		}
	}
	return result
}
