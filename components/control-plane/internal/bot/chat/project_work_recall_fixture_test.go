package workspaceagent_test

import (
	"context"
	"encoding/json"
	"sort"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// fakeProjectWorkRecall 只模拟跨组件 typed 读边界；真实 SQL 截断与 RPC 大历史另有 Runner 回归。
func fakeProjectWorkRecall(ctx context.Context, r *threadToolRepository, request api.Request) (json.RawMessage, error) {
	var q api.ProjectWorkRecallRequest
	if json.Unmarshal(request.Value, &q) != nil {
		return nil, workspaceagent.ErrInvalid
	}
	threads := []api.Thread{r.thread}
	if raw, ok := r.response["project.thread.list"]; ok && json.Unmarshal(raw, &threads) != nil {
		return nil, workspaceagent.ErrAgentServerUnavailable
	}
	result := api.ProjectWorkRecallResponse{Items: []api.ProjectWorkRecallThread{}, Messages: []api.ProjectWorkRecallMessage{}}
	if q.ThreadID == "" {
		return fakeRecallDirectory(q, threads, result)
	}
	for _, thread := range threads {
		if thread.ID == q.ThreadID {
			return fakeRecallContext(ctx, r, q, thread, result)
		}
	}
	return nil, workspaceagent.ErrNotFound
}

func fakeRecallDirectory(q api.ProjectWorkRecallRequest, threads []api.Thread, result api.ProjectWorkRecallResponse) (json.RawMessage, error) {
	sort.Slice(threads, func(i, j int) bool { return threads[i].ID < threads[j].ID })
	for _, thread := range threads {
		if thread.ID > q.AfterThreadID && workspaceagent.ProjectWorkMatches(q.Query, thread.ID, thread.WorkItemID, thread.Title, thread.Objective) {
			result.Items = append(result.Items, fakeRecallWork(thread))
		}
	}
	if len(result.Items) > q.Limit {
		result.Items = result.Items[:q.Limit]
		result.NextThreadID = result.Items[len(result.Items)-1].ID
	}
	return json.Marshal(result)
}

func fakeRecallWork(th api.Thread) api.ProjectWorkRecallThread {
	work := api.ProjectWorkRecallThread{ID: th.ID, Revision: th.Revision, UserID: th.Context.Project.UserID, WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ParentConversationID: th.ParentConversationID, Kind: th.Kind, WorkItemID: th.WorkItemID, OperationRevision: th.OperationRevision, RequirementsRevision: th.RequirementsRevision, ExecutionGeneration: th.ExecutionGeneration, Title: th.Title, Objective: th.Objective, State: th.State, ReviewStatus: th.ReviewStatus, Archived: th.Archived, SourceTurnID: th.SourceTurnID, ProjectRevision: th.Context.Project.Revision, LastTurnStatus: th.LastTurnStatus, ActiveTurnCount: th.ActiveTurnCount, AcceptanceCriteria: []string{}}
	for _, criterion := range th.AcceptanceCriteria[:min(8, len(th.AcceptanceCriteria))] {
		work.AcceptanceCriteria = append(work.AcceptanceCriteria, workspaceagent.ProjectWorkText(criterion, 160))
	}
	if th.Overview != nil && th.Overview.LatestDelivery != nil {
		work.LatestDeliveryID = th.Overview.LatestDelivery.ID
	}
	return work
}

func fakeRecallContext(ctx context.Context, r *threadToolRepository, q api.ProjectWorkRecallRequest, th api.Thread, result api.ProjectWorkRecallResponse) (json.RawMessage, error) {
	detail, err := r.GetConversation(ctx, r.project.UserID, r.project.WorkspaceID, th.ID)
	if err != nil || detail.Conversation.ProjectID != th.ProjectID {
		return nil, workspaceagent.ErrForbidden
	}
	if th.Overview != nil && th.Overview.LatestDelivery != nil && th.Overview.LatestDelivery.ThreadID != th.ID {
		return nil, workspaceagent.ErrForbidden
	}
	work := fakeRecallWork(th)
	result.Work = &work
	if q.MetadataOnly {
		return json.Marshal(result)
	}
	result.Source = &api.ProjectWorkRecallSource{Status: "unavailable", Messages: []api.ProjectWorkRecallMessage{}}
	source := fakeRecallSource(ctx, r, q, th)
	if q.MessageID != "" {
		return fakeRecallSelectedMessage(q, detail.Messages, source, result)
	}
	if !q.ReadSource {
		result.Messages, result.BeforeMessageID, err = fakeRecallMessagePage(q.ThreadID, detail.Messages, q.BeforeMessageID, q.Limit)
		if err != nil {
			return nil, err
		}
	}
	limit, before := 2, ""
	if q.ReadSource {
		limit, before = q.Limit, q.BeforeMessageID
	}
	result.Source.TurnID = th.SourceTurnID
	result.Source.Messages, result.Source.BeforeMessageID, err = fakeRecallMessagePage(th.ParentConversationID, source, before, limit)
	if len(result.Source.Messages) > 0 {
		result.Source.Status = "available"
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

func fakeRecallSource(ctx context.Context, r *threadToolRepository, q api.ProjectWorkRecallRequest, th api.Thread) []workspaceagent.Message {
	parent, _ := r.GetConversation(ctx, r.project.UserID, r.project.WorkspaceID, th.ParentConversationID)
	id := th.SourceTurnID
	if q.SourceTurnID != "" {
		id = q.SourceTurnID
	}
	items := []workspaceagent.Message{}
	for _, message := range parent.Messages {
		if id != "" && message.TurnID == id {
			items = append(items, message)
		}
	}
	return items
}

func fakeRecallSelectedMessage(q api.ProjectWorkRecallRequest, messages, source []workspaceagent.Message, result api.ProjectWorkRecallResponse) (json.RawMessage, error) {
	if q.ReadSource {
		messages = source
	}
	for _, message := range messages {
		if message.ID == q.MessageID {
			if q.TextOffset > len([]rune(message.Text)) {
				return nil, workspaceagent.ErrInvalid
			}
			chunk := fakeRecallChunk(message, q.TextOffset)
			result.Message = &chunk
			return json.Marshal(result)
		}
	}
	return nil, workspaceagent.ErrNotFound
}

func fakeRecallMessagePage(conversation string, messages []workspaceagent.Message, before string, limit int) ([]api.ProjectWorkRecallMessage, string, error) {
	end := len(messages)
	if before != "" {
		end = -1
		for index, message := range messages {
			if message.ID == before {
				end = index
			}
		}
		if end < 0 {
			return nil, "", workspaceagent.ErrNotFound
		}
	}
	start := max(0, end-limit)
	items := []api.ProjectWorkRecallMessage{}
	for _, message := range messages[start:end] {
		if message.ConversationID != conversation {
			return nil, "", workspaceagent.ErrForbidden
		}
		items = append(items, fakeRecallChunk(message, 0))
	}
	next := ""
	if start > 0 {
		next = messages[start].ID
	}
	return items, next, nil
}

func fakeRecallChunk(message workspaceagent.Message, offset int) api.ProjectWorkRecallMessage {
	text := []rune(message.Text)
	end := min(len(text), offset+api.ProjectWorkRecallTextLimit)
	chunk := api.ProjectWorkRecallMessage{ID: message.ID, ConversationID: message.ConversationID, TurnID: message.TurnID, Role: message.Role, Text: string(text[offset:end]), TextOffset: offset, TextTruncated: end < len(text)}
	if chunk.TextTruncated {
		chunk.NextTextOffset = end
	}
	return chunk
}
