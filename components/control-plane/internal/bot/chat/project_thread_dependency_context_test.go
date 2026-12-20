package workspaceagent_test

import (
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"strings"
	"testing"
)

func TestProjectDispatchPreservesDependencyIdentityAndInputBoundary(t *testing.T) {
	text := workspaceagent.ProjectDispatchText(workspaceagent.ProjectThreadDispatchRequest{Objective: "核对集成", Context: "允许原样准备已验收源码", AcceptanceCriteria: []string{"真实测试"}, Dependencies: []api.WorkItemDependency{{WorkItemID: "upstream", OperationRevision: 3, RequirementsRevision: 5, Condition: "delivery_accepted"}}})
	for _, required := range []string{"upstream", "operationRevision=3", "requirementsRevision=5", "delivery_accepted", "允许原样准备已验收源码", "不自动继承主工作树未提交改动", "输入缺失或版本不符时报告阻塞"} {
		if !strings.Contains(text, required) {
			t.Fatalf("dependency handoff missing %q", required)
		}
	}
	for _, required := range []string{"dependencies 只核验前置证据", "输入来源、交付版本、准备方式", "不能声称新副本天然包含上游实现"} {
		if !strings.Contains(workspaceagent.ProjectThreadPrompt, required) {
			t.Fatalf("main coordination missing %q", required)
		}
	}
}
