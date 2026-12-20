package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/platformmcp"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

// 真实 MCP 调用必须保留可恢复的业务类别；否则一次正常的 CAS 竞争会变成盲目重复派发。
func TestProjectThreadMCPBusinessFailureRecovery(t *testing.T) {
	t.Run("stale dispatch revision", func(t *testing.T) {
		f, store, q := newDispatchFixture(t)
		first, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
		if err != nil {
			t.Fatal(err)
		}
		callProjectRecoveryTool(t, f, "project_thread_dispatch__v1", map[string]any{
			"workItemId": q.WorkItemID, "operationRevision": 2, "expectedRevision": first.Revision + 99,
			"existingThreadId": first.ThreadID, "objective": "追加边界用例", "acceptanceCriteria": []string{"实际运行测试"},
		}, "tool_state_changed")
		q.OperationRevision = 2
		if _, err := store.GetDispatch(t.Context(), workspaceagent.DispatchID(f.principal, q)); !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Fatalf("rejected revision changed dispatch state: %v", err)
		}
	})
	t.Run("missing dispatch", func(t *testing.T) {
		f, _, q := newDispatchFixture(t)
		callProjectRecoveryTool(t, f, "project_thread_dispatch_get__v1", map[string]any{
			"workItemId": q.WorkItemID, "operationRevision": 2,
		}, "tool_resource_not_found")
	})
	t.Run("managed Thread cannot be started manually", func(t *testing.T) {
		f, _, _ := newDispatchFixture(t)
		f.repo.thread.WorkItemID = "managed-work"
		callProjectRecoveryTool(t, f, "project_thread_send__v1", map[string]any{
			"threadId": f.repo.thread.ID, "text": "追加要求",
		}, "tool_managed_work_requires_dispatch")
	})
	t.Run("invalid recall arguments", func(t *testing.T) {
		f, _, _ := newDispatchFixture(t)
		callProjectRecoveryTool(t, f, "project_work_recall__v1", map[string]any{
			"threadId": ".", "query": "personal-development", "limit": 12,
		}, "tool_invalid_arguments")
	})
}

func callProjectRecoveryTool(t *testing.T, f *threadToolFixture, name string, args map[string]any, code string) {
	t.Helper()
	tools, _, err := f.app.ProjectThreadToolsForTest(t.Context(), f.principal, f.turn)
	if err != nil {
		t.Fatal(err)
	}
	session, err := platformmcp.NewSession(t.Context(), f.turn.ID, f.turn.WorkspaceID, tools)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Errorf("close MCP session: %v", err)
		}
	})
	input, _ := json.Marshal(args)
	output, err := session.CallToolWithSourceID(t.Context(), name, input, "recovery-fixture-call")
	if err == nil || !strings.Contains(err.Error(), code) || len(output) != 0 {
		t.Fatalf("MCP error = %v, output = %s; want safe recovery class %s", err, output, code)
	}
}

// 工具目录暴露后若作用域失效，不能把真实资源缺失/无权访问变成对模型可见的资源存在信息。
func TestProjectThreadRecoveryStillRequiresCurrentScopeAuthorization(t *testing.T) {
	for _, failure := range []error{workspaceagent.ErrNotFound, workspaceagent.ErrForbidden, errors.New("tool_state_changed"), errors.New("admission_unknown private-token")} {
		t.Run(failure.Error(), func(t *testing.T) {
			f, _, q := newDispatchFixture(t)
			tools, _, err := f.app.ProjectThreadToolsForTest(t.Context(), f.principal, f.turn)
			if err != nil {
				t.Fatal(err)
			}
			session, err := platformmcp.NewSession(t.Context(), f.turn.ID, f.turn.WorkspaceID, tools)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = session.Close() })
			f.repo.bindingFailure = failure
			input, _ := json.Marshal(map[string]any{"workItemId": q.WorkItemID, "operationRevision": 2})
			output, err := session.CallTool(t.Context(), "project_thread_dispatch_get__v1", input)
			if !errors.Is(err, platformmcp.ErrToolCall) || len(output) != 0 {
				t.Fatalf("failed scope validation exposed resource recovery: %s, %v", output, err)
			}
		})
	}
}
