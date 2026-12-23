package workspaceagent_test

import (
	"encoding/json"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectThreadCreateToolAcceptsDeepSeek(t *testing.T) {
	f := newThreadToolFixture(t)
	if _, err := f.call(t, "project_thread_create__v1", `{"title":"核验","objective":"执行独立工作","runtimeId":"deepseek"}`, "deepseek-create"); err != nil {
		t.Fatal(err)
	}
	request := f.repo.requests[len(f.repo.requests)-1]
	var input api.ThreadCreate
	if request.Operation != "project.thread.create" || json.Unmarshal(request.Value, &input) != nil || input.RuntimeID != "deepseek" {
		t.Fatalf("DeepSeek selection lost: %+v", request)
	}
}

func TestProjectThreadDispatchToolAcceptsDeepSeek(t *testing.T) {
	f, _, _ := newDispatchFixture(t, "deepseek")
	raw, err := f.call(t, "project_thread_dispatch__v1", `{"workItemId":"deepseek-work","operationRevision":1,"objective":"执行独立工作","acceptanceCriteria":["核对结果"],"runtimeId":"deepseek","existingThreadId":"thread-a"}`, "deepseek-dispatch")
	if err != nil {
		t.Fatal(err)
	}
	var operation workspaceagent.ProjectThreadDispatchOperation
	if json.Unmarshal(raw, &operation) != nil || operation.RuntimeID != "deepseek" || operation.WorkItemID != "deepseek-work" {
		t.Fatalf("DeepSeek dispatch lost: %s", raw)
	}
}

func TestProjectThreadCreateAndDispatchAcceptQwen(t *testing.T) {
	f := newThreadToolFixture(t)
	if _, err := f.call(t, "project_thread_create__v1", `{"title":"核验","objective":"执行独立工作","runtimeId":"qwen"}`, "qwen-create"); err != nil {
		t.Fatal(err)
	}
	request := f.repo.requests[len(f.repo.requests)-1]
	var input api.ThreadCreate
	if request.Operation != "project.thread.create" || json.Unmarshal(request.Value, &input) != nil || input.RuntimeID != "qwen" {
		t.Fatalf("Qwen selection lost: %+v", request)
	}
	fd, _, _ := newDispatchFixture(t, "qwen")
	raw, err := fd.call(t, "project_thread_dispatch__v1", `{"workItemId":"qwen-work","operationRevision":1,"objective":"执行独立工作","acceptanceCriteria":["核对结果"],"runtimeId":"qwen","existingThreadId":"thread-a"}`, "qwen-dispatch")
	if err != nil {
		t.Fatal(err)
	}
	var operation workspaceagent.ProjectThreadDispatchOperation
	if json.Unmarshal(raw, &operation) != nil || operation.RuntimeID != "qwen" || operation.WorkItemID != "qwen-work" {
		t.Fatalf("Qwen dispatch lost: %s", raw)
	}
}
