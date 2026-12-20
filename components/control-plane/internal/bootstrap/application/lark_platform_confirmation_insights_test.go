package application

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func confirmationInsightsTurn() *botchannel.AssistantTurn {
	return &botchannel.AssistantTurn{RequestID: "request", Pending: &botchannel.AssistantPreparedOperation{ID: "proposal", OperationID: "personalInstructionsSave"}}
}

func TestAssistantExpectedConfirmationCancellationOnlyMarksMatchingLastInvoke(t *testing.T) {
	t.Parallel()
	turn := confirmationInsightsTurn()
	original := &imgateway.AssistantInsights{Activities: []imgateway.AssistantActivityView{
		{ID: "old", Kind: "tool", Name: platformInvokeTool, State: "failed"},
		{ID: "real-failure", Kind: "tool", Name: "unrelated", State: "failed"},
		{ID: "pending", Kind: "tool", Name: platformInvokeTool, State: "failed"},
		{ID: "model", Kind: "model", Name: "model", State: "failed"},
	}}
	turn.Insights = original
	markAssistantAwaitingConfirmation(turn)
	states := []string{"failed", "failed", "awaiting_confirmation", "failed"}
	for index, state := range states {
		if turn.Insights.Activities[index].State != state {
			t.Fatalf("activities=%#v", turn.Insights.Activities)
		}
	}
	if original.Activities[2].State != "failed" {
		t.Fatal("changed prior immutable snapshot")
	}
	markAssistantAwaitingConfirmation(turn)
	if turn.Insights.Activities[0].State != "failed" {
		t.Fatal("repeated marking reclassified old failure")
	}
}

func TestConfirmedOperationAddsObservedWindowOnceWithoutHumanWait(t *testing.T) {
	t.Parallel()
	turn := confirmationInsightsTurn()
	elapsed, tools := int64(100), int64(40)
	turn.Insights = &imgateway.AssistantInsights{ElapsedMillis: &elapsed, ToolMillis: &tools}
	started := time.Unix(1000, 0)
	receipt := json.RawMessage(`{"status":"completed","httpStatus":200}`)
	observeConfirmedOperation(turn, receipt, started, started.Add(25*time.Millisecond))
	if *turn.Insights.ElapsedMillis != 125 || *turn.Insights.ToolMillis != 65 || elapsed != 100 || tools != 40 {
		t.Fatalf("totals=%#v", turn.Insights)
	}
	activity := turn.Insights.Activities[0]
	if activity.Name != "personalInstructionsSave" || activity.Kind != "tool" || activity.State != "completed" || *activity.ElapsedMillis != 25 || activity.ID != turn.ConfirmationObservationID {
		t.Fatalf("activity=%#v", activity)
	}
	// 即使活动被阶段合并重命名，持久标记仍阻止恢复重放重复统计。
	turn.Insights.Activities[0].ID = "phase-merged"
	observeConfirmedOperation(turn, receipt, started, started.Add(time.Hour))
	if len(turn.Insights.Activities) != 1 || *turn.Insights.ElapsedMillis != 125 || *turn.Insights.ToolMillis != 65 {
		t.Fatalf("replay counted twice: %#v", turn.Insights)
	}
}

func TestConfirmedOperationKeepsMissingTotalsAndBoundsActivities(t *testing.T) {
	t.Parallel()
	turn := confirmationInsightsTurn()
	turn.Insights = &imgateway.AssistantInsights{}
	for index := range 70 {
		turn.Insights.Activities = append(turn.Insights.Activities, imgateway.AssistantActivityView{ID: fmt.Sprint(index)})
	}
	started := time.Unix(1000, 0)
	observeConfirmedOperation(turn, json.RawMessage(`{"status":"accepted","httpStatus":202}`), started, started.Add(4*time.Millisecond))
	insights := turn.Insights
	if insights.ElapsedMillis != nil || insights.ToolMillis != nil || len(insights.Activities) != 64 {
		t.Fatalf("missing total or activity bound=%#v", insights)
	}
	last := insights.Activities[63]
	if last.State != "accepted" || last.ElapsedMillis == nil || *last.ElapsedMillis != 4 {
		t.Fatalf("activity=%#v", last)
	}
	withoutClock := confirmationInsightsTurn()
	observeConfirmedOperation(withoutClock, []byte(`{}`), time.Time{}, started)
	if withoutClock.Insights != nil || withoutClock.ConfirmationObservationID != "" {
		t.Fatal("created observation without actual window")
	}
}

func TestConfirmedOperationStatesKeepAcceptanceDistinctFromCompletion(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ receipt, want string }{
		{`{"status":"completed","httpStatus":200}`, "completed"},
		{`{"status":"completed","httpStatus":202}`, "accepted"},
		{`{"status":"accepted","httpStatus":202}`, "accepted"},
		{`{"status":"rejected","httpStatus":400}`, "rejected"},
		{`{"status":"forbidden","httpStatus":403}`, "rejected"},
		{`{"status":"unknown"}`, "unknown"},
		{`{"status":"in_progress"}`, "unknown"},
		{`malformed`, "unknown"},
	} {
		if got := confirmedOperationState([]byte(test.receipt)); got != test.want {
			t.Fatalf("receipt=%s got=%s want=%s", test.receipt, got, test.want)
		}
	}
}
