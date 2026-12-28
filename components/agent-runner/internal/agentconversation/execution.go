package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
)

func (s *Store) turn(ctx context.Context, tx *sql.Tx, ws, conv, id string) (api.Turn, error) {
	if _, err := s.conversation(ctx, tx, ws, conv); err != nil {
		return api.Turn{}, err
	}
	var b []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM turns WHERE id=? AND conversation=?`, id, conv).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Turn{}, ErrNotFound
	}
	if err != nil {
		return api.Turn{}, err
	}
	var t api.Turn
	err = json.Unmarshal(b, &t)
	return t, err
}
func (s *Store) Start(ctx context.Context, ws, conv, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.threadWritable(ctx, tx, ws, conv, true); err != nil {
		return err
	}
	t, err := s.turn(ctx, tx, ws, conv, id)
	if err != nil {
		return err
	}
	if t.Status != "queued" {
		return ErrConflict
	}
	if err = turnStartReady(ctx, tx, conv, id, t); err != nil {
		return err
	}

	t.Status = "running"
	t.Revision++
	t.UpdatedAt = time.Now().UTC()
	deliveredMsg, err := deliverQueuedTurnMessage(ctx, tx, conv, t)
	if err != nil {
		return err
	}
	e := api.Event{TurnID: t.ID, Sequence: t.NextEventSequence, Type: "turn.running", Data: buildTurnRunningData(t, deliveredMsg), OccurredAt: t.UpdatedAt}
	t.NextEventSequence++
	if _, err = appendEvent(ctx, tx, conv, e); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE turns SET document=?,status=? WHERE id=?`, encode(t), t.Status, id); err != nil {
		return err
	}
	return tx.Commit()
}

func deliverQueuedTurnMessage(ctx context.Context, tx *sql.Tx, conv string, t api.Turn) (*api.Message, error) {
	var curOrd int64
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT ordinal,document FROM messages WHERE id=? AND conversation=?`, t.MessageID, conv).Scan(&curOrd, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var msg api.Message
	if err = json.Unmarshal(raw, &msg); err != nil {
		return nil, err
	}
	if msg.DeliveredAt != nil {
		msg.Ordinal = curOrd
		return &msg, nil
	}
	when := t.UpdatedAt
	msg.DeliveredAt = &when
	if t.RetrySourceTurnID == "" {
		var maxOrd int64
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(ordinal),0) FROM messages WHERE conversation=? AND id<>?`, conv, t.MessageID).Scan(&maxOrd); err != nil {
			return nil, err
		}
		if curOrd <= maxOrd {
			curOrd = maxOrd + 2
		}
	}
	msg.Ordinal = curOrd
	if _, err = tx.ExecContext(ctx, `UPDATE messages SET ordinal=?,document=? WHERE id=? AND conversation=?`, curOrd, encode(msg), msg.ID, conv); err != nil {
		return nil, err
	}
	return &msg, nil
}

func buildTurnRunningData(t api.Turn, msg *api.Message) json.RawMessage {
	payload := map[string]any{
		"status":    "running",
		"messageId": t.MessageID,
		"revision":  t.Revision,
	}
	if t.RetrySourceTurnID != "" {
		payload["retrySourceTurnId"] = t.RetrySourceTurnID
	}
	if msg != nil {
		payload["message"] = msg
	}
	return encode(payload)
}

// ReadyToStart 检查排队次序但不改变执行状态；原生容量等待仍显示 queued。
func (s *Store) ReadyToStart(ctx context.Context, ws, conv, id string) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.threadWritable(ctx, tx, ws, conv, true); err != nil {
		return err
	}
	t, err := s.turn(ctx, tx, ws, conv, id)
	if err != nil {
		return err
	}
	if t.Status != "queued" {
		return ErrConflict
	}
	if err = turnStartReady(ctx, tx, conv, id, t); err != nil {
		return err
	}
	return tx.Commit()
}

