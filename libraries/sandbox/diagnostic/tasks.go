package sandboxdiagnostic

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

type execution struct {
	request  Request
	digest   [32]byte
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	running  bool
	state    string
	report   json.RawMessage
	finished time.Time
}

// acquire 将幂等检查与占位放在同一锁内，避免并发 SendMessage 重复执行。
// 同键同摘要 → 等待已有执行；同键变参 → 拒绝；只允许清理已退出的执行。
func (h *handler) acquire(ctx context.Context, request Request) (*execution, bool, *RPCError) {
	raw, _ := json.Marshal(request)
	digest := sha256.Sum256(raw)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune(time.Now())
	if task := h.tasks[request.DelegationID]; task != nil {
		if task.digest != digest {
			return nil, false, &RPCError{-32602, "delegation input conflict"}
		}
		return task, false, nil
	}
	if len(h.tasks) >= maxTasks && !h.evictCompleted() {
		return nil, false, &RPCError{-32004, "diagnostic capacity reached"}
	}
	child, cancel := context.WithCancel(ctx)
	task := &execution{request: cloneRequest(request), digest: digest, ctx: child,
		cancel: cancel, done: make(chan struct{}), running: true, state: stateWorking}
	h.tasks[request.DelegationID] = task
	return task, true, nil
}

// execute 在首个 SendMessage 的请求内运行；执行器必须遵守取消合同。
// CancelTask 可先返回取消状态，但仅执行器退出后才允许释放缓存占位。
func (h *handler) execute(task *execution) {
	defer task.cancel()
	var report Report
	var err error
	if task.ctx.Err() == nil {
		report, err = h.invoke(task.ctx, cloneRequest(task.request))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	state := executionState(task.ctx.Err(), task.state, report.Status, err)
	report = prepareReport(task.request, report, state)
	raw, marshalErr := json.Marshal(report)
	if marshalErr != nil || len(raw) > maxBodyBytes/2 {
		state = stateFailed
		report = prepareReport(task.request, Report{}, state)
		raw, _ = json.Marshal(report)
	}
	task.state, task.report = state, raw
	task.running, task.finished = false, time.Now()
	close(task.done)
}

// invoke 将执行器 panic 转成安全失败，避免 HTTP 恢复机制留下永久运行的幂等占位。
func (h *handler) invoke(ctx context.Context, request Request) (report Report, err error) {
	defer func() {
		if recover() != nil {
			report = Report{}
			err = errors.New("diagnostic executor panic")
		}
	}()
	return h.executor.Diagnose(ctx, request)
}

func executionState(ctxErr error, current, reportStatus string, err error) string {
	if ctxErr != nil || current == stateCanceled || reportStatus == "canceled" {
		return stateCanceled
	}
	if err != nil || (reportStatus != "" && reportStatus != "completed") {
		return stateFailed
	}
	return stateCompleted
}

func prepareReport(request Request, report Report, state string) Report {
	report.DelegationID, report.ContextID, report.Target = request.DelegationID, request.ContextID, request.Target
	switch state {
	case stateCanceled:
		report = Report{DelegationID: request.DelegationID, ContextID: request.ContextID,
			Target: request.Target, Status: "canceled", Text: "Diagnostic canceled"}
	case stateFailed:
		report = Report{DelegationID: request.DelegationID, ContextID: request.ContextID,
			Target: request.Target, Status: "failed", Text: "Diagnostic execution failed"}
	default:
		report.Status = "completed"
	}
	if request.Model == nil || request.Model.APIKey == "" {
		return report
	}
	redact := func(value string) string { return strings.ReplaceAll(value, request.Model.APIKey, "[REDACTED]") }
	report.Text = redact(report.Text)
	for i := range report.Evidence {
		report.Evidence[i].Source = redact(report.Evidence[i].Source)
		report.Evidence[i].Text = redact(report.Evidence[i].Text)
	}
	for i := range report.Limitations {
		report.Limitations[i] = redact(report.Limitations[i])
	}
	return report
}

func (h *handler) snapshot(task *execution) Task {
	h.mu.Lock()
	defer h.mu.Unlock()
	result := Task{ID: task.request.DelegationID, ContextID: task.request.ContextID, Status: TaskStatus{State: task.state}}
	if len(task.report) > 0 {
		result.Artifacts = []Artifact{{ArtifactID: result.ID, Parts: []Part{{
			Data: append(json.RawMessage(nil), task.report...), MediaType: "application/json"}}}}
	}
	return result
}

// prune 仅在持锁时调用；取消标记尚不代表执行器退出，因此用 running 判断可回收性。
func (h *handler) prune(now time.Time) {
	for id, task := range h.tasks {
		if !task.running && now.Sub(task.finished) >= taskTTL {
			delete(h.tasks, id)
		}
	}
}

func (h *handler) evictCompleted() bool {
	var oldest *execution
	for _, task := range h.tasks {
		if !task.running && (oldest == nil || task.finished.Before(oldest.finished)) {
			oldest = task
		}
	}
	if oldest == nil {
		return false
	}
	delete(h.tasks, oldest.request.DelegationID)
	return true
}
