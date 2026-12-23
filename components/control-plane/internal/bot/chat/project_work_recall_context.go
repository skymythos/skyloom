package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectWorkMessageChunk struct {
	ID             string                      `json:"id"`
	ConversationID string                      `json:"conversationId"`
	TurnID         string                      `json:"turnId,omitempty"`
	Role           string                      `json:"role"`
	Text           string                      `json:"text"`
	TextOffset     int                         `json:"textOffset"`
	TextTruncated  bool                        `json:"textTruncated"`
	Next           *projectWorkRecallArguments `json:"next,omitempty"`
}

type projectWorkSource struct {
	Origin            string                      `json:"origin,omitempty"`
	TurnID            string                      `json:"turnId,omitempty"`
	Status            string                      `json:"status"`
	Messages          []projectWorkMessageChunk   `json:"messages"`
	MessagesTruncated bool                        `json:"messagesTruncated"`
	NextHistory       *projectWorkRecallArguments `json:"nextHistory,omitempty"`
}

type projectWorkContext struct {
	Work                  projectWorkSummary          `json:"work"`
	AcceptanceCriteria    []string                    `json:"acceptanceCriteria"`
	CriteriaTruncated     bool                        `json:"criteriaTruncated"`
	ReviewNote            string                      `json:"reviewNote,omitempty"`
	FrozenProjectRevision uint64                      `json:"frozenProjectRevision"`
	Messages              []projectWorkMessageChunk   `json:"messages"`
	NextHistory           *projectWorkRecallArguments `json:"nextHistory,omitempty"`
	Source                projectWorkSource           `json:"source"`
	DispatchStatus        string                      `json:"dispatchStatus"`
	ReferencesTruncated   bool                        `json:"referencesTruncated"`
}

// recallProjectWorkContext 沿已授权 Thread 展开消息、来源和交付引用，不把全文历史灌入模型。
// beforeMessageId 是该 Thread 内的排他锚点；messageId/textOffset 按 Unicode 字符续读。
// 例如 1500 字消息的首段返回 1200 字与 offset=1200；其他工作里的消息 ID 返回 ErrNotFound。
func (a *Application) recallProjectWorkContext(ctx context.Context, p iam.Principal, turn Turn, scope projectThreadScope, q projectWorkRecallArguments) (json.RawMessage, error) {
	page, err := a.readProjectWorkContextPage(ctx, p, turn, scope, q)
	if err != nil {
		return nil, err
	}
	if q.MessageID != "" {
		if page.Message == nil {
			return nil, ErrNotFound
		}
		return json.Marshal(projectWorkRPCChunk(q.ThreadID, *page.Message))
	}
	thread := recallWorkThread(*page.Work)
	work := summarizeProjectWork(thread)
	status, truncated, err := a.appendProjectWorkReferences(ctx, p, turn, scope, thread, &work)
	if err != nil {
		return nil, err
	}
	result := projectWorkContext{Work: work, AcceptanceCriteria: page.Work.AcceptanceCriteria, CriteriaTruncated: page.Work.CriteriaTruncated, ReviewNote: page.Work.ReviewNote, FrozenProjectRevision: page.Work.ProjectRevision, Messages: []projectWorkMessageChunk{}, DispatchStatus: status, ReferencesTruncated: truncated, Source: projectWorkSource{Status: "unavailable", Messages: []projectWorkMessageChunk{}}}
	for _, message := range page.Messages {
		result.Messages = append(result.Messages, projectWorkRPCChunk(q.ThreadID, message))
	}
	if page.BeforeMessageID != "" {
		result.NextHistory = &projectWorkRecallArguments{ThreadID: q.ThreadID, BeforeMessageID: page.BeforeMessageID, Limit: q.Limit}
	}
	if page.Source != nil {
		result.Source = projectWorkRPCSource(q.ThreadID, *page.Source, q.Limit)
	}
	return marshalProjectWorkContext(result, q)
}

func (a *Application) readProjectWorkContextPage(ctx context.Context, p iam.Principal, turn Turn, scope projectThreadScope, q projectWorkRecallArguments) (api.ProjectWorkRecallResponse, error) {
	meta, err := a.readProjectWorkPage(ctx, p, turn, scope, api.ProjectWorkRecallRequest{ThreadID: q.ThreadID, Limit: 1, MetadataOnly: true})
	if err != nil {
		return api.ProjectWorkRecallResponse{}, err
	}
	if meta.Work == nil {
		return api.ProjectWorkRecallResponse{}, ErrAgentServerUnavailable
	}
	source, err := a.recallDispatchSourceIdentity(ctx, p, turn, scope, *meta.Work)
	if err != nil {
		return api.ProjectWorkRecallResponse{}, err
	}
	page, err := a.readProjectWorkPage(ctx, p, turn, scope, api.ProjectWorkRecallRequest{ThreadID: q.ThreadID, Limit: q.Limit, BeforeMessageID: q.BeforeMessageID, MessageID: q.MessageID, TextOffset: q.TextOffset, ReadSource: q.ReadSource, SourceTurnID: source.TurnID, SourceMessageID: source.MessageID})
	if err != nil {
		return api.ProjectWorkRecallResponse{}, err
	}
	if page.Work == nil {
		return api.ProjectWorkRecallResponse{}, ErrAgentServerUnavailable
	}
	return page, nil
}

