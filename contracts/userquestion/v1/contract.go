// Package userquestionv1 defines durable, owner-scoped structured questions.
package userquestionv1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strings"
	"time"
)

const (
	MaxMessageJSONBytes    = 4 << 10
	MaxSchemaBytes         = 8 << 10
	MaxAnswersBytes        = 16 << 10
	MaxDeliveryPromptBytes = 32 << 10

	StatePending   = "pending"
	StateAnswered  = "answered"
	StateDeclined  = "declined"
	StateCancelled = "cancelled"
	StateTimedOut  = "timed_out"

	WaitWaiting     = "waiting"
	WaitReturned    = "returned"
	WaitInterrupted = "interrupted"

	DeliveryPending   = "pending"
	DeliveryAccepted  = "accepted"
	DeliveryUncertain = "uncertain"

	ActionAccept  = "accept"
	ActionDecline = "decline"
	ActionCancel  = "cancel"
)

var ErrInvalid = errors.New("invalid user question")

// TaskScope 将工作流问题绑定到不可重放的执行尝试；空值仍表示会话问题。
type TaskScope struct {
	TaskID              string `json:"taskId"`
	WorkNodeID          string `json:"workNodeId"`
	Attempt             int    `json:"attempt"`
	ExecutionGeneration int    `json:"executionGeneration"`
}

type Question struct {
	TaskScope         *TaskScope      `json:"taskScope,omitempty"`
	AnsweredByUserID  string          `json:"answeredByUserId,omitempty"`
	ID                string          `json:"id"`
	UserID            string          `json:"userId"`
	WorkspaceID       string          `json:"workspaceId"`
	ConversationID    string          `json:"conversationId"`
	TurnID            string          `json:"turnId"`
	ParentTurnID      string          `json:"parentTurnId"`
	MemberID          string          `json:"memberId,omitempty"`
	Message           string          `json:"message"`
	Schema            json.RawMessage `json:"schema"`
	State             string          `json:"state"`
	WaitState         string          `json:"waitState"`
	WaitReason        string          `json:"waitReason,omitempty"`
	DeliveryState     string          `json:"deliveryState"`
	DeliveryTurnID    string          `json:"deliveryTurnId,omitempty"`
	WaitOwnerInstance string          `json:"waitOwnerInstance,omitempty"`
	WaitHeartbeatAt   *time.Time      `json:"waitHeartbeatAt,omitempty"`
	Answers           json.RawMessage `json:"answers,omitempty"`
	Revision          uint64          `json:"revision"`
	CreatedAt         time.Time       `json:"createdAt"`
	// ExpiresAt 保留兼容；新问题为零值，不参与生命周期判断。
	ExpiresAt   time.Time  `json:"expiresAt"`
	AnsweredAt  *time.Time `json:"answeredAt,omitempty"`
	DeliveredAt *time.Time `json:"deliveredAt,omitempty"`
}

type CreateRequest struct {
	QuestionID     string          `json:"questionId"`
	IdempotencyKey string          `json:"idempotencyKey"`
	SourceCallID   string          `json:"sourceCallId,omitempty"`
	WorkspaceID    string          `json:"workspaceId"`
	ConversationID string          `json:"conversationId"`
	TurnID         string          `json:"turnId"`
	MemberID       string          `json:"memberId,omitempty"`
	Message        string          `json:"message"`
	Schema         json.RawMessage `json:"schema"`
	// ExpiresAt 仅兼容旧请求，不设置问题有效期。
	ExpiresAt         *time.Time `json:"expiresAt,omitempty"`
	WaitOwnerInstance string     `json:"waitOwnerInstance"`
}

type RespondRequest struct {
	QuestionID       string          `json:"questionId"`
	Action           string          `json:"action"`
	Answers          json.RawMessage `json:"answers,omitempty"`
	ExpectedRevision uint64          `json:"expectedRevision"`
	IdempotencyKey   string          `json:"idempotencyKey"`
}

