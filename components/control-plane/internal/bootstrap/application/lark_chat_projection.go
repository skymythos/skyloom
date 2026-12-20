package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type larkChatConversationReader interface {
	GetConversation(context.Context, iam.Principal, string, string) (workspaceagent.ConversationDetail, error)
}

type larkChatPrincipalResolver interface {
	ResolveActivePrincipal(context.Context, string) (iam.Principal, error)
}

type larkDurableQuestionReader interface {
	ListUserQuestions(context.Context, iam.Principal, string, string) ([]userquestionv1.Question, error)
}

// larkChatProjectionSource combines the durable channel route with the
// Workspace Agent read model. The latter is the authority for both hosted
// group conversations and personal conversations stored in local SQLite.
type larkChatProjectionSource struct {
	store          conversation.PendingChatTurnStore
	reader         larkChatConversationReader
	principals     larkChatPrincipalResolver
	resolveBotName func(context.Context) string
	provider       string
	tenant         string

	mu     sync.Mutex
	cursor conversation.PendingChatTurnCursor
}

func newLarkChatProjectionSource(store conversation.PendingChatTurnStore, reader larkChatConversationReader, principals larkChatPrincipalResolver, provider, tenant string) (*larkChatProjectionSource, error) {
	if store == nil || reader == nil || principals == nil || strings.TrimSpace(provider) == "" || strings.TrimSpace(tenant) == "" {
		return nil, conversation.ErrInvalid
	}
	return &larkChatProjectionSource{store: store, reader: reader, principals: principals, provider: provider, tenant: tenant}, nil
}

// ListProgressCandidates advances a scope-local cursor before reading remote
// conversations. One unavailable personal environment therefore cannot make
// every later binding invisible forever; the next poll continues after it.
func (source *larkChatProjectionSource) ListProgressCandidates(ctx context.Context, limit int) ([]conversation.ProgressCandidate, error) {
	if source == nil || limit <= 0 {
		return nil, conversation.ErrInvalid
	}
	bindings, err := source.nextBindings(ctx, limit)
	if err != nil {
		return nil, err
	}
	values := make([]conversation.ProgressCandidate, 0, len(bindings))
	projectionErrors := make([]error, 0)
	for _, binding := range bindings {
		principal, resolveErr := source.principals.ResolveActivePrincipal(ctx, binding.UserID)
		if resolveErr != nil {
			projectionErrors = append(projectionErrors, fmt.Errorf("resolve Lark chat execution identity: %w", resolveErr))
			continue
		}
		detail, readErr := source.reader.GetConversation(ctx, principal, binding.WorkspaceID, binding.ConversationID)
		if readErr != nil {
			projectionErrors = append(projectionErrors, fmt.Errorf("read Lark chat conversation: %w", readErr))
			continue
		}
		candidate, ok := projectLarkChatTurn(binding, detail)
		if ok {
			if source.resolveBotName != nil && strings.TrimSpace(candidate.AssistantName) == "" {
				candidate.AssistantName = source.resolveBotName(ctx)
			}
			if detail.Conversation.Type == workspaceagent.ConversationTypeAgentSession {
				if questions, supported := source.reader.(larkDurableQuestionReader); supported {
					items, questionErr := questions.ListUserQuestions(ctx, principal, binding.WorkspaceID, binding.ConversationID)
					if questionErr != nil {
						projectionErrors = append(projectionErrors, fmt.Errorf("read durable user questions: %w", questionErr))
					} else if question := pendingDurableQuestion(items, binding.TurnID); question != nil {
						candidate.Question = question
					}
				}
			}
			values = append(values, candidate)
		}
	}
	return values, errors.Join(projectionErrors...)
}

func (source *larkChatProjectionSource) nextBindings(ctx context.Context, limit int) ([]conversation.PendingChatTurn, error) {
	source.mu.Lock()
	defer source.mu.Unlock()
	values, err := source.store.ListPendingChatTurns(ctx, source.provider, source.tenant, source.cursor, limit)
	if err != nil {
		return nil, err
	}
	if len(values) == 0 && !source.cursor.CreatedAt.IsZero() {
		source.cursor = conversation.PendingChatTurnCursor{}
		values, err = source.store.ListPendingChatTurns(ctx, source.provider, source.tenant, source.cursor, limit)
		if err != nil {
			return nil, err
		}
	}
	if len(values) > 0 {
		last := values[len(values)-1]
		source.cursor = conversation.PendingChatTurnCursor{CreatedAt: last.CreatedAt, Provider: last.Locator.Provider, TenantID: last.Locator.TenantID, ExternalMessageID: last.ExternalMessageID}
	}
	return values, nil
}

func projectLarkChatTurn(binding conversation.PendingChatTurn, detail workspaceagent.ConversationDetail) (conversation.ProgressCandidate, bool) {
	var turn *workspaceagent.Turn
	for i := range detail.Turns {
		if detail.Turns[i].ID == binding.TurnID {
			turn = &detail.Turns[i]
			break
		}
	}
	if turn == nil {
		return conversation.ProgressCandidate{}, false
	}
	candidate := conversation.ProgressCandidate{
		Locator: binding.Locator, ConversationID: binding.ConversationID, TurnID: binding.TurnID,
		TurnStatus: string(turn.Status), FailureMessage: turn.FailureMessage, FailureCode: turn.FailureCode,
		StartedAt: turn.CreatedAt, CompletedAt: turn.CompletedAt, CardMessageID: binding.CardMessageID,
		ActionContext: &conversation.CardActionContext{TurnID: binding.TurnID, ConversationID: binding.ConversationID, ExternalThreadID: binding.Locator.ExternalThreadID},
	}
	var storedAnswer strings.Builder
	for _, message := range detail.Messages {
		if message.TurnID == binding.TurnID && message.Role == "assistant" {
			if storedAnswer.Len() > 0 {
				storedAnswer.WriteString("\n\n")
			}
			storedAnswer.WriteString(message.Text)
		}
	}
	candidate.Answer = storedAnswer.String()
	projectLarkChatEvents(&candidate, detail.Events)
	if candidate.TurnStatus == string(workspaceagent.TurnSucceeded) || candidate.TurnStatus == string(workspaceagent.TurnFailed) || candidate.TurnStatus == string(workspaceagent.TurnCanceled) {
		candidate.Permission = nil
	}
	return candidate, true
}

