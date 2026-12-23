package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// ListPersonalConversationPage 将群容器排除下推数据源，避免过滤发生在分页之后。
func (r *LocalConversationRepository) ListPersonalConversationPage(ctx context.Context, owner, workspace string, kind ConversationType, query api.ConversationListQuery) (ConversationPage, error) {
	if !validConversationListScope(owner, workspace, kind, query) {
		return ConversationPage{}, ErrInvalid
	}
	query, err := r.personalDirectoryQuery(ctx, owner, workspace, query)
	if err != nil {
		return ConversationPage{}, err
	}
	if kind == "" && query.Offset != 0 {
		// 完整兼容路径已按旧合同标注来源，无需再次查询并标注同一页。
		return r.mixedConversationPage(ctx, owner, workspace, query)
	}
	page, err := r.readConversationDirectoryPage(ctx, owner, workspace, kind, query)
	if err != nil {
		return ConversationPage{}, err
	}
	if err = r.markIMOrigins(ctx, owner, workspace, page.Items); err != nil {
		return ConversationPage{}, err
	}
	return page, nil
}

func (r *LocalConversationRepository) personalDirectoryQuery(ctx context.Context, owner, workspace string, query api.ConversationListQuery) (api.ConversationListQuery, error) {
	if r.GroupExecutions == nil {
		return query, nil
	}
	groups, err := r.GroupExecutions(ctx, owner, workspace)
	if err != nil {
		return query, err
	}
	query.ExcludedIDs = append([]string{}, query.ExcludedIDs...)
	for id := range groups {
		query.ExcludedIDs = append(query.ExcludedIDs, id)
	}
	return query, nil
}

func (r *LocalConversationRepository) readConversationDirectoryPage(ctx context.Context, owner, workspace string, kind ConversationType, query api.ConversationListQuery) (ConversationPage, error) {
	switch {
	case hostedInControlPlane(kind):
		return r.ListConversationPage(ctx, owner, workspace, kind, query)
	case kind == ConversationTypeAgentSession:
		return r.nativeConversationPage(ctx, owner, workspace, query)
	default:
		return r.mixedConversationPage(ctx, owner, workspace, query)
	}
}

func (r *LocalConversationRepository) nativeConversationPage(ctx context.Context, owner, workspace string, query api.ConversationListQuery) (ConversationPage, error) {
	if r.usePGAuthority() {
		return r.pgConversationPage(ctx, owner, workspace, query)
	}
	value, err := json.Marshal(query)
	if err != nil {
		return ConversationPage{}, err
	}
	var result api.ConversationListPage
	err = r.call(ctx, owner, api.Request{Operation: api.OperationConversationListPage, WorkspaceID: workspace, Value: value}, &result)
	if errors.Is(err, ErrInvalid) {
		// 旧 Runner 以 invalid 表示未知操作；完整 list 同样保留真实读错误。
		return r.legacyNativeConversationPage(ctx, owner, workspace, query)
	}
	if err != nil {
		return ConversationPage{}, err
	}
	if result.Total < 0 || len(result.Items) > query.Limit || result.Total < len(result.Items) {
		return ConversationPage{}, ErrInvalid
	}
	page := ConversationPage{Items: []Conversation{}, Total: result.Total}
	if err = convertLocal(result.Items, &page.Items); err != nil {
		return ConversationPage{}, err
	}
	return page, nil
}

func (r *LocalConversationRepository) legacyNativeConversationPage(ctx context.Context, owner, workspace string, query api.ConversationListQuery) (ConversationPage, error) {
	var items []Conversation
	if err := r.call(ctx, owner, api.Request{Operation: "list", WorkspaceID: workspace}, &items); err != nil {
		return ConversationPage{}, err
	}
	items = excludeConversationIDs(items, query.ExcludedIDs)
	items = filterConversationArchive(items, query.Archived)
	sortConversationDirectory(items)
	return sliceConversationPage(items, query), nil
}

func (r *LocalConversationRepository) mixedConversationPage(ctx context.Context, owner, workspace string, query api.ConversationListQuery) (ConversationPage, error) {
	if query.Offset != 0 {
		// 旧页码合同跨两个独立存储；深页保留一次完整读取，避免跨多次 RPC 拼出不同快照。
		items, err := r.ListConversations(ctx, owner, workspace, "")
		if err != nil {
			return ConversationPage{}, err
		}
		items = excludeConversationIDs(items, query.ExcludedIDs)
		items = filterConversationArchive(items, query.Archived)
		sortConversationDirectory(items)
		return sliceConversationPage(items, query), nil
	}
	native, err := r.nativeConversationPage(ctx, owner, workspace, query)
	if err != nil {
		return ConversationPage{}, err
	}
	hosted, err := r.ListConversationPage(ctx, owner, workspace, ConversationTypeAssistantChat, query)
	if err != nil {
		return ConversationPage{}, err
	}
	items := append(native.Items, hosted.Items...)
	sortConversationDirectory(items)
	page := sliceConversationPage(items, query)
	page.Total = native.Total + hosted.Total
	return page, nil
}

func excludeConversationIDs(items []Conversation, ids []string) []Conversation {
	excluded := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		excluded[id] = struct{}{}
	}
	result := make([]Conversation, 0, len(items))
	for _, item := range items {
		if _, skip := excluded[item.ID]; !skip {
			result = append(result, item)
		}
	}
	return result
}
