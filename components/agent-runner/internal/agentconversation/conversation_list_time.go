package agentconversation

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"

	"modernc.org/sqlite"
)

var conversationListTimeRegisterErr error

func init() {
	conversationListTimeRegisterErr = sqlite.RegisterDeterministicScalarFunction(
		"fusion_conversation_list_time",
		1,
		conversationListTime,
	)
}

func registerConversationListTime() error {
	return conversationListTimeRegisterErr
}

// conversationListTime 保留时区和纳秒精度；损坏文档返回 NULL，由同页总计统一拒绝。
// RFC3339 的四位年份对应秒数远小于 1<<62；正偏移固定宽度编码避免负秒的字典序反转。
func conversationListTime(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	var raw []byte
	switch value := args[0].(type) {
	case []byte:
		raw = value
	case string:
		raw = []byte(value)
	default:
		return nil, nil
	}
	updated, valid := decodeConversationListUpdatedAt(raw)
	if !valid {
		return nil, nil
	}
	return fmt.Sprintf("%019d.%09d", updated.Unix()+(1<<62), updated.Nanosecond()), nil
}

func decodeConversationListUpdatedAt(raw []byte) (time.Time, bool) {
	var metadata struct {
		UpdatedAt time.Time `json:"updatedAt"`
	}
	if json.Unmarshal(raw, &metadata) != nil {
		return time.Time{}, false
	}
	return metadata.UpdatedAt, true
}
