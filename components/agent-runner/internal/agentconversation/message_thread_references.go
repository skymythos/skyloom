package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"sort"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type messageThreadOrigins map[string]map[string]api.MessageThreadReference

func (origins messageThreadOrigins) add(turn string, th api.Thread, relation string) {
	if turn == "" {
		return
	}
	if origins[turn] == nil {
		origins[turn] = map[string]api.MessageThreadReference{}
	}
	origins[turn][th.ID+":"+relation] = api.MessageThreadReference{ProjectID: th.ProjectID, ConversationID: th.ID, Relation: relation, Title: th.Title}
}

// projectMessageThreadReferences 在 Detail 的只读事务内投影稳定关联；历史消息缺少证据时保持无链接。
func (s *Store) projectMessageThreadReferences(ctx context.Context, tx *sql.Tx, out *api.Detail) error {
	attention := map[string][]api.MessageThreadReference{}
	for i := range out.Messages {
		if projectThreadAttentionAction(out.Messages[i].Action) {
			attention[out.Messages[i].ID] = out.Messages[i].ThreadReferences
		}
		out.Messages[i].ThreadReferences = nil
	}
	c := out.Conversation
	if c.ProjectID == "" {
		return nil
	}
	p, err := s.project(ctx, tx, c.WorkspaceID, c.ProjectID, true)
	if err != nil {
		return err
	}
	if p.MainConversationID != c.ID {
		return nil
	}
	threads, err := s.messageReferenceThreads(ctx, tx, c)
	if err != nil {
		return err
	}
	origins := messageThreadOrigins{}
	for _, th := range threads {
		origins.add(dispatchMessageOrigin(th.SourceTurnID, th.SourceMessageID), th, "dispatch")
	}
	if err = readThreadTurnOrigins(ctx, tx, c, threads, origins); err != nil {
		return err
	}
	if err = readReceiptThreadOrigins(ctx, tx, c, threads, origins); err != nil {
		return err
	}
	turnMessage := make(map[string]string, len(out.Turns))
	for _, turn := range out.Turns {
		turnMessage[turn.ID] = turn.MessageID
	}
	inputMessage, err := mainInputMessages(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	attachMessageThreadReferences(out.Messages, origins, turnMessage, inputMessage)
	attachAttentionThreadReferences(out.Messages, attention, threads)
	return nil
}

func (s *Store) messageReferenceThreads(ctx context.Context, tx *sql.Tx, c api.Conversation) (threads map[string]api.Thread, err error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,document FROM project_threads WHERE workspace=? AND project=? AND parent=?", c.WorkspaceID, c.ProjectID, c.ID)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	threads = map[string]api.Thread{}
	for rows.Next() {
		var id string
		var raw []byte
		var th api.Thread
		if err = rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &th); err != nil {
			return nil, err
		}
		if th.ID == id && referenceThreadMatches(th, c, s.owner) {
			threads[th.ID] = th
		}
	}
	return threads, rows.Err()
}

func referenceThreadMatches(th api.Thread, c api.Conversation, owner string) bool {
	return th.Kind != "discussion" && validID(th.ID) && th.ID != c.ID && th.WorkspaceID == c.WorkspaceID && th.ProjectID == c.ProjectID && th.ParentConversationID == c.ID && th.Context.Project.UserID == owner
}

