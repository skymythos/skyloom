package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

// 工具活动写入独立于执行检查点，不改变 Turn revision 或工具执行结果。
type toolActivityWriter interface {
	AppendToolActivity(context.Context, Lease, Event) error
}

type toolActivityObserver struct {
	mu      sync.Mutex
	writer  toolActivityWriter
	lease   Lease
	next    agentruntime.RuntimeObserver
	stopped bool
}

func (o *toolActivityObserver) ObserveRuntimeCall(ctx context.Context, call agentruntime.RuntimeCallObservation) {
	if o.next != nil {
		o.next.ObserveRuntimeCall(ctx, call)
	}
	if call.Kind != agentruntime.RuntimeCallTool || strings.TrimSpace(call.CallID) == "" || len(call.CallID) > 512 || strings.TrimSpace(call.ToolName) == "" || len(call.ToolName) > 256 {
		return
	}
	status := ""
	switch call.Phase {
	case agentruntime.RuntimeCallStarted:
		status = "running"
	case agentruntime.RuntimeCallCompleted:
		status = "completed"
	case agentruntime.RuntimeCallFailed:
		status = "failed"
	default:
		return
	}
	data := toolActivityData{CallID: strings.TrimSpace(call.CallID), ToolName: strings.TrimSpace(call.ToolName), Status: status}
	if call.Phase != agentruntime.RuntimeCallStarted && !call.StartedAt.IsZero() && !call.EndedAt.IsZero() && !call.EndedAt.Before(call.StartedAt) {
		duration := call.EndedAt.Sub(call.StartedAt).Milliseconds()
		data.DurationMS = &duration
	}
	payload, _ := json.Marshal(data)
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.stopped {
		return
	}
	// 短暂持久化故障不能取消已执行的工具，更不能将成功回复改判为可重试失败。
	// 不重试结果未知的写入；后续未闭合的调用在终态显示为未知。
	writeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := o.writer.AppendToolActivity(writeCtx, o.lease, Event{Type: EventToolActivity, Data: payload}); err != nil {
		o.stopped = true
	}
}