func turnStartReady(ctx context.Context, tx *sql.Tx, conv, id string, t api.Turn) error {
	state, err := readQueueState(ctx, tx, conv)
	if err != nil {
		return err
	}
	if state.Paused || state.EditingTurnID != "" {
		return ErrActive
	}
	var earlier int
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM turns WHERE conversation=? AND id<>? AND (status='running' OR (status='queued' AND (COALESCE(json_extract(document,'$.queuePriority'),0) > ? OR (COALESCE(json_extract(document,'$.queuePriority'),0)=? AND ordinal < (SELECT ordinal FROM turns WHERE id=?)))))`, conv, id, t.QueuePriority, t.QueuePriority, id).Scan(&earlier)
	if err != nil {
		return err
	}
	if earlier > 0 {
		return ErrActive
	}
	return nil
}

// AppendNative commits the display event and terminal message/status together.
// Duplicate native frames are harmless; gaps and conflicting duplicates fail.
func (s *Store) AppendNative(ctx context.Context, ws, conv, id string, event native.Event) error {
	return s.appendNative(ctx, ws, conv, id, "", event)
}

// AppendMemberProgress 将一个托管协作成员的非终态原生事件写入其角色 Turn。
// member 必须与派发消息冻结的 recipient.sessionId 一致；completed/failed 仍由
// 成员 reconcile 生成带角色归属的最终消息和 Turn 终态。
func (s *Store) AppendMemberProgress(ctx context.Context, ws, conv, id, member string, event native.Event) error {
	if !validID(member) || event.Kind == "completed" || event.Kind == "failed" {
		return ErrInvalid
	}
	return s.appendNative(ctx, ws, conv, id, member, event)
}

func (s *Store) appendNative(ctx context.Context, ws, conv, id, member string, event native.Event) error {
	return s.appendNativeBatch(ctx, ws, conv, id, member, []native.Event{event}, nil)
}

// terminalUsageData 从已提交于当前事务的原生帧选权威总量；completed 的零占位不能抹掉 model_call。
func terminalUsageData(ctx context.Context, tx *sql.Tx, turn api.Turn, event native.Event) (json.RawMessage, error) {
	var cost api.RuntimeCost
	var tokens api.ProjectTokenUsage
	if err := accumulateTurnUsage(ctx, tx, turn, analyticsWindow{}, &cost, &tokens); err != nil {
		return nil, err
	}
	data := map[string]any{"status": turn.Status, "failureCode": turn.FailureCode, "usageKnown": tokens.Status == "complete"}
	if tokens.Status == "complete" {
		data["usage"] = map[string]int64{
			"inputTokens": tokens.InputTokens, "outputTokens": tokens.OutputTokens,
			"reasoningTokens": tokens.ReasoningTokens, "cacheReadTokens": tokens.CacheReadTokens,
			"cacheWriteTokens": tokens.CacheWriteTokens,
			"totalTokens":      tokens.InputTokens + tokens.OutputTokens + tokens.CacheReadTokens + tokens.CacheWriteTokens,
		}
	}
	if turn.Status == "failed" {
		if presentation := failurePresentationData(event); len(presentation) > 0 {
			data["presentation"] = presentation
		}
	}
	return encode(data), nil
}

func failurePresentationData(event native.Event) map[string]any {
	if len(event.Data) == 0 {
		return nil
	}
	var raw struct {
		FailureStage      string `json:"failureStage"`
		FailureReason     string `json:"failureReason"`
		FailureStatusCode int    `json:"failureStatusCode"`
		FailureMessage    string `json:"failureMessage"`
	}
	if json.Unmarshal(event.Data, &raw) != nil {
		return nil
	}
	presentation := map[string]any{}
	if s := strings.TrimSpace(raw.FailureStage); s != "" {
		presentation["failureStage"] = s
	}
	if s := strings.TrimSpace(raw.FailureReason); s != "" {
		presentation["failureReason"] = s
	}
	if raw.FailureStatusCode >= 100 && raw.FailureStatusCode <= 599 {
		presentation["failureStatusCode"] = raw.FailureStatusCode
	}
	if s := strings.TrimSpace(raw.FailureMessage); s != "" {
		presentation["failureMessage"] = s
	}
	if len(presentation) == 0 {
		return nil
	}
	return presentation
}
func (s *Store) Cancel(ctx context.Context, ws, conv, id string, revision uint64) (api.Turn, api.Event, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.Turn{}, api.Event{}, err
	}
	defer tx.Rollback()
	t, err := s.turn(ctx, tx, ws, conv, id)
	if err != nil {
		return t, api.Event{}, err
	}
	if t.Revision != revision || (t.Status != "queued" && t.Status != "running") {
		return t, api.Event{}, ErrConflict
	}
	if mainOnly, _ := ctx.Value(mainTurnStopKey{}).(bool); mainOnly {
		c, mainErr := s.conversation(ctx, tx, ws, conv)
		if mainErr == nil {
			mainErr = s.validateMainInputConversation(ctx, tx, c)
		}
		if mainErr != nil {
			return t, api.Event{}, mainErr
		}
		t.MainInputStop = true
	}
	now := time.Now().UTC()
	if t.Status == "queued" {
		t.ExecutionStopped = true
		t.StoppedAt = &now
	}
	t.Status = "canceled"
	t.Revision++
	t.UpdatedAt = now
	t.CompletedAt = &now
	e := api.Event{TurnID: id, Sequence: t.NextEventSequence, Type: "turn.canceled", Data: encode(map[string]string{"status": "canceled"}), OccurredAt: now}
	t.NextEventSequence++
	e, err = appendEvent(ctx, tx, conv, e)
	if err != nil {
		return t, e, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE turns SET document=?,status=? WHERE id=?`, encode(t), t.Status, id); err != nil {
		return t, e, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE commands SET response=json_set(response,'$.status','failed','$.text','成员执行已取消。') WHERE json_extract(response,'$.acceptance.turn.id')=?`, id); err != nil {
		return t, e, err
	}
	if !t.MainInputStop {
		if err = s.stopCollaboration(ctx, tx, conv); err != nil {
			return t, e, err
		}
	}
	if err = s.InterruptQuestionWaits(ctx, tx, ws, conv, id, "turn_cancelled"); err != nil {
		return t, e, err
	}
	if err = s.InterruptPermissionWaits(ctx, tx, ws, conv, id, "turn_cancelled"); err != nil {
		return t, e, err
	}
	if err = s.clearThreadPassResumeTx(ctx, tx, id, now); err != nil {
		return t, e, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO learning_outbox(turn) VALUES(?) ON CONFLICT DO NOTHING`, id); err != nil {
		return t, e, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE queue_controls SET editing='',revision=revision+1 WHERE conversation=? AND editing=?`, conv, id); err != nil {
		return t, e, err
	}
	// 运行中取消只是停止请求；原生执行退出后才生成终态回执。
	if t.ExecutionStopped {
		if err = s.recordThreadReceipt(ctx, tx, t, "canceled", "Thread 执行已取消。", e.Sequence); err != nil {
			return t, e, err
		}
	}
	return t, e, tx.Commit()
}

// Recover terminates interrupted work without replaying potentially mutating
// CLI prompts. Native CLI history remains available for the user's next turn.
func (s *Store) Recover(ctx context.Context) error {
	if err := s.recoverMemberInvocations(ctx); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT document FROM turns WHERE status IN ('queued','running')`)
	if err != nil {
		return err
	}
	var pending []api.Turn
	for rows.Next() {
		var b []byte
		var t api.Turn
		if err = rows.Scan(&b); err != nil {
			rows.Close()
			return err
		}
		if err = json.Unmarshal(b, &t); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, t)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, t := range pending {
		if personalChatTurn(t) {
			// The journal is only a projection for a personal Runner job; the
			// reloaded conversation can reconcile its durable remote receipt.
			continue
		}
		if t.Status == "queued" {
			var action string
			if err = s.db.QueryRowContext(ctx, `SELECT COALESCE(json_extract(document,'$.action'),'') FROM messages WHERE id=?`, t.MessageID).Scan(&action); err != nil {
				return err
			}
			if action == "" {
				_, err = s.db.ExecContext(ctx, `INSERT INTO queue_controls(conversation,paused) VALUES(?,1) ON CONFLICT(conversation) DO UPDATE SET paused=1,revision=revision+1`, t.ConversationID)
				if err != nil {
					return err
				}
				continue
			}
		}
		waitingPerm, err := s.hasWaitingPermission(ctx, t.WorkspaceID, t.ConversationID, t.ID)
		if err != nil {
			return err
		}
		if waitingPerm {
			if err = s.FailPermissionInterrupted(ctx, t.WorkspaceID, t.ConversationID, t.ID); err != nil {
				return err
			}
			continue
		}
		if resumed, err := s.markThreadPassResumePending(ctx, t.WorkspaceID, t.ConversationID, t.ID); err != nil {
			return err
		} else if resumed {
			continue
		}
		if memberResumed, err := s.hasRecoverableDirectMemberTurn(ctx, t.WorkspaceID, t.ConversationID, t.ID); err != nil {
			return err
		} else if memberResumed {
			continue
		}
		if err = s.FailInterrupted(ctx, t.WorkspaceID, t.ConversationID, t.ID); err != nil {
			return err
		}
	}
	return s.exportLegacyJournalIfNeeded(ctx)
}
func (s *Store) FailInterrupted(ctx context.Context, ws, conv, id string) error {
	return s.failDirectOrInterrupted(ctx, ws, conv, id, "agent_server_interrupted", "开发机执行已中断；历史和文件已保留，请发送新消息继续。")
}

