package workspaceagent

import (
	"encoding/json"
	"sort"
	"time"
)

func nextMonotonicDeliveredAt(maxExisting, candidate time.Time) time.Time {
	candidate = candidate.UTC().Truncate(time.Microsecond)
	if maxExisting.IsZero() {
		return candidate
	}
	floor := maxExisting.UTC().Truncate(time.Microsecond).Add(time.Microsecond)
	if !candidate.After(floor) {
		return floor
	}
	return candidate
}

func setJSONFieldIfAbsent(payload map[string]json.RawMessage, key string, val any) {
	if _, ok := payload[key]; ok {
		return
	}
	if raw, err := json.Marshal(val); err == nil {
		payload[key] = raw
	}
}

func messageWithPositiveOrdinal(msg *Message) *Message {
	if msg == nil || msg.DeliveredAt == nil || msg.Ordinal != 0 {
		return msg
	}
	if ord := pgMessageCursor(*msg).Ordinal; ord > 0 {
		msg.Ordinal = ord
	}
	return msg
}

func setJSONStringIfAbsent(payload map[string]json.RawMessage, key, val string) {
	if val != "" {
		setJSONFieldIfAbsent(payload, key, val)
	}
}

func enrichTurnEventData(data json.RawMessage, turn Turn, msg *Message, defaultStatus string) json.RawMessage {
	rawInput := data
	if len(rawInput) == 0 {
		rawInput = json.RawMessage(`{}`)
	}
	var payload map[string]json.RawMessage
	if json.Unmarshal(rawInput, &payload) != nil || payload == nil {
		return data
	}
	setJSONStringIfAbsent(payload, "status", defaultStatus)
	setJSONStringIfAbsent(payload, "messageId", turn.MessageID)
	setJSONStringIfAbsent(payload, "retrySourceTurnId", turn.RetrySourceTurnID)
	if turn.Revision > 0 {
		setJSONFieldIfAbsent(payload, "revision", turn.Revision)
	}
	if enriched := messageWithPositiveOrdinal(msg); enriched != nil {
		if raw, err := json.Marshal(enriched); err == nil {
			payload["message"] = raw
		}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return data
	}
	return encoded
}

// projectConversationMessages separates accepted queue storage from sent
// history and gives equal delivery timestamps a deterministic Turn/role order.
func projectConversationMessages(messages []Message, turns []Turn) []Message {
	turnOrder := make(map[string]int, len(turns))
	messageOrder := make(map[string]int, len(turns))
	for index, turn := range turns {
		turnOrder[turn.ID] = index
		if previous, exists := messageOrder[turn.MessageID]; !exists || index < previous {
			messageOrder[turn.MessageID] = index
		}
	}
	result := make([]Message, 0, len(messages))
	for _, message := range messages {
		if message.DeliveredAt != nil {
			if message.Ordinal == 0 {
				if ord := pgMessageCursor(message).Ordinal; ord > 0 {
					message.Ordinal = ord
				}
			}
			result = append(result, message)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		left, right := result[i], result[j]
		if !left.DeliveredAt.Equal(*right.DeliveredAt) {
			return left.DeliveredAt.Before(*right.DeliveredAt)
		}
		leftOrder, leftBound := messageProjectionOrder(left, turnOrder, messageOrder)
		rightOrder, rightBound := messageProjectionOrder(right, turnOrder, messageOrder)
		if leftBound != rightBound {
			return leftBound
		}
		if leftOrder != rightOrder {
			return leftOrder < rightOrder
		}
		leftRole, rightRole := messageRoleOrder(left.Role), messageRoleOrder(right.Role)
		if leftRole != rightRole {
			return leftRole < rightRole
		}
		if !left.CreatedAt.Equal(right.CreatedAt) {
			return left.CreatedAt.Before(right.CreatedAt)
		}
		return left.ID < right.ID
	})
	return result
}

func messageProjectionOrder(message Message, turnOrder, messageOrder map[string]int) (int, bool) {
	if message.Role == "user" {
		order, ok := messageOrder[message.ID]
		return order, ok
	}
	order, ok := turnOrder[message.TurnID]
	return order, ok
}

func messageRoleOrder(role string) int {
	if role == "user" {
		return 0
	}
	if role == "assistant" {
		return 1
	}
	return 2
}
