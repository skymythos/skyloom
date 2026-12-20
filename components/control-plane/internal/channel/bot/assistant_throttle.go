package botchannel

import (
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type assistantProgressThrottle struct {
	at       time.Time
	text     string
	activity string
}

// accepts 仅节流正文 token；首段真实正文与真实执行状态变化应立即可见。
func (throttle *assistantProgressThrottle) accepts(text string, view *imgateway.AssistantTurnView) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	if throttle.at.IsZero() || time.Since(throttle.at) >= 400*time.Millisecond {
		return true
	}
	if assistantPlaceholder(throttle.text) && !assistantPlaceholder(text) {
		return true
	}
	return assistantActivitySignature(view) != throttle.activity
}

func (throttle *assistantProgressThrottle) record(text string, view *imgateway.AssistantTurnView) {
	throttle.at, throttle.text, throttle.activity = time.Now(), text, assistantActivitySignature(view)
}

func assistantPlaceholder(text string) bool {
	return text == "正在处理…" || text == "正在思考…"
}

func assistantActivitySignature(view *imgateway.AssistantTurnView) string {
	if view == nil {
		return ""
	}
	var signature strings.Builder
	signature.WriteString(view.State)
	if view.Insights == nil {
		return signature.String()
	}
	signature.WriteString(strconv.Itoa(view.Insights.ModelCalls))
	for _, activity := range view.Insights.Activities[:min(64, len(view.Insights.Activities))] {
		signature.WriteByte(0)
		signature.WriteString(activity.ID)
		signature.WriteByte(0)
		signature.WriteString(activity.State)
	}
	return signature.String()
}
