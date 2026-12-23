package acp

import (
	"encoding/json"
	"time"
)

type queuedSessionCancel struct {
	params CancelNotification
	sent   chan struct{}
}

const sessionCancelWriteBudget = 500 * time.Millisecond

// cancelPrompt 在已写出的 Prompt 等待被取消时，异步通知远端停止。
// 使用连接拥有的有界队列，最多等待 500ms 写出，给进程清理前的取消通知一个发送机会。
// 该确认仅代表本地 Write 返回，不代表 Agent 已停止。阻塞 Writer 不会无限拖住调用。
// 输入非 Prompt、无 sessionId 或已经断开的连接时不发送；队满时仅记录失败。
func (c *Connection) cancelPrompt(msg anyMessage) {
	if msg.Method != AgentMethodSessionPrompt {
		return
	}
	var params CancelNotification
	if json.Unmarshal(msg.Params, &params) != nil || params.SessionId == "" {
		return
	}
	select {
	case <-c.Done():
		return
	default:
	}
	queued := queuedSessionCancel{params: params, sent: make(chan struct{})}
	select {
	case c.sessionCancelQueue <- queued:
	default:
		c.loggerOrDefault().Debug("dropping session/cancel due to full queue")
		return
	}
	timer := time.NewTimer(sessionCancelWriteBudget)
	defer timer.Stop()
	select {
	case <-queued.sent:
	case <-c.Done():
	case <-timer.C:
		c.loggerOrDefault().Debug("session/cancel write budget expired")
	}
}