type DeliverRequest struct {
	QuestionID       string `json:"questionId"`
	State            string `json:"state"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	IdempotencyKey   string `json:"idempotencyKey"`
	DeliveryTurnID   string `json:"deliveryTurnId"`
}

type ReturnRequest struct {
	QuestionID        string `json:"questionId"`
	WaitOwnerInstance string `json:"waitOwnerInstance"`
}

type InterruptRequest struct {
	QuestionID        string `json:"questionId"`
	WaitOwnerInstance string `json:"waitOwnerInstance,omitempty"`
	Reason            string `json:"reason"`
}

type HeartbeatRequest struct {
	QuestionID        string `json:"questionId"`
	WaitOwnerInstance string `json:"waitOwnerInstance"`
}

type Port interface {
	CreateQuestion(context.Context, CreateRequest) (Question, error)
	GetQuestion(context.Context, string, string, string) (Question, error)
	ListQuestions(context.Context, string, string) ([]Question, error)
	RespondQuestion(context.Context, string, string, RespondRequest) (Question, error)
	MarkQuestionReturned(context.Context, string, string, ReturnRequest) (Question, error)
	InterruptQuestion(context.Context, string, string, InterruptRequest) (Question, error)
	HeartbeatQuestion(context.Context, string, string, HeartbeatRequest) (Question, error)
	DeliverQuestion(context.Context, string, string, DeliverRequest) (Question, error)
}

type schemaDocument struct {
	Type                 string                    `json:"type"`
	Title                string                    `json:"title,omitempty"`
	Description          string                    `json:"description,omitempty"`
	Properties           map[string]schemaProperty `json:"properties"`
	Required             []string                  `json:"required,omitempty"`
	AdditionalProperties *bool                     `json:"additionalProperties,omitempty"`
}

type schemaProperty struct {
	Type        string            `json:"type"`
	Title       string            `json:"title,omitempty"`
	Description string            `json:"description,omitempty"`
	Enum        []json.RawMessage `json:"enum,omitempty"`
	OneOf       []schemaChoice    `json:"oneOf,omitempty"`
	Const       json.RawMessage   `json:"const,omitempty"`
	Items       *schemaProperty   `json:"items,omitempty"`
	MinLength   *int              `json:"minLength,omitempty"`
	MaxLength   *int              `json:"maxLength,omitempty"`
	Pattern     string            `json:"pattern,omitempty"`
	Minimum     *float64          `json:"minimum,omitempty"`
	Maximum     *float64          `json:"maximum,omitempty"`
	MinItems    *int              `json:"minItems,omitempty"`
	MaxItems    *int              `json:"maxItems,omitempty"`
	UniqueItems bool              `json:"uniqueItems,omitempty"`
}

type schemaChoice struct {
	Const json.RawMessage `json:"const"`
	Title string          `json:"title,omitempty"`
}

func decodeStrict(raw json.RawMessage, out any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return ErrInvalid
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return ErrInvalid
	}
	return nil
}

// ValidateSchema accepts only a flat object whose fields are primitive values
// or arrays of strings. This is the portable subset shared by ACP and tools.
func ValidateSchema(raw json.RawMessage) error {
	if len(raw) == 0 || len(raw) > MaxSchemaBytes {
		return ErrInvalid
	}
	var doc schemaDocument
	if err := decodeStrict(raw, &doc); err != nil || doc.Type != "object" || len(doc.Title) > 500 || len(doc.Description) > 4000 || len(doc.Properties) == 0 || len(doc.Properties) > 64 {
		return ErrInvalid
	}
	if doc.AdditionalProperties != nil && *doc.AdditionalProperties {
		return ErrInvalid
	}
	required := make(map[string]bool, len(doc.Required))
	for _, name := range doc.Required {
		if name == "" || required[name] {
			return ErrInvalid
		}
		required[name] = true
	}
	for name, property := range doc.Properties {
		if strings.TrimSpace(name) == "" || len(name) > 200 || validateProperty(property, false) != nil {
			return ErrInvalid
		}
	}
	for name := range required {
		if _, ok := doc.Properties[name]; !ok {
			return ErrInvalid
		}
	}
	return nil
}

func validateProperty(p schemaProperty, arrayItem bool) error {
	if len(p.Title) > 500 || len(p.Description) > 4000 {
		return ErrInvalid
	}
	allowed := p.Type == "string" || p.Type == "number" || p.Type == "integer" || p.Type == "boolean"
	if arrayItem {
		allowed = p.Type == "string"
	}
	if p.Type == "array" && !arrayItem {
		allowed = p.Items != nil && validateProperty(*p.Items, true) == nil && len(p.Enum) == 0
	} else if p.Items != nil {
		return ErrInvalid
	}
	if !allowed {
		return ErrInvalid
	}
	if p.MinLength != nil && *p.MinLength < 0 || p.MaxLength != nil && *p.MaxLength < 0 || p.MinLength != nil && p.MaxLength != nil && *p.MinLength > *p.MaxLength {
		return ErrInvalid
	}
	if p.Pattern != "" {
		if _, err := regexp.Compile(p.Pattern); err != nil {
			return ErrInvalid
		}
	}
	if p.Minimum != nil && p.Maximum != nil && *p.Minimum > *p.Maximum {
		return ErrInvalid
	}
	if p.MinItems != nil && *p.MinItems < 0 || p.MaxItems != nil && *p.MaxItems < 0 || p.MinItems != nil && p.MaxItems != nil && *p.MinItems > *p.MaxItems {
		return ErrInvalid
	}
	if p.Type != "string" && (p.MinLength != nil || p.MaxLength != nil || p.Pattern != "") {
		return ErrInvalid
	}
	if p.Type != "number" && p.Type != "integer" && (p.Minimum != nil || p.Maximum != nil) {
		return ErrInvalid
	}
	if p.Type != "array" && (p.MinItems != nil || p.MaxItems != nil || p.UniqueItems) {
		return ErrInvalid
	}
	if len(p.Enum) > 0 && len(p.OneOf) > 0 || len(p.Const) > 0 && (len(p.Enum) > 0 || len(p.OneOf) > 0) {
		return ErrInvalid
	}
	for _, choice := range p.Enum {
		if !matchesType(choice, p.Type) {
			return ErrInvalid
		}
	}
	for _, choice := range p.OneOf {
		if len(choice.Const) == 0 || len(choice.Title) > 500 || !matchesType(choice.Const, p.Type) {
			return ErrInvalid
		}
	}
	if len(p.Const) > 0 && !matchesType(p.Const, p.Type) {
		return ErrInvalid
	}
	return nil
}

func matchesType(raw json.RawMessage, kind string) bool {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return false
	}
	switch kind {
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number":
		_, ok := v.(json.Number)
		return ok
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		_, err := n.Int64()
		return err == nil
	}
	return false
}

func ValidateAnswers(schema, answers json.RawMessage) error {
	if ValidateSchema(schema) != nil || len(answers) == 0 || len(answers) > MaxAnswersBytes {
		return ErrInvalid
	}
	var doc schemaDocument
	if decodeStrict(schema, &doc) != nil {
		return ErrInvalid
	}
	var values map[string]json.RawMessage
	if json.Unmarshal(answers, &values) != nil || values == nil {
		return ErrInvalid
	}
	for _, name := range doc.Required {
		if _, ok := values[name]; !ok {
			return fmt.Errorf("%w: required field %s", ErrInvalid, name)
		}
	}
	for name, raw := range values {
		property, ok := doc.Properties[name]
		if !ok {
			return ErrInvalid
		}
		if property.Type == "array" {
			var entries []json.RawMessage
			if json.Unmarshal(raw, &entries) != nil {
				return ErrInvalid
			}
			if property.MinItems != nil && len(entries) < *property.MinItems || property.MaxItems != nil && len(entries) > *property.MaxItems {
				return ErrInvalid
			}
			seen := map[string]bool{}
			for _, entry := range entries {
				if !matchesType(entry, "string") || !matchesChoices(entry, *property.Items) {
					return ErrInvalid
				}
				if property.UniqueItems {
					key := string(entry)
					if seen[key] {
						return ErrInvalid
					}
					seen[key] = true
				}
			}
		} else if !matchesType(raw, property.Type) || !matchesChoices(raw, property) || !matchesConstraints(raw, property) {
			return ErrInvalid
		}
	}
	return nil
}

func matchesChoices(value json.RawMessage, p schemaProperty) bool {
	choices := p.Enum
	if len(p.Const) > 0 {
		choices = []json.RawMessage{p.Const}
	}
	if len(p.OneOf) > 0 {
		choices = make([]json.RawMessage, 0, len(p.OneOf))
		for _, choice := range p.OneOf {
			choices = append(choices, choice.Const)
		}
	}
	if len(choices) == 0 {
		return true
	}
	var actual any
	if json.Unmarshal(value, &actual) != nil {
		return false
	}
	for _, raw := range choices {
		var candidate any
		if json.Unmarshal(raw, &candidate) == nil && reflect.DeepEqual(candidate, actual) {
			return true
		}
	}
	return false
}

func matchesConstraints(raw json.RawMessage, p schemaProperty) bool {
	if p.Type == "string" {
		var value string
		if json.Unmarshal(raw, &value) != nil {
			return false
		}
		n := len([]rune(value))
		if p.MinLength != nil && n < *p.MinLength || p.MaxLength != nil && n > *p.MaxLength {
			return false
		}
		if p.Pattern != "" {
			ok, err := regexp.MatchString(p.Pattern, value)
			return err == nil && ok
		}
	}
	if p.Type == "number" || p.Type == "integer" {
		var value float64
		if json.Unmarshal(raw, &value) != nil {
			return false
		}
		if p.Minimum != nil && value < *p.Minimum || p.Maximum != nil && value > *p.Maximum {
			return false
		}
	}
	return true
}

func ValidateCreate(in CreateRequest) error {
	message, _ := json.Marshal(strings.TrimSpace(in.Message))
	if in.QuestionID == "" || in.IdempotencyKey == "" || in.WorkspaceID == "" || in.ConversationID == "" || in.TurnID == "" || in.WaitOwnerInstance == "" || strings.TrimSpace(in.Message) == "" || len(message) > MaxMessageJSONBytes {
		return ErrInvalid
	}
	return ValidateSchema(in.Schema)
}

const deliveryPromptPrefix = "用户已对先前中断的结构化问题作出明确响应。不要重放原工具调用；请将以下持久化结果作为新的上下文继续处理。\n"

func questionAction(state string) (string, error) {
	switch state {
	case StateAnswered:
		return ActionAccept, nil
	case StateDeclined:
		return ActionDecline, nil
	case StateCancelled:
		return ActionCancel, nil
	case StateTimedOut:
		return "timed_out", nil
	default:
		return "", ErrInvalid
	}
}

// DeliveryContextJSON is the canonical bounded context delivered to a later
// Turn. It avoids HTML escaping expansion and never truncates an answer.
func DeliveryContextJSON(q Question) ([]byte, error) {
	action, err := questionAction(q.State)
	if err != nil {
		return nil, err
	}
	if q.State == StateAnswered && ValidateAnswers(q.Schema, q.Answers) != nil {
		return nil, ErrInvalid
	}
	if len(q.WaitReason) > 500 {
		return nil, ErrInvalid
	}
	value := struct {
		QuestionID         string          `json:"questionId"`
		Action             string          `json:"action"`
		Answers            json.RawMessage `json:"answers,omitempty"`
		InterruptionReason string          `json:"interruptionReason"`
	}{QuestionID: q.ID, Action: action, InterruptionReason: q.WaitReason}
	if q.State == StateAnswered {
		value.Answers = q.Answers
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err = encoder.Encode(value); err != nil {
		return nil, ErrInvalid
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

func DeliveryPrompt(q Question) (string, error) {
	data, err := DeliveryContextJSON(q)
	if err != nil {
		return "", err
	}
	prompt := deliveryPromptPrefix + string(data)
	if len([]byte(prompt)) > MaxDeliveryPromptBytes {
		return "", ErrInvalid
	}
	return prompt, nil
}

func ValidateRespond(in RespondRequest) error {
	if in.QuestionID == "" || in.IdempotencyKey == "" || in.ExpectedRevision == 0 {
		return ErrInvalid
	}
	if in.Action == ActionAccept {
		if len(in.Answers) == 0 {
			return ErrInvalid
		}
		return nil
	}
	if (in.Action == ActionDecline || in.Action == ActionCancel) && len(in.Answers) == 0 {
		return nil
	}
	return ErrInvalid
}

func ValidateDeliver(in DeliverRequest) error {
	if in.QuestionID == "" || in.IdempotencyKey == "" || in.ExpectedRevision == 0 || in.DeliveryTurnID == "" || (in.State != DeliveryAccepted && in.State != DeliveryUncertain) {
		return ErrInvalid
	}
	return nil
}
