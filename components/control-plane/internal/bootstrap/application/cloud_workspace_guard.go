package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// cloudWorkspaceGuard 保留资源绑定证明；存量本机资源只返回不可用，不移写到云端。
type cloudWorkspaceGuard struct{ router *executionenvironment.Router }

// ValidateConversation 先核对请求中的持久身份，再检查来源绑定；拒绝时不创建替代来源。
func (g cloudWorkspaceGuard) ValidateConversation(ctx context.Context, p iam.Principal, q api.Request) error {
	q, err := conversationSourceRequest(p, q)
	if err != nil {
		return err
	}
	if g.router == nil {
		return conversationworkspace.ErrUnavailable
	}
	binding, err := g.router.Resolve(ctx, p.SubjectID, q.WorkspaceID, q.ConversationID, q.ProjectID, false)
	if err != nil {
		return cloudBindingError(err)
	}
	if binding.MachineID != "" || !cloudRuntimeConstraint(ctx, p.SubjectID) {
		return conversationworkspace.ErrUnavailable
	}
	if sourceRequestCreatesBinding(q.Operation) {
		// 固定云端选择，使检查后的并发旧绑定仍由 CAS/冲突检查拒绝。
		_, err = g.router.Resolve(executionenvironment.WithMachine(ctx, ""), p.SubjectID, q.WorkspaceID, q.ConversationID, q.ProjectID, true)
	}
	return cloudBindingError(err)
}

// conversationSourceRequest 将准备或输入受理正文的身份作为来源，不能由外层路径覆盖其 owner。
func conversationSourceRequest(p iam.Principal, q api.Request) (api.Request, error) {
	var c api.Conversation
	switch q.Operation {
	case "accept", api.OperationMainInputAccept, api.OperationPersonalChatAccept:
		if q.Accept == nil {
			return q, nil
		}
		c = q.Accept.Conversation
	case "prepare":
		if len(q.Value) == 0 {
			return q, nil
		}
		if json.Unmarshal(q.Value, &c) != nil {
			return q, conversationworkspace.ErrForbidden
		}
	default:
		return q, nil
	}
	if c.UserID != p.SubjectID || c.WorkspaceID != q.WorkspaceID {
		return q, conversationworkspace.ErrForbidden
	}
	q.ConversationID, q.ProjectID = c.ID, c.ProjectID
	return q, nil
}
func sourceRequestCreatesBinding(operation string) bool {
	switch operation {
	case "prepare", "project.create", "accept", api.OperationMainInputAccept, api.OperationPersonalChatAccept:
		return true
	default:
		return false
	}
}
func cloudRuntimeConstraint(ctx context.Context, owner string) bool {
	pinned, ok := executionenvironment.RuntimeConstraintFromContext(ctx)
	return !ok || pinned.OwnerID == owner && pinned.MachineID == "" && pinned.Generation != 0
}
func cloudBindingError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, executionenvironment.ErrConflict) {
		return conversationworkspace.ErrConflict
	}
	return conversationworkspace.ErrUnavailable
}

func (g cloudWorkspaceGuard) ValidateWorkspace(ctx context.Context, p iam.Principal, endpoint string, query url.Values, body []byte) error {
	var scope struct {
		WorkspaceID    string `json:"workspaceId"`
		ConversationID string `json:"conversationId"`
		ProjectID      string `json:"projectId"`
	}
	if len(body) > 0 && json.Unmarshal(body, &scope) != nil {
		return conversationworkspace.ErrInvalid
	}
	if scope.WorkspaceID == "" {
		scope.WorkspaceID = query.Get("workspaceId")
	}
	if scope.ConversationID == "" {
		scope.ConversationID = query.Get("conversationId")
	}
	if scope.ProjectID == "" {
		scope.ProjectID = query.Get("projectId")
	}
	operation := "get"
	if endpoint == "/internal/v1/session-workspaces/prepare" {
		operation = "prepare"
	}
	return g.ValidateConversation(ctx, p, api.Request{Operation: operation, WorkspaceID: scope.WorkspaceID, ConversationID: scope.ConversationID, ProjectID: scope.ProjectID})
}
func (g cloudWorkspaceGuard) ValidateTarget(ctx context.Context, p iam.Principal, ws, conversation, project string) error {
	err := g.ValidateConversation(ctx, p, api.Request{Operation: "get", WorkspaceID: ws, ConversationID: conversation, ProjectID: project})
	switch {
	case errors.Is(err, conversationworkspace.ErrConflict):
		return workspaceagent.ErrExecutionEnvironment
	case errors.Is(err, conversationworkspace.ErrForbidden):
		return workspaceagent.ErrForbidden
	case err != nil:
		return workspaceagent.ErrAgentServerUnavailable
	}
	return nil
}
func (g cloudWorkspaceGuard) ValidateProject(ctx context.Context, p iam.Principal, ws, project string) error {
	return g.ValidateTarget(ctx, p, ws, "", project)
}
