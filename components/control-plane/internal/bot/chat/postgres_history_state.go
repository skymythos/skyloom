package workspaceagent

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

var hostedPageTurnsSQL = `SELECT ` + prefixed(turnColumns, "t") + ` FROM workspace_agent_turns t JOIN workspace_agent_turn_jobs j ON j.turn_id=t.id
 WHERE t.conversation_id=$1 AND (t.status IN ('queued','running') OR t.message_id=ANY($2::text[])
 OR t.id IN (SELECT turn_id FROM workspace_chat_messages WHERE conversation_id=$1 AND id=ANY($2::text[]))
 OR t.id IN (SELECT turn_id FROM workspace_agent_action_proposals WHERE conversation_id=$1 AND status IN ('pending','approved'))
 OR t.id=(SELECT x.id FROM workspace_agent_turns x JOIN workspace_agent_turn_jobs y ON y.turn_id=x.id WHERE x.conversation_id=$1 ORDER BY y.queue_sequence DESC LIMIT 1)) ORDER BY j.queue_sequence,t.id`

func hydratePGHistoryState(ctx context.Context, tx pgx.Tx, detail *ConversationDetail, page []pgHistoryMessage, located string) error {
	ids := make([]string, 0, len(page))
	for _, item := range page {
		ids = append(ids, item.message.ID)
	}
	if located != "" {
		ids = append(ids, located)
	}
	var err error
	if detail.Turns, err = readPGHistoryTurns(ctx, tx, detail.Conversation.ID, ids); err != nil {
		return err
	}
	if err = readPGHistorySourceMessages(ctx, tx, detail, page, located); err != nil {
		return err
	}
	if err = readPGHistoryProposals(ctx, tx, detail); err != nil {
		return err
	}
	if err = readPGHistoryPresentation(ctx, tx, detail); err != nil {
		return err
	}
	detail.Queue.Revision = 1
	err = tx.QueryRow(ctx, `SELECT revision,paused,editing_turn_id FROM workspace_chat_queue_controls WHERE conversation_id=$1`, detail.Conversation.ID).Scan(&detail.Queue.Revision, &detail.Queue.Paused, &detail.Queue.EditingTurnID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

func readPGHistoryTurns(ctx context.Context, tx pgx.Tx, conv string, ids []string) ([]Turn, error) {
	rows, err := tx.Query(ctx, hostedPageTurnsSQL, conv, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	turns := []Turn{}
	for rows.Next() {
		turn, err := scanTurn(rows)
		if err != nil {
			return nil, err
		}
		turns = append(turns, turn)
	}
	return turns, rows.Err()
}

func readPGHistorySourceMessages(ctx context.Context, tx pgx.Tx, detail *ConversationDetail, page []pgHistoryMessage, located string) error {
	ids := make([]string, 0, len(detail.Turns))
	for _, turn := range detail.Turns {
		ids = append(ids, turn.MessageID)
	}
	if located != "" {
		ids = append(ids, located)
	}
	rows, err := tx.Query(ctx, `SELECT `+messageColumns+` FROM workspace_chat_messages WHERE conversation_id=$1 AND id=ANY($2::text[])`, detail.Conversation.ID, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := map[string]Message{}
	for _, item := range page {
		items[item.message.ID] = item.message
	}
	for rows.Next() {
		message, err := scanMessage(rows)
		if err != nil {
			return err
		}
		items[message.ID] = message
	}
	if err = rows.Err(); err != nil {
		return err
	}
	detail.Messages = make([]Message, 0, len(items))
	for _, message := range items {
		detail.Messages = append(detail.Messages, message)
	}
	detail.Messages = orderPGHistoryMessages(detail.Messages, detail.Turns)
	for i := range detail.Turns {
		message := items[detail.Turns[i].MessageID]
		detail.Turns[i].Text = message.Text
		detail.Turns[i].SkillReferences = cloneSkillReferences(message.SkillReferences)
	}
	return nil
}

func orderPGHistoryMessages(messages []Message, turns []Turn) []Message {
	// 正常历史保持既有同交付时刻的Turn/角色次序；未交付源消息只作为额外当前执行上下文。
	ordered := projectConversationMessages(messages, turns)
	extras := []Message{}
	for _, message := range messages {
		if message.DeliveredAt == nil {
			extras = append(extras, message)
		}
	}
	slices.SortFunc(extras, comparePGHistoryMessages)
	return append(extras, ordered...)
}

func comparePGHistoryMessages(a, b Message) int {
	left, right := a.CreatedAt, b.CreatedAt
	if a.DeliveredAt != nil {
		left = *a.DeliveredAt
	}
	if b.DeliveredAt != nil {
		right = *b.DeliveredAt
	}
	if order := left.Compare(right); order != 0 {
		return order
	}
	return strings.Compare(a.ID, b.ID)
}

func readPGHistoryProposals(ctx context.Context, tx pgx.Tx, detail *ConversationDetail) error {
	ids := pgHistoryTurnIDs(detail.Turns)
	rows, err := tx.Query(ctx, `SELECT `+proposalColumns+` FROM workspace_agent_action_proposals WHERE conversation_id=$1 AND user_id=$2 AND workspace_id=$3 AND (status IN ('pending','approved') OR turn_id=ANY($4::text[])) ORDER BY created_at,id`, detail.Conversation.ID, detail.Conversation.UserID, detail.Conversation.WorkspaceID, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		proposal, err := scanProposal(rows)
		if err != nil {
			return err
		}
		detail.Proposals = append(detail.Proposals, proposal)
	}
	return rows.Err()
}

func pgHistoryTurnIDs(turns []Turn) []string {
	ids := make([]string, 0, len(turns))
	for _, turn := range turns {
		ids = append(ids, turn.ID)
	}
	return ids
}

func readPGHistoryPresentation(ctx context.Context, tx pgx.Tx, detail *ConversationDetail) error {
	events, err := readPGHistoryEvents(ctx, tx, `SELECT e.event_id,e.turn_id,e.sequence,e.type,jsonb_build_object('uiArtifacts',e.payload->'uiArtifacts'),e.occurred_at
 FROM workspace_agent_events e WHERE e.turn_id=ANY($1::text[]) AND e.type='turn.succeeded' ORDER BY e.event_id`, pgHistoryTurnIDs(detail.Turns))
	if err != nil {
		return err
	}
	evidence := *detail
	evidence.Events = events
	detail.Messages = withMessageContent(evidence).Messages
	// 既有提问续答只认可queue_sequence最新Turn；显式补齐该权威交互，不依赖历史后台加载。
	event, err := scanEvent(tx.QueryRow(ctx, `SELECT `+prefixed(eventColumns, "e")+` FROM workspace_agent_events e WHERE e.type='question.requested'
 AND e.turn_id=(SELECT t.id FROM workspace_agent_turns t JOIN workspace_agent_turn_jobs j ON j.turn_id=t.id WHERE t.conversation_id=$1 ORDER BY j.queue_sequence DESC LIMIT 1) ORDER BY e.event_id DESC LIMIT 1`, detail.Conversation.ID))
	if errors.Is(err, ErrNotFound) || errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	detail.Events = append(detail.Events, event)
	slices.SortFunc(detail.Events, func(a, b Event) int { return cmp.Compare(a.Cursor, b.Cursor) })
	return nil
}