func readThreadTurnOrigins(ctx context.Context, tx *sql.Tx, c api.Conversation, threads map[string]api.Thread, origins messageThreadOrigins) (err error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.document FROM turns t JOIN project_threads th ON th.id=t.conversation WHERE th.workspace=? AND th.project=? AND th.parent=?`, c.WorkspaceID, c.ProjectID, c.ID)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var raw []byte
		var turn api.Turn
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		if err = json.Unmarshal(raw, &turn); err != nil {
			return err
		}
		th, ok := threads[turn.ConversationID]
		if ok && turn.UserID == c.UserID && turn.WorkspaceID == c.WorkspaceID {
			origins.add(dispatchMessageOrigin(turn.ThreadSourceTurnID, turn.ThreadSourceMessageID), th, "dispatch")
		}
	}
	return rows.Err()
}

func readReceiptThreadOrigins(ctx context.Context, tx *sql.Tx, c api.Conversation, threads map[string]api.Thread, origins messageThreadOrigins) (err error) {
	rows, err := tx.QueryContext(ctx, "SELECT turn,document FROM collaboration_batches WHERE conversation=? AND turn<>''", c.ID)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var turn string
		var raw []byte
		var batch api.CollaborationBatch
		if err = rows.Scan(&turn, &raw); err != nil {
			return err
		}
		if err = json.Unmarshal(raw, &batch); err != nil {
			return err
		}
		if batch.WorkspaceID != c.WorkspaceID || batch.ConversationID != c.ID {
			continue
		}
		for _, receipt := range batch.Receipts {
			th, ok := threads[receipt.SessionID]
			if ok && validThreadReceiptScope(receipt, c) {
				origins.add(turn, th, "receipt")
			}
		}
	}
	return rows.Err()
}

func validThreadReceiptScope(receipt api.CollaborationReceipt, c api.Conversation) bool {
	return receipt.Kind == "project_thread" && receipt.WorkspaceID == c.WorkspaceID && receipt.ConversationID == c.ID
}

// attachAttentionThreadReferences 保留服务器写入的精确单 Thread 来源，同时重查当前项目归属。
// 独立关注消息没有 TurnID，不能借原派发轮次把并行 Thread 都附到一次失败上。
func attachAttentionThreadReferences(messages []api.Message, attention map[string][]api.MessageThreadReference, threads map[string]api.Thread) {
	for i := range messages {
		for _, ref := range attention[messages[i].ID] {
			thread, ok := threads[ref.ConversationID]
			if ok && ref.ProjectID == thread.ProjectID && ref.Relation == "receipt" {
				messages[i].ThreadReferences = append(messages[i].ThreadReferences, api.MessageThreadReference{ProjectID: thread.ProjectID, ConversationID: thread.ID, Relation: "receipt", Title: thread.Title})
			}
		}
	}
}

func mainInputMessages(ctx context.Context, tx *sql.Tx, conversationID string) (out map[string]string, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, COALESCE(json_extract(document,'$.messageId'),'') FROM main_inputs WHERE conversation=?`, conversationID)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	out = map[string]string{}
	for rows.Next() {
		var inputID, messageID string
		if err = rows.Scan(&inputID, &messageID); err != nil {
			return nil, err
		}
		if inputID != "" && messageID != "" {
			out[inputID] = messageID
		}
	}
	return out, rows.Err()
}

func attachMessageThreadReferences(messages []api.Message, origins messageThreadOrigins, turnMessage, inputMessage map[string]string) {
	for i := range messages {
		m := &messages[i]
		refs := collectMessageThreadRefs(*m, origins, turnMessage, inputMessage)
		for _, ref := range refs {
			m.ThreadReferences = append(m.ThreadReferences, ref)
		}
		sort.Slice(m.ThreadReferences, func(a, b int) bool {
			left, right := m.ThreadReferences[a], m.ThreadReferences[b]
			if left.ConversationID != right.ConversationID {
				return left.ConversationID < right.ConversationID
			}
			return left.Relation < right.Relation
		})
	}
}

func collectMessageThreadRefs(m api.Message, origins messageThreadOrigins, turnMessage, inputMessage map[string]string) map[string]api.MessageThreadReference {
	refs := map[string]api.MessageThreadReference{}
	if m.Role == "assistant" {
		if m.InputID != "" {
			msgID := inputMessage[m.InputID]
			if msgID == "" {
				msgID = m.InputID
			}
			maps.Copy(refs, origins[dispatchMessageOrigin("", msgID)])
			return refs
		}
		maps.Copy(refs, origins[m.TurnID])
		maps.Copy(refs, origins[dispatchMessageOrigin("", turnMessage[m.TurnID])])
		return refs
	}
	if m.Action != "main_input" && m.Action != "main_input_reply" {
		maps.Copy(refs, origins[m.TurnID])
	}
	maps.Copy(refs, origins[dispatchMessageOrigin("", m.ID)])
	return refs
}

func dispatchMessageOrigin(turn, message string) string {
	if message != "" {
		return "message:" + message
	}
	return turn
}
