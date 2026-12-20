package assistant

import workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"

// newAssistantQueryTools 将助手的会话、状态与日志工具同时注册、授权，避免只有接口却未暴露给模型。
// 基础工具只由启动代码传入；授权列表严格对应本次注册的固定版本。
func NewQueryTools(query *PageResourceQuery, conversations workspaceagent.AssistantConversationListReader, base ...workspaceagent.QueryToolRegistration) (*workspaceagent.QueryToolRegistry, *workspaceagent.WorkspaceQueryToolAuthorizer, error) {
	if query == nil {
		return nil, nil, workspaceagent.ErrInvalidQueryTool
	}
	page, err := workspaceagent.NewAssistantPageResourceQueryTool(query)
	if err != nil {
		return nil, nil, err
	}
	logs, err := workspaceagent.NewAssistantTaskLogsQueryTool(query)
	if err != nil {
		return nil, nil, err
	}
	list, err := workspaceagent.NewAssistantConversationsListQueryTool(conversations)
	if err != nil {
		return nil, nil, err
	}
	registrations := append(base, page, logs, list)
	registry, err := workspaceagent.NewQueryToolRegistry(registrations...)
	if err != nil {
		return nil, nil, err
	}
	refs := make([]workspaceagent.QueryToolRef, 0, len(registrations))
	for _, registration := range registrations {
		refs = append(refs, workspaceagent.QueryToolRef{Name: registration.Definition.Name, Version: registration.Definition.Version})
	}
	authorizer, err := workspaceagent.NewWorkspaceQueryToolAuthorizer(refs...)
	return registry, authorizer, err
}
