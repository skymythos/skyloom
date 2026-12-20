package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type conversationHistoryRepository interface {
	GetConversationPage(context.Context, string, string, string, api.HistoryQuery) (ConversationDetail, error)
	GetConversationEventHistory(context.Context, string, string, string, api.EventHistoryQuery) (api.EventHistoryPage, error)
}

// GetConversationPage 读取有界历史页；尚无分页能力的托管实现保留完整读取合同。
// 最近50条 → 消息页与同事务水位；非法游标 → ErrInvalid，跨所有者仍由仓库拒绝。
func (s *Service) GetConversationPage(ctx context.Context, user, workspace, id string, query api.HistoryQuery) (ConversationDetail, error) {
	user, workspace, id = strings.TrimSpace(user), strings.TrimSpace(workspace), strings.TrimSpace(id)
	if user == "" || workspace == "" || id == "" || !validHistoryQuery(query) {
		return ConversationDetail{}, ErrInvalid
	}
	repository, ok := s.repository.(conversationHistoryRepository)
	if !ok {
		return s.GetConversation(ctx, user, workspace, id)
	}
	detail, err := repository.GetConversationPage(ctx, user, workspace, id, query)
	if err != nil {
		return ConversationDetail{}, err
	}
	if detail.History == nil || detail.History.EventsComplete {
		return withMessageContent(detail), nil
	}
	// 缺少历史事件时，Content=nil仍表示旧正文尚未投影，不能伪造为权威的纯文本正文。
	return detail, nil
}

func validHistoryQuery(query api.HistoryQuery) bool {
	if query.Limit < 0 || query.Limit > 200 {
		return false
	}
	locations := 0
	if query.Before != nil {
		locations++
		if query.Before.Ordinal < 0 || !historyID(query.Before.ID) {
			return false
		}
	}
	for _, id := range []string{query.MessageID, query.TurnID} {
		if id == "" {
			continue
		}
		if !historyID(id) {
			return false
		}
		locations++
	}
	return locations <= 1
}

func historyID(value string) bool {
	return value != "" && len(value) <= 512 && strings.TrimSpace(value) == value && !strings.ContainsAny(value, "\x00\r\n")
}

