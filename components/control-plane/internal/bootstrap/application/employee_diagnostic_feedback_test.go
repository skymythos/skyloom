package application

import (
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

const diagnosticFeedbackExecution = "0123456789abcdef0123456789abcdef"

func diagnosticFeedbackDetail(text string) workspaceagent.ConversationDetail {
	created := time.Date(2026, 11, 5, 1, 0, 0, 0, time.UTC)
	return workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{ID: "conversation", WorkspaceID: "workspace", UserID: "owner"},
		Messages:     []workspaceagent.Message{{ID: "original-message", TurnID: "feedback-turn", ConversationID: "conversation", Role: "user", Text: text, CreatedAt: created}},
		Turns:        []workspaceagent.Turn{{ID: "feedback-turn", MessageID: "original-message", ConversationID: "conversation", WorkspaceID: "workspace", UserID: "owner", Text: text, Status: workspaceagent.TurnSucceeded}},
	}
}

func TestDiagnosticUserValidationRequiresExactOriginalFirstLine(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, text string
		matched    bool
		supported  bool
	}{
		{name: "positive", text: "诊断验证通过 " + diagnosticFeedbackExecution, matched: true, supported: true},
		{name: "positive explanation", text: "诊断验证通过 " + diagnosticFeedbackExecution + "\n我已核对业务结果。", matched: true, supported: true},
		{name: "negative", text: "诊断验证不通过 " + diagnosticFeedbackExecution, matched: true},
		{name: "negative explanation", text: "诊断验证不通过 " + diagnosticFeedbackExecution + "\n结果不符。", matched: true},
		{name: "quoted", text: "> 诊断验证通过 " + diagnosticFeedbackExecution},
		{name: "fenced", text: "```text\n诊断验证通过 " + diagnosticFeedbackExecution + "\n```"},
		{name: "inline code", text: "`诊断验证通过 " + diagnosticFeedbackExecution + "`"},
		{name: "not first line", text: "请查看以下示例\n诊断验证通过 " + diagnosticFeedbackExecution},
		{name: "leading whitespace", text: " 诊断验证通过 " + diagnosticFeedbackExecution},
		{name: "trailing whitespace", text: "诊断验证通过 " + diagnosticFeedbackExecution + " "},
		{name: "double space", text: "诊断验证通过  " + diagnosticFeedbackExecution},
		{name: "same line explanation", text: "诊断验证通过 " + diagnosticFeedbackExecution + " 已核对"},
		{name: "other execution", text: "诊断验证通过 11111111111111111111111111111111"},
		{name: "natural language", text: "我认为结果正确，验证通过"},
	} {
		t.Run(test.name, func(t *testing.T) {
			detail := diagnosticFeedbackDetail(test.text)
			receipt, supported := diagnosticUserValidation(detail, diagnosticFeedbackExecution)
			if supported != test.supported || (receipt != "") != test.matched {
				t.Fatalf("unexpected receipt=%q supported=%v", receipt, supported)
			}
		})
	}
}

func TestDiagnosticUserValidationRejectsSyntheticOrUnboundMessages(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		mutate func(*workspaceagent.ConversationDetail)
	}{
		{name: "assistant", mutate: func(d *workspaceagent.ConversationDetail) { d.Messages[0].Role = "assistant" }},
		{name: "system", mutate: func(d *workspaceagent.ConversationDetail) { d.Messages[0].Role = "system" }},
		{name: "tool", mutate: func(d *workspaceagent.ConversationDetail) { d.Messages[0].Role = "tool" }},
		{name: "agent sender", mutate: func(d *workspaceagent.ConversationDetail) {
			d.Messages[0].Sender = &workspaceagent.MessageAgent{Kind: "agent"}
		}},
		{name: "no message id", mutate: func(d *workspaceagent.ConversationDetail) { d.Messages[0].ID = "" }},
		{name: "no turn id", mutate: func(d *workspaceagent.ConversationDetail) { d.Messages[0].TurnID = "" }},
		{name: "no timestamp", mutate: func(d *workspaceagent.ConversationDetail) { d.Messages[0].CreatedAt = time.Time{} }},
		{name: "missing turn", mutate: func(d *workspaceagent.ConversationDetail) { d.Turns = nil }},
		{name: "not original input", mutate: func(d *workspaceagent.ConversationDetail) { d.Turns[0].MessageID = "another-input" }},
		{name: "edited message", mutate: func(d *workspaceagent.ConversationDetail) { d.Turns[0].Text = "different original input" }},
		{name: "message conversation", mutate: func(d *workspaceagent.ConversationDetail) { d.Messages[0].ConversationID = "foreign" }},
		{name: "turn conversation", mutate: func(d *workspaceagent.ConversationDetail) { d.Turns[0].ConversationID = "foreign" }},
		{name: "turn workspace", mutate: func(d *workspaceagent.ConversationDetail) { d.Turns[0].WorkspaceID = "foreign" }},
		{name: "turn owner", mutate: func(d *workspaceagent.ConversationDetail) { d.Turns[0].UserID = "foreign" }},
		{name: "no conversation", mutate: func(d *workspaceagent.ConversationDetail) { d.Conversation.ID = "" }},
		{name: "no workspace", mutate: func(d *workspaceagent.ConversationDetail) { d.Conversation.WorkspaceID = "" }},
		{name: "no owner", mutate: func(d *workspaceagent.ConversationDetail) { d.Conversation.UserID = "" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			detail := diagnosticFeedbackDetail("诊断验证通过 " + diagnosticFeedbackExecution)
			test.mutate(&detail)
			if receipt, supported := diagnosticUserValidation(detail, diagnosticFeedbackExecution); receipt != "" || supported {
				t.Fatalf("untrusted message accepted: %q %v", receipt, supported)
			}
		})
	}
}

