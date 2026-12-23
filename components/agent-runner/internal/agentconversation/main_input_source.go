package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// verifiedSourceMessage 不从正文或时间猜派发来源。原始 Turn 消息保持兼容；
// 补充消息必须属于同一主 Turn 且拥有本机持久 delivered 回执，未消费输入不能归因。
func (s *Store) verifiedSourceMessage(ctx context.Context, tx *sql.Tx, ws, parent, turnID, messageID string) (string, error) {
	if messageID == "" {
		return "", nil
	}
	turn, message, err := s.sourceMessageTurn(ctx, tx, ws, parent, turnID, messageID)
	if err != nil {
		return "", err
	}
	if turn.MessageID == message.ID {
		return message.ID, nil
	}
	if !deliveredMainInputMessage(message, turn.ID) {
		return "", ErrForbidden
	}
	r, err := readMainInput(ctx, tx, parent, message.MainInput.ID)
	if err != nil {
		return "", err
	}
	if !mainInputSourceReceiptMatches(r, message.ID, turn.ID) {
		return "", ErrForbidden
	}
	return message.ID, nil
}

// 持久派发没有实时工具 Turn；来源只从限定主会话的消息取回，不赋予 running 权限。
func (s *Store) sourceMessageTurn(ctx context.Context, tx *sql.Tx, ws, parent, turnID, messageID string) (api.Turn, api.Message, error) {
	if !validID(messageID) {
		return api.Turn{}, api.Message{}, ErrInvalid
	}
	message, err := sourceMessageDocument(ctx, tx, parent, messageID)
	if err != nil {
		return api.Turn{}, message, err
	}
	if turnID == "" {
		turnID = message.TurnID
	}
	if !validID(turnID) {
		return api.Turn{}, message, ErrInvalid
	}
	turn, err := s.turn(ctx, tx, ws, parent, turnID)
	return turn, message, err
}

func sourceMessageDocument(ctx context.Context, tx *sql.Tx, parent, messageID string) (api.Message, error) {
	var raw []byte
	if err := tx.QueryRowContext(ctx, `SELECT document FROM messages WHERE id=? AND conversation=?`, messageID, parent).Scan(&raw); err != nil {
		return api.Message{}, ErrForbidden
	}
	var message api.Message
	err := json.Unmarshal(raw, &message)
	return message, err
}
func deliveredMainInputMessage(message api.Message, turn string) bool {
	return message.Role == "user" && message.Action == "main_input" && message.TurnID == turn && message.DeliveredAt != nil && message.MainInput != nil
}
func mainInputSourceReceiptMatches(receipt api.MainInputReceipt, message, turn string) bool {
	return receipt.MessageID == message && receipt.TurnID == turn && receipt.State == api.MainInputDelivered
}