func projectWorkRPCChunk(thread string, message api.ProjectWorkRecallMessage) projectWorkMessageChunk {
	chunk := projectWorkMessageChunk{ID: message.ID, ConversationID: message.ConversationID, TurnID: message.TurnID, Role: message.Role, Text: message.Text, TextOffset: message.TextOffset, TextTruncated: message.TextTruncated}
	if message.TextTruncated {
		chunk.Next = &projectWorkRecallArguments{ThreadID: thread, MessageID: message.ID, TextOffset: message.NextTextOffset, ReadSource: message.ConversationID != thread}
	}
	return chunk
}

func projectWorkRPCSource(thread string, source api.ProjectWorkRecallSource, limit int) projectWorkSource {
	result := projectWorkSource{Origin: source.Origin, TurnID: source.TurnID, Status: source.Status, Messages: []projectWorkMessageChunk{}, MessagesTruncated: source.BeforeMessageID != ""}
	for _, message := range source.Messages {
		result.Messages = append(result.Messages, projectWorkRPCChunk(thread, message))
	}
	if source.BeforeMessageID != "" {
		result.NextHistory = &projectWorkRecallArguments{ThreadID: thread, ReadSource: true, BeforeMessageID: source.BeforeMessageID, Limit: limit}
	}
	return result
}

func marshalProjectWorkContext(result projectWorkContext, q projectWorkRecallArguments) (json.RawMessage, error) {
	for {
		raw, err := json.Marshal(result)
		if err != nil || len(raw) <= 96<<10 {
			return raw, err
		}
		if len(result.Messages) > 1 {
			result.Messages = result.Messages[1:]
			next := projectWorkRecallArguments{ThreadID: q.ThreadID, BeforeMessageID: result.Messages[0].ID, Limit: q.Limit}
			result.NextHistory = &next
			continue
		}
		if len(result.Source.Messages) > 1 {
			result.Source.Messages = result.Source.Messages[1:]
			result.Source.MessagesTruncated = true
			next := projectWorkRecallArguments{ThreadID: q.ThreadID, ReadSource: true, BeforeMessageID: result.Source.Messages[0].ID, Limit: q.Limit}
			result.Source.NextHistory = &next
			continue
		}
		return nil, ErrInvalid
	}
}

func (a *Application) appendProjectWorkReferences(ctx context.Context, p iam.Principal, turn Turn, scope projectThreadScope, thread api.Thread, work *projectWorkSummary) (string, bool, error) {
	if err := appendProjectWorkDelivery(thread, work); err != nil {
		return "", false, err
	}
	if thread.WorkItemID == "" || thread.OperationRevision == 0 {
		return "not_recorded", false, nil
	}
	if a.dispatches == nil {
		return "unavailable", false, nil
	}
	op, err := a.GetProjectThreadDispatch(ctx, p, turn.WorkspaceID, scope.project.ID, turn.ConversationID, thread.WorkItemID, thread.OperationRevision)
	if errors.Is(err, ErrNotFound) {
		return "unavailable", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !projectWorkOperationScope(op, p, turn, scope) || op.ThreadID != thread.ID {
		return "", false, ErrForbidden
	}
	work.References = append(work.References, projectWorkDispatchReference(op.WorkItemID, op.OperationRevision))
	for _, dependency := range op.Dependencies[:min(8, len(op.Dependencies))] {
		work.References = append(work.References, projectWorkDispatchReference(dependency.WorkItemID, dependency.OperationRevision))
	}
	return "available", len(op.Dependencies) > 8, nil
}

func appendProjectWorkDelivery(thread api.Thread, work *projectWorkSummary) error {
	if thread.Overview == nil || thread.Overview.LatestDelivery == nil {
		return nil
	}
	delivery := thread.Overview.LatestDelivery
	if delivery.ThreadID != thread.ID || delivery.ID == "" {
		return ErrForbidden
	}
	work.References = append(work.References, projectWorkReference{Kind: "delivery", Tool: "project_thread_delivery_get__v1", Arguments: map[string]string{"threadId": thread.ID, "deliveryId": delivery.ID}})
	return nil
}
