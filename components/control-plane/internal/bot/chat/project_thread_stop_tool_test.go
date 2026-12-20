package workspaceagent_test

import (
	"encoding/json"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"testing"
)

// 派发、查询和停止均只操作持久意图；停止受理不应等待实际后台进程退出。
func TestProjectThreadStopToolUsesFrozenVersionAndIsIdempotent(t *testing.T) {
	f, _, _ := newDispatchFixture(t)
	raw, err := f.call(t, "project_thread_dispatch__v1", `{"workItemId":"stop-work","operationRevision":1,"objective":"核对流式","acceptanceCriteria":["覆盖异常"],"existingThreadId":"thread-a"}`, "start")
	if err != nil {
		t.Fatal(err)
	}
	var operation workspaceagent.ProjectThreadDispatchOperation
	if err = json.Unmarshal(raw, &operation); err != nil {
		t.Fatal(err)
	}
	arguments, _ := json.Marshal(map[string]any{"workItemId": operation.WorkItemID, "operationRevision": operation.OperationRevision, "expectedRevision": operation.Revision, "requestSha256": "stale"})
	if _, err = f.call(t, "project_thread_dispatch_stop__v1", string(arguments), "stale-stop"); err == nil {
		t.Fatalf("stale version stop=%v", err)
	}
	arguments, _ = json.Marshal(map[string]any{"workItemId": operation.WorkItemID, "operationRevision": operation.OperationRevision, "expectedRevision": operation.Revision, "requestSha256": operation.RequestSHA256})
	for range 2 {
		raw, err = f.call(t, "project_thread_dispatch_stop__v1", string(arguments), "stop-once")
		if err != nil {
			t.Fatal(err)
		}
		var stopped workspaceagent.ProjectThreadDispatchOperation
		if json.Unmarshal(raw, &stopped) != nil || !stopped.CancelRequested || stopped.Phase != "cancel_requested" {
			t.Fatalf("stop must be pending, not fabricated exit: %s", raw)
		}
	}
	if _, err = f.call(t, "project_thread_dispatch_stop__v1", `{"workItemId":"stop-work","operationRevision":1,"expectedRevision":1,"requestSha256":"x","workspaceId":"foreign"}`, "foreign"); err == nil {
		t.Fatal("scope override accepted")
	}
}
