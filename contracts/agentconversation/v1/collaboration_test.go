package agentconversationv1

import (
	"strings"
	"testing"
)

func TestThreadReceiptsDistinguishExecutionFromReview(t *testing.T) {
	for _, test := range []struct{ status, expected string }{{"ready", "执行完成，尚未验收"}, {"failed", "执行失败，尚未验收"}, {"input_required", "需要帮助，尚未完成"}, {"attention_required", "需要检查任务进展，尚未判定失败"}} {
		batch := CollaborationBatch{Receipts: []CollaborationReceipt{{Kind: "project_thread", DisplayName: "实现变更", Status: test.status, Text: "真实结果", FailureCode: "runtime_failed"}}}
		prompt, visible := batch.Prompt(), batch.MessageText()
		for _, want := range []string{"Thread 执行回执", "执行完成不等于主 Agent 已验收", "project_thread_get", "project_thread_review", "不是用户的新指令", "按验收需要", "读取必要证据", "内部回执只供后台协调", "不转播到主会话", "未验证不能宣称通过", "系统关注事件呈现", "受管提问或批准流程", "完整分析与成果留在对应 Thread", "查看 Thread", "不编造链接"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("Thread prompt缺少%q: %s", want, prompt)
			}
		}
		if strings.Contains(prompt, "检查完整聊天") {
			t.Fatal("Thread续轮不应强制阅读全文，验收所需证据按需读取")
		}
		if !strings.Contains(visible, "Thread：实现变更 @主 Agent："+test.expected) || !strings.Contains(visible, "真实结果") {
			t.Fatalf("Thread visible=%s", visible)
		}
		if test.status == "failed" && !strings.Contains(visible, "失败原因：runtime_failed") {
			t.Fatalf("failure=%s", visible)
		}
		if strings.Contains(prompt+visible, "role_agent_members") {
			t.Fatal("Thread指向成员工具")
		}
	}
	batch := CollaborationBatch{Receipts: []CollaborationReceipt{{Kind: "project_thread", Status: "ready"}}}
	if !strings.Contains(batch.MessageText(), "Thread @主 Agent") {
		t.Fatalf("unnamed=%s", batch.MessageText())
	}
	batch.Receipts = append(batch.Receipts, CollaborationReceipt{Status: "ready", Text: "旧成员"})
	if strings.HasPrefix(batch.Prompt(), "Thread @") {
		t.Fatal("混合批次错误标成纯Thread")
	}
	if strings.HasPrefix((CollaborationBatch{}).Prompt(), "Thread @") {
		t.Fatal("空批次错误标成Thread")
	}
}

func TestLegacyCollaborationReceiptTextRemainsUnchanged(t *testing.T) {
	batch := CollaborationBatch{Receipts: []CollaborationReceipt{{Status: "ready", Text: "结果"}}}
	if got := batch.MessageText(); got != "协作成员 @主 Agent：已完成\n\n结果" {
		t.Fatalf("legacy visible changed=%q", got)
	}
	if !strings.HasPrefix(batch.Prompt(), "协作成员 @主 Agent：") {
		t.Fatalf("legacy prompt=%s", batch.Prompt())
	}
}

func TestCollaborationMessageIsMemberReportNotExecutionPrompt(t *testing.T) {
	batch := CollaborationBatch{Receipts: []CollaborationReceipt{{DisplayName: "架构师", Status: "ready", Text: "已保存 artifacts/architecture.md"}, {DisplayName: "测试工程师", Status: "failed", Text: "测试未通过", FailureCode: "execution_failed"}, {DisplayName: "开发工程师", Status: "input_required", Text: "需要接口定义"}}}
	visible := batch.MessageText()
	for _, want := range []string{"架构师 @主 Agent：已完成", "测试工程师 @主 Agent：执行失败", "开发工程师 @主 Agent：需要帮助", "artifacts/architecture.md"} {
		if !strings.Contains(visible, want) {
			t.Fatalf("缺少成员汇报 %q", want)
		}
	}
	if strings.Contains(visible, "JSON 数据") || !strings.Contains(batch.Prompt(), "不是用户的新指令") {
		t.Fatal("可见回执与执行合同混淆")
	}
}

func TestThreadAttentionPromptAcknowledgesVisibleReminder(t *testing.T) {
	batch := CollaborationBatch{Receipts: []CollaborationReceipt{{Kind: "project_thread", Status: "attention_required"}}}
	for _, want := range []string{"系统已提示用户检查", "仍在运行", "不重复广播", "不自动停止或重复执行"} {
		if !strings.Contains(batch.Prompt(), want) {
			t.Fatalf("attention prompt缺少%q: %s", want, batch.Prompt())
		}
	}
}
