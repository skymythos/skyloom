package dingtalk

import (
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestAgentRunTextAndUnsupportedInteractions(t *testing.T) {
	reply := imgateway.Reply{Text: "执行结果", View: &imgateway.ConversationView{AgentRun: &imgateway.AgentRunView{Terminal: true, Flow: "工作流", StatusText: "已完成", Notice: "完成通知"}}}
	text, err := replyText(reply)
	if err != nil || text != "执行结果\n工作流\n已完成\n完成通知" {
		t.Fatalf("text=%q err=%v", text, err)
	}
	views := []*imgateway.ConversationView{
		{AgentRun: &imgateway.AgentRunView{Waits: []imgateway.AgentRunWaitView{{ID: "approval"}}}},
		{Control: &imgateway.SessionControlView{}},
		{Question: &imgateway.UserQuestionView{}},
		{AgentRun: &imgateway.AgentRunView{}, Control: &imgateway.SessionControlView{}},
	}
	for _, view := range views {
		reply.View = view
		if _, err := replyText(reply); !errors.Is(err, imgateway.ErrInvalid) {
			t.Fatalf("view=%+v err=%v", view, err)
		}
	}
}
