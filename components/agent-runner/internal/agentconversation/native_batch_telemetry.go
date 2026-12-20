package agentconversation

import (
	"context"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// observeNativeBatch 在提交后顺序投递观测事件，避免异步入队早于 SQLite 投影而漏掉工具或用量。
func observeNativeBatch(ctx context.Context, trace *executionTelemetry, events []native.Event) {
	if trace == nil {
		return
	}
	for _, event := range events {
		if event.Sequence <= trace.lastNativeSequence {
			continue
		}
		trace.lastNativeSequence = event.Sequence
		trace.nativeEvent(context.WithoutCancel(ctx), event)
	}
}