func validEventHistoryQuery(query api.EventHistoryQuery) bool {
	if query.AfterCursor > query.ThroughCursor || query.Limit < 0 || query.Limit > 256 || len(query.TurnIDs) > 200 {
		return false
	}
	if query.TurnIDs != nil && len(query.TurnIDs) == 0 {
		return false
	}
	seen := make(map[string]bool, len(query.TurnIDs))
	for _, id := range query.TurnIDs {
		if !historyID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// GetConversationEventHistory 固定历史上界；实时订阅的游标不由这次补页推进。
func (s *Service) GetConversationEventHistory(ctx context.Context, user, workspace, id string, query api.EventHistoryQuery) (api.EventHistoryPage, error) {
	user, workspace, id = strings.TrimSpace(user), strings.TrimSpace(workspace), strings.TrimSpace(id)
	if user == "" || workspace == "" || id == "" || !validEventHistoryQuery(query) {
		return api.EventHistoryPage{}, ErrInvalid
	}
	if repository, ok := s.repository.(conversationHistoryRepository); ok {
		return repository.GetConversationEventHistory(ctx, user, workspace, id, query)
	}
	detail, err := s.GetConversation(ctx, user, workspace, id)
	if err != nil {
		return api.EventHistoryPage{}, err
	}
	return legacyEventHistory(detail, query)
}

func (r *LocalConversationRepository) GetConversationPage(ctx context.Context, user, workspace, id string, query api.HistoryQuery) (ConversationDetail, error) {
	binding, err := r.historyBinding(ctx, user, workspace, id)
	if err != nil {
		return ConversationDetail{}, err
	}
	if hostedInControlPlane(binding.Type) {
		return r.PostgresRepository.GetConversationPage(ctx, user, workspace, id, query)
	}
	if r.usePGAuthority() {
		return r.getPGConversationPage(ctx, user, workspace, id, query)
	}
	value, err := json.Marshal(query)
	if err != nil {
		return ConversationDetail{}, err
	}
	var detail ConversationDetail
	err = r.call(ctx, user, api.Request{Operation: api.OperationDetailPage, WorkspaceID: workspace, ConversationID: id, Value: value}, &detail)
	if errors.Is(err, ErrInvalid) && query.Before == nil && query.MessageID == "" && query.TurnID == "" {
		// 旧Runner将未知操作报告为invalid，只能兼容性回退最新页。
		// 此旧错误合同也无法区分新版数据损坏；定位页、不可用及撤权均不能降级。
		return r.GetConversation(ctx, user, workspace, id)
	}
	if err != nil {
		return ConversationDetail{}, err
	}
	for _, turn := range detail.Turns {
		r.resumePersonalChat(ctx, Acceptance{Turn: turn})
	}
	marked := []Conversation{detail.Conversation}
	if err = r.markIMOrigins(ctx, user, workspace, marked); err != nil {
		return ConversationDetail{}, err
	}
	detail.Conversation = marked[0]
	return detail, nil
}

func (r *LocalConversationRepository) historyBinding(ctx context.Context, user, workspace, id string) (Conversation, error) {
	binding, err := r.GetConversationBinding(ctx, user, id)
	if err == nil && binding.WorkspaceID != workspace {
		err = ErrNotFound
	}
	return binding, err
}

func (r *LocalConversationRepository) GetConversationEventHistory(ctx context.Context, user, workspace, id string, query api.EventHistoryQuery) (api.EventHistoryPage, error) {
	binding, err := r.historyBinding(ctx, user, workspace, id)
	if err != nil {
		return api.EventHistoryPage{}, err
	}
	if hostedInControlPlane(binding.Type) {
		return r.PostgresRepository.GetConversationEventHistory(ctx, user, workspace, id, query)
	}
	if r.usePGAuthority() {
		return r.getPGConversationEventHistory(ctx, user, workspace, id, query)
	}
	value, err := json.Marshal(query)
	if err != nil {
		return api.EventHistoryPage{}, err
	}
	var page api.EventHistoryPage
	err = r.call(ctx, user, api.Request{Operation: api.OperationEventHistory, WorkspaceID: workspace, ConversationID: id, Value: value}, &page)
	return page, err
}

func legacyEventHistory(detail ConversationDetail, query api.EventHistoryQuery) (api.EventHistoryPage, error) {
	var all []api.Event
	if err := convertLocal(detail.Events, &all); err != nil {
		return api.EventHistoryPage{}, err
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Cursor < all[j].Cursor })
	if !legacyHistorySnapshotExists(all, query.ThroughCursor) {
		return api.EventHistoryPage{}, ErrConflict
	}
	limit := query.Limit
	if limit == 0 {
		limit = 128
	}
	turns := make(map[string]bool, len(query.TurnIDs))
	for _, id := range query.TurnIDs {
		turns[id] = true
	}
	page := api.EventHistoryPage{Events: []api.Event{}, ThroughCursor: query.ThroughCursor}
	for _, event := range all {
		if !eventInHistoryRange(event, query, turns) {
			continue
		}
		if len(page.Events) == limit {
			cursor := page.Events[len(page.Events)-1].Cursor
			page.HasMore, page.NextCursor = true, &cursor
			break
		}
		page.Events = append(page.Events, event)
	}
	return page, nil
}

func legacyHistorySnapshotExists(events []api.Event, through uint64) bool {
	if len(events) == 0 {
		return through == 0
	}
	return through <= events[len(events)-1].Cursor
}

func eventInHistoryRange(event api.Event, query api.EventHistoryQuery, turns map[string]bool) bool {
	return event.Cursor > query.AfterCursor && event.Cursor <= query.ThroughCursor && (query.TurnIDs == nil || turns[event.TurnID])
}
