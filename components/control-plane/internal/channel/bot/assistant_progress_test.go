package botchannel

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestAssistantProgressPublishesFirstBodyAndActivityChangesImmediately(t *testing.T) {
	store, backend, sender := newEngineFakes()
	engine := testEngine(t, store, backend, sender)
	job := testJob("live-progress", "查看对象")
	input := Input{ReplyID: "reply", IdempotencyKey: "turn"}
	if err := engine.prepareProgress(t.Context(), *job, Session{Mode: "assistant"}, &input); err != nil {
		t.Fatal(err)
	}
	view := &imgateway.AssistantTurnView{TurnID: "turn", Version: 2, State: "running", Insights: &imgateway.AssistantInsights{Activities: []imgateway.AssistantActivityView{{ID: "model", State: "started"}}}}
	publish := func(text string, want int) {
		t.Helper()
		if err := input.ProgressSnapshot(t.Context(), text, PlatformAuthority{}, view); err != nil {
			t.Fatal(err)
		}
		if len(store.progress) != want {
			t.Fatalf("published=%d want=%d text=%q", len(store.progress), want, text)
		}
	}
	publish("正在处理…", 2)
	publish("第一段真实正文", 3)
	view.Version++
	publish("第一段真实正文继续", 3)
	view.Insights.Activities = append(view.Insights.Activities, imgateway.AssistantActivityView{ID: "tool", State: "started"})
	publish("第一段真实正文", 4)
	view.Insights.Activities[1].State = "completed"
	publish("第一段真实正文", 5)
}
