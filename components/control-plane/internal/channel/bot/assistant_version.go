package botchannel

import (
	"context"
	"encoding/json"
	"errors"
)

// versionAssistantResult 使正常与异常终态都领先已发布进度；会话中的版本可能落后于失败尝试。
// 完全相同的结果重放保留原版本，不因重复收束制造新投递。
func (engine *Engine) versionAssistantResult(ctx context.Context, result *Result) error {
	if result.Assistant == nil {
		return nil
	}
	view := *result.Assistant
	result.Assistant = &view
	reader, ok := engine.store.(ReplyActionStore)
	if ok {
		previous, err := reader.FindReply(ctx, result.ReplyID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if err == nil {
			if previous.View == nil || previous.View.Assistant == nil || previous.View.Assistant.TurnID != view.TurnID {
				return ErrConflict
			}
			view.Version = nextAssistantResultVersion(previous, *result)
		}
	}
	if result.Session.AssistantTurn != nil {
		result.Session.AssistantTurn = result.Session.AssistantTurn.Clone()
		result.Session.AssistantTurn.Version = view.Version
	}
	return nil
}

func nextAssistantResultVersion(previous Reply, result Result) uint64 {
	old, next := *previous.View.Assistant, *result.Assistant
	version := old.Version
	old.Version, next.Version = 0, 0
	a, _ := json.Marshal(old)
	b, _ := json.Marshal(next)
	if previous.Text == result.Text && jsonEquivalent(a, b) {
		return version
	}
	return max(version+1, result.Assistant.Version)
}