func projectLarkChatEvents(candidate *conversation.ProgressCandidate, events []workspaceagent.Event) {
	events = append([]workspaceagent.Event(nil), events...)
	sort.SliceStable(events, func(i, j int) bool { return events[i].Cursor < events[j].Cursor })
	resolved := map[string]bool{}
	answeredQuestions := map[string]bool{}
	var permissions []*conversation.CardPermission
	var streamedAnswer strings.Builder
	for _, event := range events {
		if event.Type != workspaceagent.EventTurnAccepted {
			continue
		}
		var payload struct {
			QuestionResponse *workspaceagent.QuestionResponse `json:"questionResponse"`
		}
		if json.Unmarshal(event.Data, &payload) == nil && payload.QuestionResponse != nil && payload.QuestionResponse.TurnID == candidate.TurnID {
			answeredQuestions[payload.QuestionResponse.QuestionID] = true
		}
	}
	for _, event := range events {
		if event.TurnID != candidate.TurnID {
			continue
		}
		if event.Cursor > candidate.Sequence {
			candidate.Sequence = event.Cursor
		}
		switch event.Type {
		case workspaceagent.EventPlanUpdated:
			candidate.PlanEvent = nativePlanFrame(event.Data)
		case workspaceagent.EventQuestionRequested:
			var question agentruntime.NativeQuestion
			if json.Unmarshal(event.Data, &question) == nil && question.ID != "" && strings.TrimSpace(question.Message) != "" && !answeredQuestions[question.ID] {
				candidate.Question = &conversation.CardQuestion{ID: question.ID, Message: question.Message, Options: append([]string(nil), question.Options...)}
			}
		case workspaceagent.EventAgentACP:
			var frame agentbotv1.Event
			if json.Unmarshal(event.Data, &frame) != nil {
				continue
			}
			if frame.Sequence > candidate.Sequence {
				candidate.Sequence = frame.Sequence
			}
			switch frame.Kind {
			case "plan":
				candidate.PlanEvent = event.Data
			case "tool":
				candidate.ToolEvents = append(candidate.ToolEvents, event.Data)
			case "message":
				streamedAnswer.WriteString(frame.Text)
			case "permission":
				if frame.Permission != nil && frame.Permission.ID != "" {
					permissions = append(permissions, cardPermission(frame.Permission))
				}
			case "permission_resolved":
				if frame.Permission != nil {
					resolved[frame.Permission.ID] = true
				}
			}
		}
	}
	if candidate.Answer == "" {
		candidate.Answer = streamedAnswer.String()
	}
	for i := len(permissions) - 1; i >= 0; i-- {
		if !resolved[permissions[i].ID] {
			candidate.Permission = permissions[i]
			break
		}
	}
	for left, right := 0, len(candidate.ToolEvents)-1; left < right; left, right = left+1, right-1 {
		candidate.ToolEvents[left], candidate.ToolEvents[right] = candidate.ToolEvents[right], candidate.ToolEvents[left]
	}
	if len(candidate.ToolEvents) > 5 {
		candidate.ToolEvents = candidate.ToolEvents[:5]
	}
}

func pendingDurableQuestion(values []userquestionv1.Question, turnID string) *conversation.CardQuestion {
	var selected *userquestionv1.Question
	for i := range values {
		value := &values[i]
		if value.State != userquestionv1.StatePending || value.TurnID != turnID && value.ParentTurnID != turnID {
			continue
		}
		if selected == nil || selected.CreatedAt.Before(value.CreatedAt) {
			selected = value
		}
	}
	if selected == nil {
		return nil
	}
	return &conversation.CardQuestion{ID: selected.ID, Message: selected.Message, Source: "durable", Schema: append(json.RawMessage(nil), selected.Schema...), Revision: selected.Revision}
}

func nativePlanFrame(data json.RawMessage) json.RawMessage {
	var value struct {
		Entries json.RawMessage `json:"entries"`
	}
	if json.Unmarshal(data, &value) != nil || len(value.Entries) == 0 {
		return nil
	}
	encoded, _ := json.Marshal(struct {
		Kind string `json:"kind"`
		Data struct {
			Entries json.RawMessage `json:"entries"`
		} `json:"data"`
	}{Kind: "plan", Data: struct {
		Entries json.RawMessage `json:"entries"`
	}{Entries: value.Entries}})
	return encoded
}

func cardPermission(value *agentbotv1.Permission) *conversation.CardPermission {
	permission := &conversation.CardPermission{ID: value.ID, Title: value.Title, Options: make([]conversation.CardPermissionOption, 0, len(value.Options))}
	for _, option := range value.Options {
		permission.Options = append(permission.Options, conversation.CardPermissionOption{ID: option.ID, Name: option.Name, Kind: option.Kind})
	}
	return permission
}
