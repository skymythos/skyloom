package acpdriver

import (
	"encoding/json"
	"testing"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	acp "github.com/coder/acp-go-sdk"
)

// 验证实际协议 JSON 经 SDK 解码后保留完整快照，包含清空计划。
func TestPlanNotificationsPreserveReplacementSnapshots(t *testing.T) {
	var events []dagrun.Event
	driver := &Driver{config: Config{Emit: func(event dagrun.Event) { events = append(events, event) }}}
	updates := []string{
		`{"sessionId":"session-1","update":{"sessionUpdate":"plan","entries":[{"content":"检查实现","priority":"high","status":"pending"},{"content":"验证结果","priority":"medium","status":"pending"}]}}`,
		`{"sessionId":"session-1","update":{"sessionUpdate":"plan","entries":[{"content":"检查实现","priority":"high","status":"completed"}]}}`,
		`{"sessionId":"session-1","update":{"sessionUpdate":"plan","entries":[]}}`,
	}
	request := dagrun.StageRequest{TaskID: "task-1", Attempt: 2, Stage: dagrun.Stage{ID: "worknode-1"}}
	for _, raw := range updates {
		var notification acp.SessionNotification
		if err := json.Unmarshal([]byte(raw), &notification); err != nil {
			t.Fatal(err)
		}
		driver.handleUpdate(request, Adapter{RuntimeID: "codex", Version: "test"}, notification)
	}
	if len(events) != 3 {
		t.Fatalf("计划更新数量错误: %d", len(events))
	}
	for index, event := range events {
		if event.Type != "session.plan.updated" || event.SessionID != "session-1" || event.WorkNodeID != "worknode-1" || event.Attempt != 2 {
			t.Fatalf("计划更新丢失会话范围: %#v", event)
		}
		var payload struct {
			Entries []acp.PlanEntry `json:"entries"`
		}
		if err := json.Unmarshal(event.Data, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Entries == nil || len(payload.Entries) != 2-index {
			t.Fatalf("计划必须保留完整替换快照，包括空数组: %s", event.Data)
		}
		if index == 1 && (payload.Entries[0].Status != "completed" || payload.Entries[0].Content != "检查实现" || payload.Entries[0].Priority != "high") {
			t.Fatalf("计划条目信息丢失: %s", event.Data)
		}
	}
}
