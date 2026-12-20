package managed

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

type memberExecutionRecord struct {
	InvocationID             string                `json:"invocationId,omitempty"`
	ParentTurnID             string                `json:"parentTurnId,omitempty"`
	RoleReleaseRef           string                `json:"roleReleaseRef,omitempty"`
	NativeSessionID          string                `json:"nativeSessionId,omitempty"`
	ResumePending            bool                  `json:"resumePending,omitempty"`
	CancelRequested          bool                  `json:"cancelRequested,omitempty"`
	ResumeCount              int                   `json:"resumeCount,omitempty"`
	Revision                 uint64                `json:"revision,omitempty"`
	RequestDigest            string                `json:"requestDigest,omitempty"`
	ProfileDigest            string                `json:"profileDigest,omitempty"`
	CapabilitySnapshotDigest string                `json:"capabilitySnapshotDigest,omitempty"`
	WorkspaceID              string                `json:"workspaceId"`
	ConversationID           string                `json:"conversationId"`
	SessionID                string                `json:"sessionId"`
	Result                   managedrole.Execution `json:"result"`
}

func (e *MemberExecutionEngine) path(id string) string {
	return filepath.Join(e.legacy.workspaceRoot, ".fusion", "member-executions", filepath.Base(id)+".json")
}

func (e *MemberExecutionEngine) read(id string) (memberExecutionRecord, error) {
	if strings.ContainsAny(id, "/\\") || id == "." || id == ".." {
		return memberExecutionRecord{}, os.ErrNotExist
	}
	root, err := os.OpenRoot(e.legacy.workspaceRoot)
	if err != nil {
		return memberExecutionRecord{}, err
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile(filepath.Join(".fusion", "member-executions", id+".json"))
	var record memberExecutionRecord
	if err == nil {
		err = json.Unmarshal(raw, &record)
	}
	return record, err
}

func (e *MemberExecutionEngine) write(record memberExecutionRecord) error {
	id := record.Result.ExecutionID
	if strings.ContainsAny(id, "/\\") || id == "." || id == ".." {
		return errors.New("invalid member execution id")
	}
	root, err := os.OpenRoot(e.legacy.workspaceRoot)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	dir := filepath.Join(".fusion", "member-executions")
	if err = root.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return writeRootAtomicFile(root, dir, id, raw)
}

func writeRootAtomicFile(root *os.Root, dir, id string, raw []byte) error {
	relTmp := filepath.Join(dir, ".member-"+id+".tmp")
	f, err := root.OpenFile(relTmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(relTmp) }()
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return root.Rename(relTmp, filepath.Join(dir, id+".json"))
}

func (e *MemberExecutionEngine) usesSQLiteLedger(ctx context.Context, workspaceID, conversationID string) bool {
	return e.conversations != nil && e.conversations.HasConversation(ctx, workspaceID, conversationID)
}

func (e *MemberExecutionEngine) readLedger(ctx context.Context, workspaceID, conversationID, executionID string) (memberExecutionRecord, bool, bool, error) {
	if e.conversations != nil {
		inv, found, err := e.conversations.MemberInvocationByExecution(ctx, workspaceID, conversationID, executionID)
		if err != nil {
			if errors.Is(err, conversations.ErrConflict) {
				return memberExecutionRecord{}, false, false, errors.New("member execution scope mismatch")
			}
			return memberExecutionRecord{}, false, false, err
		}
		if found {
			return memberRecordFromInvocation(inv), inv.ResumePending, inv.CancelRequested, nil
		}
	}
	record, err := e.read(executionID)
	if err != nil {
		return memberExecutionRecord{}, false, false, err
	}
	return record, false, false, nil
}

func (e *MemberExecutionEngine) saveLedger(ctx context.Context, record memberExecutionRecord) error {
	if e.usesSQLiteLedger(ctx, record.WorkspaceID, record.ConversationID) {
		return e.conversations.SaveMemberInvocation(ctx, memberInvocationFromRecord(record))
	}
	return e.write(record)
}

func memberInvocationFromRecord(record memberExecutionRecord) conversations.MemberInvocationRecord {
	return conversations.MemberInvocationRecord{
		InvocationID:             record.InvocationID,
		ExecutionID:              record.Result.ExecutionID,
		WorkspaceID:              record.WorkspaceID,
		ConversationID:           record.ConversationID,
		ParentTurnID:             record.ParentTurnID,
		MemberID:                 record.SessionID,
		RoleReleaseRef:           record.RoleReleaseRef,
		RequestDigest:            record.RequestDigest,
		NativeSessionID:          record.NativeSessionID,
		ProfileDigest:            record.ProfileDigest,
		CapabilitySnapshotDigest: record.CapabilitySnapshotDigest,
		State:                    invocationStateForResult(record.Result),
		Result:                   record.Result,
		ResumePending:            record.ResumePending,
		CancelRequested:          record.CancelRequested,
		NoFutureAccept:           record.Result.NoFutureAccept,
		ResumeCount:              record.ResumeCount,
		Revision:                 record.Revision,
	}
}

func memberRecordFromInvocation(inv conversations.MemberInvocationRecord) memberExecutionRecord {
	return memberExecutionRecord{
		InvocationID:             inv.InvocationID,
		ParentTurnID:             inv.ParentTurnID,
		RoleReleaseRef:           inv.RoleReleaseRef,
		NativeSessionID:          inv.NativeSessionID,
		ResumePending:            inv.ResumePending,
		CancelRequested:          inv.CancelRequested,
		ResumeCount:              inv.ResumeCount,
		Revision:                 inv.Revision,
		RequestDigest:            inv.RequestDigest,
		ProfileDigest:            inv.ProfileDigest,
		CapabilitySnapshotDigest: inv.CapabilitySnapshotDigest,
		WorkspaceID:              inv.WorkspaceID,
		ConversationID:           inv.ConversationID,
		SessionID:                inv.MemberID,
		Result:                   inv.Result,
	}
}

func invocationStateForResult(result managedrole.Execution) string {
	switch result.State {
	case managedrole.StateWorking:
		return "working"
	case managedrole.StateInputRequired:
		return "input_required"
	case managedrole.StateCompleted:
		return "completed"
	case managedrole.StateFailed:
		if result.ErrorCode == "cancelled" {
			return "cancelled"
		}
		return "failed"
	default:
		return "working"
	}
}

func newMemberLedgerRecord(request managedrole.StartRequest, id, digest string) memberExecutionRecord {
	return memberExecutionRecord{
		InvocationID:             request.InvocationID,
		ParentTurnID:             request.TurnID,
		RoleReleaseRef:           request.ReleaseID + "@" + request.ReleaseDigest,
		RequestDigest:            digest,
		ProfileDigest:            request.ProfileDigest,
		CapabilitySnapshotDigest: request.CapabilitySnapshotDigest,
		WorkspaceID:              request.WorkspaceID,
		ConversationID:           request.ConversationID,
		SessionID:                request.SessionID,
		Revision:                 1,
		Result:                   managedrole.Execution{ExecutionID: id, State: managedrole.StateWorking},
	}
}

func (e *MemberExecutionEngine) current(record memberExecutionRecord) (managedrole.Execution, error) {
	record.Result.LearningPending = false
	if record.ResumePending && !record.CancelRequested {
		if record.Result.State == managedrole.StateInputRequired {
			return record.Result, nil
		}
		return managedrole.Execution{ExecutionID: record.Result.ExecutionID, State: managedrole.StateWorking}, nil
	}
	if (record.Result.State == managedrole.StateWorking || record.Result.State == managedrole.StateInputRequired) && e.active[record.Result.ExecutionID] == nil {
		// 新进程缺少原生执行且无持久原生会话恢复点时，不将失联伪造成终态。
		return managedrole.Execution{}, errors.New("member execution exit is unconfirmed")
	}
	return record.Result, nil
}

func buildMemberResumePrompt(instruction string) string {
	trimmed := strings.TrimSpace(instruction)
	return "【跨重启恢复通知】上一次成员执行因运行环境重启而中断，系统已加载你先前的原生会话上下文。\n" +
		"继续任何修改或外部调用之前，请先通过只读检查（例如 git status、检查工作区已有文件或产物状态）核对磁盘现场，严禁盲目重放未确认的非幂等副作用。\n" +
		"确认现状后，请继续完成以下委派任务并输出完整最终结论：\n\n" + trimmed
}

func applyMemberResumeInput(input *agentbotv1.RunRequest, instruction string, resume *agentbotv1.MemberResume) {
	if resume == nil || strings.TrimSpace(resume.NativeSessionID) == "" {
		return
	}
	input.Prompt = buildMemberResumePrompt(instruction)
	input.MemberResume = &agentbotv1.MemberResume{NativeSessionID: strings.TrimSpace(resume.NativeSessionID)}
}

// memberEventSink 将类型化事件聚合为成员结果，并按序重试进度持久化。
// 协议解码属于传输适配器，成员执行只消费公开事件。
type memberEventSink struct {
	cancel            context.CancelFunc
	nativeSessionID   string
	result            managedrole.Execution
	text              strings.Builder
	progress          func(agentbotv1.Event) error
	stateChanged      func(managedrole.Execution, string) error
	pendingProgress   []memberProgressEvent
	pendingBytes      int
	progressTruncated bool
}

type memberProgressEvent struct {
	event agentbotv1.Event
	size  int
}

func (w *memberEventSink) consume(event agentbotv1.Event) error {
	if event.Kind == "completed" || event.Kind == "failed" {
		_ = w.flushProgress()
	} else {
		w.bufferProgress(event)
	}
	w.applyEvent(event)
	if w.stateChanged != nil {
		return w.stateChanged(w.result, w.nativeSessionID)
	}
	return nil
}

func (w *memberEventSink) bufferProgress(event agentbotv1.Event) {
	if w.progress == nil {
		return
	}
	encoded, _ := json.Marshal(event)
	if w.progressTruncated || w.pendingBytes+len(encoded) > 4<<20 {
		w.pendingProgress = nil
		w.pendingBytes = 0
		w.progressTruncated = true
		return
	}
	wasEmpty := len(w.pendingProgress) == 0
	w.pendingProgress = append(w.pendingProgress, memberProgressEvent{event: event, size: len(encoded)})
	w.pendingBytes += len(encoded)
	// 首次失败后按批次重试，避免持久化依赖故障给每个模型帧增加超时。
	if wasEmpty || len(w.pendingProgress)%32 == 0 {
		_ = w.flushProgress()
	}
}

func (w *memberEventSink) applyEvent(event agentbotv1.Event) {
	switch event.Kind {
	case "session":
		if strings.TrimSpace(event.NativeSessionID) != "" {
			w.nativeSessionID = strings.TrimSpace(event.NativeSessionID)
		}
		if w.result.State == "" || w.result.State == managedrole.StateFailed {
			w.result.State = managedrole.StateWorking
			w.result.ErrorCode = ""
		}
	case "permission", "question":
		w.result.State = managedrole.StateInputRequired
		w.result.Text = "成员等待主会话审批或补充输入。"
		w.result.ErrorCode = ""
	case "message":
		w.result.State = managedrole.StateWorking
		w.result.Text, w.result.ErrorCode = "", ""
		w.text.WriteString(event.Text)
	case "completed":
		w.result.State = managedrole.StateCompleted
		w.result.Text = strings.TrimSpace(w.text.String())
		w.result.ErrorCode = ""
		if w.result.Text == "" {
			w.result.State = managedrole.StateFailed
			w.result.ErrorCode = "member_output_empty"
		}
	case "failed":
		w.result.State = managedrole.StateFailed
		w.result.ErrorCode = event.ErrorCode
	}
}

// flushProgress 保持原生 sequence 的先后关系。一次写入失败时保留当前帧及其后继，
// 后续批次或终态到达后从缺口继续；成功但响应不确定的重试由 Store 幂等处理。
// 单次最多写 64 帧，避免展示时间线拖慢成员业务结果。
func (w *memberEventSink) flushProgress() error {
	if w.progressTruncated {
		return errors.New("member progress retry buffer exceeded")
	}
	if w.progress == nil {
		w.pendingProgress = nil
		w.pendingBytes = 0
		return nil
	}
	for written := 0; len(w.pendingProgress) > 0 && written < 64; written++ {
		pending := w.pendingProgress[0]
		if err := w.progress(pending.event); err != nil {
			return err
		}
		w.pendingBytes -= pending.size
		w.pendingProgress = w.pendingProgress[1:]
	}
	if len(w.pendingProgress) > 0 {
		return errors.New("member progress flush budget exhausted")
	}
	w.pendingBytes = 0
	return nil
}

func memberResultForContext(ctx context.Context, result managedrole.Execution) managedrole.Execution {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		result.State = managedrole.StateFailed
		result.Text = "成员执行超时已停止。请查看已记录的运行进度。"
		result.ErrorCode = "member_execution_timeout"
		return result
	}
	if errors.Is(ctx.Err(), context.Canceled) && result.State == managedrole.StateWorking {
		result.State = managedrole.StateFailed
		result.ErrorCode = "cancelled"
	}
	return result
}
