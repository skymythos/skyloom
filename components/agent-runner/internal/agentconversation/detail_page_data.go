package agentconversation

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

const historyTurnsSQL = `SELECT document FROM turns WHERE conversation=?1 AND (
 status IN ('queued','running')
 OR id IN (SELECT value FROM json_each(?2))
 OR json_extract(document,'$.messageId') IN (SELECT value FROM json_each(?3))
 OR id IN (SELECT json_extract(document,'$.turnId') FROM collaboration WHERE conversation=?1 AND kind='proposal' AND json_extract(document,'$.status') IN ('pending','approved'))
 OR (?4=1 AND id=(SELECT id FROM turns WHERE conversation=?1 ORDER BY ordinal DESC,id DESC LIMIT 1))
) ORDER BY ordinal,id`

func (s *Store) hydrateHistoryPage(ctx context.Context, tx *sql.Tx, out *api.Detail, page []historyMessage, latest bool) error {
	turns := historyPageTurnIDs(page)
	if err := addQuestionParentTurns(ctx, tx, out, turns); err != nil {
		return err
	}
	if err := readHistoryTurns(ctx, tx, out, turns, historyPageMessageIDs(page), latest); err != nil {
		return err
	}
	if err := attachActiveHistoryMessages(ctx, tx, out, page); err != nil {
		return err
	}
	ids := historyTurnIDs(turns)
	if err := readHistoryProposals(ctx, tx, out, ids); err != nil {
		return err
	}
	return readHistoryQuestions(ctx, tx, out, ids)
}

func readHistoryProposals(ctx context.Context, tx *sql.Tx, out *api.Detail, ids []string) error {
	if err := readHistoryDocuments(ctx, tx, `SELECT document FROM collaboration WHERE conversation=? AND kind='proposal' AND (json_extract(document,'$.status') IN ('pending','approved') OR json_extract(document,'$.turnId') IN (SELECT value FROM json_each(?))) ORDER BY id`, []any{out.Conversation.ID, string(encode(ids))}, &out.Proposals); err != nil {
		return err
	}
	if out.Proposals == nil {
		out.Proposals = []json.RawMessage{}
	}
	return nil
}

func historyPageMessageIDs(page []historyMessage) []string {
	ids := make([]string, 0, len(page))
	for _, item := range page {
		ids = append(ids, item.message.ID)
	}
	return ids
}

func historyPageTurnIDs(page []historyMessage) map[string]bool {
	turns := map[string]bool{}
	for _, item := range page {
		if item.message.TurnID != "" {
			turns[item.message.TurnID] = true
		}
	}
	return turns
}

func historyTurnIDs(turns map[string]bool) []string {
	ids := make([]string, 0, len(turns))
	for id := range turns {
		ids = append(ids, id)
	}
	return ids
}

func readHistoryTurns(ctx context.Context, tx *sql.Tx, out *api.Detail, turns map[string]bool, messageIDs []string, latest bool) error {
	latestFlag := 0
	if latest {
		latestFlag = 1
	}
	if err := readHistoryDocuments(ctx, tx, historyTurnsSQL, []any{out.Conversation.ID, string(encode(historyTurnIDs(turns))), string(encode(messageIDs)), latestFlag}, &out.Turns); err != nil {
		return err
	}
	if out.Turns == nil {
		out.Turns = []api.Turn{}
	}
	for _, turn := range out.Turns {
		turns[turn.ID] = true
	}
	status, err := readConversationStatus(ctx, tx, out.Conversation.ID)
	if err != nil {
		return err
	}
	status.apply(&out.Conversation)
	return nil
}

func readHistoryDocuments(ctx context.Context, tx *sql.Tx, query string, args []any, target any) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	values := []json.RawMessage{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		values = append(values, raw)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return json.Unmarshal(encode(values), target)
}

func attachActiveHistoryMessages(ctx context.Context, tx *sql.Tx, out *api.Detail, page []historyMessage) error {
	ids := []string{}
	for _, turn := range out.Turns {
		ids = append(ids, turn.MessageID)
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,ordinal,document FROM messages WHERE conversation=? AND id IN (SELECT value FROM json_each(?))`, out.Conversation.ID, string(encode(ids)))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	items := map[string]historyMessage{}
	for _, item := range page {
		items[item.message.ID] = item
	}
	for rows.Next() {
		item, err := scanHistoryMessage(rows)
		if err != nil {
			return err
		}
		items[item.message.ID] = item
	}
	if err = rows.Err(); err != nil {
		return err
	}
	ordered := make([]historyMessage, 0, len(items))
	for _, item := range items {
		ordered = append(ordered, item)
	}
	slices.SortFunc(ordered, func(a, b historyMessage) int {
		if order := cmp.Compare(a.cursor.Ordinal, b.cursor.Ordinal); order != 0 {
			return order
		}
		return strings.Compare(a.cursor.ID, b.cursor.ID)
	})
	out.Messages = []api.Message{}
	for _, item := range ordered {
		out.Messages = append(out.Messages, item.message)
	}
	return nil
}

func addQuestionParentTurns(ctx context.Context, tx *sql.Tx, out *api.Detail, turns map[string]bool) error {
	var questions []uq.Question
	query := `SELECT document FROM user_questions WHERE workspace=? AND conversation=? AND (state='pending' OR wait_state='waiting' OR (state='answered' AND json_extract(document,'$.deliveryState') IN ('pending','uncertain')))`
	if err := readHistoryDocuments(ctx, tx, query, []any{out.Conversation.WorkspaceID, out.Conversation.ID}, &questions); err != nil {
		return err
	}
	for _, question := range questions {
		if question.UserID != out.Conversation.UserID || question.WorkspaceID != out.Conversation.WorkspaceID || question.ConversationID != out.Conversation.ID {
			return ErrForbidden
		}
		turns[question.ParentTurnID] = true
	}
	return nil
}

func readHistoryQuestions(ctx context.Context, tx *sql.Tx, out *api.Detail, turns []string) error {
	query := `SELECT document FROM user_questions WHERE workspace=? AND conversation=? AND (state='pending' OR wait_state='waiting' OR (state='answered' AND json_extract(document,'$.deliveryState') IN ('pending','uncertain')) OR json_extract(document,'$.parentTurnId') IN (SELECT value FROM json_each(?))) ORDER BY created_at,id`
	if err := readHistoryDocuments(ctx, tx, query, []any{out.Conversation.WorkspaceID, out.Conversation.ID, string(encode(turns))}, &out.Questions); err != nil {
		return err
	}
	if out.Questions == nil {
		out.Questions = []uq.Question{}
	}
	for _, question := range out.Questions {
		if question.UserID != out.Conversation.UserID || question.WorkspaceID != out.Conversation.WorkspaceID || question.ConversationID != out.Conversation.ID {
			return ErrForbidden
		}
	}
	return nil
}

func (s *Store) prepareHistoryQuestions(ctx context.Context, ws, conv string) error {
	if _, err := s.conversation(ctx, s.db, ws, conv); err != nil {
		return err
	}
	ids, err := readTimedOutHistoryQuestionIDs(ctx, s.db, ws, conv)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err = s.GetQuestion(ctx, ws, conv, id); err != nil {
			return err
		}
	}
	return nil
}

func readTimedOutHistoryQuestionIDs(ctx context.Context, db *sql.DB, ws, conv string) (ids []string, err error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM user_questions WHERE workspace=? AND conversation=? AND state='timed_out'`, ws, conv)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
