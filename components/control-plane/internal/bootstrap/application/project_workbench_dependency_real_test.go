package application

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 继续真实自然目标，让主模型依据当前上游版本创建依赖工作，再回收交付并验收。
func runProjectDDependencyGoal(t *testing.T, w *dispatchRunnerWire, e *projectRealEvidence, reconcile func(context.Context) error) {
	t.Helper()
	if e.Workbench == nil {
		return
	}
	prerequisites := ""
	for _, item := range e.Workbench.Snapshot.WorkItems {
		prerequisites += fmt.Sprintf("\n- workItemId=%s, operationRevision=%d, requirementsRevision=%d，条件 delivery_accepted", item.ID, item.OperationRevision, item.RequirementsRevision)
	}
	goal := "继续新增一个独立的集成核对目标，需要可靠派发，设置它的 dependencies 明确依赖下面两个当前版本的交付已验收通过：" + prerequisites + "\n新 worktree 从 Git HEAD 建立，不会继承主工作树未提交的上游实现。请先核对这两个已验收版本的真实源码及交付证据，在派发 context 提供输入来源和准备方式；明确授权把已验收的 slug.go 与 totals.go 原样复制到新工作副本作为测试输入，不能重新实现或改动它们的内容。新增交付只包含 INTEGRATION.md，不改 go.mod 或现有测试。在独立工作副本实际运行 go test ./...，说明 NormalizeSlug 与 PositiveTotal 的集成结果 hello-team=7 和测试输出；给出可核对交付。主会话收到后核对交付证据并验收，将 INTEGRATION.md 集成回当前项目仓库。不要重新派发已有两个目标，不要提交、推送、PR或部署。"
	var submitted workspaceagent.ConversationDetail
	w.call(http.MethodPost, "send", map[string]any{"workspaceId": "workspace", "conversationId": w.parent.ID, "text": goal, "thinking": map[string]any{"configId": "thinking_level", "value": "off"}}, 202, &submitted)
	deadline := time.NewTimer(12 * time.Minute)
	defer deadline.Stop()
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		for _, err := range []error{w.runner.app.ReconcileProjectDispatches(t.Context()), reconcile(t.Context())} {
			if err != nil && !errors.Is(err, workspaceagent.ErrNotFound) {
				t.Fatalf("dependency coordinator: %v", err)
			}
		}
		observeProjectD(t, w, e, false)
		var detail workspaceagent.ConversationDetail
		w.call(http.MethodGet, "conversation-get?workspaceId=workspace&conversationId="+w.parent.ID, nil, 200, &detail)
		for _, turn := range detail.Turns {
			if turn.Status == workspaceagent.TurnFailed {
				t.Fatalf("dependency main failure: %s %s", turn.FailureCode, turn.FailureMessage)
			}
		}
		done := len(e.Workbench.Snapshot.Threads) == 3 && len(e.Workbench.Snapshot.WorkItems) == 3
		for _, thread := range e.Workbench.Snapshot.Threads {
			if thread.Overview == nil || thread.Overview.BoardColumn != "done" {
				done = false
			}
		}
		if len(detail.Turns) == 0 || detail.Turns[len(detail.Turns)-1].Status != workspaceagent.TurnSucceeded {
			done = false
		}
		if done {
			assertProjectDDependencies(t, e)
			assertProjectDDependencyInputs(t, w, e)
			for _, thread := range e.Workbench.Snapshot.Threads {
				child, err := w.runner.app.GetConversation(t.Context(), w.runner.owner, "workspace", thread.ID)
				if err != nil || len(child.Turns) != 1 {
					t.Fatalf("dependency work repeated: thread=%s turns=%d err=%v", thread.ID, len(child.Turns), err)
				}
			}
			document, err := os.ReadFile(filepath.Join(w.project.RootPath, "repositories", "contract-demo", "INTEGRATION.md"))
			if err != nil || strings.TrimSpace(string(document)) == "" {
				t.Fatalf("dependency delivery was not integrated: %v", err)
			}
			e.Parent = detail
			e.Threads = e.Workbench.Snapshot.Threads
			e.Operations, err = w.runner.app.ListProjectThreadDispatches(t.Context(), w.runner.owner, "workspace", w.project.ID, w.parent.ID)
			if err != nil {
				t.Fatal(err)
			}
			return
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatal("real dependency goal did not reach third accepted delivery")
		case <-t.Context().Done():
			t.Fatal("dependency goal cancelled")
		}
	}
}

func assertProjectDDependencies(t *testing.T, e *projectRealEvidence) {
	t.Helper()
	var bound *api.ProjectWorkItem
	for _, item := range e.Workbench.Snapshot.WorkItems {
		if len(item.Dependencies) == 2 {
			copy := item
			bound = &copy
		}
	}
	if bound == nil {
		t.Fatal("real model did not bind both prerequisite versions")
	}
	for _, dep := range bound.Dependencies {
		if dep.Condition != "delivery_accepted" || dep.State != "satisfied" || dep.DeliveryID == "" || dep.RequirementsRevision == 0 {
			t.Fatalf("unproven actual dependency: %+v", dep)
		}
	}
	snapshot := e.Workbench.Snapshot
	e.Workbench.DependencySnapshot = &snapshot
}
