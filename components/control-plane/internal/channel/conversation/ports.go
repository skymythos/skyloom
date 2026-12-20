package conversation

import "context"

// Principal is deliberately small: identity providers adapt their richer
// claims here, without exposing IAM or an external SDK to this module.
type Principal interface {
	SubjectID() string
	Active() bool
	CanAccessWorkspace(workspaceID string) bool
}

// WorkspaceManager is an optional Principal capability used by administrative
// channel actions. Ordinary messages only require Workspace access, so older
// identity adapters remain valid and default to non-manager.
type WorkspaceManager interface {
	CanManageWorkspace(workspaceID string) bool
}

type ExternalIdentityResolver interface {
	ResolveExternalIdentity(context.Context, ExternalIdentityRef) (Principal, error)
}

// ExternalIdentityRef retains the provider tenant boundary. Production IAM
// adapters can extend its lookup with organization, connection and issuer;
// this channel must never resolve a bare provider subject across tenants.
type ExternalIdentityRef struct{ Provider, TenantID, Subject string }

// SubmissionOrigin tells the submitter which contract a Turn follows. Only a
// direct chat submits here: it runs as the linked human user in an Agent
// Session.
type SubmissionOrigin string

const SubmissionOriginDirect SubmissionOrigin = "direct"

type WorkspaceAgentSubmission struct {
	Origin         SubmissionOrigin
	UserID         string
	WorkspaceID    string
	AgentBotID     string
	ConversationID string
	Text           string
	IdempotencyKey string
	// Provider and ExternalChatID name the chat the message arrived from. The
	// submitter freezes them onto the Turn so an observability Run can name
	// the chat without querying this module's bindings.
	Provider       string
	ExternalChatID string
}

type WorkspaceAgentAcceptance struct {
	ConversationID string
	TurnID         string
}

// WorkspaceAgentSubmitter must honor IdempotencyKey. This makes a retry after
// a process crash converge on the original Workspace Agent Turn.
type WorkspaceAgentSubmitter interface {
	SubmitWorkspaceAgentTurn(context.Context, WorkspaceAgentSubmission) (WorkspaceAgentAcceptance, error)
}

// ChatAllowlist answers whether a Workspace may serve one external chat.
// Authorization fails closed when this port is absent or cannot answer;
// botgovernance.Service satisfies it.
type ChatAllowlist interface {
	ChatAllowed(ctx context.Context, provider, tenantID, workspaceID, externalChatID string) (bool, error)
}

// WorkspaceAccess 报告一个 Fusion 用户是否仍能进入工作区。私聊结果在发送前用它
// 复核绑定所有者。缺失或读取失败时失败关闭；暂时性错误原样返回，让投递重试。
type WorkspaceAccess interface {
	CanAccess(ctx context.Context, userID, workspaceID string) (bool, error)
}