func TestDiagnosticUserValidationLatestOriginalFeedbackOverrides(t *testing.T) {
	t.Parallel()
	detail := diagnosticFeedbackDetail("诊断验证通过 " + diagnosticFeedbackExecution)
	negative := detail.Messages[0]
	negative.ID, negative.TurnID = "negative-message", "negative-turn"
	negative.Text = "诊断验证不通过 " + diagnosticFeedbackExecution
	negative.CreatedAt = negative.CreatedAt.Add(time.Minute)
	turn := detail.Turns[0]
	turn.ID, turn.MessageID, turn.Text = negative.TurnID, negative.ID, negative.Text
	// 原始数组无需按时间排序；最新否认也不能被较旧确认覆盖。
	detail.Messages = append([]workspaceagent.Message{negative}, detail.Messages...)
	detail.Turns = append(detail.Turns, turn)
	if receipt, supported := diagnosticUserValidation(detail, diagnosticFeedbackExecution); receipt != negative.ID || supported {
		t.Fatalf("latest negative ignored: %q %v", receipt, supported)
	}
	detail.Messages[0].Text = "诊断验证通过 " + diagnosticFeedbackExecution
	detail.Turns[1].Text = detail.Messages[0].Text
	detail.Turns[1].Status = workspaceagent.TurnRunning
	if receipt, supported := diagnosticUserValidation(detail, diagnosticFeedbackExecution); receipt != negative.ID || supported {
		t.Fatalf("nonterminal confirmation retained old approval: %q %v", receipt, supported)
	}
	for _, status := range []workspaceagent.TurnStatus{workspaceagent.TurnSucceeded, workspaceagent.TurnFailed, workspaceagent.TurnCanceled} {
		detail.Turns[1].Status = status
		if receipt, supported := diagnosticUserValidation(detail, diagnosticFeedbackExecution); receipt != negative.ID || !supported {
			t.Fatalf("terminal feedback rejected: %s %q %v", status, receipt, supported)
		}
	}
	// 同一时间使用原生序号；相同序号则以原始列表中较后的消息为准。
	detail.Messages[0].CreatedAt = detail.Messages[1].CreatedAt
	detail.Messages[0].Text, detail.Turns[1].Text = negative.Text, negative.Text
	detail.Messages[0].NativeSequence = 20
	detail.Messages[1].NativeSequence = 10
	if receipt, supported := diagnosticUserValidation(detail, diagnosticFeedbackExecution); receipt != negative.ID || supported {
		t.Fatalf("native ordering ignored: %q %v", receipt, supported)
	}
	detail.Messages[1].NativeSequence = 20
	if receipt, supported := diagnosticUserValidation(detail, diagnosticFeedbackExecution); receipt != "original-message" || !supported {
		t.Fatalf("original list ordering ignored: %q %v", receipt, supported)
	}
}

func TestDiagnosticUserValidationRejectsInvalidExecutionAndAbsentFeedback(t *testing.T) {
	t.Parallel()
	detail := diagnosticFeedbackDetail("诊断验证通过 " + diagnosticFeedbackExecution)
	for _, execution := range []string{"", "not-an-execution", "0123456789abcdef", diagnosticFeedbackExecution + "00", "0123456789ABCDEF0123456789ABCDEF"} {
		if receipt, supported := diagnosticUserValidation(detail, execution); receipt != "" || supported {
			t.Fatalf("invalid execution accepted: %q %q %v", execution, receipt, supported)
		}
	}
	detail.Messages = nil
	if receipt, supported := diagnosticUserValidation(detail, diagnosticFeedbackExecution); receipt != "" || supported {
		t.Fatalf("absent human confirmation accepted: %q %v", receipt, supported)
	}
}