// FailExecutionTimeout 记录执行期限耗尽，并保留已完成、失败或取消的终态。
func (s *Store) FailExecutionTimeout(ctx context.Context, ws, conv, id string) error {
	return s.failDirectOrInterrupted(ctx, ws, conv, id, "agent_execution_timeout", "本次执行已达到时间上限；历史和文件已保留，请发送新消息继续。")
}

func (s *Store) FailDirectDispatch(ctx context.Context, ws, conv, id, code string) error {
	if code != "role_agent_memory_unavailable" && code != "role_agent_invocation_failed" {
		code = "role_agent_dispatch_failed"
	}
	return s.failDirectOrInterrupted(ctx, ws, conv, id, code, "成员执行未能启动；请检查配置后重试。")
}

func (s *Store) failDirectOrInterrupted(ctx context.Context, ws, conv, id, code, message string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t, err := s.turn(ctx, tx, ws, conv, id)
	if err != nil {
		return err
	}
	if t.Status != "running" && t.Status != "queued" {
		return nil
	}
	now := time.Now().UTC()
	t.Status = "failed"
	t.FailureCode = code
	t.FailureMessage = message
	t.Revision++
	t.CompletedAt = &now
	t.UpdatedAt = now
	e := api.Event{TurnID: id, Sequence: t.NextEventSequence, Type: "turn.failed", Data: encode(map[string]string{"status": "failed", "failureCode": t.FailureCode, "failureMessage": t.FailureMessage}), OccurredAt: now}
	t.NextEventSequence++
	if _, err = appendEvent(ctx, tx, conv, e); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE turns SET document=?,status=? WHERE id=?`, encode(t), t.Status, id); err != nil {
		return err
	}
	if err = s.InterruptQuestionWaits(ctx, tx, ws, conv, id, code); err != nil {
		return err
	}
	if err = s.InterruptPermissionWaits(ctx, tx, ws, conv, id, code); err != nil {
		return err
	}
	if err = s.clearThreadPassResumeTx(ctx, tx, id, now); err != nil {
		return err
	}
	// 提问中断也会推进 Turn 事件水位，正文更新必须接在它已保存的序号之后。
	t, err = s.turn(ctx, tx, ws, conv, id)
	if err != nil {
		return err
	}
	var sourceRaw []byte
	if err = tx.QueryRowContext(ctx, `SELECT document FROM messages WHERE id=? AND conversation=?`, t.MessageID, conv).Scan(&sourceRaw); err == nil {
		var source api.Message
		if json.Unmarshal(sourceRaw, &source) == nil && source.Action == "role_agent_dispatch" && source.Recipient != nil {
			var ordinal int64
			if err = tx.QueryRowContext(ctx, `SELECT ordinal FROM messages WHERE id=?`, source.ID).Scan(&ordinal); err != nil {
				return err
			}
			reply := api.Message{ID: t.ID + "-reply", ConversationID: conv, TurnID: t.ID, Role: "assistant", Text: t.FailureMessage, Content: textContent(t.FailureMessage), Action: "role_agent_result", Sender: source.Recipient, CreatedAt: now, DeliveredAt: &now}
			if err = writeMessageUpdate(ctx, tx, &t, reply, ordinal+1, now); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE commands SET response=json_set(response,'$.status','failed','$.text',?,'$.content',json(?)) WHERE json_extract(response,'$.acceptance.turn.id')=?`, t.FailureMessage, string(encode(reply.Content)), t.ID); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err = s.recordThreadReceipt(ctx, tx, t, "failed", t.FailureMessage, e.Sequence); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE turns SET document=? WHERE id=?`, encode(t), id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AppendPlatformEvent(ctx context.Context, ws, conv, id string, e api.Event) error {
	if err := validatePlatformEvent(e); err != nil {
		return err
	}
	if e.Type == clibroker.AuthorizationRequiredEventType {
		var required clibroker.AuthorizationRequired
		if json.Unmarshal(e.Data, &required) != nil || required.WorkspaceID != ws {
			return ErrInvalid
		}
	}
	if e.Type == api.RuntimeUsageEventType {
		var usage api.RuntimeUsageEvent
		if json.Unmarshal(e.Data, &usage) != nil || usage.SchemaVersion != 1 || !validID(usage.EventID) || !validID(usage.ID) || !validID(usage.Name) || len(usage.Version) > 128 || len(usage.CallID) > 200 {
			return ErrInvalid
		}
		switch usage.Kind {
		case "skill.read":
			if usage.CallID != "" {
				return ErrInvalid
			}
		case "mcp.start", "mcp.end":
			if !validID(usage.CallID) {
				return ErrInvalid
			}
		default:
			return ErrInvalid
		}
	}
	if e.Type == "question.requested" {
		var question struct {
			ID, Message string
			Options     []string
		}
		if json.Unmarshal(e.Data, &question) != nil || !validID(question.ID) || len(question.Message) == 0 || len(question.Message) > 8000 || len(question.Options) > 6 {
			return ErrInvalid
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t, err := s.turn(ctx, tx, ws, conv, id)
	if err != nil {
		return err
	}
	if t.Status != "running" {
		return ErrConflict
	}
	if err = s.authorizeThreadPublicationEvent(ctx, tx, ws, conv, e); err != nil {
		return err
	}
	if e.Type == "question.requested" {
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM events WHERE turn=? AND json_extract(document,'$.type')='question.requested'`, id).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return ErrConflict
		}
	}
	e.TurnID = id
	e.Sequence = t.NextEventSequence
	e.OccurredAt = time.Now().UTC()
	t.NextEventSequence++
	t.Revision++
	if _, err = appendEvent(ctx, tx, conv, e); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE turns SET document=? WHERE id=?`, encode(t), id); err != nil {
		return err
	}
	return tx.Commit()
}
