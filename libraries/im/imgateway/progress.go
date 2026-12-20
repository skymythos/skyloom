package imgateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

// Checklist statuses are the ACP plan entry statuses, forwarded unchanged so
// the card never invents a state the runtime did not report.
const (
	ChecklistPending    = "pending"
	ChecklistInProgress = "in_progress"
	ChecklistCompleted  = "completed"
)

// ChecklistItem is one visible plan line.
type ChecklistItem struct {
	Text   string `json:"text"`
	Status string `json:"status"`
}

// ProgressKey identifies the single progress card of one Turn. A Turn has at
// most one card: later updates patch it in place instead of posting again.
type ProgressKey struct{ Provider, TenantID, TurnID string }

func (key ProgressKey) Valid() bool {
	return strings.TrimSpace(key.Provider) != "" && strings.TrimSpace(key.TenantID) != "" && strings.TrimSpace(key.TurnID) != ""
}

// ProgressCard is the provider-neutral card content. The adapter renders it
// into a Lark interactive card; nothing here is provider-specific.
type ProgressCard struct {
	AssistantName  string             `json:"assistantName,omitempty"`
	TurnStatus     string             `json:"turnStatus"`
	Items          []ChecklistItem    `json:"items,omitempty"`
	CurrentTool    string             `json:"currentTool,omitempty"`
	ElapsedSeconds int                `json:"elapsedSeconds"`
	FailureText    string             `json:"failureText,omitempty"`
	Answer         string             `json:"answer,omitempty"`
	Permission     *CardPermission    `json:"permission,omitempty"`
	Question       *CardQuestion      `json:"question,omitempty"`
	ActionContext  *CardActionContext `json:"actionContext,omitempty"`
}

// Terminal reports a card that will not change again.
func (card ProgressCard) Terminal() bool {
	if card.Question != nil {
		return false
	}
	return card.TurnStatus == "succeeded" || card.TurnStatus == "failed" || card.TurnStatus == "canceled"
}

// Digest is the dedupe identity of one card state. Elapsed time is excluded
// on purpose: a ticking clock alone must never patch a card.
func (card ProgressCard) Digest() string {
	builder := strings.Builder{}
	builder.WriteString(card.AssistantName)
	builder.WriteString("\x00")
	builder.WriteString(card.TurnStatus)
	builder.WriteString("\x00")
	builder.WriteString(card.CurrentTool)
	builder.WriteString("\x00")
	builder.WriteString(card.FailureText)
	builder.WriteString("\x00")
	builder.WriteString(card.Answer)
	if encoded, err := json.Marshal(card.Permission); err == nil {
		builder.Write(encoded)
	}
	if encoded, err := json.Marshal(card.Question); err == nil {
		builder.Write(encoded)
	}
	if encoded, err := json.Marshal(card.ActionContext); err == nil {
		builder.Write(encoded)
	}
	for _, item := range card.Items {
		builder.WriteString("\x00")
		builder.WriteString(item.Status)
		builder.WriteString("\x01")
		builder.WriteString(item.Text)
	}
	digest := sha256.Sum256([]byte(builder.String()))
	return hex.EncodeToString(digest[:])
}

// ProgressCardStore is the delivery-side seam: the adapter needs the Lark
// message id of an already posted card to patch it in place.
type ProgressCardStore interface {
	ProgressCardMessageID(ctx context.Context, key ProgressKey) (string, error)
	RecordProgressCardMessageID(ctx context.Context, key ProgressKey, messageID string, now time.Time) error
}
