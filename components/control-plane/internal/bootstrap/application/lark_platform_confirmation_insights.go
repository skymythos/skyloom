package application

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"

	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// markAssistantAwaitingConfirmation 仅修正已捕获提案对应的最后一个 invoke，保留其他真实失败。
func markAssistantAwaitingConfirmation(turn *botchannel.AssistantTurn) {
	if turn.Pending == nil || turn.Insights == nil {
		return
	}
	turn.Insights = assistantCloneInsights(turn.Insights)
	activities := turn.Insights.Activities
	for index := len(activities) - 1; index >= 0; index-- {
		activity := &activities[index]
		if activity.Kind != "tool" || !assistantInvokeActivity(activity.Name) {
			continue
		}
		if activity.State == "failed" {
			activity.State = "awaiting_confirmation"
		}
		return
	}
}

func assistantInvokeActivity(name string) bool {
	return name == platformInvokeTool || name == "platform_operation_invoke"
}

// observeConfirmedOperation 只累加实际执行窗口，不计等待确认时间；持久标记防止恢复重复计量。
// 总量缺失时保留未知，单项活动仍展示其实际测得耗时，不将缺失基数当成零。
func observeConfirmedOperation(turn *botchannel.AssistantTurn, receipt json.RawMessage, started, ended time.Time) {
	if turn.Pending == nil || started.IsZero() || ended.Before(started) {
		return
	}
	id := confirmedOperationObservationID(turn)
	if turn.ConfirmationObservationID == id {
		return
	}
	turn.ConfirmationObservationID = id
	insights := assistantCloneInsights(turn.Insights)
	if insights == nil {
		insights = &imgateway.AssistantInsights{}
	}
	duration := ended.Sub(started).Milliseconds()
	addObservedConfirmationMillis(insights.ElapsedMillis, duration)
	addObservedConfirmationMillis(insights.ToolMillis, duration)
	activity := imgateway.AssistantActivityView{ID: id, Kind: "tool", Name: turn.Pending.OperationID, State: confirmedOperationState(receipt), ElapsedMillis: &duration}
	if len(insights.Activities) >= assistantActivityLimit {
		insights.Activities = insights.Activities[len(insights.Activities)-assistantActivityLimit+1:]
	}
	insights.Activities = append(insights.Activities, activity)
	turn.Insights = insights
}

func addObservedConfirmationMillis(total *int64, duration int64) {
	if total != nil {
		*total += duration
	}
}

func confirmedOperationObservationID(turn *botchannel.AssistantTurn) string {
	sum := sha256.Sum256([]byte(turn.RequestID + "\x00" + turn.Pending.OperationID + "\x00" + turn.Pending.ID))
	return "confirmed-operation:" + hex.EncodeToString(sum[:12])
}

func confirmedOperationState(raw json.RawMessage) string {
	var receipt struct {
		Status     string `json:"status"`
		HTTPStatus int    `json:"httpStatus"`
	}
	if json.Unmarshal(raw, &receipt) != nil {
		return "unknown"
	}
	if receipt.HTTPStatus == http.StatusAccepted {
		return "accepted"
	}
	switch receipt.Status {
	case "completed", "accepted", "rejected", "unknown":
		return receipt.Status
	case "forbidden", "conflict", "invalid_request", "protocol_unsupported", "unavailable":
		return "rejected"
	default:
		return "unknown"
	}
}
